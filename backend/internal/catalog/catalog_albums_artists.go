package catalog

import (
	"context"

	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) ListAlbums(ctx context.Context, limit int, cursor, q string) (Page[Album], error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	qs, err := validateOptionalQ(q)
	if err != nil {
		return Page[Album]{}, err
	}
	var afterTime time.Time
	var afterID uuid.UUID
	if cursor != "" {
		afterTime, afterID, err = decodeCursor(cursor)
		if err != nil {
			return Page[Album]{}, err
		}
	}
	args := []any{}
	conds := []string{"1=1"}
	if qs != "" {
		_, hasTri := queryAlnumFlags(qs)
		if hasTri {
			qRef := fmt.Sprintf("$%d", len(args)+1)
			args = append(args, qs)
			likeRef := fmt.Sprintf("$%d", len(args)+1)
			args = append(args, escapeLikePattern(qs))
			conds = append(conds, fmt.Sprintf("(al.title_normalized %% %s OR al.title_normalized LIKE %s)", qRef, likeRef))
		} else {
			likeRef := fmt.Sprintf("$%d", len(args)+1)
			args = append(args, escapeLikePattern(qs))
			conds = append(conds, fmt.Sprintf("al.title_normalized LIKE %s", likeRef))
		}
	}
	if !afterTime.IsZero() {
		p1 := len(args) + 1
		conds = append(conds, fmt.Sprintf("(al.created_at, al.id) < ($%d::timestamptz, $%d::uuid)", p1, p1+1))
		args = append(args, afterTime, afterID)
	}
	args = append(args, limit+1)
	limitParam := len(args)
	// Page IDs + created_at first (materialized LIMIT), then compute track_count only for page rows.
	querySQL := fmt.Sprintf(`
		WITH page_albums AS MATERIALIZED (
			SELECT al.id, al.created_at FROM albums al WHERE %s ORDER BY al.created_at DESC, al.id DESC LIMIT $%d
		)
		SELECT al.id, al.title, COALESCE(ar.name,''), al.year, al.genre, al.cover_path,
		       (SELECT count(*) FROM tracks t WHERE t.album_id=al.id AND t.scan_status='active') AS track_count,
		       pa.created_at
		FROM page_albums pa
		JOIN albums al ON al.id = pa.id
		LEFT JOIN artists ar ON ar.id = al.album_artist_id
		ORDER BY pa.created_at DESC, al.id DESC`, strings.Join(conds, " AND "), limitParam)
	rows, err := s.pool.Query(ctx, querySQL, args...)
	if err != nil {
		return Page[Album]{}, fmt.Errorf("list albums: %w", err)
	}
	defer rows.Close()
	items := make([]Album, 0, limit)
	createdAts := make([]time.Time, 0, limit+1)
	for rows.Next() {
		var a Album
		var created time.Time
		if err := rows.Scan(&a.ID, &a.Title, &a.AlbumArtist, &a.Year, &a.Genre, &a.CoverPath, &a.TrackCount, &created); err != nil {
			return Page[Album]{}, err
		}
		items = append(items, a)
		createdAts = append(createdAts, created)
	}
	if err := rows.Err(); err != nil {
		return Page[Album]{}, err
	}
	var next string
	if len(items) > limit {
		last := items[limit-1]
		next = encodeCursor(createdAts[limit-1], last.ID)
		items = items[:limit]
	}
	return Page[Album]{Items: items, NextCursor: next}, nil
}

func (s *Store) GetAlbum(ctx context.Context, id uuid.UUID) (*Album, []Track, error) {
	var a Album
	err := s.pool.QueryRow(ctx, `
		SELECT al.id, al.title, COALESCE(ar.name,''), al.year, al.genre, al.cover_path,
		       (SELECT count(*) FROM tracks t WHERE t.album_id=al.id AND t.scan_status='active')
		FROM albums al LEFT JOIN artists ar ON ar.id=al.album_artist_id WHERE al.id=$1
	`, id).Scan(&a.ID, &a.Title, &a.AlbumArtist, &a.Year, &a.Genre, &a.CoverPath, &a.TrackCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	// Return ALL active tracks of the album in disc/track order (no 50-track truncation).
	rows, err := s.pool.Query(ctx, trackSelect+`
		WHERE t.album_id=$1 AND t.scan_status='active'
		ORDER BY COALESCE(t.disc_number, 1) ASC, COALESCE(t.track_number, 0) ASC, t.title_normalized ASC, t.id ASC`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	tracks := make([]Track, 0)
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, nil, err
		}
		tracks = append(tracks, *t)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return &a, tracks, nil
}

func (s *Store) ListArtists(ctx context.Context, limit int, cursor, q string) (Page[Artist], error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	qs, err := validateOptionalQ(q)
	if err != nil {
		return Page[Artist]{}, err
	}
	var afterTime time.Time
	var afterID uuid.UUID
	if cursor != "" {
		afterTime, afterID, err = decodeCursor(cursor)
		if err != nil {
			return Page[Artist]{}, err
		}
	}
	args := []any{}
	conds := []string{"1=1"}
	if qs != "" {
		_, hasTri := queryAlnumFlags(qs)
		if hasTri {
			qRef := fmt.Sprintf("$%d", len(args)+1)
			args = append(args, qs)
			likeRef := fmt.Sprintf("$%d", len(args)+1)
			args = append(args, escapeLikePattern(qs))
			conds = append(conds, fmt.Sprintf("(ar.name_normalized %% %s OR ar.name_normalized LIKE %s)", qRef, likeRef))
		} else {
			likeRef := fmt.Sprintf("$%d", len(args)+1)
			args = append(args, escapeLikePattern(qs))
			conds = append(conds, fmt.Sprintf("ar.name_normalized LIKE %s", likeRef))
		}
	}
	if !afterTime.IsZero() {
		p1 := len(args) + 1
		conds = append(conds, fmt.Sprintf("(ar.created_at, ar.id) < ($%d::timestamptz, $%d::uuid)", p1, p1+1))
		args = append(args, afterTime, afterID)
	}
	args = append(args, limit+1)
	limitParam := len(args)
	querySQL := fmt.Sprintf(`
		WITH page_artists AS MATERIALIZED (
			SELECT ar.id, ar.created_at FROM artists ar WHERE %s ORDER BY ar.created_at DESC, ar.id DESC LIMIT $%d
		)
		SELECT ar.id, ar.name, ar.cover_path, pa.created_at,
		       (SELECT count(DISTINCT ta.track_id) FROM track_artists ta JOIN tracks t ON t.id=ta.track_id WHERE ta.artist_id=ar.id AND t.scan_status='active') AS track_count,
		       (SELECT count(*) FROM albums al WHERE al.album_artist_id=ar.id) AS album_count
		FROM page_artists pa
		JOIN artists ar ON ar.id = pa.id
		ORDER BY pa.created_at DESC, ar.id DESC`, strings.Join(conds, " AND "), limitParam)
	rows, err := s.pool.Query(ctx, querySQL, args...)
	if err != nil {
		return Page[Artist]{}, fmt.Errorf("list artists: %w", err)
	}
	defer rows.Close()
	items := make([]Artist, 0, limit)
	createdAts := make([]time.Time, 0, limit+1)
	for rows.Next() {
		var a Artist
		var created time.Time
		if err := rows.Scan(&a.ID, &a.Name, &a.CoverPath, &created, &a.TrackCount, &a.AlbumCount); err != nil {
			return Page[Artist]{}, err
		}
		items = append(items, a)
		createdAts = append(createdAts, created)
	}
	if err := rows.Err(); err != nil {
		return Page[Artist]{}, err
	}
	var next string
	if len(items) > limit {
		last := items[limit-1]
		next = encodeCursor(createdAts[limit-1], last.ID)
		items = items[:limit]
	}
	return Page[Artist]{Items: items, NextCursor: next}, nil
}

func (s *Store) GetArtist(ctx context.Context, id uuid.UUID) (*Artist, []Album, []Track, error) {
	var a Artist
	var created time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT ar.id, ar.name, ar.cover_path, ar.created_at,
		       (SELECT count(DISTINCT ta.track_id) FROM track_artists ta JOIN tracks t ON t.id=ta.track_id WHERE ta.artist_id=ar.id AND t.scan_status='active'),
		       (SELECT count(*) FROM albums al WHERE al.album_artist_id=ar.id)
		FROM artists ar WHERE ar.id=$1`, id).Scan(&a.ID, &a.Name, &a.CoverPath, &created, &a.TrackCount, &a.AlbumCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, nil, err
	}
	alRows, err := s.pool.Query(ctx, `
		SELECT al.id, al.title, COALESCE(ar.name,''), al.year, al.genre, al.cover_path,
		       (SELECT count(*) FROM tracks t WHERE t.album_id=al.id AND t.scan_status='active')
		FROM albums al LEFT JOIN artists ar ON ar.id=al.album_artist_id
		WHERE al.album_artist_id=$1 ORDER BY al.year DESC NULLS LAST, al.title_normalized ASC`, id)
	if err != nil {
		return nil, nil, nil, err
	}
	defer alRows.Close()
	albums := []Album{}
	for alRows.Next() {
		var al Album
		if err := alRows.Scan(&al.ID, &al.Title, &al.AlbumArtist, &al.Year, &al.Genre, &al.CoverPath, &al.TrackCount); err != nil {
			return nil, nil, nil, err
		}
		albums = append(albums, al)
	}
	if err := alRows.Err(); err != nil {
		return nil, nil, nil, err
	}

	// Return all active tracks for the artist grouped by album (newest album year first),
	// ordered within each album by disc and track number.
	rows, err := s.pool.Query(ctx, trackSelect+`
		WHERE t.scan_status='active' AND EXISTS (SELECT 1 FROM track_artists ta WHERE ta.track_id=t.id AND ta.artist_id=$1)
		ORDER BY COALESCE(al.year, -9999) DESC, al.title_normalized ASC, COALESCE(t.disc_number, 1) ASC, COALESCE(t.track_number, 0) ASC, t.id ASC`, id)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	tracks := []Track{}
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, nil, nil, err
		}
		tracks = append(tracks, *t)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	return &a, albums, tracks, nil
}

func (s *Store) ListGenres(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT genre FROM tracks WHERE scan_status='active' AND genre <> '' ORDER BY genre ASC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
