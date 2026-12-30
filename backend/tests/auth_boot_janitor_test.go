package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/db"
	"github.com/musicbox/hlmb/backend/internal/user"
	"github.com/musicbox/hlmb/backend/migrations"
)

func TestConcurrentRefreshCASExactlyOneWinner(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL
	_, tokAccess, refreshTok := env.createUser(t, "refreshcas", "refresh-pass-123")
	_ = tokAccess

	const n = 20
	var wg sync.WaitGroup
	codes := make([]int, n)
	bodies := make([]map[string]any, n)
	var barrier sync.WaitGroup
	barrier.Add(1)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			barrier.Wait()
			st, b := doHTTPNoT(base, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": refreshTok})
			codes[i] = st
			bodies[i] = b
		}(i)
	}
	barrier.Done()
	wg.Wait()

	winners := 0
	var winAccess, winRefresh string
	for i := 0; i < n; i++ {
		switch codes[i] {
		case http.StatusOK:
			winners++
			winAccess = bodies[i]["access_token"].(string)
			winRefresh = bodies[i]["refresh_token"].(string)
		case http.StatusUnauthorized:
			if bodies[i]["error"].(map[string]any)["code"] != "invalid_token" {
				t.Errorf("loser error code = %v", bodies[i]["error"])
			}
		default:
			t.Errorf("unexpected refresh status %d (body=%v)", codes[i], bodies[i])
		}
	}
	if winners != 1 {
		t.Fatalf("concurrent refresh winners = %d, want EXACTLY 1", winners)
	}
	// Winner's tokens work; rotated winner refresh can be used once more.
	st, _, _ := doHTTP(t, base, http.MethodGet, "/api/v1/users/me", nil, winAccess, nil)
	if st != 200 {
		t.Errorf("winner access token invalid on /users/me: %d", st)
	}
	st2, _, nextBody := doHTTP(t, base, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": winRefresh}, "", nil)
	if st2 != 200 || nextBody["refresh_token"] == winRefresh {
		t.Errorf("next sequential rotation failed: %d", st2)
	}
}

func TestLoginAndAuthInputHardening(t *testing.T) {
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.AllowRegistration = true
	})
	base := env.ts.URL
	env.createUser(t, "loginuser", "login-pass-123")

	// Overlong username (>128 bytes / runes) -> 400 validation_error BEFORE DB.
	st, _, eb := doHTTP(t, base, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": strings.Repeat("u", 129), "password": "whatever123",
	}, "", nil)
	if st != 400 || eb["error"].(map[string]any)["code"] != "validation_error" {
		t.Errorf("129-char login username = %d %v, want 400 validation_error", st, eb)
	}
	// NUL in username -> 400 (not Postgres 22021 500!).
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "adm\x00in", "password": "whatever123",
	}, "", nil)
	if st != 400 {
		t.Errorf("NUL login username = %d, want 400", st)
	}
	// Overlong password (>1024 bytes) -> 400.
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "loginuser", "password": strings.Repeat("p", 1025),
	}, "", nil)
	if st != 400 {
		t.Errorf("1025-byte login password = %d, want 400", st)
	}
	// device_name NUL / >128 -> 400.
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "loginuser", "password": "login-pass-123", "device_name": "dev\x00ice",
	}, "", nil)
	if st != 400 {
		t.Errorf("NUL device_name = %d, want 400", st)
	}

	// Nonexistent user returns identical 401 invalid_credentials code as wrong password (no enumeration via body).
	stU, _, bU := doHTTP(t, base, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "no-such-user-xyz", "password": "login-pass-123",
	}, "", nil)
	stW, _, bW := doHTTP(t, base, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "loginuser", "password": "wrong-pass-999",
	}, "", nil)
	if stU != 401 || stW != 401 || bU["error"].(map[string]any)["code"] != bW["error"].(map[string]any)["code"] {
		t.Errorf("unknown user vs wrong password differ: %d %v vs %d %v", stU, bU, stW, bW)
	}
	// Timing sanity: unknown user still runs Argon2id (>10ms typical for 64 MiB Argon2id, lenient lower bound 2ms).
	ctx := context.Background()
	authSvc := auth.NewService(env.pool, user.NewStore(env.pool), baseTestConfig(t.TempDir()), slog.Default())
	start := time.Now()
	_, err := authSvc.Login(ctx, "totally-nonexistent-user", "login-pass-123", "dev", "ua", "127.0.0.1")
	dur := time.Since(start)
	if !errors.Is(err, auth.ErrInvalidCredentials) || dur < 2*time.Millisecond {
		t.Errorf("unknown user login: err=%v dur=%v (Argon2id should run >=2ms)", err, dur)
	}

	// Login attempt recording is a single INSERT per attempt (no DELETE hot path).
	var cntBefore, cntAfter int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM auth_login_attempts`).Scan(&cntBefore)
	for i := 0; i < 3; i++ {
		_, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"username": "loginuser", "password": "wrong-pass",
		}, "", nil)
	}
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM auth_login_attempts`).Scan(&cntAfter)
	if cntAfter-cntBefore != 3 {
		t.Errorf("auth_login_attempts delta = %d, want 3 inserts", cntAfter-cntBefore)
	}

	// Register NUL display name -> 400; password NUL -> 400.
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "newreg", "password": "password-123", "display_name": "bad\x00name",
	}, "", nil)
	if st != 400 {
		t.Errorf("register NUL display_name = %d, want 400", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "newreg", "password": "pass\x00word123",
	}, "", nil)
	if st != 400 {
		t.Errorf("register NUL password = %d, want 400", st)
	}
}

func doHTTPNoT(baseURL, method, path string, jsonBody any) (int, map[string]any) {
	b := jsonBodyToBytes(jsonBody)
	req, err := http.NewRequest(method, baseURL+path, bytes.NewReader(b))
	if err != nil {
		return 0, nil
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		return 0, nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	m := map[string]any{}
	_ = json.Unmarshal(raw, &m)
	return resp.StatusCode, m
}

func jsonBodyToBytes(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestBootstrapInitialAdminScenarios(t *testing.T) {
	scratchURL, pool := createScratchDB(t, "mb_boot")
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	database, err := db.Connect(ctx, scratchURL, logger)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.Migrate(logger); err != nil {
		t.Fatalf("migrate scratch: %v", err)
	}
	_ = pool

	cfg := baseTestConfig(t.TempDir())
	cfg.AdminUsername = "bootstrapadmin"
	cfg.AdminPassword = "InitialAdminPass!987"

	// 1. Empty env credentials on clean DB -> no error, no admin created (WARN logged only).
	if err := auth.BootstrapInitialAdmin(ctx, database.Pool, config.Config{}, logger); err != nil {
		t.Fatalf("bootstrap without creds on empty DB: %v", err)
	}
	var adminCount int
	_ = database.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='admin' AND is_active`).Scan(&adminCount)
	if adminCount != 0 {
		t.Fatalf("expected 0 admins, got %d", adminCount)
	}

	// 2. Concurrent bootstrap calls with credentials on clean DB: advisory lock serializes -> exactly 1 admin, 0 errors.
	const n = 6
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = auth.BootstrapInitialAdmin(ctx, database.Pool, cfg, logger)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent bootstrap %d error: %v", i, err)
		}
	}
	_ = database.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='admin' AND is_active`).Scan(&adminCount)
	if adminCount != 1 {
		t.Fatalf("expected exactly 1 admin after concurrent bootstrap, got %d", adminCount)
	}

	// 3. Subsequent bootstrap with different password skips and does NOT overwrite existing admin password.
	authSvc := auth.NewService(database.Pool, user.NewStore(database.Pool), cfg, logger)
	if _, err := authSvc.Login(ctx, "bootstrapadmin", cfg.AdminPassword, "dev", "ua", "127.0.0.1"); err != nil {
		t.Fatalf("bootstrap admin login with initial password failed: %v", err)
	}
	cfg2 := cfg
	cfg2.AdminPassword = "DifferentAdminPass!555"
	if err := auth.BootstrapInitialAdmin(ctx, database.Pool, cfg2, logger); err != nil {
		t.Fatal(err)
	}
	if _, err := authSvc.Login(ctx, "bootstrapadmin", cfg2.AdminPassword, "dev", "ua", "127.0.0.1"); err == nil {
		t.Fatal("existing admin password was overwritten by second bootstrap!")
	}
	if _, err := authSvc.Login(ctx, "bootstrapadmin", cfg.AdminPassword, "dev", "ua", "127.0.0.1"); err != nil {
		t.Fatal("original admin password no longer valid!")
	}

	// 4. Promote existing (disabled) non-admin user when zero active admins exist, keeping password unchanged.
	if _, err := database.Pool.Exec(ctx, `TRUNCATE users CASCADE`); err != nil {
		t.Fatal(err)
	}
	uStore := user.NewStore(database.Pool)
	hash, _ := auth.HashPassword("OriginalUserPass!321")
	existing, err := uStore.Create(ctx, "promoteme", "Promo", hash, "user")
	if err != nil {
		t.Fatal(err)
	}
	inactive := false
	_, _ = uStore.Update(ctx, existing.ID, user.Patch{IsActive: &inactive})

	cfg3 := cfg
	cfg3.AdminUsername = "promoteme"
	cfg3.AdminPassword = "IgnoredBootstrapPass!999"
	if err := auth.BootstrapInitialAdmin(ctx, database.Pool, cfg3, logger); err != nil {
		t.Fatalf("promote bootstrap failed: %v", err)
	}
	u, err := uStore.GetByID(ctx, existing.ID)
	if err != nil || u.Role != "admin" || !u.IsActive {
		t.Fatalf("expected promoted active admin, got %+v err=%v", u, err)
	}
	if _, err := authSvc.Login(ctx, "promoteme", "OriginalUserPass!321", "dev", "ua", "127.0.0.1"); err != nil {
		t.Fatalf("promoted user's original password changed: %v", err)
	}
	if _, err := authSvc.Login(ctx, "promoteme", "IgnoredBootstrapPass!999", "dev", "ua", "127.0.0.1"); err == nil {
		t.Fatal("promoted user's password was overwritten by bootstrap password!")
	}
}

func TestMigration000003UpDownUpOnScratchDB(t *testing.T) {
	scratchURL, pool := createScratchDB(t, "mb_mig")
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	database, err := db.Connect(ctx, scratchURL, logger)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	// Fresh DB full up migration via production Migrate.
	if err := database.Migrate(logger); err != nil {
		t.Fatalf("Migrate from scratch failed: %v", err)
	}
	var version int
	var dirty bool
	if err := pool.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty); err != nil {
		t.Fatal(err)
	}
	if version != 5 || dirty {
		t.Fatalf("migration version = %d dirty=%v, want version 5 clean", version, dirty)
	}

	newIndexes := []string{
		"users_created_idx", "user_sessions_active_user_idx", "auth_login_attempts_created_idx",
		"tracks_active_added_idx", "tracks_active_title_idx", "tracks_active_year_idx",
		"tracks_active_track_order_idx", "tracks_active_genre_lower_idx", "tracks_active_genre_list_idx",
		"tracks_root_unreconciled_idx", "track_artists_artist_track_idx", "albums_created_idx",
		"artists_created_idx", "playlists_public_updated_idx", "scan_runs_running_idx", "play_history_played_at_idx",
	}
	countIndexes := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE schemaname='public' AND indexname = ANY($1::text[])`, newIndexes).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// On full v5 schema, 15 of the 16 000003 indexes remain; 000005 supersedes play_history_played_at_idx.
	if got := countIndexes(); got != len(newIndexes)-1 {
		t.Fatalf("after v5 full up: found %d of 000003 indexes, want %d (one superseded by 000005)", got, len(newIndexes)-1)
	}

	// Down migration 000003 -> new indexes removed, schema still functional at version 2 tables.
	downSQL, err := migrations.FS.ReadFile("000003_perf_hardening.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(downSQL)); err != nil {
		t.Fatalf("execute 000003 down SQL: %v", err)
	}
	if got := countIndexes(); got != 0 {
		t.Fatalf("after down: %d new indexes still present", got)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO library_roots (id, path) VALUES ($1, '/tmp/test')`, uuid.New()); err != nil {
		t.Fatalf("tables broken after 000003 down: %v", err)
	}

	// Up migration 000003 again -> all 16 indexes recreated; idempotent IF NOT EXISTS on second run too.
	upSQL, err := migrations.FS.ReadFile("000003_perf_hardening.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(upSQL)); err != nil {
		t.Fatalf("execute 000003 up SQL: %v", err)
	}
	if _, err := pool.Exec(ctx, string(upSQL)); err != nil {
		t.Fatalf("000003 up SQL not idempotent: %v", err)
	}
	if got := countIndexes(); got != len(newIndexes) {
		t.Fatalf("after re-up: found %d new indexes, want %d", got, len(newIndexes))
	}
	if err := database.Migrate(logger); err != nil {
		t.Fatalf("Migrate after manual down/up failed: %v", err)
	}
}

func TestRetentionJanitorPurgesAndKeepsCorrectly(t *testing.T) {
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.HistoryRetentionDays = 365
		c.LoginRateWindow = 15 * time.Minute
	})
	ctx := context.Background()

	// Users & tracks for FK references.
	uid, _, _ := env.createUser(t, "janitoruser", "janitor-pass-123")
	rootID := createLibraryRootRow(t, env.pool, t.TempDir())
	tids := seedCatalogRows(t, env.pool, rootID, []seedTrackSpec{{Title: "JTrack", Artist: "JA", Album: "JAl"}})
	trackID := tids[0]

	// Sessions: expired, old revoked (>7d), recent revoked (<7d), active future.
	_, err := env.pool.Exec(ctx, `
		INSERT INTO user_sessions (id, user_id, refresh_token_hash, expires_at, revoked_at) VALUES
		($1, $2, $3, now() - interval '1 day', NULL),
		($4, $5, $6, now() + interval '10 days', now() - interval '10 days'),
		($7, $8, $9, now() + interval '10 days', now()),
		($10, $11, $12, now() + interval '10 days', NULL)
	`,
		uuid.New(), uuid.MustParse(uid), []byte("s1hash"),
		uuid.New(), uuid.MustParse(uid), []byte("s2hash"),
		uuid.New(), uuid.MustParse(uid), []byte("s3hash"),
		uuid.New(), uuid.MustParse(uid), []byte("s4hash"),
	)
	if err != nil {
		t.Fatal(err)
	}

	// Login attempts: old (2h ago) vs fresh (now).
	_, err = env.pool.Exec(ctx, `
		INSERT INTO auth_login_attempts (username, success, created_at) VALUES
		('olduser', false, now() - interval '2 hours'),
		('freshuser', false, now())
	`)
	if err != nil {
		t.Fatal(err)
	}

	// Play history: 400d old vs recent.
	_, err = env.pool.Exec(ctx, `
		INSERT INTO play_history (user_id, track_id, duration_played_ms, played_at) VALUES
		($1, $2, 1000, now() - interval '400 days'),
		($1, $2, 1000, now())
	`, uuid.MustParse(uid), trackID)
	if err != nil {
		t.Fatal(err)
	}

	// Scan runs: stale running (3h old), fresh running (now), completed.
	_, err = env.pool.Exec(ctx, `
		INSERT INTO scan_runs (id, status, started_at) VALUES
		($1, 'running', now() - interval '3 hours'),
		($2, 'running', now()),
		($3, 'completed', now() - interval '2 hours')
	`, uuid.New(), uuid.New(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}

	if err := env.srv.RunJanitorOnce(ctx); err != nil {
		t.Fatalf("RunJanitorOnce: %v", err)
	}

	var expiredLeft, oldRevokedLeft, recentRevokedLeft, activeLeft int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM user_sessions WHERE refresh_token_hash = 's1hash'`).Scan(&expiredLeft)
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM user_sessions WHERE refresh_token_hash = 's2hash'`).Scan(&oldRevokedLeft)
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM user_sessions WHERE refresh_token_hash = 's3hash'`).Scan(&recentRevokedLeft)
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM user_sessions WHERE refresh_token_hash = 's4hash'`).Scan(&activeLeft)
	if expiredLeft != 0 || oldRevokedLeft != 0 || recentRevokedLeft != 1 || activeLeft != 1 {
		t.Errorf("session janitor wrong: expired=%d oldRev=%d recentRev=%d active=%d (want 0,0,1,1)", expiredLeft, oldRevokedLeft, recentRevokedLeft, activeLeft)
	}

	var oldAttempts, freshAttempts int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM auth_login_attempts WHERE username = 'olduser'`).Scan(&oldAttempts)
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM auth_login_attempts WHERE username = 'freshuser'`).Scan(&freshAttempts)
	if oldAttempts != 0 || freshAttempts != 1 {
		t.Errorf("login attempts janitor wrong: old=%d fresh=%d", oldAttempts, freshAttempts)
	}

	var oldHist, freshHist int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM play_history WHERE played_at < now() - interval '300 days'`).Scan(&oldHist)
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM play_history WHERE played_at > now() - interval '1 day'`).Scan(&freshHist)
	if oldHist != 0 || freshHist != 1 {
		t.Errorf("history janitor wrong: old=%d fresh=%d", oldHist, freshHist)
	}

	// HistoryRetentionDays = 0 keeps old history forever.
	env.srv.Config.HistoryRetentionDays = 0
	_, _ = env.pool.Exec(ctx, `INSERT INTO play_history (user_id, track_id, played_at) VALUES ($1, $2, now() - interval '500 days')`, uuid.MustParse(uid), trackID)
	if err := env.srv.RunJanitorOnce(ctx); err != nil {
		t.Fatal(err)
	}
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM play_history WHERE played_at < now() - interval '300 days'`).Scan(&oldHist)
	if oldHist != 1 {
		t.Errorf("HistoryRetentionDays=0 should keep 500-day-old history, found %d rows", oldHist)
	}

	// Stale running (3h) marked failed with finished_at; fresh running still running.
	var staleStatus string
	var staleFinished *time.Time
	_ = env.pool.QueryRow(ctx, `SELECT status, finished_at FROM scan_runs WHERE started_at < now() - interval '2 hours' AND status IN ('running','failed')`).Scan(&staleStatus, &staleFinished)
	if staleStatus != "failed" || staleFinished == nil {
		t.Errorf("stale running scan run not marked failed: status=%s finished=%v", staleStatus, staleFinished)
	}
	var freshRunningCount int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM scan_runs WHERE status = 'running'`).Scan(&freshRunningCount)
	if freshRunningCount != 1 {
		t.Errorf("fresh running scan run should not be failed by janitor, running count=%d", freshRunningCount)
	}
}

func TestServerBinarySIGTERMGracefulShutdownAndBootstrap(t *testing.T) {
	// Build binary once.
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "musicbox-server")
	build := exec.Command("go", "build", "-o", binPath, "./cmd/server")
	build.Dir = ".."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build server binary: %v\n%s", err, out)
	}

	scratchURL, _ := createScratchDB(t, "mb_sigterm")
	u, _ := url.Parse(scratchURL)
	pw, _ := u.User.Password()
	portStr := u.Port()

	// Choose free loopback port.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	logFile, err := os.Create(filepath.Join(tmpDir, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()

	// Clean env of any MUSICBOX_* vars.
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "MUSICBOX_") {
			env = append(env, kv)
		}
	}
	adminPass := "BootstrappedAdminPass!4433"
	env = append(env,
		"MUSICBOX_HTTP_ADDR="+addr,
		"MUSICBOX_DB_HOST="+u.Hostname(),
		"MUSICBOX_DB_PORT="+portStr,
		"MUSICBOX_DB_USER="+u.User.Username(),
		"MUSICBOX_DB_PASSWORD="+pw,
		"MUSICBOX_DB_NAME="+strings.TrimPrefix(u.Path, "/"),
		"MUSICBOX_DB_SSLMODE=disable",
		"MUSICBOX_JWT_SECRET=8f3a9c2e1b7d40569618374625a0bcde8f3a9c2e1b7d40569618374625a0bcde",
		"MUSICBOX_STREAM_TOKEN_SECRET=1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f809",
		"MUSICBOX_ADMIN_USERNAME=bootstrapadmin",
		"MUSICBOX_ADMIN_PASSWORD="+adminPass,
		"MUSICBOX_CACHE_DIR="+filepath.Join(tmpDir, "cache"),
		"MUSICBOX_LOG_FORMAT=text",
		"MUSICBOX_LOG_LEVEL=info",
		"MUSICBOX_SCAN_INTERVAL=1h",
	)

	cmd := exec.Command(binPath)
	cmd.Env = env
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var waitErr error
	doneCh := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		close(doneCh)
	}()
	t.Cleanup(func() {
		select {
		case <-doneCh:
		default:
			_ = cmd.Process.Kill()
			select {
			case <-doneCh:
			case <-time.After(10 * time.Second):
			}
		}
	})

	baseURL := "http://" + addr
	ready := false
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := testProbeClient.Get(baseURL + "/readyz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == 200 {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		b, _ := os.ReadFile(logFile.Name())
		t.Fatalf("server never became ready; logs:\n%s", b)
	}

	// Bootstrap admin can log in via real HTTP on fresh database.
	st, _, body := doHTTP(t, baseURL, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "bootstrapadmin", "password": adminPass,
	}, "", nil)
	if st != 200 || body["user"].(map[string]any)["role"] != "admin" {
		t.Fatalf("bootstrap admin login on fresh binary = %d body=%v", st, body)
	}
	accessTok := tokenOf(body, "access_token")

	_ = accessTok

	// Send SIGTERM and require clean exit 0 within 12s.
	start := time.Now()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneCh:
		werr := waitErr
		elapsed := time.Since(start)
		if werr != nil {
			b, _ := os.ReadFile(logFile.Name())
			t.Fatalf("server exited with error %v after SIGTERM (took %v); logs:\n%s", werr, elapsed, b)
		}
		if elapsed > 12*time.Second {
			t.Fatalf("SIGTERM shutdown took too long: %v", elapsed)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("server did not exit within 15s after SIGTERM")
	}

	logBytes, _ := os.ReadFile(logFile.Name())
	logs := string(logBytes)
	if !strings.Contains(logs, "server stopped") || !strings.Contains(logs, "initial admin account created") {
		t.Errorf("expected clean shutdown & bootstrap logs, got:\n%s", logs)
	}
	if strings.Contains(logs, adminPass) {
		t.Fatal("admin password leaked into server logs!")
	}
}
