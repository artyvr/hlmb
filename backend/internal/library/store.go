package library

import (
	"crypto/sha256"
	"errors"

	"strings"

	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound      = errors.New("library resource not found")
	ErrConflict      = errors.New("library resource conflict")
	ErrInvalidCursor = errors.New("invalid cursor")
	ErrValidation    = errors.New("validation error")
)

const nilAlbumArtistUUID = "00000000-0000-0000-0000-000000000000"

type

// Root represents a configured directory to scan.

// ScanRun tracks one scan execution.

// ScanError is a single filesystem/metadata failure recorded during a scan.

// TrackInfo is a catalog track joined with artist/album names.

// FileState is the previously scanned state of a file on disk.

// UpsertResult summarizes one persisted track.

// Store provides PostgreSQL persistence for library roots, scans and catalog entities.
Store struct {
	pool *pgxpool.Pool
}

// NewStore creates a library store.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func truncateError(s string) string {
	if len(s) > 2000 {
		return s[:2000]
	}
	return s
}

// PathHash returns the SHA-256 of a relative path.
func PathHash(rel string) []byte {
	sum := sha256.Sum256([]byte(rel))
	return sum[:]
}

// cleanDBText strips NUL and invalid UTF-8 sequences and bounds length so Postgres TEXT/JSONB never rejects rows.
func cleanDBText(s string, maxBytes int) string {
	s = strings.ToValidUTF8(s, "")
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	if maxBytes > 0 && len(s) > maxBytes {
		s = s[:maxBytes]
		for !utf8.ValidString(s) && len(s) > 0 {
			s = s[:len(s)-1]
		}
	}
	return strings.TrimSpace(s)
}

func nullableInt(v int) *int {
	if v <= 0 {
		return nil
	}
	return &v
}

func nullableIntDeref(v *int) *int {
	if v == nil || *v <= 0 {
		return nil
	}
	return v
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
