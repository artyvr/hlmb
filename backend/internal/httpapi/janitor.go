package httpapi

import (
	"context"
	"time"
)

const (
	janitorAdvisoryLockKey int64 = 0x4d424a414e
	janitorBatchSize             = 5000
	janitorMaxBatches            = 1000 // safety bound per hourly run (5M rows/hour)
)

// RunJanitorOnce performs one pass of retention cleanup. It uses a PostgreSQL session-level advisory lock
// so multiple backend instances never run maintenance concurrently, and bounded batches so large tables
// never lock for extended periods.
func (s *Server) RunJanitorOnce(ctx context.Context) error {
	if s.Pool == nil {
		return nil
	}
	if !s.janitorMu.TryLock() {
		return nil
	}
	defer s.janitorMu.Unlock()

	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, janitorAdvisoryLockKey).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		return nil
	}
	defer func() {
		uctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, _ = conn.Exec(uctx, `SELECT pg_advisory_unlock($1)`, janitorAdvisoryLockKey)
		cancel()
	}()

	// 1. Expired sessions and long-revoked sessions (ctid IN avoids full outer-table Hash Semi Join).
	for i := 0; i < janitorMaxBatches; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		tag, err := conn.Exec(ctx, `
			DELETE FROM user_sessions WHERE ctid IN (
				SELECT ctid FROM user_sessions
				WHERE expires_at < now() OR (revoked_at IS NOT NULL AND revoked_at < now() - interval '7 days')
				LIMIT $1
			)`, janitorBatchSize)
		if err != nil {
			return err
		}
		if tag.RowsAffected() < janitorBatchSize {
			break
		}
	}

	// 2. Stale login rate-limit attempt rows (ctid IN avoids full outer-table Seq Scan per batch).
	loginWindow := s.Config.LoginRateWindow
	if loginWindow <= 0 {
		loginWindow = 15 * time.Minute
	}
	attemptCutoff := time.Now().UTC().Add(-loginWindow)
	for i := 0; i < janitorMaxBatches; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		tag, err := conn.Exec(ctx, `
			DELETE FROM auth_login_attempts WHERE ctid IN (
				SELECT ctid FROM auth_login_attempts WHERE created_at < $1 LIMIT $2
			)`, attemptCutoff, janitorBatchSize)
		if err != nil {
			return err
		}
		if tag.RowsAffected() < janitorBatchSize {
			break
		}
	}

	// 3. Old play history (0 = keep forever). ctid IN avoids outer Seq Scan of all history;
	// omitting ORDER BY inside the ctid batch avoids PK-ordered scan; loops drain remaining rows.
	if s.Config.HistoryRetentionDays > 0 {
		histCutoff := time.Now().UTC().Add(-time.Duration(s.Config.HistoryRetentionDays) * 24 * time.Hour)
		for i := 0; i < janitorMaxBatches; i++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			tag, err := conn.Exec(ctx, `
				DELETE FROM play_history WHERE ctid IN (
					SELECT ctid FROM play_history WHERE played_at < $1 LIMIT $2
				)`, histCutoff, janitorBatchSize)
			if err != nil {
				return err
			}
			if tag.RowsAffected() < janitorBatchSize {
				break
			}
		}
	}

	// 4. Stale 'running' scan runs (e.g. orphaned if process died while running).
	if s.Library != nil {
		_, _ = s.Library.FailStaleScanRuns(ctx, 2*time.Hour)
	}

	// 5. Old terminal scan runs retention (bounded growth of scan_runs + cascading scan_errors).
	// Never touches 'running' rows; bounded ctid batches keep lock durations short.
	// 0 = keep forever (matches HistoryRetentionDays convention).
	if s.Config.ScanRunsRetentionDays > 0 {
		cutoff := time.Now().UTC().Add(-time.Duration(s.Config.ScanRunsRetentionDays) * 24 * time.Hour)
		for i := 0; i < janitorMaxBatches; i++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			tag, err := conn.Exec(ctx, `
				DELETE FROM scan_runs WHERE ctid IN (
					SELECT ctid FROM scan_runs WHERE started_at < $1 AND status <> 'running' LIMIT $2
				)`, cutoff, janitorBatchSize)
			if err != nil {
				return err
			}
			if tag.RowsAffected() < janitorBatchSize {
				break
			}
		}
	}
	return nil
}

// StartJanitor starts the hourly retention janitor tied to ctx. Clean shutdown cancels ctx.
func (s *Server) StartJanitor(ctx context.Context) {
	jctx, cancel := context.WithCancel(ctx)
	s.janitorMu.Lock()
	s.janitorCancel = cancel
	s.janitorMu.Unlock()

	s.janitorWG.Add(1)
	go func() {
		defer s.janitorWG.Done()
		if err := s.RunJanitorOnce(jctx); err != nil && jctx.Err() == nil && s.Logger != nil {
			s.Logger.Warn("initial janitor pass failed", "error", err)
		}
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-jctx.Done():
				return
			case <-ticker.C:
				if err := s.RunJanitorOnce(jctx); err != nil && jctx.Err() == nil && s.Logger != nil {
					s.Logger.Warn("janitor pass failed", "error", err)
				}
			}
		}
	}()
}
