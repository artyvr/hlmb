package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/catalog"
	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/content"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/library"
	"github.com/musicbox/hlmb/backend/internal/user"
)

func TestStatusWriterSemantics(t *testing.T) {
	rec := httptest.NewRecorder()
	sw := &statusWriter{ResponseWriter: rec, status: http.StatusOK}
	sw.WriteHeader(http.StatusPartialContent)
	sw.WriteHeader(http.StatusInternalServerError) // must be ignored
	if sw.status != http.StatusPartialContent || !sw.wroteHeader || rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d rec=%d", sw.status, rec.Code)
	}
	n, err := sw.Write([]byte("hello"))
	if err != nil || n != 5 || sw.bytes != 5 {
		t.Fatalf("Write = %d, %v bytes=%d", n, err, sw.bytes)
	}
	sw.Flush()
	if !rec.Flushed {
		t.Error("Flush not propagated")
	}
	if sw.Unwrap() != rec {
		t.Error("Unwrap mismatch")
	}

	// Implicit 200 + ReadFrom.
	rec2 := httptest.NewRecorder()
	sw2 := &statusWriter{ResponseWriter: rec2, status: http.StatusOK}
	copied, err := sw2.ReadFrom(bytes.NewBufferString("0123456789"))
	if err != nil || copied != 10 || sw2.status != http.StatusOK || sw2.bytes != 10 || rec2.Body.String() != "0123456789" {
		t.Fatalf("ReadFrom = %d err=%v status=%d body=%q", copied, err, sw2.status, rec2.Body.String())
	}

	// Informational 103 does not lock in status; 101 via Hijack sets 101.
	rec3 := httptest.NewRecorder()
	sw3 := &statusWriter{ResponseWriter: rec3, status: http.StatusOK}
	sw3.WriteHeader(103)
	if sw3.wroteHeader {
		t.Error("103 should not mark wroteHeader")
	}
	sw3.WriteHeader(200)
	if sw3.status != 200 {
		t.Errorf("status after 103 then 200 = %d", sw3.status)
	}
}

func TestStatusWriterServeContentOverRealHTTP(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("Accept-Ranges", "bytes")
		http.ServeContent(sw, r, "test.wav", time.Now(), bytes.NewReader(payload))
	}))
	defer srv.Close()

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req, _ := http.NewRequest(method, srv.URL, nil)
		req.Header.Set("Range", "bytes=16-47")
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Range") != "bytes 16-47/1024" {
			t.Fatalf("%s status=%d cr=%s", method, resp.StatusCode, resp.Header.Get("Content-Range"))
		}
		if method == http.MethodHead {
			if len(b) != 0 {
				t.Errorf("HEAD returned body of %d bytes", len(b))
			}
		} else if !bytes.Equal(b, payload[16:48]) {
			t.Errorf("range body mismatch: %q", b)
		}
	}
}

func TestProxyIPMiddlewareAndHSTS(t *testing.T) {
	s := &Server{Config: config.Config{TrustedProxy: true}}
	prefixes, err := config.ParseProxyPrefixes([]string{"10.0.0.0/8", "127.0.0.0/8", "::1/128"})
	if err != nil {
		t.Fatal(err)
	}

	handler := proxyIPMiddleware(prefixes, true)(securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ip": clientIP(r, s.Config.TrustedProxy), "remote": r.RemoteAddr})
	})))

	cases := []struct {
		name     string
		remote   string
		realIP   string
		xff      string
		xfProto  string
		wantIP   string
		wantHSTS bool
	}{
		{"untrusted peer ignores spoofed headers", "203.0.113.9:5555", "1.2.3.4", "5.6.7.8", "https", "203.0.113.9", false},
		{"trusted proxy uses X-Real-IP", "10.1.2.3:4444", "198.51.100.7", "192.0.2.99", "https", "198.51.100.7", true},
		{"trusted proxy falls back to first valid XFF", "10.1.2.3:4444", "garbage", "junk, 192.0.2.55, 10.0.0.1", "", "192.0.2.55", false},
		{"trusted proxy invalid headers ignored", "127.0.0.1:1234", "bad", "also-bad", "https, http", "127.0.0.1", true}, // X-Forwarded-Proto first token https from trusted proxy
		{"X-Forwarded-Proto non-https no HSTS", "127.0.0.1:1234", "", "", "http", "127.0.0.1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://example.test/healthz", nil)
			req.RemoteAddr = tc.remote
			if tc.realIP != "" {
				req.Header.Set("X-Real-IP", tc.realIP)
			}
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if tc.xfProto != "" {
				req.Header.Set("X-Forwarded-Proto", tc.xfProto)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			var body map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if body["ip"] != tc.wantIP {
				t.Errorf("client ip = %v, want %s (body=%v)", body["ip"], tc.wantIP, body)
			}
			gotHSTS := rec.Header().Get("Strict-Transport-Security") != ""
			if gotHSTS != tc.wantHSTS {
				t.Errorf("HSTS = %v, want %v", gotHSTS, tc.wantHSTS)
			}
		})
	}

	// disabled proxy middleware ignores headers even from trusted IP.
	disHandler := proxyIPMiddleware(prefixes, false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(clientIP(r, false)))
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.1.1.1:9999"
	req.Header.Set("X-Real-IP", "8.8.8.8")
	rec := httptest.NewRecorder()
	disHandler.ServeHTTP(rec, req)
	if rec.Body.String() != "10.1.1.1" {
		t.Errorf("disabled proxy middleware used X-Real-IP: %q", rec.Body.String())
	}

	// Security headers & CORP on covers vs normal routes.
	for path, wantCORP := range map[string]string{"/api/v1/tracks": "same-origin", "/api/v1/covers/abc.png": "cross-origin"} {
		r := httptest.NewRecorder()
		securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })).
			ServeHTTP(r, httptest.NewRequest(http.MethodGet, path, nil))
		h := r.Header()
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" ||
			h.Get("Referrer-Policy") != "no-referrer" || h.Get("Permissions-Policy") == "" ||
			h.Get("Content-Security-Policy") == "" || h.Get("Cross-Origin-Resource-Policy") != wantCORP {
			t.Errorf("headers mismatch for %s: %+v", path, h)
		}
	}
}

func TestCORSPolicyComprehensive(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	mw := corsMiddleware([]string{"https://app.example"})(next)

	// Allowed preflight -> 204 with CORS headers and Vary.
	r := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/tracks", nil)
	req.Header.Set("Origin", "https://app.example")
	req.Header.Set("Access-Control-Request-Headers", "Authorization, X-Custom")
	mw.ServeHTTP(r, req)
	if r.Code != 204 || r.Header().Get("Access-Control-Allow-Origin") != "https://app.example" || r.Header().Get("Vary") != "Origin" {
		t.Fatalf("allowed preflight = %d headers=%v", r.Code, r.Header())
	}

	// Disallowed preflight -> 403 JSON, NO ACAO.
	r = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodOptions, "/api/v1/tracks", nil)
	req.Header.Set("Origin", "https://evil.example")
	mw.ServeHTTP(r, req)
	if r.Code != 403 || r.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed preflight = %d headers=%v", r.Code, r.Header())
	}
	var eb ErrorBody
	if err := json.Unmarshal(r.Body.Bytes(), &eb); err != nil || eb.Error.Code != "forbidden" {
		t.Errorf("disallowed preflight body not uniform JSON: %s", r.Body.String())
	}
	if r.Header().Get("Vary") != "Origin" {
		t.Error("missing Vary: Origin")
	}

	// Wildcard allowAll echoes origin with 204.
	r = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodOptions, "/api/v1/tracks", nil)
	req.Header.Set("Origin", "https://anything.example")
	corsMiddleware([]string{"*"})(next).ServeHTTP(r, req)
	if r.Code != 204 || r.Header().Get("Access-Control-Allow-Origin") != "https://anything.example" {
		t.Errorf("wildcard CORS failed: %d %v", r.Code, r.Header())
	}

	// Empty CORS origins: same-origin preflight allowed, cross-origin preflight 403.
	emptyMW := corsMiddleware(nil)(next)
	r = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodOptions, "/api/v1/tracks", nil)
	req.Host = "music.example:8080"
	req.Header.Set("Origin", "http://music.example:8080")
	emptyMW.ServeHTTP(r, req)
	if r.Code != 204 {
		t.Errorf("same-origin preflight with empty CORS origins = %d, want 204", r.Code)
	}
	r = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodOptions, "/api/v1/tracks", nil)
	req.Host = "music.example:8080"
	req.Header.Set("Origin", "http://evil.example")
	emptyMW.ServeHTTP(r, req)
	if r.Code != 403 {
		t.Errorf("cross-origin preflight with empty CORS origins = %d, want 403", r.Code)
	}

	// Same-origin normalization edge cases.
	if !isSameWebOrigin("https://Example.com", "example.com", "https") {
		t.Error("default https port normalization failed")
	}
	if isSameWebOrigin("https://example.com:444", "example.com", "https") {
		t.Error("non-default port should not match")
	}
	if !isSameWebOrigin("http://[::1]:8080", "[::1]:8080", "http") {
		t.Error("IPv6 host normalization failed")
	}
}

func TestRateLimiterUnit(t *testing.T) {
	l := newIPRateLimiter(3, time.Minute)
	now := time.Now()
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		ok, _ := l.allow("1.2.3.4")
		if !ok {
			t.Fatalf("request %d should be allowed", i+1)
		}
	}
	ok, retry := l.allow("1.2.3.4")
	if ok || retry < 1 || retry > 60 {
		t.Fatalf("4th request should be limited with 1..60s retry, got ok=%v retry=%d", ok, retry)
	}
	// Different IP unaffected.
	if ok, _ := l.allow("5.6.7.8"); !ok {
		t.Error("other IP should not be limited")
	}
	// Window rollover resets bucket.
	now = now.Add(61 * time.Second)
	if ok, _ := l.allow("1.2.3.4"); !ok {
		t.Error("request after window rollover should be allowed")
	}

	// Bounded map eviction.
	l2 := newIPRateLimiter(100, time.Minute)
	l2.maxKeys = 50
	for i := 0; i < 500; i++ {
		l2.allow(net.JoinHostPort("10.0.0.1", strings.Repeat("", 1)) + ":" + strings.Repeat("x", 0) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + "key" + string(rune(i%100+33)))
	}
	l2.mu.Lock()
	sz := len(l2.buckets)
	l2.mu.Unlock()
	if sz > 60 {
		t.Errorf("rate limiter map not bounded: size=%d", sz)
	}

	// Middleware returns 429 + Retry-After JSON.
	s := &Server{Config: config.Config{AuthRateLimitPerMin: 2}}
	mw := s.authRateLimit(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "203.0.113.5:1234"
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("req %d code = %d", i, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "too_many_requests") {
		t.Fatalf("rate limited response = %d headers=%v body=%s", rec.Code, rec.Header(), rec.Body.String())
	}
}

func TestHandleServiceErrorMapping(t *testing.T) {
	s := &Server{}
	cases := []struct {
		err      error
		wantCode int
		wantStr  string
	}{
		{wrapValidation("title too long"), 400, `"code":"validation_error"`},
		{auth.ErrValidation, 400, "validation_error"},
		{content.ErrValidation, 400, "validation_error"},
		{library.ErrValidation, 400, "validation_error"},
		{catalog.ErrInvalidFilter, 400, "validation_error"},
		{auth.ErrInvalidCredentials, 401, "invalid_credentials"},
		{auth.ErrInvalidToken, 401, "invalid_token"},
		{auth.ErrTooManyRequests, 429, "too_many_requests"},
		{auth.ErrRegistrationDisabled, 403, "registration_disabled"},
		{content.ErrForbidden, 403, "forbidden"},
		{library.ErrNotFound, 404, "not_found"},
		{catalog.ErrInvalidCursor, 400, "validation_error"},
		{user.ErrConflict, 409, "username_taken"},
		{library.ErrConflict, 409, "conflict"},
		{library.ErrScanInProgress, 409, "conflict"},
		{library.ErrInvalidPath, 400, "validation_error"},
		{library.ErrManagerClosed, 503, "service_unavailable"},
		{context.DeadlineExceeded, 504, "request_timeout"},
		{context.Canceled, 408, "request_canceled"},
		{&pgconn.PgError{Code: "23505", Message: "duplicate key value violates unique constraint secret_index"}, 409, `"code":"conflict"`},
		{&pgconn.PgError{Code: "23503"}, 400, "validation_error"},
		{&pgconn.PgError{Code: "23514"}, 400, "validation_error"},
		{&pgconn.PgError{Code: "22P02"}, 400, "validation_error"},
		{&pgconn.PgError{Code: "22001"}, 400, "validation_error"},
		{&pgconn.PgError{Code: "22021"}, 400, "validation_error"},
		{&pgconn.PgError{Code: "57014"}, 504, "request_timeout"},
		{errors.New(`pq: INSERT INTO users VALUES ("secret") SQLSTATE=22021`), 500, `"code":"internal_error"`},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		s.handleServiceError(rec, tc.err)
		if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantStr) {
			t.Errorf("err %v -> status %d body %s, want %d containing %s", tc.err, rec.Code, rec.Body.String(), tc.wantCode, tc.wantStr)
		}
		var eb ErrorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &eb); err != nil || eb.Error.Message == "" {
			t.Errorf("response is not valid ErrorBody JSON: %s", rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "SQLSTATE") || strings.Contains(rec.Body.String(), "duplicate key value") {
			t.Errorf("raw SQL error leaked to client: %s", rec.Body.String())
		}
	}
}

func TestStreamLimitAndAuthGuards(t *testing.T) {
	s := &Server{Config: config.Config{MaxConcurrentStreams: 1}}
	// Buffered channel makes the first-stream handshake non-blocking and immune to
	// goroutine scheduling order (with unbuffered + default, child running first drops send).
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	mw := s.streamLimit(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case entered <- struct{}{}:
			select {
			case <-release:
			case <-time.After(5 * time.Second):
			}
		default:
		}
		w.WriteHeader(200)
	}))

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/s", nil))
	}()
	select {
	case <-entered:
	case <-time.After(15 * time.Second): // generous bound for heavily loaded -race CI hosts (normal handshake is immediate)
		close(release)
		t.Fatal("timed out waiting for first stream to enter handler")
	}

	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/s", nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" || !strings.Contains(rec.Body.String(), "stream_limit_reached") {
		t.Fatalf("stream cap response = %d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	close(release)
	wg.Wait()

	// Slot released after first stream completes.
	rec2 := httptest.NewRecorder()
	mw.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/s", nil))
	if rec2.Code != 200 {
		t.Errorf("stream slot not released: %d", rec2.Code)
	}

	// streamAuth missing auth / bad scheme / bad bearer JWT (no DB touched on JWT parse failure).
	authSvc := auth.NewService(nil, nil, config.Config{JWTSecret: "0123456789abcdef0123456789abcdef", JWTAccessTTL: time.Minute}, nil)
	s2 := &Server{Auth: authSvc}
	sm := s2.streamAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	for hdr, wantStatus := range map[string]int{"": 401, "Basic abc": 401, "Bearer bad.jwt.token": 401} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/stream/x?token=bad", nil)
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		r := httptest.NewRecorder()
		sm.ServeHTTP(r, req)
		if r.Code != wantStatus {
			t.Errorf("streamAuth header %q -> status %d want %d", hdr, r.Code, wantStatus)
		}
	}
	// Without Authorization, invalid HMAC ?token= -> 401 before DB.
	r := httptest.NewRecorder()
	sm.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/api/v1/stream/550e8400-e29b-41d4-a716-446655440000?token=bogus", nil))
	if r.Code != 401 {
		t.Errorf("bad HMAC token status = %d, want 401", r.Code)
	}

	// requireRole checks.
	rr := requireRole(domain.RoleAdmin)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	r = httptest.NewRecorder()
	rr.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/", nil))
	if r.Code != 401 {
		t.Errorf("no user role middleware status = %d", r.Code)
	}
}

func TestValidationAndContentDispositionHelpers(t *testing.T) {
	// decodeJSON oversized body -> ErrValidation.
	big := strings.NewReader(`{"name":"` + strings.Repeat("a", maxJSONBodyBytes+100) + `"}`)
	r := httptest.NewRequest(http.MethodPost, "/", big)
	rec := httptest.NewRecorder()
	var dst map[string]any
	if err := decodeJSON(rec, r, &dst); err == nil {
		t.Error("oversized body accepted")
	}

	// Trailing JSON data rejected.
	r2 := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":1} {"b":2}`))
	if err := decodeJSON(httptest.NewRecorder(), r2, &dst); err == nil {
		t.Error("trailing JSON accepted")
	}

	// validateMaxLen NUL / invalid UTF-8 / too long.
	if err := validateMaxLen("label", "ok\x00bad", 10); err == nil {
		t.Error("NUL label accepted")
	}
	if err := validateMaxLen("label", "a\xffb", 10); err == nil {
		t.Error("invalid UTF-8 label accepted")
	}
	if err := validateMaxLen("label", "12345678901", 10); err == nil {
		t.Error("too-long label accepted")
	}

	// validateSettings rejects NUL inside JSON strings, arrays, oversized, non-objects.
	for _, raw := range []string{`{"k":"a\u0000b"}`, `["array"]`, `null`, `"str"`, strings.Repeat(" ", 65537), `{}`} {
		err := validateSettings(json.RawMessage(raw))
		if raw == `{}` {
			if err != nil {
				t.Errorf("valid {} settings rejected: %v", err)
			}
		} else if err == nil {
			t.Errorf("invalid settings accepted: %q", raw)
		}
	}

	// Content-Disposition injection prevention.
	cd := attachmentContentDisposition("My \"Evil\"\r\nInjected: yes — тест.m3u8")
	if strings.ContainsAny(cd, "\r\n") || !strings.Contains(cd, "filename*=UTF-8''") || strings.Count(cd, "\"")%2 != 0 {
		t.Errorf("unsafe Content-Disposition: %q", cd)
	}
	if !strings.Contains(cd, "%D1%82") {
		t.Errorf("expected RFC5987 UTF-8 percent encoding for Cyrillic: %q", cd)
	}
}

func TestMetricsEndpointUnit(t *testing.T) {
	s := &Server{metrics: newHTTPMetrics()}
	s.metrics.observe("GET", 200, 0.02)
	s.metrics.observe("GET", 101, 0.5)
	s.metrics.observe("CUSTOM", 999, 0.01)
	rec := httptest.NewRecorder()
	s.handleMetrics(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("metrics status=%d ct=%s", rec.Code, rec.Header().Get("Content-Type"))
	}
	body := rec.Body.String()
	for _, want := range []string{
		"musicbox_http_requests_total", `method="GET",code="200"`, `method="GET",code="101"`,
		`method="OTHER"`, "musicbox_http_request_duration_seconds_sum", "musicbox_http_request_duration_seconds_count",
		"musicbox_active_streams", "musicbox_active_transcodes", "musicbox_ws_clients", "musicbox_scan_running",
		"musicbox_db_pool_acquired_conns", "musicbox_db_pool_idle_conns",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output missing %q", want)
		}
	}
}

func TestRecoverMiddlewareWritesUniformJSON(t *testing.T) {
	s := &Server{}
	mw := recoverMiddleware(s.Logger)
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { panic("boom with secret") }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "internal_error") || strings.Contains(rec.Body.String(), "boom with secret") {
		t.Fatalf("recover response = %d %s", rec.Code, rec.Body.String())
	}

	// MethodNotAllowed and NotFound on router produce JSON.
	router := s.NewRouter()
	for _, tc := range []struct{ method, path string }{
		{"DELETE", "/healthz"}, {"GET", "/does-not-exist"},
	} {
		r := httptest.NewRecorder()
		router.ServeHTTP(r, httptest.NewRequest(tc.method, tc.path, nil))
		if (tc.path == "/healthz" && r.Code != 405) || (tc.path != "/healthz" && r.Code != 404) {
			t.Errorf("%s %s status = %d", tc.method, tc.path, r.Code)
		}
		var eb ErrorBody
		if err := json.Unmarshal(r.Body.Bytes(), &eb); err != nil || eb.Error.Code == "" {
			t.Errorf("non-JSON error response: %s", r.Body.String())
		}
	}
}
