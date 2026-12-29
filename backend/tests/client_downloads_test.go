package tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/musicbox/hlmb/backend/internal/config"
)

func sampleDownloadsPayload() map[string]any {
	return map[string]any{
		"github_releases_url": "https://github.com/artyvr/hlmb/releases",
		"platforms": []any{
			map[string]any{
				"platform":       "android",
				"title":          "Android",
				"version_label":  "1.0.0-test",
				"github_url":     "https://github.com/artyvr/hlmb/releases/download/v1.0.0/musicbox-1.0.0-android-universal.apk",
				"local_url":      "/api/v1/client-downloads/files/custom-android.apk",
				"primary_source": "local",
				"hint":           "Тестовая сборка Android",
			},
			map[string]any{
				"platform":       "windows",
				"title":          "Windows",
				"version_label":  "1.0.0-test",
				"github_url":     "https://github.com/artyvr/hlmb/releases/download/v1.0.0/musicbox-1.0.0-windows-x64.zip",
				"local_url":      "http://192.168.10.50:8080/pkg/musicbox-windows.zip",
				"primary_source": "github",
				"hint":           "Тестовая сборка Windows",
			},
			map[string]any{
				"platform":       "linux",
				"title":          "Linux",
				"version_label":  "1.0.0-test",
				"github_url":     "https://github.com/artyvr/hlmb/releases/download/v1.0.0/musicbox_1.0.0_amd64.deb",
				"local_url":      "/api/v1/client-downloads/files/musicbox_test_amd64.deb",
				"primary_source": "local",
				"hint":           "Тестовый deb",
			},
		},
	}
}

func clonePayloadMap(t *testing.T, in map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestClientDownloadsDefaultsPersistenceAndPermissions(t *testing.T) {
	e := setupHTTPEnv(t, nil)
	_, userTok, _ := e.createUser(t, "dl_user", "dl-password-12345")

	// Unauthenticated users cannot read settings JSON.
	st, _, _ := doHTTP(t, e.ts.URL, http.MethodGet, "/api/v1/client-downloads", nil, "", nil)
	if st != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET client-downloads = %d, want 401", st)
	}

	// Authenticated user gets default config with 3 supported platforms (no iOS/macOS).
	st, _, body := doHTTP(t, e.ts.URL, http.MethodGet, "/api/v1/client-downloads", nil, userTok, nil)
	if st != http.StatusOK {
		t.Fatalf("default GET = %d body=%v", st, body)
	}
	platforms, ok := body["platforms"].([]any)
	if !ok || len(platforms) != 3 {
		t.Fatalf("default platforms = %v, want 3 items", body["platforms"])
	}
	wantIDs := []string{"android", "windows", "linux"}
	for i, id := range wantIDs {
		p := platforms[i].(map[string]any)
		if p["platform"] != id {
			t.Fatalf("platforms[%d].platform = %v, want %s", i, p["platform"], id)
		}
		if p["github_url"] == "" || p["local_url"] == "" {
			t.Fatalf("platform %s missing default github/local URL: %v", id, p)
		}
	}

	// Non-admin cannot edit.
	st, _, _ = doHTTP(t, e.ts.URL, http.MethodPut, "/api/v1/admin/client-downloads", sampleDownloadsPayload(), userTok, nil)
	if st != http.StatusForbidden {
		t.Fatalf("non-admin PUT = %d, want 403", st)
	}

	// Admin saves custom links.
	st, _, updated := doHTTP(t, e.ts.URL, http.MethodPut, "/api/v1/admin/client-downloads", sampleDownloadsPayload(), e.adminTok, nil)
	if st != http.StatusOK {
		t.Fatalf("admin PUT = %d body=%v", st, updated)
	}
	if updated["updated_at"] == nil {
		t.Fatalf("updated_at is nil after save: %v", updated)
	}
	up := updated["platforms"].([]any)
	if up[0].(map[string]any)["local_url"] != "/api/v1/client-downloads/files/custom-android.apk" ||
		up[0].(map[string]any)["primary_source"] != "local" {
		t.Fatalf("unexpected saved android links: %v", up[0])
	}
	if up[1].(map[string]any)["local_url"] != "http://192.168.10.50:8080/pkg/musicbox-windows.zip" {
		t.Fatalf("unexpected saved windows local_url: %v", up[1])
	}

	// Persisted in server_settings table in PostgreSQL and returned to regular users.
	var count int
	if err := e.pool.QueryRow(t.Context(), `SELECT COUNT(*) FROM server_settings WHERE key = 'client_downloads'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("server_settings row count = %d err=%v", count, err)
	}
	st, _, got := doHTTP(t, e.ts.URL, http.MethodGet, "/api/v1/client-downloads", nil, userTok, nil)
	if st != http.StatusOK {
		t.Fatalf("GET after save = %d", st)
	}
	gotP := got["platforms"].([]any)
	if gotP[2].(map[string]any)["version_label"] != "1.0.0-test" {
		t.Fatalf("GET did not return persisted values: %v", got)
	}

	// Validation failures.
	cases := []struct {
		name string
		mut  func(m map[string]any)
	}{
		{"javascript scheme", func(m map[string]any) {
			m["platforms"].([]any)[0].(map[string]any)["github_url"] = "javascript:alert(1)"
		}},
		{"protocol relative URL", func(m map[string]any) {
			m["platforms"].([]any)[0].(map[string]any)["local_url"] = "//evil.example.com/a.apk"
		}},
		{"space inside URL", func(m map[string]any) {
			m["platforms"].([]any)[0].(map[string]any)["local_url"] = "/bad path.apk"
		}},
		{"both URLs empty", func(m map[string]any) {
			p := m["platforms"].([]any)[1].(map[string]any)
			p["github_url"] = ""
			p["local_url"] = ""
		}},
		{"invalid primary_source", func(m map[string]any) {
			m["platforms"].([]any)[1].(map[string]any)["primary_source"] = "ftp"
		}},
		{"unsupported ios platform", func(m map[string]any) {
			m["platforms"].([]any)[0].(map[string]any)["platform"] = "ios"
		}},
		{"duplicate platform", func(m map[string]any) {
			m["platforms"].([]any)[1].(map[string]any)["platform"] = "android"
		}},
		{"missing platform count", func(m map[string]any) {
			m["platforms"] = m["platforms"].([]any)[:2]
		}},
		{"empty title", func(m map[string]any) {
			m["platforms"].([]any)[0].(map[string]any)["title"] = ""
		}},
		{"unknown field rejected", func(m map[string]any) {
			m["unknown_field"] = true
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := clonePayloadMap(t, sampleDownloadsPayload())
			tc.mut(m)
			st, _, b := doHTTP(t, e.ts.URL, http.MethodPut, "/api/v1/admin/client-downloads", m, e.adminTok, nil)
			if st != http.StatusBadRequest {
				t.Fatalf("%s: status = %d, want 400 (body=%v)", tc.name, st, b)
			}
		})
	}

	// Empty string for one source is allowed (admin wants GitHub-only or local-only links).
	m := clonePayloadMap(t, sampleDownloadsPayload())
	m["platforms"].([]any)[0].(map[string]any)["local_url"] = ""
	m["platforms"].([]any)[0].(map[string]any)["primary_source"] = "local" // auto-falls back to github
	st, _, res := doHTTP(t, e.ts.URL, http.MethodPut, "/api/v1/admin/client-downloads", m, e.adminTok, nil)
	if st != http.StatusOK {
		t.Fatalf("allow empty single source failed: %d body=%v", st, res)
	}
	p0 := res["platforms"].([]any)[0].(map[string]any)
	if p0["local_url"] != "" || p0["primary_source"] != "github" {
		t.Fatalf("expected auto-fallback primary_source to github: %v", p0)
	}
}

func TestClientDownloadsLocalFileServing(t *testing.T) {
	dlDir := t.TempDir()
	content := bytes.Repeat([]byte("MusicBoxAPK-"), 200)
	if err := os.WriteFile(filepath.Join(dlDir, "musicbox-test.apk"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "notes.txt"), []byte("secret-not-a-package"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, ".hidden.apk"), []byte("hidden"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dlDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "sub", "inner.apk"), []byte("inner"), 0o644); err != nil {
		t.Fatal(err)
	}

	e := setupHTTPEnv(t, func(c *config.Config) { c.DownloadsDir = dlDir })

	// Public download without Authorization header (plain <a href> in browser).
	resp, body := doHTTPRaw(t, e.ts.URL, http.MethodGet, "/api/v1/client-downloads/files/musicbox-test.apk", "", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download status = %d body=%s", resp.StatusCode, body)
	}
	if !bytes.Equal(body, content) {
		t.Fatalf("downloaded content mismatch (%d bytes vs %d)", len(body), len(content))
	}
	cd := resp.Header.Get("Content-Disposition")
	if !strings.Contains(cd, "attachment") || !strings.Contains(cd, "musicbox-test.apk") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/vnd.android.package-archive" {
		t.Fatalf("Content-Type = %q", ct)
	}

	// HTTP Range supported.
	respR, bodyR := doHTTPRaw(t, e.ts.URL, http.MethodGet, "/api/v1/client-downloads/files/musicbox-test.apk", "", nil, map[string]string{"Range": "bytes=0-10"})
	if respR.StatusCode != http.StatusPartialContent || len(bodyR) != 11 {
		t.Fatalf("Range status = %d len=%d", respR.StatusCode, len(bodyR))
	}

	// Missing file -> 404; disallowed extensions/hidden names/subdirs/traversal -> 4xx and never leak bytes.
	for _, path := range []string{
		"/api/v1/client-downloads/files/missing.apk",
		"/api/v1/client-downloads/files/notes.txt",
		"/api/v1/client-downloads/files/.hidden.apk",
		"/api/v1/client-downloads/files/..%2fnotes.txt",
		"/api/v1/client-downloads/files/sub%2finner.apk",
		"/api/v1/client-downloads/files/sub",
	} {
		r, b := doHTTPRaw(t, e.ts.URL, http.MethodGet, path, "", nil, nil)
		if r.StatusCode < 400 || r.StatusCode >= 500 {
			t.Fatalf("%s status = %d (want 4xx)", path, r.StatusCode)
		}
		if bytes.Contains(b, []byte("secret-not-a-package")) || bytes.Contains(b, []byte("inner")) {
			t.Fatalf("%s leaked protected file content!", path)
		}
	}
}
