package catalog

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type

// MaxSearchQueryRunes is the maximum allowed length of a search query after trimming.

Album struct {
	ID          uuid.UUID `json:"id"`
	Title       string    `json:"title"`
	AlbumArtist string    `json:"album_artist"`
	Year        *int      `json:"year,omitempty"`
	Genre       string    `json:"genre"`
	CoverPath   string    `json:"cover_path,omitempty"`
	TrackCount  int       `json:"track_count"`
}

var (
	ErrNotFound      = errors.New("catalog item not found")
	ErrInvalidCursor = errors.New("invalid cursor")
	ErrInvalidFilter = errors.New("invalid filter")
)

const MaxSearchQueryRunes = 200

type Store struct{ pool *pgxpool.Pool }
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

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// escapeLikePattern builds a case-insensitive LIKE pattern with user '%', '_' and '\' escaped
// so searching "%" cannot match the entire table.
// strings.Replacer is safe for concurrent use once constructed; building it per call
// allocated a full trie (~6.8 KB) on every search query (pprof-measured).
var likePatternEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLikePattern(s string) string {
	return "%" + likePatternEscaper.Replace(strings.ToLower(s)) + "%"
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

func validateOptionalQ(q string) (string, error) {
	if q == "" {
		return "", nil
	}
	if err := ValidateSearchQuery(q); err != nil {
		return "", err
	}
	return strings.TrimSpace(q), nil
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
