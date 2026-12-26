package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type adminDashboardStats struct {
	Server struct {
		StartedAt string `json:"started_at"`
		UptimeSec int64  `json:"uptime_sec"`
	} `json:"server"`
	Users struct {
		Total  int `json:"total"`
		Active int `json:"active"`
		Admins int `json:"admins"`
	} `json:"users"`
	Sessions struct {
		Active int `json:"active"`
	} `json:"sessions"`
	Library struct {
		Roots    int `json:"roots"`
		Tracks   int `json:"tracks"`
		Albums   int `json:"albums"`
		Artists  int `json:"artists"`
		Missing  int `json:"missing"`
		ScanRuns int `json:"scan_runs"`
	} `json:"library"`
	Storage struct {
		CacheBytes int64 `json:"cache_bytes"`
	} `json:"storage"`
	Realtime struct {
		WebsocketClients int   `json:"websocket_clients"`
		ActiveStreams    int64 `json:"active_streams"`
	} `json:"realtime"`
}

func (s *Server) handleAdminDashboardStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var out adminDashboardStats
	started := s.StartedAt
	if started.IsZero() {
		started = time.Now()
	}
	out.Server.StartedAt = started.UTC().Format(time.RFC3339)
	out.Server.UptimeSec = int64(time.Since(started).Seconds())

	if err := s.Pool.QueryRow(ctx, `SELECT
		COUNT(*),
		COUNT(*) FILTER (WHERE is_active),
		COUNT(*) FILTER (WHERE role = 'admin')
		FROM users`).Scan(&out.Users.Total, &out.Users.Active, &out.Users.Admins); err != nil {
		s.handleServiceError(w, err)
		return
	}
	if err := s.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM user_sessions WHERE revoked_at IS NULL AND expires_at > now()`).Scan(&out.Sessions.Active); err != nil {
		s.handleServiceError(w, err)
		return
	}
	lib, err := s.Library.Stats(ctx)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	out.Library.Roots = lib.Roots
	out.Library.Tracks = lib.Tracks
	out.Library.Albums = lib.Albums
	out.Library.Artists = lib.Artists
	out.Library.Missing = lib.Missing
	out.Library.ScanRuns = lib.ScanRuns

	out.Storage.CacheBytes = dirSizeBytes(s.Config.CacheDir)
	if s.WS != nil {
		out.Realtime.WebsocketClients = s.WS.ClientCount()
	}
	out.Realtime.ActiveStreams = s.activeStreams.Load()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminLogs(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000 {
			writeValidationError(w, errors.New("limit must be between 1 and 1000"))
			return
		}
		limit = n
	}
	items := []any{}
	if s.LogBuffer != nil {
		entries := s.LogBuffer.List(limit)
		items = make([]any, 0, len(entries))
		for _, e := range entries {
			items = append(items, e)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total
}
