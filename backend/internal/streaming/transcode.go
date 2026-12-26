package streaming

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Profile describes an on-demand transcode target.
type Profile struct {
	Format      string
	ContentType string
	Bitrate     string
	Lossless    bool
	Args        []string
}

var Profiles = map[string]Profile{
	"mp3":  {Format: "mp3", ContentType: "audio/mpeg", Bitrate: "192k", Args: []string{"-codec:a", "libmp3lame", "-f", "mp3"}},
	"aac":  {Format: "aac", ContentType: "audio/aac", Bitrate: "192k", Args: []string{"-codec:a", "aac", "-f", "adts"}},
	"opus": {Format: "opus", ContentType: "audio/ogg", Bitrate: "192k", Args: []string{"-codec:a", "libopus", "-f", "ogg"}},
	"flac": {Format: "flac", ContentType: "audio/flac", Lossless: true, Args: []string{"-codec:a", "flac", "-f", "flac"}},
}

var (
	ErrUnsupportedProfile = errors.New("unsupported transcode profile")
	ErrInvalidBitrate     = errors.New("invalid bitrate")
	ErrFFmpegUnavailable  = errors.New("ffmpeg is not available on this server")
	ErrTranscodeFailed    = errors.New("transcode failed")
	ErrTranscodeBusy      = errors.New("transcode capacity is busy")
	ErrTranscoderClosed   = errors.New("transcoder is closed")
)

var (
	cacheFileRE   = regexp.MustCompile(`^[a-f0-9]{64}\.(mp3|aac|opus|flac)$`)
	orphanTempRE  = regexp.MustCompile(`^\.transcode-`)
	touchInterval = time.Hour
)

type transcodeCall struct {
	done   chan struct{}
	target string
	ct     string
	err    error
}

// TranscoderOptions configures bounded transcoding and cache management.
type TranscoderOptions struct {
	MaxConcurrency int           // default 2 (1..32)
	Timeout        time.Duration // default 5m
	CacheMaxMB     int           // default 2048 when negative or unset via NewTranscoder; 0 = unlimited
	CacheMaxAge    time.Duration // default 168h when negative; 0 = disable age eviction
	AcquireTimeout time.Duration // max time to wait for an ffmpeg slot, default 15s
	SweepInterval  time.Duration // background sweep period, default 5m; negative disables background sweeper
}

// Transcoder caches on-demand FFmpeg transcodes under cacheDir/transcode.
type Transcoder struct {
	cacheDir       string
	maxConcurrency int
	timeout        time.Duration
	cacheMaxMB     int
	cacheMaxAge    time.Duration
	acquireTimeout time.Duration
	sweepInterval  time.Duration

	sem    chan struct{}
	logger *slog.Logger

	mu       sync.Mutex
	inflight map[string]*transcodeCall
	inUse    map[string]int
	closed   bool

	sweepMu   sync.Mutex
	baseCtx   context.Context
	cancel    context.CancelFunc
	sweepWG   sync.WaitGroup
	jobWG     sync.WaitGroup
	closeOnce sync.Once

	running   atomic.Int64
	cacheHits atomic.Int64
}

// NewTranscoder creates a Transcoder with production defaults and starts its background sweeper.
func NewTranscoder(cacheDir string) (*Transcoder, error) {
	return NewTranscoderWithOptions(cacheDir, TranscoderOptions{
		CacheMaxMB:  2048,
		CacheMaxAge: 168 * time.Hour,
	})
}

// NewTranscoderWithOptions creates a configurable Transcoder.
func NewTranscoderWithOptions(cacheDir string, opts TranscoderOptions) (*Transcoder, error) {
	if cacheDir == "" {
		cacheDir = os.TempDir()
	}
	dir := filepath.Join(cacheDir, "transcode")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create transcode cache: %w", err)
	}
	if opts.MaxConcurrency <= 0 {
		opts.MaxConcurrency = 2
	}
	if opts.MaxConcurrency > 32 {
		opts.MaxConcurrency = 32
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Minute
	}
	if opts.AcquireTimeout <= 0 {
		opts.AcquireTimeout = 15 * time.Second
	}
	if opts.CacheMaxMB < 0 {
		opts.CacheMaxMB = 2048
	}
	if opts.CacheMaxAge < 0 {
		opts.CacheMaxAge = 168 * time.Hour
	}
	if opts.SweepInterval == 0 {
		opts.SweepInterval = 5 * time.Minute
	}

	baseCtx, cancel := context.WithCancel(context.Background())
	t := &Transcoder{
		cacheDir:       dir,
		maxConcurrency: opts.MaxConcurrency,
		timeout:        opts.Timeout,
		cacheMaxMB:     opts.CacheMaxMB,
		cacheMaxAge:    opts.CacheMaxAge,
		acquireTimeout: opts.AcquireTimeout,
		sweepInterval:  opts.SweepInterval,
		sem:            make(chan struct{}, opts.MaxConcurrency),
		logger:         slog.Default(),
		inflight:       make(map[string]*transcodeCall),
		inUse:          make(map[string]int),
		baseCtx:        baseCtx,
		cancel:         cancel,
	}

	if opts.SweepInterval > 0 {
		t.sweepWG.Add(1)
		go t.sweeperLoop()
	}
	return t, nil
}

// SetLogger attaches a structured logger for truncated server-side transcode diagnostics.
func (t *Transcoder) SetLogger(l *slog.Logger) {
	if l != nil {
		t.logger = l
	}
}

func (t *Transcoder) sweeperLoop() {
	defer t.sweepWG.Done()
	ticker := time.NewTicker(t.sweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-t.baseCtx.Done():
			return
		case <-ticker.C:
			if err := t.CacheSweep(t.cacheMaxAge); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.logger.Debug("periodic transcode cache sweep failed", "error", err)
			}
			t.evictLRU()
		}
	}
}

// ActiveCount returns the number of FFmpeg processes currently running.
func (t *Transcoder) ActiveCount() int { return int(t.running.Load()) }

// MaxConcurrency returns the configured simultaneous FFmpeg cap.
func (t *Transcoder) MaxConcurrency() int { return t.maxConcurrency }

// CacheDir returns the transcode cache directory path (useful for diagnostics/tests).
func (t *Transcoder) CacheDir() string { return t.cacheDir }

// Close cancels in-flight FFmpeg jobs, stops the background sweeper, and waits for cleanup.
func (t *Transcoder) Close() error {
	if t == nil {
		return nil
	}
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		t.mu.Unlock()
		t.cancel()
		t.sweepWG.Wait()
		t.jobWG.Wait()
	})
	return nil
}

func (t *Transcoder) waitCall(ctx context.Context, c *transcodeCall) (string, string, error) {
	select {
	case <-ctx.Done():
		return "", "", ctx.Err()
	case <-c.done:
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		return c.target, c.ct, c.err
	}
}

func (t *Transcoder) finishCall(key string, c *transcodeCall, target, ct string, err error) {
	t.mu.Lock()
	c.target, c.ct, c.err = target, ct, err
	delete(t.inflight, key)
	close(c.done)
	t.mu.Unlock()
}

func (t *Transcoder) cacheHit(target string) bool {
	st, err := os.Stat(target)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return false
	}
	now := time.Now()
	if now.Sub(st.ModTime()) > touchInterval {
		_ = os.Chtimes(target, now, now)
	}
	return true
}

// GetOrCreate returns a cached transcoded file path, creating it on demand with single-flight deduplication.
func (t *Transcoder) GetOrCreate(ctx context.Context, srcPath, profile, bitrate string) (string, string, error) {
	p, ok := Profiles[strings.ToLower(strings.TrimSpace(profile))]
	if !ok {
		return "", "", ErrUnsupportedProfile
	}
	brKey := "lossless"
	if !p.Lossless {
		b, err := ParseBitrateStrict(bitrate)
		if err != nil {
			return "", "", err
		}
		brKey = b
	}

	st, err := os.Stat(srcPath)
	if err != nil {
		return "", "", err
	}
	if !st.Mode().IsRegular() {
		return "", "", ErrTranscodeFailed
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%s|%s", srcPath, st.Size(), st.ModTime().UnixNano(), p.Format, brKey)))
	keyHex := hex.EncodeToString(key[:])
	name := keyHex + "." + p.Format
	target := filepath.Join(t.cacheDir, name)

	if t.cacheHit(target) {
		t.cacheHits.Add(1)
		return target, p.ContentType, nil
	}

	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", "", ErrFFmpegUnavailable
	}

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return "", "", ErrTranscoderClosed
	}
	if c, ok := t.inflight[keyHex]; ok {
		t.mu.Unlock()
		return t.waitCall(ctx, c)
	}
	c := &transcodeCall{done: make(chan struct{})}
	t.inflight[keyHex] = c
	t.jobWG.Add(1)
	t.mu.Unlock()

	go func() {
		defer t.jobWG.Done()
		t.runJob(ctx, c, keyHex, ffmpegBin, srcPath, p, brKey, target)
	}()

	return t.waitCall(ctx, c)
}

func (t *Transcoder) runJob(_ context.Context, c *transcodeCall, key, ffmpegBin, srcPath string, p Profile, brKey, target string) {
	// runJobBody releases the semaphore slot and active-process counter via its own
	// defers BEFORE it returns. Only then do we close c.done (in finishCall), so any
	// caller woken by GetOrCreate observes ActiveCount()==released and a free slot.
	targetOut, ct, err := t.runJobBody(ffmpegBin, srcPath, p, brKey, target)
	t.finishCall(key, c, targetOut, ct, err)
	if err == nil {
		// Best-effort cache size enforcement after publishing the result.
		t.enforceCacheLimits()
	}
}

func (t *Transcoder) runJobBody(ffmpegBin, srcPath string, p Profile, brKey, target string) (string, string, error) {
	jobCtx, cancel := context.WithTimeout(t.baseCtx, t.timeout)
	defer cancel()

	// Acquire an ffmpeg slot with a bounded timeout.
	acquireCtx, cancelAcquire := context.WithTimeout(jobCtx, t.acquireTimeout)
	select {
	case t.sem <- struct{}{}:
		cancelAcquire()
	case <-acquireCtx.Done():
		cancelAcquire()
		err := ErrTranscodeBusy
		if jobCtx.Err() != nil || t.baseCtx.Err() != nil {
			err = context.DeadlineExceeded
			if errors.Is(t.baseCtx.Err(), context.Canceled) || errors.Is(jobCtx.Err(), context.Canceled) {
				err = context.Canceled
			}
		}
		return "", "", err
	}
	defer func() { <-t.sem }()

	// Another process or finished prior job may have populated the cache while waiting for a slot.
	if t.cacheHit(target) {
		return target, p.ContentType, nil
	}

	t.running.Add(1)
	defer t.running.Add(-1)

	// Job continues within its own bounded timeout even if one waiter disconnects, so
	// remaining single-flight waiters still get a populated cache entry.
	if err := t.buildArtifact(jobCtx, ffmpegBin, srcPath, target, p, brKey); err != nil {
		if errors.Is(t.baseCtx.Err(), context.Canceled) || errors.Is(jobCtx.Err(), context.Canceled) {
			return "", "", context.Canceled
		}
		return "", "", ErrTranscodeFailed
	}
	return target, p.ContentType, nil
}

// buildArtifact runs one FFmpeg job into a temp file and atomically renames it into place.
// Temp files are always removed before buildArtifact returns (so callers woken by finishCall never see them).
func (t *Transcoder) buildArtifact(jobCtx context.Context, ffmpegBin, srcPath, target string, p Profile, brKey string) error {
	tmp, err := os.CreateTemp(t.cacheDir, ".transcode-*")
	if err != nil {
		return ErrTranscodeFailed
	}
	tmpName := tmp.Name()
	_ = tmp.Close()
	defer func() { _ = os.Remove(tmpName) }()

	args := []string{"-v", "error", "-y", "-nostdin", "-threads", "2", "-i", srcPath, "-vn"}
	if !p.Lossless {
		args = append(args, "-b:a", brKey)
	}
	args = append(args, p.Args...)
	args = append(args, tmpName)

	cmd := exec.CommandContext(jobCtx, ffmpegBin, args...)
	cmd.Stdin = nil
	// Put ffmpeg in its own process group and kill the whole group on cancel/timeout so child processes
	// cannot keep stderr pipes open (bounded by WaitDelay as well).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 2 * time.Second
	stderr := &cappedBuffer{max: 16 << 10}
	cmd.Stderr = stderr
	if runErr := cmd.Run(); runErr != nil {
		t.logger.Warn("ffmpeg exited with error", "profile", p.Format, "stderr", truncateString(stderr.String(), 512))
		return ErrTranscodeFailed
	}

	outStat, err := os.Stat(tmpName)
	if err != nil || !outStat.Mode().IsRegular() || outStat.Size() == 0 {
		return ErrTranscodeFailed
	}
	if err := os.Chmod(tmpName, 0o640); err != nil {
		return ErrTranscodeFailed
	}
	if err := os.Rename(tmpName, target); err != nil {
		if _, statErr := os.Stat(target); statErr != nil {
			return ErrTranscodeFailed
		}
	}
	return nil
}

type cappedBuffer struct {
	b   []byte
	max int
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	rem := w.max - len(w.b)
	if rem > 0 {
		if len(p) > rem {
			w.b = append(w.b, p[:rem]...)
		} else {
			w.b = append(w.b, p...)
		}
	}
	return n, nil
}

func (w *cappedBuffer) String() string { return string(w.b) }

func truncateString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func writeStreamJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeStreamError(w http.ResponseWriter, status int, code, msg string) {
	writeStreamJSON(w, status, map[string]any{
		"error": map[string]any{"code": code, "message": msg},
	})
}

// ServeProfile streams a cached/built transcode with HTTP Range support and uniform JSON errors.
func (t *Transcoder) ServeProfile(w http.ResponseWriter, r *http.Request, srcPath, profile, bitrate string) {
	target, ct, err := t.GetOrCreate(r.Context(), srcPath, profile, bitrate)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		switch {
		case errors.Is(err, ErrUnsupportedProfile), errors.Is(err, ErrInvalidBitrate):
			writeStreamError(w, http.StatusBadRequest, "validation_error", "unsupported transcode profile or bitrate")
		case errors.Is(err, ErrFFmpegUnavailable):
			writeStreamError(w, http.StatusNotImplemented, "not_supported", "transcoding is unavailable (ffmpeg not installed)")
		case errors.Is(err, ErrTranscodeBusy):
			w.Header().Set("Retry-After", "2")
			writeStreamError(w, http.StatusServiceUnavailable, "transcoding_busy", "transcode capacity is busy, retry shortly")
		case os.IsNotExist(err):
			writeStreamError(w, http.StatusNotFound, "not_found", "track file not found")
		case errors.Is(err, ErrTranscoderClosed), errors.Is(err, context.Canceled):
			w.Header().Set("Retry-After", "5")
			writeStreamError(w, http.StatusServiceUnavailable, "service_unavailable", "transcoder is shutting down")
		default:
			writeStreamError(w, http.StatusBadGateway, "transcode_failed", "audio transcoding failed")
		}
		return
	}

	// Increment inUse while holding t.mu (the same mutex used by removeIfUnused) so a
	// background sweeper/LRU eviction cannot unlink target between GetOrCreate and Open.
	t.mu.Lock()
	t.inUse[target]++
	f, err := os.Open(target)
	if err != nil {
		t.inUse[target]--
		if t.inUse[target] <= 0 {
			delete(t.inUse, target)
		}
		t.mu.Unlock()
		writeStreamError(w, http.StatusNotFound, "not_found", "transcoded file not found")
		return
	}
	t.mu.Unlock()
	defer func() {
		_ = f.Close()
		t.mu.Lock()
		t.inUse[target]--
		if t.inUse[target] <= 0 {
			delete(t.inUse, target)
		}
		t.mu.Unlock()
	}()

	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		writeStreamError(w, http.StatusNotFound, "not_found", "transcoded file not found")
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "private, no-transform")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filepath.Base(target), st.ModTime(), f)
}

// ParseBitrate maps legacy bitrate values to a supported canonical value (default 192k).
// Handlers should prefer ParseBitrateStrict to reject invalid non-empty input with 400.
func ParseBitrate(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "192k"
	}
	digits := strings.TrimSuffix(s, "k")
	if b, err := ParseBitrateStrict(digits); err == nil {
		return b
	}
	return "192k"
}

// ParseBitrateStrict accepts only 96, 128, 192, 256, 320 (with optional 'k' suffix, case-insensitive).
// Empty input returns the default "192k"; any other non-empty value returns ErrInvalidBitrate.
func ParseBitrateStrict(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "192k", nil
	}
	digits := strings.TrimSuffix(s, "k")
	if digits == "" {
		return "", fmt.Errorf("%w: %q", ErrInvalidBitrate, raw)
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return "", fmt.Errorf("%w: %q", ErrInvalidBitrate, raw)
		}
	}
	switch digits {
	case "96", "128", "192", "256", "320":
		return digits + "k", nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidBitrate, raw)
	}
}

// CacheSweep removes idle cache files older than maxAge (if >0) and orphaned .transcode-* temp files older than 1h.
// Files currently open for serving are never removed, and unrelated files in the cache directory are untouched.
func (t *Transcoder) CacheSweep(maxAge time.Duration) error {
	t.sweepMu.Lock()
	defer t.sweepMu.Unlock()
	return t.sweepAgeLocked(time.Now(), maxAge)
}

func (t *Transcoder) sweepAgeLocked(now time.Time, maxAge time.Duration) error {
	entries, err := os.ReadDir(t.cacheDir)
	if err != nil {
		return err
	}
	orphanCutoff := now.Add(-time.Hour)
	var ageCutoff time.Time
	if maxAge > 0 {
		ageCutoff = now.Add(-maxAge)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		isCache := cacheFileRE.MatchString(name)
		isOrphan := orphanTempRE.MatchString(name)
		if !isCache && !isOrphan {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(t.cacheDir, name)
		if isOrphan {
			if info.ModTime().Before(orphanCutoff) {
				t.removeIfUnused(full)
			}
			continue
		}
		if !ageCutoff.IsZero() && info.ModTime().Before(ageCutoff) {
			t.removeIfUnused(full)
		}
	}
	return nil
}

func (t *Transcoder) removeIfUnused(path string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.inUse[path] > 0 {
		return false
	}
	if err := os.Remove(path); err != nil {
		return false
	}
	return true
}

type cacheEntry struct {
	path  string
	size  int64
	mtime time.Time
}

func (t *Transcoder) enforceCacheLimits() {
	t.sweepMu.Lock()
	defer t.sweepMu.Unlock()
	now := time.Now()
	_ = t.sweepAgeLocked(now, t.cacheMaxAge)
	t.evictLRULocked(now)
}

func (t *Transcoder) evictLRU() {
	t.sweepMu.Lock()
	defer t.sweepMu.Unlock()
	t.evictLRULocked(time.Now())
}

func (t *Transcoder) evictLRULocked(_ time.Time) {
	if t.cacheMaxMB <= 0 {
		return
	}
	entries, err := os.ReadDir(t.cacheDir)
	if err != nil {
		return
	}
	maxBytes := int64(t.cacheMaxMB) * 1024 * 1024
	var files []cacheEntry
	var total int64
	for _, e := range entries {
		if e.IsDir() || !cacheFileRE.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, cacheEntry{
			path:  filepath.Join(t.cacheDir, e.Name()),
			size:  info.Size(),
			mtime: info.ModTime(),
		})
		total += info.Size()
	}
	if total <= maxBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].mtime.Equal(files[j].mtime) {
			return files[i].path < files[j].path
		}
		return files[i].mtime.Before(files[j].mtime)
	})
	for _, f := range files {
		if total <= maxBytes {
			break
		}
		if t.removeIfUnused(f.path) {
			total -= f.size
		}
	}
}
