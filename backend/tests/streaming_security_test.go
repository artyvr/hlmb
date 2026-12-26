package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/streaming"
)

type streamFixture struct {
	env      *httpEnv
	rootID   string
	rootDir  string
	trackIDs map[string]string // title -> track ID
}

// setupStreamEnvWithConfig sets up env + a scanned music root with 2 real WAV tracks.
func setupStreamEnvWithConfig(t *testing.T, modify func(c *config.Config)) *streamFixture {
	t.Helper()
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.MaxConcurrentStreams = 64
		c.TranscodeMaxConcurrency = 2
		if modify != nil {
			modify(c)
		}
	})

	rootDir := t.TempDir()
	wavA := filepath.Join(rootDir, "ArtistA", "AlbumA", "01 - Alpha Song.wav")
	wavB := filepath.Join(rootDir, "ArtistA", "AlbumA", "02 - Beta Song.wav")
	makeRealWAV(t, wavA, "1.5", "440")
	makeRealWAV(t, wavB, "1.2", "880")
	// Symlink to external file must never be indexed by scan.
	outside := filepath.Join(t.TempDir(), "outside.wav")
	makeRealWAV(t, outside, "0.5", "220")
	_ = os.Symlink(outside, filepath.Join(rootDir, "symlinked.wav"))

	st, _, body := doHTTP(t, env.ts.URL, http.MethodPost, "/api/v1/admin/library/roots", map[string]any{
		"path": rootDir, "label": "Music",
	}, env.adminTok, nil)
	if st != http.StatusCreated {
		t.Fatalf("create root = %d body=%v", st, body)
	}
	rootID := body["id"].(string)

	st, _, body = doHTTP(t, env.ts.URL, http.MethodPost, "/api/v1/admin/library/scan", map[string]any{"root_id": rootID}, env.adminTok, nil)
	if st != http.StatusOK || body["status"] != "completed" {
		t.Fatalf("scan = %d body=%v", st, body)
	}

	st, _, body = doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/tracks?limit=50&sort=title", nil, env.adminTok, nil)
	if st != http.StatusOK {
		t.Fatalf("list tracks = %d", st)
	}
	items := body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected 2 indexed tracks (symlink excluded), got %d", len(items))
	}
	trackIDs := map[string]string{}
	for _, raw := range items {
		m := raw.(map[string]any)
		title := m["title"].(string)
		trackIDs[title] = m["id"].(string)
		if strings.Contains(title, "Alpha") {
			trackIDs["Alpha Song"] = m["id"].(string)
		}
		if strings.Contains(title, "Beta") {
			trackIDs["Beta Song"] = m["id"].(string)
		}
	}
	return &streamFixture{env: env, rootID: rootID, rootDir: rootDir, trackIDs: trackIDs}
}

func TestStreamAuthBearerAndSessionBoundToken(t *testing.T) {
	sf := setupStreamEnvWithConfig(t, nil)
	base := sf.env.ts.URL
	trackID := sf.trackIDs["Alpha Song"]

	// 1. Bearer JWT works on both stream routes, with Range and HEAD.
	for _, path := range []string{"/api/v1/stream/" + trackID, "/api/v1/tracks/" + trackID + "/stream"} {
		resp, raw := doHTTPRaw(t, base, http.MethodGet, path, sf.env.adminTok, nil, map[string]string{"Range": "bytes=0-99"})
		if resp.StatusCode != http.StatusPartialContent || len(raw) != 100 {
			t.Fatalf("bearer range GET %s = %d len=%d", path, resp.StatusCode, len(raw))
		}
		if resp.Header.Get("Accept-Ranges") != "bytes" || resp.Header.Get("Cache-Control") != "private, no-transform" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("stream headers mismatch: %+v", resp.Header)
		}
		// Full GET and HEAD length comparison.
		fullResp, fullRaw := doHTTPRaw(t, base, http.MethodGet, path, sf.env.adminTok, nil, nil)
		if fullResp.StatusCode != 200 {
			t.Fatalf("full GET = %d", fullResp.StatusCode)
		}
		headResp, headRaw := doHTTPRaw(t, base, http.MethodHead, path, sf.env.adminTok, nil, nil)
		if headResp.StatusCode != 200 || len(headRaw) != 0 {
			t.Fatalf("HEAD = %d bodyLen=%d, want 200 and 0", headResp.StatusCode, len(headRaw))
		}
		if headResp.Header.Get("Content-Length") != fmt.Sprint(len(fullRaw)) {
			t.Errorf("HEAD Content-Length = %q, want %d", headResp.Header.Get("Content-Length"), len(fullRaw))
		}
	}

	// 2. Issue stream token and use ?token= (query token MUST be HMAC, never JWT).
	_, _, tokResp := doHTTP(t, base, http.MethodPost, "/api/v1/tracks/"+trackID+"/stream-token", nil, sf.env.adminTok, nil)
	streamTok, _ := tokResp["token"].(string)
	if streamTok == "" || !strings.Contains(tokResp["url"].(string), streamTok) {
		t.Fatalf("bad stream token response: %v", tokResp)
	}
	st, _, _ := doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?token="+streamTok, nil, "", nil)
	if st != 200 {
		t.Fatalf("stream with ?token= = %d", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/tracks/"+trackID+"/stream?token="+streamTok, nil, "", nil)
	if st != 200 {
		t.Fatalf("alias stream with ?token= = %d", st)
	}
	// HEAD with query token.
	respH, err := http.DefaultClient.Do(mustReq(t, http.MethodHead, base+"/api/v1/stream/"+trackID+"?token="+streamTok, ""))
	if err != nil {
		t.Fatal(err)
	}
	_ = respH.Body.Close()
	if respH.StatusCode != 200 {
		t.Errorf("HEAD with token = %d", respH.StatusCode)
	}

	// Access JWT in ?token= is REJECTED.
	st, _, eb := doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?token="+sf.env.adminTok, nil, "", nil)
	if st != 401 {
		t.Fatalf("access JWT in ?token= status = %d body=%v, want 401", st, eb)
	}
	// Missing token -> 401 unauthorized JSON.
	st, _, eb = doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID, nil, "", nil)
	if st != 401 || eb["error"].(map[string]any)["code"] != "unauthorized" {
		t.Errorf("missing token = %d %v", st, eb)
	}

	// Token for another track ID rejected.
	otherID := sf.trackIDs["Beta Song"]
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+otherID+"?token="+streamTok, nil, "", nil)
	if st != 401 {
		t.Errorf("cross-track stream token status = %d, want 401", st)
	}

	// 3. Session revocation (logout) invalidates signed stream token immediately.
	adminLogin := loginHTTP(t, base, "admin", "admin-password-123")
	aAccess := tokenOf(adminLogin, "access_token")
	_, _, tok2 := doHTTP(t, base, http.MethodPost, "/api/v1/tracks/"+trackID+"/stream-token", nil, aAccess, nil)
	tok2Str := tok2["token"].(string)
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?token="+tok2Str, nil, "", nil)
	if st != 200 {
		t.Fatalf("pre-logout token stream = %d", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/auth/logout", nil, aAccess, nil)
	if st != 204 {
		t.Fatalf("logout = %d", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?token="+tok2Str, nil, "", nil)
	if st != 401 {
		t.Errorf("stream token after logout = %d, want 401", st)
	}

	// 4. User disabled -> stream token and bearer fail 401.
	uid, uAccess, _ := sf.env.createUser(t, "streamuser", "stream-pass-123")
	_, _, tok3 := doHTTP(t, base, http.MethodPost, "/api/v1/tracks/"+trackID+"/stream-token", nil, uAccess, nil)
	tok3Str := tok3["token"].(string)
	st, _, _ = doHTTP(t, base, http.MethodPatch, "/api/v1/admin/users/"+uid, map[string]any{"is_active": false}, sf.env.adminTok, nil)
	if st != 200 {
		t.Fatalf("disable user = %d", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?token="+tok3Str, nil, "", nil)
	if st != 401 {
		t.Errorf("stream token of disabled user = %d, want 401", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID, nil, uAccess, nil)
	if st != 401 {
		t.Errorf("bearer token of disabled user = %d, want 401", st)
	}

	// 5. Password change revokes session -> old stream token fails 401.
	_, pwAccess, _ := sf.env.createUser(t, "pwsuser", "pw-pass-123")
	_, _, tok4 := doHTTP(t, base, http.MethodPost, "/api/v1/tracks/"+trackID+"/stream-token", nil, pwAccess, nil)
	tok4Str := tok4["token"].(string)
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/auth/change-password", map[string]any{
		"current_password": "pw-pass-123", "new_password": "pw-new-pass-456",
	}, pwAccess, nil)
	if st != 204 {
		t.Fatalf("change password = %d", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?token="+tok4Str, nil, "", nil)
	if st != 401 {
		t.Errorf("stream token after password change = %d, want 401", st)
	}

	// 6. Expired HMAC stream token rejected.
	expMgr := streaming.NewTokenManager(sf.env.srv.Config.StreamTokenSecret, -time.Minute)
	expTok, _ := expMgr.Sign(uuid.MustParse(trackID), sf.env.adminID)
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?token="+expTok, nil, "", nil)
	if st != 401 {
		t.Errorf("expired stream token = %d, want 401", st)
	}
}

func TestStreamQualityTranscodeAndPathSafety(t *testing.T) {
	sf := setupStreamEnvWithConfig(t, nil)
	base := sf.env.ts.URL
	trackID := sf.trackIDs["Alpha Song"]

	// Quality mappings.
	cases := []struct {
		query   string
		wantCT  string
		wantMin int
	}{
		{"quality=original", "audio/wav", 1000},
		{"quality=high", "audio/mpeg", 1000},
		{"quality=medium", "audio/mpeg", 1000},
		{"quality=low", "audio/mpeg", 1000},
		{"quality=lossless", "audio/flac", 500},
		{"transcode=mp3&br=96", "audio/mpeg", 500},
		{"transcode=mp3&br=96k", "audio/mpeg", 500},
		{"quality=low&transcode=flac", "audio/flac", 500}, // explicit transcode precedence
		{"transcode=opus&br=128k", "audio/ogg", 200},
	}
	for _, tc := range cases {
		resp, raw := doHTTPRaw(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?"+tc.query, sf.env.adminTok, nil, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("stream %q status = %d body = %s", tc.query, resp.StatusCode, raw)
		}
		if ct := resp.Header.Get("Content-Type"); ct != tc.wantCT {
			t.Errorf("stream %q Content-Type = %q, want %q", tc.query, ct, tc.wantCT)
		}
		if len(raw) < tc.wantMin {
			t.Errorf("stream %q bytes = %d, want >= %d", tc.query, len(raw), tc.wantMin)
		}
		if resp.Header.Get("Cache-Control") != "private, no-transform" {
			t.Errorf("stream %q Cache-Control = %q", tc.query, resp.Header.Get("Cache-Control"))
		}
		// Range on transcoded output over real HTTP.
		if strings.Contains(tc.query, "transcode=mp3") {
			rResp, rRaw := doHTTPRaw(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?"+tc.query, sf.env.adminTok, nil, map[string]string{"Range": "bytes=5-54"})
			if rResp.StatusCode != 206 || len(rRaw) != 50 {
				t.Errorf("transcode range %q = %d len=%d", tc.query, rResp.StatusCode, len(rRaw))
			}
		}
	}

	// Invalid parameters -> 400 validation_error uniform JSON.
	for _, q := range []string{"quality=weird", "transcode=wav", "br=64", "br=abc", "br=8k", "quality=high&br=13"} {
		st, _, eb := doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?"+q, nil, sf.env.adminTok, nil)
		if st != 400 || eb["error"].(map[string]any)["code"] != "validation_error" {
			t.Errorf("invalid params %q -> status %d body %v (want 400 validation_error)", q, st, eb)
		}
	}

	// Nonexistent / unknown IDs -> 404 not_found.
	randomID := uuid.NewString()
	for _, idPath := range []string{"/api/v1/stream/" + randomID, "/api/v1/tracks/" + randomID + "/stream"} {
		st, _, eb := doHTTP(t, base, http.MethodGet, idPath, nil, sf.env.adminTok, nil)
		if st != 404 || eb["error"].(map[string]any)["code"] != "not_found" {
			t.Errorf("unknown track %s = %d %v", idPath, st, eb)
		}
	}

	// Disabled root -> 404 not_found on both stream & transcode.
	st, _, _ := doHTTP(t, base, http.MethodPatch, "/api/v1/admin/library/roots/"+sf.rootID, map[string]any{"is_enabled": false}, sf.env.adminTok, nil)
	if st != 200 {
		t.Fatalf("disable root = %d", st)
	}
	st, _, eb := doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID, nil, sf.env.adminTok, nil)
	if st != 404 || eb["error"].(map[string]any)["code"] != "not_found" {
		t.Errorf("disabled root stream = %d %v, want 404 not_found", st, eb)
	}
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?quality=high", nil, sf.env.adminTok, nil)
	if st != 404 {
		t.Errorf("disabled root transcode = %d, want 404", st)
	}
	_, _, _ = doHTTP(t, base, http.MethodPatch, "/api/v1/admin/library/roots/"+sf.rootID, map[string]any{"is_enabled": true}, sf.env.adminTok, nil)

	// Path traversal stored in DB is rejected as 404 (never serves /etc/passwd).
	_, err := sf.env.pool.Exec(context.Background(), `UPDATE tracks SET path = '../../../../etc/passwd' WHERE id = $1`, uuid.MustParse(trackID))
	if err != nil {
		t.Fatal(err)
	}
	st, raw := doHTTPStatusBody(t, base, http.MethodGet, "/api/v1/stream/"+trackID, sf.env.adminTok)
	if st != 404 || strings.Contains(raw, "root:") {
		t.Errorf("traversal DB path = %d (must be 404 and no file content)", st)
	}
	// Restore path to real file, then replace file with symlink to /etc/passwd -> 404.
	relAlpha := "ArtistA/AlbumA/01 - Alpha Song.wav"
	_, _ = sf.env.pool.Exec(context.Background(), `UPDATE tracks SET path = $1 WHERE id = $2`, relAlpha, uuid.MustParse(trackID))
	realAlpha := filepath.Join(sf.rootDir, filepath.FromSlash(relAlpha))
	savedBytes, _ := os.ReadFile(realAlpha)
	_ = os.Remove(realAlpha)
	_ = os.Symlink("/etc/passwd", realAlpha)
	st, raw = doHTTPStatusBody(t, base, http.MethodGet, "/api/v1/stream/"+trackID, sf.env.adminTok)
	if st != 404 || strings.Contains(raw, "root:") {
		t.Errorf("symlink swapped file stream = %d (must be 404, no /etc/passwd leak)", st)
	}
	// Transcode on missing/symlink file also 404 (not 502).
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+trackID+"?transcode=mp3", nil, sf.env.adminTok, nil)
	if st != 404 {
		t.Errorf("transcode on symlink file = %d, want 404", st)
	}

	// FIFO at track path -> 404 quickly without hanging.
	_ = os.Remove(realAlpha)
	if err := syscall.Mkfifo(realAlpha, 0o644); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	doneCh := make(chan int, 1)
	go func() {
		s, _, _ := doHTTPStatusBodyNoTestFatal(base, http.MethodGet, "/api/v1/stream/"+trackID, sf.env.adminTok)
		doneCh <- s
	}()
	select {
	case fifoStatus := <-doneCh:
		if fifoStatus != 404 {
			t.Errorf("FIFO stream status = %d, want 404", fifoStatus)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("FIFO stream request hung! O_NONBLOCK safety failed")
	}
	_ = os.Remove(realAlpha)
	_ = os.WriteFile(realAlpha, savedBytes, 0o644)

	// Corrupt audio file -> ffmpeg fails -> 502 transcode_failed JSON (no stderr or path leaked).
	garbageRel := "ArtistA/AlbumA/99 - Garbage.mp3"
	garbageAbs := filepath.Join(sf.rootDir, filepath.FromSlash(garbageRel))
	_ = os.WriteFile(garbageAbs, []byte("NOT REAL MP3 DATA AT ALL — CORRUPTED STREAM BYTES"), 0o644)
	garbageID := uuid.New()
	_, err = sf.env.pool.Exec(context.Background(), `
		INSERT INTO tracks (id, library_root_id, path, path_hash, title, title_normalized, format, codec, scan_status)
		VALUES ($1, $2, $3, $4, 'Garbage', 'garbage', 'mp3', 'mp3', 'active')`,
		garbageID, uuid.MustParse(sf.rootID), garbageRel, sha256HexBytes(garbageRel))
	if err != nil {
		t.Fatal(err)
	}
	st, _, body502 := doHTTP(t, base, http.MethodGet, "/api/v1/stream/"+garbageID.String()+"?transcode=mp3", nil, sf.env.adminTok, nil)
	if st != 502 || body502["error"].(map[string]any)["code"] != "transcode_failed" {
		t.Fatalf("corrupt transcode status = %d body = %v, want 502 transcode_failed", st, body502)
	}
	raw502, _ := json.Marshal(body502)
	if strings.Contains(string(raw502), garbageRel) || strings.Contains(string(raw502), "Garbage.mp3") {
		t.Errorf("502 body leaked file path: %s", raw502)
	}
}

func TestStreamConcurrentCapReturns503WithRetryAfter(t *testing.T) {
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.MaxConcurrentStreams = 1
	})
	rootDir := t.TempDir()
	// 96 MiB sparse file: server handler blocks on TCP backpressure while client holds body unread.
	bigPath := filepath.Join(rootDir, "big.wav")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(96 << 20); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	rootID := createLibraryRootRow(t, env.pool, rootDir)
	trackID := uuid.New()
	rel := "big.wav"
	_, err = env.pool.Exec(context.Background(), `
		INSERT INTO tracks (id, library_root_id, path, path_hash, title, title_normalized, format, codec, duration_ms, file_size, scan_status)
		VALUES ($1, $2, $3, $4, 'Big Stream', 'big stream', 'wav', 'pcm_s16le', 1000000, $5, 'active')`,
		trackID, rootID, rel, sha256HexBytes(rel), int64(96<<20))
	if err != nil {
		t.Fatal(err)
	}

	// Open first stream and do not drain body (read tiny prefix only).
	req1, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/stream/"+trackID.String(), nil)
	req1.Header.Set("Authorization", "Bearer "+env.adminTok)
	resp1, err := http.DefaultClient.Do(req1)
	if err != nil {
		t.Fatal(err)
	}
	defer resp1.Body.Close()
	if resp1.StatusCode != 200 {
		t.Fatalf("stream1 status = %d", resp1.StatusCode)
	}
	buf := make([]byte, 64)
	_, _ = io.ReadFull(resp1.Body, buf)

	// Confirm handler is actively streaming (active_streams gauge == 1).
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, _, stats := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/admin/stats", nil, env.adminTok, nil)
		rt := stats["realtime"].(map[string]any)
		if rt["active_streams"].(float64) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Second authenticated request exceeds cap -> 503 stream_limit_reached + Retry-After: 5.
	st, hdr, eb := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/stream/"+trackID.String(), nil, env.adminTok, nil)
	if st != http.StatusServiceUnavailable {
		t.Fatalf("capped stream status = %d, want 503 (body=%v)", st, eb)
	}
	if hdr.Get("Retry-After") != "5" {
		t.Errorf("Retry-After = %q, want 5", hdr.Get("Retry-After"))
	}
	if eb["error"].(map[string]any)["code"] != "stream_limit_reached" {
		t.Errorf("error code = %v, want stream_limit_reached", eb["error"])
	}

	// Unauthenticated request while cap full gets 401 (auth precedes cap).
	stUnauth, _, _ := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/stream/"+trackID.String(), nil, "", nil)
	if stUnauth != 401 {
		t.Errorf("unauthenticated while cap full = %d, want 401", stUnauth)
	}

	// Close first stream -> slot frees -> new stream succeeds.
	_ = resp1.Body.Close()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, _, stats := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/admin/stats", nil, env.adminTok, nil)
		if stats["realtime"].(map[string]any)["active_streams"].(float64) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	stAfter, _, _ := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/stream/"+trackID.String(), nil, env.adminTok, map[string]string{"Range": "bytes=0-10"})
	if stAfter != 206 {
		t.Errorf("stream after releasing slot = %d, want 206", stAfter)
	}
}

func mustReq(t *testing.T, method, urlStr, token string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, urlStr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func doHTTPStatusBody(t *testing.T, baseURL, method, path, token string) (int, string) {
	t.Helper()
	req := mustReq(t, method, baseURL+path, token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func doHTTPStatusBodyNoTestFatal(baseURL, method, path, token string) (int, string, error) {
	req, err := http.NewRequest(method, baseURL+path, nil)
	if err != nil {
		return 0, "", err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), err
}
