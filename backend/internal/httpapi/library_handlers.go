package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/library"
)

type createRootRequest struct {
	Path      string `json:"path"`
	Label     string `json:"label"`
	IsEnabled *bool  `json:"is_enabled"`
}

type updateRootRequest struct {
	Label     *string `json:"label"`
	IsEnabled *bool   `json:"is_enabled"`
}

type triggerScanRequest struct {
	RootID *uuid.UUID `json:"root_id"`
}

func (s *Server) handleListRoots(w http.ResponseWriter, r *http.Request) {
	roots, err := s.Library.ListRoots(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": roots})
}

func (s *Server) handleCreateRoot(w http.ResponseWriter, r *http.Request) {
	var req createRootRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	absPath, err := library.NormalizeRootPath(req.Path)
	if err != nil {
		writeValidationError(w, errors.Join(ErrValidation, err))
		return
	}
	if err := validateMaxLen("label", req.Label, 128); err != nil {
		writeValidationError(w, err)
		return
	}
	enabled := true
	if req.IsEnabled != nil {
		enabled = *req.IsEnabled
	}
	root, err := s.Library.CreateRoot(r.Context(), absPath, req.Label, enabled)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.Logger.Info("library root created", "admin_id", CurrentUser(r).ID, "root_id", root.ID, "path", root.Path)
	s.publishEvent("library.root.updated", map[string]any{"id": root.ID, "label": root.Label, "is_enabled": root.IsEnabled})
	writeJSON(w, http.StatusCreated, root)
}

func (s *Server) handleUpdateRoot(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid root id"))
		return
	}
	var req updateRootRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if req.Label != nil {
		if err := validateMaxLen("label", *req.Label, 128); err != nil {
			writeValidationError(w, err)
			return
		}
	}
	root, err := s.Library.UpdateRoot(r.Context(), id, req.Label, req.IsEnabled)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.Logger.Info("library root updated", "admin_id", CurrentUser(r).ID, "root_id", id)
	s.publishEvent("library.root.updated", map[string]any{"id": root.ID, "label": root.Label, "is_enabled": root.IsEnabled})
	writeJSON(w, http.StatusOK, root)
}

func (s *Server) handleDeleteRoot(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid root id"))
		return
	}
	if err := s.Library.DeleteRoot(r.Context(), id); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.Logger.Info("library root deleted", "admin_id", CurrentUser(r).ID, "root_id", id)
	s.publishEvent("library.root.updated", map[string]any{"id": id, "label": "", "is_enabled": false, "deleted": true})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTriggerScan(w http.ResponseWriter, r *http.Request) {
	var req triggerScanRequest
	if r.ContentLength > 0 {
		if err := decodeJSON(w, r, &req); err != nil {
			writeValidationError(w, err)
			return
		}
	}
	if s.ScanManager == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "scan manager is not configured")
		return
	}
	s.Logger.Info("library scan triggered", "admin_id", CurrentUser(r).ID, "root_id", req.RootID)
	summary, err := s.ScanManager.Trigger(r.Context(), req.RootID)
	if summary != nil {
		// Scan ran to completion (or failed/cancelled internally with a recorded run): return synchronous 200 summary.
		st := summary.Run.Status
		if st == "" {
			st = "completed"
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": st, "summary": summary})
		return
	}
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "completed", "summary": summary})
}

func (s *Server) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	running := s.ScanManager != nil && s.ScanManager.IsRunning()
	runs, err := s.Library.ListScanRuns(r.Context(), 1)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	var lastRun *library.ScanRun
	if len(runs) > 0 {
		lastRun = &runs[0]
	}
	writeJSON(w, http.StatusOK, map[string]any{"running": running, "last_run": lastRun})
}

func (s *Server) handleListScanRuns(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			writeValidationError(w, errors.New("limit must be between 1 and 200"))
			return
		}
		limit = n
	}
	runs, err := s.Library.ListScanRuns(r.Context(), limit)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": runs})
}

func (s *Server) handleScanRunErrors(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid scan run id"))
		return
	}
	items, err := s.Library.ListScanErrors(r.Context(), id, 500)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAdminListTracks(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			writeValidationError(w, errors.New("limit must be between 1 and 200"))
			return
		}
		limit = n
	}
	tracks, err := s.Library.ListTracks(r.Context(), limit)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": tracks})
}

func (s *Server) handleAdminLibraryStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.Library.Stats(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleAdminOverrideTrackMetadata(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid track id"))
		return
	}
	var patch library.TrackPatch
	if err := decodeJSON(w, r, &patch); err != nil {
		writeValidationError(w, err)
		return
	}
	for _, item := range []struct {
		field string
		val   *string
		max   int
	}{
		{"title", patch.Title, 512},
		{"artist", patch.Artist, 512},
		{"album", patch.Album, 512},
		{"album_artist", patch.AlbumArtist, 512},
		{"genre", patch.Genre, 256},
	} {
		if item.val != nil {
			if err := validateMaxLen(item.field, *item.val, item.max); err != nil {
				writeValidationError(w, err)
				return
			}
		}
	}
	if patch.Year != nil && (*patch.Year < 0 || *patch.Year > 3000) {
		writeValidationError(w, errorsNewValidation("year must be between 0 and 3000"))
		return
	}
	if (patch.TrackNumber != nil && (*patch.TrackNumber < 0 || *patch.TrackNumber > 100000)) ||
		(patch.DiscNumber != nil && (*patch.DiscNumber < 0 || *patch.DiscNumber > 100000)) {
		writeValidationError(w, errorsNewValidation("track_number and disc_number must be non-negative"))
		return
	}
	track, err := s.Library.UpdateTrackMetadata(r.Context(), id, patch)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.Logger.Info("admin overrode track metadata", "admin_id", CurrentUser(r).ID, "track_id", id)
	s.publishEvent("library.track.updated", map[string]any{"id": id})
	writeJSON(w, http.StatusOK, track)
}

func (s *Server) handleAdminResetTrackMetadata(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, errors.New("invalid track id"))
		return
	}
	if err := s.Library.ResetTrackMetadataOverrides(r.Context(), id); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.publishEvent("library.track.updated", map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetCover(w http.ResponseWriter, r *http.Request) {
	if s.Covers == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "cover cache is not configured")
		return
	}
	name := chi.URLParam(r, "name")
	path, err := s.Covers.Path(name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid cover name")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "not_found", "cover not found")
			return
		}
		s.handleServiceError(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "not_found", "cover not found")
		return
	}
	contentType := "application/octet-stream"
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg":
		contentType = "image/jpeg"
	case ".png":
		contentType = "image/png"
	case ".webp":
		contentType = "image/webp"
	case ".gif":
		contentType = "image/gif"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, st.ModTime(), f)
}
