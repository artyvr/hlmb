package tests

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/db"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/httpapi"
	"github.com/musicbox/hlmb/backend/internal/library"
	"github.com/musicbox/hlmb/backend/internal/user"
)

type libraryEnv struct {
	router  http.Handler
	store   *library.Store
	scanner *library.Scanner
	admin   string
	cache   string
}

func setupLibraryEnv(t *testing.T) libraryEnv {
	t.Helper()
	url := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set MUSICBOX_TEST_DATABASE_URL to run library integration tests")
	}
	assertSafeTestDatabaseURL(t, url)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	database, err := db.Connect(context.Background(), url, logger)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(database.Close)
	if err := database.Migrate(logger); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	_, err = database.Pool.Exec(context.Background(), `
		TRUNCATE users, user_sessions, auth_login_attempts,
		         scan_errors, scan_runs, track_artists, tracks, albums, artists, library_roots
		RESTART IDENTITY CASCADE
	`)
	if err != nil {
		t.Fatalf("truncate: %v", err)
	}

	cacheDir := t.TempDir()
	cfg := config.Config{
		HTTPAddr: ":8080", LogLevel: "error", LogFormat: "json",
		DBHost: "localhost", DBPort: 5432, DBUser: "musicbox", DBName: "musicbox",
		DBSSLMode: "disable", JWTSecret: testSecret,
		JWTAccessTTL: 15 * time.Minute, JWTRefreshTTL: 24 * time.Hour,
		MaxLoginAttempts: 100, LoginRateWindow: 15 * time.Minute,
		ScanInterval: time.Hour, MusicPath: "/music", CacheDir: cacheDir,
	}
	srv, err := httpapi.NewServer(cfg, logger, database.Pool)
	if err != nil {
		t.Fatalf("init server: %v", err)
	}
	hash, err := auth.HashPassword("admin-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := user.NewStore(database.Pool).Create(context.Background(), "admin", "Admin", hash, domain.RoleAdmin); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	adminToken := tokenOf(login(t, srv.NewRouter(), "admin", "admin-password-123", "test"), "access_token")
	return libraryEnv{
		router:  srv.NewRouter(),
		store:   srv.Library,
		scanner: library.NewScanner(srv.Library, srv.Covers, logger, 2),
		admin:   adminToken,
		cache:   cacheDir,
	}
}

func makeWAV(t *testing.T, path, title, artist, album string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=0.2",
		"-ac", "1", "-ar", "8000", "-c:a", "pcm_s16le",
		"-metadata", "title="+title,
		"-metadata", "artist="+artist,
		"-metadata", "album="+album,
		"-metadata", "genre=Jazz",
		"-metadata", "date=2022",
		path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate wav: %v %s", err, out)
	}
}

func TestLibraryScanRescanOverridesAndDeletion(t *testing.T) {
	env := setupLibraryEnv(t)
	musicDir := t.TempDir()
	albumDir := filepath.Join(musicDir, "Artist A", "Album One")
	alpha := filepath.Join(albumDir, "01 - Alpha.wav")
	beta := filepath.Join(albumDir, "02 - Beta.wav")
	makeWAV(t, alpha, "Alpha", "Artist A", "Album One")
	makeWAV(t, beta, "Beta", "Artist A", "Album One")
	coverBytes := []byte("fake-jpeg-cover")
	if err := os.WriteFile(filepath.Join(albumDir, "cover.jpg"), coverBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlink to an external audio file must never enter the library.
	outside := filepath.Join(t.TempDir(), "outside.wav")
	makeWAV(t, outside, "Outside", "Evil Artist", "Evil Album")
	if err := os.Symlink(outside, filepath.Join(musicDir, "foreign.wav")); err != nil {
		t.Fatal(err)
	}

	// Root CRUD and validation.
	rec := doRequest(t, env.router, http.MethodPost, "/api/v1/admin/library/roots", map[string]any{
		"path": "relative/path",
	}, env.admin)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("relative root status = %d, want 400", rec.Code)
	}
	rec = doRequest(t, env.router, http.MethodPost, "/api/v1/admin/library/roots", map[string]any{
		"path": filepath.Join(musicDir, "missing"),
	}, env.admin)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing root status = %d, want 400", rec.Code)
	}
	rec = doRequest(t, env.router, http.MethodPost, "/api/v1/admin/library/roots", map[string]any{
		"path": musicDir, "label": "Main Music",
	}, env.admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create root status = %d %s", rec.Code, rec.Body.String())
	}
	root := parseMap(t, rec)
	rootID := root["id"].(string)
	rec = doRequest(t, env.router, http.MethodPost, "/api/v1/admin/library/roots", map[string]any{
		"path": musicDir,
	}, env.admin)
	if rec.Code != http.StatusConflict {
		t.Errorf("duplicate root status = %d, want 409", rec.Code)
	}
	rec = mustGet(t, env.router, "/api/v1/admin/library/roots", env.admin)
	if len(parseMap(t, rec)["items"].([]any)) != 1 {
		t.Fatal("expected one root")
	}

	// Initial scan.
	roots, err := env.store.ListRoots(context.Background())
	if err != nil || len(roots) != 1 {
		t.Fatalf("list roots: %v", err)
	}
	summary, err := env.scanner.Scan(context.Background(), roots)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if summary.Run.TracksAdded != 2 || summary.Run.TracksUpdated != 0 || summary.Run.ErrorsCount != 0 {
		t.Fatalf("unexpected initial scan result: %+v", summary.Run)
	}

	rec = mustGet(t, env.router, "/api/v1/admin/library/stats", env.admin)
	stats := parseMap(t, rec)
	if stats["tracks"].(float64) != 2 || stats["albums"].(float64) != 1 || stats["artists"].(float64) != 1 {
		t.Fatalf("unexpected library stats: %v", stats)
	}

	getTrackByTitle := func(title string) map[string]any {
		t.Helper()
		rec := mustGet(t, env.router, "/api/v1/admin/library/tracks?limit=200", env.admin)
		for _, item := range parseMap(t, rec)["items"].([]any) {
			tr := item.(map[string]any)
			if tr["title"] == title {
				return tr
			}
		}
		t.Fatalf("track %q not found", title)
		return nil
	}
	alphaTrack := getTrackByTitle("Alpha")
	if alphaTrack["artist"] != "Artist A" || alphaTrack["album"] != "Album One" || alphaTrack["genre"] != "Jazz" || alphaTrack["year"].(float64) != 2022 {
		t.Errorf("unexpected alpha metadata: %v", alphaTrack)
	}
	if alphaTrack["duration_ms"].(float64) < 150 {
		t.Errorf("unexpected duration: %v", alphaTrack["duration_ms"])
	}
	coverName := alphaTrack["cover_path"].(string)
	if coverName == "" {
		t.Fatal("cover path not populated")
	}
	rec = doRequest(t, env.router, http.MethodGet, "/api/v1/covers/"+coverName, nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != string(coverBytes) {
		t.Errorf("cover response = %d %q", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, env.router, http.MethodGet, "/api/v1/covers/../../etc/passwd", nil, "")
	if rec.Code == http.StatusOK {
		t.Error("cover traversal accepted")
	}
	alphaID := alphaTrack["id"].(string)
	rec = mustGet(t, env.router, "/api/v1/tracks/"+alphaID, env.admin)
	if parseMap(t, rec)["title"] != "Alpha" {
		t.Error("track detail mismatch")
	}

	// Incremental rescan: unchanged files are skipped.
	summary, err = env.scanner.Scan(context.Background(), roots)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Run.TracksAdded != 0 || summary.Run.TracksUpdated != 0 {
		t.Errorf("incremental rescan should be no-op: %+v", summary.Run)
	}

	// Touch a file to trigger an update.
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(alpha, future, future); err != nil {
		t.Fatal(err)
	}
	summary, err = env.scanner.Scan(context.Background(), roots)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Run.TracksUpdated != 1 || summary.Run.TracksAdded != 0 {
		t.Errorf("expected 1 update: %+v", summary.Run)
	}

	// Admin metadata override survives rescan.
	rec = doRequest(t, env.router, http.MethodPatch, "/api/v1/admin/library/tracks/"+alphaID+"/metadata", map[string]any{
		"title": "Alpha (Remaster)", "year": 1999,
	}, env.admin)
	if rec.Code != http.StatusOK || parseMap(t, rec)["title"] != "Alpha (Remaster)" {
		t.Fatalf("override metadata status = %d %s", rec.Code, rec.Body.String())
	}
	future = future.Add(2 * time.Second)
	if err := os.Chtimes(alpha, future, future); err != nil {
		t.Fatal(err)
	}
	summary, err = env.scanner.Scan(context.Background(), roots)
	if err != nil {
		t.Fatal(err)
	}
	alphaTrack = getTrackByTitle("Alpha (Remaster)")
	if alphaTrack["year"].(float64) != 1999 {
		t.Errorf("override not preserved on rescan: %v", alphaTrack)
	}
	rec = doRequest(t, env.router, http.MethodDelete, "/api/v1/admin/library/tracks/"+alphaID+"/metadata", nil, env.admin)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("reset metadata status = %d", rec.Code)
	}
	// Must be restored IMMEDIATELY (without requiring a scan or touching file mtime).
	recNow := doRequest(t, env.router, http.MethodGet, "/api/v1/tracks/"+alphaID, nil, env.admin)
	if recNow.Code != http.StatusOK || parseMap(t, recNow)["title"] != "Alpha" || parseMap(t, recNow)["year"].(float64) != 2022 {
		t.Fatalf("original tags not restored immediately after reset: %s", recNow.Body.String())
	}
	// Deliberately do NOT change file mtime: an incremental scan must still not bring overrides back.
	_, err = env.scanner.Scan(context.Background(), roots)
	if err != nil {
		t.Fatal(err)
	}
	restoredNow := doRequest(t, env.router, http.MethodGet, "/api/v1/tracks/"+alphaID, nil, env.admin)
	if parseMap(t, restoredNow)["title"] != "Alpha" || parseMap(t, restoredNow)["year"].(float64) != 2022 {
		t.Errorf("original tag lost after unchanged-mtime rescan: %s", restoredNow.Body.String())
	}
	if getTrackByTitle("Alpha")["year"].(float64) != 2022 {
		t.Error("original tag not restored after clearing overrides")
	}

	// Missing/deleted detection over two consecutive scans.
	if err := os.Remove(beta); err != nil {
		t.Fatal(err)
	}
	summary, err = env.scanner.Scan(context.Background(), roots)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Run.TracksRemoved != 1 {
		t.Errorf("expected 1 status transition on first absent scan: %+v", summary.Run)
	}
	if getTrackByTitle("Beta")["scan_status"] != "missing" {
		t.Error("Beta should be missing")
	}
	_, err = env.scanner.Scan(context.Background(), roots)
	if err != nil {
		t.Fatal(err)
	}
	if getTrackByTitle("Beta")["scan_status"] != "deleted" {
		t.Error("Beta should be deleted on second absence")
	}

	// Admin scan trigger and status endpoints.
	rec = doRequest(t, env.router, http.MethodPost, "/api/v1/admin/library/scan", map[string]any{
		"root_id": rootID,
	}, env.admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("trigger scan status = %d %s", rec.Code, rec.Body.String())
	}
	rec = mustGet(t, env.router, "/api/v1/admin/library/scan/status", env.admin)
	if parseMap(t, rec)["running"].(bool) {
		t.Fatal("scan should not be running after synchronous trigger")
	}
	runs := parseMap(t, mustGet(t, env.router, "/api/v1/admin/library/scan/runs", env.admin))["items"].([]any)
	if len(runs) < 2 {
		t.Fatalf("expected scan runs, got %d", len(runs))
	}
	latest := runs[0].(map[string]any)
	rec = mustGet(t, env.router, "/api/v1/admin/library/scan/runs/"+latest["id"].(string)+"/errors", env.admin)
	if len(parseMap(t, rec)["items"].([]any)) != 0 {
		t.Error("expected no scan errors")
	}

	// Update root and RBAC.
	rec = doRequest(t, env.router, http.MethodPatch, "/api/v1/admin/library/roots/"+rootID, map[string]any{
		"label": "Renamed",
	}, env.admin)
	if rec.Code != http.StatusOK || parseMap(t, rec)["label"] != "Renamed" {
		t.Errorf("update root = %d %s", rec.Code, rec.Body.String())
	}
}
