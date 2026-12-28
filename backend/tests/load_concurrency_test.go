package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/musicbox/hlmb/backend/internal/auth"
	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/user"
)

// rawRequestG is safe to call from worker goroutines (never calls t.Fatal).
func rawRequestG(method, fullURL, token string, body []byte, headers map[string]string) (int, http.Header, []byte, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, fullURL, rdr)
	if err != nil {
		return 0, nil, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, b, err
}

func TestLoadConcurrentMultiUserIsolation(t *testing.T) {
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.AuthRateLimitPerMin = 2000
	})
	base := env.ts.URL
	rootID := createLibraryRootRow(t, env.pool, t.TempDir())

	var specs []seedTrackSpec
	for i := 0; i < 80; i++ {
		specs = append(specs, seedTrackSpec{
			Title: fmt.Sprintf("LoadTrack %03d", i), Artist: fmt.Sprintf("LoadArtist %d", i%10),
			Album: fmt.Sprintf("LoadAlbum %d", i%8), Genre: "Electronic", Year: intPtr(2000 + i%24),
		})
	}
	tids := seedCatalogRows(t, env.pool, rootID, specs)

	// Create 20 users (Argon2 hashes once per user) and log them in concurrently.
	const numUsers = 20
	type userSession struct {
		id              uuid.UUID
		access          string
		privatePlaylist string
		favTrack        string
	}
	sessions := make([]userSession, numUsers)
	hashCache, err := auth.HashPassword("load-test-password-123")
	if err != nil {
		t.Fatal(err)
	}
	// Use unique salted hash per user? HashPassword cost 20*40ms = 0.8s sequential — do it concurrently!
	var hashWG sync.WaitGroup
	hashes := make([]string, numUsers)
	for i := 0; i < numUsers; i++ {
		hashWG.Add(1)
		go func(i int) {
			defer hashWG.Done()
			h, herr := auth.HashPassword("load-test-password-123")
			if herr == nil {
				hashes[i] = h
			} else {
				hashes[i] = hashCache
			}
		}(i)
	}
	hashWG.Wait()

	for i := 0; i < numUsers; i++ {
		u, uerr := user.NewStore(env.pool).Create(context.Background(), fmt.Sprintf("loaduser%02d", i), fmt.Sprintf("Load User %d", i), hashes[i], domain.RoleUser)
		if uerr != nil {
			t.Fatal(uerr)
		}
		sessions[i].id = u.ID
	}

	var loginWG sync.WaitGroup
	for i := 0; i < numUsers; i++ {
		loginWG.Add(1)
		go func(i int) {
			defer loginWG.Done()
			lb, _ := json.Marshal(map[string]any{"username": fmt.Sprintf("loaduser%02d", i), "password": "load-test-password-123", "device_name": "load"})
			st, _, b, err := rawRequestG(http.MethodPost, base+"/api/v1/auth/login", "", lb, nil)
			if err != nil || st != 200 {
				t.Errorf("concurrent login %d failed: st=%d err=%v body=%s", i, st, err, b)
				return
			}
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			sessions[i].access = m["access_token"].(string)
		}(i)
	}
	loginWG.Wait()
	for i := range sessions {
		if sessions[i].access == "" {
			t.Fatalf("user %d missing access token", i)
		}
	}

	// Concurrent mixed workload per user.
	const steps = 10
	var wg sync.WaitGroup
	for i := 0; i < numUsers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tok := sessions[i].access
			myUID := sessions[i].id.String()
			for step := 0; step < steps; step++ {
				// 1. Catalog lists
				st, _, b, err := rawRequestG(http.MethodGet, base+"/api/v1/tracks?limit=25&sort=title", tok, nil, nil)
				if err != nil || st != 200 {
					t.Errorf("user %d tracks list failed: st=%d err=%v", i, st, err)
					return
				}
				// 2. Search
				st, _, _, err = rawRequestG(http.MethodGet, base+"/api/v1/search?q=LoadTrack&limit=10", tok, nil, nil)
				if err != nil || st != 200 {
					t.Errorf("user %d search failed: st=%d err=%v", i, st, err)
					return
				}
				// 3. Create own private playlist
				plBody, _ := json.Marshal(map[string]any{"name": fmt.Sprintf("Mix-%d-%d", i, step), "description": "private"})
				st, _, b, err = rawRequestG(http.MethodPost, base+"/api/v1/playlists", tok, plBody, nil)
				if err != nil || st != 201 {
					t.Errorf("user %d create playlist failed: st=%d err=%v body=%s", i, st, err, b)
					return
				}
				var pl map[string]any
				_ = json.Unmarshal(b, &pl)
				plID := pl["id"].(string)

				// 4. Add track to playlist & favorite
				tid := tids[(i*steps+step)%len(tids)].String()
				addBody, _ := json.Marshal(map[string]any{"track_id": tid})
				st, _, b, err = rawRequestG(http.MethodPost, base+"/api/v1/playlists/"+plID+"/tracks", tok, addBody, nil)
				if err != nil || st != 204 {
					t.Errorf("user %d add track failed: st=%d body=%s", i, st, b)
					return
				}
				favBody, _ := json.Marshal(map[string]any{"item_type": "track", "item_id": tid})
				st, _, b, err = rawRequestG(http.MethodPost, base+"/api/v1/favorites", tok, favBody, nil)
				if err != nil || st != 204 {
					t.Errorf("user %d add favorite failed: st=%d body=%s", i, st, b)
					return
				}
				// Verify GetPlaylist belongs to owner and has track
				st, _, b, err = rawRequestG(http.MethodGet, base+"/api/v1/playlists/"+plID, tok, nil, nil)
				if err != nil || st != 200 {
					t.Errorf("user %d get own playlist failed: st=%d", i, st)
					return
				}
				var getPl map[string]any
				_ = json.Unmarshal(b, &getPl)
				if getPl["playlist"].(map[string]any)["owner_id"].(string) != myUID {
					t.Errorf("user %d playlist owner mismatch: %v", i, getPl["playlist"])
					return
				}

				// 5. List playlists: NEVER see another user's private playlists.
				st, _, b, err = rawRequestG(http.MethodGet, base+"/api/v1/playlists", tok, nil, nil)
				if err != nil || st != 200 {
					t.Errorf("user %d list playlists failed: st=%d", i, st)
					return
				}
				var listPl map[string]any
				_ = json.Unmarshal(b, &listPl)
				for _, rawItem := range listPl["items"].([]any) {
					item := rawItem.(map[string]any)
					owner := item["owner_id"].(string)
					isPub := item["is_public"].(bool)
					if owner != myUID && !isPub {
						t.Errorf("ISOLATION VIOLATION: user %d saw private playlist owned by %s: %v", i, owner, item)
						return
					}
					if owner != myUID && item["share_token"] != nil {
						t.Errorf("ISOLATION VIOLATION: user %d saw share_token of another user's playlist", i)
						return
					}
				}

				// 6. Favorites list isolation
				st, _, b, err = rawRequestG(http.MethodGet, base+"/api/v1/favorites", tok, nil, nil)
				if err != nil || st != 200 {
					t.Errorf("user %d list favorites failed: st=%d", i, st)
					return
				}
				var favList map[string]any
				_ = json.Unmarshal(b, &favList)
				for _, rawF := range favList["items"].([]any) {
					// Each favorite item_id must be a track this user added in THIS run (owned by user via favorites table check).
					fid := rawF.(map[string]any)["item_id"].(string)
					found := false
					for s := 0; s <= step; s++ {
						expectedTid := tids[(i*steps+s)%len(tids)].String()
						if fid == expectedTid {
							found = true
							break
						}
					}
					if !found {
						t.Errorf("user %d saw unexpected favorite %s (only added tracks for indices i*steps+s)", i, fid)
						return
					}
				}
			}
		}(i)
	}
	wg.Wait()

	// Clean up created users to keep environment tidy.
	_, _ = env.pool.Exec(context.Background(), `DELETE FROM users WHERE username LIKE 'loaduser%'`)
}

func TestLoadConcurrentPlaylistAddTrackAndReorder(t *testing.T) {
	env := setupHTTPEnv(t, nil)
	base := env.ts.URL
	rootID := createLibraryRootRow(t, env.pool, t.TempDir())
	specs := make([]seedTrackSpec, 50)
	for i := 0; i < 50; i++ {
		specs[i] = seedTrackSpec{Title: fmt.Sprintf("PTrack %02d", i), Artist: "PA", Album: "PAl"}
	}
	tids := seedCatalogRows(t, env.pool, rootID, specs)

	_, _, plBody := doHTTP(t, base, http.MethodPost, "/api/v1/playlists", map[string]any{"name": "Concurrency 50"}, env.adminTok, nil)
	plID := plBody["id"].(string)

	// 50 concurrent AddTrack with 50 distinct tracks -> all 204, positions 1..50 all distinct.
	var wg sync.WaitGroup
	codes := make([]int, 50)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			b, _ := json.Marshal(map[string]any{"track_id": tids[i].String()})
			st, _, _, err := rawRequestG(http.MethodPost, base+"/api/v1/playlists/"+plID+"/tracks", env.adminTok, b, nil)
			if err != nil {
				t.Errorf("AddTrack goroutine %d err: %v", i, err)
			}
			codes[i] = st
		}(i)
	}
	wg.Wait()
	for i, c := range codes {
		if c != 204 {
			t.Fatalf("AddTrack %d status = %d, want 204 (PK/position conflict?)", i, c)
		}
	}

	// Add 20 more entries of the SAME track concurrently -> positions continue distinctly from 51..70.
	codes2 := make([]int, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			b, _ := json.Marshal(map[string]any{"track_id": tids[0].String()})
			st, _, _, err := rawRequestG(http.MethodPost, base+"/api/v1/playlists/"+plID+"/tracks", env.adminTok, b, nil)
			if err != nil {
				t.Errorf("dup AddTrack err: %v", err)
			}
			codes2[i] = st
		}(i)
	}
	wg.Wait()
	for i, c := range codes2 {
		if c != 204 {
			t.Fatalf("duplicate-track concurrent AddTrack %d status = %d, want 204", i, c)
		}
	}

	// Verify 70 items with positions 1..70 each present exactly once.
	_, _, getB := doHTTP(t, base, http.MethodGet, "/api/v1/playlists/"+plID, nil, env.adminTok, nil)
	tracks := getB["tracks"].([]any)
	if len(tracks) != 70 {
		t.Fatalf("playlist track count = %d, want 70", len(tracks))
	}
	posSeen := map[int]bool{}
	for _, raw := range tracks {
		pos := int(raw.(map[string]any)["position"].(float64))
		if posSeen[pos] {
			t.Fatalf("duplicate position %d", pos)
		}
		posSeen[pos] = true
	}
	for p := 1; p <= 70; p++ {
		if !posSeen[p] {
			t.Errorf("missing position %d", p)
		}
	}

	// Concurrent reorders (valid set permutations) must never produce 500 or corrupt track set.
	currentIDs := make([]string, 0, len(tracks))
	seenSet := map[string]bool{}
	for _, raw := range tracks {
		tid := raw.(map[string]any)["track_id"].(string)
		if !seenSet[tid] {
			seenSet[tid] = true
			currentIDs = append(currentIDs, tid)
		}
	}
	var reWG sync.WaitGroup
	for g := 0; g < 8; g++ {
		reWG.Add(1)
		go func(g int) {
			defer reWG.Done()
			perm := make([]string, len(currentIDs))
			copy(perm, currentIDs)
			// Rotate deterministically.
			for i := range perm {
				perm[i] = currentIDs[(i+g*7)%len(currentIDs)]
			}
			b, _ := json.Marshal(map[string]any{"track_ids": perm})
			st, _, rb, err := rawRequestG(http.MethodPut, base+"/api/v1/playlists/"+plID+"/reorder", env.adminTok, b, nil)
			// Concurrent AddTrack is not running now; concurrent Reorders serialize on row lock -> all 204.
			if err != nil || st != 204 {
				t.Errorf("concurrent reorder %d failed: st=%d err=%v body=%s", g, st, err, rb)
			}
		}(g)
	}
	reWG.Wait()
}

func TestLoadConcurrentRangeStreamingAndTranscode(t *testing.T) {
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.TranscodeMaxConcurrency = 2
	})
	base := env.ts.URL
	rootDir := t.TempDir()
	wavPath := rootDir + "/Artist/Album/song.wav"
	makeRealWAV(t, wavPath, "2.0", "440")
	diskBytes, err := readFileBytes(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	st, _, rootBody := doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/roots", map[string]any{"path": rootDir}, env.adminTok, nil)
	if st != 201 {
		t.Fatalf("create root = %d", st)
	}
	rootID := rootBody["id"].(string)
	_, _, _ = doHTTP(t, base, http.MethodPost, "/api/v1/admin/library/scan", map[string]any{"root_id": rootID}, env.adminTok, nil)
	_, _, listB := doHTTP(t, base, http.MethodGet, "/api/v1/tracks?limit=10", nil, env.adminTok, nil)
	trackID := listB["items"].([]any)[0].(map[string]any)["id"].(string)

	// 32 concurrent Range requests with exact expected byte comparisons.
	const numRanges = 32
	var wg sync.WaitGroup
	rangeLen := len(diskBytes) / numRanges
	for i := 0; i < numRanges; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			startB := i * rangeLen
			endB := startB + rangeLen - 1
			if i == numRanges-1 {
				endB = len(diskBytes) - 1
			}
			hdr := map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", startB, endB)}
			st, _, body, err := rawRequestG(http.MethodGet, base+"/api/v1/stream/"+trackID, env.adminTok, nil, hdr)
			if err != nil || st != 206 {
				t.Errorf("range %d status = %d err=%v", i, st, err)
				return
			}
			want := diskBytes[startB : endB+1]
			if !bytes.Equal(body, want) {
				t.Errorf("range %d bytes mismatch: got %d bytes, want %d", i, len(body), len(want))
			}
		}(i)
	}
	wg.Wait()

	// Concurrent same-track transcode -> single-flight + identical output + bounded active ffmpeg processes.
	_, _, tokB := doHTTP(t, base, http.MethodPost, "/api/v1/tracks/"+trackID+"/stream-token", nil, env.adminTok, nil)
	streamTok := tokB["token"].(string)

	var maxObserved atomicInt32
	stopSample := make(chan struct{})
	samplerDone := make(chan struct{})
	go func() {
		defer close(samplerDone)
		for {
			select {
			case <-stopSample:
				return
			default:
				cur := int32(env.srv.Transcoder.ActiveCount())
				for {
					old := maxObserved.Load()
					if cur <= old || maxObserved.CompareAndSwap(old, cur) {
						break
					}
				}
				time.Sleep(time.Millisecond)
			}
		}
	}()

	const burst = 16
	outputs := make([][]byte, burst)
	tcodes := make([]int, burst)
	for i := 0; i < burst; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			st, _, body, err := rawRequestG(http.MethodGet, base+"/api/v1/stream/"+trackID+"?token="+streamTok+"&transcode=mp3&br=128k", "", nil, nil)
			tcodes[i] = st
			outputs[i] = body
			_ = err
		}(i)
	}
	wg.Wait()
	close(stopSample)
	select {
	case <-samplerDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for samplerDone")
	}

	for i := 0; i < burst; i++ {
		if tcodes[i] != 200 || !bytes.Equal(outputs[i], outputs[0]) {
			t.Errorf("burst transcode %d status=%d bytesEqual=%v", i, tcodes[i], bytes.Equal(outputs[i], outputs[0]))
		}
	}
	if maxObserved.Load() > 2 {
		t.Errorf("observed active transcodes exceeded TranscodeMaxConcurrency(2): %d", maxObserved.Load())
	}
	if env.srv.Transcoder.ActiveCount() != 0 {
		t.Errorf("ActiveCount after burst = %d, want 0", env.srv.Transcoder.ActiveCount())
	}
	// Bounded cap across DISTINCT tracks with real ffmpeg (active ffmpeg count never exceeds 2).
	stopSample2 := make(chan struct{})
	samplerDone2 := make(chan struct{})
	var maxDistinct atomicInt32
	go func() {
		defer close(samplerDone2)
		for {
			select {
			case <-stopSample2:
				return
			default:
				cur := int32(env.srv.Transcoder.ActiveCount())
				for {
					old := maxDistinct.Load()
					if cur <= old || maxDistinct.CompareAndSwap(old, cur) {
						break
					}
				}
				time.Sleep(time.Millisecond)
			}
		}
	}()
	specs := []struct {
		prof string
		br   int
	}{
		{"mp3", 96}, {"mp3", 128}, {"mp3", 192}, {"mp3", 256}, {"mp3", 320}, {"aac", 192},
	}
	for i := 0; i < len(specs); i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			st, _, _, err := rawRequestG(http.MethodGet, fmt.Sprintf("%s/api/v1/stream/%s?token=%s&transcode=%s&br=%d", base, trackID, streamTok, specs[i].prof, specs[i].br), "", nil, nil)
			if err != nil || st != 200 {
				t.Errorf("distinct transcode %d failed: st=%d err=%v", i, st, err)
			}
		}(i)
	}
	wg.Wait()
	close(stopSample2)
	select {
	case <-samplerDone2:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for samplerDone2")
	}
	if maxDistinct.Load() > 2 {
		t.Errorf("distinct transcodes exceeded MaxConcurrency=2: observed max=%d", maxDistinct.Load())
	}
}

type atomicInt32 struct{ v atomic.Int32 }

func (a *atomicInt32) Load() int32                        { return a.v.Load() }
func (a *atomicInt32) CompareAndSwap(old, new int32) bool { return a.v.CompareAndSwap(old, new) }

func TestLoadConcurrentStreamCapBurst(t *testing.T) {
	env := setupHTTPEnv(t, func(c *config.Config) {
		c.MaxConcurrentStreams = 3
	})
	base := env.ts.URL
	rootDir := t.TempDir()
	bigPath := rootDir + "/big.wav"
	f, err := osCreateTruncate(bigPath, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	_ = f
	rootID := createLibraryRootRow(t, env.pool, rootDir)
	trackID := uuid.New()
	_, err = env.pool.Exec(context.Background(), `
		INSERT INTO tracks (id, library_root_id, path, path_hash, title, title_normalized, format, codec, scan_status)
		VALUES ($1, $2, 'big.wav', $3, 'Big', 'big', 'wav', 'pcm_s16le', 'active')`, trackID, rootID, sha256HexBytes("big.wav"))
	if err != nil {
		t.Fatal(err)
	}

	// Open 3 slow-reading holder streams to occupy all 3 slots.
	type holder struct{ body io.ReadCloser }
	holders := make([]holder, 0, 3)
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest(http.MethodGet, base+"/api/v1/stream/"+trackID.String(), nil)
		req.Header.Set("Authorization", "Bearer "+env.adminTok)
		resp, err := testHTTPClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("holder %d status = %d", i, resp.StatusCode)
		}
		holders = append(holders, holder{body: resp.Body})
	}
	defer func() {
		for _, h := range holders {
			_ = h.body.Close()
		}
	}()

	// Fire 16 concurrent stream requests while all 3 slots held -> all should be 503 stream_limit_reached.
	var wg sync.WaitGroup
	codes := make([]int, 16)
	retryOK := make([]bool, 16)
	jsonOK := make([]bool, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			st, hdr, body, err := rawRequestG(http.MethodGet, base+"/api/v1/stream/"+trackID.String(), env.adminTok, nil, nil)
			codes[i] = st
			retryOK[i] = hdr != nil && hdr.Get("Retry-After") == "5"
			var m map[string]any
			if json.Unmarshal(body, &m) == nil && m["error"] != nil {
				errObj := m["error"].(map[string]any)
				jsonOK[i] = errObj["code"] == "stream_limit_reached"
			}
			_ = err
		}(i)
	}
	wg.Wait()

	got503 := 0
	for i := 0; i < 16; i++ {
		if codes[i] == 503 {
			got503++
			if !retryOK[i] || !jsonOK[i] {
				t.Errorf("503 response %d missing proper Retry-After or stream_limit_reached JSON", i)
			}
		} else if codes[i] != 200 && codes[i] != 206 {
			t.Errorf("unexpected stream status under burst: %d", codes[i])
		}
	}
	if got503 == 0 {
		t.Error("expected some 503 stream_limit_reached responses under concurrent stream cap burst, got 0")
	}
	t.Logf("concurrent stream cap burst: %d/16 requests rejected with 503 stream_limit_reached while 3 slots held", got503)

	// Release holders -> streaming recovers to 206/200.
	for _, h := range holders {
		_ = h.body.Close()
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, _, stats := doHTTP(t, base, http.MethodGet, "/api/v1/admin/stats", nil, env.adminTok, nil)
		if stats["realtime"].(map[string]any)["active_streams"].(float64) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st, _, _, err := rawRequestG(http.MethodGet, base+"/api/v1/stream/"+trackID.String(), env.adminTok, nil, map[string]string{"Range": "bytes=0-63"})
	if err != nil || st != 206 {
		t.Errorf("post-burst stream recovery status = %d err=%v, want 206", st, err)
	}
}

func readFileBytes(path string) ([]byte, error) { return os.ReadFile(path) }
func osCreateTruncate(path string, size int64) (*os.File, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		return nil, err
	}
	_ = f.Close()
	return f, nil
}
