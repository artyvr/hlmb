package library

import (
	"context"

	"encoding/hex"
	"fmt"

	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/musicbox/hlmb/backend/internal/metadata"
)

type

// Root represents a configured directory to scan.

// ScanRun tracks one scan execution.

// ScanError is a single filesystem/metadata failure recorded during a scan.

// TrackInfo is a catalog track joined with artist/album names.

// FileState is the previously scanned state of a file on disk.
FileState struct {
	ID        uuid.UUID
	Mtime     time.Time
	Size      int64
	Overrides []byte
}
type

// UpsertResult summarizes one persisted track.
UpsertResult struct {
	TrackID uuid.UUID
	Added   bool
	Cover   string
}
type

// Store provides PostgreSQL persistence for library roots, scans and catalog entities.

// NewStore creates a library store.

// --- Library roots ---

// ListRoots returns all configured library roots.

// GetRoot returns a root by ID.

// CreateRoot inserts a new library root.

// UpdateRoot patches label/enabled state of a root and returns the updated record.

// DeleteRoot removes a root and cascades its tracks.

// --- Scan runs ---

// StartScanRun creates a new running scan record.

// FinishScanRun records final counters and status.

// RecordScanError appends one scan error.

// GetScanRun returns a scan run by ID.

// ListScanRuns returns recent scan runs.

// ListScanErrors returns errors recorded for a scan run.

// --- Catalog persistence ---

// PathHash returns the SHA-256 of a relative path.

// LoadFileStates returns the current tracks of a root keyed by hex-encoded path hash.

// TrackUpsert is one file's extracted metadata queued for batch upsert.
TrackUpsert struct {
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
	artistName      string
	artistNorm      string
	albumArtistName string
	albumArtistNorm string
	albumTitle      string
	albumNorm       string
	genre           string
	searchText      string
	trackID         uuid.UUID
	artistID        uuid.UUID
	albumArtistID   uuid.UUID
	albumID         uuid.UUID
	known           bool
}

func (s *Store) LoadFileStates(ctx context.Context, rootID uuid.UUID) (map[string]FileState, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, encode(path_hash, 'hex'), mtime, file_size, metadata_override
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
		if err := rows.Scan(&st.ID, &hash, &mtime, &st.Size, &st.Overrides); err != nil {
			return nil, fmt.Errorf("scan file state: %w", err)
		}
		if mtime != nil {
			st.Mtime = *mtime
		}
		out[hash] = st
	}
	return out, rows.Err()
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

// UpsertTrackBatch applies up to thousands of tracks in one transaction using pipelined pgx.Batch writes,
// dramatically reducing per-track transactions and network roundtrips.
// Artist and album keys are deduplicated and processed in canonical (sorted) order.
// The caller must serialize access to the shared `existing` map; it is updated in place on commit.
func (s *Store) UpsertTrackBatch(ctx context.Context, rootID uuid.UUID, items []TrackUpsert, existing map[string]FileState) ([]UpsertResult, error) {
	if len(items) == 0 {
		return []UpsertResult{}, nil
	}
	prep := make([]*preparedUpsert, len(items))
	artistMap := map[string]string{} // normalized -> display name
	for i, it := range items {
		infoCopy := *it.Info
		infoCopy.Title = cleanDBText(infoCopy.Title, 1024)
		infoCopy.Artist = cleanDBText(infoCopy.Artist, 1024)
		infoCopy.Album = cleanDBText(infoCopy.Album, 1024)
		infoCopy.AlbumArtist = cleanDBText(infoCopy.AlbumArtist, 1024)
		infoCopy.Genre = cleanDBText(infoCopy.Genre, 256)
		infoCopy.ISRC = cleanDBText(infoCopy.ISRC, 64)
		infoCopy.Codec = cleanDBText(infoCopy.Codec, 64)
		infoCopy.Format = cleanDBText(infoCopy.Format, 64)

		rel := cleanDBText(it.Rel, 4096)
		hash := PathHash(rel)
		hexHash := hex.EncodeToString(hash)
		prev, known := existing[hexHash]
		if known {
			applyOverrides(&infoCopy, prev.Overrides)
		}
		artistName := infoCopy.Artist
		if artistName == "" {
			artistName = "Unknown Artist"
		}
		albumArtistName := infoCopy.AlbumArtist
		if albumArtistName == "" {
			albumArtistName = artistName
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
			artistName:      artistName,
			artistNorm:      metadata.Normalize(artistName),
			albumArtistName: albumArtistName,
			albumArtistNorm: metadata.Normalize(albumArtistName),
			albumTitle:      albumTitle,
			albumNorm:       metadata.Normalize(albumTitle),
			genre:           infoCopy.Genre,
			known:           known,
		}
		if p.known {
			p.trackID = prev.ID
		} else {
			p.trackID = uuid.New()
		}
		p.searchText = strings.Join([]string{p.info.Title, p.albumTitle, p.artistName, p.albumArtistName}, " ")
		prep[i] = p
		if _, ok := artistMap[p.artistNorm]; !ok {
			artistMap[p.artistNorm] = p.artistName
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

	// 1. Upsert all distinct artists in canonical order in a single pipelined batch.
	artistNorms := make([]string, 0, len(artistMap))
	for norm := range artistMap {
		artistNorms = append(artistNorms, norm)
	}
	sort.Strings(artistNorms)
	artistIDs := make(map[string]uuid.UUID, len(artistNorms))
	{
		b := &pgx.Batch{}
		for _, norm := range artistNorms {
			b.Queue(`
				INSERT INTO artists (id, name, name_normalized, sort_name)
				VALUES ($1, $2, $3, $2)
				ON CONFLICT (name_normalized) DO UPDATE SET updated_at = now()
				RETURNING id
			`, uuid.New(), artistMap[norm], norm)
		}
		br := tx.SendBatch(ctx, b)
		for i := range artistNorms {
			var id uuid.UUID
			if err := br.QueryRow().Scan(&id); err != nil {
				_ = br.Close()
				return nil, fmt.Errorf("batch upsert artists: %w", err)
			}
			artistIDs[artistNorms[i]] = id
		}
		if err := br.Close(); err != nil {
			return nil, fmt.Errorf("close artist batch: %w", err)
		}
	}

	// 2. Resolve album IDs after artist IDs are known.
	type albumKey struct {
		titleNorm string
		artistID  uuid.UUID
	}
	type albumVals struct {
		title string
		year  *int
		genre string
		cover string
	}
	albumMap := map[albumKey]albumVals{}
	for _, p := range prep {
		p.artistID = artistIDs[p.artistNorm]
		p.albumArtistID = artistIDs[p.albumArtistNorm]
		k := albumKey{titleNorm: p.albumNorm, artistID: p.albumArtistID}
		albumMap[k] = albumVals{title: p.albumTitle, year: nullableInt(p.info.Year), genre: p.genre, cover: p.item.CoverFile}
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
	albumIDs := make(map[albumKey]uuid.UUID, len(keys))
	{
		b := &pgx.Batch{}
		for _, k := range keys {
			v := albumMap[k]
			b.Queue(fmt.Sprintf(`
				INSERT INTO albums (id, title, title_normalized, album_artist_id, year, genre, cover_path)
				VALUES ($1, $2, $3, $4, $5, $6, $7)
				ON CONFLICT (title_normalized, COALESCE(album_artist_id, '%s'::uuid)) DO UPDATE
				SET year = EXCLUDED.year,
				    genre = EXCLUDED.genre,
				    cover_path = CASE WHEN EXCLUDED.cover_path <> '' THEN EXCLUDED.cover_path ELSE albums.cover_path END,
				    updated_at = now()
				RETURNING id
			`, nilAlbumArtistUUID), uuid.New(), v.title, k.titleNorm, k.artistID, v.year, v.genre, v.cover)
		}
		br := tx.SendBatch(ctx, b)
		for _, k := range keys {
			var id uuid.UUID
			if err := br.QueryRow().Scan(&id); err != nil {
				_ = br.Close()
				return nil, fmt.Errorf("batch upsert albums: %w", err)
			}
			albumIDs[k] = id
		}
		if err := br.Close(); err != nil {
			return nil, fmt.Errorf("close album batch: %w", err)
		}
	}
	// Propagate cover art to album artists that do not have one yet.
	coverBatch := &pgx.Batch{}
	covered := map[uuid.UUID]bool{}
	for k, v := range albumMap {
		if v.cover != "" && !covered[k.artistID] {
			covered[k.artistID] = true
			coverBatch.Queue(`UPDATE artists SET cover_path = $1 WHERE id = $2 AND cover_path = ''`, v.cover, k.artistID)
		}
	}
	if coverBatch.Len() > 0 {
		if err := tx.SendBatch(ctx, coverBatch).Close(); err != nil {
			return nil, fmt.Errorf("batch update artist covers: %w", err)
		}
	}

	// 3. Upsert tracks in one pipelined batch.
	{
		b := &pgx.Batch{}
		for _, p := range prep {
			p.albumID = albumIDs[albumKey{titleNorm: p.albumNorm, artistID: p.albumArtistID}]
			b.Queue(`
				INSERT INTO tracks (
					id, library_root_id, path, path_hash, title, title_normalized, album_id,
					track_number, disc_number, year, genre, duration_ms, bitrate_kbps,
					sample_rate_hz, bit_depth, channels, codec, format, file_size, mtime,
					isrc, has_embedded_cover, replaygain_track_gain, replaygain_album_gain,
					scan_status, search_text
				) VALUES (
					$1, $2, $3, $4, $5, $6, $7,
					$8, $9, $10, $11, $12, $13,
					$14, $15, $16, $17, $18, $19, $20,
					$21, $22, $23, $24,
					'active', $25
				)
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
					scan_status = 'active',
					search_text = EXCLUDED.search_text,
					updated_at = now()
				RETURNING id
			`, p.trackID, rootID, p.rel, p.hash, p.info.Title, metadata.Normalize(p.info.Title), p.albumID,
				nullableInt(p.info.TrackNumber), nullableInt(p.info.DiscNumber), nullableInt(p.info.Year),
				p.genre, p.info.DurationMS, nullableInt(p.info.BitrateKbps),
				nullableInt(p.info.SampleRateHz), nullableInt(p.info.BitDepth), nullableInt(p.info.Channels),
				p.info.Codec, p.info.Format, p.item.FileSize, p.item.Mtime.UTC().Truncate(time.Microsecond),
				p.info.ISRC, len(p.info.CoverData) > 0, p.info.ReplayGainTrackGain, p.info.ReplayGainAlbumGain,
				p.searchText)
		}
		br := tx.SendBatch(ctx, b)
		for i := range prep {
			var id uuid.UUID
			if err := br.QueryRow().Scan(&id); err != nil {
				_ = br.Close()
				return nil, fmt.Errorf("batch upsert tracks: %w", err)
			}
			prep[i].trackID = id
		}
		if err := br.Close(); err != nil {
			return nil, fmt.Errorf("close track batch: %w", err)
		}
	}

	// 4. Replace track-artist links in one pipelined batch.
	{
		b := &pgx.Batch{}
		for _, p := range prep {
			b.Queue(`DELETE FROM track_artists WHERE track_id = $1`, p.trackID)
			b.Queue(`INSERT INTO track_artists (track_id, artist_id, role) VALUES ($1, $2, 'main') ON CONFLICT DO NOTHING`, p.trackID, p.artistID)
			if p.albumArtistID != p.artistID {
				b.Queue(`INSERT INTO track_artists (track_id, artist_id, role) VALUES ($1, $2, 'album_artist') ON CONFLICT DO NOTHING`, p.trackID, p.albumArtistID)
			}
		}
		br := tx.SendBatch(ctx, b)
		for range b.Len() {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return nil, fmt.Errorf("batch link track artists: %w", err)
			}
		}
		if err := br.Close(); err != nil {
			return nil, fmt.Errorf("close track artist batch: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit batch upsert: %w", err)
	}

	results := make([]UpsertResult, len(prep))
	for i, p := range prep {
		results[i] = UpsertResult{TrackID: p.trackID, Added: !p.known, Cover: p.item.CoverFile}
		st := FileState{
			ID:    p.trackID,
			Mtime: p.item.Mtime.UTC().Truncate(time.Microsecond),
			Size:  p.item.FileSize,
		}
		if prev, ok := existing[p.hexHash]; ok {
			st.Overrides = prev.Overrides
		}
		existing[p.hexHash] = st
	}
	return results, nil
}

// MarkAbsentTracks marks tracks not seen in a scan as missing, then deleted on the next absence.
// A nil seenHexHashes slice is a no-op (safety guard); a non-nil empty slice marks all active/missing tracks absent.
// Uses bytea[] hashing and, for large seen sets, a temporary table with an anti-join to avoid O(N*M) array scans.
func (s *Store) MarkAbsentTracks(ctx context.Context, rootID uuid.UUID, seenHexHashes []string) (int, error) {
	if seenHexHashes == nil {
		return 0, nil
	}
	seen := make([][]byte, 0, len(seenHexHashes))
	for _, h := range seenHexHashes {
		b, err := hex.DecodeString(h)
		if err != nil || len(b) != 32 {
			continue
		}
		seen = append(seen, b)
	}

	const inlineLimit = 512
	if len(seen) <= inlineLimit {
		if len(seen) == 0 {
			seen = make([][]byte, 0)
		}
		tag, err := s.pool.Exec(ctx, `
			UPDATE tracks
			SET scan_status = CASE WHEN scan_status = 'missing' THEN 'deleted' ELSE 'missing' END,
			    updated_at = now()
			WHERE library_root_id = $1
			  AND scan_status IN ('active', 'missing')
			  AND NOT (path_hash = ANY($2::bytea[]))
		`, rootID, seen)
		if err != nil {
			return 0, fmt.Errorf("mark absent tracks: %w", err)
		}
		return int(tag.RowsAffected()), nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin absent reconciliation: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE IF NOT EXISTS mb_scan_seen (path_hash bytea PRIMARY KEY) ON COMMIT DROP`); err != nil {
		return 0, fmt.Errorf("create seen temp table: %w", err)
	}
	const chunk = 10000
	for start := 0; start < len(seen); start += chunk {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		end := start + chunk
		if end > len(seen) {
			end = len(seen)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mb_scan_seen (path_hash) SELECT unnest($1::bytea[]) ON CONFLICT DO NOTHING`, seen[start:end]); err != nil {
			return 0, fmt.Errorf("insert seen hashes chunk: %w", err)
		}
	}
	tag, err := tx.Exec(ctx, `
		UPDATE tracks
		SET scan_status = CASE WHEN scan_status = 'missing' THEN 'deleted' ELSE 'missing' END,
		    updated_at = now()
		WHERE library_root_id = $1
		  AND scan_status IN ('active', 'missing')
		  AND NOT EXISTS (SELECT 1 FROM mb_scan_seen s WHERE s.path_hash = tracks.path_hash)
	`, rootID)
	if err != nil {
		return 0, fmt.Errorf("mark absent tracks (temp join): %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit absent reconciliation: %w", err)
	}
	return int(tag.RowsAffected()), nil
}
