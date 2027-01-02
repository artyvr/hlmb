package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/metadata"
)

// ErrScanIncomplete indicates a scan whose filesystem walk, root validation, or DB writes failed
// and which therefore skipped absent-track reconciliation.
var ErrScanIncomplete = errors.New("library scan did not complete cleanly; absent tracks were not reconciled")

// Scanner walks enabled library roots and synchronizes disk state with PostgreSQL.
type Scanner struct {
	store     *Store
	covers    *CoverCache
	logger    *slog.Logger
	workers   int
	batchSize int

	// dbMu serializes DB batch upsert transactions across roots scanned concurrently.
	dbMu sync.Mutex

	probeTimeout time.Duration

	// badFiles caches unchanged files that failed extraction/probe so periodic scans don't
	// repeatedly spawn ffprobe on the same broken file and flood scan_errors.
	// Bounded in memory to 50,000 entries; entries are invalidated by mtime/size change or manual force.
	badMu    sync.RWMutex
	badFiles map[[32]byte]badFileEntry

	errRunMu sync.Mutex
	errRunID uuid.UUID
	errRunAt time.Time
}

type badFileEntry struct {
	size  int64
	mtime time.Time
}

// NewScanner constructs a scanner with a bounded metadata worker pool.
// Optional batchSize defaults to 64 (1..1000).
func NewScanner(store *Store, covers *CoverCache, logger *slog.Logger, workers int, batchSize ...int) *Scanner {
	if workers < 1 {
		workers = 4
	}
	if logger == nil {
		logger = slog.Default()
	}
	bs := 64
	if len(batchSize) > 0 && batchSize[0] > 0 {
		bs = batchSize[0]
	}
	if bs > 1000 {
		bs = 1000
	}
	return &Scanner{
		store:        store,
		covers:       covers,
		logger:       logger,
		workers:      workers,
		batchSize:    bs,
		probeTimeout: metadata.DefaultProbeTimeout,
		badFiles:     make(map[[32]byte]badFileEntry),
	}
}

// SetProbeTimeout configures the maximum duration of a single ffprobe fallback invocation.
func (s *Scanner) SetProbeTimeout(d time.Duration) {
	if d > 0 {
		s.probeTimeout = d
	}
}

func (s *Scanner) effectiveProbeTimeout() time.Duration {
	if s.probeTimeout <= 0 {
		return metadata.DefaultProbeTimeout
	}
	return s.probeTimeout
}

// ScanSummary reports the outcome of a scan execution.
type ScanSummary struct {
	Run          *ScanRun `json:"run"`
	RootsScanned int      `json:"roots_scanned"`
}

type counters struct {
	added   atomic.Int64
	updated atomic.Int64
	errors  atomic.Int64
}

type fileJob struct {
	rel     string
	hexHash string
	hash    [32]byte
	size    int64
	mtime   time.Time
}

type extractedFile struct {
	job       fileJob
	info      *metadata.Info
	coverFile string
	err       error
}

type walkOutcome struct {
	err    error
	failed bool
}

type rootResult struct {
	removed int
	err     error
}

// Scan scans the given roots and records a scan run.
// Absent tracks are only reconciled when a root's entire walk and DB writes succeeded.
// Multiple roots are scanned concurrently (up to min(len(roots), min(4, workers))) for filesystem walk
// and metadata extraction while DB batch writes are serialized per scanner for deadlock-free commits.
func (s *Scanner) Scan(ctx context.Context, roots []Root) (*ScanSummary, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	var rootID *uuid.UUID
	if len(roots) == 1 {
		id := roots[0].ID
		rootID = &id
	}
	run, err := s.store.StartScanRun(ctx, rootID)
	if err != nil {
		return nil, fmt.Errorf("start scan run: %w", err)
	}
	c := &counters{}
	results := make([]rootResult, len(roots))

	// Bound TOTAL metadata extraction workers across concurrently scanned roots to s.workers:
	// spawning s.workers per root would multiply ffprobe processes (and peak RAM) by up to 4x.
	parallelism := s.workers
	if parallelism > 4 {
		parallelism = 4
	}
	if parallelism < 1 {
		parallelism = 1
	}
	if parallelism > len(roots) {
		parallelism = len(roots)
	}
	rootWorkers := rootWorkerCount(s.workers, parallelism)

	var wg sync.WaitGroup
	sem := make(chan struct{}, parallelism)
	for i := range roots {
		if ctx.Err() != nil {
			results[i].err = ctx.Err()
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			defer func() { <-sem }()
			n, err := s.scanRoot(ctx, run.ID, roots[idx], c, rootWorkers)
			results[idx] = rootResult{removed: n, err: err}
		}(i)
	}
	wg.Wait()

	removed := 0
	var scanErr error
	for _, r := range results {
		removed += r.removed
		if r.err != nil && scanErr == nil {
			scanErr = r.err
		}
	}

	status := "completed"
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(scanErr, context.Canceled) {
		status = "cancelled"
	} else if scanErr != nil {
		status = "failed"
	}

	fctx, fcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	if err := s.store.FinishScanRun(fctx, run.ID, status,
		int(c.added.Load()), int(c.updated.Load()), removed, int(c.errors.Load())); err != nil {
		s.logger.Error("finish scan run failed", "run_id", run.ID, "error", err)
		if scanErr == nil {
			scanErr = err
		}
	}
	fcancel()

	now := time.Now()
	run.Status = status
	run.FinishedAt = &now
	run.TracksAdded = int(c.added.Load())
	run.TracksUpdated = int(c.updated.Load())
	run.TracksRemoved = removed
	run.ErrorsCount = int(c.errors.Load())

	s.logger.Info("library scan finished",
		"run_id", run.ID, "status", status,
		"added", run.TracksAdded, "updated", run.TracksUpdated,
		"removed", run.TracksRemoved, "errors", run.ErrorsCount)
	return &ScanSummary{Run: run, RootsScanned: len(roots)}, scanErr
}

func (s *Scanner) recordScanError(ctx context.Context, runID uuid.UUID, path, msg string) {
	safePath := cleanDBText(path, 2000)
	if safePath == "" {
		safePath = "."
	}
	safeMsg := cleanDBText(msg, 2000)
	if safeMsg == "" {
		safeMsg = "unknown error"
	}
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.RecordScanError(recCtx, runID, safePath, safeMsg); err != nil {
		s.logger.Warn("failed to record scan error", "error", err)
	}
}

func (s *Scanner) validateRootDir(ctx context.Context, runID uuid.UUID, root Root, c *counters, logError bool) error {
	lst, err := os.Lstat(root.Path)
	if err != nil {
		if logError {
			s.recordScanError(ctx, runID, root.Label, err.Error())
			c.errors.Add(1)
		}
		return fmt.Errorf("%w: root inaccessible: %v", ErrScanIncomplete, err)
	}
	if !lst.IsDir() || lst.Mode()&os.ModeSymlink != 0 {
		msg := "library root is not a directory or is a symbolic link"
		if logError {
			s.recordScanError(ctx, runID, root.Label, msg)
			c.errors.Add(1)
		}
		return fmt.Errorf("%w: %s", ErrScanIncomplete, msg)
	}
	dir, err := os.Open(root.Path)
	if err != nil {
		if logError {
			s.recordScanError(ctx, runID, root.Label, err.Error())
			c.errors.Add(1)
		}
		return fmt.Errorf("%w: root unreadable: %v", ErrScanIncomplete, err)
	}
	_ = dir.Close()
	return nil
}

// rootWorkerCount divides the scanner's global worker budget between parallel root scans.
// Total extraction workers never exceed workers even when multiple roots are scanned at once.
func rootWorkerCount(workers, parallelRoots int) int {
	if workers < 1 {
		workers = 1
	}
	if parallelRoots < 1 {
		parallelRoots = 1
	}
	n := workers / parallelRoots
	if n < 1 {
		n = 1
	}
	return n
}

func (s *Scanner) scanRoot(ctx context.Context, runID uuid.UUID, root Root, c *counters, workers int) (int, error) {
	if workers < 1 {
		workers = s.workers
	}
	if err := s.validateRootDir(ctx, runID, root, c, true); err != nil {
		return 0, err
	}
	states, err := s.store.loadCompactFileStates(ctx, root.ID)
	if err != nil {
		return 0, err
	}
	var statesMu sync.RWMutex

	jobs := make(chan fileJob, workers*4)
	results := make(chan extractedFile, s.batchSize*2)
	walkCh := make(chan walkOutcome, 1)

	var workerWG sync.WaitGroup
	for i := 0; i < workers; i++ {
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case job, ok := <-jobs:
					if !ok {
						return
					}
					res := s.runExtractSafe(ctx, root, job)
					select {
					case results <- res:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}
	go func() {
		workerWG.Wait()
		close(results)
	}()

	go func() {
		defer close(jobs)
		wOut := s.walkRoot(ctx, runID, root, jobs, states, &statesMu, c)
		walkCh <- wOut
	}()

	// Single DB writer applies batches; s.dbMu serializes commits across parallel roots.
	batch := make([]extractedFile, 0, s.batchSize)
	dbFailed := false
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if ctx.Err() == nil && !dbFailed {
			upserts := make([]TrackUpsert, 0, len(batch))
			existing := make(map[string]FileState, len(batch))
			upsertJobs := make([]fileJob, 0, len(batch))
			for _, res := range batch {
				if res.err != nil {
					continue
				}
				upserts = append(upserts, TrackUpsert{
					Rel: res.job.rel, Info: res.info, FileSize: res.job.size,
					Mtime: res.job.mtime, CoverFile: res.coverFile,
				})
				upsertJobs = append(upsertJobs, res.job)
			}
			if len(upserts) > 0 {
				statesMu.RLock()
				for _, j := range upsertJobs {
					if st, ok := states[j.hash]; ok && st.id != uuid.Nil {
						existing[j.hexHash] = FileState{
							ID: st.id, Mtime: st.mtime, Size: st.size,
							Overrides: st.overrides, ScanStatus: st.status,
						}
					}
				}
				statesMu.RUnlock()

				s.dbMu.Lock()
				resultsOut, upErr := s.store.UpsertTrackBatch(ctx, root.ID, upserts, existing)
				s.dbMu.Unlock()
				if upErr != nil {
					dbFailed = true
					c.errors.Add(int64(len(upserts)))
					s.recordScanError(ctx, runID, root.Label, upErr.Error())
				} else {
					statesMu.Lock()
					for i, ur := range resultsOut {
						j := upsertJobs[i]
						st := states[j.hash]
						st.id = ur.TrackID
						st.mtime = j.mtime.UTC().Truncate(time.Microsecond)
						st.size = j.size
						st.status = "active"
						st.seen = true
						states[j.hash] = st
						s.clearBad(j.hash)
						if ur.Added {
							c.added.Add(1)
						} else {
							c.updated.Add(1)
						}
					}
					statesMu.Unlock()
				}
			}
		}
		for _, res := range batch {
			if res.err != nil {
				c.errors.Add(1)
				s.recordScanError(ctx, runID, res.job.rel, res.err.Error())
				s.markBad(res.job.hash, res.job.size, res.job.mtime)
			}
		}
		batch = batch[:0]
	}

	for res := range results {
		batch = append(batch, res)
		if len(batch) >= s.batchSize {
			flush()
		}
	}
	flush()
	wOut := <-walkCh

	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if wOut.err != nil {
		return 0, wOut.err
	}
	if wOut.failed || dbFailed {
		return 0, ErrScanIncomplete
	}

	// Reconcile ONLY tracks not seen on disk (O(absent) by primary key, no temp table of present hashes).
	statesMu.RLock()
	absentIDs := make([]uuid.UUID, 0)
	for _, st := range states {
		if !st.seen && st.id != uuid.Nil && st.status != "deleted" {
			absentIDs = append(absentIDs, st.id)
		}
	}
	statesMu.RUnlock()

	removed := 0
	if len(absentIDs) > 0 {
		removed, err = s.store.MarkAbsentTrackIDs(ctx, root.ID, absentIDs)
		if err != nil {
			return 0, fmt.Errorf("mark absent tracks: %w", err)
		}
	}
	if err := s.store.MarkRootScanned(ctx, root.ID); err != nil {
		return removed, err
	}
	return removed, nil
}

func (s *Scanner) walkRoot(ctx context.Context, runID uuid.UUID, root Root, jobs chan<- fileJob,
	states map[[32]byte]compactFileState, statesMu *sync.RWMutex, c *counters) walkOutcome {
	return s.walkTree(ctx, runID, root, root.Path, jobs, states, statesMu, c, false)
}

func (s *Scanner) walkTree(ctx context.Context, runID uuid.UUID, root Root, startDir string, jobs chan<- fileJob,
	states map[[32]byte]compactFileState, statesMu *sync.RWMutex, c *counters, force bool) walkOutcome {
	var walkFailed bool
	relOf := func(full string) string {
		if r, err := filepath.Rel(root.Path, full); err == nil {
			return filepath.ToSlash(r)
		}
		return full
	}

	retErr := filepath.WalkDir(startDir, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			c.errors.Add(1)
			walkFailed = true
			s.recordScanError(ctx, runID, relOf(full), err.Error())
			if full == startDir {
				// Root/start directory itself cannot be walked (unmounted, permission denied, etc.).
				return err
			}
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := d.Name()
		if full != startDir && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Never follow symlinks (files or directories), never open non-regular files.
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		if !metadata.SupportedExtensions[ext] {
			return nil
		}
		rel := relOf(full)
		if err := ValidateRelativePath(rel); err != nil || !utf8.ValidString(rel) {
			c.errors.Add(1)
			msg := "invalid relative file path"
			if err != nil {
				msg = err.Error()
			}
			s.recordScanError(ctx, runID, cleanDBText(rel, 512), msg)
			return nil
		}
		st, err := d.Info()
		if err != nil {
			c.errors.Add(1)
			walkFailed = true
			s.recordScanError(ctx, runID, rel, err.Error())
			return nil
		}
		mtime := st.ModTime().UTC()
		sha := pathSHA(rel)
		// Mark seen only for tracks already known in DB; new paths are simply absent from states
		// (states contains ONLY real DB rows, never uuid.Nil placeholders).
		statesMu.Lock()
		prev, ok := states[sha]
		if ok {
			prev.seen = true
			states[sha] = prev
		}
		statesMu.Unlock()

		// Skip only if already active AND size+mtime unchanged (restores missing/deleted files automatically).
		if !force && ok && prev.status == "active" && prev.size == st.Size() && absDuration(prev.mtime, mtime) < time.Millisecond {
			return nil
		}
		if !force && s.isKnownBad(sha, st.Size(), mtime) {
			// Unchanged known-bad file: already recorded, don't burn CPU on ffprobe again.
			return nil
		}

		job := fileJob{rel: rel, hexHash: hex.EncodeToString(sha[:]), hash: sha, size: st.Size(), mtime: mtime}
		select {
		case jobs <- job:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	if ctx.Err() != nil {
		return walkOutcome{err: ctx.Err(), failed: true}
	}
	if retErr != nil || walkFailed {
		if retErr == nil {
			retErr = ErrScanIncomplete
		}
		return walkOutcome{err: fmt.Errorf("%w: %v", ErrScanIncomplete, retErr), failed: true}
	}
	return walkOutcome{}
}

func pathSHA(rel string) [32]byte {
	return sha256.Sum256([]byte(rel))
}

func (s *Scanner) runExtractSafe(ctx context.Context, root Root, job fileJob) (out extractedFile) {
	defer func() {
		if r := recover(); r != nil {
			// A single corrupt file causing a panic in tag parsing must never kill a worker or the scan.
			out = extractedFile{job: job, err: fmt.Errorf("metadata extraction recovered panic: %v", r)}
		}
	}()
	return s.extractOne(ctx, root, job)
}

func (s *Scanner) extractOne(ctx context.Context, root Root, job fileJob) extractedFile {
	if ctx.Err() != nil {
		return extractedFile{job: job, err: ctx.Err()}
	}
	safePath, err := SafeJoin(root.Path, job.rel)
	if err != nil {
		return extractedFile{job: job, err: err}
	}
	info, err := metadata.ExtractWithOptions(ctx, safePath, metadata.ExtractOptions{
		ProbeTimeout: s.effectiveProbeTimeout(),
		RootPath:     root.Path,
	})
	if err != nil {
		return extractedFile{job: job, err: err}
	}
	coverFile := ""
	if s.covers != nil && len(info.CoverData) > 0 {
		coverFile, err = s.covers.Store(info.CoverData, info.CoverExt)
		if err != nil {
			s.logger.Warn("store cover failed", "path", cleanDBText(job.rel, 256), "error", err)
			coverFile = ""
		}
	}
	return extractedFile{job: job, info: info, coverFile: coverFile}
}

func (s *Scanner) isKnownBad(h [32]byte, size int64, mtime time.Time) bool {
	s.badMu.RLock()
	bf, ok := s.badFiles[h]
	s.badMu.RUnlock()
	return ok && bf.size == size && absDuration(bf.mtime, mtime) < time.Millisecond
}

func (s *Scanner) markBad(h [32]byte, size int64, mtime time.Time) {
	s.badMu.Lock()
	if len(s.badFiles) >= 50000 {
		s.badFiles = make(map[[32]byte]badFileEntry)
	}
	s.badFiles[h] = badFileEntry{size: size, mtime: mtime}
	s.badMu.Unlock()
}

func (s *Scanner) clearBad(h [32]byte) {
	s.badMu.Lock()
	delete(s.badFiles, h)
	s.badMu.Unlock()
}

// ForgetBadFile clears cached failure state for a path so an explicit reprocess retries immediately.
func (s *Scanner) ForgetBadFile(rel string) {
	h := pathSHA(rel)
	s.clearBad(h)
}

func absDuration(a, b time.Time) time.Duration {
	d := a.Sub(b)
	if d < 0 {
		return -d
	}
	return d
}
