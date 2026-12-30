package library

import (
	"context"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// compactFileState is the in-memory per-track state used during a full walk.
// Keyed by [32]byte path hash to avoid 64-char hex string keys and extra seen-set maps.
type compactFileState struct {
	id        uuid.UUID
	mtime     time.Time
	size      int64
	overrides []byte
	status    string
	seen      bool
}

func (s *Store) loadCompactFileStates(ctx context.Context, rootID uuid.UUID) (map[[32]byte]compactFileState, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, path_hash, mtime, file_size, metadata_override, scan_status
		FROM tracks WHERE library_root_id = $1
	`, rootID)
	if err != nil {
		return nil, fmt.Errorf("load compact file states: %w", err)
	}
	defer rows.Close()
	out := make(map[[32]byte]compactFileState)
	for rows.Next() {
		var st compactFileState
		var hb []byte
		var mt *time.Time
		if err := rows.Scan(&st.id, &hb, &mt, &st.size, &st.overrides, &st.status); err != nil {
			return nil, err
		}
		if len(hb) != 32 {
			continue
		}
		var key [32]byte
		copy(key[:], hb)
		if mt != nil {
			st.mtime = *mt
		}
		out[key] = st
	}
	return out, rows.Err()
}

// LoadStatesByRelPaths loads FileState only for tracks matching the given relative paths.
func (s *Store) LoadStatesByRelPaths(ctx context.Context, rootID uuid.UUID, rels []string) (map[string]FileState, error) {
	hashes := make([]string, 0, len(rels))
	seen := make(map[string]bool, len(rels))
	for _, r := range rels {
		h := hex.EncodeToString(PathHash(r))
		if !seen[h] {
			seen[h] = true
			hashes = append(hashes, h)
		}
	}
	return s.LoadFileStatesByHashes(ctx, rootID, hashes)
}

// TrackRelocation describes one detected file move/rename to apply in place (preserving track ID).
type TrackRelocation struct {
	TrackID uuid.UUID
	NewRel  string
	NewHash []byte
}

// RelocateTrackPaths applies track path relocations in a single transaction (sorted by destination path).
func (s *Store) RelocateTrackPaths(ctx context.Context, moves []TrackRelocation) (int, error) {
	if len(moves) == 0 {
		return 0, nil
	}
	sorted := append([]TrackRelocation(nil), moves...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].NewRel < sorted[j].NewRel })
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin relocate tracks: %w", err)
	}
	defer tx.Rollback(ctx)
	applied := 0
	for _, m := range sorted {
		tag, err := tx.Exec(ctx, `
			UPDATE tracks SET path = $1, path_hash = $2, scan_status = 'active', updated_at = now()
			WHERE id = $3
		`, cleanDBText(m.NewRel, 4096), m.NewHash, m.TrackID)
		if err != nil {
			return 0, fmt.Errorf("relocate track: %w", err)
		}
		applied += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit relocate tracks: %w", err)
	}
	return applied, nil
}

// LoadTrackIDsByDirPrefixes returns active/missing track IDs under any of the given directory paths
// (relative to root, using forward slashes, no trailing slash).
func (s *Store) LoadTrackIDsByDirPrefixes(ctx context.Context, rootID uuid.UUID, dirRels []string) ([]uuid.UUID, error) {
	if len(dirRels) == 0 {
		return nil, nil
	}
	escaper := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	patterns := make([]string, 0, len(dirRels))
	for _, d := range dirRels {
		d = strings.TrimSuffix(d, "/")
		if d == "" || d == "." {
			continue
		}
		patterns = append(patterns, escaper.Replace(d)+"/%")
	}
	if len(patterns) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id FROM tracks
		WHERE library_root_id = $1 AND scan_status IN ('active', 'missing')
		  AND path LIKE ANY($2::text[])
	`, rootID, patterns)
	if err != nil {
		return nil, fmt.Errorf("load track ids by dir prefixes: %w", err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
