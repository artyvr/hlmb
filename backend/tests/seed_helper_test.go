package tests

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type seedTrackSpec struct {
	Title     string
	Artist    string
	Album     string
	Genre     string
	Year      *int
	TrackNum  *int
	DiscNum   *int
	RGTrack   *float64
	RGAlbum   *float64
	CreatedAt time.Time
}

func intPtr(v int) *int           { return &v }
func floatPtr(v float64) *float64 { return &v }

// createLibraryRootRow inserts a library root row directly via SQL.
func createLibraryRootRow(t *testing.T, pool *pgxpool.Pool, path string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := pool.Exec(context.Background(),
		`INSERT INTO library_roots (id, path, label, is_enabled) VALUES ($1, $2, 'seed-root', true)`, id, path)
	if err != nil {
		t.Fatalf("insert library root: %v", err)
	}
	return id
}

// seedCatalogRows inserts tracks, albums, artists and track_artists via SQL (fast for scale).
func seedCatalogRows(t *testing.T, pool *pgxpool.Pool, rootID uuid.UUID, specs []seedTrackSpec) []uuid.UUID {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	ids := make([]uuid.UUID, 0, len(specs))

	// Distinct artists.
	artistIDs := map[string]uuid.UUID{}
	for _, s := range specs {
		if _, ok := artistIDs[s.Artist]; !ok {
			id := uuid.New()
			artistIDs[s.Artist] = id
			created := s.CreatedAt
			if created.IsZero() {
				created = now
			}
			if _, err := pool.Exec(ctx, `
				INSERT INTO artists (id, name, name_normalized, sort_name, created_at, updated_at)
				VALUES ($1, $2, lower($2), $2, $3, $3)
				ON CONFLICT (name_normalized) DO NOTHING`, id, s.Artist, created); err != nil {
				t.Fatalf("insert artist: %v", err)
			}
			if err := pool.QueryRow(ctx, `SELECT id FROM artists WHERE name_normalized = lower($1)`, s.Artist).Scan(&id); err != nil {
				t.Fatal(err)
			}
			artistIDs[s.Artist] = id
		}
	}

	// Distinct albums keyed by title + album artist.
	type albumKey struct{ title, artist string }
	albumIDs := map[albumKey]uuid.UUID{}
	albumCreated := map[string]time.Time{}
	for _, s := range specs {
		aName := s.Artist
		if aName == "" {
			aName = "Unknown Artist"
		}
		title := s.Album
		if title == "" {
			title = "Unknown Album"
		}
		k := albumKey{title: title, artist: aName}
		if _, ok := albumIDs[k]; !ok {
			id := uuid.New()
			created := s.CreatedAt
			if created.IsZero() {
				created = now
			}
			if prev, exists := albumCreated[k.title+"\x00"+aName]; !exists || created.Before(prev) {
				albumCreated[k.title+"\x00"+aName] = created
			}
			created = albumCreated[k.title+"\x00"+aName]
			_, err := pool.Exec(ctx, `
				INSERT INTO albums (id, title, title_normalized, album_artist_id, year, genre, created_at, updated_at)
				VALUES ($1, $2, lower($2), $3, $4, $5, $6, $6)
				ON CONFLICT (title_normalized, COALESCE(album_artist_id, '00000000-0000-0000-0000-000000000000'::uuid)) DO NOTHING`,
				id, title, artistIDs[aName], s.Year, s.Genre, created)
			if err != nil {
				t.Fatalf("insert album: %v", err)
			}
			var dbID uuid.UUID
			if err := pool.QueryRow(ctx, `SELECT id FROM albums WHERE title_normalized = lower($1) AND album_artist_id = $2`, title, artistIDs[aName]).Scan(&dbID); err != nil {
				t.Fatal(err)
			}
			albumIDs[k] = dbID
		}
	}

	// Insert tracks in a single pipelined batch.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	trackIDs := make([]uuid.UUID, 0, len(specs))
	type linkRow struct {
		trackID, artistID uuid.UUID
	}
	var links []linkRow

	for i, s := range specs {
		rel := fmt.Sprintf("seed/%s/track-%s-%d.mp3", s.Artist, s.Title, i)
		// Deterministic SHA-256 digest of rel for path_hash.
		hash := sha256HexBytes(rel)
		tid := uuid.New()
		artistName := s.Artist
		if artistName == "" {
			artistName = "Unknown Artist"
		}
		albumTitle := s.Album
		if albumTitle == "" {
			albumTitle = "Unknown Album"
		}
		aKey := albumKey{title: albumTitle, artist: s.Artist}
		albumID := albumIDs[aKey]
		created := s.CreatedAt
		if created.IsZero() {
			created = now
		}
		codec := "mp3"
		format := "mp3"
		if _, err := tx.Exec(ctx, `
			INSERT INTO tracks (
				id, library_root_id, path, path_hash, title, title_normalized, album_id,
				track_number, disc_number, year, genre, duration_ms, bitrate_kbps, codec, format,
				file_size, mtime, scan_status, added_at, updated_at, search_text,
				replaygain_track_gain, replaygain_album_gain
			) VALUES (
				$1, $2, $3, $4, $5, lower($5), $6,
				$7, $8, $9, $10, 180000, 192, $11, $12,
				100000, $13, 'active', $13, $13, $14,
				$15, $16
			)`,
			tid, rootID, rel, hash, s.Title, albumID, s.TrackNum, s.DiscNum, s.Year, s.Genre,
			codec, format, created, s.Title+" "+albumTitle+" "+s.Artist, s.RGTrack, s.RGAlbum); err != nil {
			t.Fatalf("insert track %d (%s): %v", i, s.Title, err)
		}
		ids = append(ids, tid)
		trackIDs = append(trackIDs, tid)
		aid := artistIDs[s.Artist]
		links = append(links, linkRow{trackID: tid, artistID: aid})
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if len(links) > 0 {
		b := &pgx.Batch{}
		for _, l := range links {
			b.Queue(`INSERT INTO track_artists (track_id, artist_id, role) VALUES ($1, $2, 'main') ON CONFLICT DO NOTHING`, l.trackID, l.artistID)
		}
		if err := pool.SendBatch(ctx, b).Close(); err != nil {
			t.Fatalf("link artists batch: %v", err)
		}
	}
	return trackIDs
}

func sha256HexBytes(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

func makeRealWAV(t *testing.T, path string, durationSec string, freq string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "sine=frequency="+freq+":duration="+durationSec,
		"-ac", "1", "-ar", "44100", "-c:a", "pcm_s16le",
		"-metadata", "title="+filepath.Base(path),
		"-metadata", "artist=TestArtist",
		"-metadata", "album=TestAlbum",
		path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate wav %s: %v %s", path, err, out)
	}
}
