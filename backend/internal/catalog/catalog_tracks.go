package catalog

import (
	"context"

	"errors"
	"fmt"
	"strings"
	"time"

	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const

// MaxSearchQueryRunes is the maximum allowed length of a search query after trimming.

trackSelectCols = `SELECT t.id, t.title, t.title_normalized,
       COALESCE((SELECT a.name FROM track_artists ta JOIN artists a ON a.id=ta.artist_id WHERE ta.track_id=t.id AND ta.role='main' LIMIT 1), 'Unknown Artist') AS artist,
       COALESCE(al.title, 'Unknown Album') AS album,
       COALESCE(aa.name, COALESCE((SELECT a.name FROM track_artists ta JOIN artists a ON a.id=ta.artist_id WHERE ta.track_id=t.id AND ta.role='main' LIMIT 1), 'Unknown Artist')) AS album_artist,
       t.album_id, t.year, t.genre, t.duration_ms, t.codec, t.format,
       t.bitrate_kbps, t.sample_rate_hz, t.bit_depth, t.channels,
       COALESCE(al.cover_path,''), t.added_at,
       t.replaygain_track_gain::numeric::float8, t.replaygain_album_gain::numeric::float8,
       COALESCE(t.disc_number, 1), COALESCE(t.track_number, 0)`
const trackFrom = `FROM tracks t
LEFT JOIN albums al ON al.id=t.album_id
LEFT JOIN artists aa ON aa.id=al.album_artist_id`
const trackSelect = trackSelectCols + "\n" + trackFrom

func (s *Store) GetTrack(ctx context.Context, id uuid.UUID) (*Track, error) {
	row := s.pool.QueryRow(ctx, trackSelect+` WHERE t.id=$1 AND t.scan_status='active'`, id)
	t, err := scanTrack(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get track: %w", err)
	}
	return t, nil
}

func scanTrack(row pgx.Row) (*Track, error) {
	var t Track
	if err := row.Scan(&t.ID, &t.Title, &t.TitleNorm, &t.Artist, &t.Album, &t.AlbumArtist, &t.AlbumID, &t.Year, &t.Genre,
		&t.DurationMS, &t.Codec, &t.Format, &t.BitrateKbps, &t.SampleRateHz, &t.BitDepth, &t.Channels, &t.CoverPath, &t.AddedAt,
		&t.ReplayGainTrackGain, &t.ReplayGainAlbumGain, &t.DiscNum, &t.TrackNum); err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) ListTracks(ctx context.Context, f TrackFilter) (Page[Track], error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	sortKey, orderDir, desc, err := normalizeTrackSortOrder(f.Sort, f.Order)
	if err != nil {
		return Page[Track]{}, err
	}
	if f.Genre != "" {
		if utf8.RuneCountInString(f.Genre) > 200 || strings.ContainsRune(f.Genre, 0) || !utf8.ValidString(f.Genre) {
			return Page[Track]{}, fmt.Errorf("%w: invalid genre filter", ErrInvalidFilter)
		}
	}
	q, err := validateOptionalQ(f.Query)
	if err != nil {
		return Page[Track]{}, err
	}

	var cur *trackCursor
	if f.Cursor != "" {
		cur, err = decodeTrackCursor(f.Cursor, sortKey, orderDir)
		if err != nil {
			return Page[Track]{}, err
		}
	}

	dirWord := "ASC"
	cmpOp := ">"
	if desc {
		dirWord = "DESC"
		cmpOp = "<"
	}
	order := "t.added_at " + dirWord + ", t.id " + dirWord
	switch sortKey {
	case "title":
		order = "t.title_normalized " + dirWord + ", t.id " + dirWord
	case "year":
		order = "COALESCE(t.year, -9999) " + dirWord + ", t.added_at " + dirWord + ", t.id " + dirWord
	case "track":
		order = "COALESCE(t.disc_number, 1) " + dirWord + ", COALESCE(t.track_number, 0) " + dirWord + ", t.title_normalized " + dirWord + ", t.id " + dirWord
	}

	baseWhere := []string{"t.scan_status = 'active'"}
	baseArgs := []any{}
	if f.AlbumID != nil {
		baseWhere = append(baseWhere, fmt.Sprintf("t.album_id = $%d", len(baseArgs)+1))
		baseArgs = append(baseArgs, *f.AlbumID)
	}
	if f.Genre != "" {
		baseWhere = append(baseWhere, fmt.Sprintf("lower(t.genre) = lower($%d)", len(baseArgs)+1))
		baseArgs = append(baseArgs, f.Genre)
	}
	if f.ArtistID != nil {
		baseWhere = append(baseWhere, fmt.Sprintf("EXISTS (SELECT 1 FROM track_artists ta WHERE ta.track_id=t.id AND ta.artist_id=$%d)", len(baseArgs)+1))
		baseArgs = append(baseArgs, *f.ArtistID)
	}

	var curAdded time.Time
	if cur != nil {
		if sortKey == "added" || sortKey == "year" {
			curAdded, err = time.Parse(time.RFC3339Nano, cur.Added)
			if err != nil {
				return Page[Track]{}, ErrInvalidCursor
			}
		}
	}

	_, hasTri := queryAlnumFlags(q)
	tsqText := ""
	if q != "" {
		tsqText, err = s.buildTSQueryText(ctx, q)
		if err != nil {
			return Page[Track]{}, err
		}
	}

	// Main search condition: one external tsquery param on tsvector GIN, plus escaped LIKE
	// only when >=3 alphanumeric chars exist (pg_trgm trigrams present). When there are no
	// FTS lexemes (pure symbol query), run LIKE alone. Each parameter is appended iff its
	// clause is included, keeping $1..$N contiguous and fully typed.
	mainSearch := func(dst *[]any) string {
		var conds []string
		if tsqText != "" {
			tsqRef := fmt.Sprintf("$%d", len(*dst)+1)
			*dst = append(*dst, tsqText)
			conds = append(conds, "t.search_vector @@ to_tsquery('simple', "+tsqRef+")")
		}
		if hasTri || tsqText == "" {
			likeRef := fmt.Sprintf("$%d", len(*dst)+1)
			*dst = append(*dst, escapeLikePattern(q))
			conds = append(conds, "t.title_normalized LIKE "+likeRef)
		}
		return "(" + strings.Join(conds, " OR ") + ")"
	}

	fuzzySearch := func(dst *[]any) string {
		qRef := fmt.Sprintf("$%d", len(*dst)+1)
		*dst = append(*dst, q)
		return "(t.title_normalized % " + qRef + ")"
	}

	runPage := func(searchFn func(*[]any) string, fuzzy bool) (Page[Track], error) {
		args := append([]any{}, baseArgs...)
		where := append([]string{}, baseWhere...)
		if q != "" {
			where = append(where, searchFn(&args))
		}
		if cur != nil {
			switch sortKey {
			case "added":
				n := len(args) + 1
				where = append(where, fmt.Sprintf("(t.added_at, t.id) %s ($%d::timestamptz, $%d::uuid)", cmpOp, n, n+1))
				args = append(args, curAdded, curID(cur.ID))
			case "title":
				n := len(args) + 1
				where = append(where, fmt.Sprintf("(t.title_normalized, t.id) %s ($%d::text, $%d::uuid)", cmpOp, n, n+1))
				args = append(args, cur.Title, curID(cur.ID))
			case "year":
				n := len(args) + 1
				where = append(where, fmt.Sprintf("(COALESCE(t.year, -9999), t.added_at, t.id) %s ($%d::int, $%d::timestamptz, $%d::uuid)", cmpOp, n, n+1, n+2))
				args = append(args, cur.Year, curAdded, curID(cur.ID))
			case "track":
				n := len(args) + 1
				where = append(where, fmt.Sprintf("(COALESCE(t.disc_number, 1), COALESCE(t.track_number, 0), t.title_normalized, t.id) %s ($%d::int, $%d::int, $%d::text, $%d::uuid)", cmpOp, n, n+1, n+2, n+3))
				args = append(args, cur.Disc, cur.TrackNum, cur.Title, curID(cur.ID))
			}
		}
		args = append(args, f.Limit+1)
		limitParam := len(args)
		// Select the page's track IDs + sort keys from tracks alone first (fast index-only / GIN
		// plans), then enrich only those f.Limit+1 rows. All WHERE terms reference tracks t only,
		// and albums/artists are 1:1 LEFT JOINs, so the resulting set and order are identical.
		qSQL := "WITH page_ids AS MATERIALIZED (SELECT t.id FROM tracks t WHERE " + strings.Join(where, " AND ") +
			fmt.Sprintf(" ORDER BY %s LIMIT $%d) ", order, limitParam) + trackSelectCols +
			"\nFROM page_ids pi JOIN tracks t ON t.id = pi.id" +
			"\nLEFT JOIN albums al ON al.id=t.album_id LEFT JOIN artists aa ON aa.id=al.album_artist_id\nORDER BY " + order
		rows, err := s.pool.Query(ctx, qSQL, args...)
		if err != nil {
			return Page[Track]{}, fmt.Errorf("list tracks: %w", err)
		}
		defer rows.Close()
		items := make([]Track, 0, f.Limit)
		for rows.Next() {
			t, err := scanTrack(rows)
			if err != nil {
				return Page[Track]{}, err
			}
			items = append(items, *t)
		}
		if err := rows.Err(); err != nil {
			return Page[Track]{}, err
		}
		var next string
		if len(items) > f.Limit {
			last := items[f.Limit-1]
			next = encodeTrackCursorMode(sortKey, orderDir, last, fuzzy)
			items = items[:f.Limit]
		}
		return Page[Track]{Items: items, NextCursor: next}, nil
	}

	// Trigram similarity fallback for typos on first page (or continuation of a fuzzy cursor).
	// Only triggered when primary FTS/prefix/substring produced zero first-page results,
	// so normal queries never pay trigram similarity scan cost.
	if q != "" && hasTri {
		if cur != nil && cur.Fuzzy {
			return runPage(fuzzySearch, true)
		}
		if cur == nil {
			p, err := runPage(mainSearch, false)
			if err != nil {
				return Page[Track]{}, err
			}
			if len(p.Items) == 0 {
				return runPage(fuzzySearch, true)
			}
			return p, nil
		}
	}
	return runPage(mainSearch, false)
}
