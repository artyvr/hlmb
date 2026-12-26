package tests

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/library"
	"github.com/musicbox/hlmb/backend/internal/metadata"
)

func TestScannerWalkErrorsNeverMarkTracksMissing(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	rootDir := t.TempDir()
	subDir := filepath.Join(rootDir, "subalbum")
	for i := 0; i < 2; i++ {
		makeRealWAV(t, filepath.Join(rootDir, fmt.Sprintf("root-%d.wav", i)), "0.15", "440")
	}
	for i := 0; i < 3; i++ {
		makeRealWAV(t, filepath.Join(subDir, fmt.Sprintf("sub-%d.wav", i)), "0.15", "550")
	}

	root := createLibraryRootRowPtr(t, env.pool, rootDir)
	scanner := library.NewScanner(env.srv.Library, env.srv.Covers, env.logger, 3, 16)

	summary, err := scanner.Scan(context.Background(), []library.Root{*root})
	if err != nil || summary == nil || summary.Run.Status != "completed" || summary.Run.TracksAdded != 5 {
		t.Fatalf("initial scan failed: summary=%+v err=%v", summary, err)
	}
	countActive := func() int {
		var n int
		if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM tracks WHERE library_root_id=$1 AND scan_status='active'`, root.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if countActive() != 5 {
		t.Fatalf("expected 5 active tracks, got %d", countActive())
	}

	// 1. Subdirectory permission denied (chmod 000) -> scan failed, NO tracks marked missing.
	t.Cleanup(func() { _ = os.Chmod(subDir, 0o755) })
	if err := os.Chmod(subDir, 0o000); err != nil {
		t.Fatal(err)
	}
	sum2, err2 := scanner.Scan(context.Background(), []library.Root{*root})
	_ = os.Chmod(subDir, 0o755) // restore before t.Cleanup
	if err2 == nil || sum2 == nil || sum2.Run.Status != "failed" {
		t.Fatalf("expected failed scan on subdir walk error, got summary=%+v err=%v", sum2, err2)
	}
	if got := countActive(); got != 5 {
		t.Fatalf("DATA LOSS: %d tracks still active after unreadable subdir (want 5 active, 0 marked missing)", got)
	}
	// Verify DB run finished with failed status, non-null finished_at, and recorded scan errors.
	var dbStatus string
	var finishedAt *time.Time
	if err := env.pool.QueryRow(context.Background(), `SELECT status, finished_at FROM scan_runs WHERE id=$1`, sum2.Run.ID).Scan(&dbStatus, &finishedAt); err != nil {
		t.Fatal(err)
	}
	if dbStatus != "failed" || finishedAt == nil {
		t.Errorf("scan_runs row after failed walk = status=%s finished=%v", dbStatus, finishedAt)
	}
	errs, err := env.srv.Library.ListScanErrors(context.Background(), sum2.Run.ID, 50)
	if err != nil || len(errs) == 0 {
		t.Errorf("expected scan errors recorded for unreadable subdir: %v len=%d", err, len(errs))
	}

	// 2. Root permission denied -> failed, tracks untouched.
	if err := os.Chmod(rootDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(rootDir, 0o755) })
	sum3, err3 := scanner.Scan(context.Background(), []library.Root{*root})
	_ = os.Chmod(rootDir, 0o755)
	if err3 == nil || sum3 == nil || sum3.Run.Status != "failed" {
		t.Fatalf("expected failed scan on unreadable root, got %+v err=%v", sum3, err3)
	}
	if got := countActive(); got != 5 {
		t.Fatalf("tracks marked missing after unreadable root! active=%d want 5", got)
	}

	// 3. Root directory disappears (e.g. unmounted drive) -> failed, tracks NOT marked missing.
	emptyRootDir := t.TempDir()
	makeRealWAV(t, filepath.Join(emptyRootDir, "only.wav"), "0.15", "330")
	root2 := createLibraryRootRowPtr(t, env.pool, emptyRootDir)
	s2Init, err := scanner.Scan(context.Background(), []library.Root{*root2})
	if err != nil || s2Init.Run.TracksAdded != 1 {
		t.Fatalf("root2 initial scan: %+v %v", s2Init, err)
	}
	_ = os.RemoveAll(emptyRootDir)
	// Recreate root.Path as a SYMLINK pointing to another directory with audio -> must not follow root symlink.
	outsideDir := t.TempDir()
	makeRealWAV(t, filepath.Join(outsideDir, "outside.wav"), "0.15", "220")
	if err := os.Symlink(outsideDir, emptyRootDir); err != nil {
		t.Fatal(err)
	}
	symScan, symErr := scanner.Scan(context.Background(), []library.Root{*root2})
	if symErr == nil || symScan == nil || symScan.Run.Status != "failed" {
		t.Fatalf("symlinked root should fail scan: %+v %v", symScan, symErr)
	}
	var root2Missing int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM tracks WHERE library_root_id=$1 AND scan_status <> 'active'`, root2.ID).Scan(&root2Missing)
	if root2Missing != 0 {
		t.Errorf("symlink/missing root marked %d tracks non-active (want 0)", root2Missing)
	}
}

func createLibraryRootRowPtr(t *testing.T, pool *pgxpool.Pool, path string) *library.Root {
	t.Helper()
	st := envCreateRootViaStore(pool, path)
	return st
}

func envCreateRootViaStore(pool *pgxpool.Pool, path string) *library.Root {
	st := library.NewStore(pool)
	r, err := st.CreateRoot(context.Background(), path, "test-root", true)
	if err != nil {
		panic(err)
	}
	return r
}

func TestScannerCancellationPersistsCancelledStatus(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	rootDir := t.TempDir()
	// 24 small files so metadata extraction takes ~150-400ms across 2 workers.
	for i := 0; i < 24; i++ {
		makeRealWAV(t, filepath.Join(rootDir, fmt.Sprintf("t-%02d.wav", i)), "0.12", fmt.Sprint(300+i*5))
	}
	root := createLibraryRootRowPtr(t, env.pool, rootDir)
	scanner := library.NewScanner(env.srv.Library, env.srv.Covers, env.logger, 2, 8)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel as soon as the scan run row is created (deterministic mid-scan cancellation).
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var n int
			_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM scan_runs WHERE status='running'`).Scan(&n)
			if n > 0 {
				cancel()
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()

	summary, err := scanner.Scan(ctx, []library.Root{*root})
	if summary == nil {
		t.Fatalf("expected non-nil summary on cancelled scan, err=%v", err)
	}
	if summary.Run.Status != "cancelled" {
		t.Errorf("summary.Run.Status = %q, want cancelled (err=%v)", summary.Run.Status, err)
	}
	var dbStatus string
	var finishedAt *time.Time
	if err := env.pool.QueryRow(context.Background(), `SELECT status, finished_at FROM scan_runs WHERE id=$1`, summary.Run.ID).Scan(&dbStatus, &finishedAt); err != nil {
		t.Fatal(err)
	}
	if dbStatus != "cancelled" || finishedAt == nil {
		t.Errorf("DB scan_runs after cancel = status=%q finished=%v, want cancelled + non-null finished_at", dbStatus, finishedAt)
	}
	// No reconciliation on cancelled scan.
	var nonActive int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM tracks WHERE library_root_id=$1 AND scan_status <> 'active'`, root.ID).Scan(&nonActive)
	if nonActive != 0 {
		t.Errorf("cancelled scan marked %d tracks missing/deleted", nonActive)
	}
}

func TestMarkAbsentTracksSemanticsAndLargeSeenSets(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	rootID := uuid.New()
	_, err := env.pool.Exec(context.Background(), `INSERT INTO library_roots (id, path) VALUES ($1, $2)`, rootID, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := env.srv.Library
	ctx := context.Background()

	// Insert 10 tracks via UpsertTrack wrapper.
	states := map[string]library.FileState{}
	var firstHashes []string
	for i := 0; i < 10; i++ {
		rel := fmt.Sprintf("initial/%02d.mp3", i)
		info := &metadata.Info{Title: fmt.Sprintf("Init %d", i), Artist: "InitArtist", Album: "InitAlbum", Format: "mp3", Codec: "mp3"}
		ur, err := st.UpsertTrack(ctx, rootID, rel, info, 100, time.Now(), "", states)
		if err != nil {
			t.Fatal(err)
		}
		if !ur.Added {
			t.Errorf("expected Added=true for new track %d", i)
		}
		firstHashes = append(firstHashes, hex.EncodeToString(library.PathHash(rel)))
	}

	// nil seen slice -> safety no-op (nothing marked missing).
	n, err := st.MarkAbsentTracks(ctx, rootID, nil)
	if err != nil || n != 0 {
		t.Fatalf("nil seen MarkAbsentTracks = %d, %v (want 0, nil)", n, err)
	}

	// Non-nil empty slice -> marks ALL active tracks missing (complete walk of empty dir).
	n, err = st.MarkAbsentTracks(ctx, rootID, []string{})
	if err != nil || n != 10 {
		t.Fatalf("empty non-nil seen MarkAbsentTracks = %d, %v (want 10 transitions)", n, err)
	}
	var missingCount int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM tracks WHERE library_root_id=$1 AND scan_status='missing'`, rootID).Scan(&missingCount)
	if missingCount != 10 {
		t.Errorf("expected 10 missing tracks, got %d", missingCount)
	}

	// Add 620 more tracks via UpsertTrackBatch and reconcile with >512 seen hashes (temp table branch) + duplicate hashes.
	var items []library.TrackUpsert
	extraHashes := []string{}
	for i := 0; i < 620; i++ {
		rel := fmt.Sprintf("batch/%04d.mp3", i)
		info := &metadata.Info{Title: fmt.Sprintf("Batch Track %d", i), Artist: fmt.Sprintf("BatchArtist %d", i%7), Album: fmt.Sprintf("BatchAlbum %d", i%11), Format: "mp3", Codec: "mp3", DurationMS: 1000}
		items = append(items, library.TrackUpsert{Rel: rel, Info: info, FileSize: 5000, Mtime: time.Now(), CoverFile: ""})
		extraHashes = append(extraHashes, hex.EncodeToString(library.PathHash(rel)))
	}
	res, err := st.UpsertTrackBatch(ctx, rootID, items, states)
	if err != nil || len(res) != 620 {
		t.Fatalf("batch upsert 620 tracks failed: len=%d err=%v", len(res), err)
	}
	addedCount := 0
	for _, r := range res {
		if r.Added {
			addedCount++
		}
	}
	if addedCount != 620 {
		t.Errorf("batch upsert Added count = %d, want 620", addedCount)
	}

	// Keep first 3 of initial + 615 of extra (with duplicates) -> 5 extra tracks unseen -> become missing.
	seen := append([]string{}, firstHashes[:3]...)
	seen = append(seen, extraHashes[:615]...)
	seen = append(seen, extraHashes[:100]...) // duplicates in seen must be handled by ON CONFLICT DO NOTHING
	n, err = st.MarkAbsentTracks(ctx, rootID, seen)
	if err != nil {
		t.Fatal(err)
	}
	if n != 5+7 { // 5 unseen extra tracks (active->missing) + 7 remaining initial tracks (missing->deleted)
		t.Errorf("large seen MarkAbsentTracks transitions = %d, want 12 (5 newly missing + 7 missing->deleted)", n)
	}
	var expectedUnseenMissing int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM tracks WHERE library_root_id=$1 AND scan_status='missing' AND title LIKE 'Batch Track%'`, rootID).Scan(&expectedUnseenMissing)
	if expectedUnseenMissing != 5 {
		t.Errorf("unseen batch tracks now missing = %d, want 5", expectedUnseenMissing)
	}

	// Re-upsert updates existing rows (Added=false) and deduplicates artists/albums.
	var albumCountBefore int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM albums`).Scan(&albumCountBefore)
	res2, err := st.UpsertTrackBatch(ctx, rootID, items[:50], states)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res2 {
		if r.Added {
			t.Errorf("re-upsert of existing tracks reported Added=true: %+v", r)
		}
	}
	var albumCountAfter int
	_ = env.pool.QueryRow(ctx, `SELECT count(*) FROM albums`).Scan(&albumCountAfter)
	if albumCountAfter != albumCountBefore || albumCountAfter >= 620 {
		t.Errorf("album count changed after re-upsert (before=%d after=%d) — albums not deduplicated!", albumCountBefore, albumCountAfter)
	}
}

func TestScannerBatchOverridesSearchTextAndValidation(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL
	rootDir := t.TempDir()
	wavPath := filepath.Join(rootDir, "TestArtist", "TestAlbum", "01 - Track.wav")
	makeRealWAV(t, wavPath, "0.3", "440")
	// Add tags title/artist/album explicitly via makeRealWAV filename — rename tags via admin API after initial scan.
	// Better: create tagged WAV via ffmpeg with explicit tags.
	if err := os.Remove(wavPath); err != nil {
		t.Fatal(err)
	}
	cmdMakeTaggedWAV(t, wavPath, "TagTitleX", "TagArtistX", "TagAlbumX")

	_, _, rootBody := doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/roots", map[string]any{"path": rootDir, "label": "OverrideRoot"}, env.adminTok, nil)
	rootID := rootBody["id"].(string)
	st, _, scanBody := doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/scan", map[string]any{"root_id": rootID}, env.adminTok, nil)
	if st != 200 || scanBody["status"] != "completed" {
		t.Fatalf("scan = %d %v", st, scanBody)
	}
	_, _, listB := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?limit=10", nil, env.adminTok, nil)
	tid := listB["items"].([]any)[0].(map[string]any)["id"].(string)

	// Override title, artist, album, year, genre.
	overridePayload := map[string]any{
		"title": "OverrideTitleZ", "artist": "OverrideArtistZ", "album": "OverrideAlbumZ",
		"year": 1998, "genre": "Classical",
	}
	st, _, ovBody := doHTTP(t, base, http.MethodPatch, "/api/v1/admin/library/tracks/"+tid+"/metadata", overridePayload, env.adminTok, nil)
	if st != 200 || ovBody["title"] != "OverrideTitleZ" {
		t.Fatalf("metadata override = %d %v", st, ovBody)
	}

	// Touch file mtime to force scanner re-extraction -> overrides must survive AND search_text must reflect overrides.
	future := time.Now().Add(3 * time.Second)
	if err := os.Chtimes(wavPath, future, future); err != nil {
		t.Fatal(err)
	}
	st, _, rescanB := doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/scan", map[string]any{"root_id": rootID}, env.adminTok, nil)
	if st != 200 || rescanB["status"] != "completed" {
		t.Fatalf("rescan = %d %v", st, rescanB)
	}
	_, _, gotT := doHTTP(t, base, http.MethodGet, "/api/v1/tracks/"+tid, nil, env.adminTok, nil)
	if gotT["title"] != "OverrideTitleZ" || gotT["artist"] != "OverrideArtistZ" || gotT["album"] != "OverrideAlbumZ" || gotT["year"].(float64) != 1998 {
		t.Errorf("override lost after rescan: %v", gotT)
	}
	var searchText string
	_ = env.pool.QueryRow(context.Background(), `SELECT search_text FROM tracks WHERE id=$1`, uuid.MustParse(tid)).Scan(&searchText)
	if !strings.Contains(searchText, "OverrideTitleZ") || !strings.Contains(searchText, "OverrideArtistZ") || !strings.Contains(searchText, "OverrideAlbumZ") {
		t.Errorf("search_text not updated to override values: %q", searchText)
	}
	// Search finds track by overridden artist.
	st, _, srch := doHTTP(t, base, http.MethodGet, "/api/v1/search?q=OverrideArtistZ", nil, env.adminTok, nil)
	if st != 200 || len(srch["tracks"].([]any)) == 0 {
		t.Errorf("search by overridden artist found no track: %v", srch)
	}

	// Metadata override validation errors -> 400 validation_error (never 409/500).
	for _, bad := range []map[string]any{
		{"title": "   "},
		{"title": "bad\x00title"},
		{"artist": "bad\x00artist"},
		{"genre": "bad\x00genre"},
		{"genre": strings.Repeat("g", 300)},
		{"year": 99999},
		{"track_number": -5},
	} {
		st, _, eb := doHTTP(t, base, http.MethodPatch, "/api/v1/admin/library/tracks/"+tid+"/metadata", bad, env.adminTok, nil)
		if st != 400 || eb["error"].(map[string]any)["code"] != "validation_error" {
			t.Errorf("bad metadata override %v -> status %d body %v (want 400 validation_error)", bad, st, eb)
		}
	}

	// Dirty tag strings containing NUL/invalid UTF-8 passed to UpsertTrack do not crash Postgres batch.
	_ = env.srv.Library.UpsertTrack
	badInfo := &metadata.Info{Title: "Dirty\x00Title", Artist: "DirtyArtist\xff\xfe", Album: "Album\x00X", Format: "mp3", Codec: "mp3"}
	_, err := env.srv.Library.UpsertTrack(context.Background(), uuid.MustParse(rootID), "dirty/dirty.mp3", badInfo, 100, time.Now(), "", map[string]library.FileState{})
	if err != nil {
		t.Errorf("UpsertTrack with dirty tag strings failed: %v", err)
	}
}

func cmdMakeTaggedWAV(t *testing.T, path, title, artist, album string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	makeWAV(t, path, title, artist, album)
}
