package library

import (
	"context"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/musicbox/hlmb/backend/internal/metadata"
)

// FileState is the previously scanned state of a file on disk.
type FileState struct {
	ID         uuid.UUID
	Mtime      time.Time
	Size       int64
	Overrides  []byte
	ScanStatus string
}

// UpsertResult summarizes one persisted track.
type UpsertResult struct {
	TrackID uuid.UUID
	Added   bool
	Cover   string
}

// TrackUpsert is one file's extracted metadata queued for batch upsert.
type TrackUpsert struct {
	Rel       string
	Info      *metadata.Info
	FileSize  int64
	Mtime     time.Time
	CoverFile string
}

type preparedUpsert struct {
	item            TrackUpsert
	rel             string
	hash            []byte
	info            metadata.Info
	hexHash         string
	primaryArtist   string
	primaryNorm     string
	featuredNames   []string
	featuredNorms   []string
	albumArtistName string
	albumArtistNorm string
	albumTitle      string
	albumNorm       string
	genre           string
	searchText      string
	trackID         uuid.UUID
	primaryID       uuid.UUID
	featuredIDs     []uuid.UUID
	albumArtistID   uuid.UUID
	albumID         uuid.UUID
	known           bool
}

func (s *Store) LoadFileStates(ctx context.Context, rootID uuid.UUID) (map[string]FileState, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, encode(path_hash, 'hex'), mtime, file_size, metadata_override, scan_status
		FROM tracks WHERE library_root_id = $1
	`, rootID)
	if err != nil {
		return nil, fmt.Errorf("load file states: %w", err)
	}
	defer rows.Close()
	out := make(map[string]FileState)
	for rows.Next() {
		var st FileState
		var hash string
		var mtime *time.Time
		if err := rows.Scan(&st.ID, &hash, &mtime, &st.Size, &st.Overrides, &st.ScanStatus); err != nil {
			return nil, fmt.Errorf("scan file state: %w", err)
		}
		if mtime != nil {
			st.Mtime = *mtime
		}
		out[hash] = st
	}
	return out, rows.Err()
}

// LoadFileStatesByHashes loads only the tracks matching the given relative paths' hex SHA-256 hashes.
// Used by incremental/file-event/single-file scans so they never load the entire root's tracks into RAM.
func (s *Store) LoadFileStatesByHashes(ctx context.Context, rootID uuid.UUID, hexHashes []string) (map[string]FileState, error) {
	out := make(map[string]FileState, len(hexHashes))
	if len(hexHashes) == 0 {
		return out, nil
	}
	const chunk = 5000
	for start := 0; start < len(hexHashes); start += chunk {
		end := start + chunk
		if end > len(hexHashes) {
			end = len(hexHashes)
		}
		part := hexHashes[start:end]
		buf := make([]byte, 32*len(part))
		args := make([][]byte, len(part))
		valid := 0
		for _, h := range part {
			if len(h) != 64 {
				continue
			}
			dst := buf[valid*32 : (valid+1)*32]
			n, err := hex.Decode(dst, []byte(h))
			if err != nil || n != 32 {
				continue
			}
			args[valid] = dst
			valid++
		}
		if valid == 0 {
			continue
		}
		args = args[:valid]
		rows, err := s.pool.Query(ctx, `
			SELECT id, encode(path_hash, 'hex'), mtime, file_size, metadata_override, scan_status
			FROM tracks WHERE library_root_id = $1 AND path_hash = ANY($2::bytea[])
		`, rootID, args)
		if err != nil {
			return nil, fmt.Errorf("load file states by hashes: %w", err)
		}
		for rows.Next() {
			var st FileState
			var hash string
			var mtime *time.Time
			if err := rows.Scan(&st.ID, &hash, &mtime, &st.Size, &st.Overrides, &st.ScanStatus); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan file state by hash: %w", err)
			}
			if mtime != nil {
				st.Mtime = *mtime
			}
			out[hash] = st
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// UpsertTrack atomically upserts artists, album, track and track-artist links (single-item wrapper over UpsertTrackBatch).
func (s *Store) UpsertTrack(ctx context.Context, rootID uuid.UUID, rel string, info *metadata.Info,
	fileSize int64, mtime time.Time, coverFile string, existing map[string]FileState) (UpsertResult, error) {
	res, err := s.UpsertTrackBatch(ctx, rootID, []TrackUpsert{{
		Rel: rel, Info: info, FileSize: fileSize, Mtime: mtime, CoverFile: coverFile,
	}}, existing)
	if err != nil {
		return UpsertResult{}, err
	}
	return res[0], nil
}

// UpsertTrackBatch applies tracks in one transaction using set-based unnest array statements.
// Artists and albums are deduplicated, inserted only when missing (no dead-tuple updates on existing rows),
// and multi-artist tracks link the primary artist as role 'main' and additional artists as 'featured'
// (plus 'album_artist' role when album artist differs from primary artist). Featured and alternative titles
// are included in search_text so full-text search finds them. User metadata_override fields always win.
// The caller must serialize access to `existing`; it is updated in place after commit.
func (s *Store) UpsertTrackBatch(ctx context.Context, rootID uuid.UUID, items []TrackUpsert, existing map[string]FileState) ([]UpsertResult, error) {
	if len(items) == 0 {
		return []UpsertResult{}, nil
	}
	prep := make([]*preparedUpsert, len(items))
	artistMap := map[string]string{} // normalized -> display name

	for i, it := range items {
		if it.Info == nil {
			return nil, fmt.Errorf("nil metadata.Info for %q", it.Rel)
		}
		infoCopy := *it.Info
		infoCopy.Title = cleanDBText(infoCopy.Title, 1024)
		infoCopy.Artist = cleanDBText(infoCopy.Artist, 1024)
		infoCopy.Album = cleanDBText(infoCopy.Album, 1024)
		infoCopy.AlbumArtist = cleanDBText(infoCopy.AlbumArtist, 1024)
		infoCopy.Genre = cleanDBText(infoCopy.Genre, 256)
		infoCopy.ISRC = cleanDBText(infoCopy.ISRC, 64)
		infoCopy.Codec = cleanDBText(infoCopy.Codec, 64)
		infoCopy.Format = cleanDBText(infoCopy.Format, 64)
		infoCopy.AltTitle = cleanDBText(infoCopy.AltTitle, 1024)
		infoCopy.SortTitle = cleanDBText(infoCopy.SortTitle, 1024)

		rel := cleanDBText(it.Rel, 4096)
		hash := PathHash(rel)
		hexHash := hex.EncodeToString(hash)
		prev, known := existing[hexHash]
		if known {
			applyOverrides(&infoCopy, prev.Overrides)
		}

		// Build ordered artist list: primary + additional tag artists (overrides replace Artists list in applyOverrides).
		var rawArtists []string
		rawArtists = append(rawArtists, infoCopy.Artists...)
		if len(rawArtists) == 0 || cleanDBText(infoCopy.Artist, 1024) != "" {
			// Ensure info.Artist is first; drop any duplicates by normalized key.
			ordered := make([]string, 0, len(rawArtists)+1)
			if a := cleanDBText(infoCopy.Artist, 1024); a != "" {
				ordered = append(ordered, a)
			}
			ordered = append(ordered, rawArtists...)
			rawArtists = ordered
		}
		var mainNames, mainNorms []string
		seenNorm := map[string]bool{}
		for _, a := range rawArtists {
			a = cleanDBText(a, 1024)
			if a == "" {
				continue
			}
			norm := metadata.Normalize(a)
			if norm == "" || seenNorm[norm] {
				continue
			}
			seenNorm[norm] = true
			mainNames = append(mainNames, a)
			mainNorms = append(mainNorms, norm)
		}
		if len(mainNames) == 0 {
			mainNames = []string{"Unknown Artist"}
			mainNorms = []string{"unknown artist"}
		}

		primaryName := mainNames[0]
		albumArtistName := infoCopy.AlbumArtist
		if albumArtistName == "" {
			if infoCopy.Compilation {
				albumArtistName = "Various Artists"
			} else {
				albumArtistName = primaryName
			}
		}
		albumTitle := infoCopy.Album
		if albumTitle == "" {
			albumTitle = "Unknown Album"
		}

		p := &preparedUpsert{
			item:            it,
			rel:             rel,
			hash:            hash,
			info:            infoCopy,
			hexHash:         hexHash,
			primaryArtist:   primaryName,
			primaryNorm:     mainNorms[0],
			albumArtistName: albumArtistName,
			albumArtistNorm: metadata.Normalize(albumArtistName),
			albumTitle:      albumTitle,
			albumNorm:       metadata.Normalize(albumTitle),
			genre:           infoCopy.Genre,
			known:           known,
		}
		if p.albumArtistNorm == "" {
			p.albumArtistNorm = p.primaryNorm
		}
		for j := 1; j < len(mainNames); j++ {
			p.featuredNames = append(p.featuredNames, mainNames[j])
			p.featuredNorms = append(p.featuredNorms, mainNorms[j])
		}
		if p.known {
			p.trackID = prev.ID
		} else {
			p.trackID = uuid.New()
		}
		// Search text covers alternative/sort titles, all collaborating artists and album artist so
		// searches by any of them find this track via the search_vector GIN index.
		searchParts := []string{p.info.Title, albumTitle, primaryName, albumArtistName}
		if p.info.AltTitle != "" {
			searchParts = append(searchParts, p.info.AltTitle)
		}
		if p.info.SortTitle != "" {
			searchParts = append(searchParts, p.info.SortTitle)
		}
		searchParts = append(searchParts, p.featuredNames...)
		if p.info.ISRC != "" {
			searchParts = append(searchParts, p.info.ISRC)
		}
		p.searchText = strings.Join(searchParts, " ")

		prep[i] = p
		if _, ok := artistMap[p.primaryNorm]; !ok {
			artistMap[p.primaryNorm] = p.primaryArtist
		}
		for j, fn := range p.featuredNorms {
			if _, ok := artistMap[fn]; !ok {
				artistMap[fn] = p.featuredNames[j]
			}
		}
		if _, ok := artistMap[p.albumArtistNorm]; !ok {
			artistMap[p.albumArtistNorm] = p.albumArtistName
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin batch upsert: %w", err)
	}
	defer tx.Rollback(ctx)

	// 1. Artists: SELECT existing -> INSERT only missing (ON CONFLICT DO NOTHING, no dead tuples) -> SELECT missing.
	artistNorms := make([]string, 0, len(artistMap))
	for norm := range artistMap {
		artistNorms = append(artistNorms, norm)
	}
	sort.Strings(artistNorms)
	artistIDs := make(map[string]uuid.UUID, len(artistNorms))
	if len(artistNorms) > 0 {
		rows, err := tx.Query(ctx, `SELECT id, name_normalized FROM artists WHERE name_normalized = ANY($1::text[])`, artistNorms)
		if err != nil {
			return nil, fmt.Errorf("select artists: %w", err)
		}
		for rows.Next() {
			var id uuid.UUID
			var norm string
			if err := rows.Scan(&id, &norm); err != nil {
				rows.Close()
				return nil, err
			}
			artistIDs[norm] = id
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		var missingNorms, missingNames []string
		for _, norm := range artistNorms {
			if _, ok := artistIDs[norm]; !ok {
				missingNorms = append(missingNorms, norm)
				missingNames = append(missingNames, artistMap[norm])
			}
		}
		if len(missingNorms) > 0 {
			ids := make([]uuid.UUID, len(missingNorms))
			for j := range ids {
				ids[j] = uuid.New()
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO artists (id, name, name_normalized, sort_name)
				SELECT u.id, u.name, u.norm, u.name
				FROM unnest($1::uuid[], $2::text[], $3::text[]) AS u(id, name, norm)
				ON CONFLICT (name_normalized) DO NOTHING
			`, ids, missingNames, missingNorms); err != nil {
				return nil, fmt.Errorf("insert missing artists: %w", err)
			}
			rows2, err := tx.Query(ctx, `SELECT id, name_normalized FROM artists WHERE name_normalized = ANY($1::text[])`, missingNorms)
			if err != nil {
				return nil, fmt.Errorf("select inserted artists: %w", err)
			}
			for rows2.Next() {
				var id uuid.UUID
				var norm string
				if err := rows2.Scan(&id, &norm); err != nil {
					rows2.Close()
					return nil, err
				}
				artistIDs[norm] = id
			}
			rows2.Close()
			if err := rows2.Err(); err != nil {
				return nil, err
			}
		}
	}

	// 2. Albums: deterministic representative values per (albumNorm, albumArtistID), set-based insert & fill-empty update.
	for _, p := range prep {
		p.albumArtistID = artistIDs[p.albumArtistNorm]
	}
	type albumKey struct {
		titleNorm string
		artistID  uuid.UUID
	}
	type albumVals struct {
		title string
		year  int
		genre string
		cover string
	}
	albumMap := map[albumKey]albumVals{}
	// Deterministic order independent of worker completion order.
	sortedByRel := append([]*preparedUpsert(nil), prep...)
	sort.Slice(sortedByRel, func(i, j int) bool { return sortedByRel[i].rel < sortedByRel[j].rel })
	for _, p := range sortedByRel {
		aid := p.albumArtistID
		k := albumKey{titleNorm: p.albumNorm, artistID: aid}
		v, exists := albumMap[k]
		if !exists {
			v = albumVals{title: p.albumTitle, year: p.info.Year, genre: p.genre, cover: p.item.CoverFile}
		} else {
			if v.year == 0 && p.info.Year > 0 {
				v.year = p.info.Year
			}
			if v.genre == "" && p.genre != "" {
				v.genre = p.genre
			}
			if v.cover == "" && p.item.CoverFile != "" {
				v.cover = p.item.CoverFile
			}
		}
		albumMap[k] = v
	}
	keys := make([]albumKey, 0, len(albumMap))
	for k := range albumMap {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].titleNorm != keys[j].titleNorm {
			return keys[i].titleNorm < keys[j].titleNorm
		}
		return keys[i].artistID.String() < keys[j].artistID.String()
	})

	albumIDByKey := map[albumKey]uuid.UUID{}
	if len(keys) > 0 {
		tNorms := make([]string, len(keys))
		aIDs := make([]uuid.UUID, len(keys))
		for i, k := range keys {
			tNorms[i] = k.titleNorm
			aIDs[i] = k.artistID
		}
		rows, err := tx.Query(ctx, `
			SELECT al.id, al.title_normalized, al.album_artist_id
			FROM albums al
			JOIN unnest($1::text[], $2::uuid[]) AS u(tn, aid)
			  ON al.title_normalized = u.tn AND al.album_artist_id = u.aid
		`, tNorms, aIDs)
		if err != nil {
			return nil, fmt.Errorf("select albums: %w", err)
		}
		// Build lookup by (titleNorm, artistID)
		type rawAlb struct {
			id uuid.UUID
			tn string
			ai *uuid.UUID
		}
		var foundAlbs []rawAlb
		for rows.Next() {
			var r rawAlb
			if err := rows.Scan(&r.id, &r.tn, &r.ai); err != nil {
				rows.Close()
				return nil, err
			}
			foundAlbs = append(foundAlbs, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		// Match against candidate keys via exact map lookup.
		wantKey := make(map[string]albumKey, len(keys))
		for _, k := range keys {
			wantKey[k.titleNorm+"\x00"+k.artistID.String()] = k
		}
		for _, r := range foundAlbs {
			aid := uuid.Nil
			if r.ai != nil {
				aid = *r.ai
			}
			if k, ok := wantKey[r.tn+"\x00"+aid.String()]; ok {
				albumIDByKey[k] = r.id
			}
		}

		var mTitle, mNorm []string
		var mArtID, mID []uuid.UUID
		var mYear []int
		var mGenre, mCover []string
		for _, k := range keys {
			if _, ok := albumIDByKey[k]; !ok {
				v := albumMap[k]
				mTitle = append(mTitle, v.title)
				mNorm = append(mNorm, k.titleNorm)
				mArtID = append(mArtID, k.artistID)
				mID = append(mID, uuid.New())
				mYear = append(mYear, v.year)
				mGenre = append(mGenre, v.genre)
				mCover = append(mCover, v.cover)
			}
		}
		if len(mNorm) > 0 {
			if _, err := tx.Exec(ctx, fmt.Sprintf(`
				INSERT INTO albums (id, title, title_normalized, album_artist_id, year, genre, cover_path)
				SELECT u.id, u.title, u.tn, u.aid, NULLIF(u.yr, 0), u.genre, u.cover
				FROM unnest($1::uuid[], $2::text[], $3::text[], $4::uuid[], $5::int[], $6::text[], $7::text[]) AS u(id, title, tn, aid, yr, genre, cover)
				ON CONFLICT (title_normalized, COALESCE(album_artist_id, '%s'::uuid)) DO NOTHING
			`, nilAlbumArtistUUID), mID, mTitle, mNorm, mArtID, mYear, mGenre, mCover); err != nil {
				return nil, fmt.Errorf("insert missing albums: %w", err)
			}
			rows2, err := tx.Query(ctx, `
				SELECT al.id, al.title_normalized, al.album_artist_id
				FROM albums al
				JOIN unnest($1::text[], $2::uuid[]) AS u(tn, aid)
				  ON al.title_normalized = u.tn AND al.album_artist_id = u.aid
			`, mNorm, mArtID)
			if err != nil {
				return nil, fmt.Errorf("select inserted albums: %w", err)
			}
			for rows2.Next() {
				var id uuid.UUID
				var tn string
				var ai *uuid.UUID
				if err := rows2.Scan(&id, &tn, &ai); err != nil {
					rows2.Close()
					return nil, err
				}
				aid := uuid.Nil
				if ai != nil {
					aid = *ai
				}
				albumIDByKey[albumKey{titleNorm: tn, artistID: aid}] = id
			}
			rows2.Close()
			if err := rows2.Err(); err != nil {
				return nil, err
			}
		}

		// Fill ONLY missing year/genre/cover on existing albums; never overwrite existing non-empty values.
		uIDs := make([]uuid.UUID, 0, len(keys))
		uYears := make([]int, 0, len(keys))
		uGenres := make([]string, 0, len(keys))
		uCovers := make([]string, 0, len(keys))
		for _, k := range keys {
			id, ok := albumIDByKey[k]
			if !ok {
				return nil, fmt.Errorf("album id unresolved for %q", k.titleNorm)
			}
			v := albumMap[k]
			uIDs = append(uIDs, id)
			uYears = append(uYears, v.year)
			uGenres = append(uGenres, v.genre)
			uCovers = append(uCovers, v.cover)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE albums al
			SET year = CASE WHEN al.year IS NULL AND u.yr > 0 THEN u.yr ELSE al.year END,
			    genre = CASE WHEN al.genre = '' AND u.genre <> '' THEN u.genre ELSE al.genre END,
			    cover_path = CASE WHEN al.cover_path = '' AND u.cover <> '' THEN u.cover ELSE al.cover_path END,
			    updated_at = CASE WHEN (al.year IS NULL AND u.yr > 0) OR (al.genre = '' AND u.genre <> '') OR (al.cover_path = '' AND u.cover <> '')
			                      THEN now() ELSE al.updated_at END
			FROM unnest($1::uuid[], $2::int[], $3::text[], $4::text[]) AS u(id, yr, genre, cover)
			WHERE al.id = u.id
			  AND ((al.year IS NULL AND u.yr > 0) OR (al.genre = '' AND u.genre <> '') OR (al.cover_path = '' AND u.cover <> ''))
		`, uIDs, uYears, uGenres, uCovers); err != nil {
			return nil, fmt.Errorf("fill empty album fields: %w", err)
		}
	}

	// Propagate cover art to album artists that do not have one yet (single set-based UPDATE).
	caIDs := make([]uuid.UUID, 0, len(keys))
	cCovers := make([]string, 0, len(keys))
	seenArtCover := map[uuid.UUID]bool{}
	for _, k := range keys {
		v := albumMap[k]
		if v.cover != "" && !seenArtCover[k.artistID] {
			seenArtCover[k.artistID] = true
			caIDs = append(caIDs, k.artistID)
			cCovers = append(cCovers, v.cover)
		}
	}
	if len(caIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE artists ar SET cover_path = v.cover
			FROM unnest($1::uuid[], $2::text[]) AS v(artist_id, cover)
			WHERE ar.id = v.artist_id AND ar.cover_path = ''
		`, caIDs, cCovers); err != nil {
			return nil, fmt.Errorf("update artist covers: %w", err)
		}
	}

	// 3. Tracks: one set-based INSERT ... ON CONFLICT ... RETURNING (1 roundtrip instead of N).
	n := len(prep)
	ids := make([]uuid.UUID, n)
	paths := make([]string, n)
	hashes := make([][]byte, n)
	titles := make([]string, n)
	titleNorms := make([]string, n)
	albumIDs := make([]uuid.UUID, n)
	trackNums := make([]int, n)
	discNums := make([]int, n)
	years := make([]int, n)
	genres := make([]string, n)
	durs := make([]int, n)
	brs := make([]int, n)
	srs := make([]int, n)
	bds := make([]int, n)
	chs := make([]int, n)
	codecs := make([]string, n)
	formats := make([]string, n)
	fsizes := make([]int64, n)
	mtimes := make([]time.Time, n)
	isrcs := make([]string, n)
	hasCovs := make([]bool, n)
	rtg := make([]*float32, n)
	rag := make([]*float32, n)
	altTitles := make([]string, n)
	searchTexts := make([]string, n)

	for i, p := range prep {
		p.albumID = albumIDByKey[albumKey{titleNorm: p.albumNorm, artistID: p.albumArtistID}]
		ids[i] = p.trackID
		paths[i] = p.rel
		hashes[i] = p.hash
		titles[i] = p.info.Title
		titleNorms[i] = metadata.Normalize(p.info.Title)
		albumIDs[i] = p.albumID
		trackNums[i] = p.info.TrackNumber
		discNums[i] = p.info.DiscNumber
		years[i] = p.info.Year
		genres[i] = p.genre
		durs[i] = p.info.DurationMS
		brs[i] = p.info.BitrateKbps
		srs[i] = p.info.SampleRateHz
		bds[i] = p.info.BitDepth
		chs[i] = p.info.Channels
		codecs[i] = p.info.Codec
		formats[i] = p.info.Format
		fsizes[i] = p.item.FileSize
		mtimes[i] = p.item.Mtime.UTC().Truncate(time.Microsecond)
		isrcs[i] = p.info.ISRC
		hasCovs[i] = p.info.HasEmbeddedCover
		rtg[i] = p.info.ReplayGainTrackGain
		rag[i] = p.info.ReplayGainAlbumGain
		altTitles[i] = p.info.AltTitle
		searchTexts[i] = p.searchText
	}

	retRows, err := tx.Query(ctx, `
		INSERT INTO tracks (
			id, library_root_id, path, path_hash, title, title_normalized, album_id,
			track_number, disc_number, year, genre, duration_ms, bitrate_kbps,
			sample_rate_hz, bit_depth, channels, codec, format, file_size, mtime,
			isrc, has_embedded_cover, replaygain_track_gain, replaygain_album_gain,
			alt_title, scan_status, search_text
		)
		SELECT u.id, $1, u.path, u.path_hash, u.title, u.title_norm, u.album_id,
			NULLIF(u.track_num, 0), NULLIF(u.disc_num, 0), NULLIF(u.year, 0), u.genre, u.dur, NULLIF(u.br, 0),
			NULLIF(u.sr, 0), NULLIF(u.bd, 0), NULLIF(u.ch, 0), u.codec, u.fmt, u.fsize, u.mt,
			u.isrc, u.has_cov, u.rtg, u.rag,
			u.alt_title, 'active', u.search_text
		FROM unnest(
			$2::uuid[], $3::text[], $4::bytea[], $5::text[], $6::text[], $7::uuid[],
			$8::int[], $9::int[], $10::int[], $11::text[], $12::int[], $13::int[],
			$14::int[], $15::int[], $16::int[], $17::text[], $18::text[], $19::bigint[], $20::timestamptz[],
			$21::text[], $22::boolean[], $23::real[], $24::real[],
			$25::text[], $26::text[]
		) AS u(id, path, path_hash, title, title_norm, album_id,
			track_num, disc_num, year, genre, dur, br, sr, bd, ch, codec, fmt, fsize, mt, isrc, has_cov, rtg, rag, alt_title, search_text)
		ON CONFLICT (library_root_id, path_hash) DO UPDATE SET
			path = EXCLUDED.path,
			title = EXCLUDED.title,
			title_normalized = EXCLUDED.title_normalized,
			album_id = EXCLUDED.album_id,
			track_number = EXCLUDED.track_number,
			disc_number = EXCLUDED.disc_number,
			year = EXCLUDED.year,
			genre = EXCLUDED.genre,
			duration_ms = EXCLUDED.duration_ms,
			bitrate_kbps = EXCLUDED.bitrate_kbps,
			sample_rate_hz = EXCLUDED.sample_rate_hz,
			bit_depth = EXCLUDED.bit_depth,
			channels = EXCLUDED.channels,
			codec = EXCLUDED.codec,
			format = EXCLUDED.format,
			file_size = EXCLUDED.file_size,
			mtime = EXCLUDED.mtime,
			isrc = EXCLUDED.isrc,
			has_embedded_cover = EXCLUDED.has_embedded_cover,
			replaygain_track_gain = EXCLUDED.replaygain_track_gain,
			replaygain_album_gain = EXCLUDED.replaygain_album_gain,
			alt_title = EXCLUDED.alt_title,
			scan_status = 'active',
			search_text = EXCLUDED.search_text,
			updated_at = now()
		RETURNING id, path
	`, rootID, ids, paths, hashes, titles, titleNorms, albumIDs,
		trackNums, discNums, years, genres, durs, brs, srs, bds, chs, codecs, formats, fsizes, mtimes,
		isrcs, hasCovs, rtg, rag, altTitles, searchTexts)
	if err != nil {
		return nil, fmt.Errorf("batch upsert tracks: %w", err)
	}
	idByPath := make(map[string]uuid.UUID, len(prep))
	for retRows.Next() {
		var id uuid.UUID
		var pth string
		if err := retRows.Scan(&id, &pth); err != nil {
			retRows.Close()
			return nil, err
		}
		idByPath[pth] = id
	}
	retRows.Close()
	if err := retRows.Err(); err != nil {
		return nil, err
	}

	trackIDs := make([]uuid.UUID, len(prep))
	var linkT, linkA []uuid.UUID
	var linkR []string
	type linkKey struct {
		t, a uuid.UUID
		r    string
	}
	seenLinks := make(map[linkKey]struct{}, len(prep)*2)
	addLink := func(tid, aid uuid.UUID, role string) {
		if tid == uuid.Nil || aid == uuid.Nil {
			return
		}
		lk := linkKey{tid, aid, role}
		if _, ok := seenLinks[lk]; ok {
			return
		}
		seenLinks[lk] = struct{}{}
		linkT = append(linkT, tid)
		linkA = append(linkA, aid)
		linkR = append(linkR, role)
	}

	for i, p := range prep {
		rid, ok := idByPath[p.rel]
		if !ok {
			return nil, fmt.Errorf("upsert returned no track id for %q", p.rel)
		}
		p.trackID = rid
		trackIDs[i] = rid
		p.primaryID = artistIDs[p.primaryNorm]
		for _, fn := range p.featuredNorms {
			p.featuredIDs = append(p.featuredIDs, artistIDs[fn])
		}
		// Links: primary 'main', additional collaborators 'featured', album artist 'album_artist' if distinct.
		addLink(rid, p.primaryID, "main")
		for _, fid := range p.featuredIDs {
			if fid != uuid.Nil && fid != p.primaryID {
				addLink(rid, fid, "featured")
			}
		}
		if p.albumArtistID != uuid.Nil && p.albumArtistID != p.primaryID {
			addLink(rid, p.albumArtistID, "album_artist")
		}
	}

	// 4. Replace track-artist links in 2 set-based queries (was 3*N pipelined statements).
	if _, err := tx.Exec(ctx, `DELETE FROM track_artists WHERE track_id = ANY($1::uuid[])`, trackIDs); err != nil {
		return nil, fmt.Errorf("delete track artists: %w", err)
	}
	if len(linkT) > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO track_artists (track_id, artist_id, role)
			SELECT u.t, u.a, u.r
			FROM unnest($1::uuid[], $2::uuid[], $3::text[]) AS u(t, a, r)
			ON CONFLICT DO NOTHING
		`, linkT, linkA, linkR); err != nil {
			return nil, fmt.Errorf("insert track artists: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit batch upsert: %w", err)
	}

	results := make([]UpsertResult, len(prep))
	for i, p := range prep {
		results[i] = UpsertResult{TrackID: p.trackID, Added: !p.known, Cover: p.item.CoverFile}
		st := FileState{
			ID:         p.trackID,
			Mtime:      p.item.Mtime.UTC().Truncate(time.Microsecond),
			Size:       p.item.FileSize,
			ScanStatus: "active",
		}
		if prev, ok := existing[p.hexHash]; ok {
			st.Overrides = prev.Overrides
		}
		existing[p.hexHash] = st
	}
	return results, nil
}

// MarkAbsentTrackIDs transitions only the given track IDs (computed absent by the caller's complete walk)
// using the same two-stage lifecycle as MarkAbsentTracks: active -> missing -> deleted.
// Touches O(absent) rows by primary key instead of inserting all present hashes into a temp table.
func (s *Store) MarkAbsentTrackIDs(ctx context.Context, rootID uuid.UUID, trackIDs []uuid.UUID) (int, error) {
	if len(trackIDs) == 0 {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin absent ids reconciliation: %w", err)
	}
	defer tx.Rollback(ctx)
	n, err := markAbsentIDsTx(ctx, tx, rootID, trackIDs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit absent ids reconciliation: %w", err)
	}
	return n, nil
}

type scanTxExec interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

func markAbsentIDsTx(ctx context.Context, tx scanTxExec, rootID uuid.UUID, trackIDs []uuid.UUID) (int, error) {
	removed := 0
	const chunk = 5000
	for start := 0; start < len(trackIDs); start += chunk {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		end := start + chunk
		if end > len(trackIDs) {
			end = len(trackIDs)
		}
		tag, err := tx.Exec(ctx, `
			UPDATE tracks
			SET scan_status = CASE WHEN scan_status = 'missing' THEN 'deleted' ELSE 'missing' END,
			    updated_at = now()
			WHERE library_root_id = $1 AND id = ANY($2::uuid[]) AND scan_status IN ('active', 'missing')
		`, rootID, trackIDs[start:end])
		if err != nil {
			return 0, fmt.Errorf("mark absent track ids: %w", err)
		}
		removed += int(tag.RowsAffected())
	}
	return removed, nil
}

// RelocateTrackPath updates a track's relative path and path_hash in place (preserving track ID,
// playlist/favorite/history links and metadata_override), used when an unambiguous 1-to-1 rename is detected.
func (s *Store) RelocateTrackPath(ctx context.Context, trackID uuid.UUID, newRel string, newHash []byte) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE tracks SET path = $1, path_hash = $2, scan_status = 'active', updated_at = now() WHERE id = $3
	`, cleanDBText(newRel, 4096), newHash, trackID)
	if err != nil {
		return fmt.Errorf("relocate track path: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkAbsentTracks marks tracks not seen in a scan as missing, then deleted on the next absence.
// A nil seenHexHashes slice is a no-op (safety guard); a non-nil empty slice marks all active/missing tracks absent.
// Computes absent IDs in Go inside one transaction (streamed id+path_hash scan, then PK updates of only
// absent rows) — avoids O(N*M) array scans and temp-table hash spills on large libraries.
func (s *Store) MarkAbsentTracks(ctx context.Context, rootID uuid.UUID, seenHexHashes []string) (int, error) {
	if seenHexHashes == nil {
		return 0, nil
	}
	seenSet := make(map[string]struct{}, len(seenHexHashes))
	for _, h := range seenHexHashes {
		if len(h) == 64 {
			seenSet[strings.ToLower(h)] = struct{}{}
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin absent reconciliation: %w", err)
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		SELECT id, encode(path_hash, 'hex')
		FROM tracks
		WHERE library_root_id = $1 AND scan_status IN ('active', 'missing')
	`, rootID)
	if err != nil {
		return 0, fmt.Errorf("load active/missing ids for reconcile: %w", err)
	}
	var absentIDs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		var hexHash string
		if err := rows.Scan(&id, &hexHash); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan reconcile id/hash: %w", err)
		}
		if _, ok := seenSet[hexHash]; !ok {
			absentIDs = append(absentIDs, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	n, err := markAbsentIDsTx(ctx, tx, rootID, absentIDs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit absent reconciliation: %w", err)
	}
	return n, nil
}
