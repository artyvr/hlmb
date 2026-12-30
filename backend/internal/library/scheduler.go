package library

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
)

// ErrScanInProgress is returned when a manual trigger overlaps an active scan.
var ErrScanInProgress = errors.New("a library scan is already in progress")

// ErrManagerClosed is returned when a scan is triggered after manager shutdown began.
var ErrManagerClosed = errors.New("scan manager is shutting down")

// Manager coordinates periodic and manual scans with single-flight semantics.
type Manager struct {
	store    *Store
	scanner  *Scanner
	logger   *slog.Logger
	interval time.Duration

	mu           sync.Mutex
	running      bool
	lifeCtx      context.Context
	lifeCancel   context.CancelFunc
	activeCanc   context.CancelFunc
	onFinish     func(ScanSummary)
	onStart      func(*uuid.UUID)
	onComplete   func(*ScanSummary, error)
	shuttingDown bool
	runWG        sync.WaitGroup

	incMu     sync.Mutex
	eventsMu  sync.Mutex
	watchOpts WatchOptions
	events    *eventWatcher
}

func NewManager(store *Store, scanner *Scanner, logger *slog.Logger, interval time.Duration) *Manager {
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{store: store, scanner: scanner, logger: logger, interval: interval}
}

// SetOnFinish registers a legacy completion callback invoked only on error-free scans.
func (m *Manager) SetOnFinish(fn func(ScanSummary)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onFinish = fn
}

// SetOnStart registers a callback fired immediately BEFORE a scan begins (with requested root ID or nil for all).
func (m *Manager) SetOnStart(fn func(*uuid.UUID)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onStart = fn
}

// SetOnComplete registers a callback fired after a scan finishes with its summary and error (including failures).
func (m *Manager) SetOnComplete(fn func(*ScanSummary, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onComplete = fn
}

func (m *Manager) ensureLifetimeLocked(parent context.Context) context.Context {
	if m.lifeCtx == nil {
		if parent == nil {
			parent = context.Background()
		}
		m.lifeCtx, m.lifeCancel = context.WithCancel(parent)
	}
	return m.lifeCtx
}

// Start runs an initial scan and then scans periodically until ctx is cancelled or Shutdown is called.
// It also marks any scan runs left in `running` state by a previous crashed process as `failed`.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	lifeCtx := m.ensureLifetimeLocked(ctx)
	m.mu.Unlock()

	// Clean up runs stuck in 'running' from prior process lifetimes before starting new scans.
	staleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	if n, err := m.store.FailStaleScanRuns(staleCtx, 0); err != nil {
		m.logger.Warn("failed to clean up stale running scan runs", "error", err)
	} else if n > 0 {
		m.logger.Info("marked stale running scan runs as failed at startup", "count", n)
	}
	cancel()

	if m.watchOpts.Enabled {
		m.runWG.Add(1)
		go func() {
			defer m.runWG.Done()
			m.runEventWatcher(lifeCtx)
		}()
	}

	m.runWG.Add(1)
	go func() {
		defer m.runWG.Done()
		// Give the HTTP server a moment to come up before the first scan.
		select {
		case <-time.After(2 * time.Second):
		case <-lifeCtx.Done():
			return
		}
		m.runScheduled(lifeCtx)
		ticker := time.NewTicker(m.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				m.runScheduled(lifeCtx)
			case <-lifeCtx.Done():
				return
			}
		}
	}()
}

func (m *Manager) runScheduled(ctx context.Context) {
	_, err := m.run(ctx, nil, true)
	if err != nil && !errors.Is(err, ErrScanInProgress) && ctx.Err() == nil {
		m.logger.Error("scheduled library scan failed", "error", err)
	}
}

// Trigger starts a synchronous scan now for all enabled roots or a single root.
// The scan is bound to server lifetime (not to HTTP client disconnect) and is cancelled on Shutdown.
func (m *Manager) Trigger(ctx context.Context, rootID *uuid.UUID) (*ScanSummary, error) {
	m.mu.Lock()
	lifeCtx := m.ensureLifetimeLocked(context.WithoutCancel(ctx))
	m.mu.Unlock()
	return m.run(lifeCtx, rootID, false)
}

// IsRunning reports whether a scan is currently executing.
func (m *Manager) IsRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// Shutdown cancels lifetime/background scans and waits briefly for active scans to finish.
func (m *Manager) Shutdown(ctx context.Context) {
	m.mu.Lock()
	m.shuttingDown = true
	cancel := m.lifeCancel
	activeCancel := m.activeCanc
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if activeCancel != nil {
		activeCancel()
	}

	done := make(chan struct{})
	go func() {
		m.runWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (m *Manager) run(ctx context.Context, rootID *uuid.UUID, fromScheduler bool) (*ScanSummary, error) {
	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return nil, ErrManagerClosed
	}
	if m.running {
		m.mu.Unlock()
		return nil, ErrScanInProgress
	}
	m.running = true
	runCtx, cancel := context.WithCancel(ctx)
	m.activeCanc = cancel
	m.mu.Unlock()

	m.runWG.Add(1)
	defer func() {
		cancel()
		m.runWG.Done()
		m.mu.Lock()
		m.running = false
		m.activeCanc = nil
		m.mu.Unlock()
	}()

	var roots []Root
	if rootID != nil {
		root, err := m.store.GetRoot(runCtx, *rootID)
		if err != nil {
			return nil, err
		}
		roots = []Root{*root}
	} else {
		all, err := m.store.ListRoots(runCtx)
		if err != nil {
			return nil, err
		}
		for _, r := range all {
			if r.IsEnabled {
				roots = append(roots, r)
			}
		}
	}

	m.mu.Lock()
	onStart := m.onStart
	onFinish := m.onFinish
	onComplete := m.onComplete
	m.mu.Unlock()

	if onStart != nil {
		onStart(rootID)
	}
	m.logger.Info("library scan started", "root_id", rootID, "scheduled", fromScheduler, "roots", len(roots))

	sum, err := m.scanner.Scan(runCtx, roots)
	if onComplete != nil {
		onComplete(sum, err)
	}
	if err == nil && onFinish != nil && sum != nil {
		onFinish(*sum)
	}
	return sum, err
}
