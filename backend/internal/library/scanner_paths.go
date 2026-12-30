package library

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/metadata"
)

// FilePathOutcome reports what happened to one requested path in a targeted scan/reprocess.
type FilePathOutcome struct {
	Rel     string     `json:"path"`
	Action  string     `json:"action"` // added, updated, missing, unchanged, skipped, error
	TrackID *uuid.UUID `json:"track_id,omitempty"`
	Error   string     `json:"error,omitempty"`
}

type pathError struct {
	rel string
	msg string
}

type fileSig struct {
	size     int64
	mtimeNan int64
}

func hasHiddenSegment(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

func normalizeInputRel(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsRune(s, 0) {
		return "", fmt.Errorf("empty or NUL path")
	}
	// Convert separators then clean without letting leading slash sneak through.
	r := filepath.ToSlash(filepath.Clean(filepath.FromSlash(s)))
	if err := ValidateRelativePath(r); err != nil {
		return "", err
	}
	if r == "." || r == "" || strings.HasPrefix(r, "/") {
		return "", fmt.Errorf("path must reference a file or folder inside root")
	}
	return r, nil
}

// ScanPaths performs a targeted incremental scan of specific relative paths (files or folders) under root.
// It creates a scan_runs row for auditability, loads only target track rows from PostgreSQL, detects 1-to-1
// renames preserving track IDs, updates missing/deleted paths and reconciles their tracks' statuses.
func (s *Scanner) ScanPaths(ctx context.Context, root Root, relPaths []string) (*ScanSummary, error) {
	sum, _, err := s.scanPaths(ctx, root, relPaths, false, true)
	return sum, err
}

// ReprocessFile forces re-extraction and persistence of one specific relative file path (even if size and
// mtime have not changed). Preserves user metadata overrides. Always creates a scan_runs audit entry and
// records file errors in scan_errors, while returning a per-file outcome for immediate caller feedback.
func (s *Scanner) ReprocessFile(ctx context.Context, root Root, rel string) (*FilePathOutcome, error) {
	norm, err := normalizeInputRel(rel)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	// Manual force reprocess ignores cached failure state so fixing a file never requires touching mtime.
	s.ForgetBadFile(norm)
	_, outs, err := s.scanPaths(ctx, root, []string{norm}, true, true)
	if err != nil && len(outs) == 0 {
		return nil, err
	}
	if err != nil && errors.Is(err, ErrScanIncomplete) {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	for i := range outs {
		if outs[i].Rel == norm {
			return &outs[i], nil
		}
	}
	return &FilePathOutcome{Rel: norm, Action: "skipped"}, nil
}

func (s *Scanner) scanPaths(ctx context.Context, root Root, inputRels []string, force bool, recordRun bool) (*ScanSummary, []FilePathOutcome, error) {
	var run *ScanRun
	if recordRun {
		rid := root.ID
		r, err := s.store.StartScanRun(ctx, &rid)
		if err != nil {
			return nil, nil, fmt.Errorf("start scan run: %w", err)
		}
		run = r
	}
	var runID uuid.UUID
	if run != nil {
		runID = run.ID
	}
	c := &counters{}
	var errBuf []pathError
	outcomeByRel := make(map[string]FilePathOutcome)
	removed := 0
	dbFailed := false
	var scanErr error

	finishRun := func(status string) {
		if run == nil {
			return
		}
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = s.store.FinishScanRun(fctx, run.ID, status,
			int(c.added.Load()), int(c.updated.Load()), removed, int(c.errors.Load()))
		if run != nil {
			run.Status = status
			now := time.Now()
			run.FinishedAt = &now
			run.TracksAdded = int(c.added.Load())
			run.TracksUpdated = int(c.updated.Load())
			run.TracksRemoved = removed
			run.ErrorsCount = int(c.errors.Load())
		}
	}

	flushErrors := func() {
		if len(errBuf) == 0 {
			return
		}
		// If no dedicated run was created (watcher path), write errors under one short-lived run row
		// so scan_errors FK (scan_run_id NOT NULL) always references a valid completed run.
		targetRunID := runID
		createdSink := false
		if targetRunID == uuid.Nil {
			er, err := s.store.StartScanRun(ctx, &root.ID)
			if err == nil {
				targetRunID = er.ID
				createdSink = true
			}
		}
		if targetRunID != uuid.Nil {
			for _, e := range errBuf {
				s.recordScanError(ctx, targetRunID, e.rel, e.msg)
			}
			if createdSink {
				uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				_ = s.store.FinishScanRun(uctx, targetRunID, "completed", 0, 0, 0, len(errBuf))
				cancel()
			}
		}
		errBuf = nil
	}

	// 1. Validate root before touching DB states.
	if err := s.validateRootDir(ctx, runID, root, c, recordRun); err != nil {
		if recordRun {
			status := "failed"
			if ctx.Err() != nil {
				status = "cancelled"
			}
			finishRun(status)
			sum := &ScanSummary{Run: run, RootsScanned: 1}
			return sum, nil, err
		}
		return nil, nil, err
	}

	// 2. Normalize inputs and classify on-disk state (Lstat, never following symlinks).
	presentJobs := make(map[string]fileJob)
	absentRelSet := make(map[string]struct{})
	seenNorm := make(map[string]bool)

	for _, raw := range inputRels {
		r, err := normalizeInputRel(raw)
		if err != nil {
			c.errors.Add(1)
			errBuf = append(errBuf, pathError{rel: cleanDBText(raw, 512), msg: err.Error()})
			continue
		}
		if hasHiddenSegment(r) {
			continue // dot-files/dot-dirs are intentionally ignored by the scanner
		}
		if seenNorm[r] {
			continue
		}
		seenNorm[r] = true

		full := filepath.Join(root.Path, filepath.FromSlash(r))
		lst, lerr := os.Lstat(full)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				absentRelSet[r] = struct{}{}
				continue
			}
			c.errors.Add(1)
			errBuf = append(errBuf, pathError{rel: r, msg: lerr.Error()})
			continue
		}
		if lst.IsDir() {
			// Walk just this directory subtree (handles directory create/move-in).
			_ = filepath.WalkDir(full, func(p string, d fs.DirEntry, werr error) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if werr != nil {
					relP := r
					if rr, rerr := filepath.Rel(root.Path, p); rerr == nil {
						relP = filepath.ToSlash(rr)
					}
					c.errors.Add(1)
					errBuf = append(errBuf, pathError{rel: relP, msg: werr.Error()})
					if d != nil && d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				name := d.Name()
				if p != full && strings.HasPrefix(name, ".") {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
					return nil
				}
				ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
				if !metadata.SupportedExtensions[ext] {
					return nil
				}
				rr, rerr := filepath.Rel(root.Path, p)
				if rerr != nil {
					return nil
				}
				relPath := filepath.ToSlash(rr)
				if err := ValidateRelativePath(relPath); err != nil || !utf8.ValidString(relPath) {
					return nil
				}
				fst, serr := d.Info()
				if serr != nil {
					return nil
				}
				sha := pathSHA(relPath)
				presentJobs[relPath] = fileJob{rel: relPath, hexHash: hex.EncodeToString(sha[:]), hash: sha, size: fst.Size(), mtime: fst.ModTime().UTC()}
				return nil
			})
			continue
		}
		if lst.Mode()&os.ModeSymlink != 0 || !lst.Mode().IsRegular() {
			// Symlink or non-regular replaced a path: never follow it; treat path as absent from library.
			absentRelSet[r] = struct{}{}
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(lst.Name()), "."))
		if !metadata.SupportedExtensions[ext] {
			outcomeByRel[r] = FilePathOutcome{Rel: r, Action: "skipped"}
			continue
		}
		sha := pathSHA(r)
		presentJobs[r] = fileJob{rel: r, hexHash: hex.EncodeToString(sha[:]), hash: sha, size: lst.Size(), mtime: lst.ModTime().UTC()}
	}

	// 3. Load ONLY target rows from DB.
	lookupRels := make([]string, 0, len(presentJobs)+len(absentRelSet))
	for r := range presentJobs {
		lookupRels = append(lookupRels, r)
	}
	for r := range absentRelSet {
		lookupRels = append(lookupRels, r)
	}
	existingByHex, err := s.store.LoadStatesByRelPaths(ctx, root.ID, lookupRels)
	if err != nil {
		flushErrors()
		if recordRun {
			finishRun("failed")
		}
		return nil, nil, err
	}

	// 4. Determine absent track IDs and candidate directory prefixes.
	absentIDSet := make(map[uuid.UUID]struct{})
	absentFileRels := make(map[string]bool)
	var dirPrefixes []string
	for r := range absentRelSet {
		if prev, ok := existingByHex[hex.EncodeToString(PathHash(r))]; ok && prev.ID != uuid.Nil {
			if prev.ScanStatus != "deleted" {
				absentIDSet[prev.ID] = struct{}{}
			}
			absentFileRels[r] = true
			outcomeByRel[r] = FilePathOutcome{Rel: r, Action: "missing", TrackID: &prev.ID}
		} else {
			if len(dirPrefixes) < 1000 {
				dirPrefixes = append(dirPrefixes, r)
			}
		}
	}
	if len(dirPrefixes) > 0 {
		ids, lerr := s.store.LoadTrackIDsByDirPrefixes(ctx, root.ID, dirPrefixes)
		if lerr != nil {
			c.errors.Add(1)
			errBuf = append(errBuf, pathError{rel: root.Label, msg: lerr.Error()})
		} else {
			for _, id := range ids {
				absentIDSet[id] = struct{}{}
			}
		}
	}

	// 5. Detect unambiguous 1-to-1 renames among active missing candidates and new (not-yet-in-DB) paths.
	type oldCandidate struct {
		st  FileState
		rel string
	}
	oldBySig := make(map[fileSig][]oldCandidate)
	for r := range absentFileRels {
		hx := hex.EncodeToString(PathHash(r))
		if prev, ok := existingByHex[hx]; ok && prev.ScanStatus == "active" && prev.ID != uuid.Nil {
			sig := fileSig{size: prev.Size, mtimeNan: prev.Mtime.Truncate(time.Microsecond).UnixNano()}
			oldBySig[sig] = append(oldBySig[sig], oldCandidate{st: prev, rel: r})
		}
	}
	newBySig := make(map[fileSig][]fileJob)
	for _, j := range presentJobs {
		if _, inDB := existingByHex[j.hexHash]; !inDB {
			sig := fileSig{size: j.size, mtimeNan: j.mtime.Truncate(time.Microsecond).UnixNano()}
			newBySig[sig] = append(newBySig[sig], j)
		}
	}
	var moves []TrackRelocation
	type movedInfo struct {
		oldID     uuid.UUID
		overrides []byte
	}
	movedNewRels := make(map[string]movedInfo)
	for sig, olds := range oldBySig {
		if len(olds) != 1 {
			continue
		}
		jobsAtSig, ok := newBySig[sig]
		if !ok || len(jobsAtSig) != 1 {
			continue
		}
		o := olds[0]
		j := jobsAtSig[0]
		// Target path hash must not already exist in DB (checked: newHex not in existingByHex).
		moves = append(moves, TrackRelocation{TrackID: o.st.ID, NewRel: j.rel, NewHash: append([]byte(nil), j.hash[:]...)})
		movedNewRels[j.rel] = movedInfo{oldID: o.st.ID, overrides: o.st.Overrides}
	}
	if len(moves) > 0 {
		_, rerr := s.store.RelocateTrackPaths(ctx, moves)
		if rerr != nil {
			c.errors.Add(int64(len(moves)))
			errBuf = append(errBuf, pathError{rel: root.Label, msg: rerr.Error()})
			// Do not mark old paths missing if relocation failed.
		} else {
			for _, m := range moves {
				delete(absentIDSet, m.TrackID)
			}
			for r, mi := range movedNewRels {
				j := presentJobs[r]
				existingByHex[j.hexHash] = FileState{
					ID: mi.oldID, Mtime: j.mtime, Size: j.size, Overrides: mi.overrides, ScanStatus: "active",
				}
			}
		}
	}
	absentIDs := make([]uuid.UUID, 0, len(absentIDSet))
	for id := range absentIDSet {
		absentIDs = append(absentIDs, id)
	}

	// 6. Select jobs that need extraction.
	var toExtract []fileJob
	for _, j := range presentJobs {
		if prev, inDB := existingByHex[j.hexHash]; !inDB || force || prev.ScanStatus != "active" ||
			prev.Size != j.size || absDuration(prev.Mtime, j.mtime) >= time.Millisecond {
			if !force && s.isKnownBad(j.hash, j.size, j.mtime) {
				continue
			}
			toExtract = append(toExtract, j)
		} else {
			id := prev.ID
			outcomeByRel[j.rel] = FilePathOutcome{Rel: j.rel, Action: "unchanged", TrackID: &id}
		}
	}
	for r := range absentFileRels {
		if _, done := outcomeByRel[r]; !done {
			outcomeByRel[r] = FilePathOutcome{Rel: r, Action: "missing"}
		}
	}

	// 7. Parallel metadata extraction (no DB access in workers).
	jobsCh := make(chan fileJob, max(1, s.workers*4))
	resultsCh := make(chan extractedFile, s.batchSize*2)
	workerCount := s.workers
	if workerCount < 1 {
		workerCount = 4
	}
	ctxW, cancelW := context.WithCancel(ctx)
	defer cancelW()
	go func() {
		defer close(jobsCh)
		for _, j := range toExtract {
			select {
			case jobsCh <- j:
			case <-ctxW.Done():
				return
			}
		}
	}()
	// Simple bounded worker pool with WaitGroup closing resultsCh.
	var workerWG sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			for {
				select {
				case <-ctxW.Done():
					return
				case job, ok := <-jobsCh:
					if !ok {
						return
					}
					res := s.runExtractSafe(ctxW, root, job)
					select {
					case resultsCh <- res:
					case <-ctxW.Done():
						return
					}
				}
			}
		}()
	}
	go func() {
		workerWG.Wait()
		close(resultsCh)
	}()

	batch := make([]extractedFile, 0, s.batchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if ctx.Err() == nil && !dbFailed {
			upserts := make([]TrackUpsert, 0, len(batch))
			validBatch := make([]extractedFile, 0, len(batch))
			for _, res := range batch {
				if res.err != nil {
					continue
				}
				upserts = append(upserts, TrackUpsert{
					Rel: res.job.rel, Info: res.info, FileSize: res.job.size, Mtime: res.job.mtime, CoverFile: res.coverFile,
				})
				validBatch = append(validBatch, res)
			}
			if len(upserts) > 0 {
				s.dbMu.Lock()
				resultsOut, upErr := s.store.UpsertTrackBatch(ctx, root.ID, upserts, existingByHex)
				s.dbMu.Unlock()
				if upErr != nil {
					dbFailed = true
					c.errors.Add(int64(len(upserts)))
					for _, vb := range validBatch {
						errBuf = append(errBuf, pathError{rel: vb.job.rel, msg: upErr.Error()})
						outcomeByRel[vb.job.rel] = FilePathOutcome{Rel: vb.job.rel, Action: "error", Error: upErr.Error()}
					}
				} else {
					for i, ur := range resultsOut {
						rel := validBatch[i].job.rel
						id := ur.TrackID
						act := "updated"
						if ur.Added {
							act = "added"
							c.added.Add(1)
						} else {
							c.updated.Add(1)
						}
						outcomeByRel[rel] = FilePathOutcome{Rel: rel, Action: act, TrackID: &id}
						s.clearBad(validBatch[i].job.hash)
					}
				}
			}
		}
		for _, res := range batch {
			if res.err != nil {
				c.errors.Add(1)
				errBuf = append(errBuf, pathError{rel: res.job.rel, msg: res.err.Error()})
				s.markBad(res.job.hash, res.job.size, res.job.mtime)
				outcomeByRel[res.job.rel] = FilePathOutcome{Rel: res.job.rel, Action: "error", Error: res.err.Error()}
			}
		}
		batch = batch[:0]
	}
	for res := range resultsCh {
		batch = append(batch, res)
		if len(batch) >= s.batchSize {
			flush()
		}
	}
	flush()

	// 8. Reconcile absent tracks only if walk & DB upserts did not fail.
	if ctx.Err() == nil && !dbFailed && len(absentIDs) > 0 {
		rem, rerr := s.store.MarkAbsentTrackIDs(ctx, root.ID, absentIDs)
		if rerr != nil {
			c.errors.Add(1)
			errBuf = append(errBuf, pathError{rel: root.Label, msg: rerr.Error()})
		} else {
			removed = rem
		}
	} else if ctx.Err() == nil && !dbFailed {
	}
	_ = runID

	flushErrors()

	status := "completed"
	if ctx.Err() != nil {
		status = "cancelled"
		scanErr = ctx.Err()
	} else if dbFailed {
		status = "failed"
		scanErr = ErrScanIncomplete
	}
	if recordRun {
		finishRun(status)
	}
	_ = runID

	outcomes := make([]FilePathOutcome, 0, len(outcomeByRel))
	for _, o := range outcomeByRel {
		outcomes = append(outcomes, o)
	}
	sort.Slice(outcomes, func(i, j int) bool { return outcomes[i].Rel < outcomes[j].Rel })

	sum := &ScanSummary{RootsScanned: 1}
	if run != nil {
		sum.Run = run
	} else {
		sum.Run = &ScanRun{
			ID: uuid.Nil, RootID: &root.ID, Status: status,
			TracksAdded: int(c.added.Load()), TracksUpdated: int(c.updated.Load()),
			TracksRemoved: removed, ErrorsCount: int(c.errors.Load()),
		}
	}
	return sum, outcomes, scanErr
}
