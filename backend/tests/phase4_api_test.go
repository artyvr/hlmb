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
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/db"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/httpapi"
	"github.com/musicbox/hlmb/backend/internal/user"
)

func setupPhase4Env(t *testing.T) (http.Handler, string, string) {
	t.Helper()
	url := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set MUSICBOX_TEST_DATABASE_URL to run API integration tests")
	}
	assertSafeTestDatabaseURL(t, url)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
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
		         scan_errors, scan_runs, playlist_tracks, playlists, favorites, play_history, lyrics,
		         track_artists, tracks, albums, artists, library_roots
		RESTART IDENTITY CASCADE
	`)
	if err != nil {
		t.Fatalf("truncate: %v", err)
	}

	root := t.TempDir()
	makeWAV(t, filepath.Join(root, "ArtistA", "AlbumA", "01 - First.wav"), "First Song", "ArtistA", "AlbumA")
	makeWAV(t, filepath.Join(root, "ArtistA", "AlbumA", "02 - Second.wav"), "Second Song", "ArtistA", "AlbumA")

	cfg := config.Config{
		HTTPAddr: ":8080", LogLevel: "error", LogFormat: "json",
		DBHost: "localhost", DBPort: 5432, DBUser: "musicbox", DBName: "musicbox", DBSSLMode: "disable",
		JWTSecret: testSecret, JWTAccessTTL: 15 * time.Minute, JWTRefreshTTL: 24 * time.Hour,
		MaxLoginAttempts: 100, LoginRateWindow: 15 * time.Minute, AllowRegistration: true,
		ScanInterval: time.Hour, MusicPath: root, CacheDir: t.TempDir(),
		StreamTokenSecret: "stream-secret-32-chars-minimum-ok", StreamTokenTTL: 10 * time.Minute,
	}
	srv, err := httpapi.NewServer(cfg, logger, database.Pool)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	router := srv.NewRouter()

	adminHash, _ := auth.HashPassword("Password123!")
	if _, err := user.NewStore(database.Pool).Create(context.Background(), "admin", "Admin", adminHash, domain.RoleAdmin); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	userHash, _ := auth.HashPassword("Password123!")
	if _, err := user.NewStore(database.Pool).Create(context.Background(), "user1", "User1", userHash, domain.RoleUser); err != nil {
		t.Fatalf("create user: %v", err)
	}
	adminTok := tokenOf(login(t, router, "admin", "Password123!", "test"), "access_token")
	userTok := tokenOf(login(t, router, "user1", "Password123!", "test"), "access_token")

	// create root and scan
	doReq(t, router, http.MethodPost, "/api/v1/admin/library/roots", adminTok, map[string]any{"path": root, "label": "main"}, http.StatusCreated)
	doReq(t, router, http.MethodPost, "/api/v1/admin/library/scan", adminTok, map[string]any{}, http.StatusOK)
	return router, adminTok, userTok
}

func doReq(t *testing.T, router http.Handler, method, path, token string, payload any, want int) []byte {
	t.Helper()
	var body io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		body = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, body)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s %s status=%d want=%d body=%s", method, path, rec.Code, want, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func TestPhase4CatalogSearchPlaylistFavoritesHistoryLyricsStream(t *testing.T) {
	router, _, userTok := setupPhase4Env(t)

	b := doReq(t, router, http.MethodGet, "/api/v1/tracks?limit=10", userTok, nil, http.StatusOK)
	var tracksResp struct {
		Items []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &tracksResp); err != nil {
		t.Fatalf("unmarshal tracks: %v body=%s", err, b)
	}
	if len(tracksResp.Items) < 2 {
		t.Fatalf("expected >=2 tracks, got %d body=%s", len(tracksResp.Items), b)
	}
	trackID := tracksResp.Items[0].ID
	if _, err := uuid.Parse(trackID); err != nil {
		t.Fatalf("bad track id: %v", err)
	}

	// Cursor pagination for default and title sorts.
	b = doReq(t, router, http.MethodGet, "/api/v1/tracks?limit=1&sort=title", userTok, nil, http.StatusOK)
	var titlePage struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(b, &titlePage); err != nil || len(titlePage.Items) != 1 || titlePage.NextCursor == "" {
		t.Fatalf("title page: %s err=%v", b, err)
	}
	b = doReq(t, router, http.MethodGet, "/api/v1/tracks?limit=1&sort=title&cursor="+titlePage.NextCursor, userTok, nil, http.StatusOK)
	var titlePage2 struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &titlePage2); err != nil || len(titlePage2.Items) != 1 || titlePage2.Items[0].ID == titlePage.Items[0].ID {
		t.Fatalf("title cursor next page: %s err=%v", b, err)
	}
	doReq(t, router, http.MethodGet, "/api/v1/tracks?cursor=invalid", userTok, nil, http.StatusBadRequest)

	b = doReq(t, router, http.MethodGet, "/api/v1/search?q=First", userTok, nil, http.StatusOK)
	if !bytes.Contains(b, []byte("First Song")) {
		t.Fatalf("search missing track: %s", b)
	}

	b = doReq(t, router, http.MethodPost, "/api/v1/tracks/"+trackID+"/stream-token", userTok, nil, http.StatusOK)
	var tokResp map[string]any
	if err := json.Unmarshal(b, &tokResp); err != nil {
		t.Fatal(err)
	}
	streamURL, _ := tokResp["url"].(string)
	if streamURL == "" {
		t.Fatalf("missing stream url: %s", b)
	}

	req := httptest.NewRequest(http.MethodGet, streamURL, nil)
	req.Header.Set("Range", "bytes=0-99")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("range status=%d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	if rec.Body.Len() != 100 {
		t.Fatalf("range bytes=%d want 100", rec.Body.Len())
	}

	// Reject missing/tampered stream token.
	doReq(t, router, http.MethodGet, "/api/v1/stream/"+trackID, "", nil, http.StatusUnauthorized)
	doReq(t, router, http.MethodGet, "/api/v1/stream/"+trackID+"?token="+tokResp["token"].(string)+"tampered", "", nil, http.StatusUnauthorized)

	// On-demand transcode to cached MP3, with range support on second request.
	tcReq := httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+trackID+"?token="+tokResp["token"].(string)+"&transcode=mp3&br=128k", nil)
	tcRec := httptest.NewRecorder()
	router.ServeHTTP(tcRec, tcReq)
	if tcRec.Code != http.StatusOK || tcRec.Header().Get("Content-Type") != "audio/mpeg" || tcRec.Body.Len() < 1000 {
		t.Fatalf("transcode status=%d ct=%q bytes=%d body=%s", tcRec.Code, tcRec.Header().Get("Content-Type"), tcRec.Body.Len(), tcRec.Body.String())
	}
	tcRange := httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+trackID+"?token="+tokResp["token"].(string)+"&transcode=mp3&br=128k", nil)
	tcRange.Header.Set("Range", "bytes=0-49")
	tcRangeRec := httptest.NewRecorder()
	router.ServeHTTP(tcRangeRec, tcRange)
	if tcRangeRec.Code != http.StatusPartialContent || tcRangeRec.Body.Len() != 50 {
		t.Fatalf("cached transcode range status=%d bytes=%d", tcRangeRec.Code, tcRangeRec.Body.Len())
	}

	b = doReq(t, router, http.MethodPost, "/api/v1/playlists", userTok, map[string]any{"name": "Mine", "description": "d"}, http.StatusCreated)
	var pl map[string]any
	_ = json.Unmarshal(b, &pl)
	plID := pl["id"].(string)
	doReq(t, router, http.MethodPost, "/api/v1/playlists/"+plID+"/tracks", userTok, map[string]any{"track_id": trackID}, http.StatusNoContent)
	b = doReq(t, router, http.MethodGet, "/api/v1/playlists/"+plID, userTok, nil, http.StatusOK)
	if !bytes.Contains(b, []byte(trackID)) {
		t.Fatalf("playlist missing track: %s", b)
	}
	b = doReq(t, router, http.MethodGet, "/api/v1/playlists/"+plID+"/export", userTok, nil, http.StatusOK)
	if !bytes.Contains(b, []byte("#EXTM3U")) {
		t.Fatalf("export missing header: %s", b)
	}
	// Import and share.
	importBody := "#EXTM3U\n#EXTINF:1,First\n/api/v1/tracks/" + trackID + "/stream\n"
	importReq := httptest.NewRequest(http.MethodPost, "/api/v1/playlists/"+plID+"/import", bytes.NewBufferString(importBody))
	importReq.Header.Set("Authorization", "Bearer "+userTok)
	importRec := httptest.NewRecorder()
	router.ServeHTTP(importRec, importReq)
	if importRec.Code != http.StatusOK || !bytes.Contains(importRec.Body.Bytes(), []byte(`"added":1`)) {
		t.Fatalf("import status=%d body=%s", importRec.Code, importRec.Body.String())
	}
	b = doReq(t, router, http.MethodPost, "/api/v1/playlists/"+plID+"/share", userTok, map[string]any{"enable": true}, http.StatusOK)
	if !bytes.Contains(b, []byte("share_token")) {
		t.Fatalf("share missing token: %s", b)
	}
	b = doReq(t, router, http.MethodPut, "/api/v1/playlists/"+plID+"/reorder", userTok, map[string]any{"track_ids": []string{trackID}}, http.StatusNoContent)
	_ = b

	doReq(t, router, http.MethodPost, "/api/v1/favorites", userTok, map[string]any{"item_type": "track", "item_id": trackID}, http.StatusNoContent)
	b = doReq(t, router, http.MethodGet, "/api/v1/favorites?type=track", userTok, nil, http.StatusOK)
	if !bytes.Contains(b, []byte(trackID)) {
		t.Fatalf("favorites missing: %s", b)
	}
	doReq(t, router, http.MethodPost, "/api/v1/history/played", userTok, map[string]any{"track_id": trackID, "duration_played_ms": 1000, "device": "test"}, http.StatusNoContent)
	b = doReq(t, router, http.MethodGet, "/api/v1/history?limit=10", userTok, nil, http.StatusOK)
	if !bytes.Contains(b, []byte(trackID)) {
		t.Fatalf("history missing: %s", b)
	}
	b = doReq(t, router, http.MethodGet, "/api/v1/stats/top-tracks?period=30d", userTok, nil, http.StatusOK)
	if !bytes.Contains(b, []byte(trackID)) {
		t.Fatalf("top tracks missing: %s", b)
	}
	for _, path := range []string{"/api/v1/stats/top-albums?period=30d", "/api/v1/stats/top-artists?period=30d", "/api/v1/albums", "/api/v1/artists", "/api/v1/genres"} {
		doReq(t, router, http.MethodGet, path, userTok, nil, http.StatusOK)
	}

	doReq(t, router, http.MethodPut, "/api/v1/tracks/"+trackID+"/lyrics", userTok, map[string]any{"format": "lrc", "content": "[00:01.00]Hello", "language": "en"}, http.StatusOK)
	b = doReq(t, router, http.MethodGet, "/api/v1/tracks/"+trackID+"/lyrics", userTok, nil, http.StatusOK)
	if !bytes.Contains(b, []byte("[00:01.00]Hello")) || !bytes.Contains(b, []byte(`"time_ms":1000`)) {
		t.Fatalf("lyrics missing or unparsed: %s", b)
	}

	doReq(t, router, http.MethodGet, "/api/v1/admin/library/stats", userTok, nil, http.StatusForbidden)
}

func TestPhase4WebSocketEvents(t *testing.T) {
	url := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set MUSICBOX_TEST_DATABASE_URL to run API integration tests")
	}
	assertSafeTestDatabaseURL(t, url)
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	database, err := db.Connect(context.Background(), url, logger)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(database.Close)
	if err := database.Migrate(logger); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	_, _ = database.Pool.Exec(context.Background(), `TRUNCATE users, user_sessions, auth_login_attempts RESTART IDENTITY CASCADE`)
	cfg := config.Config{
		HTTPAddr: ":8080", LogLevel: "error", LogFormat: "json",
		DBHost: "localhost", DBPort: 5432, DBUser: "musicbox", DBName: "musicbox", DBSSLMode: "disable",
		JWTSecret: testSecret, JWTAccessTTL: 15 * time.Minute, JWTRefreshTTL: 24 * time.Hour,
		MaxLoginAttempts: 100, LoginRateWindow: 15 * time.Minute,
		ScanInterval: time.Hour, MusicPath: "/music", CacheDir: t.TempDir(),
	}
	srv, err := httpapi.NewServer(cfg, logger, database.Pool)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ts := httptest.NewServer(srv.NewRouter())
	defer ts.Close()
	hash, _ := auth.HashPassword("Password123!")
	if _, err := user.NewStore(database.Pool).Create(context.Background(), "wsuser", "WS", hash, domain.RoleUser); err != nil {
		t.Fatal(err)
	}
	tok := tokenOf(login(t, srv.NewRouter(), "wsuser", "Password123!", "test"), "access_token")

	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+tok)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/ws", hdr)
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	doReq(t, srv.NewRouter(), http.MethodPost, "/api/v1/playlists", tok, map[string]any{"name": "WS Test"}, http.StatusCreated)
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read event: %v", err)
	}
	if !bytes.Contains(data, []byte(`"type":"playlist.updated"`)) {
		t.Fatalf("unexpected event: %s", data)
	}
}
