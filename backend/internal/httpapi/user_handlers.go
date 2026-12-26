package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/user"
)

type updateMeRequest struct {
	DisplayName *string          `json:"display_name"`
	Settings    *json.RawMessage `json:"settings"`
}

func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, CurrentUser(r))
}

func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	var req updateMeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	patch := user.Patch{}
	if req.DisplayName != nil {
		if err := user.ValidateDisplayName(*req.DisplayName); err != nil {
			writeValidationError(w, fmt.Errorf("%w: %v", ErrValidation, err))
			return
		}
		patch.DisplayName = req.DisplayName
	}
	if req.Settings != nil {
		if err := validateSettings(*req.Settings); err != nil {
			writeValidationError(w, err)
			return
		}
		patch.Settings = req.Settings
	}

	u, err := s.Users.Update(r.Context(), CurrentUser(r).ID, patch)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	if req.Settings != nil {
		s.publishToUser(u.ID, "user.settings.updated", map[string]any{"settings": u.Settings})
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleMySessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.Auth.Sessions(r.Context(), CurrentUser(r).ID)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": sessions})
}

func (s *Server) handleRevokeMySession(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, fmt.Errorf("%w: invalid session id", ErrValidation))
		return
	}
	uid := CurrentUser(r).ID
	if err := s.Auth.RevokeSession(r.Context(), id, &uid); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.Logger.Info("user revoked session", "user_id", uid, "session_id", id)
	w.WriteHeader(http.StatusNoContent)
}
