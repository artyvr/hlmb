package catalog

import (
	"encoding/base64"
	"encoding/json"

	"time"

	"github.com/google/uuid"
)

type

// MaxSearchQueryRunes is the maximum allowed length of a search query after trimming.

// buildTSQueryText extracts dictionary lexemes on the server (to_tsvector 'simple') and
// builds one safe combined exact|prefix tsquery string in Go. Passing this as an external
// parameter to to_tsquery('simple', $param) keeps RHS PARAM_EXTERN-only so PostgreSQL uses
// GIN Index Cond (and BitmapOr with trigram GIN) instead of mispriced btree date scans.

// escapeLikePattern builds a case-insensitive LIKE pattern with user '%', '_' and '\' escaped
// so searching "%" cannot match the entire table.

// queryAlnumFlags reports whether q contains any letter/digit and whether it contains
// a run of >=3 consecutive letters/digits (i.e. has at least one pg_trgm trigram).

// ValidateSearchQuery validates a non-empty search query string (1..200 runes after trim, valid UTF-8, no NUL).

// Main search condition: one external tsquery param on tsvector GIN, plus escaped LIKE
// only when >=3 alphanumeric chars exist (pg_trgm trigrams present). When there are no
// FTS lexemes (pure symbol query), run LIKE alone. Each parameter is appended iff its
// clause is included, keeping $1..$N contiguous and fully typed.

// Select the page's track IDs + sort keys from tracks alone first (fast index-only / GIN
// plans), then enrich only those f.Limit+1 rows. All WHERE terms reference tracks t only,
// and albums/artists are 1:1 LEFT JOINs, so the resulting set and order are identical.

// Trigram similarity fallback for typos on first page (or continuation of a fuzzy cursor).
// Only triggered when primary FTS/prefix/substring produced zero first-page results,
// so normal queries never pay trigram similarity scan cost.

// Page IDs + created_at first (materialized LIMIT), then compute track_count only for page rows.

// Return ALL active tracks of the album in disc/track order (no 50-track truncation).

// Return all active tracks for the artist grouped by album (newest album year first),
// ordered within each album by disc and track number.

cursorPayload struct {
	T string `json:"t"`
	I string `json:"i"`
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

func curID(s string) uuid.UUID {
	id, _ := uuid.Parse(s)
	return id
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
