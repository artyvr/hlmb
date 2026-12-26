package tests

import (
	"net/http"
	"strings"
	"testing"
)

func TestAdminPanelEndpoints(t *testing.T) {
	e := setupEnv(t, nil)
	e.bootstrapAdmin(t, "admin", "admin-password-123")
	admin := tokenOf(login(t, e.router, "admin", "admin-password-123", "admin-web"), "access_token")

	// Create a regular user through the admin API.
	rec := doRequest(t, e.router, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "listener", "password": "listener-password-123", "display_name": "Listener",
	}, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create user = %d %s", rec.Code, rec.Body.String())
	}
	created := parseMap(t, rec)
	userID, _ := created["id"].(string)
	if userID == "" {
		t.Fatal("created user missing id")
	}

	listener := tokenOf(login(t, e.router, "listener", "listener-password-123", "listener-web"), "access_token")

	// Non-admin cannot access admin panel endpoints.
	for _, path := range []string{"/api/v1/admin/stats", "/api/v1/admin/settings", "/api/v1/admin/logs"} {
		rec = doRequest(t, e.router, http.MethodGet, path, nil, listener)
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET %s as user = %d, want 403", path, rec.Code)
		}
	}

	// Dashboard stats aggregate real DB, cache and realtime state.
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/admin/stats", nil, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/stats = %d %s", rec.Code, rec.Body.String())
	}
	stats := parseMap(t, rec)
	users, _ := stats["users"].(map[string]any)
	if users["total"] != float64(2) || users["admins"] != float64(1) {
		t.Errorf("users stats = %v, want total=2 admins=1", users)
	}
	sessions, _ := stats["sessions"].(map[string]any)
	if sessions["active"].(float64) < 2 {
		t.Errorf("active sessions = %v, want >= 2", sessions)
	}
	library, _ := stats["library"].(map[string]any)
	if _, ok := library["tracks"]; !ok {
		t.Errorf("library stats missing tracks: %v", library)
	}
	realtime, _ := stats["realtime"].(map[string]any)
	if _, ok := realtime["active_streams"]; !ok {
		t.Errorf("realtime stats missing active_streams: %v", realtime)
	}
	server, _ := stats["server"].(map[string]any)
	if server["started_at"] == "" {
		t.Errorf("server stats missing started_at: %v", server)
	}

	// Settings reflect active config without leaking secrets.
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/admin/settings", nil, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/settings = %d %s", rec.Code, rec.Body.String())
	}
	settings := parseMap(t, rec)
	if settings["http_addr"] != ":8080" || settings["log_level"] != "info" {
		t.Errorf("unexpected settings: %v", settings)
	}
	for key := range settings {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "secret") || strings.Contains(lower, "password") {
			t.Errorf("settings leak sensitive key %q", key)
		}
	}

	// Logs capture real admin actions.
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/admin/logs?limit=50", nil, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/logs = %d %s", rec.Code, rec.Body.String())
	}
	items, _ := parseMap(t, rec)["items"].([]any)
	if len(items) == 0 {
		t.Fatal("expected captured log entries")
	}
	found := false
	for _, raw := range items {
		entry, _ := raw.(map[string]any)
		if strings.Contains(entry["message"].(string), "admin created user") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("admin action not present in logs: %v", items)
	}

	// Invalid log limit is rejected.
	rec = doRequest(t, e.router, http.MethodGet, "/api/v1/admin/logs?limit=5000", nil, admin)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid limit = %d, want 400", rec.Code)
	}
}
