package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/library"
	"github.com/musicbox/hlmb/backend/internal/streaming"
)

func (s *Server) handleIssueStreamToken(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid track id"))
		return
	}
	if _, _, err := s.resolveTrackFile(r.Context(), id); err != nil {
		s.handleServiceError(w, err)
		return
	}
	sess := CurrentSession(r)
	var sid uuid.UUID
	if sess != nil {
		sid = sess.ID
	}
	tok, exp := s.StreamTokens.SignSession(id, CurrentUser(r).ID, sid)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":      tok,
		"expires_at": exp.UTC(),
		"url":        fmt.Sprintf("/api/v1/stream/%s?token=%s", id.String(), tok),
	})
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	// Guard direct handler calls (normal router always chains streamAuth + streamLimit first).
	if CurrentUser(r) == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid track id"))
		return
	}

	// Parse and validate transcode/quality parameters before touching files.
	qParam := strings.TrimSpace(r.URL.Query().Get("quality"))
	tParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("transcode")))
	brRaw := r.URL.Query().Get("br")
	brVal := ""
	if brRaw != "" {
		b, err := streaming.ParseBitrateStrict(brRaw)
		if err != nil {
			writeValidationError(w, errors.New("br must be one of 96k, 128k, 192k, 256k, 320k (or numeric equivalent)"))
			return
		}
		brVal = b
	}

	profile := ""
	profileBr := brVal
	if tParam != "" {
		if _, ok := streaming.Profiles[tParam]; !ok {
			writeValidationError(w, errors.New("transcode must be one of mp3, aac, opus, flac"))
			return
		}
		profile = tParam
		if profileBr == "" {
			profileBr = "192k"
		}
	} else {
		switch qParam {
		case "", "original":
			profile = ""
		case "high":
			profile, profileBr = "mp3", "320k"
		case "medium":
			profile, profileBr = "mp3", "192k"
		case "low":
			profile, profileBr = "mp3", "128k"
		case "lossless":
			profile = "flac"
		default:
			writeValidationError(w, errors.New("quality must be one of original, high, medium, low, lossless"))
			return
		}
	}

	track, root, err := s.resolveTrackFile(r.Context(), id)
	if err != nil {
		if errors.Is(err, library.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "track not found")
			return
		}
		s.handleServiceError(w, err)
		return
	}

	// Atomically verify and open regular file under enabled root (rejects symlinks, FIFOs, traversal).
	f, err := library.OpenFileUnderRoot(root.Path, track.Path)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "track file not found")
		return
	}
	defer f.Close()

	if profile != "" {
		if s.Transcoder == nil {
			writeError(w, http.StatusNotImplemented, "not_supported", "transcoding is not configured")
			return
		}
		absPath := filepath.Join(root.Path, filepath.FromSlash(track.Path))
		s.Transcoder.ServeProfile(w, r, absPath, profile, profileBr)
		return
	}

	st, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "track file not found")
		return
	}
	w.Header().Set("Content-Type", mimeTypeForFormat(track.Format, track.Path))
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "private, no-transform")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filepath.Base(track.Path), st.ModTime(), f)
}
