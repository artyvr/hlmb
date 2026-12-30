package library

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/musicbox/hlmb/backend/internal/metadata"
)

type

// Root represents a configured directory to scan.

// ScanRun tracks one scan execution.

// ScanError is a single filesystem/metadata failure recorded during a scan.

// TrackInfo is a catalog track joined with artist/album names.
TrackInfo struct {
	ID            uuid.UUID `json:"id"`
	LibraryRootID uuid.UUID `json:"library_root_id"`
	Path          string    `json:"path"`
	Title         string    `json:"title"`
	Artist        string    `json:"artist"`
	Album         string    `json:"album"`
	AlbumArtist   string    `json:"album_artist"`
	Year          *int      `json:"year"`
	Genre         string    `json:"genre"`
	DurationMS    int       `json:"duration_ms"`
	Codec         string    `json:"codec"`
	Format        string    `json:"format"`
	BitrateKbps   *int      `json:"bitrate_kbps"`
	SampleRateHz  *int      `json:"sample_rate_hz"`
	BitDepth      *int      `json:"bit_depth"`
	Channels      *int      `json:"channels"`
	CoverPath     string    `json:"cover_path"`
	ScanStatus    string    `json:"scan_status"`
	AddedAt       time.Time `json:"added_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}
type

// FileState is the previously scanned state of a file on disk.

// UpsertResult summarizes one persisted track.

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

// cleanDBText strips NUL and invalid UTF-8 sequences and bounds length so Postgres TEXT/JSONB never rejects rows.

// UpsertTrack atomically upserts artists, album, track and track-artist links (single-item wrapper over UpsertTrackBatch).

// UpsertTrackBatch applies up to thousands of tracks in one transaction using pipelined pgx.Batch writes,
// dramatically reducing per-track transactions and network roundtrips.
// Artist and album keys are deduplicated and processed in canonical (sorted) order.
// The caller must serialize access to the shared `existing` map; it is updated in place on commit.

// normalized -> display name

// 1. Upsert all distinct artists in canonical order in a single pipelined batch.

// 2. Resolve album IDs after artist IDs are known.

// Propagate cover art to album artists that do not have one yet.

// 3. Upsert tracks in one pipelined batch.

// 4. Replace track-artist links in one pipelined batch.

// MarkAbsentTracks marks tracks not seen in a scan as missing, then deleted on the next absence.
// A nil seenHexHashes slice is a no-op (safety guard); a non-nil empty slice marks all active/missing tracks absent.
// Uses bytea[] hashing and, for large seen sets, a temporary table with an anti-join to avoid O(N*M) array scans.

// FailStaleScanRuns marks running scan runs as failed (used at startup and by the janitor).
// When olderThan > 0, only runs started more than olderThan ago are affected.

// MarkRootScanned updates last_scan_at for a root.

// --- Metadata overrides & inspection ---

// TrackPatch describes admin-editable track fields.
TrackPatch struct {
	Title       *string `json:"title"`
	Artist      *string `json:"artist"`
	Album       *string `json:"album"`
	AlbumArtist *string `json:"album_artist"`
	Year        *int    `json:"year"`
	Genre       *string `json:"genre"`
	TrackNumber *int    `json:"track_number"`
	DiscNumber  *int    `json:"disc_number"`
}
type

// UpdateTrackMetadata overrides fields that the scanner otherwise refreshes.
// Overrides are persisted in tracks.metadata_override so rescans preserve them.

// GetTrack returns a track by ID joined with artist/album names.

// ListTracks returns a page of tracks (admin/library inspection).

// Stats summarizes library contents.
Stats struct {
	Roots    int `json:"roots"`
	Tracks   int `json:"tracks"`
	Albums   int `json:"albums"`
	Artists  int `json:"artists"`
	Missing  int `json:"missing"`
	ScanRuns int `json:"scan_runs"`
}

func (s *Store) UpdateTrackMetadata(ctx context.Context, id uuid.UUID, p TrackPatch) (*TrackInfo, error) {
	for field, val := range map[string]*string{
		"title": p.Title, "artist": p.Artist, "album": p.Album, "album_artist": p.AlbumArtist, "genre": p.Genre,
	} {
		if val == nil {
			continue
		}
		if !utf8.ValidString(*val) || strings.ContainsRune(*val, 0) {
			return nil, fmt.Errorf("%w: %s must be valid UTF-8 without NUL bytes", ErrValidation, field)
		}
	}
	if (p.Title != nil && utf8.RuneCountInString(*p.Title) > 512) ||
		(p.Artist != nil && utf8.RuneCountInString(*p.Artist) > 512) ||
		(p.Album != nil && utf8.RuneCountInString(*p.Album) > 512) ||
		(p.AlbumArtist != nil && utf8.RuneCountInString(*p.AlbumArtist) > 512) ||
		(p.Genre != nil && utf8.RuneCountInString(*p.Genre) > 256) {
		return nil, fmt.Errorf("%w: metadata field exceeds maximum length", ErrValidation)
	}
	if p.Year != nil && (*p.Year < 0 || *p.Year > 3000) {
		return nil, fmt.Errorf("%w: year must be between 0 and 3000", ErrValidation)
	}
	if (p.TrackNumber != nil && (*p.TrackNumber < 0 || *p.TrackNumber > 100000)) ||
		(p.DiscNumber != nil && (*p.DiscNumber < 0 || *p.DiscNumber > 100000)) {
		return nil, fmt.Errorf("%w: track_number and disc_number must be non-negative", ErrValidation)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var current TrackInfo
	var overrideRaw []byte
	err = tx.QueryRow(ctx, `
		SELECT id, library_root_id, path, title, artist, album, album_artist, year, genre,
		       duration_ms, codec, format, bitrate_kbps, sample_rate_hz, bit_depth, channels,
		       cover_path, scan_status, added_at, updated_at, metadata_override
		FROM track_details WHERE id = $1
	`, id).Scan(&current.ID, &current.LibraryRootID, &current.Path, &current.Title,
		&current.Artist, &current.Album, &current.AlbumArtist, &current.Year, &current.Genre,
		&current.DurationMS, &current.Codec, &current.Format, &current.BitrateKbps,
		&current.SampleRateHz, &current.BitDepth, &current.Channels,
		&current.CoverPath, &current.ScanStatus, &current.AddedAt, &current.UpdatedAt, &overrideRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup track: %w", err)
	}

	title := current.Title
	if p.Title != nil {
		title = strings.TrimSpace(*p.Title)
		if title == "" {
			return nil, fmt.Errorf("%w: title must not be empty", ErrValidation)
		}
	}
	year := current.Year
	if p.Year != nil {
		if *p.Year > 0 {
			year = p.Year
		} else {
			year = nil
		}
	}
	genre := current.Genre
	if p.Genre != nil {
		genre = strings.TrimSpace(*p.Genre)
	}
	var artistID, albumArtistID, albumID uuid.UUID
	var artistName, albumArtistName, albumTitle string
	artistName = current.Artist
	if p.Artist != nil && strings.TrimSpace(*p.Artist) != "" {
		artistName = strings.TrimSpace(*p.Artist)
	}
	albumArtistName = current.AlbumArtist
	if p.AlbumArtist != nil && strings.TrimSpace(*p.AlbumArtist) != "" {
		albumArtistName = strings.TrimSpace(*p.AlbumArtist)
	}
	albumTitle = current.Album
	if p.Album != nil && strings.TrimSpace(*p.Album) != "" {
		albumTitle = strings.TrimSpace(*p.Album)
	}

	if err := tx.QueryRow(ctx, `
		INSERT INTO artists (id, name, name_normalized, sort_name)
		VALUES ($1, $2, $3, $2)
		ON CONFLICT (name_normalized) DO UPDATE SET updated_at = now()
		RETURNING id
	`, uuid.New(), artistName, metadata.Normalize(artistName)).Scan(&artistID); err != nil {
		return nil, fmt.Errorf("upsert artist: %w", err)
	}
	if metadata.Normalize(albumArtistName) == metadata.Normalize(artistName) {
		albumArtistID = artistID
	} else {
		if err := tx.QueryRow(ctx, `
			INSERT INTO artists (id, name, name_normalized, sort_name)
			VALUES ($1, $2, $3, $2)
			ON CONFLICT (name_normalized) DO UPDATE SET updated_at = now()
			RETURNING id
		`, uuid.New(), albumArtistName, metadata.Normalize(albumArtistName)).Scan(&albumArtistID); err != nil {
			return nil, fmt.Errorf("upsert album artist: %w", err)
		}
	}
	if err := tx.QueryRow(ctx, fmt.Sprintf(`
		INSERT INTO albums (id, title, title_normalized, album_artist_id, year, genre)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (title_normalized, COALESCE(album_artist_id, '%s'::uuid)) DO UPDATE
		SET updated_at = now()
		RETURNING id
	`, nilAlbumArtistUUID), uuid.New(), albumTitle, metadata.Normalize(albumTitle), albumArtistID, year, genre).Scan(&albumID); err != nil {
		return nil, fmt.Errorf("upsert album: %w", err)
	}

	overrides := make(map[string]any)
	if len(overrideRaw) > 0 {
		_ = json.Unmarshal(overrideRaw, &overrides)
	}
	if p.Title != nil {
		overrides["title"] = title
	}
	if p.Artist != nil && strings.TrimSpace(*p.Artist) != "" {
		overrides["artist"] = artistName
	}
	if p.Album != nil && strings.TrimSpace(*p.Album) != "" {
		overrides["album"] = albumTitle
	}
	if p.AlbumArtist != nil && strings.TrimSpace(*p.AlbumArtist) != "" {
		overrides["album_artist"] = albumArtistName
	}
	if p.Year != nil {
		if year != nil {
			overrides["year"] = *year
		} else {
			delete(overrides, "year")
		}
	}
	if p.Genre != nil {
		overrides["genre"] = genre
	}
	if p.TrackNumber != nil {
		if *p.TrackNumber > 0 {
			overrides["track_number"] = *p.TrackNumber
		} else {
			delete(overrides, "track_number")
		}
	}
	if p.DiscNumber != nil {
		if *p.DiscNumber > 0 {
			overrides["disc_number"] = *p.DiscNumber
		} else {
			delete(overrides, "disc_number")
		}
	}
	overrideJSON, err := json.Marshal(overrides)
	if err != nil {
		return nil, fmt.Errorf("encode overrides: %w", err)
	}

	_, err = tx.Exec(ctx, `
		UPDATE tracks
		SET title = $1, title_normalized = $2, album_id = $3,
		    year = $4, genre = $5,
		    track_number = CASE WHEN $11::boolean THEN $12::int ELSE track_number END,
		    disc_number = CASE WHEN $13::boolean THEN $14::int ELSE disc_number END,
		    search_text = concat_ws(' ', $1::text, $6::text, $7::text, $8::text),
		    metadata_override = $9::jsonb,
		    updated_at = now()
		WHERE id = $10
	`, title, metadata.Normalize(title), albumID, year, genre,
		albumTitle, artistName, albumArtistName, overrideJSON, id,
		p.TrackNumber != nil, nullableIntDeref(p.TrackNumber),
		p.DiscNumber != nil, nullableIntDeref(p.DiscNumber))
	if err != nil {
		return nil, fmt.Errorf("update track metadata: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM track_artists WHERE track_id = $1`, id); err != nil {
		return nil, err
	}
	batch := &pgx.Batch{}
	batch.Queue(`INSERT INTO track_artists (track_id, artist_id, role) VALUES ($1, $2, 'main')`, id, artistID)
	if albumArtistID != artistID {
		batch.Queue(`INSERT INTO track_artists (track_id, artist_id, role) VALUES ($1, $2, 'album_artist')`, id, albumArtistID)
	}
	br := tx.SendBatch(ctx, batch)
	for range batch.Len() {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return nil, err
		}
	}
	if err := br.Close(); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetTrack(ctx, id)
}

func (s *Store) GetTrack(ctx context.Context, id uuid.UUID) (*TrackInfo, error) {
	var t TrackInfo
	err := s.pool.QueryRow(ctx, `
		SELECT id, library_root_id, path, title, artist, album, album_artist, year, genre,
		       duration_ms, codec, format, bitrate_kbps, sample_rate_hz, bit_depth, channels,
		       cover_path, scan_status, added_at, updated_at
		FROM track_details WHERE id = $1
	`, id).Scan(&t.ID, &t.LibraryRootID, &t.Path, &t.Title, &t.Artist, &t.Album,
		&t.AlbumArtist, &t.Year, &t.Genre, &t.DurationMS, &t.Codec, &t.Format,
		&t.BitrateKbps, &t.SampleRateHz, &t.BitDepth, &t.Channels,
		&t.CoverPath, &t.ScanStatus, &t.AddedAt, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get track: %w", err)
	}
	return &t, nil
}

func (s *Store) ListTracks(ctx context.Context, limit int) ([]TrackInfo, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, library_root_id, path, title, artist, album, album_artist, year, genre,
		       duration_ms, codec, format, bitrate_kbps, sample_rate_hz, bit_depth, channels,
		       cover_path, scan_status, added_at, updated_at
		FROM track_details ORDER BY added_at DESC, id DESC LIMIT $1
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("list tracks: %w", err)
	}
	defer rows.Close()
	out := make([]TrackInfo, 0)
	for rows.Next() {
		var t TrackInfo
		if err := rows.Scan(&t.ID, &t.LibraryRootID, &t.Path, &t.Title, &t.Artist, &t.Album,
			&t.AlbumArtist, &t.Year, &t.Genre, &t.DurationMS, &t.Codec, &t.Format,
			&t.BitrateKbps, &t.SampleRateHz, &t.BitDepth, &t.Channels,
			&t.CoverPath, &t.ScanStatus, &t.AddedAt, &t.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan track row: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Stats returns current library counts.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	err := s.pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM library_roots),
			(SELECT count(*) FROM tracks WHERE scan_status = 'active'),
			(SELECT count(*) FROM albums),
			(SELECT count(*) FROM artists),
			(SELECT count(*) FROM tracks WHERE scan_status = 'missing'),
			(SELECT count(*) FROM scan_runs)
	`).Scan(&st.Roots, &st.Tracks, &st.Albums, &st.Artists, &st.Missing, &st.ScanRuns)
	if err != nil {
		return st, fmt.Errorf("library stats: %w", err)
	}
	return st, nil
}

// ResetTrackMetadataOverrides clears manual overrides and immediately restores metadata
// from the audio file's tags when the file is readable. When the file is missing/unreadable,
// it clears the override and invalidates mtime so the next scan (even without a file mtime
// change on disk) re-extracts tag values instead of skipping the unchanged file.
func (s *Store) ResetTrackMetadataOverrides(ctx context.Context, id uuid.UUID) error {
	var rootID uuid.UUID
	var rel string
	var fileSize int64
	var mtime time.Time
	var coverPath string
	err := s.pool.QueryRow(ctx, `
		SELECT t.library_root_id, t.path, t.file_size, COALESCE(t.mtime, 'epoch'::timestamptz),
		       COALESCE(al.cover_path, '')
		FROM tracks t LEFT JOIN albums al ON al.id = t.album_id
		WHERE t.id = $1
	`, id).Scan(&rootID, &rel, &fileSize, &mtime, &coverPath)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load track for override reset: %w", err)
	}

	// Try to read authoritative tag values from the file right now (best-effort).
	var tagInfo *metadata.Info
	var statSize int64 = fileSize
	var statMtime time.Time = mtime
	if root, rerr := s.GetRoot(ctx, rootID); rerr == nil {
		if full, jerr := SafeJoin(root.Path, rel); jerr == nil {
			if info, xerr := metadata.ExtractWithOptions(ctx, full, metadata.ExtractOptions{RootPath: root.Path}); xerr == nil {
				tagInfo = info
				if fi, serr := os.Stat(full); serr == nil {
					statSize = fi.Size()
					statMtime = fi.ModTime().UTC()
				}
			}
		}
	}

	if tagInfo == nil {
		// File unavailable: clear override and clear mtime so next scan cannot skip it.
		tag, uerr := s.pool.Exec(ctx, `
			UPDATE tracks SET metadata_override = '{}'::jsonb, mtime = NULL, updated_at = now() WHERE id = $1
		`, id)
		if uerr != nil {
			return fmt.Errorf("reset metadata overrides: %w", uerr)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	}

	// Clear override in DB first so concurrent readers/upserts no longer see overrides,
	// then re-upsert from tags with an explicitly empty override set so track ID and
	// album cover are preserved while overridden fields are restored from tags.
	tag, uerr := s.pool.Exec(ctx, `
		UPDATE tracks SET metadata_override = '{}'::jsonb, updated_at = now() WHERE id = $1
	`, id)
	if uerr != nil {
		return fmt.Errorf("reset metadata overrides: %w", uerr)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	hexHash := hex.EncodeToString(PathHash(rel))
	existing := map[string]FileState{
		hexHash: {ID: id, Mtime: statMtime, Size: statSize, Overrides: []byte("{}")},
	}
	if _, uerr := s.UpsertTrack(ctx, rootID, rel, tagInfo, statSize, statMtime, coverPath, existing); uerr != nil {
		return fmt.Errorf("restore tag metadata after override reset: %w", uerr)
	}
	return nil
}

func applyOverrides(info *metadata.Info, raw []byte) {
	if len(raw) == 0 {
		return
	}
	var ov map[string]any
	if err := json.Unmarshal(raw, &ov); err != nil {
		return
	}
	if v, ok := ov["title"].(string); ok && strings.TrimSpace(v) != "" {
		info.Title = cleanDBText(v, 1024)
	}
	if v, ok := ov["artist"].(string); ok && strings.TrimSpace(v) != "" {
		info.Artist = cleanDBText(v, 1024)
		info.Artists = []string{info.Artist}
	}
	if v, ok := ov["album"].(string); ok && strings.TrimSpace(v) != "" {
		info.Album = cleanDBText(v, 1024)
	}
	if v, ok := ov["album_artist"].(string); ok && strings.TrimSpace(v) != "" {
		info.AlbumArtist = cleanDBText(v, 1024)
	}
	if v, ok := ov["genre"].(string); ok {
		info.Genre = cleanDBText(v, 256)
	}
	if v, ok := ov["year"].(float64); ok {
		info.Year = int(v)
	}
	if v, ok := ov["track_number"].(float64); ok {
		info.TrackNumber = int(v)
	}
	if v, ok := ov["disc_number"].(float64); ok {
		info.DiscNumber = int(v)
	}
}
