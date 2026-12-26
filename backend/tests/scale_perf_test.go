package tests

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/catalog"
	"github.com/musicbox/hlmb/backend/internal/db"
	"github.com/musicbox/hlmb/backend/internal/library"
)

// Opt-in large-scale profiling and correctness verification.
// Run with:
//   MUSICBOX_SCALE_TEST=1 MUSICBOX_SCALE_SCAN_TEST=1 \
//   MUSICBOX_TEST_DATABASE_URL='postgres://.../musicbox_backend_scale?sslmode=disable' \
//   go test -v ./tests -run TestScalePerf100k -timeout=15m

type scaleQueryStat struct {
	Name   string  `json:"name"`
	Count  int     `json:"count"`
	P50Ms  float64 `json:"p50_ms"`
	P95Ms  float64 `json:"p95_ms"`
	MeanMs float64 `json:"mean_ms"`
}

type scaleReport struct {
	SeededTracks       int               `json:"seeded_tracks"`
	SeededAlbums       int               `json:"seeded_albums"`
	SeededArtists      int               `json:"seeded_artists"`
	CopyFromDurationMs int64             `json:"copy_from_duration_ms"`
	FullTraversal      map[string]any    `json:"full_traversal"`
	Queries            []scaleQueryStat  `json:"queries"`
	ExplainPlans       map[string]string `json:"explain_plans"`
	RealScan           map[string]any    `json:"real_scan,omitempty"`
	GeneratedAt        string            `json:"generated_at"`
}

func pctile(sortedVals []float64, p float64) float64 {
	if len(sortedVals) == 0 {
		return 0
	}
	idx := int(math.Ceil(p/100*float64(len(sortedVals)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sortedVals) {
		idx = len(sortedVals) - 1
	}
	return sortedVals[idx]
}

func summarizeScale(name string, vals []time.Duration) scaleQueryStat {
	f := make([]float64, len(vals))
	var sum float64
	for i, d := range vals {
		f[i] = float64(d.Microseconds()) / 1000.0
		sum += f[i]
	}
	sort.Float64s(f)
	return scaleQueryStat{
		Name: name, Count: len(f),
		P50Ms:  math.Round(pctile(f, 50)*100) / 100,
		P95Ms:  math.Round(pctile(f, 95)*100) / 100,
		MeanMs: math.Round((sum/float64(maxInt(1, len(f))))*100) / 100,
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func writeScaleWAV(path string, freqHz float64, seconds int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	sampleRate := 22050
	n := sampleRate * seconds
	dataSize := n * 2
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	for i := 0; i < n; i++ {
		// Simple triangle-ish cheap waveform avoiding slow sin per sample if needed; use sine via math for speed anyway.
		v := int16(12000 * math.Sin(2*math.Pi*freqHz*float64(i)/float64(sampleRate)))
		binary.LittleEndian.PutUint16(buf[44+i*2:], uint16(v))
	}
	return os.WriteFile(path, buf, 0o644)
}

func TestScalePerf100k(t *testing.T) {
	if os.Getenv("MUSICBOX_SCALE_TEST") != "1" {
		t.Skip("set MUSICBOX_SCALE_TEST=1 to run 100k scale profiling")
	}
	databaseURL := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("MUSICBOX_TEST_DATABASE_URL required")
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	database, err := db.Connect(context.Background(), databaseURL, logger)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(logger); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool := database.Pool
	ctx := context.Background()

	_, err = pool.Exec(ctx, `TRUNCATE library_roots, tracks, albums, artists, track_artists, scan_runs, scan_errors RESTART IDENTITY CASCADE`)
	if err != nil {
		t.Fatalf("truncate scale DB (must be dedicated scale DB!): %v", err)
	}

	const (
		nTracks  = 100000
		nAlbums  = 10000
		nArtists = 2000
	)
	words := []string{"Midnight", "Neon", "Blue", "Summer", "Silent", "Golden", "Velvet", "Electric", "Northern", "Last", "First", "Crystal", "Solar", "Echo", "Wild", "Paper", "Silver", "Crimson", "Ocean", "Starlight"}
	artists := make([]string, nArtists)
	artistIDs := make([]uuid.UUID, nArtists)
	for i := 0; i < nArtists; i++ {
		artists[i] = fmt.Sprintf("%s %s Collective %d", words[i%len(words)], words[(i/len(words))%len(words)], i)
		artistIDs[i] = uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("scale-artist-%d", i)))
	}

	albumTitles := make([]string, nAlbums)
	albumIDs := make([]uuid.UUID, nAlbums)
	albumArtistIdx := make([]int, nAlbums)
	for i := 0; i < nAlbums; i++ {
		albumTitles[i] = fmt.Sprintf("%s %s", words[(i/7)%len(words)], words[(i*3)%len(words)])
		if i < 20 {
			albumTitles[i] = []string{"Abbey Road", "Kind of Blue", "Dark Side of the Moon", "OK Computer", "Random Access Memories"}[i%5] + fmt.Sprintf(" Vol %d", i)
		}
		albumIDs[i] = uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("scale-album-%d", i)))
		albumArtistIdx[i] = i % nArtists
	}
	genres := []string{"Rock", "Jazz", "Electronic", "Classical", "Pop", "Ambient", "Metal", "Folk"}
	base := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

	t0 := time.Now()
	rootID := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO library_roots (id, path, label) VALUES ($1, $2, 'scale')`, rootID, filepath.Join(os.TempDir(), "scale-root-does-not-exist")); err != nil {
		t.Fatal(err)
	}

	// CopyFrom is the fastest way to load 100k rows with generated tsvector excluded.
	artistRows := make([][]any, nArtists)
	for i := 0; i < nArtists; i++ {
		artistRows[i] = []any{artistIDs[i], artists[i], strings.ToLower(artists[i]), artists[i], base.Add(time.Duration(i) * time.Minute), base}
	}
	if _, err := pool.CopyFrom(ctx, pgx.Identifier{"artists"},
		[]string{"id", "name", "name_normalized", "sort_name", "created_at", "updated_at"}, pgx.CopyFromRows(artistRows)); err != nil {
		t.Fatalf("copy artists: %v", err)
	}
	albumRows := make([][]any, nAlbums)
	for i := 0; i < nAlbums; i++ {
		y := 1960 + (i % 66)
		albumRows[i] = []any{albumIDs[i], albumTitles[i], strings.ToLower(albumTitles[i]), artistIDs[albumArtistIdx[i]], y, genres[i%len(genres)], base.Add(time.Duration(i/4) * time.Second), base}
	}
	if _, err := pool.CopyFrom(ctx, pgx.Identifier{"albums"},
		[]string{"id", "title", "title_normalized", "album_artist_id", "year", "genre", "created_at", "updated_at"}, pgx.CopyFromRows(albumRows)); err != nil {
		t.Fatalf("copy albums: %v", err)
	}

	trackIDs := make([]uuid.UUID, nTracks)
	trackNames := make([]string, nTracks)
	for start := 0; start < nTracks; start += 10000 {
		end := start + 10000
		if end > nTracks {
			end = nTracks
		}
		tr := make([][]any, 0, end-start)
		links := make([][]any, 0, (end-start)*2)
		for i := start; i < end; i++ {
			alIdx := (i / 10) % nAlbums
			arIdx := albumArtistIdx[alIdx]
			tid := uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("scale-track-%d", i)))
			trackIDs[i] = tid
			title := fmt.Sprintf("%s %s %d", words[i%len(words)], words[(i*7)%len(words)], i%2500)
			if i%100 == 0 {
				title = fmt.Sprintf("Ночь Тишина %d", i)
			}
			trackNames[i] = title
			rel := fmt.Sprintf("music/a%d/al%d/t%05d.mp3", arIdx, alIdx, i)
			h := sha256HexBytes(rel)
			y := 1960 + ((i / 10) % 66)
			trackNum := (i % 12) + 1
			// Deliberate added_at ties (groups of 10 share a timestamp) to stress (added_at,id) cursor tie-break.
			added := base.Add(time.Duration(i/10) * time.Second)
			rg := -3.5
			st := title + " " + albumTitles[alIdx] + " " + artists[arIdx]
			tr = append(tr, []any{
				tid, rootID, rel, h, title, strings.ToLower(title), albumIDs[alIdx], trackNum, 1, y, genres[i%len(genres)],
				180000, 192, "mp3", "mp3", int64(4_000_000 + i), base, "active", added, base, st, rg, -5.0,
			})
			links = append(links, []any{tid, artistIDs[arIdx], "main"}, []any{tid, artistIDs[arIdx], "album_artist"})
		}
		if _, err := pool.CopyFrom(ctx, pgx.Identifier{"tracks"},
			[]string{"id", "library_root_id", "path", "path_hash", "title", "title_normalized", "album_id",
				"track_number", "disc_number", "year", "genre", "duration_ms", "bitrate_kbps", "codec", "format",
				"file_size", "mtime", "scan_status", "added_at", "updated_at", "search_text",
				"replaygain_track_gain", "replaygain_album_gain"}, pgx.CopyFromRows(tr)); err != nil {
			t.Fatalf("copy tracks batch %d: %v", start, err)
		}
		if _, err := pool.CopyFrom(ctx, pgx.Identifier{"track_artists"},
			[]string{"track_id", "artist_id", "role"}, pgx.CopyFromRows(links)); err != nil {
			t.Fatalf("copy track_artists batch %d: %v", start, err)
		}
	}
	copyDur := time.Since(t0)
	if _, err := pool.Exec(ctx, `ANALYZE`); err != nil {
		t.Fatalf("analyze: %v", err)
	}

	rep := scaleReport{
		SeededTracks: nTracks, SeededAlbums: nAlbums, SeededArtists: nArtists,
		CopyFromDurationMs: copyDur.Milliseconds(),
		FullTraversal:      map[string]any{}, ExplainPlans: map[string]string{},
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
	}
	t.Logf("Seeded %d tracks / %d albums / %d artists via CopyFrom in %s", nTracks, nAlbums, nArtists, copyDur)

	cs := catalog.New(pool)

	// Full pagination walk helper for tracks across sorts, checking 0 duplicates and exact count.
	trackWalk := func(label string, f catalog.TrackFilter) scaleQueryStat {
		seen := make(map[uuid.UUID]struct{}, nTracks)
		var vals []time.Duration
		cursor := ""
		for {
			f.Cursor = cursor
			s := time.Now()
			page, err := cs.ListTracks(ctx, f)
			vals = append(vals, time.Since(s))
			if err != nil {
				t.Fatalf("ListTracks %s cursor: %v", label, err)
			}
			for _, it := range page.Items {
				if _, dup := seen[it.ID]; dup {
					t.Fatalf("DUPLICATE track %s on %s pagination (seen %d so far)", it.ID, label, len(seen))
				}
				seen[it.ID] = struct{}{}
			}
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
			if len(seen) > nTracks {
				t.Fatalf("pagination loop exceeded total tracks for %s", label)
			}
		}
		if len(seen) != nTracks {
			t.Fatalf("track walk %s visited %d unique tracks, want %d", label, len(seen), nTracks)
		}
		rep.FullTraversal[label] = map[string]any{"unique": len(seen), "pages": (nTracks + f.Limit - 1) / f.Limit}
		return summarizeScale(label, vals)
	}

	rep.Queries = append(rep.Queries,
		trackWalk("tracks_all_pages_added_desc_limit200", catalog.TrackFilter{Sort: "added", Order: "desc", Limit: 200}),
		trackWalk("tracks_all_pages_title_asc_limit200", catalog.TrackFilter{Sort: "title", Order: "asc", Limit: 200}),
		trackWalk("tracks_all_pages_year_desc_limit200", catalog.TrackFilter{Sort: "year", Order: "desc", Limit: 200}),
	)

	// First 50 pages latency (hot pages typical UI access) across all sort/order combos.
	for _, so := range [][2]string{{"added", "desc"}, {"added", "asc"}, {"title", "asc"}, {"title", "desc"}, {"year", "desc"}, {"year", "asc"}} {
		var vals []time.Duration
		cursor := ""
		for p := 0; p < 50; p++ {
			s := time.Now()
			page, err := cs.ListTracks(ctx, catalog.TrackFilter{Sort: so[0], Order: so[1], Limit: 50, Cursor: cursor})
			vals = append(vals, time.Since(s))
			if err != nil {
				t.Fatal(err)
			}
			if page.NextCursor == "" && p < 49 {
				t.Fatalf("unexpected end of pages at %d for %v", p, so)
			}
			cursor = page.NextCursor
		}
		rep.Queries = append(rep.Queries, summarizeScale(fmt.Sprintf("page50_limit50_%s_%s", so[0], so[1]), vals))
	}

	// Album & artist full cursor traversal (regression test for cursor created_at bug at scale).
	for _, kind := range []string{"albums", "artists"} {
		seen := map[uuid.UUID]bool{}
		want := nAlbums
		if kind == "artists" {
			want = nArtists
		}
		s := time.Now()
		cursor := ""
		for {
			var n int
			if kind == "albums" {
				p, err := cs.ListAlbums(ctx, 200, cursor, "")
				if err != nil {
					t.Fatal(err)
				}
				for _, a := range p.Items {
					if seen[a.ID] {
						t.Fatalf("duplicate album %s", a.ID)
					}
					seen[a.ID] = true
				}
				n = len(p.Items)
				cursor = p.NextCursor
			} else {
				p, err := cs.ListArtists(ctx, 200, cursor, "")
				if err != nil {
					t.Fatal(err)
				}
				for _, a := range p.Items {
					if seen[a.ID] {
						t.Fatalf("duplicate artist %s", a.ID)
					}
					seen[a.ID] = true
				}
				n = len(p.Items)
				cursor = p.NextCursor
			}
			if cursor == "" {
				break
			}
			if n == 0 {
				t.Fatalf("empty page with non-empty cursor on %s", kind)
			}
		}
		if len(seen) != want {
			t.Fatalf("%s traversal got %d unique, want %d", kind, len(seen), want)
		}
		rep.FullTraversal[kind+"_all_pages_limit200"] = map[string]any{"unique": len(seen), "wall_ms": time.Since(s).Milliseconds()}
	}

	// Search latency & correctness (including Cyrillic & punctuation-only safety).
	for _, q := range []string{"Midnight", "Neon Blue", "Neon Blu", "Ночь Тишина", "Abbey", "!!!", "& | : ( )", "Silver Ocean"} {
		var vals []time.Duration
		for i := 0; i < 30; i++ {
			s := time.Now()
			res, err := cs.Search(ctx, q, 20)
			vals = append(vals, time.Since(s))
			if err != nil {
				t.Fatalf("Search(%q): %v", q, err)
			}
			if q == "Midnight" && i == 0 && len(res.Tracks) == 0 {
				t.Fatalf("expected Midnight search hits, got 0")
			}
			if q == "Ночь Тишина" && len(res.Tracks) == 0 {
				t.Fatalf("expected Cyrillic search hits, got 0")
			}
		}
		rep.Queries = append(rep.Queries, summarizeScale("search_"+q, vals))
	}
	// Filtered search + cursor with non-$1 query parameter positions (AlbumID & Genre set).
	{
		p1, err := cs.ListTracks(ctx, catalog.TrackFilter{AlbumID: &albumIDs[0], Genre: genres[0], Query: "Midnight", Limit: 5, Sort: "title", Order: "asc"})
		if err != nil {
			t.Fatalf("filtered search page1 (param index check): %v", err)
		}
		_ = p1
	}

	// EXPLAIN (ANALYZE, BUFFERS) on representative production-shaped queries.
	explain := func(label, sql string, args ...any) {
		rows, err := pool.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT) "+sql, args...)
		if err != nil {
			t.Fatalf("explain %s: %v", label, err)
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var l string
			_ = rows.Scan(&l)
			lines = append(lines, l)
		}
		rep.ExplainPlans[label] = strings.Join(lines, "\n")
	}
	explain("list_tracks_added_cursor", `
		SELECT id FROM tracks WHERE scan_status='active' AND (added_at, id) < ($1::timestamptz, $2::uuid)
		ORDER BY added_at DESC, id DESC LIMIT 51`, base, trackIDs[0])
	explain("list_tracks_title_cursor", `
		SELECT id FROM tracks WHERE scan_status='active' AND (title_normalized, id) > ($1::text, $2::uuid)
		ORDER BY title_normalized ASC, id ASC LIMIT 51`, "midnight", trackIDs[0])
	explain("genre_lower_cursor", `
		SELECT id FROM tracks WHERE scan_status='active' AND lower(genre) = lower($1)
		ORDER BY added_at DESC, id DESC LIMIT 51`, "jazz")
	explain("fts_search", `SELECT id FROM tracks WHERE search_vector @@ websearch_to_tsquery('simple', $1) LIMIT 50`, "Midnight")
	explain("trgm_search", `SELECT id FROM tracks WHERE title_normalized % lower($1) LIMIT 50`, "Midnight")

	// Real-file scanner end-to-end profiling (N files through ffmpeg ffprobe + batch DB writer).
	if os.Getenv("MUSICBOX_SCALE_SCAN_TEST") == "1" {
		const nFiles = 2000
		musicDir := filepath.Join(os.TempDir(), fmt.Sprintf("musicbox-scale-scan-%d", os.Getpid()))
		_ = os.RemoveAll(musicDir)
		defer os.RemoveAll(musicDir)
		sGen := time.Now()
		for i := 0; i < nFiles; i++ {
			dir := filepath.Join(musicDir, fmt.Sprintf("Artist%03d", i%200), fmt.Sprintf("Album%03d", i%500))
			fname := filepath.Join(dir, fmt.Sprintf("%02d Track %04d.wav", (i%12)+1, i))
			if err := writeScaleWAV(fname, 220.0+float64(i%440), 1); err != nil {
				t.Fatalf("write wav %d: %v", i, err)
			}
		}
		rep.RealScan = map[string]any{"files": nFiles, "fixture_write_ms": time.Since(sGen).Milliseconds()}

		scRoot := library.Root{ID: uuid.New(), Path: musicDir, IsEnabled: true}
		_, err := pool.Exec(ctx, `INSERT INTO library_roots (id, path, label) VALUES ($1,$2,'scan-scale')`, scRoot.ID, musicDir)
		if err != nil {
			t.Fatalf("insert scan root: %v", err)
		}
		scStore := library.NewStore(pool)
		coversBase := filepath.Join(os.TempDir(), fmt.Sprintf("musicbox-scale-covers-%d", os.Getpid()))
		covers, err := library.NewCoverCache(coversBase)
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(coversBase)

		runScan := func(workers, batch int, label string) {
			sc := library.NewScanner(scStore, covers, logger, workers, batch)
			s := time.Now()
			sum, err := sc.Scan(ctx, []library.Root{scRoot})
			d := time.Since(s)
			if err != nil {
				t.Fatalf("%s scan failed: %v", label, err)
			}
			tps := float64(nFiles) / d.Seconds()
			rep.RealScan[label] = map[string]any{
				"wall_ms": d.Milliseconds(), "tracks_per_sec": math.Round(tps*10) / 10,
				"added": sum.Run.TracksAdded, "updated": sum.Run.TracksUpdated, "errors": sum.Run.ErrorsCount, "removed": sum.Run.TracksRemoved,
			}
			t.Logf("%s: %s (%.1f tracks/s) added=%d updated=%d errors=%d removed=%d", label, d, tps, sum.Run.TracksAdded, sum.Run.TracksUpdated, sum.Run.ErrorsCount, sum.Run.TracksRemoved)
		}
		runScan(4, 64, "cold_scan_workers4_batch64")
		runScan(4, 64, "incremental_unchanged_workers4_batch64")

		// Touch 5% of files to force re-extraction + batch update (only that subset).
		for i := 0; i < nFiles; i += 20 {
			p := filepath.Join(musicDir, fmt.Sprintf("Artist%03d", i%200), fmt.Sprintf("Album%03d", i%500), fmt.Sprintf("%02d Track %04d.wav", (i%12)+1, i))
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			_ = os.Chtimes(p, time.Now(), fi.ModTime().Add(10*time.Second))
		}
		sc := library.NewScanner(scStore, covers, logger, 4, 64)
		s5 := time.Now()
		sum5, err := sc.Scan(ctx, []library.Root{scRoot})
		if err != nil {
			t.Fatal(err)
		}
		rep.RealScan["partial_5pct_rescan"] = map[string]any{
			"wall_ms": time.Since(s5).Milliseconds(), "added": sum5.Run.TracksAdded, "updated": sum5.Run.TracksUpdated,
		}
	}

	out := os.Getenv("MUSICBOX_SCALE_OUT")
	if out == "" {
		out = "/tmp/opencode/scale-results.json"
	}
	b, _ := json.MarshalIndent(rep, "", "  ")
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatalf("write report: %v", err)
	}
	t.Logf("Scale report written to %s", out)
}

func BenchmarkScaleListTracksCursor(b *testing.B) {
	if os.Getenv("MUSICBOX_SCALE_TEST") != "1" {
		b.Skip("set MUSICBOX_SCALE_TEST=1 to run scale benchmarks")
	}
	url := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if url == "" {
		b.Fatal("MUSICBOX_TEST_DATABASE_URL required")
	}
	pool, err := pgxpool.New(b.Context(), url)
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Close()
	cs := catalog.New(pool)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		page, err := cs.ListTracks(b.Context(), catalog.TrackFilter{Sort: "title", Order: "asc", Limit: 50})
		if err != nil {
			b.Fatal(err)
		}
		if len(page.Items) == 0 {
			b.Fatal("empty catalog — run TestScalePerf100k first")
		}
	}
}

func BenchmarkScaleSearch(b *testing.B) {
	if os.Getenv("MUSICBOX_SCALE_TEST") != "1" {
		b.Skip("set MUSICBOX_SCALE_TEST=1 to run scale benchmarks")
	}
	url := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if url == "" {
		b.Fatal("MUSICBOX_TEST_DATABASE_URL required")
	}
	pool, err := pgxpool.New(b.Context(), url)
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Close()
	cs := catalog.New(pool)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := cs.Search(b.Context(), "Midnight Blue", 20); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkScaleSearchQueries(b *testing.B) {
	if os.Getenv("MUSICBOX_SCALE_TEST") != "1" {
		b.Skip("set MUSICBOX_SCALE_TEST=1 to run scale benchmarks")
	}
	url := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if url == "" {
		b.Fatal("MUSICBOX_TEST_DATABASE_URL required")
	}
	pool, err := pgxpool.New(b.Context(), url)
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Close()
	cs := catalog.New(pool)
	queries := []string{"Midnight", "Neon Blue", "Neon Blu", "Ночь Тишина", "Abbey", "!!!", "& | : ( )", "Silver Ocean", "Midnigt"}
	for i, q := range queries {
		b.Run(fmt.Sprintf("q%02d", i), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for j := 0; j < b.N; j++ {
				if _, err := cs.Search(b.Context(), q, 20); err != nil {
					b.Fatalf("Search(%q): %v", q, err)
				}
			}
		})
	}
}

func BenchmarkScaleSearchBreakdown(b *testing.B) {
	if os.Getenv("MUSICBOX_SCALE_TEST") != "1" {
		b.Skip("set MUSICBOX_SCALE_TEST=1 to run scale benchmarks")
	}
	url := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if url == "" {
		b.Fatal("MUSICBOX_TEST_DATABASE_URL required")
	}
	pool, err := pgxpool.New(b.Context(), url)
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Close()
	cs := catalog.New(pool)
	for i, q := range []string{"Midnight", "Abbey", "Midnigt", "!!!"} {
		b.Run(fmt.Sprintf("tracks_q%02d", i), func(b *testing.B) {
			for j := 0; j < b.N; j++ {
				if _, err := cs.ListTracks(b.Context(), catalog.TrackFilter{Query: q, Limit: 20}); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("albums_q%02d", i), func(b *testing.B) {
			for j := 0; j < b.N; j++ {
				if _, err := cs.ListAlbums(b.Context(), 20, "", q); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("artists_q%02d", i), func(b *testing.B) {
			for j := 0; j < b.N; j++ {
				if _, err := cs.ListArtists(b.Context(), 20, "", q); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestScaleSearchStepsDiag(t *testing.T) {
	if os.Getenv("MUSICBOX_SCALE_TEST") != "1" {
		t.Skip("set MUSICBOX_SCALE_TEST=1 for scale search diagnostics")
	}
	url := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	cs := catalog.New(pool)
	ctx := context.Background()
	for _, q := range []string{"Midnight", "Abbey", "!!!", "Midnigt"} {
		for round := 0; round < 4; round++ {
			s1 := time.Now()
			tr, err1 := cs.ListTracks(ctx, catalog.TrackFilter{Query: q, Limit: 20})
			d1 := time.Since(s1)
			s2 := time.Now()
			al, err2 := cs.ListAlbums(ctx, 20, "", q)
			d2 := time.Since(s2)
			s3 := time.Now()
			ar, err3 := cs.ListArtists(ctx, 20, "", q)
			d3 := time.Since(s3)
			if err1 != nil || err2 != nil || err3 != nil {
				t.Fatalf("errors: %v %v %v", err1, err2, err3)
			}
			t.Logf("q=%-10q round=%d tracks=%.2fms(n=%d) albums=%.2fms(n=%d) artists=%.2fms(n=%d)",
				q, round, float64(d1.Microseconds())/1000, len(tr.Items),
				float64(d2.Microseconds())/1000, len(al.Items),
				float64(d3.Microseconds())/1000, len(ar.Items))
		}
	}
}
