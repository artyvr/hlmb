// Package httpapi implements the HTTP API server and middleware.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/catalog"
	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/content"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/library"
	"github.com/musicbox/hlmb/backend/internal/observability"
	"github.com/musicbox/hlmb/backend/internal/streaming"
	"github.com/musicbox/hlmb/backend/internal/user"
	"github.com/musicbox/hlmb/backend/internal/ws"
)

// Server holds dependencies shared by HTTP handlers.
type Server struct {
	Config        config.Config
	Logger        *slog.Logger
	DB            Pinger
	Pool          *pgxpool.Pool
	Users         *user.Store
	Auth          *auth.Service
	Library       *library.Store
	Catalog       *catalog.Store
	Content       *content.Store
	StreamTokens  *streaming.TokenManager
	Transcoder    *streaming.Transcoder
	Covers        *library.CoverCache
	ScanManager   *library.Manager
	WS            *ws.Hub
	LogBuffer     *observability.RingBuffer
	StartedAt     time.Time
	activeStreams atomic.Int64

	proxyPrefixes []netip.Prefix
	metrics       *httpMetrics
	limiter       *ipRateLimiter
	limiterMu     sync.Mutex
	janitorMu     sync.Mutex
	janitorWG     sync.WaitGroup
	janitorCancel context.CancelFunc
	shutdownOnce  sync.Once
}

// Pinger is implemented by the database layer for readiness checks.
type Pinger interface {
	Ping(ctx context.Context) error
}

// NewServer wires all backend services for a live database pool.
func NewServer(cfg config.Config, logger *slog.Logger, pool *pgxpool.Pool) (*Server, error) {
	cfg = cfg.WithDefaults()
	if logger == nil {
		logger = slog.Default()
	}
	prefixes, err := config.ParseProxyPrefixes(cfg.TrustedProxyCIDRs)
	if err != nil {
		return nil, err
	}

	users := user.NewStore(pool)
	covers, err := library.NewCoverCache(cfg.CacheDir)
	if err != nil {
		return nil, err
	}
	lib := library.NewStore(pool)
	scanner := library.NewScanner(lib, covers, logger, cfg.ScanWorkers, cfg.ScanBatchSize)
	scanner.SetProbeTimeout(cfg.ScanFileProbeTimeout)
	scanMgr := library.NewManager(lib, scanner, logger, cfg.ScanInterval)
	scanMgr.ConfigureEvents(library.WatchOptions{Enabled: !cfg.ScanFileEventsDisabled, Debounce: cfg.ScanEventDebounce})
	transcoder, err := streaming.NewTranscoderWithOptions(cfg.CacheDir, streaming.TranscoderOptions{
		MaxConcurrency: cfg.TranscodeMaxConcurrency,
		Timeout:        cfg.TranscodeTimeout,
		CacheMaxMB:     cfg.TranscodeCacheMaxMB,
		CacheMaxAge:    cfg.TranscodeCacheMaxAge,
	})
	if err != nil {
		return nil, err
	}
	transcoder.SetLogger(logger)

	allowAll := false
	origins := map[string]struct{}{}
	for _, o := range cfg.CORSOrigins {
		if o == "*" {
			allowAll = true
			continue
		}
		origins[o] = struct{}{}
	}

	authSvc := auth.NewService(pool, users, cfg, logger)
	wsHub := ws.NewWithOptions(logger, ws.Options{
		AllowedOrigins: origins,
		AllowAll:       allowAll,
		MaxClients:     cfg.WSMaxClients,
		ValidateSession: func(ctx context.Context, userID, sessionID uuid.UUID) bool {
			if pool == nil {
				return false
			}
			var ok bool
			err := pool.QueryRow(ctx, `
				SELECT EXISTS(
					SELECT 1 FROM user_sessions s
					JOIN users u ON u.id = s.user_id
					WHERE s.id = $1 AND u.id = $2
					  AND u.is_active AND s.revoked_at IS NULL AND s.expires_at > now()
				)
			`, sessionID, userID).Scan(&ok)
			return err == nil && ok
		},
	})
	authSvc.SetRevocationHooks(wsHub.CloseSession, wsHub.CloseUserSessions)

	s := &Server{
		Config:        cfg,
		Logger:        logger,
		DB:            pool,
		Pool:          pool,
		Users:         users,
		Auth:          authSvc,
		Library:       lib,
		Catalog:       catalog.New(pool),
		Content:       content.New(pool),
		StreamTokens:  streaming.NewTokenManager(cfg.StreamTokenSecret, cfg.StreamTokenTTL),
		Transcoder:    transcoder,
		Covers:        covers,
		ScanManager:   scanMgr,
		WS:            wsHub,
		proxyPrefixes: prefixes,
		metrics:       newHTTPMetrics(),
	}

	s.ScanManager.SetOnStart(func(rootID *uuid.UUID) {
		if s.WS != nil {
			s.WS.Publish("library.scan.started", map[string]any{"root_id": rootID})
		}
	})
	s.ScanManager.SetOnComplete(func(sum *library.ScanSummary, err error) {
		if s.WS == nil {
			return
		}
		if err == nil && sum != nil {
			s.WS.Publish("library.scan.completed", sum)
			s.WS.Publish("library.scan.finished", sum)
			return
		}
		st := "failed"
		if sum != nil && sum.Run != nil && sum.Run.Status != "" {
			st = sum.Run.Status
		}
		s.WS.Publish("library.scan.failed", map[string]any{"status": st})
	})

	return s, nil
}

func (s *Server) getProxyPrefixes() []netip.Prefix {
	if s.proxyPrefixes != nil {
		return s.proxyPrefixes
	}
	entries := s.Config.TrustedProxyCIDRs
	if entries == nil {
		entries = config.Config{}.WithDefaults().TrustedProxyCIDRs
	}
	p, err := config.ParseProxyPrefixes(entries)
	if err != nil {
		return nil
	}
	return p
}

// Shutdown closes WebSocket connections and cancels/waits briefly for background scans, transcodes and janitor.
// Safe to call multiple times. Call after or alongside http.Server.Shutdown and BEFORE database.Close().
func (s *Server) Shutdown(ctx context.Context) error {
	s.shutdownOnce.Do(func() {
		if s.WS != nil {
			_ = s.WS.Close()
		}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.ScanManager != nil {
				s.ScanManager.Shutdown(ctx)
			}
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.Transcoder != nil {
				_ = s.Transcoder.Close()
			}
		}()
		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-ctx.Done():
		}
	})
	// Stop and briefly wait for any running janitor goroutine.
	s.janitorMu.Lock()
	jCancel := s.janitorCancel
	s.janitorMu.Unlock()
	if jCancel != nil {
		jCancel()
	}
	janitorDone := make(chan struct{})
	go func() {
		s.janitorWG.Wait()
		close(janitorDone)
	}()
	select {
	case <-janitorDone:
	case <-ctx.Done():
	}
	return nil
}

// NewRouter constructs the root HTTP handler.
func (s *Server) NewRouter() http.Handler {
	if s.StartedAt.IsZero() {
		s.StartedAt = time.Now()
	}
	if s.metrics == nil {
		s.metrics = newHTTPMetrics()
	}
	if s.Logger == nil {
		s.Logger = slog.Default()
	}
	r := chi.NewRouter()
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "route not found")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	})

	r.Use(middleware.RequestID)
	r.Use(proxyIPMiddleware(s.getProxyPrefixes(), s.Config.TrustedProxy))
	r.Use(securityHeaders)
	r.Use(corsMiddleware(s.Config.CORSOrigins))
	r.Use(recoverMiddleware(s.Logger))
	r.Use(s.requestLoggerAndMetrics)

	r.Get("/healthz", s.handleHealth)
	r.Get("/readyz", s.handleReadiness)
	r.Get("/metrics", s.handleMetrics)

	r.Route("/api/v1", func(api chi.Router) {
		jsonMW := []func(http.Handler) http.Handler{
			jsonTimeout(60 * time.Second),
			jsonBodyLimit,
		}

		api.Route("/auth", func(a chi.Router) {
			// Unauthenticated auth endpoints: in-memory per-IP rate limit + 60s timeout.
			a.Group(func(pub chi.Router) {
				pub.Use(s.authRateLimit)
				pub.Use(jsonMW...)
				pub.Post("/login", s.handleLogin)
				pub.Post("/register", s.handleRegister)
				pub.Post("/refresh", s.handleRefresh)
			})
			a.Group(func(authed chi.Router) {
				authed.Use(s.authenticate)
				authed.Use(jsonMW...)
				authed.Post("/logout", s.handleLogout)
				authed.Post("/change-password", s.handleChangePassword)
			})
		})

		api.Route("/users", func(u chi.Router) {
			u.Group(func(me chi.Router) {
				me.Use(s.authenticate)
				me.Use(jsonMW...)
				me.Get("/me", s.handleGetMe)
				me.Patch("/me", s.handleUpdateMe)
				me.Get("/me/sessions", s.handleMySessions)
				me.Delete("/me/sessions/{id}", s.handleRevokeMySession)
			})
		})

		// Local client package downloads: public attachment download (Range-capable) from strict
		// allowlisted files in DownloadsDir — direct browser <a href> works without Bearer header.
		api.With(jsonTimeout(15*time.Minute)).Get("/client-downloads/files/{filename}", s.handleClientDownloadFile)

		// Public covers: no auth, CORP cross-origin, HEAD supported, outside 60s JSON timeout.
		api.With(jsonTimeout(30*time.Second)).Get("/covers/{name}", s.handleGetCover)
		api.With(jsonTimeout(30*time.Second)).Head("/covers/{name}", s.handleGetCover)

		// Streams: Bearer or session-bound HMAC token auth + concurrency cap; NOT wrapped in 60s timeout.
		api.Group(func(streams chi.Router) {
			streams.Use(s.streamAuth, s.streamLimit)
			streams.Get("/stream/{id}", s.handleStream)
			streams.Head("/stream/{id}", s.handleStream)
			streams.Get("/tracks/{id}/stream", s.handleStream)
			streams.Head("/tracks/{id}/stream", s.handleStream)
		})

		// WebSocket endpoint: long-lived, not subject to HTTP request timeout.
		api.Get("/ws", s.authenticateWS(s.handleWS))

		// Standard authenticated JSON API routes (60s timeout, 1 MiB body cap).
		api.Group(func(authed chi.Router) {
			authed.Use(s.authenticate)
			authed.Use(jsonMW...)

			authed.Get("/tracks", s.handleListTracks)
			authed.Get("/tracks/{id}", s.handleGetTrack)
			authed.Post("/tracks/{id}/stream-token", s.handleIssueStreamToken)
			authed.Get("/tracks/{id}/lyrics", s.handleGetLyrics)
			authed.Put("/tracks/{id}/lyrics", s.handlePutLyrics)

			authed.Get("/albums", s.handleListAlbums)
			authed.Get("/albums/{id}", s.handleGetAlbum)
			authed.Get("/artists", s.handleListArtists)
			authed.Get("/artists/{id}", s.handleGetArtist)
			authed.Get("/genres", s.handleGenres)
			authed.Get("/search", s.handleSearch)

			authed.Get("/playlists", s.handleListPlaylists)
			authed.Post("/playlists", s.handleCreatePlaylist)
			authed.Get("/playlists/{id}", s.handleGetPlaylist)
			authed.Patch("/playlists/{id}", s.handleUpdatePlaylist)
			authed.Delete("/playlists/{id}", s.handleDeletePlaylist)
			authed.Post("/playlists/{id}/tracks", s.handleAddPlaylistTrack)
			authed.Delete("/playlists/{id}/tracks/{trackID}", s.handleRemovePlaylistTrack)
			authed.Put("/playlists/{id}/reorder", s.handleReorderPlaylist)
			authed.Put("/playlists/{id}/tracks/order", s.handleReorderPlaylist)
			authed.Post("/playlists/{id}/share", s.handleSharePlaylist)
			authed.Delete("/playlists/{id}/share", s.handleDeleteSharePlaylist)
			authed.Post("/playlists/{id}/import", s.handleImportPlaylist)
			authed.Get("/playlists/{id}/export", s.handleExportPlaylist)

			authed.Get("/favorites", s.handleListFavorites)
			authed.Post("/favorites", s.handleAddFavorite)
			authed.Delete("/favorites/{type}/{id}", s.handleRemoveFavorite)

			authed.Get("/history", s.handleHistory)
			authed.Post("/history/played", s.handleRecordPlay)
			authed.Delete("/history", s.handleClearHistory)
			authed.Get("/stats/top-tracks", s.handleTopTracks)
			authed.Get("/stats/top-albums", s.handleTopAlbums)
			authed.Get("/stats/top-artists", s.handleTopArtists)
			authed.Get("/client-downloads", s.handleClientDownloadsGet)
		})

		// Admin routes: long synchronous scan timeout for trigger, 60s for everything else.
		scanMW := []func(http.Handler) http.Handler{
			s.authenticate, requireRole(domain.RoleAdmin),
			jsonTimeout(30 * time.Minute), jsonBodyLimit,
		}
		api.With(scanMW...).Post("/admin/library/scan", s.handleTriggerScan)

		api.Route("/admin", func(admin chi.Router) {
			admin.Use(s.authenticate, requireRole(domain.RoleAdmin))
			admin.Use(jsonMW...)
			admin.Get("/users", s.handleAdminListUsers)
			admin.Post("/users", s.handleAdminCreateUser)
			admin.Get("/users/{id}", s.handleAdminGetUser)
			admin.Patch("/users/{id}", s.handleAdminUpdateUser)
			admin.Delete("/users/{id}", s.handleAdminDeleteUser)
			admin.Post("/users/{id}/reset-password", s.handleAdminResetPassword)
			admin.Get("/sessions", s.handleAdminSessions)
			admin.Delete("/sessions/{id}", s.handleAdminRevokeSession)

			admin.Get("/stats", s.handleAdminDashboardStats)
			admin.Get("/logs", s.handleAdminLogs)
			admin.Get("/settings", s.handleAdminSettings)
			admin.Put("/client-downloads", s.handleAdminClientDownloadsUpdate)

			admin.Route("/library", func(lib chi.Router) {
				lib.Get("/roots", s.handleListRoots)
				lib.Post("/roots", s.handleCreateRoot)
				lib.Patch("/roots/{id}", s.handleUpdateRoot)
				lib.Delete("/roots/{id}", s.handleDeleteRoot)
				lib.Get("/scan/status", s.handleScanStatus)
				lib.Get("/scan/runs", s.handleListScanRuns)
				lib.Get("/scan/runs/{id}/errors", s.handleScanRunErrors)
				lib.Get("/tracks", s.handleAdminListTracks)
				lib.Get("/stats", s.handleAdminLibraryStats)
				lib.Post("/reprocess", s.handleAdminReprocess)
				lib.Get("/duplicates", s.handleAdminLibraryDuplicates)
				lib.Patch("/tracks/{id}/metadata", s.handleAdminOverrideTrackMetadata)
				lib.Delete("/tracks/{id}/metadata", s.handleAdminResetTrackMetadata)
			})
		})
	})

	return r
}

func jsonBodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	checks := map[string]string{}
	ready := true
	if s.DB == nil {
		checks["db"] = "not_configured"
		ready = false
	} else if err := s.DB.Ping(ctx); err != nil {
		checks["db"] = "error"
		ready = false
		s.Logger.Warn("readiness check failed", "check", "db", "error", err)
	} else {
		checks["db"] = "ok"
	}

	status := "ready"
	code := http.StatusOK
	if !ready {
		status = "not_ready"
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, map[string]any{"status": status, "checks": checks})
}
