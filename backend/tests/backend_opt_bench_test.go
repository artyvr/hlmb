package tests

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/catalog"
	"github.com/musicbox/hlmb/backend/internal/content"
)

// Opt-in benchmarks for measurement-driven backend optimization:
//   MUSICBOX_BENCH_DATABASE_URL='postgres://.../musicbox_backend_opt_bench?sslmode=disable' \
//     go test ./tests -run '^$' -bench 'BenchmarkOpt' -benchmem -count=5

type queryCounterTracer struct{ count atomic.Int64 }

func (t *queryCounterTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	t.count.Add(1)
	return ctx
}

func (t *queryCounterTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func openOptBenchPool(b *testing.B) (*pgxpool.Pool, *queryCounterTracer) {
	b.Helper()
	url := os.Getenv("MUSICBOX_BENCH_DATABASE_URL")
	if url == "" {
		b.Skip("set MUSICBOX_BENCH_DATABASE_URL to run optimization benchmarks (dedicated scratch DB)")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		b.Fatal(err)
	}
	tr := &queryCounterTracer{}
	cfg.ConnConfig.Tracer = tr
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(pool.Close)
	return pool, tr
}

func mustExecB(b *testing.B, pool *pgxpool.Pool, sql string, args ...any) {
	b.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := pool.Exec(ctx, sql, args...); err != nil {
		b.Fatalf("exec failed: %v\nSQL: %s", err, sql)
	}
}

func seedOptBenchLibrary(b *testing.B, pool *pgxpool.Pool, nTracks int) []uuid.UUID {
	b.Helper()
	ctx := context.Background()

	var existing int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM tracks`).Scan(&existing); err == nil && existing >= nTracks {
		rows, err := pool.Query(ctx, `SELECT id FROM tracks WHERE scan_status='active' ORDER BY title LIMIT 200`)
		if err == nil {
			var ids []uuid.UUID
			for rows.Next() {
				var id uuid.UUID
				_ = rows.Scan(&id)
				ids = append(ids, id)
			}
			rows.Close()
			if len(ids) >= 100 {
				return ids
			}
		}
	}

	b.Logf("seeding %d tracks for optimization benchmarks...", nTracks)
	start := time.Now()
	mustExecB(b, pool, `TRUNCATE users, library_roots, albums, artists, tracks, track_artists CASCADE`)

	var rootID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO library_roots (id, path, label, is_enabled) VALUES ($1, '/bench', 'bench', true) RETURNING id`, uuid.New()).Scan(&rootID); err != nil {
		b.Fatal(err)
	}

	// Artists
	nArtists := 2000
	artistIDs := make([]uuid.UUID, nArtists)
	artistRows := make([][]any, nArtists)
	wordsA := []string{"Neon Horizon", "Silver Ocean", "Abbey Road", "Midnight Echo", "Blue Moon", "Solar Drift", "Aurora Pulse", "Velvet Sky"}
	wordsB := []string{"Ночь Тишина", "Полярная Звезда", "Северный Ветер", "Тихий Океан"}
	for i := 0; i < nArtists; i++ {
		id := uuid.New()
		artistIDs[i] = id
		name := fmt.Sprintf("%s %d", wordsA[i%len(wordsA)], i/len(wordsA))
		if i%40 == 0 {
			name = fmt.Sprintf("%s %d", wordsB[i%len(wordsB)], i/len(wordsB))
		}
		artistRows[i] = []any{id, name, strings.ToLower(name), name, "", "", time.Now().UTC(), time.Now().UTC()}
	}
	if _, err := pool.CopyFrom(ctx, pgx.Identifier{"artists"},
		[]string{"id", "name", "name_normalized", "sort_name", "bio", "cover_path", "created_at", "updated_at"},
		pgx.CopyFromRows(artistRows)); err != nil {
		b.Fatal(err)
	}

	// Albums
	nAlbums := nTracks / 8
	albumIDs := make([]uuid.UUID, nAlbums)
	albumRows := make([][]any, nAlbums)
	albumWords := []string{"Midnight Blue", "Neon Horizon", "Crystal Echoes", "Deep Sea", "Stellar Wind", "Paper Moon"}
	for i := 0; i < nAlbums; i++ {
		id := uuid.New()
		albumIDs[i] = id
		title := fmt.Sprintf("%s Vol %d", albumWords[i%len(albumWords)], i/len(albumWords))
		aid := artistIDs[i%nArtists]
		albumRows[i] = []any{id, title, strings.ToLower(title), aid, 1990 + i%35, "Electronic", "", time.Now().UTC(), time.Now().UTC()}
	}
	if _, err := pool.CopyFrom(ctx, pgx.Identifier{"albums"},
		[]string{"id", "title", "title_normalized", "album_artist_id", "year", "genre", "cover_path", "created_at", "updated_at"},
		pgx.CopyFromRows(albumRows)); err != nil {
		b.Fatal(err)
	}

	// Tracks (batch CopyFrom in chunks of 10k for speed)
	trackIDs := make([]uuid.UUID, nTracks)
	taRows := make([][]any, 0, 1000)
	const chunk = 10000
	for base := 0; base < nTracks; base += chunk {
		end := base + chunk
		if end > nTracks {
			end = nTracks
		}
		tRows := make([][]any, 0, end-base)
		for i := base; i < end; i++ {
			id := uuid.New()
			trackIDs[i] = id
			albIdx := i % nAlbums
			title := fmt.Sprintf("%s %d", albumWords[albIdx%len(albumWords)], i)
			if i%7 == 0 {
				title = fmt.Sprintf("Midnight Blue %d", i)
			} else if i%31 == 0 {
				title = fmt.Sprintf("Ночь Тишина %d", i)
			} else if i%17 == 0 {
				title = fmt.Sprintf("Neon Blue %d", i)
			}
			albumTitle := fmt.Sprintf("%s Vol %d", albumWords[albIdx%len(albumWords)], albIdx/len(albumWords))
			artistName := fmt.Sprintf("%s %d", wordsA[(albIdx%nArtists)%len(wordsA)], (albIdx%nArtists)/len(wordsA))
			searchText := title + " " + albumTitle + " " + artistName
			now := time.Now().UTC().Add(-time.Duration(nTracks-i) * time.Second)
			ph := []byte(fmt.Sprintf("%064d", i))
			tRows = append(tRows, []any{
				id, rootID, fmt.Sprintf("/bench/track-%d.mp3", i), ph,
				title, strings.ToLower(title), albumIDs[albIdx], 1 + (i % 12), 1, 2000 + i%25, "Electronic",
				180000, 320, 44100, nil, 2, "mp3", "mp3", 5_000_000, now, "", false, nil, nil, "active", now, now, searchText,
			})
		}
		if _, err := pool.CopyFrom(ctx, pgx.Identifier{"tracks"},
			[]string{"id", "library_root_id", "path", "path_hash", "title", "title_normalized", "album_id",
				"track_number", "disc_number", "year", "genre", "duration_ms", "bitrate_kbps", "sample_rate_hz",
				"bit_depth", "channels", "codec", "format", "file_size", "mtime", "isrc", "has_embedded_cover",
				"replaygain_track_gain", "replaygain_album_gain", "scan_status", "added_at", "updated_at", "search_text"},
			pgx.CopyFromRows(tRows)); err != nil {
			b.Fatal(err)
		}
		for i := base; i < end; i++ {
			taRows = append(taRows, []any{trackIDs[i], artistIDs[(i%nAlbums)%nArtists], "main"})
			if len(taRows) >= 5000 {
				if _, err := pool.CopyFrom(ctx, pgx.Identifier{"track_artists"}, []string{"track_id", "artist_id", "role"}, pgx.CopyFromRows(taRows)); err != nil {
					b.Fatal(err)
				}
				taRows = taRows[:0]
			}
		}
	}
	if len(taRows) > 0 {
		if _, err := pool.CopyFrom(ctx, pgx.Identifier{"track_artists"}, []string{"track_id", "artist_id", "role"}, pgx.CopyFromRows(taRows)); err != nil {
			b.Fatal(err)
		}
	}

	mustExecB(b, pool, `ANALYZE tracks, albums, artists, track_artists`)
	b.Logf("seeded %d tracks in %s", nTracks, time.Since(start))

	rows, err := pool.Query(ctx, `SELECT id FROM tracks WHERE scan_status='active' ORDER BY title LIMIT 200`)
	if err != nil {
		b.Fatal(err)
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	return ids
}

func BenchmarkOptSearch(b *testing.B) {
	pool, tr := openOptBenchPool(b)
	seedOptBenchLibrary(b, pool, 100000)
	cs := catalog.New(pool)
	ctx := context.Background()
	queries := []string{"Midnight Blue", "Midnight", "Neon Blu", "Ночь Тишина", "Abbey", "!!!", "Silver Ocean"}
	for i, q := range queries {
		b.Run(fmt.Sprintf("q%02d_%s", i, q), func(b *testing.B) {
			b.ReportAllocs()
			tr.count.Store(0)
			b.ResetTimer()
			for j := 0; j < b.N; j++ {
				if _, err := cs.Search(ctx, q, 20); err != nil {
					b.Fatalf("Search(%q): %v", q, err)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(tr.count.Load())/float64(b.N), "queries/op")
		})
	}
}

func BenchmarkOptListTracksCursor(b *testing.B) {
	pool, tr := openOptBenchPool(b)
	seedOptBenchLibrary(b, pool, 100000)
	cs := catalog.New(pool)
	ctx := context.Background()
	for _, sortKey := range []string{"title", "added", "year"} {
		b.Run("first_"+sortKey, func(b *testing.B) {
			b.ReportAllocs()
			tr.count.Store(0)
			b.ResetTimer()
			for j := 0; j < b.N; j++ {
				p, err := cs.ListTracks(ctx, catalog.TrackFilter{Sort: sortKey, Order: "asc", Limit: 50})
				if err != nil || len(p.Items) == 0 {
					b.Fatalf("ListTracks: %v", err)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(tr.count.Load())/float64(b.N), "queries/op")
		})
		b.Run("deep_cursor_"+sortKey, func(b *testing.B) {
			p1, err := cs.ListTracks(ctx, catalog.TrackFilter{Sort: sortKey, Order: "asc", Limit: 50})
			if err != nil || p1.NextCursor == "" {
				b.Fatalf("first page: %v", err)
			}
			cur := p1.NextCursor
			b.ReportAllocs()
			tr.count.Store(0)
			b.ResetTimer()
			for j := 0; j < b.N; j++ {
				p, err := cs.ListTracks(ctx, catalog.TrackFilter{Sort: sortKey, Order: "asc", Limit: 50, Cursor: cur})
				if err != nil {
					b.Fatalf("ListTracks cursor: %v", err)
				}
				cur = p.NextCursor
			}
			b.StopTimer()
			b.ReportMetric(float64(tr.count.Load())/float64(b.N), "queries/op")
		})
	}
}

func BenchmarkOptImportM3U(b *testing.B) {
	pool, tr := openOptBenchPool(b)
	ids := seedOptBenchLibrary(b, pool, 100000)
	st := content.New(pool)
	ctx := context.Background()

	// Create benchmark owner & tracks list (200 active IDs + 2 missing UUIDs mixed in)
	var userID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users LIMIT 1`).Scan(&userID); err != nil {
		// Seed minimal user (Argon2 hash not needed for direct store import)
		hash := strings.Repeat("a", 64)
		if err := pool.QueryRow(ctx, `INSERT INTO users (id, username, password_hash, role, display_name) VALUES ($1, 'bench_user', $2, 'user', 'Bench') RETURNING id`, uuid.New(), hash).Scan(&userID); err != nil {
			b.Fatal(err)
		}
	}

	// ParseM3U also recognizes file paths? Check format — fallback: plain UUID lines work per ParseM3U UUID parser
	linesPlain := make([]string, len(ids)+2)
	for i, id := range ids {
		linesPlain[i] = id.String()
	}
	linesPlain[len(ids)] = uuid.New().String()
	linesPlain[len(ids)+1] = uuid.New().String()
	m3u := strings.Join(linesPlain, "\n")

	playlistID := uuid.New()
	mustExecB(b, pool, `INSERT INTO playlists (id, owner_id, name) VALUES ($1, $2, 'bench-m3u') ON CONFLICT (id) DO NOTHING`, playlistID, userID)

	b.ReportAllocs()
	tr.count.Store(0)
	b.ResetTimer()
	for j := 0; j < b.N; j++ {
		b.StopTimer()
		mustExecB(b, pool, `DELETE FROM playlist_tracks WHERE playlist_id=$1`, playlistID)
		b.StartTimer()
		added, err := st.ImportM3U(ctx, playlistID, userID, m3u)
		if err != nil || added != len(ids) {
			b.Fatalf("ImportM3U added=%d want %d err=%v", added, len(ids), err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(tr.count.Load())/float64(b.N), "queries/op")
}

// BenchmarkOptSearchSequentialRef runs the exact 3 store calls sequentially for A/B comparison.
func BenchmarkOptSearchSequentialRef(b *testing.B) {
	pool, tr := openOptBenchPool(b)
	seedOptBenchLibrary(b, pool, 100000)
	cs := catalog.New(pool)
	ctx := context.Background()
	queries := []string{"Midnight Blue", "Midnight", "Neon Blu", "Ночь Тишина", "Abbey", "!!!", "Silver Ocean"}
	for i, q := range queries {
		b.Run(fmt.Sprintf("q%02d_%s", i, q), func(b *testing.B) {
			b.ReportAllocs()
			tr.count.Store(0)
			b.ResetTimer()
			for j := 0; j < b.N; j++ {
				tr, err := cs.ListTracks(ctx, catalog.TrackFilter{Query: q, Limit: 20})
				if err != nil {
					b.Fatal(err)
				}
				al, err := cs.ListAlbums(ctx, 20, "", q)
				if err != nil {
					b.Fatal(err)
				}
				ar, err := cs.ListArtists(ctx, 20, "", q)
				if err != nil {
					b.Fatal(err)
				}
				_, _, _ = tr, al, ar
			}
			b.StopTimer()
			b.ReportMetric(float64(tr.count.Load())/float64(b.N), "queries/op")
		})
	}
}
