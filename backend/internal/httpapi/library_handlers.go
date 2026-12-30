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
	if s.ScanManager != nil {
		s.ScanManager.RefreshWatches()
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
	if s.ScanManager != nil {
		s.ScanManager.RefreshWatches()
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
	if s.ScanManager != nil {
		s.ScanManager.RefreshWatches()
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
	watchMode := "off"
	if s.ScanManager != nil {
		watchMode = s.ScanManager.WatchMode()
	}
	writeJSON(w, http.StatusOK, map[string]any{"running": running, "last_run": lastRun, "watch_mode": watchMode})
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
	path, ct, err := s.Covers.Variant(name, r.URL.Query().Get("size"))
	if err != nil {
		if errors.Is(err, library.ErrInvalidCover) {
			writeError(w, http.StatusBadRequest, "validation_error", "invalid cover name or size")
			return
		}
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "not_found", "cover not found")
			return
		}
		s.handleServiceError(w, err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		// Fallback to original if a cached variant was removed externally.
		if origP, perr := s.Covers.Path(name); perr == nil && origP != path {
			path = origP
			f, err = os.Open(path)
		}
	}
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
	base := filepath.Base(path)
	ct = coverMIMEForExt(strings.ToLower(filepath.Ext(base)))
	etag := `"` + strings.TrimSuffix(base, filepath.Ext(base)) + `"`

	h := w.Header()
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", etag)
	if ifNoneMatchSatisfied(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", ct)
	http.ServeContent(w, r, name, st.ModTime(), f)
}

func coverMIMEForExt(ext string) string {
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	}
	return "application/octet-stream"
}

func ifNoneMatchSatisfied(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		tok := strings.TrimSpace(part)
		if tok == "*" || tok == etag || strings.TrimPrefix(tok, "W/") == etag {
			return true
		}
	}
	return false
}

type reprocessRequest struct {
	TrackID *uuid.UUID `json:"track_id"`
	RootID  *uuid.UUID `json:"root_id"`
	Path    string     `json:"path"`
}

// handleAdminReprocess forces re-extraction of one specific file by track_id or by (root_id, relative path).
// User metadata overrides are preserved; file-level tag/probe failures are returned in the result and
// recorded in scan_errors without failing the request with HTTP 500.
func (s *Server) handleAdminReprocess(w http.ResponseWriter, r *http.Request) {
	var req reprocessRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}
	if s.ScanManager == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "scan manager is not configured")
		return
	}
	var out *library.FilePathOutcome
	var err error
	switch {
	case req.TrackID != nil && req.RootID == nil:
		out, err = s.ScanManager.ReprocessTrack(r.Context(), *req.TrackID)
	case req.TrackID == nil && req.RootID != nil && strings.TrimSpace(req.Path) != "":
		out, err = s.ScanManager.ReprocessPath(r.Context(), *req.RootID, req.Path)
	default:
		writeValidationError(w, errors.New("provide either track_id or both root_id and path"))
		return
	}
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.Logger.Info("track file reprocessed", "admin_id", CurrentUser(r).ID, "action", out.Action, "path", out.Rel)
	if out.TrackID != nil && (out.Action == "added" || out.Action == "updated") {
		s.publishEvent("library.track.updated", map[string]any{"id": out.TrackID.String()})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminLibraryDuplicates(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			writeValidationError(w, errors.New("limit must be between 1 and 200"))
			return
		}
		limit = n
	}
	rep, err := s.Library.ListDuplicateGroups(r.Context(), limit)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
