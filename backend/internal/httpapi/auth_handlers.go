package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/musicbox/hlmb/backend/internal/user"
)

type loginRequest struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	DeviceName string `json:"device_name"`
}

type registerRequest struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
	DeviceName  string `json:"device_name"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if req.Username == "" || len(req.Username) > 128 || utf8.RuneCountInString(req.Username) > 128 || !utf8.ValidString(req.Username) || strings.ContainsRune(req.Username, 0) {
		writeValidationError(w, fmt.Errorf("%w: username must be between 1 and 128 characters", ErrValidation))
		return
	}
	if req.Password == "" || len(req.Password) > 1024 {
		writeValidationError(w, fmt.Errorf("%w: password length is invalid", ErrValidation))
		return
	}
	if err := validateMaxLen("device_name", req.DeviceName, 128); err != nil {
		writeValidationError(w, err)
		return
	}

	result, err := s.Auth.Login(r.Context(), req.Username, req.Password, req.DeviceName,
		r.UserAgent(), clientIP(r, s.Config.TrustedProxy))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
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
	if err := validateMaxLen("device_name", req.DeviceName, 128); err != nil {
		writeValidationError(w, err)
		return
	}

	result, err := s.Auth.Register(r.Context(), req.Username, req.Password, req.DisplayName, req.DeviceName,
		r.UserAgent(), clientIP(r, s.Config.TrustedProxy))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req refreshRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if req.RefreshToken == "" {
		writeValidationError(w, errorsNewValidation("refresh_token is required"))
		return
	}
	if len(req.RefreshToken) > 512 {
		writeError(w, http.StatusUnauthorized, "invalid_token", "invalid or expired token")
		return
	}

	result, err := s.Auth.Refresh(r.Context(), req.RefreshToken, r.UserAgent(), clientIP(r, s.Config.TrustedProxy))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func errorsNewValidation(msg string) error {
	return fmt.Errorf("%w: %s", ErrValidation, msg)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	sess := CurrentSession(r)
	if err := s.Auth.Logout(r.Context(), sess.ID); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.Logger.Info("user logged out", "user_id", CurrentUser(r).ID, "session_id", sess.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req changePasswordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if len(req.CurrentPassword) > 1024 {
		writeValidationError(w, errorsNewValidation("current_password is too long"))
		return
	}
	if err := user.ValidatePassword(req.NewPassword); err != nil {
		writeValidationError(w, fmt.Errorf("%w: %v", ErrValidation, err))
		return
	}

	err := s.Auth.ChangePassword(r.Context(), CurrentUser(r).ID, req.CurrentPassword, req.NewPassword)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
