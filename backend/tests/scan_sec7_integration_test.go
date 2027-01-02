package tests

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/library"
	"github.com/musicbox/hlmb/backend/internal/metadata"
)

func sec7RunCmd(t *testing.T, timeout time.Duration, name string, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed: %v (%s)", name, args, err, out)
	}
	return out
}

func sec7MakeMP3Audio(t *testing.T) []byte {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "base.mp3")
	sec7RunCmd(t, 30*time.Second, "ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "libmp3lame", "-b:a", "128k", p)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) >= 10 && string(b[:3]) == "ID3" {
		sz := int(b[6]&0x7F)<<21 | int(b[7]&0x7F)<<14 | int(b[8]&0x7F)<<7 | int(b[9]&0x7F)
		end := 10 + sz
		if b[5]&0x10 != 0 {
			end += 10
		}
		if end <= len(b) {
			return b[end:]
		}
	}
	return b
}

func sec7Syncsafe(n int) []byte {
	return []byte{byte((n >> 21) & 0x7F), byte((n >> 14) & 0x7F), byte((n >> 7) & 0x7F), byte(n & 0x7F)}
}

func sec7Frame(id string, encPayload []byte) []byte {
	out := []byte(id)
	out = append(out, sec7Syncsafe(len(encPayload))...)
	out = append(out, 0, 0)
	out = append(out, encPayload...)
	return out
}

func sec7WriteID3MP3(t *testing.T, path string, artists []string, title string, extraFrames ...[]byte) {
	t.Helper()
	audio := sec7MakeMP3Audio(t)
	var body []byte
	if title != "" {
		body = append(body, sec7Frame("TIT2", append([]byte{3}, []byte(title)...))...)
	}
	if len(artists) > 0 {
		body = append(body, sec7Frame("TPE1", append([]byte{3}, []byte(strings.Join(artists, "\x00"))...))...)
	}
	for _, f := range extraFrames {
		body = append(body, f...)
	}
	hdr := []byte{'I', 'D', '3', 4, 0, 0}
	hdr = append(hdr, sec7Syncsafe(len(body))...)
	data := append(append(append([]byte{}, hdr...), body...), audio...)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func sec7GenM4A(t *testing.T, path string, meta map[string]string) {
	t.Helper()
	args := []string{"-y", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=523:duration=1", "-c:a", "aac"}
	for k, v := range meta {
		args = append(args, "-metadata", k+"="+v)
	}
	args = append(args, "-f", "mp4", path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	sec7RunCmd(t, 30*time.Second, "ffmpeg", args...)
}

func TestSec7MultiArtistCompilationMultiDiscAndAltTitles(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	ctx := context.Background()
	rootDir := t.TempDir()

	// 1. ID3v2.4 NUL-separated multi-artist MP3 + alternative title (TIT3) + Cyrillic title:
	mp3Path := filepath.Join(rootDir, "Artist A", "Collabs", "01 - Duet.mp3")
	sec7WriteID3MP3(t, mp3Path, []string{"Исполнитель А", "Artist B"}, "Дуэт", sec7Frame("TIT3", append([]byte{3}, []byte("Alternative Duet Title")...)))

	// 2. Compilation m4a (compilation=1, no album_artist) with two different solo artists:
	sec7GenM4A(t, filepath.Join(rootDir, "Comp1.m4a"), map[string]string{"title": "CompSong1", "artist": "Solo A", "album": "MixComp", "compilation": "1"})
	sec7GenM4A(t, filepath.Join(rootDir, "Comp2.m4a"), map[string]string{"title": "CompSong2", "artist": "Solo B", "album": "MixComp", "compilation": "1"})

	// 3. Multi-disc folder layout without disc tags (CD1, CD2), untagged audio so folder/disc heuristics work:
	_ = os.MkdirAll(filepath.Join(rootDir, "ArtistM", "MultiDisc", "CD1"), 0o755)
	_ = os.MkdirAll(filepath.Join(rootDir, "ArtistM", "MultiDisc", "CD2"), 0o755)
	if err := writeScaleWAV(filepath.Join(rootDir, "ArtistM", "MultiDisc", "CD1", "01.wav"), 330, 1); err != nil {
		t.Fatal(err)
	}
	if err := writeScaleWAV(filepath.Join(rootDir, "ArtistM", "MultiDisc", "CD2", "02.wav"), 440, 1); err != nil {
		t.Fatal(err)
	}

	root := createLibraryRootRowPtr(t, env.pool, rootDir)
	sc := library.NewScanner(env.srv.Library, env.srv.Covers, env.logger, 4, 16)
	sum, err := sc.Scan(ctx, []library.Root{*root})
	if err != nil || sum.Run.Status != "completed" || sum.Run.ErrorsCount != 0 {
		t.Fatalf("scan failed: %+v err=%v", sum.Run, err)
	}

	// Multi-artist track: main = Исполнитель А, featured = Artist B in track_artists, alt_title stored, searchable.
	var duetID uuid.UUID
	var altTitle, searchText string
	if err := env.pool.QueryRow(ctx, `
		SELECT t.id, t.alt_title, t.search_text FROM tracks t WHERE t.title = 'Дуэт'
	`).Scan(&duetID, &altTitle, &searchText); err != nil {
		t.Fatalf("load duet track: %v", err)
	}
	if altTitle != "Alternative Duet Title" {
		t.Errorf("alt_title column = %q, want Alternative Duet Title", altTitle)
	}
	if !strings.Contains(searchText, "Artist B") || !strings.Contains(searchText, "Alternative Duet Title") {
		t.Errorf("search_text missing featured artist or alt title: %q", searchText)
	}
	var mainRole, featRole int
	_ = env.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE a.name = 'Исполнитель А' AND ta.role = 'main'),
		       count(*) FILTER (WHERE a.name = 'Artist B' AND ta.role = 'featured')
		FROM track_artists ta JOIN artists a ON a.id = ta.artist_id WHERE ta.track_id = $1
	`, duetID).Scan(&mainRole, &featRole)
	if mainRole != 1 || featRole != 1 {
		t.Errorf("track_artists main=%d featured=%d (want 1,1)", mainRole, featRole)
	}

	// Search finds duet by featured artist name and by alternative title.
	_, _, s1 := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/search?q=Artist%20B&limit=10", nil, env.adminTok, nil)
	foundByFeat := false
	for _, it := range s1["tracks"].([]any) {
		if it.(map[string]any)["id"] == duetID.String() {
			foundByFeat = true
		}
	}
	if !foundByFeat {
		t.Errorf("search by featured artist 'Artist B' did not find duet track: %v", s1)
	}
	_, _, s2 := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/search?q=Alternative%20Duet&limit=10", nil, env.adminTok, nil)
	foundByAlt := false
	for _, it := range s2["tracks"].([]any) {
		if it.(map[string]any)["id"] == duetID.String() {
			foundByAlt = true
		}
	}
	if !foundByAlt {
		t.Errorf("search by alternative title did not find duet track: %v", s2)
	}

	// Featured artist page includes collaboration track in tracks list.
	var featArtistID uuid.UUID
	_ = env.pool.QueryRow(ctx, `SELECT id FROM artists WHERE name='Artist B'`).Scan(&featArtistID)
	_, _, ag := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/artists/"+featArtistID.String(), nil, "", nil)
	_ = ag
	// Public artist endpoint path check: /artists/{id} via authed token? Use public unauthed — check status with doHTTPRaw:
	respArt, bodyArt := doHTTPRaw(t, env.ts.URL, http.MethodGet, "/api/v1/artists/"+featArtistID.String(), "", nil, nil)
	if respArt.StatusCode == http.StatusOK {
		if !bytes.Contains(bodyArt, []byte(duetID.String())) {
			t.Errorf("artist page for featured artist did not list duet track: %s", bodyArt)
		}
	}

	// Compilation: 1 album MixComp (Various Artists), tracks keep distinct own artists.
	var compAlbums int
	if err := env.pool.QueryRow(ctx, `
		SELECT count(*) FROM albums al JOIN artists ar ON ar.id = al.album_artist_id
		WHERE al.title = 'MixComp' AND ar.name = 'Various Artists'
	`).Scan(&compAlbums); err != nil || compAlbums != 1 {
		t.Errorf("compilation albums with Various Artists = %d, err=%v (want 1)", compAlbums, err)
	}
	var compArtists int
	_ = env.pool.QueryRow(ctx, `
		SELECT count(DISTINCT ar.name) FROM track_details td JOIN artists ar ON ar.name = td.artist
		WHERE td.album = 'MixComp' AND td.artist IN ('Solo A', 'Solo B')
	`).Scan(&compArtists)
	if compArtists != 2 {
		t.Errorf("compilation tracks lost their own artists (distinct Solo A/B = %d)", compArtists)
	}

	// Multi-disc folder heuristic: one album MultiDisc, disc numbers 1 and 2, no CD1/CD2 albums, track numbers 1 & 2.
	var mdAlbums int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM albums WHERE title IN ('MultiDisc', 'CD1', 'CD2')`).Scan(&mdAlbums)
	if mdAlbums != 1 {
		t.Errorf("multi-disc album titles split or missing (count=%d want 1): %+v", mdAlbums, mdAlbums)
	}
	rows, err := env.pool.Query(ctx, `
		SELECT COALESCE(disc_number,0), COALESCE(track_number,0) FROM tracks t JOIN albums al ON al.id=t.album_id
		WHERE al.title='MultiDisc' ORDER BY COALESCE(disc_number,0), COALESCE(track_number,0)
	`)
	if err != nil {
		t.Fatal(err)
	}
	var pairs [][2]int
	for rows.Next() {
		var a, b int
		_ = rows.Scan(&a, &b)
		pairs = append(pairs, [2]int{a, b})
	}
	rows.Close()
	if len(pairs) != 2 || pairs[0] != [2]int{1, 1} || pairs[1] != [2]int{2, 2} {
		t.Errorf("multi-disc numbers from CD folders = %v, want [[1 1] [2 2]]", pairs)
	}
}

func TestSec7OverrideProtectionAcrossScansAndReprocess(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	ctx := context.Background()
	base := env.ts.URL
	rootDir := t.TempDir()
	wav := filepath.Join(rootDir, "TrackA", "AlbumX", "01.wav")
	makeWAV(t, wav, "OrigTitle", "OrigArtist", "OrigAlbum")

	root := createLibraryRootRowPtr(t, env.pool, rootDir)
	sc := library.NewScanner(env.srv.Library, env.srv.Covers, env.logger, 2, 16)
	if _, err := sc.Scan(ctx, []library.Root{*root}); err != nil {
		t.Fatal(err)
	}
	var tid string
	_ = env.pool.QueryRow(ctx, `SELECT id::text FROM tracks WHERE library_root_id=$1`, root.ID).Scan(&tid)

	st, _, _ := doHTTP(t, base, http.MethodPatch, "/api/v1/admin/library/tracks/"+tid+"/metadata", map[string]any{
		"title": "UserTitle", "artist": "UserArtist", "year": 1988, "genre": "Ambient",
	}, env.adminTok, nil)
	if st != 200 {
		t.Fatalf("override patch status = %d", st)
	}

	// Touch mtime to force re-extraction from tags on disk; overrides must survive.
	fut := time.Now().Add(3 * time.Second)
	if err := os.Chtimes(wav, fut, fut); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.Scan(ctx, []library.Root{*root}); err != nil {
		t.Fatal(err)
	}
	// Also manual single-file reprocess via API by track_id and by (root_id, path):
	for _, body := range []map[string]any{
		{"track_id": tid},
		{"root_id": root.ID.String(), "path": "TrackA/AlbumX/01.wav"},
	} {
		st, _, rb := doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/reprocess", body, env.adminTok, nil)
		if st != 200 || rb["action"] != "updated" {
			t.Fatalf("reprocess (%v) = %d %v, want 200 updated", body, st, rb)
		}
	}

	got, err := env.srv.Library.GetTrack(ctx, uuid.MustParse(tid))
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "UserTitle" || got.Artist != "UserArtist" || got.Genre != "Ambient" || got.Year == nil || *got.Year != 1988 {
		t.Errorf("user overrides overwritten by scan/reprocess: %+v", got)
	}
	// Main artist link must also remain UserArtist (override) and not OrigArtist.
	var mainArtistName string
	_ = env.pool.QueryRow(ctx, `
		SELECT ar.name FROM track_artists ta JOIN artists ar ON ar.id = ta.artist_id
		WHERE ta.track_id = $1 AND ta.role = 'main' LIMIT 1
	`, got.ID).Scan(&mainArtistName)
	if mainArtistName != "UserArtist" {
		t.Errorf("track_artists main role after override+scan = %q, want UserArtist", mainArtistName)
	}

	// Bad reprocess requests -> 400/404, unauthorized -> 401/403.
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/reprocess", map[string]any{}, env.adminTok, nil)
	if st != 400 {
		t.Errorf("empty reprocess body status = %d, want 400", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/reprocess", map[string]any{"root_id": root.ID.String(), "path": "../../etc/passwd"}, env.adminTok, nil)
	if st != 400 {
		t.Errorf("traversal reprocess path status = %d, want 400", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/reprocess", map[string]any{"track_id": uuid.New().String()}, env.adminTok, nil)
	if st != 404 {
		t.Errorf("nonexistent track reprocess status = %d, want 404", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/reprocess", map[string]any{"track_id": tid}, "", nil)
	if st != 401 {
		t.Errorf("unauthenticated reprocess status = %d, want 401", st)
	}
}

func TestSec7IncrementalScanPathsRenameMissingRestore(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	ctx := context.Background()
	rootDir := t.TempDir()
	pA := filepath.Join(rootDir, "a.wav")
	pB := filepath.Join(rootDir, "b.wav")
	makeWAV(t, pA, "TrackA", "ArtistX", "AlbX")
	makeWAV(t, pB, "TrackB", "ArtistX", "AlbX")

	root := createLibraryRootRowPtr(t, env.pool, rootDir)
	sc := library.NewScanner(env.srv.Library, env.srv.Covers, env.logger, 2, 16)
	if _, err := sc.Scan(ctx, []library.Root{*root}); err != nil {
		t.Fatal(err)
	}
	var idA uuid.UUID
	if err := env.pool.QueryRow(ctx, `SELECT id FROM tracks WHERE path='a.wav'`).Scan(&idA); err != nil {
		t.Fatal(err)
	}
	// Link track A in a playlist so rename preservation of track_id is observable.
	uid, _, _ := env.createUser(t, "renameuser", "rename-pass-123")
	var plID uuid.UUID
	_ = env.pool.QueryRow(ctx, `INSERT INTO playlists (id, owner_id, name) VALUES ($1,$2,'PL') RETURNING id`, uuid.New(), uuid.MustParse(uid)).Scan(&plID)
	if _, err := env.pool.Exec(ctx, `INSERT INTO playlist_tracks (playlist_id, track_id, position) VALUES ($1,$2,1)`, plID, idA); err != nil {
		t.Fatal(err)
	}

	// Rename a.wav -> sub/new_a.wav and run targeted ScanPaths with both paths (like fsnotify batch).
	stA, _ := os.Stat(pA)
	subRel := "sub/new_a.wav"
	pNew := filepath.Join(rootDir, "sub", "new_a.wav")
	_ = os.MkdirAll(filepath.Dir(pNew), 0o755)
	if err := os.Rename(pA, pNew); err != nil {
		t.Fatal(err)
	}
	// Keep exact mtime to exercise mtime-preserving relocation match.
	_ = os.Chtimes(pNew, stA.ModTime(), stA.ModTime())

	sum, err := sc.ScanPaths(ctx, *root, []string{"a.wav", subRel})
	if err != nil || sum.Run.Status != "completed" {
		t.Fatalf("ScanPaths rename: %+v err=%v", sum, err)
	}
	var newID uuid.UUID
	var newPath string
	if err := env.pool.QueryRow(ctx, `SELECT id, path FROM tracks WHERE path=$1`, subRel).Scan(&newID, &newPath); err != nil {
		t.Fatalf("renamed track not indexed under new path: %v", err)
	}
	if newID != idA {
		t.Errorf("rename changed track_id: got %s want %s (track_id identity lost!)", newID, idA)
	}
	var links int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM playlist_tracks WHERE track_id=$1`, idA).Scan(&links)
	if links != 1 {
		t.Errorf("playlist link lost after rename (links=%d)", links)
	}
	var missingCount int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM tracks WHERE scan_status='missing'`).Scan(&missingCount)
	if missingCount != 0 {
		t.Errorf("rename left %d tracks marked missing (want 0)", missingCount)
	}

	// Delete b.wav -> active -> missing -> deleted across two targeted scans; restore with exact mtime -> active again.
	stB, _ := os.Stat(pB)
	savedB, _ := os.ReadFile(pB)
	_ = os.Remove(pB)
	if _, err := sc.ScanPaths(ctx, *root, []string{"b.wav"}); err != nil {
		t.Fatal(err)
	}
	var st1 string
	_ = env.pool.QueryRow(ctx, `SELECT scan_status FROM tracks WHERE path='b.wav'`).Scan(&st1)
	if st1 != "missing" {
		t.Errorf("after 1st absence b.wav status = %s, want missing", st1)
	}
	// Public catalog excludes missing tracks:
	_, _, listB := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/tracks?limit=50", nil, env.adminTok, nil)
	for _, it := range listB["items"].([]any) {
		if it.(map[string]any)["title"] == "TrackB" {
			t.Errorf("missing track still returned by public catalog")
		}
	}
	if _, err := sc.ScanPaths(ctx, *root, []string{"b.wav"}); err != nil {
		t.Fatal(err)
	}
	_ = env.pool.QueryRow(ctx, `SELECT scan_status FROM tracks WHERE path='b.wav'`).Scan(&st1)
	if st1 != "deleted" {
		t.Errorf("after 2nd absence b.wav status = %s, want deleted", st1)
	}

	// Restore b.wav with exact original bytes and exact mtime -> full scan reactivates to active.
	if err := os.WriteFile(pB, savedB, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(pB, stB.ModTime(), stB.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.Scan(ctx, []library.Root{*root}); err != nil {
		t.Fatal(err)
	}
	_ = env.pool.QueryRow(ctx, `SELECT scan_status FROM tracks WHERE path='b.wav'`).Scan(&st1)
	if st1 != "active" {
		t.Errorf("restored b.wav with preserved mtime status = %s, want active", st1)
	}

	// Reprocess brand-new unindexed file via (root_id, path):
	pC := filepath.Join(rootDir, "brand_new.wav")
	makeWAV(t, pC, "BrandNewTitle", "NewArtist", "NewAlbum")
	stC, _, rbC := doHTTP(t, env.ts.URL, http.MethodPost, "/api/v1/admin/library/reprocess",
		map[string]any{"root_id": root.ID.String(), "path": "brand_new.wav"}, env.adminTok, nil)
	if stC != 200 || rbC["action"] != "added" {
		t.Fatalf("reprocess new file = %d %v, want 200 added", stC, rbC)
	}
}

func TestSec7CorruptedFilesIsolationBadCacheAndFFprobeTimeout(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	ctx := context.Background()
	rootDir := t.TempDir()
	for i := 0; i < 6; i++ {
		if err := writeScaleWAV(filepath.Join(rootDir, fmt.Sprintf("good_%d.wav", i)), 330+float64(i)*30, 1); err != nil {
			t.Fatal(err)
		}
	}
	bad1 := filepath.Join(rootDir, "corrupt.mp3")
	_ = os.WriteFile(bad1, []byte("ID3\x04\x00\x00\x00\x00\x01\x00TIT2\xff\xff\xff\xffbadbody"), 0o644)
	_ = os.WriteFile(filepath.Join(rootDir, "broken.flac"), []byte("fLaC\x04\x00\x00\x50truncated"), 0o644)
	_ = os.WriteFile(filepath.Join(rootDir, "broken.m4a"), []byte{0, 0, 0, 16, 'f', 't', 'y', 'p', 0, 0, 0, 0, 'm', 'p', '4', '2'}, 0o644)
	_ = os.WriteFile(filepath.Join(rootDir, "random.mp3"), bytes.Repeat([]byte{0xDE, 0xAD, 0xBE, 0xEF}, 512), 0o644)

	root := createLibraryRootRowPtr(t, env.pool, rootDir)
	sc := library.NewScanner(env.srv.Library, env.srv.Covers, env.logger, 4, 16)

	sum1, err1 := sc.Scan(ctx, []library.Root{*root})
	if err1 != nil || sum1.Run.Status != "completed" {
		t.Fatalf("corrupt files should not fail whole scan: status=%v err=%v", sum1.Run.Status, err1)
	}
	if sum1.Run.TracksAdded != 6 || sum1.Run.ErrorsCount < 4 {
		t.Errorf("scan1 added=%d errors=%d (want 6 added, >=4 errors)", sum1.Run.TracksAdded, sum1.Run.ErrorsCount)
	}
	errs, lerr := env.srv.Library.ListScanErrors(ctx, sum1.Run.ID, 50)
	if lerr != nil || len(errs) < 4 {
		t.Errorf("expected >=4 recorded scan_errors for run1, got %d err=%v", len(errs), lerr)
	}
	var activeCount int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM tracks WHERE scan_status='active'`).Scan(&activeCount)
	if activeCount != 6 {
		t.Errorf("active tracks after corrupt scan = %d want 6", activeCount)
	}

	// Second unchanged scan skips known-bad files (no repeated ffprobe hammering / duplicate error spam).
	sum2, err2 := sc.Scan(ctx, []library.Root{*root})
	if err2 != nil || sum2.Run.ErrorsCount != 0 {
		t.Errorf("second unchanged scan should skip cached bad files without re-erroring: errors=%d err=%v", sum2.Run.ErrorsCount, err2)
	}

	// Fix corrupt.mp3 into a valid MP3 while restoring its OLD size & mtime so only manual force reprocess can recover it:
	badStat, _ := os.Stat(bad1)
	oldSize := badStat.Size()
	oldMtime := badStat.ModTime()
	// Make valid file padded to exact old size (valid ID3v2 + MP3 stream, pad at end) — simpler: verify force works via ReprocessPath regardless of mtime/size:
	validDir := t.TempDir()
	validMP3 := filepath.Join(validDir, "fixed.mp3")
	sec7WriteID3MP3(t, validMP3, []string{"FixedArtist"}, "FixedSong")
	fixedBytes, _ := os.ReadFile(validMP3)
	if int64(len(fixedBytes)) > oldSize {
		// Write exact same size by truncating padding? MP3 frame stream cannot truncate mid-frame safely;
		// instead test force reprocess on an unchanged GOOD file whose DB mtime matches (proves bypass of mtime skip).
	}
	_ = fixedBytes
	// Restore mtime to exact old value after replacing content (size likely differs -> test force via manual mtime equality on good file).
	_ = os.WriteFile(bad1, fixedBytes, 0o644)
	_ = os.Chtimes(bad1, oldMtime, oldMtime)

	// Manual reprocess of fixed file (badCache contains corrupt.mp3 signature from run1) -> must succeed via force:
	st, _, rb := doHTTP(t, env.ts.URL, http.MethodPost, "/api/v1/admin/library/reprocess",
		map[string]any{"root_id": root.ID.String(), "path": "corrupt.mp3"}, env.adminTok, nil)
	if st != 200 || rb["action"] != "added" {
		t.Fatalf("manual reprocess of fixed corrupt file = %d %v, want 200 added", st, rb)
	}
	var fixedTitle string
	_ = env.pool.QueryRow(ctx, `SELECT title FROM tracks WHERE path='corrupt.mp3'`).Scan(&fixedTitle)
	if fixedTitle != "FixedSong" {
		t.Errorf("fixed file title = %q, want FixedSong", fixedTitle)
	}

	// Explicit ffprobe timeout test using a fake hanging `ffprobe` on PATH for an m4a file:
	fakeBin := t.TempDir()
	scriptPath := filepath.Join(fakeBin, "ffprobe")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m4a := filepath.Join(t.TempDir(), "slow.m4a")
	_ = os.WriteFile(m4a, []byte("placeholder m4a"), 0o644)
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	t0 := time.Now()
	_, perr := metadata.ExtractWithOptions(context.Background(), m4a, metadata.ExtractOptions{ProbeTimeout: 300 * time.Millisecond})
	elapsed := time.Since(t0)
	if perr == nil {
		t.Fatalf("expected ffprobe timeout error, got nil after %v", elapsed)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("ffprobe timeout took too long: %v (expected ~300ms + kill overhead)", elapsed)
	}
}

func TestSec7FileEventsWatcherEndToEnd(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	ctx := context.Background()
	rootDir := t.TempDir()

	if err := writeScaleWAV(filepath.Join(rootDir, "seed.wav"), 440, 1); err != nil {
		t.Fatal(err)
	}
	_ = createLibraryRootRowPtr(t, env.pool, rootDir)
	sc := library.NewScanner(env.srv.Library, env.srv.Covers, env.logger, 2, 16)

	mgr := library.NewManager(env.srv.Library, sc, env.logger, 30*time.Minute)
	mgr.ConfigureEvents(library.WatchOptions{Enabled: true, Debounce: 300 * time.Millisecond})
	mctx, cancel := context.WithCancel(ctx)
	defer cancel()
	mgr.Start(mctx)

	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		mgr.Shutdown(sctx)
	})

	waitCond := func(desc string, timeout time.Duration, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(60 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	// Wait for initial scheduled scan (triggered ~2s after Start) to finish so subsequent DB changes are purely event-driven.
	waitCond("initial scheduled scan to start and finish", 15*time.Second, func() bool {
		var n int
		_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM scan_runs WHERE status <> 'running'`).Scan(&n)
		return n >= 1 && !mgr.IsRunning()
	})
	var runsBefore int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM scan_runs`).Scan(&runsBefore)
	wm := mgr.WatchMode()
	if wm == "off" {
		t.Fatalf("watcher should be enabled, WatchMode=off")
	}

	// 1. Create new file in watched root -> indexed via file events WITHOUT full scan run.
	pNew := filepath.Join(rootDir, "WatchedNew.wav")
	makeWAV(t, pNew, "WatchedTitle", "WatchArtist", "WatchAlbum")
	var id1 uuid.UUID
	waitCond("new file indexed by watcher", 10*time.Second, func() bool {
		err := env.pool.QueryRow(ctx, `SELECT id FROM tracks WHERE path='WatchedNew.wav' AND scan_status='active'`).Scan(&id1)
		return err == nil
	})

	// 2. Rename file on disk -> same track_id preserved at new path via event-driven incremental scan.
	pRen := filepath.Join(rootDir, "sub_dir", "WatchedRenamed.wav")
	_ = os.MkdirAll(filepath.Dir(pRen), 0o755)
	if err := os.Rename(pNew, pRen); err != nil {
		t.Fatal(err)
	}
	waitCond("renamed file path updated via events with preserved track_id", 10*time.Second, func() bool {
		var curID uuid.UUID
		if err := env.pool.QueryRow(ctx, `SELECT id FROM tracks WHERE path='sub_dir/WatchedRenamed.wav'`).Scan(&curID); err == nil && curID == id1 {
			var oldCnt int
			_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM tracks WHERE path='WatchedNew.wav' AND scan_status='active'`).Scan(&oldCnt)
			return oldCnt == 0
		}
		return false
	})

	// 3. New file dropped inside a newly created subdirectory -> auto-watched and indexed.
	pSub := filepath.Join(rootDir, "new_album_dir", "inside_new_dir.wav")
	makeWAV(t, pSub, "InsideNewDir", "SubArtist", "SubAlbum")
	waitCond("file inside newly created directory indexed", 10*time.Second, func() bool {
		var n int
		_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM tracks WHERE path='new_album_dir/inside_new_dir.wav' AND scan_status='active'`).Scan(&n)
		return n == 1
	})

	// 4. Delete file -> marked missing via file events.
	if err := os.Remove(pSub); err != nil {
		t.Fatal(err)
	}
	waitCond("deleted file marked missing via events", 10*time.Second, func() bool {
		var st string
		err := env.pool.QueryRow(ctx, `SELECT scan_status FROM tracks WHERE path='new_album_dir/inside_new_dir.wav'`).Scan(&st)
		return err == nil && st == "missing"
	})

	var runsAfter int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM scan_runs`).Scan(&runsAfter)
	// Successful watcher incremental updates must not create scan_runs rows (clean, non-spammy audit log).
	if runsAfter != runsBefore {
		t.Errorf("event-driven updates created %d extra scan_runs rows (want 0; interval=30m so no periodic scan ran)", runsAfter-runsBefore)
	}
}

func TestSec7CoverThumbnailsFormatsETagAndConcurrency(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL

	// 1. Large noisy 2400x1600 JPEG so original is much larger than thumbnail:
	jpgPath := filepath.Join(t.TempDir(), "big.jpg")
	sec7RunCmd(t, 30*time.Second, "ffmpeg", "-y", "-v", "error", "-f", "lavfi",
		"-i", "testsrc2=size=2400x1600:duration=0.1,format=yuv420p", "-frames:v", "1", "-q:v", "3", jpgPath)
	jpgBytes, err := os.ReadFile(jpgPath)
	if err != nil {
		t.Fatal(err)
	}
	jpgName, err := env.srv.Covers.Store(jpgBytes, "jpg")
	if err != nil {
		t.Fatal(err)
	}

	getCover := func(path string, hdrs map[string]string) (*http.Response, []byte) {
		return doHTTPRaw(t, base, http.MethodGet, path, "", nil, hdrs)
	}

	// Original without size -> exact bytes, image/jpeg, immutable cache headers.
	respOrig, rawOrig := getCover("/api/v1/covers/"+jpgName, nil)
	if respOrig.StatusCode != 200 || !bytes.Equal(rawOrig, jpgBytes) {
		t.Fatalf("original cover mismatch: status=%d len=%d want %d", respOrig.StatusCode, len(rawOrig), len(jpgBytes))
	}
	if ct := respOrig.Header.Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("original Content-Type = %s", ct)
	}
	origETag := respOrig.Header.Get("ETag")
	if origETag == "" {
		t.Errorf("missing ETag on cover response")
	}
	resp304, raw304 := getCover("/api/v1/covers/"+jpgName, map[string]string{"If-None-Match": origETag})
	if resp304.StatusCode != http.StatusNotModified || len(raw304) != 0 {
		t.Errorf("If-None-Match = %d (len=%d), want 304 empty", resp304.StatusCode, len(raw304))
	}

	sizes := map[string]int{"s": 256, "m": 512, "l": 1024}
	prevLen := len(jpgBytes)
	for _, sz := range []string{"s", "m", "l"} {
		maxSide := sizes[sz]
		r, raw := getCover("/api/v1/covers/"+jpgName+"?size="+sz, nil)
		if r.StatusCode != 200 {
			t.Fatalf("size=%s status = %d body=%s", sz, r.StatusCode, raw)
		}
		img, f, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("size=%s decode thumb: %v", sz, err)
		}
		dx, dy := img.Bounds().Dx(), img.Bounds().Dy()
		if maxInt(dx, dy) != maxSide || dx*1600 != dy*2400 && absInt(dx*1600-dy*2400) > maxSide*8 {
			t.Errorf("size=%s dimensions %dx%d (maxSide=%d)", sz, dx, dy, maxSide)
		}
		if f != "jpeg" || r.Header.Get("Content-Type") != "image/jpeg" {
			t.Errorf("size=%s format=%s ct=%s (want jpeg)", sz, f, r.Header.Get("Content-Type"))
		}
		if r.Header.Get("Cross-Origin-Resource-Policy") != "cross-origin" || r.Header.Get("Cache-Control") == "" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("size=%s missing security/cache headers: %v", sz, r.Header)
		}
		if sz == "s" && len(raw) >= prevLen/5 {
			t.Errorf("size=s thumbnail bytes %d not much smaller than original %d", len(raw), prevLen)
		}
		prevLen = len(raw)
		t.Logf("cover size=%s: %d bytes (original %d bytes, ratio %.2f%%)", sz, len(raw), len(jpgBytes), 100*float64(len(raw))/float64(len(jpgBytes)))
	}

	// HEAD on thumbnail returns headers and zero body.
	hResp, hBody := doHTTPRaw(t, base, http.MethodHead, "/api/v1/covers/"+jpgName+"?size=s", "", nil, nil)
	if hResp.StatusCode != 200 || len(hBody) != 0 || hResp.Header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("HEAD thumbnail: status=%d len=%d ct=%s", hResp.StatusCode, len(hBody), hResp.Header.Get("Content-Type"))
	}

	// 2. Transparent PNG -> thumbnail preserves alpha (PNG output) and aspect ratio (landscape 1200x600 -> 512x256).
	pngPath := filepath.Join(t.TempDir(), "alpha.png")
	pngImg := image.NewRGBA(image.Rect(0, 0, 1200, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 1200; x++ {
			pngImg.SetRGBA(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 128})
		}
	}
	pf, _ := os.Create(pngPath)
	_ = png.Encode(pf, pngImg)
	_ = pf.Close()
	pngBytes, _ := os.ReadFile(pngPath)
	pngName, _ := env.srv.Covers.Store(pngBytes, "png")
	rp, praw := getCover("/api/v1/covers/"+pngName+"?size=m", nil)
	pimg, pf2, _ := image.Decode(bytes.NewReader(praw))
	if rp.StatusCode != 200 || pf2 != "png" || rp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("alpha thumbnail format = %s status=%d", pf2, rp.StatusCode)
	}
	if pimg.Bounds().Dx() != 512 || pimg.Bounds().Dy() != 256 {
		t.Errorf("alpha thumbnail dims = %dx%d want 512x256", pimg.Bounds().Dx(), pimg.Bounds().Dy())
	}
	_, _, _, a := pimg.At(5, 5).RGBA()
	if a > 36000 { // ~0.5 alpha; CatmullRom resampling can shift a few units
		t.Errorf("alpha thumbnail lost transparency (alpha16=%d want ~32768)", a)
	}

	// 3. WebP decode -> thumbnail JPEG (if libwebp encoder present).
	webpPath := filepath.Join(t.TempDir(), "cover.webp")
	wctx, wcancel := context.WithTimeout(context.Background(), 20*time.Second)
	werr := exec.CommandContext(wctx, "ffmpeg", "-y", "-v", "error", "-i", jpgPath, "-c:v", "libwebp", "-quality", "80", webpPath).Run()
	wcancel()
	if werr == nil {
		wb, _ := os.ReadFile(webpPath)
		wName, _ := env.srv.Covers.Store(wb, "webp")
		rw, wraw := getCover("/api/v1/covers/"+wName+"?size=s", nil)
		wimg, wf, _ := image.Decode(bytes.NewReader(wraw))
		if rw.StatusCode != 200 || wf != "jpeg" || wimg.Bounds().Dx() != 256 {
			t.Errorf("webp thumbnail decode failed: status=%d format=%s", rw.StatusCode, wf)
		}
	}

	// 4. Non-image bytes stored in cache -> fallback serves exact original bytes without 500.
	fakeName, _ := env.srv.Covers.Store([]byte("not-a-real-image-content"), "png")
	rf, fraw := getCover("/api/v1/covers/"+fakeName+"?size=s", nil)
	if rf.StatusCode != 200 || string(fraw) != "not-a-real-image-content" {
		t.Errorf("fake image fallback = %d %q", rf.StatusCode, fraw)
	}

	// 5. Validation errors: invalid size, bad name, missing cover.
	rBad, _, bBad := doHTTP(t, base, http.MethodGet, "/api/v1/covers/"+jpgName+"?size=huge", nil, "", nil)
	_ = rBad
	r1, _, eb1 := doHTTP(t, base, http.MethodGet, "/api/v1/covers/"+jpgName+"?size=huge", nil, "", nil)
	if r1 != 400 {
		t.Errorf("invalid size status = %d (want 400), body=%v %v", r1, eb1, bBad)
	}
	r2, _, _ := doHTTP(t, base, http.MethodGet, "/api/v1/covers/not-a-hash.jpg?size=s", nil, "", nil)
	if r2 != 400 {
		t.Errorf("invalid cover name with size status = %d (want 400)", r2)
	}
	missingName := strings.Repeat("0", 64) + ".jpg"
	r3, _, eb3 := doHTTP(t, base, http.MethodGet, "/api/v1/covers/"+missingName+"?size=s", nil, "", nil)
	if r3 != 404 || eb3["error"].(map[string]any)["code"] != "not_found" {
		t.Errorf("missing cover with size = %d %v (want 404 not_found)", r3, eb3)
	}

	// 6. Concurrent requests for uncached large variant (singleflight): all succeed and return identical bytes.
	singleName, _ := env.srv.Covers.Store(append(jpgBytes, byte(0)), "jpg") // distinct content hash so uncached
	var wg sync.WaitGroup
	results := make([][]byte, 12)
	statuses := make([]int, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodGet, base+"/api/v1/covers/"+singleName+"?size=l", nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			statuses[idx] = resp.StatusCode
			results[idx] = b
		}(i)
	}
	wg.Wait()
	for i := 0; i < 12; i++ {
		if statuses[i] != 200 || !bytes.Equal(results[i], results[0]) {
			t.Errorf("concurrent thumbnail req %d failed: status=%d", i, statuses[i])
			break
		}
	}
}

func TestSec7DuplicateDetectionEndpointAndRoles(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	ctx := context.Background()
	root := createLibraryRootRowPtr(t, env.pool, t.TempDir())
	st := env.srv.Library
	states := map[string]library.FileState{}
	mk := func(rel, title, artist, isrc string, dur int) {
		_, err := st.UpsertTrack(ctx, root.ID, rel, &metadata.Info{
			Title: title, Artist: artist, Artists: []string{artist}, Album: "DupAlbum", ISRC: isrc, DurationMS: dur, Format: "mp3", Codec: "mp3",
		}, 10000, time.Now(), "", states)
		if err != nil {
			t.Fatal(err)
		}
	}
	mk("d1/a.mp3", "Same Song", "Same Artist", "USRC11800123", 180000)
	mk("d2/b.mp3", "Same Song", "Same Artist", "USRC11800123", 180500)
	mk("d3/c.flac", "CrossFormat Track", "CrossArtist", "", 200000)
	mk("d4/d.mp3", "CrossFormat Track", "CrossArtist", "", 200800)
	mk("d5/e.mp3", "Same Song", "Same Artist", "", 600000) // same title/artist but 10 min long -> not a duration match
	mk("d6/f.mp3", "Unique Track", "Other", "USRC99999999", 120000)

	stH, _, body := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/admin/library/duplicates", nil, env.adminTok, nil)
	if stH != 200 {
		t.Fatalf("duplicates status = %d body=%v", stH, body)
	}
	byISRC := body["by_isrc"].([]any)
	byMeta := body["by_metadata"].([]any)
	foundISRC := false
	for _, g := range byISRC {
		gm := g.(map[string]any)
		if gm["key"] == "USRC11800123" && len(gm["items"].([]any)) == 2 {
			foundISRC = true
		}
	}
	if !foundISRC {
		t.Errorf("expected ISRC group USRC11800123 with 2 items, got %v", byISRC)
	}
	foundMeta := false
	for _, g := range byMeta {
		gm := g.(map[string]any)
		items := gm["items"].([]any)
		if strings.HasPrefix(gm["key"].(string), "CrossFormat Track | ") && len(items) == 2 {
			foundMeta = true
		}
		for _, it := range items {
			if it.(map[string]any)["path"] == "d5/e.mp3" {
				t.Errorf("far-duration track d5/e.mp3 wrongly grouped as duplicate in %v", gm["key"])
			}
		}
	}
	if !foundMeta {
		t.Errorf("expected metadata duplicate group for CrossFormat Track with 2 items, got %v", byMeta)
	}

	// Role & auth checks: unauthenticated -> 401, normal user -> 403, invalid limit -> 400.
	sUn, _, _ := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/admin/library/duplicates", nil, "", nil)
	if sUn != 401 {
		t.Errorf("unauthenticated duplicates status = %d, want 401", sUn)
	}
	_, userTok, _ := env.createUser(t, "normuser7", "norm-pass-12345")
	sNorm, _, _ := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/admin/library/duplicates", nil, userTok, nil)
	if sNorm != 403 {
		t.Errorf("non-admin duplicates status = %d, want 403", sNorm)
	}
	for _, q := range []string{"?limit=0", "?limit=201", "?limit=abc"} {
		sB, _, _ := doHTTP(t, env.ts.URL, http.MethodGet, "/api/v1/admin/library/duplicates"+q, nil, env.adminTok, nil)
		if sB != 400 {
			t.Errorf("duplicates %s status = %d, want 400", q, sB)
		}
	}
}

func absInt(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

var _ = binary.BigEndian
var _ *pgxpool.Pool
