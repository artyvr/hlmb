package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/db"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/httpapi"
	"github.com/musicbox/hlmb/backend/internal/observability"
	"github.com/musicbox/hlmb/backend/internal/user"
)

const testSecret = "0123456789abcdef0123456789abcdef"

type testEnv struct {
	router    http.Handler
	cfg       config.Config
	pool      *pgxpool.Pool
	logBuffer *observability.RingBuffer
}

func setupEnv(t *testing.T, modify func(*config.Config)) testEnv {
	t.Helper()
	url := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set MUSICBOX_TEST_DATABASE_URL to run API integration tests")
	}
	assertSafeTestDatabaseURL(t, url)

	cfg := config.Config{
		HTTPAddr:          ":8080",
		LogLevel:          "info",
		LogFormat:         "json",
		DBHost:            "localhost",
		DBPort:            5432,
		DBUser:            "musicbox",
		DBName:            "musicbox",
		DBSSLMode:         "disable",
		JWTSecret:         testSecret,
		JWTAccessTTL:      15 * time.Minute,
		JWTRefreshTTL:     24 * time.Hour,
		MaxLoginAttempts:  100,
		LoginRateWindow:   15 * time.Minute,
		AllowRegistration: false,
		ScanInterval:      time.Minute,
		MusicPath:         "/music",
		CacheDir:          "/tmp/opencode/musicbox-cache",
	}
	if modify != nil {
		modify(&cfg)
	}

	logBuffer := observability.NewRingBuffer(500)
	logger := observability.NewLoggerWithBuffer(io.Discard, cfg.LogLevel, cfg.LogFormat, logBuffer)
	database, err := db.Connect(context.Background(), url, logger)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(database.Close)

	if err := database.Migrate(logger); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	_, err = database.Pool.Exec(context.Background(), `
		TRUNCATE users, user_sessions, auth_login_attempts RESTART IDENTITY CASCADE
	`)
	if err != nil {
		t.Fatalf("truncate test tables: %v", err)
	}

	srv, err := httpapi.NewServer(cfg, logger, database.Pool)
	if err != nil {
		t.Fatalf("init server: %v", err)
	}
	srv.LogBuffer = logBuffer
	srv.StartedAt = time.Now()
	return testEnv{router: srv.NewRouter(), cfg: cfg, pool: database.Pool, logBuffer: logBuffer}
}

func (e testEnv) bootstrapAdmin(t *testing.T, username, password string) {
	t.Helper()
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	_, err = user.NewStore(e.pool).Create(context.Background(), username, "Administrator", hash, domain.RoleAdmin)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
}

func doRequest(t *testing.T, router http.Handler, method, path string, body any, token string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func parseMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return m
}

func login(t *testing.T, router http.Handler, username, password, device string) map[string]any {
	t.Helper()
	rec := doRequest(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": username, "password": password, "device_name": device,
	}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login(%s) status = %d, body = %s", username, rec.Code, rec.Body.String())
	}
	return parseMap(t, rec)
}

func tokenOf(result map[string]any, key string) string {
	s, _ := result[key].(string)
	return s
}

func TestAdminLoginProfileValidationAndLogout(t *testing.T) {
	e := setupEnv(t, nil)
	e.bootstrapAdmin(t, "admin", "admin-password-123")

	// Invalid credentials.
	rec := doRequest(t, e.router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "admin", "password": "wrong-password",
	}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad login status = %d, want 401", rec.Code)
	}
	if got := parseMap(t, rec)["error"].(map[string]any)["code"]; got != "invalid_credentials" {
		t.Errorf("error code = %v", got)
	}

	auth := login(t, e.router, "admin", "admin-password-123", "test-device")
	access := tokenOf(auth, "access_token")
	if access == "" || tokenOf(auth, "refresh_token") == "" || auth["token_type"] != "Bearer" {
		t.Fatalf("incomplete login response: %v", auth)
	}

	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/users/me", nil, access)
	if rec.Code != http.StatusOK || parseMap(t, rec)["username"] != "admin" {
		t.Fatalf("GET /users/me = %d %s", rec.Code, rec.Body.String())
	}

	// Update own profile and settings.
	rec = doRequest(t, e.router, http.MethodPatch, "/api/v1/users/me", map[string]any{
		"display_name": "Boss", "settings": map[string]any{"volume": 0.7},
	}, access)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /users/me = %d %s", rec.Code, rec.Body.String())
	}
	if parseMap(t, rec)["display_name"] != "Boss" {
		t.Error("display_name not updated")
	}

	// Invalid settings type and unknown fields.
	rec = doRequest(t, e.router, http.MethodPatch, "/api/v1/users/me", map[string]any{
		"settings": []string{"bad"},
	}, access)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("array settings status = %d, want 400", rec.Code)
	}
	rec = doRequest(t, e.router, http.MethodPatch, "/api/v1/users/me", map[string]any{
		"role": "user",
	}, access)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field status = %d, want 400", rec.Code)
	}

	// Logout invalidates access token immediately.
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/logout", nil, access)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", rec.Code)
	}
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/users/me", nil, access)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("access token after logout status = %d, want 401", rec.Code)
	}
}

func TestRegistrationRBACAndRateLimit(t *testing.T) {
	e := setupEnv(t, func(c *config.Config) {
		c.MaxLoginAttempts = 3
	})
	e.bootstrapAdmin(t, "admin", "admin-password-123")
	adminAccess := tokenOf(login(t, e.router, "admin", "admin-password-123", "admin-device"), "access_token")

	// Registration disabled by default.
	rec := doRequest(t, e.router, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "alice", "password": "alice-password-123",
	}, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("registration disabled status = %d, want 403", rec.Code)
	}
	e.cfg.AllowRegistration = true
	srv, err := httpapi.NewServer(e.cfg, slog.New(slog.DiscardHandler), e.pool)
	if err != nil {
		t.Fatalf("init server: %v", err)
	}
	e.router = srv.NewRouter()

	// Bad username/password validation.
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "a", "password": "short",
	}, "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("weak registration status = %d, want 400", rec.Code)
	}

	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "alice", "password": "alice-password-123", "display_name": "Alice",
	}, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("register status = %d, body = %s", rec.Code, rec.Body.String())
	}
	reg := parseMap(t, rec)
	if reg["user"].(map[string]any)["role"] != domain.RoleUser {
		t.Error("registered user must have role user")
	}

	// Duplicate username -> 409.
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "alice", "password": "alice-password-123",
	}, "")
	if rec.Code != http.StatusConflict {
		t.Errorf("duplicate registration status = %d, want 409", rec.Code)
	}

	aliceAccess := tokenOf(reg, "access_token")
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/admin/users", nil, aliceAccess)
	if rec.Code != http.StatusForbidden {
		t.Errorf("non-admin admin API status = %d, want 403", rec.Code)
	}
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/admin/users", nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated admin API status = %d, want 401", rec.Code)
	}
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/admin/users", nil, adminAccess)
	if rec.Code != http.StatusOK {
		t.Errorf("admin list users status = %d, want 200", rec.Code)
	}

	// Rate limiting: 3 failed attempts then 429 even with correct password.
	for i := 0; i < 3; i++ {
		rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"username": "alice", "password": "wrong-password",
		}, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("failed attempt %d status = %d", i, rec.Code)
		}
	}
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "alice", "password": "alice-password-123",
	}, "")
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("rate limited login status = %d, want 429", rec.Code)
	}
}

func TestUserIsolationSessionsRefreshAndPasswordChanges(t *testing.T) {
	e := setupEnv(t, nil)
	e.bootstrapAdmin(t, "admin", "admin-password-123")
	adminAccess := tokenOf(login(t, e.router, "admin", "admin-password-123", "admin-dev"), "access_token")

	createUser := func(username, password string) string {
		t.Helper()
		rec := doRequest(t, e.router, http.MethodPost, "/api/v1/admin/users", map[string]any{
			"username": username, "password": password, "display_name": username,
		}, adminAccess)
		if rec.Code != http.StatusCreated {
			t.Fatalf("admin create %s: %d %s", username, rec.Code, rec.Body.String())
		}
		return parseMap(t, rec)["id"].(string)
	}
	aliceID := createUser("alice", "alice-password-123")
	createUser("bob", "bob-password-123")

	a1 := login(t, e.router, "alice", "alice-password-123", "phone")
	a2 := login(t, e.router, "alice", "alice-password-123", "laptop")
	b1 := login(t, e.router, "bob", "bob-password-123", "bob-phone")
	a1Access, a1Refresh := tokenOf(a1, "access_token"), tokenOf(a1, "refresh_token")
	a2Access := tokenOf(a2, "access_token")
	b1Access, b1Refresh := tokenOf(b1, "access_token"), tokenOf(b1, "refresh_token")

	// Sessions are isolated per user.
	rec := doRequest(t, e.router, http.MethodGet, "/api/v1/users/me/sessions", nil, a1Access)
	if rec.Code != http.StatusOK || len(parseMap(t, rec)["items"].([]any)) != 2 {
		t.Fatalf("alice sessions = %d %s", rec.Code, rec.Body.String())
	}

	// Alice cannot revoke Bob's session.
	rec = doRequest(t, e.router, http.MethodDelete, "/api/v1/users/me/sessions/"+tokenOf(b1, "session_id"), nil, a1Access)
	if rec.Code != http.StatusNotFound {
		t.Errorf("cross-user revoke status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/users/me", nil, b1Access)
	if rec.Code != http.StatusOK {
		t.Error("bob session should still be active")
	}

	// Revoke Alice's second session.
	rec = doRequest(t, e.router, http.MethodDelete, "/api/v1/users/me/sessions/"+tokenOf(a2, "session_id"), nil, a1Access)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke own session status = %d", rec.Code)
	}
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/users/me", nil, a2Access)
	if rec.Code != http.StatusUnauthorized {
		t.Error("revoked session access token still accepted")
	}

	// Refresh token rotation: old refresh token is invalidated.
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/refresh", map[string]any{
		"refresh_token": a1Refresh,
	}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh status = %d %s", rec.Code, rec.Body.String())
	}
	rotated := parseMap(t, rec)
	a1Access = tokenOf(rotated, "access_token")
	a1Refresh = tokenOf(rotated, "refresh_token")
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/refresh", map[string]any{
		"refresh_token": tokenOf(a1, "refresh_token"),
	}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("reuse of rotated refresh token status = %d, want 401", rec.Code)
	}

	// Change password requires current password and revokes all sessions.
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/change-password", map[string]any{
		"current_password": "wrong", "new_password": "alice-new-password-123",
	}, a1Access)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong current password status = %d", rec.Code)
	}
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/change-password", map[string]any{
		"current_password": "alice-password-123", "new_password": "alice-new-password-123",
	}, a1Access)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("change password status = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/users/me", nil, a1Access)
	if rec.Code != http.StatusUnauthorized {
		t.Error("access token still valid after password change")
	}
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/refresh", map[string]any{
		"refresh_token": a1Refresh,
	}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Error("refresh token still valid after password change")
	}
	_ = login(t, e.router, "alice", "alice-new-password-123", "new-phone")

	// Verify Alice's account via admin endpoint.
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/admin/users/"+aliceID, nil, adminAccess)
	if rec.Code != http.StatusOK || parseMap(t, rec)["username"] != "alice" {
		t.Errorf("admin get alice = %d %s", rec.Code, rec.Body.String())
	}

	// Find Bob's ID via admin list, then reset password.
	usersList := parseMap(t, mustGet(t, e.router, "/api/v1/admin/users", adminAccess))["items"].([]any)
	var bobID string
	for _, item := range usersList {
		u := item.(map[string]any)
		if u["username"] == "bob" {
			bobID = u["id"].(string)
		}
	}
	if bobID == "" {
		t.Fatal("bob not found in admin users list")
	}
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/admin/users/"+bobID+"/reset-password", map[string]any{
		"new_password": "bob-reset-password-123",
	}, adminAccess)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin reset password status = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/users/me", nil, b1Access)
	if rec.Code != http.StatusUnauthorized {
		t.Error("bob access token still valid after admin password reset")
	}
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/refresh", map[string]any{
		"refresh_token": b1Refresh,
	}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Error("bob refresh token still valid after admin password reset")
	}
	login(t, e.router, "bob", "bob-reset-password-123", "bob-new-device")

	// Admin sees all active sessions and can revoke any.
	rec = mustGet(t, e.router, "/api/v1/admin/sessions", adminAccess)
	if rec.Code != http.StatusOK || len(parseMap(t, rec)["items"].([]any)) < 3 {
		t.Errorf("admin sessions = %d %s", rec.Code, rec.Body.String())
	}
}

func mustGet(t *testing.T, router http.Handler, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	rec := doRequest(t, router, http.MethodGet, path, nil, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
	}
	return rec
}

func TestAdminUserManagementAndSelfProtection(t *testing.T) {
	e := setupEnv(t, nil)
	e.bootstrapAdmin(t, "admin", "admin-password-123")
	admin := login(t, e.router, "admin", "admin-password-123", "admin-dev")
	adminAccess := tokenOf(admin, "access_token")
	adminID := admin["user"].(map[string]any)["id"].(string)

	// Create user.
	rec := doRequest(t, e.router, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "carol", "password": "carol-password-123", "role": "user",
	}, adminAccess)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create carol: %d %s", rec.Code, rec.Body.String())
	}
	carol := parseMap(t, rec)
	carolID := carol["id"].(string)
	carolAuth := login(t, e.router, "carol", "carol-password-123", "carol-dev")
	carolAccess := tokenOf(carolAuth, "access_token")

	// Cursor pagination.
	rec = mustGet(t, e.router, "/api/v1/admin/users?limit=1", adminAccess)
	page := parseMap(t, rec)
	if len(page["items"].([]any)) != 1 || page["next_cursor"] == "" {
		t.Fatalf("unexpected first page: %v", page)
	}
	rec = mustGet(t, e.router, "/api/v1/admin/users?limit=1&cursor="+page["next_cursor"].(string), adminAccess)
	page2 := parseMap(t, rec)
	if len(page2["items"].([]any)) != 1 {
		t.Fatalf("unexpected second page: %v", page2)
	}
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/admin/users?cursor=not-valid", nil, adminAccess)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid cursor status = %d, want 400", rec.Code)
	}

	// Promote to admin.
	rec = doRequest(t, e.router, http.MethodPatch, "/api/v1/admin/users/"+carolID, map[string]any{
		"role": domain.RoleAdmin,
	}, adminAccess)
	if rec.Code != http.StatusOK || parseMap(t, rec)["role"] != domain.RoleAdmin {
		t.Fatalf("promote carol: %d %s", rec.Code, rec.Body.String())
	}
	rec = mustGet(t, e.router, "/api/v1/admin/users", carolAccess)
	if rec.Code != http.StatusOK {
		t.Error("newly promoted admin cannot access admin API")
	}

	// Disable account -> existing token is immediately rejected.
	rec = doRequest(t, e.router, http.MethodPatch, "/api/v1/admin/users/"+carolID, map[string]any{
		"is_active": false,
	}, adminAccess)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable carol: %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/users/me", nil, carolAccess)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("disabled user token status = %d, want 401", rec.Code)
	}
	rec = doRequest(t, e.router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "carol", "password": "carol-password-123",
	}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("disabled user login status = %d, want 401", rec.Code)
	}

	// Self-lockout protections.
	rec = doRequest(t, e.router, http.MethodPatch, "/api/v1/admin/users/"+adminID, map[string]any{
		"is_active": false,
	}, adminAccess)
	if rec.Code != http.StatusConflict {
		t.Errorf("self disable status = %d, want 409", rec.Code)
	}
	rec = doRequest(t, e.router, http.MethodDelete, "/api/v1/admin/users/"+adminID, nil, adminAccess)
	if rec.Code != http.StatusConflict {
		t.Errorf("self delete status = %d, want 409", rec.Code)
	}

	// Delete carol.
	rec = doRequest(t, e.router, http.MethodDelete, "/api/v1/admin/users/"+carolID, nil, adminAccess)
	if rec.Code != http.StatusNoContent {
		t.Errorf("delete carol status = %d", rec.Code)
	}
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/admin/users/"+carolID, nil, adminAccess)
	if rec.Code != http.StatusNotFound {
		t.Errorf("get deleted user status = %d, want 404", rec.Code)
	}
}
