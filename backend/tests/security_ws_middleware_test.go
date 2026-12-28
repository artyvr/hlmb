package tests

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/musicbox/hlmb/backend/internal/config"
)

func TestProxyIPRateLimitAndInMemoryAuthLimit(t *testing.T) {
	// 1. Untrusted peer CANNOT spoof client IP to bypass DB failed-login rate limit (MaxLoginAttempts=3).
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.TrustedProxy = false
		c.MaxLoginAttempts = 3
		c.LoginRateWindow = 15 * time.Minute
		c.AuthRateLimitPerMin = 500 // high so in-memory limiter doesn't mask DB limit
	})
	base := env.ts.URL
	// 3 failed attempts with DIFFERENT spoofed X-Real-IP and X-Forwarded-For for DIFFERENT usernames.
	for i := 0; i < 3; i++ {
		st, _, _ := doHTTP(t, base, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"username": fmt.Sprintf("user-%d", i), "password": "wrong-password",
		}, "", map[string]string{
			"X-Real-IP":       fmt.Sprintf("203.0.113.%d", 10+i),
			"X-Forwarded-For": fmt.Sprintf("198.51.100.%d", 20+i),
		})
		if st != 401 {
			t.Fatalf("failed login %d status = %d, want 401", i, st)
		}
	}
	// 4th attempt from same REAL peer IP (127.0.0.1 on loopback) with yet another spoofed header -> 429.
	st, hdr, eb := doHTTP(t, base, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "brand-new-username", "password": "whatever-pass",
	}, "", map[string]string{"X-Real-IP": "203.0.113.250", "X-Forwarded-For": "203.0.113.251"})
	if st != 429 || eb["error"].(map[string]any)["code"] != "too_many_requests" {
		t.Errorf("spoofed X-Real-IP bypassed DB rate limit: status=%d body=%v", st, eb)
	}
	if hdr.Get("Retry-After") == "" {
		t.Error("429 response missing Retry-After header")
	}

	// Verify auth_login_attempts recorded IP 127.0.0.1 (not spoofed).
	var spoofedRows int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM auth_login_attempts WHERE ip::text LIKE '203.0.113.%'`).Scan(&spoofedRows)
	if spoofedRows != 0 {
		t.Errorf("found %d attempt rows with spoofed IP", spoofedRows)
	}

	// 2. Trusted proxy WITH peer inside TrustedProxyCIDRs DOES honor X-Real-IP.
	env2 := setupHTTPEnv(t, func(c *config.Config) {
		c.TrustedProxy = true
		c.TrustedProxyCIDRs = []string{"127.0.0.1/32"} // loopback peer trusted
		c.MaxLoginAttempts = 3
		c.LoginRateWindow = 15 * time.Minute
		c.AuthRateLimitPerMin = 500
	})
	base2 := env2.ts.URL
	// Use different X-Real-IP per failed attempt -> real DB IP limit for single IP NOT tripped (count per IP=1).
	for i := 0; i < 5; i++ {
		st, _, _ := doHTTP(t, base2, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"username": fmt.Sprintf("uniqueuser-%d", i), "password": "wrong-password",
		}, "", map[string]string{"X-Real-IP": fmt.Sprintf("203.0.113.%d", 100+i)})
		if st != 401 {
			t.Fatalf("trusted proxy distinct IPs attempt %d status = %d, want 401", i, st)
		}
	}
	// Same X-Real-IP repeated 3 times -> next one 429 (proves X-Real-IP reached DB checkRateLimit).
	for i := 0; i < 3; i++ {
		st, _, _ := doHTTP(t, base2, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"username": "repeat-spoof-target", "password": "wrong-password",
		}, "", map[string]string{"X-Real-IP": "198.51.100.77"})
		if st != 401 {
			t.Fatalf("trusted X-Real-IP attempt %d status = %d, want 401", i, st)
		}
	}
	st, _, _ = doHTTP(t, base2, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "repeat-spoof-target", "password": "wrong-password",
	}, "", map[string]string{"X-Real-IP": "198.51.100.77"})
	if st != 429 {
		t.Errorf("repeated same X-Real-IP should hit IP rate limit: status = %d, want 429", st)
	}

	// 3. In-memory per-IP AuthRateLimitPerMin limiter on login/register/refresh -> 429 + Retry-After JSON.
	env3 := setupHTTPEnv(t, func(c *config.Config) {
		c.AuthRateLimitPerMin = 5 // 1 slot already used by setup admin login, 4 left
	})
	base3 := env3.ts.URL
	// 4 requests to login (all fail 401) consume the 4 per-minute slots for client IP.
	for i := 0; i < 4; i++ {
		st, _, _ := doHTTP(t, base3, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"username": "rluser", "password": "wrongpass",
		}, "", nil)
		if st != 401 {
			t.Fatalf("in-mem pre-limit request %d = %d, want 401", i, st)
		}
	}
	// 5th request on /auth/register (shared per-IP auth bucket) -> 429 from in-memory limiter.
	st, hdr, eb = doHTTP(t, base3, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "rluser2", "password": "password-123",
	}, "", nil)
	if st != 429 || hdr.Get("Retry-After") == "" || eb["error"].(map[string]any)["code"] != "too_many_requests" {
		t.Errorf("in-memory auth rate limit = %d hdr=%v body=%v, want 429 too_many_requests + Retry-After", st, hdr, eb)
	}
	// 6th on /auth/refresh also 429 (limiter precedes handler).
	st, _, _ = doHTTP(t, base3, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": "x"}, "", nil)
	if st != 429 {
		t.Errorf("refresh after in-memory rate limit = %d, want 429", st)
	}
}

func TestSecurityHeadersHSTSAndCORS(t *testing.T) {
	// Plain HTTP server with TrustedProxy enabled and loopback in default CIDRs.
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.TrustedProxy = true
		c.CORSOrigins = []string{"https://web.example"}
	})
	base := env.ts.URL

	st, hdr, _ := doHTTP(t, base, http.MethodGet, "/healthz", nil, "", nil)
	if st != 200 {
		t.Fatalf("healthz = %d", st)
	}
	for _, k := range []string{
		"X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy",
		"Permissions-Policy", "Content-Security-Policy",
	} {
		if hdr.Get(k) == "" {
			t.Errorf("missing security header %s", k)
		}
	}
	if hdr.Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Errorf("default CORP = %q, want same-origin", hdr.Get("Cross-Origin-Resource-Policy"))
	}
	if hdr.Get("Strict-Transport-Security") != "" {
		t.Error("HSTS must not be sent on plain HTTP without X-Forwarded-Proto https")
	}

	// X-Forwarded-Proto https from trusted peer -> HSTS set.
	_, hdrF, _ := doHTTP(t, base, http.MethodGet, "/healthz", nil, "", map[string]string{"X-Forwarded-Proto": "https"})
	if hdrF.Get("Strict-Transport-Security") == "" {
		t.Error("expected HSTS header for trusted X-Forwarded-Proto: https")
	}

	// CORS preflight from disallowed origin -> 403 JSON, no ACAO, Vary: Origin.
	st, hdr, body := doHTTP(t, base, http.MethodOptions, "/api/v1/tracks", nil, "", map[string]string{
		"Origin":                        "https://evil.example",
		"Access-Control-Request-Method": "GET",
	})
	if st != 403 || hdr.Get("Access-Control-Allow-Origin") != "" || hdr.Get("Vary") != "Origin" || body["error"] == nil {
		t.Errorf("disallowed preflight = %d hdr=%v body=%v", st, hdr, body)
	}
	// Allowed origin preflight -> 204 + ACAO.
	st, hdr, _ = doHTTP(t, base, http.MethodOptions, "/api/v1/tracks", nil, "", map[string]string{
		"Origin": "https://web.example",
	})
	if st != 204 || hdr.Get("Access-Control-Allow-Origin") != "https://web.example" {
		t.Errorf("allowed preflight = %d hdr=%v", st, hdr)
	}

	// HTTPS server (httptest.NewTLSServer) -> HSTS header on r.TLS != nil.
	tlsSrv := httptest.NewTLSServer(env.srv.NewRouter())
	defer tlsSrv.Close()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp, err := client.Get(tlsSrv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.Header.Get("Strict-Transport-Security") == "" {
		t.Error("missing HSTS on direct HTTPS connection")
	}
}

func TestCoversAndTraversalRawHTTP(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	coverName, err := env.srv.Covers.Store([]byte("fake-png-bytes-for-test"), "png")
	if err != nil {
		t.Fatal(err)
	}
	base := env.ts.URL

	// GET cover unauthenticated -> 200, image/png, immutable cache, cross-origin CORP, nosniff.
	resp, raw := doHTTPRaw(t, base, http.MethodGet, "/api/v1/covers/"+coverName, "", nil, nil)
	if resp.StatusCode != 200 || string(raw) != "fake-png-bytes-for-test" {
		t.Fatalf("cover GET = %d body=%q", resp.StatusCode, raw)
	}
	if resp.Header.Get("Content-Type") != "image/png" ||
		resp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		resp.Header.Get("Cross-Origin-Resource-Policy") != "cross-origin" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("cover headers mismatch: %v", resp.Header)
	}

	// HEAD cover -> 200, headers match, zero body.
	headResp, headRaw := doHTTPRaw(t, base, http.MethodHead, "/api/v1/covers/"+coverName, "", nil, nil)
	if headResp.StatusCode != 200 || len(headRaw) != 0 || headResp.Header.Get("Content-Type") != "image/png" {
		t.Errorf("cover HEAD = %d len=%d hdr=%v", headResp.StatusCode, len(headRaw), headResp.Header)
	}

	// Invalid names & traversal variants (including raw TCP encoded slash /%2e%2e) -> 400 or 404, never 200.
	for _, p := range []string{
		"/api/v1/covers/not-a-hash.jpg",
		"/api/v1/covers/" + strings.ToUpper(coverName), // uppercase hex rejected by coverNameRE
		"/api/v1/covers/..%2f..%2fetc%2fpasswd",
		"/api/v1/covers/%2e%2e%2f%2e%2e%2fetc%2fpasswd",
		"/api/v1/covers/..%5c..%5cetc%5cpasswd",
	} {
		st := rawHTTPStatus(t, env.ts.URL, p)
		if st != 400 && st != 404 {
			t.Errorf("cover traversal path %s status = %d, want 400 or 404", p, st)
		}
	}
	// Nonexistent valid-format hash -> 404 JSON.
	missingName := strings.Repeat("0", 64) + ".png"
	st, _, eb := doHTTP(t, base, http.MethodGet, "/api/v1/covers/"+missingName, nil, "", nil)
	if st != 404 || eb["error"].(map[string]any)["code"] != "not_found" {
		t.Errorf("missing cover = %d %v, want 404 not_found", st, eb)
	}
}

// rawHTTPStatus sends a raw HTTP/1.1 GET request line over TCP so URL normalization never rewrites paths.
func rawHTTPStatus(t *testing.T, serverURL, rawPath string) int {
	t.Helper()
	u, _ := url.Parse(serverURL)
	conn, err := net.DialTimeout("tcp", u.Host, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", rawPath, u.Host)
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("raw HTTP read status line: %v", err)
	}
	var proto string
	var code int
	if _, err := fmt.Sscanf(line, "%s %d", &proto, &code); err != nil {
		t.Fatalf("parse status line %q: %v", line, err)
	}
	return code
}

func TestMetricsEndpointLiveAndWS101Label(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL
	// Hit an endpoint to create request counters.
	_, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/users/me", nil, env.adminTok, nil)

	// Connect a WS client so 101 Switching Protocols is observed (code="101").
	conn := dialWSTest(t, base, "/api/v1/ws", env.adminTok, nil)
	conn.close()

	// Server middleware records HTTP status 101 in defer AFTER the WS handler loop
	// exits on connection close. Poll /metrics until that asynchronous observation
	// lands instead of assuming it is visible immediately after client Close().
	var text string
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, raw := doHTTPRaw(t, base, http.MethodGet, "/metrics", "", nil, nil)
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
			t.Fatalf("/metrics = %d ct=%s", resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		text = string(raw)
		if strings.Contains(text, `code="101"`) || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, want := range []string{
		"musicbox_http_requests_total{", `method="GET"`, `code="101"`,
		"musicbox_http_request_duration_seconds_sum", "musicbox_http_request_duration_seconds_count",
		"musicbox_active_streams", "musicbox_active_transcodes", "musicbox_ws_clients",
		"musicbox_scan_running", "musicbox_db_pool_acquired_conns", "musicbox_db_pool_idle_conns",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("live /metrics missing %q", want)
		}
	}
}

// --- WebSocket integration helpers ---

type wsClient struct {
	conn *websocket.Conn
	mu   sync.Mutex
	evs  []map[string]any
	done chan struct{}
}

func dialWSTest(t *testing.T, httpBase, pathWithQuery, bearerToken string, originHdr *string) *wsClient {
	t.Helper()
	u := "ws" + strings.TrimPrefix(httpBase, "http") + pathWithQuery
	hdr := http.Header{}
	if bearerToken != "" {
		hdr.Set("Authorization", "Bearer "+bearerToken)
	}
	if originHdr != nil {
		hdr.Set("Origin", *originHdr)
	}
	conn, resp, err := websocket.DefaultDialer.Dial(u, hdr)
	if err != nil {
		if resp != nil {
			t.Fatalf("WS dial failed: %v (HTTP %d)", err, resp.StatusCode)
		}
		t.Fatalf("WS dial failed: %v", err)
	}
	c := &wsClient{conn: conn, done: make(chan struct{})}
	go func() {
		defer close(c.done)
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var ev map[string]any
			if err := json.Unmarshal(data, &ev); err == nil {
				c.mu.Lock()
				c.evs = append(c.evs, ev)
				c.mu.Unlock()
			}
		}
	}()
	return c
}

func (c *wsClient) close() {
	_ = c.conn.Close()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
	}
}

func (c *wsClient) snapshotTypes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.evs))
	for _, ev := range c.evs {
		t, _ := ev["type"].(string)
		out = append(out, t)
	}
	return out
}

func (c *wsClient) snapshot() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]map[string]any, len(c.evs))
	copy(out, c.evs)
	return out
}

func (c *wsClient) waitForType(eventType string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, t := range c.snapshotTypes() {
			if t == eventType {
				return true
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	return false
}

func (c *wsClient) expectClosedWithin(t *testing.T, timeout time.Duration) {
	t.Helper()
	select {
	case <-c.done:
	case <-time.After(timeout):
		t.Fatal("expected WS connection to be closed by server, still open")
	}
}

func TestWSAuthOriginsAndPerUserEventIsolation(t *testing.T) {
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.CORSOrigins = nil // same-origin only for browser Origin; native no-Origin allowed
	})
	base := env.ts.URL
	_, tokA, _ := env.createUser(t, "wsusera", "password-a-123")
	loginA2 := loginHTTP(t, base, "wsusera", "password-a-123")
	tokA2 := tokenOf(loginA2, "access_token")
	_, tokB, _ := env.createUser(t, "wsuserb", "password-b-123")

	// Auth: Bearer header works; ?token=<access JWT> works (only when no Bearer header); HMAC stream token in ?token= rejected.
	// Issue stream token first (needs track -> insert root+track via SQL).
	rootID := createLibraryRootRow(t, env.pool, t.TempDir())
	tid := seedCatalogRows(t, env.pool, rootID, []seedTrackSpec{{Title: "WS Song", Artist: "W", Album: "WA"}})[0]
	_, _, tokResp := doHTTP(t, base, http.MethodPost, "/api/v1/tracks/"+tid.String()+"/stream-token", nil, tokA, nil)
	hmacStreamTok := tokResp["token"].(string)

	// ?token= HMAC stream token on /ws -> 401 during handshake (dial fails).
	u := "ws" + strings.TrimPrefix(base, "http") + "/api/v1/ws?token=" + url.QueryEscape(hmacStreamTok)
	_, resp, err := websocket.DefaultDialer.Dial(u, nil)
	if err == nil {
		t.Error("HMAC stream token accepted on /ws?token=")
		if resp != nil {
			_ = resp.Body.Close()
		}
	} else if resp != nil && resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("/ws with HMAC query token HTTP status = %d, want 401", resp.StatusCode)
	}
	// Unauthenticated /ws -> 401.
	_, respU, errU := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/api/v1/ws", nil)
	if errU == nil || respU == nil || respU.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated /ws should fail 401, got resp=%+v err=%v", respU, errU)
	}

	// Origin policy when CORSOrigins empty: same-origin allowed, evil cross-origin rejected.
	sameOrigin := base // http://127.0.0.1:port matches Host
	connSO := dialWSTest(t, base, "/api/v1/ws", tokA, &sameOrigin)
	connSO.close()

	connB0 := dialWSTest(t, base, "/api/v1/ws", tokB, nil)
	connB0.close()

	// Connect A (Bearer header), A2 (?token= access JWT), B (Bearer header) — all with no Origin (native).
	a := dialWSTest(t, base, "/api/v1/ws", tokA, nil)
	defer a.close()
	a2 := dialWSTest(t, base, "/api/v1/ws?token="+url.QueryEscape(tokA2), "", nil)
	defer a2.close()
	b := dialWSTest(t, base, "/api/v1/ws", tokB, nil)
	defer b.close()

	// Give all three connections time to complete server-side registration.
	time.Sleep(200 * time.Millisecond)
	if got := env.srv.WS.ClientCount(); got != 3 {
		t.Fatalf("hub ClientCount = %d, want 3", got)
	}

	// A favorites -> A and A2 receive favorites.updated; B does NOT.
	st, _, _ := doHTTP(t, base, http.MethodPost, "/api/v1/favorites", map[string]any{"item_type": "track", "item_id": tid.String()}, tokA, nil)
	if st != 204 {
		t.Fatalf("add favorite = %d", st)
	}
	// A private playlist create -> A, A2 receive playlist.updated; B does NOT.
	st, _, pl := doHTTP(t, base, http.MethodPost, "/api/v1/playlists", map[string]any{"name": "A Secret WS Playlist"}, tokA, nil)
	if st != 201 {
		t.Fatalf("create playlist = %d", st)
	}
	plA := pl["id"].(string)
	// A settings update -> A, A2 receive user.settings.updated; B does NOT.
	st, _, _ = doHTTP(t, base, http.MethodPatch, "/api/v1/users/me", map[string]any{"settings": map[string]any{"volume": 0.33}}, tokA, nil)
	if st != 200 {
		t.Fatalf("patch settings = %d", st)
	}

	// Global library.root.updated without absolute path -> ALL receive (including B).
	// Use store.CreateRoot via admin HTTP on temp dir.
	tmpRootDir := t.TempDir()
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/roots", map[string]any{"path": tmpRootDir, "label": "WSRoot"}, env.adminTok, nil)
	if st != 201 {
		t.Fatalf("create root = %d", st)
	}

	// Allow event delivery & drain window to confirm B does NOT receive A's events.
	time.Sleep(400 * time.Millisecond)

	for _, cl := range []*wsClient{a, a2} {
		types := strings.Join(cl.snapshotTypes(), ",")
		if !strings.Contains(types, "favorites.updated") || !strings.Contains(types, "playlist.updated") || !strings.Contains(types, "user.settings.updated") {
			t.Errorf("user A client missing expected events: %v", cl.snapshotTypes())
		}
	}
	bTypes := b.snapshotTypes()
	for _, bt := range bTypes {
		if bt == "favorites.updated" || bt == "playlist.updated" || bt == "user.settings.updated" {
			t.Errorf("user B received private user-scoped WS event %q (events=%v)", bt, bTypes)
		}
	}

	// Inspect specific payloads: favorites user_id, settings merged, root payload WITHOUT path.
	foundSettings := false
	for _, ev := range a.snapshot() {
		switch ev["type"] {
		case "favorites.updated":
			p := ev["payload"].(map[string]any)
			if p["user_id"] == nil {
				t.Errorf("favorites.updated payload missing user_id: %v", p)
			}
		case "user.settings.updated":
			p := ev["payload"].(map[string]any)
			settings := p["settings"].(map[string]any)
			if settings["volume"].(float64) != 0.33 {
				t.Errorf("user.settings.updated merged settings wrong: %v", settings)
			}
			foundSettings = true
		}
	}
	if !foundSettings {
		t.Error("user.settings.updated event not found on A")
	}
	foundRootNoPath := false
	for _, ev := range b.snapshot() {
		if ev["type"] == "library.root.updated" {
			p := ev["payload"].(map[string]any)
			if _, hasPath := p["path"]; hasPath {
				t.Errorf("library.root.updated leaked absolute path to non-admin: %v", p)
			}
			if p["id"] == nil || p["label"] != "WSRoot" || p["is_enabled"] != true {
				t.Errorf("library.root.updated payload wrong: %v", p)
			}
			foundRootNoPath = true
		}
	}
	if !foundRootNoPath {
		t.Error("B did not receive global library.root.updated")
	}
	_ = plA
}

func TestWSScanEventsOrderAndSessionRevocationClose(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL
	musicDir := t.TempDir()
	makeRealWAV(t, filepath.Join(musicDir, "A", "01.wav"), "0.4", "440")
	makeRealWAV(t, filepath.Join(musicDir, "A", "02.wav"), "0.4", "550")

	// Create root via API.
	_, _, rootBody := doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/roots", map[string]any{"path": musicDir, "label": "ScanRoot"}, env.adminTok, nil)
	rootID := rootBody["id"].(string)

	uid, tokB, _ := env.createUser(t, "scanlistener", "scan-pass-123")
	b := dialWSTest(t, base, "/api/v1/ws", tokB, nil)
	defer b.close()
	time.Sleep(150 * time.Millisecond)

	// Trigger scan synchronously over HTTP (with unique root_id to avoid other scans).
	st, _, scanResp := doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/scan", map[string]any{"root_id": rootID}, env.adminTok, nil)
	if st != 200 || scanResp["status"] != "completed" {
		t.Fatalf("scan = %d %v", st, scanResp)
	}

	if !b.waitForType("library.scan.completed", 4*time.Second) {
		t.Fatalf("missing library.scan.completed event, got %v", b.snapshotTypes())
	}
	// Give legacy alias finished time to arrive.
	_ = b.waitForType("library.scan.finished", 2*time.Second)

	// Verify ordering: library.scan.started index < completed index AND < finished index.
	events := b.snapshot()
	idxStarted, idxCompleted, idxFinished := -1, -1, -1
	for i, ev := range events {
		switch ev["type"] {
		case "library.scan.started":
			if idxStarted == -1 {
				idxStarted = i
			}
		case "library.scan.completed":
			if idxCompleted == -1 {
				idxCompleted = i
			}
		case "library.scan.finished":
			if idxFinished == -1 {
				idxFinished = i
			}
		}
	}
	if idxStarted == -1 || idxCompleted == -1 || idxFinished == -1 || !(idxStarted < idxCompleted && idxStarted < idxFinished) {
		t.Fatalf("scan event ordering wrong: started=%d completed=%d finished=%d (all events=%v)", idxStarted, idxCompleted, idxFinished, events)
	}

	// Session revocation by logout closes WS immediately via hook.
	userLogin := loginHTTP(t, base, "scanlistener", "scan-pass-123")
	tokLogout := tokenOf(userLogin, "access_token")
	cLogout := dialWSTest(t, base, "/api/v1/ws", tokLogout, nil)
	time.Sleep(150 * time.Millisecond)
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/auth/logout", nil, tokLogout, nil)
	if st != 204 {
		t.Fatalf("logout = %d", st)
	}
	cLogout.expectClosedWithin(t, 3*time.Second)
	_ = uid

	// Admin revoking a session closes its WS immediately.
	adminLogin := loginHTTP(t, base, "scanlistener", "scan-pass-123")
	tokAdminRev := tokenOf(adminLogin, "access_token")
	sid := tokenOf(adminLogin, "session_id")
	cAdminRev := dialWSTest(t, base, "/api/v1/ws", tokAdminRev, nil)
	time.Sleep(150 * time.Millisecond)
	st, _, _ = doHTTP(t, base, http.MethodDelete, "/api/v1/admin/sessions/"+sid, nil, env.adminTok, nil)
	if st != 204 {
		t.Fatalf("admin revoke session = %d", st)
	}
	cAdminRev.expectClosedWithin(t, 3*time.Second)

	// Change-password closes all user's WS sessions.
	pwLogin := loginHTTP(t, base, "scanlistener", "scan-pass-123")
	tokPW := tokenOf(pwLogin, "access_token")
	cPW := dialWSTest(t, base, "/api/v1/ws", tokPW, nil)
	time.Sleep(150 * time.Millisecond)
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/auth/change-password", map[string]any{
		"current_password": "scan-pass-123", "new_password": "scan-pass-456-new",
	}, tokPW, nil)
	if st != 204 {
		t.Fatalf("change password = %d", st)
	}
	cPW.expectClosedWithin(t, 3*time.Second)
}

func TestWSOriginPolicyVariantsAndMaxClients(t *testing.T) {
	// Explicit CORS origins list: only exact listed allowed.
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.CORSOrigins = []string{"https://allowed.example"}
	})
	base := env.ts.URL
	allowed := "https://allowed.example"
	evil := "https://evil.example"
	c1 := dialWSTest(t, base, "/api/v1/ws", env.adminTok, &allowed)
	c1.close()

	// Evil origin -> 403 handshake rejection.
	hdr := http.Header{"Origin": {evil}, "Authorization": {"Bearer " + env.adminTok}}
	_, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/api/v1/ws", hdr)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("expected 403 for disallowed WS origin, got resp=%+v err=%v", resp, err)
	}

	// Wildcard "*" allows explicit opt-in origin.
	env2 := setupHTTPEnv(t, func(c *config.Config) {
		c.CORSOrigins = []string{"*"}
	})
	evilC := dialWSTest(t, env2.ts.URL, "/api/v1/ws", env2.adminTok, &evil)
	evilC.close()

	// WSMaxClients cap: with WSMaxClients=2 and 2 connected clients, 3rd gets 503.
	env3 := setupHTTPEnv(t, func(c *config.Config) {
		c.WSMaxClients = 2
	})
	cA := dialWSTest(t, env3.ts.URL, "/api/v1/ws", env3.adminTok, nil)
	defer cA.close()
	// Second user token for second client.
	_, tokU, _ := env3.createUser(t, "ws2user", "password-12345")
	cB := dialWSTest(t, env3.ts.URL, "/api/v1/ws", tokU, nil)
	defer cB.close()
	time.Sleep(150 * time.Millisecond)

	hdr3 := http.Header{"Authorization": {"Bearer " + env3.adminTok}}
	_, resp3, err3 := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(env3.ts.URL, "http")+"/api/v1/ws", hdr3)
	if err3 == nil {
		t.Error("3rd WS client connected above WSMaxClients=2")
	} else if resp3 != nil && resp3.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("3rd WS client rejection status = %d, want 503", resp3.StatusCode)
	}
}
