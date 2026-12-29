package content

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var m3uTrackRE = regexp.MustCompile(`(?:/api/v1)?/(?:tracks/([0-9a-fA-F-]{36})/stream|stream/([0-9a-fA-F-]{36}))`)

// ParseM3U extracts track IDs from M3U/M3U8 playlist content.
// Supports exported URLs (/api/v1/tracks/{id}/stream, /api/v1/stream/{id}),
// bare /tracks/{id}, or bare UUID lines.
func ParseM3U(body string) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	seen := map[uuid.UUID]bool{}
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var id uuid.UUID
		if m := m3uTrackRE.FindStringSubmatch(line); m != nil {
			raw := m[1]
			if raw == "" {
				raw = m[2]
			}
			id, _ = uuid.Parse(raw)
		} else {
			id, _ = uuid.Parse(line)
		}
		if id != uuid.Nil && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// ImportM3U parses M3U content and appends valid, active tracks to a playlist.
func (s *Store) ImportM3U(ctx context.Context, playlistID, ownerID uuid.UUID, body string) (int, error) {
	if !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return 0, fmt.Errorf("%w: playlist body must be valid UTF-8 without NUL bytes", ErrValidation)
	}
	ids, err := ParseM3U(body)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, errors.New("no valid track references found")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var playlistOwner uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT owner_id FROM playlists WHERE id=$1 FOR UPDATE`, playlistID).Scan(&playlistOwner); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	if playlistOwner != ownerID {
		return 0, ErrForbidden
	}

	// Single batched INSERT...SELECT instead of 2N round trips + per-row MAX(position) rescans.
	// WITH ORDINALITY preserves ParseM3U's deduplicated input order for active tracks;
	// positions are contiguous integers starting from max(position)+1 inside the locked tx.
	var added int
	if err := tx.QueryRow(ctx, `
		WITH base AS (
			SELECT COALESCE(MAX(position) + 1, 1) AS next_pos
			FROM playlist_tracks
			WHERE playlist_id = $1
		), ordered AS (
			SELECT t.id AS track_id, row_number() OVER (ORDER BY u.ord) AS rn
			FROM unnest($2::uuid[]) WITH ORDINALITY AS u(track_id, ord)
			JOIN tracks t ON t.id = u.track_id AND t.scan_status = 'active'
		), ins AS (
			INSERT INTO playlist_tracks (playlist_id, position, track_id, added_by)
			SELECT $1, base.next_pos + ordered.rn - 1, ordered.track_id, $3
			FROM ordered, base
			RETURNING playlist_id
		)
		SELECT count(*) FROM ins
	`, playlistID, ids, ownerID).Scan(&added); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE playlists SET updated_at=now() WHERE id=$1`, playlistID); err != nil {
		return 0, err
	}
	return added, tx.Commit(ctx)
}
