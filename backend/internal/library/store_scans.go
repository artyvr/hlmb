package library

import (
	"context"

	"errors"
	"fmt"

	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type

// Root represents a configured directory to scan.

// ScanRun tracks one scan execution.
ScanRun struct {
	ID            uuid.UUID  `json:"id"`
	RootID        *uuid.UUID `json:"root_id"`
	Status        string     `json:"status"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at"`
	TracksAdded   int        `json:"tracks_added"`
	TracksUpdated int        `json:"tracks_updated"`
	TracksRemoved int        `json:"tracks_removed"`
	ErrorsCount   int        `json:"errors_count"`
}
type

// ScanError is a single filesystem/metadata failure recorded during a scan.
ScanError struct {
	ID        int64     `json:"id"`
	ScanRunID uuid.UUID `json:"scan_run_id"`
	Path      string    `json:"path"`
	Error     string    `json:"error"`
	CreatedAt time.Time `json:"created_at"`
}

func scanRun(row pgx.Row) (*ScanRun, error) {
	var r ScanRun
	err := row.Scan(&r.ID, &r.RootID, &r.Status, &r.StartedAt, &r.FinishedAt,
		&r.TracksAdded, &r.TracksUpdated, &r.TracksRemoved, &r.ErrorsCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan run: %w", err)
	}
	return &r, nil
}

// StartScanRun creates a new running scan record.
func (s *Store) StartScanRun(ctx context.Context, rootID *uuid.UUID) (*ScanRun, error) {
	return scanRun(s.pool.QueryRow(ctx, `
		INSERT INTO scan_runs (id, root_id, status) VALUES ($1, $2, 'running')
		RETURNING id, root_id, status, started_at, finished_at,
		          tracks_added, tracks_updated, tracks_removed, errors_count
	`, uuid.New(), rootID))
}

// FinishScanRun records final counters and status.
func (s *Store) FinishScanRun(ctx context.Context, id uuid.UUID, status string, added, updated, removed, errorsCount int) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE scan_runs
		SET status = $1, finished_at = now(),
		    tracks_added = $2, tracks_updated = $3, tracks_removed = $4, errors_count = $5
		WHERE id = $6
	`, status, added, updated, removed, errorsCount, id)
	if err != nil {
		return fmt.Errorf("finish scan run: %w", err)
	}
	return nil
}

// RecordScanError appends one scan error.
func (s *Store) RecordScanError(ctx context.Context, runID uuid.UUID, path, errMsg string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO scan_errors (scan_run_id, path, error) VALUES ($1, $2, $3)
	`, runID, path, truncateError(errMsg))
	if err != nil {
		return fmt.Errorf("record scan error: %w", err)
	}
	return nil
}

// GetScanRun returns a scan run by ID.
func (s *Store) GetScanRun(ctx context.Context, id uuid.UUID) (*ScanRun, error) {
	return scanRun(s.pool.QueryRow(ctx, `
		SELECT id, root_id, status, started_at, finished_at,
		       tracks_added, tracks_updated, tracks_removed, errors_count
		FROM scan_runs WHERE id = $1
	`, id))
}

// ListScanRuns returns recent scan runs.
func (s *Store) ListScanRuns(ctx context.Context, limit int) ([]ScanRun, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, root_id, status, started_at, finished_at,
		       tracks_added, tracks_updated, tracks_removed, errors_count
		FROM scan_runs ORDER BY started_at DESC LIMIT $1
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("list scan runs: %w", err)
	}
	defer rows.Close()
	out := make([]ScanRun, 0)
	for rows.Next() {
		var r ScanRun
		if err := rows.Scan(&r.ID, &r.RootID, &r.Status, &r.StartedAt, &r.FinishedAt,
			&r.TracksAdded, &r.TracksUpdated, &r.TracksRemoved, &r.ErrorsCount); err != nil {
			return nil, fmt.Errorf("scan run row: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListScanErrors returns errors recorded for a scan run.
func (s *Store) ListScanErrors(ctx context.Context, runID uuid.UUID, limit int) ([]ScanError, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, scan_run_id, path, error, created_at
		FROM scan_errors WHERE scan_run_id = $1 ORDER BY id ASC LIMIT $2
	`, runID, limit)
	if err != nil {
		return nil, fmt.Errorf("list scan errors: %w", err)
	}
	defer rows.Close()
	out := make([]ScanError, 0)
	for rows.Next() {
		var e ScanError
		if err := rows.Scan(&e.ID, &e.ScanRunID, &e.Path, &e.Error, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan error row: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// FailStaleScanRuns marks running scan runs as failed (used at startup and by the janitor).
// When olderThan > 0, only runs started more than olderThan ago are affected.
func (s *Store) FailStaleScanRuns(ctx context.Context, olderThan time.Duration) (int64, error) {
	query := `UPDATE scan_runs SET status = 'failed', finished_at = now() WHERE status = 'running'`
	var args []any
	if olderThan > 0 {
		query += ` AND started_at < $1`
		args = append(args, time.Now().Add(-olderThan))
	}
	tag, err := s.pool.Exec(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("fail stale scan runs: %w", err)
	}
	return tag.RowsAffected(), nil
}
