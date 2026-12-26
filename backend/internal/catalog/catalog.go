package catalog

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound      = errors.New("catalog item not found")
	ErrInvalidCursor = errors.New("invalid cursor")
	ErrInvalidFilter = errors.New("invalid filter")
)

// MaxSearchQueryRunes is the maximum allowed length of a search query after trimming.
const MaxSearchQueryRunes = 200

type Store struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

type Track struct {
	ID                  uuid.UUID  `json:"id"`
	Title               string     `json:"title"`
	TitleNorm           string     `json:"-"`
	Artist              string     `json:"artist"`
	Album               string     `json:"album"`
	AlbumArtist         string     `json:"album_artist"`
	AlbumID             *uuid.UUID `json:"album_id,omitempty"`
	Year                *int       `json:"year,omitempty"`
	Genre               string     `json:"genre"`
	DurationMS          int        `json:"duration_ms"`
	Codec               string     `json:"codec"`
	Format              string     `json:"format"`
	BitrateKbps         *int       `json:"bitrate_kbps,omitempty"`
	SampleRateHz        *int       `json:"sample_rate_hz,omitempty"`
	BitDepth            *int       `json:"bit_depth,omitempty"`
	Channels            *int       `json:"channels,omitempty"`
	CoverPath           string     `json:"cover_path,omitempty"`
	ReplayGainTrackGain *float64   `json:"replaygain_track_gain,omitempty"`
	ReplayGainAlbumGain *float64   `json:"replaygain_album_gain,omitempty"`
	AddedAt             time.Time  `json:"added_at"`

	DiscNum  int `json:"-"`
	TrackNum int `json:"-"`
}

type Album struct {
	ID          uuid.UUID `json:"id"`
	Title       string    `json:"title"`
	AlbumArtist string    `json:"album_artist"`
	Year        *int      `json:"year,omitempty"`
	Genre       string    `json:"genre"`
	CoverPath   string    `json:"cover_path,omitempty"`
	TrackCount  int       `json:"track_count"`
}

type Artist struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	AlbumCount int       `json:"album_count"`
	TrackCount int       `json:"track_count"`
	CoverPath  string    `json:"cover_path,omitempty"`
}

type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}

type TrackFilter struct {
	AlbumID  *uuid.UUID
	ArtistID *uuid.UUID
	Genre    string
	Query    string
	Sort     string
	Order    string
	Limit    int
	Cursor   string
}

const trackSelectCols = `SELECT t.id, t.title, t.title_normalized,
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

// buildTSQueryText extracts dictionary lexemes on the server (to_tsvector 'simple') and
// builds one safe combined exact|prefix tsquery string in Go. Passing this as an external
// parameter to to_tsquery('simple', $param) keeps RHS PARAM_EXTERN-only so PostgreSQL uses
// GIN Index Cond (and BitmapOr with trigram GIN) instead of mispriced btree date scans.
func (s *Store) buildTSQueryText(ctx context.Context, q string) (string, error) {
	var lexemes []string
	if err := s.pool.QueryRow(ctx, `SELECT tsvector_to_array(to_tsvector('simple', $1))`, q).Scan(&lexemes); err != nil {
		return "", fmt.Errorf("extract search lexemes: %w", err)
	}
	escaper := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	quoted := make([]string, 0, len(lexemes))
	for _, l := range lexemes {
		if strings.TrimSpace(l) == "" {
			continue
		}
		quoted = append(quoted, "'"+escaper.Replace(l)+"'")
	}
	if len(quoted) == 0 {
		return "", nil
	}
	exact := strings.Join(quoted, " & ")
	prefParts := make([]string, len(quoted))
	for i, qTok := range quoted {
		prefParts[i] = qTok + ":*"
	}
	return "(" + exact + ") | (" + strings.Join(prefParts, " & ") + ")", nil
}

// escapeLikePattern builds a case-insensitive LIKE pattern with user '%', '_' and '\' escaped
// so searching "%" cannot match the entire table.
func escapeLikePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(strings.ToLower(s)) + "%"
}

// queryAlnumFlags reports whether q contains any letter/digit and whether it contains
// a run of >=3 consecutive letters/digits (i.e. has at least one pg_trgm trigram).
func queryAlnumFlags(q string) (hasAlnum bool, hasTrigram bool) {
	run := 0
	for _, r := range q {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			hasAlnum = true
			run++
			if run >= 3 {
				hasTrigram = true
			}
		} else {
			run = 0
		}
	}
	return hasAlnum, hasTrigram
}

// ValidateSearchQuery validates a non-empty search query string (1..200 runes after trim, valid UTF-8, no NUL).
func ValidateSearchQuery(q string) error {
	trimmed := strings.TrimSpace(q)
	n := utf8.RuneCountInString(trimmed)
	if n < 1 || n > MaxSearchQueryRunes {
		return fmt.Errorf("%w: q must be between 1 and %d characters", ErrInvalidFilter, MaxSearchQueryRunes)
	}
	if strings.ContainsRune(q, 0) || !utf8.ValidString(q) {
		return fmt.Errorf("%w: q must be valid UTF-8 without NUL bytes", ErrInvalidFilter)
	}
	return nil
}

func validateOptionalQ(q string) (string, error) {
	if q == "" {
		return "", nil
	}
	if err := ValidateSearchQuery(q); err != nil {
		return "", err
	}
	return strings.TrimSpace(q), nil
}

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

func normalizeTrackSortOrder(sortKey, order string) (string, string, bool, error) {
	switch sortKey {
	case "":
		sortKey = "added"
	case "added", "title", "year", "track":
	default:
		return "", "", false, fmt.Errorf("%w: sort must be one of added, title, year, track", ErrInvalidFilter)
	}
	if order == "" {
		if sortKey == "added" || sortKey == "year" {
			return sortKey, "desc", true, nil
		}
		return sortKey, "asc", false, nil
	}
	switch strings.ToLower(order) {
	case "asc":
		return sortKey, "asc", false, nil
	case "desc":
		return sortKey, "desc", true, nil
	default:
		return "", "", false, fmt.Errorf("%w: order must be asc or desc", ErrInvalidFilter)
	}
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

func curID(s string) uuid.UUID {
	id, _ := uuid.Parse(s)
	return id
}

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

type SearchResult struct {
	Tracks  []Track  `json:"tracks"`
	Albums  []Album  `json:"albums"`
	Artists []Artist `json:"artists"`
}

func (s *Store) Search(ctx context.Context, q string, limit int) (SearchResult, error) {
	if err := ValidateSearchQuery(q); err != nil {
		return SearchResult{}, err
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	q = strings.TrimSpace(q)
	tr, err := s.ListTracks(ctx, TrackFilter{Query: q, Limit: limit})
	if err != nil {
		return SearchResult{}, err
	}
	al, err := s.ListAlbums(ctx, limit, "", q)
	if err != nil {
		return SearchResult{}, err
	}
	ar, err := s.ListArtists(ctx, limit, "", q)
	if err != nil {
		return SearchResult{}, err
	}
	return SearchResult{Tracks: tr.Items, Albums: al.Items, Artists: ar.Items}, nil
}

type cursorPayload struct {
	T string `json:"t"`
	I string `json:"i"`
}

func encodeCursor(t time.Time, id uuid.UUID) string {
	b, _ := json.Marshal(cursorPayload{T: t.UTC().Format(time.RFC3339Nano), I: id.String()})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(c string) (time.Time, uuid.UUID, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, uuid.Nil, ErrInvalidCursor
	}
	var p cursorPayload
	if err := json.Unmarshal(b, &p); err != nil {
		return time.Time{}, uuid.Nil, ErrInvalidCursor
	}
	t, err := time.Parse(time.RFC3339Nano, p.T)
	if err != nil {
		return time.Time{}, uuid.Nil, ErrInvalidCursor
	}
	id, err := uuid.Parse(p.I)
	if err != nil {
		return time.Time{}, uuid.Nil, ErrInvalidCursor
	}
	return t, id, nil
}

type trackCursor struct {
	Sort     string `json:"s"`
	Order    string `json:"o"`
	Fuzzy    bool   `json:"fz,omitempty"`
	Added    string `json:"a,omitempty"`
	Title    string `json:"n,omitempty"`
	Year     int    `json:"y,omitempty"`
	Disc     int    `json:"d,omitempty"`
	TrackNum int    `json:"tn,omitempty"`
	ID       string `json:"i"`
}

func encodeTrackCursor(sortKey, order string, t Track) string {
	return encodeTrackCursorMode(sortKey, order, t, false)
}

func encodeTrackCursorMode(sortKey, order string, t Track, fuzzy bool) string {
	c := trackCursor{
		Sort:     sortKey,
		Order:    order,
		Fuzzy:    fuzzy,
		Added:    t.AddedAt.UTC().Format(time.RFC3339Nano),
		Title:    t.TitleNorm,
		Year:     -9999,
		Disc:     t.DiscNum,
		TrackNum: t.TrackNum,
		ID:       t.ID.String(),
	}
	if t.Year != nil {
		c.Year = *t.Year
	}
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeTrackCursor(c, sortKey, order string) (*trackCursor, error) {
	if len(c) > 2048 {
		return nil, ErrInvalidCursor
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	var p trackCursor
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, ErrInvalidCursor
	}
	if p.Sort != sortKey || p.Order != order {
		return nil, ErrInvalidCursor
	}
	if _, err := uuid.Parse(p.ID); err != nil {
		return nil, ErrInvalidCursor
	}
	if sortKey == "added" || sortKey == "year" {
		if _, err := time.Parse(time.RFC3339Nano, p.Added); err != nil {
			return nil, ErrInvalidCursor
		}
	}
	return &p, nil
}
