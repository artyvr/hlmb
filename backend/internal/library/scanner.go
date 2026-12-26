package library

import (
	"context"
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
	return &Scanner{store: store, covers: covers, logger: logger, workers: workers, batchSize: bs}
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

// Scan scans the given roots and records a scan run.
// Absent tracks are only reconciled when a root's entire walk and DB writes succeeded.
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
	removed := 0
	var scanErr error

	for _, root := range roots {
		if err := ctx.Err(); err != nil {
			scanErr = err
			break
		}
		n, err := s.scanRoot(ctx, run.ID, root, c)
		removed += n
		if err != nil {
			if scanErr == nil {
				scanErr = err
			}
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

func (s *Scanner) scanRoot(ctx context.Context, runID uuid.UUID, root Root, c *counters) (int, error) {
	// Validate root path is an existing, readable, non-symlink directory before touching DB state.
	lst, err := os.Lstat(root.Path)
	if err != nil {
		s.recordScanError(ctx, runID, root.Label, err.Error())
		c.errors.Add(1)
		return 0, fmt.Errorf("%w: root inaccessible: %v", ErrScanIncomplete, err)
	}
	if !lst.IsDir() || lst.Mode()&os.ModeSymlink != 0 {
		msg := "library root is not a directory or is a symbolic link"
		s.recordScanError(ctx, runID, root.Label, msg)
		c.errors.Add(1)
		return 0, fmt.Errorf("%w: %s", ErrScanIncomplete, msg)
	}
	dir, err := os.Open(root.Path)
	if err != nil {
		s.recordScanError(ctx, runID, root.Label, err.Error())
		c.errors.Add(1)
		return 0, fmt.Errorf("%w: root unreadable: %v", ErrScanIncomplete, err)
	}
	_ = dir.Close()

	states, err := s.store.LoadFileStates(ctx, root.ID)
	if err != nil {
		return 0, err
	}
	var statesMu sync.RWMutex

	// `seen` is written and read exclusively by the walker goroutine.
	seen := make(map[string]struct{}, len(states))
	jobs := make(chan fileJob, s.workers*4)
	results := make(chan extractedFile, s.batchSize*2)
	walkCh := make(chan walkOutcome, 1)

	// Metadata workers extract tags and cover art without touching PostgreSQL.
	var workerWG sync.WaitGroup
	for i := 0; i < s.workers; i++ {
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
					results <- s.extractOne(ctx, root, job)
				}
			}
		}()
	}
	go func() {
		workerWG.Wait()
		close(results)
	}()

	// Walker runs concurrently with the single DB writer so bounded queues cannot deadlock.
	go func() {
		defer close(jobs)
		wOut := s.walkRoot(ctx, runID, root, jobs, seen, states, &statesMu, c)
		walkCh <- wOut
	}()

	// Single DB writer applies batches in one transaction per batch.
	batch := make([]extractedFile, 0, s.batchSize)
	dbFailed := false
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if ctx.Err() == nil && !dbFailed {
			upserts := make([]TrackUpsert, 0, len(batch))
			for _, res := range batch {
				if res.err != nil {
					continue
				}
				upserts = append(upserts, TrackUpsert{
					Rel: res.job.rel, Info: res.info, FileSize: res.job.size,
					Mtime: res.job.mtime, CoverFile: res.coverFile,
				})
			}
			if len(upserts) > 0 {
				statesMu.Lock()
				resultsOut, upErr := s.store.UpsertTrackBatch(ctx, root.ID, upserts, states)
				statesMu.Unlock()
				if upErr != nil {
					dbFailed = true
					c.errors.Add(int64(len(upserts)))
					s.recordScanError(ctx, runID, root.Label, upErr.Error())
				} else {
					for _, ur := range resultsOut {
						if ur.Added {
							c.added.Add(1)
						} else {
							c.updated.Add(1)
						}
					}
				}
			}
		}
		for _, res := range batch {
			if res.err != nil {
				c.errors.Add(1)
				s.recordScanError(ctx, runID, res.job.rel, res.err.Error())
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

	// Complete, clean walk: reconcile absent tracks with a non-nil seen slice.
	seenList := make([]string, 0, len(seen))
	for h := range seen {
		seenList = append(seenList, h)
	}
	removed, err := s.store.MarkAbsentTracks(ctx, root.ID, seenList)
	if err != nil {
		return 0, fmt.Errorf("mark absent tracks: %w", err)
	}
	if err := s.store.MarkRootScanned(ctx, root.ID); err != nil {
		return removed, err
	}
	return removed, nil
}

func (s *Scanner) walkRoot(ctx context.Context, runID uuid.UUID, root Root, jobs chan<- fileJob,
	seen map[string]struct{}, states map[string]FileState, statesMu *sync.RWMutex, c *counters) walkOutcome {
	var walkFailed bool
	relOf := func(full string) string {
		if r, err := filepath.Rel(root.Path, full); err == nil {
			return filepath.ToSlash(r)
		}
		return full
	}

	retErr := filepath.WalkDir(root.Path, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			c.errors.Add(1)
			walkFailed = true
			s.recordScanError(ctx, runID, relOf(full), err.Error())
			if full == root.Path {
				// Root itself cannot be walked (unmounted, permission denied, etc.).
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
		if full != root.Path && strings.HasPrefix(name, ".") {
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
		hexHash := fmt.Sprintf("%x", PathHash(rel))
		// A file exists on disk under this path: mark seen even if metadata extraction fails later.
		seen[hexHash] = struct{}{}

		statesMu.RLock()
		prev, ok := states[hexHash]
		statesMu.RUnlock()
		if ok && prev.Size == st.Size() && absDuration(prev.Mtime, mtime) < time.Millisecond {
			// Unchanged file: skip without SafeJoin Lstat chain or metadata extraction.
			return nil
		}

		select {
		case jobs <- fileJob{rel: rel, hexHash: hexHash, size: st.Size(), mtime: mtime}:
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

func (s *Scanner) extractOne(ctx context.Context, root Root, job fileJob) extractedFile {
	if ctx.Err() != nil {
		return extractedFile{job: job, err: ctx.Err()}
	}
	safePath, err := SafeJoin(root.Path, job.rel)
	if err != nil {
		return extractedFile{job: job, err: err}
	}
	info, err := metadata.Extract(ctx, safePath)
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

func absDuration(a, b time.Time) time.Duration {
	d := a.Sub(b)
	if d < 0 {
		return -d
	}
	return d
}
