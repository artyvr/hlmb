package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/db"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/httpapi"
	"github.com/musicbox/hlmb/backend/internal/user"
)

func assertSafeTestDatabaseURL(t *testing.T, rawURL string) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse database URL: %v", err)
	}
	name := strings.TrimPrefix(u.Path, "/")
	if name == "musicbox" || name == "" {
		t.Fatalf("refusing to run integration tests against protected database %q", name)
	}
}

var (
	testHTTPClient    = &http.Client{Timeout: 120 * time.Second}
	testHTTPRawClient = &http.Client{Timeout: 120 * time.Second}
	testProbeClient   = &http.Client{Timeout: 2 * time.Second}
)

type httpEnv struct {
	srv      *httpapi.Server
	ts       *httptest.Server
	pool     *pgxpool.Pool
	adminTok string
	adminID  uuid.UUID
	logger   *slog.Logger
	cacheDir string
}

func baseTestConfig(cacheDir string) config.Config {
	return config.Config{
		HTTPAddr:                "127.0.0.1:0",
		LogLevel:                "error",
		LogFormat:               "json",
		DBHost:                  "localhost",
		DBPort:                  5432,
		DBUser:                  "musicbox",
		DBName:                  "musicbox_test",
		DBSSLMode:               "disable",
		JWTSecret:               testSecret,
		JWTAccessTTL:            15 * time.Minute,
		JWTRefreshTTL:           24 * time.Hour,
		MaxLoginAttempts:        100,
		LoginRateWindow:         15 * time.Minute,
		AllowRegistration:       false,
		ScanInterval:            time.Hour,
		MusicPath:               cacheDir,
		CacheDir:                cacheDir,
		StreamTokenSecret:       "stream-token-secret-32bytes-min-ok",
		StreamTokenTTL:          10 * time.Minute,
		AuthRateLimitPerMin:     600,
		ScanWorkers:             4,
		ScanBatchSize:           32,
		TranscodeMaxConcurrency: 2,
		TranscodeTimeout:        2 * time.Minute,
		TranscodeCacheMaxMB:     256,
		TranscodeCacheMaxAge:    time.Hour,
		MaxConcurrentStreams:    64,
		WSMaxClients:            1000,
		HistoryRetentionDays:    365,
	}
}

// setupHTTPEnv creates an isolated test environment with its own HTTP server and cleanup.
// Tests in package `tests` run sequentially (do not add t.Parallel), so TRUNCATE is safe.
func setupHTTPEnv(t *testing.T, modify func(*config.Config)) *httpEnv {
	t.Helper()
	rawURL := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if rawURL == "" {
		t.Skip("set MUSICBOX_TEST_DATABASE_URL to run API integration tests")
	}
	assertSafeTestDatabaseURL(t, rawURL)

	cacheDir := t.TempDir()
	cfg := baseTestConfig(cacheDir)
	if modify != nil {
		modify(&cfg)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))

	ctx := context.Background()
	database, err := db.Connect(ctx, rawURL, logger)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	// Registered FIRST so LIFO cleanup closes DB LAST (after HTTP server & services stop).
	t.Cleanup(database.Close)
	if err := database.Migrate(logger); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	truncateAll(t, database.Pool)

	srv, err := httpapi.NewServer(cfg, logger, database.Pool)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ts := httptest.NewServer(srv.NewRouter())
	// Registered SECOND so LIFO runs BEFORE database.Close.
	t.Cleanup(func() {
		// Stop WS hub, scanners and transcoder FIRST so handlers unblock and finish,
		// then close the HTTP test server (avoiding ts.Close blocking on live streams).
		sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = srv.Shutdown(sctx)
		cancel()
		ts.Close()
	})

	adminHash, err := auth.HashPassword("admin-password-123")
	if err != nil {
		t.Fatal(err)
	}
	adminU, err := user.NewStore(database.Pool).Create(ctx, "admin", "Admin", adminHash, domain.RoleAdmin)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	adminTok := tokenOf(loginHTTP(t, ts.URL, "admin", "admin-password-123"), "access_token")

	return &httpEnv{
		srv:      srv,
		ts:       ts,
		pool:     database.Pool,
		adminTok: adminTok,
		adminID:  adminU.ID,
		logger:   logger,
		cacheDir: cacheDir,
	}
}

func truncateAll(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	// Bounded context: never block forever if a leaked transaction/lock remains in Postgres.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := pool.Exec(ctx, `
		TRUNCATE users, user_sessions, auth_login_attempts, server_settings,
		         scan_errors, scan_runs, playlist_tracks, playlists, favorites, play_history, lyrics,
		         track_artists, tracks, albums, artists, library_roots
		RESTART IDENTITY CASCADE
	`)
	if err != nil {
		t.Fatalf("truncate tables: %v", err)
	}
}

func loginHTTP(t *testing.T, baseURL, username, password string) map[string]any {
	t.Helper()
	status, _, body := doHTTP(t, baseURL, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": username, "password": password, "device_name": "test-device",
	}, "", nil)
	if status != http.StatusOK {
		t.Fatalf("HTTP login(%s) = %d body=%v", username, status, body)
	}
	return body
}

func doHTTP(t *testing.T, baseURL, method, path string, jsonBody any, token string, headers map[string]string) (int, http.Header, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if jsonBody != nil {
		switch v := jsonBody.(type) {
		case string:
			rdr = strings.NewReader(v)
		case []byte:
			rdr = bytes.NewReader(v)
		default:
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			rdr = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, baseURL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if jsonBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	m := map[string]any{}
	if len(raw) > 0 && strings.Contains(resp.Header.Get("Content-Type"), "json") {
		_ = json.Unmarshal(raw, &m)
	}
	return resp.StatusCode, resp.Header, m
}

func doHTTPRaw(t *testing.T, baseURL, method, path, token string, body io.Reader, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, baseURL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := testHTTPRawClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, path, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, raw
}

func (e *httpEnv) createUser(t *testing.T, username, password string) (string, string, string) {
	t.Helper()
	status, _, body := doHTTP(t, e.ts.URL, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": username, "password": password, "display_name": username,
	}, e.adminTok, nil)
	if status != http.StatusCreated {
		t.Fatalf("create user %s = %d body=%v", username, status, body)
	}
	uid := body["id"].(string)
	login := loginHTTP(t, e.ts.URL, username, password)
	return uid, tokenOf(login, "access_token"), tokenOf(login, "refresh_token")
}

// createScratchDB creates a temporary empty database for tests that require full isolation
// (migrations down/up, clean bootstrap, standalone server binary).
func createScratchDB(t *testing.T, prefix string) (string, *pgxpool.Pool) {
	t.Helper()
	rawURL := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if rawURL == "" {
		t.Skip("set MUSICBOX_TEST_DATABASE_URL to run PostgreSQL tests")
	}
	assertSafeTestDatabaseURL(t, rawURL)
	ctx := context.Background()

	u, _ := url.Parse(rawURL)
	adminURL := *u
	adminURL.Path = "/postgres"
	maintPool, err := pgxpool.New(ctx, adminURL.String())
	if err != nil {
		t.Fatalf("connect postgres maintenance db: %v", err)
	}

	dbName := fmt.Sprintf("%s_%s", prefix, strings.ReplaceAll(uuid.NewString()[:8], "-", ""))
	if dbName == "musicbox" {
		t.Fatal("unsafe scratch db name")
	}
	if _, err := maintPool.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %s`, dbName)); err != nil {
		t.Fatalf("create scratch database %s: %v", dbName, err)
	}
	// Build scratch URL preserving query params.
	scratchURL := *u
	scratchURL.Path = "/" + dbName
	pool, err := pgxpool.New(ctx, scratchURL.String())
	if err != nil {
		maintPool.Close()
		t.Fatal(err)
	}
	// LIFO order: pool.Close() runs first, then DROP DATABASE + maintPool.Close().
	t.Cleanup(pool.Close)
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := maintPool.Exec(dropCtx, fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, dbName))
		if err != nil {
			t.Logf("drop scratch db %s: %v", dbName, err)
		}
		maintPool.Close()
	})
	return scratchURL.String(), pool
}
