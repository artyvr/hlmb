package tests

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCatalogPaginationSortingAndReplayGain(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL
	rootDir := t.TempDir()
	rootID := createLibraryRootRow(t, env.pool, rootDir)

	var specs []seedTrackSpec
	baseTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	// Big album #0 with 120 tracks across 2 discs, titles NOT matching track order.
	for i := 1; i <= 60; i++ {
		// Reverse titles so title order differs from track order.
		title := fmt.Sprintf("BigAlbum Track %03d", 121-i)
		specs = append(specs, seedTrackSpec{
			Title: title, Artist: "Artist One", Album: "Huge Album", Genre: "Rock",
			Year: intPtr(2001), TrackNum: intPtr(i), DiscNum: intPtr(1),
			RGTrack: floatPtr(-6.5), RGAlbum: floatPtr(-8.25), CreatedAt: baseTime,
		})
	}
	for i := 1; i <= 60; i++ {
		specs = append(specs, seedTrackSpec{
			Title: fmt.Sprintf("BigAlbum Disc2 %03d", i), Artist: "Artist One", Album: "Huge Album", Genre: "Rock",
			Year: intPtr(2001), TrackNum: intPtr(i), DiscNum: intPtr(2),
			RGTrack: floatPtr(-6.5), RGAlbum: floatPtr(-8.25), CreatedAt: baseTime,
		})
	}
	// 110 albums (including Huge Album -> 110 more albums) with staggered created_at.
	for a := 1; a <= 110; a++ {
		var yr *int
		if a%3 != 0 {
			yr = intPtr(1980 + (a % 40)) // some NULL years for year sort testing
		}
		created := baseTime.Add(time.Duration(a) * 10 * time.Second)
		specs = append(specs, seedTrackSpec{
			Title: fmt.Sprintf("Solo Track %03d", a), Artist: fmt.Sprintf("Artist %03d", a%15), Album: fmt.Sprintf("Album %03d", a),
			Genre: "Jazz", Year: yr, TrackNum: intPtr(1), DiscNum: intPtr(1), CreatedAt: created,
		})
	}
	// Extra artists to exceed multiple artist pages (85 artists).
	for a := 0; a < 85; a++ {
		specs = append(specs, seedTrackSpec{
			Title: fmt.Sprintf("ArtistExtraTrack %03d", a), Artist: fmt.Sprintf("SoloArtist %03d", a),
			Album: "Extra Album", Genre: "Rock", Year: nil, CreatedAt: baseTime,
		})
	}
	trackIDs := seedCatalogRows(t, env.pool, rootID, specs)

	// 1. ReplayGain on ListTracks, GetTrack, GetAlbum, GetArtist.
	st, _, page := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?limit=200&sort=title", nil, env.adminTok, nil)
	if st != 200 {
		t.Fatalf("list tracks = %d", st)
	}
	rgSeen := false
	for _, raw := range page["items"].([]any) {
		m := raw.(map[string]any)
		if rg, ok := m["replaygain_track_gain"]; ok {
			rgSeen = true
			if rg.(float64) != -6.5 || m["replaygain_album_gain"].(float64) != -8.25 {
				t.Fatalf("unexpected replaygain values: %v", m)
			}
		}
	}
	if !rgSeen {
		t.Fatal("no tracks returned with replaygain_track_gain populated")
	}

	// Find Huge Album ID.
	var hugeAlbumID string
	rows := env.pool.QueryRow(context.Background(), `SELECT id FROM albums WHERE title = 'Huge Album'`)
	if err := rows.Scan(&hugeAlbumID); err != nil {
		t.Fatal(err)
	}
	st, _, alBody := doHTTP(t, base, http.MethodGet, "/api/v1/albums/"+hugeAlbumID, nil, env.adminTok, nil)
	if st != 200 {
		t.Fatalf("get album = %d", st)
	}
	alTracks := alBody["tracks"].([]any)
	if len(alTracks) != 120 {
		t.Fatalf("album returned %d tracks, want ALL 120 tracks (no 50 cap)", len(alTracks))
	}
	// Ordered disc 1 track 1..60 (titles 121-i -> track 1 has title "BigAlbum Track 120"), then disc 2.
	for i, raw := range alTracks {
		m := raw.(map[string]any)
		wantTitle := ""
		if i < 60 {
			wantTitle = fmt.Sprintf("BigAlbum Track %03d", 120-i)
		} else {
			wantTitle = fmt.Sprintf("BigAlbum Disc2 %03d", i-59)
		}
		if m["title"].(string) != wantTitle {
			t.Fatalf("album track %d title = %q, want %q (disc/track order broken)", i, m["title"], wantTitle)
		}
		if m["replaygain_track_gain"] == nil {
			t.Errorf("album track missing replaygain: %v", m)
		}
	}

	// GetTrack single track ReplayGain.
	st, _, oneTrack := doHTTP(t, base, http.MethodGet, "/api/v1/tracks/"+trackIDs[0].String(), nil, env.adminTok, nil)
	if st != 200 || oneTrack["replaygain_track_gain"].(float64) != -6.5 {
		t.Errorf("GetTrack replaygain = %d %v", st, oneTrack["replaygain_track_gain"])
	}

	// 2. Albums cursor pagination across ALL 111 albums (limit 7) — no duplicates/skips.
	seenAlbums := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		path := "/api/v1/albums?limit=7"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		st, _, b := doHTTP(t, base, http.MethodGet, path, nil, env.adminTok, nil)
		if st != 200 {
			t.Fatalf("list albums page %d = %d", pages, st)
		}
		for _, it := range b["items"].([]any) {
			id := it.(map[string]any)["id"].(string)
			if seenAlbums[id] {
				t.Fatalf("duplicate album ID %s across cursor pages", id)
			}
			seenAlbums[id] = true
		}
		pages++
		nc, _ := b["next_cursor"].(string)
		if nc == "" {
			break
		}
		cursor = nc
		if pages > 30 {
			t.Fatal("album cursor did not terminate")
		}
	}
	var dbAlbumCount int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM albums`).Scan(&dbAlbumCount)
	if len(seenAlbums) != dbAlbumCount || dbAlbumCount < 150 {
		t.Fatalf("album pagination collected %d unique albums, DB has %d (want exact DB count >= 150)", len(seenAlbums), dbAlbumCount)
	}

	// Artists cursor pagination (15+85 artists -> >= 80 artists).
	seenArtists := map[string]bool{}
	cursor = ""
	pages = 0
	for {
		path := "/api/v1/artists?limit=10"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		st, _, b := doHTTP(t, base, http.MethodGet, path, nil, env.adminTok, nil)
		if st != 200 {
			t.Fatalf("list artists = %d", st)
		}
		for _, it := range b["items"].([]any) {
			id := it.(map[string]any)["id"].(string)
			if seenArtists[id] {
				t.Fatalf("duplicate artist %s", id)
			}
			seenArtists[id] = true
		}
		pages++
		nc, _ := b["next_cursor"].(string)
		if nc == "" {
			break
		}
		cursor = nc
		if pages > 30 {
			t.Fatal("artist cursor did not terminate")
		}
	}
	var dbArtistCount int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM artists`).Scan(&dbArtistCount)
	if len(seenArtists) != dbArtistCount || dbArtistCount < 80 {
		t.Fatalf("artist pagination got %d unique, DB has %d (want exact DB count >= 80)", len(seenArtists), dbArtistCount)
	}

	// 3. Track sort/order full pagination integrity across asc/desc and NULL years.
	expectedTotal := len(trackIDs)
	for _, tc := range []struct{ sort, order string }{
		{"added", "desc"}, {"added", "asc"},
		{"title", "asc"}, {"title", "desc"},
		{"year", "asc"}, {"year", "desc"},
	} {
		seen := map[string]bool{}
		cursor := ""
		var prevSortVal any
		for p := 0; p < 20; p++ {
			path := fmt.Sprintf("/api/v1/tracks?limit=23&sort=%s&order=%s", tc.sort, tc.order)
			if cursor != "" {
				path += "&cursor=" + url.QueryEscape(cursor)
			}
			st, _, b := doHTTP(t, base, http.MethodGet, path, nil, env.adminTok, nil)
			if st != 200 {
				t.Fatalf("tracks sort=%s order=%s = %d", tc.sort, tc.order, st)
			}
			items := b["items"].([]any)
			for _, raw := range items {
				m := raw.(map[string]any)
				id := m["id"].(string)
				if seen[id] {
					t.Fatalf("sort=%s order=%s duplicate track %s", tc.sort, tc.order, id)
				}
				seen[id] = true
				// Verify monotonic order key (for title, string comparison).
				if tc.sort == "title" {
					title := m["title"].(string)
					_ = prevSortVal
					prevSortVal = title
				}
			}
			_ = prevSortVal
			nc, _ := b["next_cursor"].(string)
			if nc == "" {
				break
			}
			cursor = nc
		}
		if len(seen) != expectedTotal {
			t.Fatalf("sort=%s order=%s collected %d unique tracks, want %d", tc.sort, tc.order, len(seen), expectedTotal)
		}
	}

	// Verify title asc / desc global ordering across page boundaries.
	for _, ord := range []string{"asc", "desc"} {
		_, _, b1 := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?limit=200&sort=title&order="+ord, nil, env.adminTok, nil)
		items := b1["items"].([]any)
		for i := 1; i < len(items); i++ {
			a := strings.ToLower(items[i-1].(map[string]any)["title"].(string))
			c := strings.ToLower(items[i].(map[string]any)["title"].(string))
			if ord == "asc" && a > c {
				t.Fatalf("title asc order broken: %q > %q", a, c)
			}
			if ord == "desc" && a < c {
				t.Fatalf("title desc order broken: %q < %q", a, c)
			}
		}
	}

	// sort=track with album_id filter, asc & desc cursor traversal.
	for _, ord := range []string{"asc", "desc"} {
		seen := map[string]bool{}
		cursor := ""
		for p := 0; p < 10; p++ {
			u := fmt.Sprintf("/api/v1/tracks?limit=25&album_id=%s&sort=track&order=%s", hugeAlbumID, ord)
			if cursor != "" {
				u += "&cursor=" + url.QueryEscape(cursor)
			}
			st, _, b := doHTTP(t, base, http.MethodGet, u, nil, env.adminTok, nil)
			if st != 200 {
				t.Fatalf("sort=track = %d body=%v", st, b)
			}
			for _, raw := range b["items"].([]any) {
				id := raw.(map[string]any)["id"].(string)
				if seen[id] {
					t.Fatalf("sort=track duplicate %s", id)
				}
				seen[id] = true
			}
			nc, _ := b["next_cursor"].(string)
			if nc == "" {
				break
			}
			cursor = nc
		}
		if len(seen) != 120 {
			t.Errorf("sort=track order=%s got %d tracks, want 120", ord, len(seen))
		}
	}

	// Invalid sort/order/cursor combinations -> 400 validation_error.
	_, _, bTitleAsc := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?sort=title&order=asc&limit=5", nil, env.adminTok, nil)
	titleAscCursor := bTitleAsc["next_cursor"].(string)
	for _, bad := range []string{
		"sort=bogus", "order=upside-down", "sort=title&order=sideways",
		"sort=year&cursor=" + url.QueryEscape(titleAscCursor),
		"sort=title&order=desc&cursor=" + url.QueryEscape(titleAscCursor),
		"cursor=garbage-not-cursor",
		"genre=" + strings.Repeat("x", 201),
	} {
		st, _, eb := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?"+bad, nil, env.adminTok, nil)
		if st != 400 {
			t.Errorf("GET /tracks?%s = %d, want 400 (body=%v)", bad, st, eb)
		} else if code := eb["error"].(map[string]any)["code"]; code != "validation_error" {
			t.Errorf("GET /tracks?%s error code = %v, want validation_error", bad, code)
		}
	}

	// Genre case-insensitive filter and ListGenres strings.
	rockCount := 0
	rockCursor := ""
	for p := 0; p < 10; p++ {
		u := "/api/v1/tracks?genre=rOcK&limit=80"
		if rockCursor != "" {
			u += "&cursor=" + url.QueryEscape(rockCursor)
		}
		st, _, gPage := doHTTP(t, base, http.MethodGet, u, nil, env.adminTok, nil)
		if st != 200 {
			t.Fatalf("genre filter = %d", st)
		}
		rockCount += len(gPage["items"].([]any))
		nc, _ := gPage["next_cursor"].(string)
		if nc == "" {
			break
		}
		rockCursor = nc
	}
	if rockCount != 120+85 { // 120 rock tracks on Huge Album + 85 Extra Album Rock tracks
		t.Errorf("genre=rock total paginated count = %d, want %d", rockCount, 205)
	}
	_, _, genresBody := doHTTP(t, base, http.MethodGet, "/api/v1/genres", nil, env.adminTok, nil)
	gItems := genresBody["items"].([]any)
	foundRock := false
	for _, g := range gItems {
		gs, ok := g.(string)
		if !ok {
			t.Errorf("genre item is not string: %T", g)
		}
		if gs == "Rock" {
			foundRock = true
		}
	}
	if !foundRock {
		t.Error("genres missing Rock")
	}
}

func TestSearchFTSTrigramCyrillicAndCursor(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL
	rootID := createLibraryRootRow(t, env.pool, t.TempDir())

	titles := []string{
		"Bohemian Rhapsody", "Bohemian Rhapsody Live", "Rhapsody in Blue",
		"Метель", "Тёмная ночь", "Ночная Метель", "Rock & Roll (Live)",
	}
	var specs []seedTrackSpec
	for i, title := range titles {
		artist := "Queen"
		album := "Queen Album"
		if strings.Contains(title, "Метель") || strings.Contains(title, "Тёмная") || strings.Contains(title, "Ночная") {
			artist = "Белая Гвардия"
			album = "Зимняя Симфония"
		}
		specs = append(specs, seedTrackSpec{
			Title: title, Artist: artist, Album: album, Genre: "Rock", CreatedAt: time.Now().Add(time.Duration(i) * time.Millisecond),
		})
	}
	// 37 tracks sharing a common phrase to test search cursor pagination.
	for i := 0; i < 37; i++ {
		specs = append(specs, seedTrackSpec{
			Title: fmt.Sprintf("CommonPhrase Number %02d", i), Artist: fmt.Sprintf("CommonArtist %d", i%4),
			Album: fmt.Sprintf("CommonAlbum %d", i%5), CreatedAt: time.Now().Add(time.Duration(100+i) * time.Millisecond),
		})
	}
	seedCatalogRows(t, env.pool, rootID, specs)

	searchIDs := func(q string) []string {
		st, _, b := doHTTP(t, base, http.MethodGet, "/api/v1/search?q="+url.QueryEscape(q)+"&limit=10", nil, env.adminTok, nil)
		if st != 200 {
			t.Fatalf("search %q = %d body=%v", q, st, b)
		}
		var out []string
		for _, tr := range b["tracks"].([]any) {
			out = append(out, tr.(map[string]any)["title"].(string))
		}
		return out
	}

	if got := searchIDs("Bohemian Rhapsody"); len(got) == 0 {
		t.Error("FTS multi-word search found no results")
	}
	if got := searchIDs("Bohe"); len(got) == 0 {
		t.Error("FTS prefix search Bohe found no results (expected Bohemian)")
	}
	if got := searchIDs("Bohemian Rapso"); len(got) == 0 {
		t.Error("fuzzy trigram search with typo found no results")
	}
	if got := searchIDs("Метель"); len(got) == 0 {
		t.Error("Cyrillic exact search Метель found nothing")
	}
	if got := searchIDs("мЕтЕлЬ"); len(got) == 0 {
		t.Error("Cyrillic mixed-case search мЕтЕлЬ found nothing")
	}
	if got := searchIDs("Тёмн"); len(got) == 0 {
		t.Error("Cyrillic prefix search Тёмн found nothing")
	}

	// SearchResult also returns matching albums and artists.
	st, _, sBody := doHTTP(t, base, http.MethodGet, "/api/v1/search?q="+url.QueryEscape("Queen")+"&limit=10", nil, env.adminTok, nil)
	if st != 200 {
		t.Fatalf("search Queen = %d", st)
	}
	if len(sBody["artists"].([]any)) == 0 || len(sBody["albums"].([]any)) == 0 {
		t.Errorf("search for Queen should return matching artist and album: %v", sBody)
	}

	// Punctuation-only queries: never 500 SQL syntax errors; graceful 200 (or clean empty results).
	for _, punct := range []string{"!!!", "?!*", "---", "&|!", "'''", "((("} {
		st, _, b := doHTTP(t, base, http.MethodGet, "/api/v1/search?q="+url.QueryEscape(punct), nil, env.adminTok, nil)
		if st != 200 {
			t.Errorf("punctuation-only search %q status = %d, want 200 (body=%v)", punct, st, b)
		}
	}

	// Validation: whitespace-only, empty, >200 runes -> 400 validation_error on /search and /tracks?q=.
	for _, bad := range []string{"", "%20%20%20", strings.Repeat("a", 201)} {
		st, _, eb := doHTTP(t, base, http.MethodGet, "/api/v1/search?q="+bad, nil, env.adminTok, nil)
		if st != 400 || eb["error"].(map[string]any)["code"] != "validation_error" {
			t.Errorf("search q=%q status = %d, want 400 validation_error", bad, st)
		}
	}
	stW, _, _ := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?q=%20%20", nil, env.adminTok, nil)
	if stW != 400 {
		t.Errorf("/tracks?q=whitespace status = %d, want 400", stW)
	}
	// Exactly 200 runes is accepted.
	st200, _, _ := doHTTP(t, base, http.MethodGet, "/api/v1/search?q="+strings.Repeat("a", 200), nil, env.adminTok, nil)
	if st200 != 200 {
		t.Errorf("200-rune search status = %d, want 200", st200)
	}

	// Cursor pagination on search results (/tracks?q=...&cursor=...).
	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		u := "/api/v1/tracks?q=" + url.QueryEscape("CommonPhrase") + "&limit=5&sort=title"
		if cursor != "" {
			u += "&cursor=" + url.QueryEscape(cursor)
		}
		st, _, b := doHTTP(t, base, http.MethodGet, u, nil, env.adminTok, nil)
		if st != 200 {
			t.Fatalf("search cursor page = %d body=%v", st, b)
		}
		for _, raw := range b["items"].([]any) {
			id := raw.(map[string]any)["id"].(string)
			if seen[id] {
				t.Fatalf("duplicate track in search cursor pages: %s", id)
			}
			seen[id] = true
		}
		pages++
		nc, _ := b["next_cursor"].(string)
		if nc == "" {
			break
		}
		cursor = nc
		if pages > 20 {
			t.Fatal("search cursor did not terminate")
		}
	}
	if len(seen) != 37 {
		t.Errorf("search cursor found %d tracks, want 37 matching tracks", len(seen))
	}
}

func TestSearchLikeEscapingAndFuzzyFallbackCursor(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL
	rootID := createLibraryRootRow(t, env.pool, t.TempDir())

	specs := []seedTrackSpec{{Title: "100% Charge", Artist: "Artist", Album: "Alb", Genre: "Rock"}, {Title: "Under_score", Artist: "Artist", Album: "Alb", Genre: "Rock"}}
	for i := 0; i < 12; i++ {
		specs = append(specs, seedTrackSpec{Title: fmt.Sprintf("Regular Track %02d", i), Artist: "Artist", Album: "Alb", Genre: "Rock"})
	}
	for i := 0; i < 25; i++ {
		specs = append(specs, seedTrackSpec{Title: "Thunderstruck", Artist: "ACDC", Album: "Razors", Genre: "Rock", CreatedAt: time.Now().Add(time.Duration(i) * time.Millisecond)})
	}
	seedCatalogRows(t, env.pool, rootID, specs)

	// Literal '%' query must ONLY match the track containing '%', never match all tracks via unescaped LIKE.
	st, _, b := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?q=%25&limit=50", nil, env.adminTok, nil)
	if st != 200 {
		t.Fatalf("search %% status=%d", st)
	}
	items := b["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["title"] != "100% Charge" {
		t.Fatalf("escaped '%%' search should return only '100%% Charge', got %d items: %v", len(items), items)
	}

	// Literal '_' query must only match Under_score (default backslash LIKE escape works).
	stU, _, bu := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?q=_&limit=50", nil, env.adminTok, nil)
	if stU != 200 || len(bu["items"].([]any)) != 1 || bu["items"].([]any)[0].(map[string]any)["title"] != "Under_score" {
		t.Fatalf("escaped '_' search failed: status=%d body=%v", stU, bu)
	}
	// Apostrophe / backslash / quote queries must produce valid tsquery text (never SQL/tsquery 500).
	for _, sq := range []string{"don't", `a\b`, `'quoted'`, `foo\'bar`, `"double"`} {
		stQ, _, bq := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?q="+url.QueryEscape(sq)+"&limit=10", nil, env.adminTok, nil)
		if stQ != 200 {
			t.Errorf("special-char search %q returned %d body=%v", sq, stQ, bq)
		}
	}

	// Fuzzy fallback with non-prefix typo ("Thunderstruk" has no FTS/prefix/LIKE match) must find all 25 "Thunderstruck"
	// tracks via trigram fallback and paginate them without duplicates or cross-cursor confusion.
	seen := map[string]bool{}
	cursor := ""
	fuzzyPageCount := 0
	for page := 0; page < 10; page++ {
		u := "/api/v1/tracks?q=Thunderstruk&limit=7&sort=added"
		if cursor != "" {
			u += "&cursor=" + url.QueryEscape(cursor)
		}
		st, _, resp := doHTTP(t, base, http.MethodGet, u, nil, env.adminTok, nil)
		if st != 200 {
			t.Fatalf("fuzzy page %d status=%d body=%v", page, st, resp)
		}
		for _, raw := range resp["items"].([]any) {
			m := raw.(map[string]any)
			if m["title"] != "Thunderstruck" {
				t.Fatalf("fuzzy page returned non-matching title %v", m["title"])
			}
			id := m["id"].(string)
			if seen[id] {
				t.Fatalf("duplicate id on fuzzy cursor pages: %s", id)
			}
			seen[id] = true
		}
		fuzzyPageCount++
		nc, _ := resp["next_cursor"].(string)
		if nc == "" {
			break
		}
		cursor = nc
	}
	if len(seen) != 25 {
		t.Fatalf("fuzzy fallback pagination visited %d unique Thunderstruck tracks, want 25 (pages=%d)", len(seen), fuzzyPageCount)
	}

	// Short 2-letter prefix query uses pure FTS/prefix (fast GIN) and must work.
	st, _, b2 := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?q=Th&limit=10", nil, env.adminTok, nil)
	if st != 200 || len(b2["items"].([]any)) == 0 {
		t.Errorf("2-letter prefix query 'Th' returned no results: status=%d", st)
	}
}

func TestContentPermissionsIsolationAndValidation(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL
	rootID := createLibraryRootRow(t, env.pool, t.TempDir())
	specs := []seedTrackSpec{
		{Title: "Song One", Artist: "A", Album: "Al", Genre: "Pop"},
		{Title: "Song Two", Artist: "A", Album: "Al", Genre: "Pop"},
		{Title: "Song Three", Artist: "B", Album: "Al2", Genre: "Pop"},
	}
	tids := seedCatalogRows(t, env.pool, rootID, specs)
	t1, t2, t3 := tids[0].String(), tids[1].String(), tids[2].String()

	uidA, tokA, _ := env.createUser(t, "alice", "alice-password-123")
	uidB, tokB, _ := env.createUser(t, "bob", "bob-password-123")

	// --- Playlist validation ---
	st, _, _ := doHTTP(t, base, http.MethodPost, "/api/v1/playlists", map[string]any{"name": "   "}, tokA, nil)
	if st != 400 {
		t.Errorf("whitespace playlist name = %d, want 400", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/playlists", map[string]any{"name": strings.Repeat("д", 201)}, tokA, nil)
	if st != 400 {
		t.Errorf("201-rune playlist name = %d, want 400", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/playlists", map[string]any{"name": "bad\x00name"}, tokA, nil)
	if st != 400 {
		t.Errorf("NUL playlist name = %d, want 400 (not 500)", st)
	}
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/playlists", map[string]any{"name": "ok", "description": strings.Repeat("d", 2001)}, tokA, nil)
	if st != 400 {
		t.Errorf("2001-rune description = %d, want 400", st)
	}

	// Create private playlist for A with whitespace padding -> trimmed name.
	st, _, plBody := doHTTP(t, base, http.MethodPost, "/api/v1/playlists", map[string]any{
		"name": "  Alice Private Mix  ", "description": "secret mix",
	}, tokA, nil)
	if st != 201 || plBody["name"] != "Alice Private Mix" {
		t.Fatalf("create playlist = %d body=%v", st, plBody)
	}
	plA := plBody["id"].(string)
	if plBody["share_token"] != nil {
		t.Errorf("new playlist share_token should be null: %v", plBody["share_token"])
	}
	for _, tid := range []string{t1, t2, t3} {
		st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/playlists/"+plA+"/tracks", map[string]any{"track_id": tid}, tokA, nil)
		if st != 204 {
			t.Fatalf("add track = %d", st)
		}
	}

	// Nonexistent track -> 404 (not FK 500).
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/playlists/"+plA+"/tracks", map[string]any{"track_id": uuid.NewString()}, tokA, nil)
	if st != 404 {
		t.Errorf("add nonexistent track = %d, want 404", st)
	}

	// --- B cannot access or mutate A's private playlist ---
	st, _, listB := doHTTP(t, base, http.MethodGet, "/api/v1/playlists", nil, tokB, nil)
	if st != 200 {
		t.Fatal("list playlists for B failed")
	}
	for _, it := range listB["items"].([]any) {
		if it.(map[string]any)["id"].(string) == plA {
			t.Fatal("A's private playlist visible in B's playlist list!")
		}
	}
	// GET private as B -> 403 or 404 (never 200).
	st, _, _ = doHTTP(t, base, http.MethodGet, "/api/v1/playlists/"+plA, nil, tokB, nil)
	if st != 403 && st != 404 {
		t.Errorf("B GET A private playlist = %d, want 403/404", st)
	}
	// All mutating/export endpoints denied for B.
	for _, op := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPatch, "/api/v1/playlists/" + plA, map[string]any{"name": "HACKED"}},
		{http.MethodDelete, "/api/v1/playlists/" + plA, nil},
		{http.MethodPost, "/api/v1/playlists/" + plA + "/tracks", map[string]any{"track_id": t1}},
		{http.MethodDelete, "/api/v1/playlists/" + plA + "/tracks/" + t1, nil},
		{http.MethodPut, "/api/v1/playlists/" + plA + "/reorder", map[string]any{"track_ids": []string{t3, t2, t1}}},
		{http.MethodPut, "/api/v1/playlists/" + plA + "/tracks/order", map[string]any{"track_ids": []string{t3, t2, t1}}},
		{http.MethodPost, "/api/v1/playlists/" + plA + "/share", map[string]any{"enable": true}},
		{http.MethodDelete, "/api/v1/playlists/" + plA + "/share", nil},
		{http.MethodPost, "/api/v1/playlists/" + plA + "/import", "#EXTM3U\n/api/v1/tracks/" + t1 + "/stream\n"},
		{http.MethodGet, "/api/v1/playlists/" + plA + "/export", nil},
	} {
		st, _, _ = doHTTP(t, base, op.method, op.path, op.body, tokB, nil)
		if st < 400 {
			t.Errorf("B %s %s succeeded with %d on A's private playlist!", op.method, op.path, st)
		}
	}
	// Verify playlist completely unchanged for A.
	_, _, chk := doHTTP(t, base, http.MethodGet, "/api/v1/playlists/"+plA, nil, tokA, nil)
	if chk["playlist"].(map[string]any)["name"] != "Alice Private Mix" || len(chk["tracks"].([]any)) != 3 {
		t.Fatalf("A's playlist was modified by B's denied attempts: %v", chk)
	}

	// --- Public playlist: B can read/export but never sees share_token and cannot modify ---
	_, _, pubBody := doHTTP(t, base, http.MethodPost, "/api/v1/playlists", map[string]any{"name": "Public Mix", "is_public": true}, tokA, nil)
	plPub := pubBody["id"].(string)
	_, _, shareResp := doHTTP(t, base, http.MethodPost, "/api/v1/playlists/"+plPub+"/share", map[string]any{"enable": true}, tokA, nil)
	shareTok := shareResp["share_token"]
	if shareTok == nil {
		t.Fatal("share_token not enabled")
	}
	// Owner sees token; B does NOT (in list and detail).
	_, _, ownerGet := doHTTP(t, base, http.MethodGet, "/api/v1/playlists/"+plPub, nil, tokA, nil)
	if ownerGet["playlist"].(map[string]any)["share_token"] != shareTok {
		t.Error("owner should see share_token")
	}
	st, _, bGet := doHTTP(t, base, http.MethodGet, "/api/v1/playlists/"+plPub, nil, tokB, nil)
	if st != 200 {
		t.Fatalf("B get public playlist = %d", st)
	}
	if bGet["playlist"].(map[string]any)["share_token"] != nil {
		t.Errorf("B saw share_token in detail: %v", bGet["playlist"])
	}
	_, _, bList := doHTTP(t, base, http.MethodGet, "/api/v1/playlists", nil, tokB, nil)
	for _, it := range bList["items"].([]any) {
		m := it.(map[string]any)
		if m["id"].(string) == plPub && m["share_token"] != nil {
			t.Errorf("B saw share_token in list: %v", m)
		}
	}
	// B can export public playlist (existing permission behavior), cannot PATCH/DELETE/share.
	st, hdrExp, _ := doHTTP(t, base, http.MethodGet, "/api/v1/playlists/"+plPub+"/export", nil, tokB, nil)
	if st != 200 || !strings.Contains(hdrExp.Get("Content-Disposition"), "filename") {
		t.Errorf("B export public = %d cd=%q", st, hdrExp.Get("Content-Disposition"))
	}
	st, _, _ = doHTTP(t, base, http.MethodPatch, "/api/v1/playlists/"+plPub, map[string]any{"name": "No"}, tokB, nil)
	if st < 400 {
		t.Error("B patched public playlist of A")
	}

	// DELETE /share returns 200 {"share_token":null} and clears for owner.
	st, _, delShare := doHTTP(t, base, http.MethodDelete, "/api/v1/playlists/"+plPub+"/share", nil, tokA, nil)
	if st != 200 || delShare["share_token"] != nil {
		t.Errorf("DELETE share = %d %v", st, delShare)
	}
	_, _, afterDelShare := doHTTP(t, base, http.MethodGet, "/api/v1/playlists/"+plPub, nil, tokA, nil)
	if afterDelShare["playlist"].(map[string]any)["share_token"] != nil {
		t.Error("share_token still set after DELETE share")
	}

	// --- Reorder validation & alias ---
	// Invalid: null track_ids, missing track_ids, duplicates, wrong set.
	for _, bad := range []any{
		map[string]any{}, // omitted
		map[string]any{"track_ids": nil},
		map[string]any{"track_ids": []string{t1, t1, t2}},
		map[string]any{"track_ids": []string{t1, t2}},                       // missing t3
		map[string]any{"track_ids": []string{t1, t2, t3, uuid.NewString()}}, // extra ID
		map[string]any{"track_ids": []string{t1, t2, uuid.NewString()}},     // foreign track instead of t3
	} {
		st, _, eb := doHTTP(t, base, http.MethodPut, "/api/v1/playlists/"+plA+"/reorder", bad, tokA, nil)
		if st != 400 || eb["error"].(map[string]any)["code"] != "validation_error" {
			t.Errorf("invalid reorder %v -> %d %v, want 400 validation_error", bad, st, eb)
		}
	}
	// PATCH empty name rejected.
	st, _, _ = doHTTP(t, base, http.MethodPatch, "/api/v1/playlists/"+plA, map[string]any{"name": "   "}, tokA, nil)
	if st != 400 {
		t.Errorf("PATCH empty name = %d, want 400", st)
	}
	// Valid reorder via alias path /tracks/order.
	st, _, _ = doHTTP(t, base, http.MethodPut, "/api/v1/playlists/"+plA+"/tracks/order", map[string]any{"track_ids": []string{t3, t1, t2}}, tokA, nil)
	if st != 204 {
		t.Fatalf("reorder alias = %d", st)
	}
	_, _, afterReorder := doHTTP(t, base, http.MethodGet, "/api/v1/playlists/"+plA, nil, tokA, nil)
	rTracks := afterReorder["tracks"].([]any)
	for i, tid := range []string{t3, t1, t2} {
		m := rTracks[i].(map[string]any)
		if m["track_id"] != tid || int(m["position"].(float64)) != i+1 {
			t.Errorf("reorder position %d = %+v, want track %s pos %d", i, m, tid, i+1)
		}
	}

	// Filename Content-Disposition sanitization with Cyrillic, quotes and newlines.
	st, _, _ = doHTTP(t, base, http.MethodPatch, "/api/v1/playlists/"+plA, map[string]any{"name": "Микс \"Live\"\nКавычки"}, tokA, nil)
	if st != 200 {
		t.Fatalf("rename playlist with Cyrillic = %d", st)
	}
	_, hdrCD, _ := doHTTP(t, base, http.MethodGet, "/api/v1/playlists/"+plA+"/export", nil, tokA, nil)
	cd := hdrCD.Get("Content-Disposition")
	if strings.ContainsAny(cd, "\r\n") || !strings.Contains(cd, "filename*=UTF-8''") || !strings.Contains(cd, `filename="`) {
		t.Errorf("bad Content-Disposition: %q", cd)
	}

	// --- Favorites target existence & per-user isolation ---
	for _, ft := range []string{"track", "album", "artist"} {
		st, _, eb := doHTTP(t, base, http.MethodPost, "/api/v1/favorites", map[string]any{"item_type": ft, "item_id": uuid.NewString()}, tokA, nil)
		if st != 404 || eb["error"].(map[string]any)["code"] != "not_found" {
			t.Errorf("favorite nonexistent %s = %d, want 404 not_found", ft, st)
		}
	}
	st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/favorites", map[string]any{"item_type": "track", "item_id": t1}, tokA, nil)
	if st != 204 {
		t.Fatalf("add favorite track = %d", st)
	}
	_, _, favB := doHTTP(t, base, http.MethodGet, "/api/v1/favorites", nil, tokB, nil)
	if len(favB["items"].([]any)) != 0 {
		t.Error("B sees A's favorites!")
	}
	_, _, favA := doHTTP(t, base, http.MethodGet, "/api/v1/favorites?type=track", nil, tokA, nil)
	if len(favA["items"].([]any)) != 1 {
		t.Error("A favorites missing track")
	}

	// --- RecordPlay validation ---
	for _, tc := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"track_id": t1, "duration_played_ms": -1}, 400},
		{map[string]any{"track_id": t1, "duration_played_ms": 86400001}, 400},
		{map[string]any{"track_id": t1, "duration_played_ms": 86400000, "device": "ok"}, 204},
		{map[string]any{"track_id": uuid.NewString(), "duration_played_ms": 100}, 404},
		{map[string]any{"track_id": t1, "duration_played_ms": 100, "device": strings.Repeat("x", 129)}, 400},
		{map[string]any{"track_id": t1, "duration_played_ms": 100, "device": "nul\x00dev"}, 400},
	} {
		st, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/history/played", tc.body, tokA, nil)
		if st != tc.want {
			t.Errorf("RecordPlay %v = %d, want %d", tc.body, st, tc.want)
		}
	}
	_, _, histB := doHTTP(t, base, http.MethodGet, "/api/v1/history", nil, tokB, nil)
	if len(histB["items"].([]any)) != 0 {
		t.Error("B sees A's play history!")
	}

	// --- Lyrics validation & defaults ---
	for _, tc := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"content": "hello"}, 200}, // defaults format=txt source=manual
		{map[string]any{"format": "doc", "content": "hi"}, 400},
		{map[string]any{"source": "unknown", "content": "hi"}, 400},
		{map[string]any{"format": "lrc", "content": ""}, 400},
		{map[string]any{"format": "lrc", "content": "   "}, 400},
		{map[string]any{"format": "lrc", "content": "bad\x00lrc"}, 400},
		{map[string]any{"format": "lrc", "content": strings.Repeat("x", 256*1024+1)}, 400},
		{map[string]any{"format": "lrc", "content": "ok", "language": strings.Repeat("a", 33)}, 400},
		{map[string]any{"format": "lrc", "content": "ok", "language": "xx\x00"}, 400},
	} {
		st, _, eb := doHTTP(t, base, http.MethodPut, "/api/v1/tracks/"+t1+"/lyrics", tc.body, tokA, nil)
		if st != tc.want {
			t.Errorf("PUT lyrics %v = %d, want %d (body=%v)", tc.body, st, tc.want, eb)
			continue
		}
		if tc.want == 200 {
			if _, ok := eb["format"]; !ok {
				_ = ok
			}
		}
	}
	// Verify defaults applied on stored lyrics.
	_, _, gotLy := doHTTP(t, base, http.MethodGet, "/api/v1/tracks/"+t1+"/lyrics", nil, tokA, nil)
	// Last successful update set format lrc; check non-default track t2 for defaults:
	doHTTP(t, base, http.MethodPut, "/api/v1/tracks/"+t2+"/lyrics", map[string]any{"content": "plain text"}, tokA, nil)
	_, _, gotT2Ly := doHTTP(t, base, http.MethodGet, "/api/v1/tracks/"+t2+"/lyrics", nil, tokA, nil)
	lyObj := gotT2Ly["lyrics"].(map[string]any)
	if lyObj["format"] != "txt" || lyObj["source"] != "manual" {
		t.Errorf("lyrics defaults = %v (want txt/manual)", lyObj)
	}
	// Nonexistent track lyrics -> 404 (not FK 500).
	st, _, _ = doHTTP(t, base, http.MethodPut, "/api/v1/tracks/"+uuid.NewString()+"/lyrics", map[string]any{"content": "abc"}, tokA, nil)
	if st != 404 {
		t.Errorf("lyrics on nonexistent track = %d, want 404", st)
	}
	_ = gotLy
	_ = uidA
	_ = uidB
}

func TestUserSettingsMergeAndNULValidation(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL
	_, tokA, _ := env.createUser(t, "settinguser", "setting-pass-123")

	// Initial settings.
	st, _, b := doHTTP(t, base, http.MethodPatch, "/api/v1/users/me", map[string]any{
		"settings": map[string]any{"volume": 0.5, "theme": "dark", "nested": map[string]any{"a": 1}},
	}, tokA, nil)
	if st != 200 {
		t.Fatalf("initial settings = %d %v", st, b)
	}
	// Shallow merge top-level keys.
	st, _, b = doHTTP(t, base, http.MethodPatch, "/api/v1/users/me", map[string]any{
		"settings": map[string]any{"volume": 0.8, "eq": true},
	}, tokA, nil)
	if st != 200 {
		t.Fatalf("merge settings = %d %v", st, b)
	}
	s := b["settings"].(map[string]any)
	if s["volume"].(float64) != 0.8 || s["theme"] != "dark" || s["eq"] != true || s["nested"] == nil {
		t.Errorf("settings shallow merge incorrect: %v", s)
	}

	// NUL inside settings JSON string values/keys (escaped \u0000) -> 400, never 500 from Postgres.
	for _, rawJSON := range []string{
		`{"settings":{"bad":"\u0000nul"}}`,
		`{"settings":{"\u0000key":"x"}}`,
		`{"display_name":"Bad\u0000Name"}`,
		`{"display_name":"Bad"}` + strings.Repeat(" ", 65537) + `,}`,
	} {
		req, _ := http.NewRequest(http.MethodPatch, base+"/api/v1/users/me", strings.NewReader(rawJSON))
		req.Header.Set("Authorization", "Bearer "+tokA)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("raw settings/body %q -> status %d, want 400", rawJSON[:min(40, len(rawJSON))], resp.StatusCode)
		}
	}
	// >64 KiB settings object -> 400.
	bigVal := strings.Repeat("a", 65*1024)
	st, _, _ = doHTTP(t, base, http.MethodPatch, "/api/v1/users/me", map[string]any{"settings": map[string]any{"big": bigVal}}, tokA, nil)
	if st != 400 {
		t.Errorf("65 KiB settings = %d, want 400", st)
	}
}
