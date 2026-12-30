package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/google/uuid"
)

// WatchOptions configures optional filesystem-event driven incremental scanning.
type WatchOptions struct {
	Enabled  bool
	Debounce time.Duration
}

const defaultWatchDebounce = 1 * time.Second

func (o WatchOptions) withDefaults() WatchOptions {
	if o.Debounce <= 0 {
		o.Debounce = defaultWatchDebounce
	}
	return o
}

// ConfigureEvents enables/configures filesystem event watching for Manager.Start.
func (m *Manager) ConfigureEvents(opts WatchOptions) {
	m.eventsMu.Lock()
	defer m.eventsMu.Unlock()
	m.watchOpts = opts.withDefaults()
}

// WatchMode reports watcher operating mode: "off", "active", "partial_events" (inotify watch limit
// prevented full subscription; periodic control scans cover gaps) or "fallback_periodic".
func (m *Manager) WatchMode() string {
	m.eventsMu.Lock()
	defer m.eventsMu.Unlock()
	if m.events == nil {
		if m.watchOpts.Enabled {
			return "starting"
		}
		return "off"
	}
	m.events.mu.Lock()
	defer m.events.mu.Unlock()
	return m.events.mode
}

// ReprocessTrack forces re-extraction of one indexed track's file by track ID (overrides preserved).
func (m *Manager) ReprocessTrack(ctx context.Context, trackID uuid.UUID) (*FilePathOutcome, error) {
	t, err := m.store.GetTrack(ctx, trackID)
	if err != nil {
		return nil, err
	}
	root, err := m.store.GetRoot(ctx, t.LibraryRootID)
	if err != nil {
		return nil, err
	}
	m.incMu.Lock()
	defer m.incMu.Unlock()
	return m.scanner.ReprocessFile(ctx, *root, t.Path)
}

// ReprocessPath forces re-extraction of a specific file by root ID and root-relative path
// (works also for paths not yet indexed or currently marked missing).
func (m *Manager) ReprocessPath(ctx context.Context, rootID uuid.UUID, rel string) (*FilePathOutcome, error) {
	root, err := m.store.GetRoot(ctx, rootID)
	if err != nil {
		return nil, err
	}
	m.incMu.Lock()
	defer m.incMu.Unlock()
	return m.scanner.ReprocessFile(ctx, *root, rel)
}

// RefreshWatches asynchronously updates directory subscriptions after root CRUD changes.
func (m *Manager) RefreshWatches() {
	m.eventsMu.Lock()
	ew := m.events
	m.eventsMu.Unlock()
	if ew == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		ew.syncSubscriptions(ctx)
	}()
}

type eventWatcher struct {
	mgr *Manager

	mu           sync.Mutex
	w            *fsnotify.Watcher
	watchedDirs  map[string]uuid.UUID // clean abs dir path -> root ID
	watchedRoots map[string]uuid.UUID // clean abs root path -> root ID
	pending      map[uuid.UUID]map[string]struct{}
	lastQueuedAt time.Time
	needFullScan bool
	nextFullScan time.Time
	overflowRun  bool
	mode         string
}

func (ew *eventWatcher) setMode(mode string) {
	ew.mu.Lock()
	ew.mode = mode
	ew.mu.Unlock()
}

// runEventWatcher runs filesystem event watching until ctx is cancelled. Failures degrade gracefully to periodic scans.
func (m *Manager) runEventWatcher(ctx context.Context) {
	m.eventsMu.Lock()
	opts := m.watchOpts.withDefaults()
	if m.events != nil {
		m.eventsMu.Unlock()
		return
	}
	ew := &eventWatcher{
		mgr:          m,
		watchedDirs:  make(map[string]uuid.UUID),
		watchedRoots: make(map[string]uuid.UUID),
		pending:      make(map[uuid.UUID]map[string]struct{}),
		mode:         "starting",
	}
	m.events = ew
	m.eventsMu.Unlock()

	defer func() {
		m.eventsMu.Lock()
		m.events = nil
		m.eventsMu.Unlock()
	}()

	w, err := fsnotify.NewWatcher()
	if err != nil {
		m.logger.Warn("filesystem watcher unavailable; relying on periodic control scans", "error", err)
		ew.setMode("fallback_periodic")
		<-ctx.Done()
		return
	}
	ew.mu.Lock()
	ew.w = w
	ew.mu.Unlock()
	defer func() { _ = w.Close() }()

	ew.syncSubscriptions(ctx)

	tick := opts.Debounce / 2
	if tick < 100*time.Millisecond {
		tick = 100 * time.Millisecond
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			ew.onEvent(w, ev)
		case werr, ok := <-w.Errors:
			if !ok {
				return
			}
			ew.mu.Lock()
			ew.needFullScan = true
			if ew.nextFullScan.IsZero() {
				ew.nextFullScan = time.Now() // first overflow reconciles immediately
			}
			ew.mu.Unlock()
			m.logger.Warn("filesystem watcher error; scheduling reconciliation sweep", "error", werr)
		case now := <-ticker.C:
			ew.tick(ctx, now, opts.Debounce)
		}
	}
}

func (ew *eventWatcher) tick(ctx context.Context, now time.Time, debounce time.Duration) {
	ew.mu.Lock()
	runFull := ew.needFullScan && !ew.overflowRun && now.After(ew.nextFullScan)
	if runFull {
		ew.needFullScan = false
		ew.overflowRun = true
		ew.nextFullScan = now.Add(2 * time.Minute)
	}
	var batch map[uuid.UUID][]string
	if !ew.lastQueuedAt.IsZero() && now.Sub(ew.lastQueuedAt) >= debounce && len(ew.pending) > 0 {
		batch = make(map[uuid.UUID][]string, len(ew.pending))
		for rid, set := range ew.pending {
			if len(set) == 0 {
				continue
			}
			rels := make([]string, 0, len(set))
			for r := range set {
				rels = append(rels, r)
			}
			batch[rid] = rels
		}
		ew.pending = make(map[uuid.UUID]map[string]struct{})
		ew.lastQueuedAt = time.Time{}
	}
	ew.mu.Unlock()

	if runFull {
		go func() {
			defer func() {
				ew.mu.Lock()
				ew.overflowRun = false
				ew.mu.Unlock()
			}()
			ew.mgr.logger.Info("running full library reconciliation after filesystem event overflow/queue loss")
			_, err := ew.mgr.run(ctx, nil, true)
			if err != nil && !errors.Is(err, ErrScanInProgress) && ctx.Err() == nil {
				ew.mgr.logger.Warn("overflow reconciliation scan failed", "error", err)
				ew.mu.Lock()
				ew.needFullScan = true
				ew.nextFullScan = time.Now().Add(30 * time.Second)
				ew.mu.Unlock()
			}
		}()
	}

	if len(batch) > 0 {
		go ew.processBatch(ctx, batch)
	}
}

func (ew *eventWatcher) processBatch(ctx context.Context, batch map[uuid.UUID][]string) {
	m := ew.mgr
	if !m.incMu.TryLock() {
		ew.requeue(batch)
		return
	}
	defer m.incMu.Unlock()

	m.mu.Lock()
	fullRunning := m.running
	m.mu.Unlock()
	if fullRunning {
		// Full scan is running; requeue so files modified mid-walk are re-checked once it finishes.
		ew.requeue(batch)
		return
	}

	for rootID, rels := range batch {
		if len(rels) == 0 || ctx.Err() != nil {
			continue
		}
		root, err := m.store.GetRoot(ctx, rootID)
		if err != nil || !root.IsEnabled {
			continue // root deleted or disabled
		}
		if len(rels) > 10000 {
			// Massive burst (e.g. bulk copy): a single root scan is cheaper and reconciles exactly.
			if _, err := m.scanner.Scan(ctx, []Root{*root}); err != nil && ctx.Err() == nil {
				m.logger.Warn("burst full root scan failed", "error", err, "root_id", rootID)
			}
			continue
		}
		sum, _, err := m.scanner.scanPaths(ctx, *root, rels, false, false)
		if err != nil && ctx.Err() == nil {
			m.logger.Warn("incremental event scan failed", "root_id", rootID, "paths", len(rels), "error", err)
			continue
		}
		if sum != nil && sum.Run != nil && (sum.Run.TracksAdded > 0 || sum.Run.TracksUpdated > 0 || sum.Run.TracksRemoved > 0 || sum.Run.ErrorsCount > 0) {
			m.logger.Info("incremental event scan applied",
				"root_id", rootID, "paths", len(rels),
				"added", sum.Run.TracksAdded, "updated", sum.Run.TracksUpdated,
				"removed", sum.Run.TracksRemoved, "errors", sum.Run.ErrorsCount)
		}
	}
}

func (ew *eventWatcher) requeue(batch map[uuid.UUID][]string) {
	ew.mu.Lock()
	defer ew.mu.Unlock()
	for rid, rels := range batch {
		for _, r := range rels {
			if ew.pending[rid] == nil {
				ew.pending[rid] = make(map[string]struct{})
			}
			ew.pending[rid][r] = struct{}{}
		}
	}
	ew.lastQueuedAt = time.Now().Add(-time.Hour) // due immediately on next tick
}

func (ew *eventWatcher) queueLocked(rootID uuid.UUID, rel string) {
	if rootID == uuid.Nil || rel == "" || hasHiddenSegment(rel) {
		return
	}
	if ew.pending[rootID] == nil {
		ew.pending[rootID] = make(map[string]struct{})
	}
	if len(ew.pending[rootID]) >= 50000 {
		// Backpressure guard: too many pending changes -> full reconciliation instead.
		ew.needFullScan = true
		ew.nextFullScan = time.Now()
		return
	}
	ew.pending[rootID][rel] = struct{}{}
	ew.lastQueuedAt = time.Now()
}

func (ew *eventWatcher) onEvent(w *fsnotify.Watcher, ev fsnotify.Event) {
	rootID, rel, isDir, rootPath := ew.resolvePath(ev.Name)
	if rootID == uuid.Nil {
		return
	}
	cleanEv := filepath.Clean(ev.Name)

	// Subscribe to newly created directories immediately so file drops inside them aren't missed.
	if ev.Op&fsnotify.Create != 0 {
		if fi, err := os.Lstat(cleanEv); err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
			ew.addWatchTree(cleanEv, rootID)
		}
	}

	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(rel), "."))
	isAudio := isSupportedAudioExt(ext)
	movesOrCreate := ev.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0
	isWrite := ev.Op&fsnotify.Write != 0

	ew.mu.Lock()
	if isAudio && (movesOrCreate || isWrite) {
		ew.queueLocked(rootID, rel)
	} else if !isAudio && movesOrCreate {
		// Directory or non-extension move/remove/create (e.g. moved-in folder with unknown extension from inotify).
		if isDir || ev.Op&(fsnotify.Rename|fsnotify.Remove) != 0 {
			ew.queueLocked(rootID, rel)
		}
	}
	ew.mu.Unlock()

	// Prune watches under removed/renamed directories.
	if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
		prefix := cleanEv + string(filepath.Separator)
		ew.mu.Lock()
		for d := range ew.watchedDirs {
			if d == cleanEv || strings.HasPrefix(d, prefix) {
				_ = w.Remove(d)
				delete(ew.watchedDirs, d)
			}
		}
		// If root directory itself was removed/moved, mark its root watch root removed too.
		if cleanEv == rootPath {
			delete(ew.watchedRoots, rootPath)
		}
		ew.mu.Unlock()
	}
}

func (ew *eventWatcher) resolvePath(full string) (rootID uuid.UUID, rel string, isDir bool, rootPath string) {
	cleanFull := filepath.Clean(full)
	ew.mu.Lock()
	defer ew.mu.Unlock()
	bestLen := -1
	for rp, rid := range ew.watchedRoots {
		r := filepath.Clean(rp)
		if cleanFull == r || strings.HasPrefix(cleanFull, r+string(filepath.Separator)) {
			if len(r) > bestLen {
				bestLen = len(r)
				rootID = rid
				rootPath = r
			}
		}
	}
	if bestLen < 0 {
		return uuid.Nil, "", false, ""
	}
	if cleanFull == rootPath {
		rel = ""
	} else {
		rel = filepath.ToSlash(cleanFull[len(rootPath)+1:])
	}
	if fi, err := os.Lstat(cleanFull); err == nil {
		isDir = fi.IsDir()
	} else {
		prefix := cleanFull + string(filepath.Separator)
		for d := range ew.watchedDirs {
			if strings.HasPrefix(d, prefix) {
				isDir = true
				break
			}
		}
	}
	return rootID, rel, isDir, rootPath
}

func (ew *eventWatcher) syncSubscriptions(ctx context.Context) {
	allRoots, err := ew.mgr.store.ListRoots(ctx)
	if err != nil {
		ew.mgr.logger.Warn("failed to list roots for watcher", "error", err)
		return
	}
	desired := map[string]uuid.UUID{}
	for _, r := range allRoots {
		if r.IsEnabled {
			desired[filepath.Clean(r.Path)] = r.ID
		}
	}

	ew.mu.Lock()
	defer ew.mu.Unlock()
	// Remove watches belonging to roots no longer enabled/present.
	for d, rid := range ew.watchedDirs {
		stillWanted := false
		for rp, wantID := range desired {
			if wantID == rid && (d == rp || strings.HasPrefix(d, rp+string(filepath.Separator))) {
				stillWanted = true
				break
			}
		}
		if !stillWanted {
			_ = ew.w.Remove(d)
			delete(ew.watchedDirs, d)
		}
	}
	ew.watchedRoots = desired
	for rp, rid := range desired {
		ew.addWatchTreeLocked(rp, rid)
	}
	if ew.mode != "partial_events" {
		ew.mode = "active"
	}
}

func (ew *eventWatcher) addWatchTree(dir string, rootID uuid.UUID) {
	ew.mu.Lock()
	defer ew.mu.Unlock()
	ew.addWatchTreeLocked(dir, rootID)
}

func (ew *eventWatcher) addWatchTreeLocked(dir string, rootID uuid.UUID) {
	failures := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if p != dir && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if _, exists := ew.watchedDirs[p]; exists {
			return nil
		}
		if err := ew.w.Add(p); err != nil {
			failures++
			return nil
		}
		ew.watchedDirs[p] = rootID
		return nil
	})
	if failures > 0 {
		ew.mode = "partial_events"
		ew.mgr.logger.Warn("some directories could not be watched (inotify watch limit?); periodic control scans cover them",
			"root_id", rootID, "failed_dirs", failures)
	}
}

func isSupportedAudioExt(ext string) bool {
	switch ext {
	case "mp3", "flac", "wav", "aac", "m4a", "ogg", "opus", "wma":
		return true
	}
	return false
}
