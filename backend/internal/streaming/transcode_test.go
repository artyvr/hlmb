package streaming

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeFFmpegEnv struct {
	binDir   string
	stateDir string
	logPath  string
	cacheDir string
	srcPath  string
	origPath string
}

// setupFakeFFmpeg installs a fake `ffmpeg` script on PATH with modes controlled by env vars.
func setupFakeFFmpeg(t *testing.T) *fakeFFmpegEnv {
	t.Helper()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	srcPath := filepath.Join(t.TempDir(), "input.wav")
	if err := os.WriteFile(srcPath, bytes.Repeat([]byte("wavdata"), 512), 0o644); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(stateDir, "invocations.log")

	script := `#!/usr/bin/env bash
set -u
LOG="${FAKE_FFMPEG_LOG}"
STATE="${FAKE_FFMPEG_STATE}"
MODE="${FAKE_FFMPEG_MODE:-ok}"
SLEEP="${FAKE_FFMPEG_SLEEP:-0.05}"

exec 9>"$STATE/lock"
flock 9
COUNT_FILE="$STATE/running"
MAX_FILE="$STATE/max_running"
cur=0
[ -f "$COUNT_FILE" ] && cur=$(cat "$COUNT_FILE")
cur=$((cur + 1))
echo "$cur" > "$COUNT_FILE"
mx=0
[ -f "$MAX_FILE" ] && mx=$(cat "$MAX_FILE")
if [ "$cur" -gt "$mx" ]; then echo "$cur" > "$MAX_FILE"; fi
echo "INVOCATION $*" >> "$LOG"
flock -u 9
exec 9>&-

cleanup() {
	exec 9>"$STATE/lock"
	flock 9
	cur=$(cat "$COUNT_FILE")
	cur=$((cur - 1))
	echo "$cur" > "$COUNT_FILE"
	flock -u 9
	exec 9>&-
}
trap cleanup EXIT
trap 'exit 143' TERM INT

if [ "$MODE" = "slow" ]; then
	sleep "$SLEEP"
fi

out="${@: -1}"
if [ "$MODE" = "fail" ]; then
	printf 'partial data' > "$out"
	echo "fatal error reading /secret/private/path/track.flac: codec corrupted" >&2
	exit 1
fi
if [ "$MODE" = "empty" ]; then
	: > "$out"
	exit 0
fi

# Write deterministic 4 KiB payload (independent of random temp output filename).
i=0
while [ $i -lt 64 ]; do
	printf '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef'
	i=$((i + 1))
done > "$out"
exit 0
`
	scriptPath := filepath.Join(binDir, "ffmpeg")
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_FFMPEG_LOG", logPath)
	t.Setenv("FAKE_FFMPEG_STATE", stateDir)
	t.Setenv("FAKE_FFMPEG_MODE", "ok")
	origPath := os.Getenv("PATH")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+origPath)
	return &fakeFFmpegEnv{binDir: binDir, stateDir: stateDir, logPath: logPath, cacheDir: cacheDir, srcPath: srcPath, origPath: origPath}
}

func (e *fakeFFmpegEnv) invocationCount() int {
	b, err := os.ReadFile(e.logPath)
	if err != nil || len(b) == 0 {
		return 0
	}
	return strings.Count(string(b), "INVOCATION ")
}

func (e *fakeFFmpegEnv) maxRunning() int {
	b, err := os.ReadFile(filepath.Join(e.stateDir, "max_running"))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func newTestTranscoder(t *testing.T, opts TranscoderOptions) *Transcoder {
	t.Helper()
	if opts.AcquireTimeout == 0 {
		opts.AcquireTimeout = 5 * time.Second
	}
	if opts.SweepInterval == 0 {
		opts.SweepInterval = -1 // deterministic manual sweeps in unit tests
	}
	tc, err := NewTranscoderWithOptions(t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	tc.SetLogger(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { _ = tc.Close() })
	return tc
}

func TestTranscodeSingleFlightAndCacheHit(t *testing.T) {
	env := setupFakeFFmpeg(t)
	tc := newTestTranscoder(t, TranscoderOptions{MaxConcurrency: 2})

	const n = 16
	var wg sync.WaitGroup
	results := make([]string, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p, _, err := tc.GetOrCreate(context.Background(), env.srcPath, "mp3", "192k")
			results[i] = p
			errs[i] = err
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil || results[i] != results[0] {
			t.Fatalf("worker %d: path=%q err=%v", i, results[i], errs[i])
		}
	}
	if got := env.invocationCount(); got != 1 {
		t.Fatalf("expected single-flight to run ffmpeg once, ran %d times", got)
	}
	st, err := os.Stat(results[0])
	if err != nil || st.Mode().Perm() != 0o640 {
		t.Fatalf("cached file stat/perm = %v, %v (want 0640)", st, err)
	}

	// Second call is a cache hit: no new ffmpeg invocation.
	_, _, err = tc.GetOrCreate(context.Background(), env.srcPath, "mp3", "192k")
	if err != nil {
		t.Fatal(err)
	}
	if env.invocationCount() != 1 {
		t.Fatalf("cache hit invoked ffmpeg: %d", env.invocationCount())
	}
	// FLAC profile ignores bitrate in cache key and uses flac content type, without -b:a.
	f1, ct, err := tc.GetOrCreate(context.Background(), env.srcPath, "flac", "128k")
	if err != nil || ct != "audio/flac" {
		t.Fatalf("flac GetOrCreate = %v, %s", err, ct)
	}
	f2, _, _ := tc.GetOrCreate(context.Background(), env.srcPath, "flac", "320k")
	if f1 != f2 {
		t.Error("flac cache key should not vary by bitrate")
	}
	logB, _ := os.ReadFile(env.logPath)
	logStr := string(logB)
	lastIdx := strings.LastIndex(logStr, "INVOCATION ")
	lastLine := logStr[lastIdx:]
	if strings.Contains(lastLine, "-b:a") || !strings.Contains(lastLine, "-nostdin") || !strings.Contains(lastLine, "-threads 2") || !strings.Contains(lastLine, "flac") {
		t.Errorf("flac ffmpeg args incorrect: %s", lastLine)
	}
	// Distinct bitrates produce distinct mp3 cache entries.
	m96, _, err := tc.GetOrCreate(context.Background(), env.srcPath, "mp3", "96")
	if err != nil || m96 == results[0] {
		t.Fatalf("96k mp3 cache path = %q err=%v", m96, err)
	}
}

func TestTranscodeConcurrencyCapAndBusy(t *testing.T) {
	env := setupFakeFFmpeg(t)
	t.Setenv("FAKE_FFMPEG_SLEEP", "0.25")
	t.Setenv("FAKE_FFMPEG_MODE", "slow")
	tc := newTestTranscoder(t, TranscoderOptions{MaxConcurrency: 2, Timeout: 10 * time.Second, AcquireTimeout: 10 * time.Second})

	// Generate 6 distinct source files so cache keys differ.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		p := filepath.Join(filepath.Dir(env.srcPath), fmt.Sprintf("src-%d.wav", i))
		_ = os.WriteFile(p, []byte(fmt.Sprintf("src-%d", i)), 0o644)
		wg.Add(1)
		go func(p string) {
			defer wg.Done()
			_, _, err := tc.GetOrCreate(context.Background(), p, "mp3", "192k")
			if err != nil {
				t.Errorf("GetOrCreate: %v", err)
			}
		}(p)
	}
	wg.Wait()
	if mx := env.maxRunning(); mx > 2 || mx < 1 {
		t.Fatalf("observed max concurrent ffmpeg = %d, want <= 2 and > 0", mx)
	}
	if tc.ActiveCount() != 0 {
		t.Fatalf("ActiveCount after completion = %d, want 0", tc.ActiveCount())
	}

	// Busy path: acquire timeout of 100ms with a 1s slow job occupying the only slot.
	t.Setenv("FAKE_FFMPEG_SLEEP", "1.0")
	tc2 := newTestTranscoder(t, TranscoderOptions{MaxConcurrency: 1, Timeout: 10 * time.Second, AcquireTimeout: 120 * time.Millisecond})
	pA := filepath.Join(filepath.Dir(env.srcPath), "busy-a.wav")
	pB := filepath.Join(filepath.Dir(env.srcPath), "busy-b.wav")
	_ = os.WriteFile(pA, []byte("busy-a"), 0o644)
	_ = os.WriteFile(pB, []byte("busy-b"), 0o644)

	var firstErr error
	started := make(chan struct{})
	go func() {
		close(started)
		_, _, firstErr = tc2.GetOrCreate(context.Background(), pA, "mp3", "192k")
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for transcode job start signal")
	}
	// Wait until first job is actually running ffmpeg.
	deadline := time.Now().Add(2 * time.Second)
	for env.maxRunning() < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/stream?transcode=mp3", nil)
	tc2.ServeProfile(rec, req, pB, "mp3", "192k")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("busy status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") != "2" {
		t.Errorf("busy Retry-After = %q, want 2", rec.Header().Get("Retry-After"))
	}
	var eb map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &eb)
	if !strings.Contains(rec.Body.String(), "transcoding_busy") {
		t.Errorf("expected transcoding_busy JSON, got %s", rec.Body.String())
	}
	_ = firstErr
}

func TestTranscodeErrorsAreUniformAndCleanTemps(t *testing.T) {
	env := setupFakeFFmpeg(t)
	tc := newTestTranscoder(t, TranscoderOptions{})

	// Unsupported profile and bitrate -> 400 validation_error.
	for _, tcReq := range []struct{ prof, br string }{{"wav", "192k"}, {"mp3", "64k"}} {
		rec := httptest.NewRecorder()
		tc.ServeProfile(rec, httptest.NewRequest("GET", "/stream", nil), env.srcPath, tcReq.prof, tcReq.br)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "validation_error") {
			t.Errorf("profile=%q br=%q -> status %d body %s", tcReq.prof, tcReq.br, rec.Code, rec.Body.String())
		}
	}

	// Missing ffmpeg -> 501 not_supported.
	t.Setenv("PATH", t.TempDir())
	rec := httptest.NewRecorder()
	tc.ServeProfile(rec, httptest.NewRequest("GET", "/stream", nil), env.srcPath, "mp3", "192k")
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "not_supported") {
		t.Fatalf("no ffmpeg status = %d body = %s", rec.Code, rec.Body.String())
	}

	// Restore fake ffmpeg and test failure / empty output -> 502 transcode_failed without stderr leak.
	t.Setenv("PATH", env.binDir+string(os.PathListSeparator)+env.origPath)
	for _, mode := range []string{"fail", "empty"} {
		t.Setenv("FAKE_FFMPEG_MODE", mode)
		rec := httptest.NewRecorder()
		tc.ServeProfile(rec, httptest.NewRequest("GET", "/stream", nil), env.srcPath, "mp3", "192k")
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "transcode_failed") {
			t.Fatalf("mode %s status = %d body = %s", mode, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "/secret/private/path") || strings.Contains(rec.Body.String(), env.srcPath) {
			t.Errorf("error body leaked server paths: %s", rec.Body.String())
		}
		// Temp files must be cleaned up.
		entries, _ := os.ReadDir(tc.CacheDir())
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".transcode-") {
				t.Errorf("orphan temp file left after %s failure: %s", mode, e.Name())
			}
		}
	}

	// ServeProfile success headers and range support.
	t.Setenv("FAKE_FFMPEG_MODE", "ok")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tc.ServeProfile(w, r, env.srcPath, "mp3", "128k")
	}))
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	req.Header.Set("Range", "bytes=10-109")
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || len(body) != 100 {
		t.Fatalf("transcode range status=%d len=%d", resp.StatusCode, len(body))
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "private, no-transform" {
		t.Errorf("Cache-Control = %q", cc)
	}
}

func TestTranscodeContextCancelAndClose(t *testing.T) {
	env := setupFakeFFmpeg(t)
	t.Setenv("FAKE_FFMPEG_MODE", "slow")
	t.Setenv("FAKE_FFMPEG_SLEEP", "3")
	tc := newTestTranscoder(t, TranscoderOptions{MaxConcurrency: 2, Timeout: 10 * time.Second})

	// Caller context cancels while job runs in background; GetOrCreate returns promptly.
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, err := tc.GetOrCreate(ctx, env.srcPath, "mp3", "192k")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context deadline, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("context cancellation did not return promptly")
	}

	// Close must cancel running job and clean temp files promptly (process group kill).
	start = time.Now()
	_ = tc.Close()
	if time.Since(start) > 3*time.Second {
		t.Fatalf("Close took too long: %v", time.Since(start))
	}
	entries, _ := os.ReadDir(tc.CacheDir())
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".transcode-") {
			t.Errorf("temp file not cleaned after Close: %s", e.Name())
		}
	}
	if _, _, err := tc.GetOrCreate(context.Background(), env.srcPath, "mp3", "192k"); !errors.Is(err, ErrTranscoderClosed) {
		t.Fatalf("GetOrCreate after Close error = %v, want ErrTranscoderClosed", err)
	}
}

func TestTranscodeCacheSweepAndLRUProtection(t *testing.T) {
	env := setupFakeFFmpeg(t)
	// Tiny LRU budget of 1 MiB; each fake output is 4 KiB, so craft larger fake files directly in cache dir to test eviction.
	tc := newTestTranscoder(t, TranscoderOptions{CacheMaxMB: 1, CacheMaxAge: 0})

	// Build real cached file via GetOrCreate first.
	cachedPath, _, err := tc.GetOrCreate(context.Background(), env.srcPath, "mp3", "192k")
	if err != nil {
		t.Fatal(err)
	}

	// Non-transcode unrelated file and fresh orphan must never be deleted by sweep.
	unrelated := filepath.Join(tc.CacheDir(), "notes.txt")
	_ = os.WriteFile(unrelated, []byte("keep me"), 0o644)
	freshOrphan := filepath.Join(tc.CacheDir(), ".transcode-fresh")
	_ = os.WriteFile(freshOrphan, []byte("partial"), 0o640)
	oldOrphan := filepath.Join(tc.CacheDir(), ".transcode-old")
	_ = os.WriteFile(oldOrphan, []byte("old partial"), 0o640)
	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(oldOrphan, oldTime, oldTime)
	staleCache := filepath.Join(tc.CacheDir(), strings.Repeat("a", 64)+".mp3")
	_ = os.WriteFile(staleCache, make([]byte, 600*1024), 0o640)
	_ = os.Chtimes(staleCache, time.Now().Add(-48*time.Hour), time.Now().Add(-48*time.Hour))

	// Age sweep with maxAge 1h removes staleCache and oldOrphan, keeps unrelated & freshOrphan.
	if err := tc.CacheSweep(time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(staleCache); !os.IsNotExist(err) {
		t.Error("stale cache file should have been swept")
	}
	if _, err := os.Stat(oldOrphan); !os.IsNotExist(err) {
		t.Error("old orphan temp should have been swept")
	}
	for _, keep := range []string{unrelated, freshOrphan, cachedPath} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("file %s should not have been removed: %v", keep, err)
		}
	}

	// LRU eviction down to CacheMaxMB: add two 700 KiB files with distinct ages.
	lruOld := filepath.Join(tc.CacheDir(), strings.Repeat("b", 64)+".mp3")
	lruNew := filepath.Join(tc.CacheDir(), strings.Repeat("c", 64)+".mp3")
	_ = os.WriteFile(lruOld, make([]byte, 700*1024), 0o640)
	_ = os.WriteFile(lruNew, make([]byte, 700*1024), 0o640)
	now := time.Now()
	_ = os.Chtimes(lruOld, now.Add(-10*time.Minute), now.Add(-10*time.Minute))
	_ = os.Chtimes(lruNew, now.Add(-5*time.Minute), now.Add(-5*time.Minute))
	_ = os.Chtimes(cachedPath, now.Add(-20*time.Minute), now.Add(-20*time.Minute))

	tc.evictLRU()
	entries, _ := os.ReadDir(tc.CacheDir())
	var total int64
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".mp3") {
			st, _ := e.Info()
			total += st.Size()
		}
	}
	if total > 1024*1024 {
		t.Errorf("LRU cache size = %d bytes, want <= 1 MiB", total)
	}
	// Oldest (lruOld and cachedPath) evicted before lruNew.
	if _, err := os.Stat(lruNew); err != nil {
		t.Errorf("newest file should have survived LRU eviction: %v", err)
	}

	// In-use file is never evicted: create a huge file marked in-use and verify it survives.
	busyPath := filepath.Join(tc.CacheDir(), strings.Repeat("d", 64)+".mp3")
	_ = os.WriteFile(busyPath, make([]byte, 2*1024*1024), 0o640)
	_ = os.Chtimes(busyPath, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
	tc.mu.Lock()
	tc.inUse[busyPath] = 1
	tc.mu.Unlock()
	tc.evictLRU()
	if _, err := os.Stat(busyPath); err != nil {
		t.Error("in-use file was evicted!")
	}
	// Age sweep also skips in-use files.
	if err := tc.CacheSweep(time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(busyPath); err != nil {
		t.Error("in-use file was removed by age sweep!")
	}
	tc.mu.Lock()
	delete(tc.inUse, busyPath)
	tc.mu.Unlock()
}

func TestCappedBufferAndTruncate(t *testing.T) {
	w := &cappedBuffer{max: 10}
	n, err := w.Write([]byte("hello world, this is a long string"))
	if n != 38 && n != len("hello world, this is a long string") {
		t.Fatalf("Write returned short count %d", n)
	}
	if err != nil || len(w.String()) != 10 || w.String() != "hello worl" {
		t.Fatalf("capped buffer = %q", w.String())
	}
	if truncateString("abcdef", 3) != "abc" || truncateString("ab", 3) != "ab" {
		t.Fatal("truncateString failed")
	}
}
