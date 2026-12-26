package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/user"
)

type adminCreateUserRequest struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
}

type adminUpdateUserRequest struct {
	DisplayName *string `json:"display_name"`
	Role        *string `json:"role"`
	IsActive    *bool   `json:"is_active"`
}

type adminResetPasswordRequest struct {
	NewPassword string `json:"new_password"`
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			writeValidationError(w, errors.New("limit must be between 1 and 200"))
			return
		}
		limit = n
	}
	users, next, err := s.Users.List(r.Context(), limit, r.URL.Query().Get("cursor"))
	if err != nil {
		if errors.Is(err, user.ErrInvalidCursor) {
			writeValidationError(w, err)
			return
		}
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users, "next_cursor": next})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req adminCreateUserRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if req.Role == "" {
		req.Role = domain.RoleUser
	}
	if err := user.ValidateUsername(req.Username); err != nil {
		writeValidationError(w, fmt.Errorf("%w: %v", ErrValidation, err))
		return
	}
	if err := user.ValidatePassword(req.Password); err != nil {
		writeValidationError(w, fmt.Errorf("%w: %v", ErrValidation, err))
		return
	}
	if err := user.ValidateDisplayName(req.DisplayName); err != nil {
		writeValidationError(w, fmt.Errorf("%w: %v", ErrValidation, err))
		return
	}
	if err := user.ValidateRole(req.Role); err != nil {
		writeValidationError(w, fmt.Errorf("%w: %v", ErrValidation, err))
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	u, err := s.Users.Create(r.Context(), req.Username, req.DisplayName, hash, req.Role)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.Logger.Info("admin created user", "admin_id", CurrentUser(r).ID, "user_id", u.ID, "role", u.Role)
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) handleAdminGetUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid user id"))
		return
	}
	u, err := s.Users.GetByID(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid user id"))
		return
	}
	var req adminUpdateUserRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	patch := user.Patch{DisplayName: req.DisplayName, Role: req.Role, IsActive: req.IsActive}
	if req.Role != nil {
		if err := user.ValidateRole(*req.Role); err != nil {
			writeValidationError(w, fmt.Errorf("%w: %v", ErrValidation, err))
			return
		}
	}
	if req.DisplayName != nil {
		if err := user.ValidateDisplayName(*req.DisplayName); err != nil {
			writeValidationError(w, fmt.Errorf("%w: %v", ErrValidation, err))
			return
		}
	}
	// Prevent administrators from locking themselves out.
	self := CurrentUser(r)
	if id == self.ID {
		if (req.Role != nil && *req.Role != domain.RoleAdmin) || (req.IsActive != nil && !*req.IsActive) {
			writeError(w, http.StatusConflict, "self_lockout", "cannot demote or disable your own admin account")
			return
		}
	}

	u, err := s.Users.Update(r.Context(), id, patch)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	if req.IsActive != nil && !*req.IsActive {
		// Disabling a user immediately revokes all sessions and closes their WebSockets.
		_ = s.Auth.RevokeAllForUser(r.Context(), id)
		if s.WS != nil {
			s.WS.CloseUserSessions(id)
		}
		s.Logger.Warn("admin blocked/disabled user", "admin_id", self.ID, "user_id", id)
	}
	if req.Role != nil {
		s.Logger.Info("admin changed user role", "admin_id", self.ID, "user_id", id, "role", u.Role)
	}
	s.Logger.Info("admin updated user", "admin_id", self.ID, "user_id", id)
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid user id"))
		return
	}
	if id == CurrentUser(r).ID {
		writeError(w, http.StatusConflict, "self_delete", "cannot delete your own account")
		return
	}
	if err := s.Users.Delete(r.Context(), id); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.Logger.Info("admin deleted user", "admin_id", CurrentUser(r).ID, "user_id", id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminResetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid user id"))
		return
	}
	var req adminResetPasswordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if err := user.ValidatePassword(req.NewPassword); err != nil {
		writeValidationError(w, fmt.Errorf("%w: %v", ErrValidation, err))
		return
	}
	if err := s.Auth.AdminResetPassword(r.Context(), id, req.NewPassword); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.Logger.Info("admin reset user password", "admin_id", CurrentUser(r).ID, "user_id", id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.Auth.AllSessions(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": sessions})
}

func (s *Server) handleAdminRevokeSession(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid session id"))
		return
	}
	if err := s.Auth.RevokeSession(r.Context(), id, nil); err != nil {
		s.handleServiceError(w, err)
		return
	}
	if s.WS != nil {
		s.WS.CloseSession(id)
	}
	s.Logger.Info("admin revoked session", "admin_id", CurrentUser(r).ID, "session_id", id)
	w.WriteHeader(http.StatusNoContent)
}
