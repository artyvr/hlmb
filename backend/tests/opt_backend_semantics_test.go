package tests

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/catalog"
	"github.com/musicbox/hlmb/backend/internal/content"
)

func TestImportM3UBatchedPositionsAndOrdering(t *testing.T) {
	e := setupHTTPEnv(t, nil)
	uidStr, _, _ := e.createUser(t, "m3u_owner", "m3u-owner-pass-123")
	uid, err := uuid.Parse(uidStr)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	var rootID uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO library_roots (id, path, label) VALUES ($1, $2, 'm3u-root') RETURNING id`, uuid.New(), t.TempDir()).Scan(&rootID); err != nil {
		t.Fatal(err)
	}
	var activeIDs []uuid.UUID
	var inactiveID uuid.UUID
	for i := 0; i < 6; i++ {
		id := uuid.New()
		status := "active"
		if i == 5 {
			status = "missing"
			inactiveID = id
		}
		title := fmt.Sprintf("Track %02d", i)
		if _, err := e.pool.Exec(ctx, `INSERT INTO tracks (id, library_root_id, path, path_hash, title, title_normalized, duration_ms, scan_status, search_text) VALUES ($1, $2, $3, $4, $5, lower($5), 1000, $6, $5)`,
			id, rootID, fmt.Sprintf("/music/t%d.mp3", i), []byte(fmt.Sprintf("%064d", i+100)), title, status); err != nil {
			t.Fatal(err)
		}
		if status == "active" {
			activeIDs = append(activeIDs, id)
		}
	}
	_ = inactiveID

	playlistID := uuid.New()
	if _, err := e.pool.Exec(ctx, `INSERT INTO playlists (id, owner_id, name) VALUES ($1, $2, 'list')`, playlistID, uid); err != nil {
		t.Fatal(err)
	}
	// Seed existing positions with a gap: positions 5 and 10 -> next expected start is max+1 = 11.
	for pos, idx := range []int{0, 1} {
		p := []int{5, 10}[pos]
		if _, err := e.pool.Exec(ctx, `INSERT INTO playlist_tracks (playlist_id, position, track_id, added_by) VALUES ($1, $2, $3, $4)`, playlistID, p, activeIDs[idx], uid); err != nil {
			t.Fatal(err)
		}
	}

	// Input order: active[3], inactive(missing), active[2], duplicate active[3], nonexistent uuid, active[4].
	expectedNew := []uuid.UUID{activeIDs[3], activeIDs[2], activeIDs[4]}
	m3uLines := []string{
		expectedNew[0].String(),
		inactiveID.String(),
		expectedNew[1].String(),
		expectedNew[0].String(), // duplicate in input must be deduped by ParseM3U
		uuid.New().String(),     // nonexistent track skipped
		expectedNew[2].String(),
	}
	st := content.New(e.pool)
	added, err := st.ImportM3U(ctx, playlistID, uid, strings.Join(m3uLines, "\n"))
	if err != nil {
		t.Fatalf("ImportM3U failed: %v", err)
	}
	if added != len(expectedNew) {
		t.Fatalf("added = %d, want %d", added, len(expectedNew))
	}

	rows, err := e.pool.Query(ctx, `SELECT position, track_id FROM playlist_tracks WHERE playlist_id=$1 ORDER BY position`, playlistID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var gotPos []int
	var gotIDs []uuid.UUID
	for rows.Next() {
		var p int
		var id uuid.UUID
		if err := rows.Scan(&p, &id); err != nil {
			t.Fatal(err)
		}
		gotPos = append(gotPos, p)
		gotIDs = append(gotIDs, id)
	}
	wantPos := []int{5, 10, 11, 12, 13}
	if !reflect.DeepEqual(gotPos, wantPos) {
		t.Fatalf("positions = %v, want %v", gotPos, wantPos)
	}
	wantIDs := append([]uuid.UUID{activeIDs[0], activeIDs[1]}, expectedNew...)
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("track order = %v, want %v", gotIDs, wantIDs)
	}

	// Second import appends after max(position) (13 -> 14).
	secondID := activeIDs[3]
	// Insert one more track so it appears after position 14 too? Use existing active[0] which is allowed duplicate track at different position in playlist?
	// Check existing schema PK (playlist_id, position) allows same track twice — import via ImportM3U inserts track again just like old code.
	added2, err := st.ImportM3U(ctx, playlistID, uid, secondID.String())
	if err != nil || added2 != 1 {
		t.Fatalf("second import = (%d, %v), want (1, nil)", added2, err)
	}
	var pos14 uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT track_id FROM playlist_tracks WHERE playlist_id=$1 AND position=14`, playlistID).Scan(&pos14); err != nil || pos14 != secondID {
		t.Fatalf("position 14 = %v (%v), want %v", pos14, err, secondID)
	}

	// Non-owner still forbidden.
	_, err = st.ImportM3U(ctx, playlistID, uuid.New(), activeIDs[0].String())
	if err == nil {
		t.Fatal("expected error when importer is not playlist owner")
	}
}

func TestSearchConcurrentEquivalenceAndCancellation(t *testing.T) {
	e := setupHTTPEnv(t, nil)
	_, _, _ = e.createUser(t, "search_eq_user", "search-eq-pass-123")
	ctx := context.Background()

	// Seed a small library via store or SQL to compare concurrent Search with sequential List*.
	var rootID uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO library_roots (id, path, label) VALUES ($1, $2, 's-root') RETURNING id`, uuid.New(), t.TempDir()).Scan(&rootID); err != nil {
		t.Fatal(err)
	}
	var artistID, albumID uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO artists (id, name, name_normalized) VALUES ($1, 'Midnight Horizon', 'midnight horizon') RETURNING id`, uuid.New()).Scan(&artistID); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `INSERT INTO albums (id, title, title_normalized, album_artist_id) VALUES ($1, 'Midnight Blue', 'midnight blue', $2) RETURNING id`, uuid.New(), artistID).Scan(&albumID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if _, err := e.pool.Exec(ctx, `INSERT INTO tracks (id, library_root_id, album_id, path, path_hash, title, title_normalized, duration_ms, search_text) VALUES ($1, $2, $3, $4, $5, $6, lower($6), 1000, $6)`,
			uuid.New(), rootID, albumID, fmt.Sprintf("/m/%d.mp3", i), []byte(fmt.Sprintf("%064d", i+999)), fmt.Sprintf("Midnight Blue %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = e.pool.Exec(ctx, `INSERT INTO track_artists (track_id, artist_id, role) SELECT id, $1, 'main' FROM tracks`, artistID)

	cs := catalog.New(e.pool)
	got, err := cs.Search(ctx, "Midnight", 10)
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	tr, err := cs.ListTracks(ctx, catalog.TrackFilter{Query: "Midnight", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	al, err := cs.ListAlbums(ctx, 10, "", "Midnight")
	if err != nil {
		t.Fatal(err)
	}
	ar, err := cs.ListArtists(ctx, 10, "", "Midnight")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tracks) == 0 || len(got.Albums) == 0 || len(got.Artists) == 0 {
		t.Fatalf("expected non-empty search results for non-vacuous check: %+v", got)
	}
	if !reflect.DeepEqual(got.Tracks, tr.Items) || !reflect.DeepEqual(got.Albums, al.Items) || !reflect.DeepEqual(got.Artists, ar.Items) {
		t.Fatalf("concurrent Search results differ from sequential calls")
	}

	// Pre-cancelled context must abort promptly with non-nil error (and never hang).
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err = cs.Search(cctx, "Midnight", 10)
	if err == nil {
		t.Fatal("Search with canceled context returned nil error")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("Search with canceled context took too long: %v", time.Since(start))
	}
}
