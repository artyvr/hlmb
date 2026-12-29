package catalog

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"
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

SearchResult struct {
	Tracks  []Track  `json:"tracks"`
	Albums  []Album  `json:"albums"`
	Artists []Artist `json:"artists"`
}

var tsQueryEscaper = strings.NewReplacer(`\`, `\\`, `'`, `\'`)

func (s *Store) buildTSQueryText(ctx context.Context, q string) (string, error) {
	var lexemes []string
	if err := s.pool.QueryRow(ctx, `SELECT tsvector_to_array(to_tsvector('simple', $1))`, q).Scan(&lexemes); err != nil {
		return "", fmt.Errorf("extract search lexemes: %w", err)
	}
	quoted := make([]string, 0, len(lexemes))
	for _, l := range lexemes {
		if strings.TrimSpace(l) == "" {
			continue
		}
		quoted = append(quoted, "'"+tsQueryEscaper.Replace(l)+"'")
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

func (s *Store) Search(ctx context.Context, q string, limit int) (SearchResult, error) {
	if err := ValidateSearchQuery(q); err != nil {
		return SearchResult{}, err
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	q = strings.TrimSpace(q)
	// Tracks, albums and artists searches are independent read-only queries. Running them
	// concurrently cuts wall latency from sum(T) to max(T), and errgroup cancellation aborts
	// sibling queries as soon as one fails or the client cancels the HTTP request context.
	g, gctx := errgroup.WithContext(ctx)
	var tr Page[Track]
	var al Page[Album]
	var ar Page[Artist]
	g.Go(func() error {
		var err error
		tr, err = s.ListTracks(gctx, TrackFilter{Query: q, Limit: limit})
		return err
	})
	g.Go(func() error {
		var err error
		al, err = s.ListAlbums(gctx, limit, "", q)
		return err
	})
	g.Go(func() error {
		var err error
		ar, err = s.ListArtists(gctx, limit, "", q)
		return err
	})
	if err := g.Wait(); err != nil {
		return SearchResult{}, err
	}
	return SearchResult{Tracks: tr.Items, Albums: al.Items, Artists: ar.Items}, nil
}
