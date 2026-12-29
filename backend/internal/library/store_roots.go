package library

import (
	"context"

	"errors"
	"fmt"

	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type

// Root represents a configured directory to scan.
Root struct {
	ID         uuid.UUID  `json:"id"`
	Path       string     `json:"path"`
	Label      string     `json:"label"`
	IsEnabled  bool       `json:"is_enabled"`
	LastScanAt *time.Time `json:"last_scan_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

func scanRoot(row pgx.Row) (*Root, error) {
	var r Root
	err := row.Scan(&r.ID, &r.Path, &r.Label, &r.IsEnabled, &r.LastScanAt, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan library root: %w", err)
	}
	return &r, nil
}

// ListRoots returns all configured library roots.
func (s *Store) ListRoots(ctx context.Context) ([]Root, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, path, label, is_enabled, last_scan_at, created_at
		FROM library_roots ORDER BY created_at ASC, path ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list library roots: %w", err)
	}
	defer rows.Close()
	out := make([]Root, 0)
	for rows.Next() {
		var r Root
		if err := rows.Scan(&r.ID, &r.Path, &r.Label, &r.IsEnabled, &r.LastScanAt, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan library root row: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRoot returns a root by ID.
func (s *Store) GetRoot(ctx context.Context, id uuid.UUID) (*Root, error) {
	return scanRoot(s.pool.QueryRow(ctx, `
		SELECT id, path, label, is_enabled, last_scan_at, created_at
		FROM library_roots WHERE id = $1
	`, id))
}

// CreateRoot inserts a new library root.
func (s *Store) CreateRoot(ctx context.Context, path, label string, enabled bool) (*Root, error) {
	id := uuid.New()
	r, err := scanRoot(s.pool.QueryRow(ctx, `
		INSERT INTO library_roots (id, path, label, is_enabled)
		VALUES ($1, $2, $3, $4)
		RETURNING id, path, label, is_enabled, last_scan_at, created_at
	`, id, path, label, enabled))
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrConflict
		}
		return nil, err
	}
	return r, nil
}

// UpdateRoot patches label/enabled state of a root and returns the updated record.
func (s *Store) UpdateRoot(ctx context.Context, id uuid.UUID, label *string, enabled *bool) (*Root, error) {
	var sets []string
	var args []any
	next := 1
	if label != nil {
		sets = append(sets, fmt.Sprintf("label = $%d", next))
		args = append(args, *label)
		next++
	}
	if enabled != nil {
		sets = append(sets, fmt.Sprintf("is_enabled = $%d", next))
		args = append(args, *enabled)
		next++
	}
	if len(sets) == 0 {
		return s.GetRoot(ctx, id)
	}
	args = append(args, id)
	return scanRoot(s.pool.QueryRow(ctx, fmt.Sprintf(`
		UPDATE library_roots SET %s WHERE id = $%d
		RETURNING id, path, label, is_enabled, last_scan_at, created_at
	`, strings.Join(sets, ", "), next), args...))
}

// DeleteRoot removes a root and cascades its tracks.
func (s *Store) DeleteRoot(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM library_roots WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete library root: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkRootScanned updates last_scan_at for a root.
func (s *Store) MarkRootScanned(ctx context.Context, rootID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE library_roots SET last_scan_at = now() WHERE id = $1`, rootID)
	return err
}
