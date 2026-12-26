package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/metadata"
)

var (
	ErrNotFound      = errors.New("library resource not found")
	ErrConflict      = errors.New("library resource conflict")
	ErrInvalidCursor = errors.New("invalid cursor")
	ErrValidation    = errors.New("validation error")
)

const nilAlbumArtistUUID = "00000000-0000-0000-0000-000000000000"

// Root represents a configured directory to scan.
type Root struct {
	ID         uuid.UUID  `json:"id"`
	Path       string     `json:"path"`
	Label      string     `json:"label"`
	IsEnabled  bool       `json:"is_enabled"`
	LastScanAt *time.Time `json:"last_scan_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

// ScanRun tracks one scan execution.
type ScanRun struct {
	ID            uuid.UUID  `json:"id"`
	RootID        *uuid.UUID `json:"root_id"`
	Status        string     `json:"status"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at"`
	TracksAdded   int        `json:"tracks_added"`
	TracksUpdated int        `json:"tracks_updated"`
	TracksRemoved int        `json:"tracks_removed"`
	ErrorsCount   int        `json:"errors_count"`
}

// ScanError is a single filesystem/metadata failure recorded during a scan.
type ScanError struct {
	ID        int64     `json:"id"`
	ScanRunID uuid.UUID `json:"scan_run_id"`
	Path      string    `json:"path"`
	Error     string    `json:"error"`
	CreatedAt time.Time `json:"created_at"`
}

// TrackInfo is a catalog track joined with artist/album names.
type TrackInfo struct {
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

// FileState is the previously scanned state of a file on disk.
type FileState struct {
	ID        uuid.UUID
	Mtime     time.Time
	Size      int64
	Overrides []byte
}

// UpsertResult summarizes one persisted track.
type UpsertResult struct {
	TrackID uuid.UUID
	Added   bool
	Cover   string
}

// Store provides PostgreSQL persistence for library roots, scans and catalog entities.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore creates a library store.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// --- Library roots ---

func scanRoot(row pgx.Row) (*Root, error) {
	var r Root
	err := row.Scan(&r.ID, &r.Path, &r.Label, &r.IsEnabled, &r.LastScanAt, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan library root: %w", err)
	}
	return &r, nil
}

// ListRoots returns all configured library roots.
func (s *Store) ListRoots(ctx context.Context) ([]Root, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, path, label, is_enabled, last_scan_at, created_at
		FROM library_roots ORDER BY created_at ASC, path ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list library roots: %w", err)
	}
	defer rows.Close()
	out := make([]Root, 0)
	for rows.Next() {
		var r Root
		if err := rows.Scan(&r.ID, &r.Path, &r.Label, &r.IsEnabled, &r.LastScanAt, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan library root row: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRoot returns a root by ID.
func (s *Store) GetRoot(ctx context.Context, id uuid.UUID) (*Root, error) {
	return scanRoot(s.pool.QueryRow(ctx, `
		SELECT id, path, label, is_enabled, last_scan_at, created_at
		FROM library_roots WHERE id = $1
	`, id))
}

// CreateRoot inserts a new library root.
func (s *Store) CreateRoot(ctx context.Context, path, label string, enabled bool) (*Root, error) {
	id := uuid.New()
	r, err := scanRoot(s.pool.QueryRow(ctx, `
		INSERT INTO library_roots (id, path, label, is_enabled)
		VALUES ($1, $2, $3, $4)
		RETURNING id, path, label, is_enabled, last_scan_at, created_at
	`, id, path, label, enabled))
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrConflict
		}
		return nil, err
	}
	return r, nil
}

// UpdateRoot patches label/enabled state of a root and returns the updated record.
func (s *Store) UpdateRoot(ctx context.Context, id uuid.UUID, label *string, enabled *bool) (*Root, error) {
	var sets []string
	var args []any
	next := 1
	if label != nil {
		sets = append(sets, fmt.Sprintf("label = $%d", next))
		args = append(args, *label)
		next++
	}
	if enabled != nil {
		sets = append(sets, fmt.Sprintf("is_enabled = $%d", next))
		args = append(args, *enabled)
		next++
	}
	if len(sets) == 0 {
		return s.GetRoot(ctx, id)
	}
	args = append(args, id)
	return scanRoot(s.pool.QueryRow(ctx, fmt.Sprintf(`
		UPDATE library_roots SET %s WHERE id = $%d
		RETURNING id, path, label, is_enabled, last_scan_at, created_at
	`, strings.Join(sets, ", "), next), args...))
}

// DeleteRoot removes a root and cascades its tracks.
func (s *Store) DeleteRoot(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM library_roots WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete library root: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Scan runs ---

func scanRun(row pgx.Row) (*ScanRun, error) {
	var r ScanRun
	err := row.Scan(&r.ID, &r.RootID, &r.Status, &r.StartedAt, &r.FinishedAt,
		&r.TracksAdded, &r.TracksUpdated, &r.TracksRemoved, &r.ErrorsCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan run: %w", err)
	}
	return &r, nil
}

// StartScanRun creates a new running scan record.
func (s *Store) StartScanRun(ctx context.Context, rootID *uuid.UUID) (*ScanRun, error) {
	return scanRun(s.pool.QueryRow(ctx, `
		INSERT INTO scan_runs (id, root_id, status) VALUES ($1, $2, 'running')
		RETURNING id, root_id, status, started_at, finished_at,
		          tracks_added, tracks_updated, tracks_removed, errors_count
	`, uuid.New(), rootID))
}

// FinishScanRun records final counters and status.
func (s *Store) FinishScanRun(ctx context.Context, id uuid.UUID, status string, added, updated, removed, errorsCount int) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE scan_runs
		SET status = $1, finished_at = now(),
		    tracks_added = $2, tracks_updated = $3, tracks_removed = $4, errors_count = $5
		WHERE id = $6
	`, status, added, updated, removed, errorsCount, id)
	if err != nil {
		return fmt.Errorf("finish scan run: %w", err)
	}
	return nil
}

// RecordScanError appends one scan error.
func (s *Store) RecordScanError(ctx context.Context, runID uuid.UUID, path, errMsg string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO scan_errors (scan_run_id, path, error) VALUES ($1, $2, $3)
	`, runID, path, truncateError(errMsg))
	if err != nil {
		return fmt.Errorf("record scan error: %w", err)
	}
	return nil
}

func truncateError(s string) string {
	if len(s) > 2000 {
		return s[:2000]
	}
	return s
}

// GetScanRun returns a scan run by ID.
func (s *Store) GetScanRun(ctx context.Context, id uuid.UUID) (*ScanRun, error) {
	return scanRun(s.pool.QueryRow(ctx, `
		SELECT id, root_id, status, started_at, finished_at,
		       tracks_added, tracks_updated, tracks_removed, errors_count
		FROM scan_runs WHERE id = $1
	`, id))
}

// ListScanRuns returns recent scan runs.
func (s *Store) ListScanRuns(ctx context.Context, limit int) ([]ScanRun, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, root_id, status, started_at, finished_at,
		       tracks_added, tracks_updated, tracks_removed, errors_count
		FROM scan_runs ORDER BY started_at DESC LIMIT $1
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("list scan runs: %w", err)
	}
	defer rows.Close()
	out := make([]ScanRun, 0)
	for rows.Next() {
		var r ScanRun
		if err := rows.Scan(&r.ID, &r.RootID, &r.Status, &r.StartedAt, &r.FinishedAt,
			&r.TracksAdded, &r.TracksUpdated, &r.TracksRemoved, &r.ErrorsCount); err != nil {
			return nil, fmt.Errorf("scan run row: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListScanErrors returns errors recorded for a scan run.
func (s *Store) ListScanErrors(ctx context.Context, runID uuid.UUID, limit int) ([]ScanError, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, scan_run_id, path, error, created_at
		FROM scan_errors WHERE scan_run_id = $1 ORDER BY id ASC LIMIT $2
	`, runID, limit)
	if err != nil {
		return nil, fmt.Errorf("list scan errors: %w", err)
	}
	defer rows.Close()
	out := make([]ScanError, 0)
	for rows.Next() {
		var e ScanError
		if err := rows.Scan(&e.ID, &e.ScanRunID, &e.Path, &e.Error, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan error row: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// --- Catalog persistence ---

// PathHash returns the SHA-256 of a relative path.
func PathHash(rel string) []byte {
	sum := sha256.Sum256([]byte(rel))
	return sum[:]
}

// LoadFileStates returns the current tracks of a root keyed by hex-encoded path hash.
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

// cleanDBText strips NUL and invalid UTF-8 sequences and bounds length so Postgres TEXT/JSONB never rejects rows.
func cleanDBText(s string, maxBytes int) string {
	s = strings.ToValidUTF8(s, "")
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	if maxBytes > 0 && len(s) > maxBytes {
		s = s[:maxBytes]
		for !utf8.ValidString(s) && len(s) > 0 {
			s = s[:len(s)-1]
		}
	}
	return strings.TrimSpace(s)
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

// FailStaleScanRuns marks running scan runs as failed (used at startup and by the janitor).
// When olderThan > 0, only runs started more than olderThan ago are affected.
func (s *Store) FailStaleScanRuns(ctx context.Context, olderThan time.Duration) (int64, error) {
	query := `UPDATE scan_runs SET status = 'failed', finished_at = now() WHERE status = 'running'`
	var args []any
	if olderThan > 0 {
		query += ` AND started_at < $1`
		args = append(args, time.Now().Add(-olderThan))
	}
	tag, err := s.pool.Exec(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("fail stale scan runs: %w", err)
	}
	return tag.RowsAffected(), nil
}

// MarkRootScanned updates last_scan_at for a root.
func (s *Store) MarkRootScanned(ctx context.Context, rootID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE library_roots SET last_scan_at = now() WHERE id = $1`, rootID)
	return err
}

// --- Metadata overrides & inspection ---

// TrackPatch describes admin-editable track fields.
type TrackPatch struct {
	Title       *string `json:"title"`
	Artist      *string `json:"artist"`
	Album       *string `json:"album"`
	AlbumArtist *string `json:"album_artist"`
	Year        *int    `json:"year"`
	Genre       *string `json:"genre"`
	TrackNumber *int    `json:"track_number"`
	DiscNumber  *int    `json:"disc_number"`
}

// UpdateTrackMetadata overrides fields that the scanner otherwise refreshes.
// Overrides are persisted in tracks.metadata_override so rescans preserve them.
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

// GetTrack returns a track by ID joined with artist/album names.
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

// ListTracks returns a page of tracks (admin/library inspection).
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

// Stats summarizes library contents.
type Stats struct {
	Roots    int `json:"roots"`
	Tracks   int `json:"tracks"`
	Albums   int `json:"albums"`
	Artists  int `json:"artists"`
	Missing  int `json:"missing"`
	ScanRuns int `json:"scan_runs"`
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

func nullableInt(v int) *int {
	if v <= 0 {
		return nil
	}
	return &v
}

func nullableIntDeref(v *int) *int {
	if v == nil || *v <= 0 {
		return nil
	}
	return v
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
			if info, xerr := metadata.Extract(ctx, full); xerr == nil {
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

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
