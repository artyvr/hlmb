package content

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound   = errors.New("content not found")
	ErrForbidden  = errors.New("forbidden")
	ErrValidation = errors.New("validation error")
)

const (
	MaxPlaylistNameRunes  = 200
	MaxPlaylistDescRunes  = 2000
	MaxLyricsContentBytes = 256 << 10
	MaxPlayDurationMS     = 86_400_000
)

// ValidatePlaylistName trims and validates a playlist name (1..200 runes, UTF-8, no NUL).
func ValidatePlaylistName(name string) (string, error) {
	if !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("%w: name must be valid UTF-8 without NUL bytes", ErrValidation)
	}
	trimmed := strings.TrimSpace(name)
	n := utf8.RuneCountInString(trimmed)
	if n < 1 || n > MaxPlaylistNameRunes {
		return "", fmt.Errorf("%w: name must be between 1 and %d characters after trimming", ErrValidation, MaxPlaylistNameRunes)
	}
	return trimmed, nil
}

// ValidatePlaylistDescription validates and trims a playlist description (<=2000 runes).
func ValidatePlaylistDescription(desc string) (string, error) {
	if !utf8.ValidString(desc) || strings.ContainsRune(desc, 0) {
		return "", fmt.Errorf("%w: description must be valid UTF-8 without NUL bytes", ErrValidation)
	}
	if utf8.RuneCountInString(desc) > MaxPlaylistDescRunes {
		return "", fmt.Errorf("%w: description must be at most %d characters", ErrValidation, MaxPlaylistDescRunes)
	}
	return strings.TrimSpace(desc), nil
}

func validateCleanText(field, s string, maxRunes int) error {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return fmt.Errorf("%w: %s must be valid UTF-8 without NUL bytes", ErrValidation, field)
	}
	if maxRunes > 0 && utf8.RuneCountInString(s) > maxRunes {
		return fmt.Errorf("%w: %s must be at most %d characters", ErrValidation, field, maxRunes)
	}
	return nil
}

type Store struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

type Playlist struct {
	ID          uuid.UUID `json:"id"`
	OwnerID     uuid.UUID `json:"owner_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CoverPath   string    `json:"cover_path,omitempty"`
	IsPublic    bool      `json:"is_public"`
	ShareToken  *string   `json:"share_token"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	TrackCount  int       `json:"track_count"`
}

type PlaylistTrack struct {
	Position   int       `json:"position"`
	TrackID    uuid.UUID `json:"track_id"`
	Title      string    `json:"title"`
	Artist     string    `json:"artist"`
	Album      string    `json:"album"`
	DurationMS int       `json:"duration_ms"`
}

func (s *Store) CreatePlaylist(ctx context.Context, ownerID uuid.UUID, name, description string, isPublic bool) (*Playlist, error) {
	name, err := ValidatePlaylistName(name)
	if err != nil {
		return nil, err
	}
	description, err = ValidatePlaylistDescription(description)
	if err != nil {
		return nil, err
	}
	var p Playlist
	err = s.pool.QueryRow(ctx, `
		INSERT INTO playlists (id, owner_id, name, description, is_public)
		VALUES ($1,$2,$3,$4,$5)
		RETURNING id, owner_id, name, description, cover_path, is_public, share_token, created_at, updated_at, 0
	`, uuid.New(), ownerID, name, description, isPublic).Scan(
		&p.ID, &p.OwnerID, &p.Name, &p.Description, &p.CoverPath, &p.IsPublic, &p.ShareToken, &p.CreatedAt, &p.UpdatedAt, &p.TrackCount)
	if err != nil {
		return nil, fmt.Errorf("create playlist: %w", err)
	}
	return &p, nil
}

func (s *Store) ListPlaylists(ctx context.Context, ownerID uuid.UUID) ([]Playlist, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.id,p.owner_id,p.name,p.description,p.cover_path,p.is_public,p.share_token,p.created_at,p.updated_at,
		       (SELECT count(*) FROM playlist_tracks pt WHERE pt.playlist_id=p.id) AS track_count
		FROM playlists p WHERE p.owner_id=$1 OR p.is_public=true ORDER BY p.updated_at DESC, p.id DESC
	`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Playlist{}
	for rows.Next() {
		var p Playlist
		if err := rows.Scan(&p.ID, &p.OwnerID, &p.Name, &p.Description, &p.CoverPath, &p.IsPublic, &p.ShareToken, &p.CreatedAt, &p.UpdatedAt, &p.TrackCount); err != nil {
			return nil, err
		}
		if p.OwnerID != ownerID {
			p.ShareToken = nil
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetPlaylist(ctx context.Context, id, userID uuid.UUID) (*Playlist, []PlaylistTrack, error) {
	var p Playlist
	err := s.pool.QueryRow(ctx, `
		SELECT p.id,p.owner_id,p.name,p.description,p.cover_path,p.is_public,p.share_token,p.created_at,p.updated_at,
		       (SELECT count(*) FROM playlist_tracks pt WHERE pt.playlist_id=p.id)
		FROM playlists p WHERE p.id=$1
	`, id).Scan(&p.ID, &p.OwnerID, &p.Name, &p.Description, &p.CoverPath, &p.IsPublic, &p.ShareToken, &p.CreatedAt, &p.UpdatedAt, &p.TrackCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	if p.OwnerID != userID && !p.IsPublic {
		return nil, nil, ErrForbidden
	}
	if p.OwnerID != userID {
		p.ShareToken = nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT pt.position, pt.track_id, t.title,
		       COALESCE((SELECT a.name FROM track_artists ta JOIN artists a ON a.id=ta.artist_id WHERE ta.track_id=t.id AND ta.role='main' LIMIT 1),'Unknown Artist'),
		       COALESCE(al.title,'Unknown Album'), t.duration_ms
		FROM playlist_tracks pt
		JOIN tracks t ON t.id=pt.track_id
		LEFT JOIN albums al ON al.id=t.album_id
		WHERE pt.playlist_id=$1 ORDER BY pt.position ASC
	`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	tracks := []PlaylistTrack{}
	for rows.Next() {
		var it PlaylistTrack
		if err := rows.Scan(&it.Position, &it.TrackID, &it.Title, &it.Artist, &it.Album, &it.DurationMS); err != nil {
			return nil, nil, err
		}
		tracks = append(tracks, it)
	}
	return &p, tracks, rows.Err()
}

func (s *Store) UpdatePlaylist(ctx context.Context, id, ownerID uuid.UUID, name, description *string, isPublic *bool) (*Playlist, error) {
	if name != nil {
		v, err := ValidatePlaylistName(*name)
		if err != nil {
			return nil, err
		}
		name = &v
	}
	if description != nil {
		v, err := ValidatePlaylistDescription(*description)
		if err != nil {
			return nil, err
		}
		description = &v
	}
	var p Playlist
	err := s.pool.QueryRow(ctx, `
		UPDATE playlists SET name=COALESCE($1,name), description=COALESCE($2,description), is_public=COALESCE($3,is_public), updated_at=now()
		WHERE id=$4 AND owner_id=$5
		RETURNING id, owner_id, name, description, cover_path, is_public, share_token, created_at, updated_at,
		          (SELECT count(*) FROM playlist_tracks pt WHERE pt.playlist_id=playlists.id)
	`, name, description, isPublic, id, ownerID).Scan(&p.ID, &p.OwnerID, &p.Name, &p.Description, &p.CoverPath, &p.IsPublic, &p.ShareToken, &p.CreatedAt, &p.UpdatedAt, &p.TrackCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Store) DeletePlaylist(ctx context.Context, id, ownerID uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM playlists WHERE id=$1 AND owner_id=$2`, id, ownerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// lockOwnedPlaylist locks a playlist row FOR UPDATE inside tx and verifies ownership.
func lockOwnedPlaylist(ctx context.Context, tx pgx.Tx, playlistID, ownerID uuid.UUID) error {
	var owner uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT owner_id FROM playlists WHERE id=$1 FOR UPDATE`, playlistID).Scan(&owner); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if owner != ownerID {
		return ErrForbidden
	}
	return nil
}

func (s *Store) AddTrack(ctx context.Context, playlistID, ownerID, trackID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockOwnedPlaylist(ctx, tx, playlistID, ownerID); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tracks WHERE id=$1)`, trackID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO playlist_tracks (playlist_id, position, track_id, added_by)
		VALUES ($1, COALESCE((SELECT max(position)+1 FROM playlist_tracks WHERE playlist_id=$1), 1), $2, $3)
	`, playlistID, trackID, ownerID)
	if err != nil {
		return fmt.Errorf("add track to playlist: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE playlists SET updated_at=now() WHERE id=$1`, playlistID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RemoveTrack(ctx context.Context, playlistID, ownerID, trackID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockOwnedPlaylist(ctx, tx, playlistID, ownerID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM playlist_tracks WHERE playlist_id=$1 AND track_id=$2`, playlistID, trackID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE playlists SET updated_at=now() WHERE id=$1`, playlistID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) Reorder(ctx context.Context, playlistID, ownerID uuid.UUID, trackIDs []uuid.UUID) error {
	if trackIDs == nil {
		return fmt.Errorf("%w: track_ids must be a non-null array", ErrValidation)
	}
	seen := make(map[uuid.UUID]bool, len(trackIDs))
	for _, tid := range trackIDs {
		if tid == uuid.Nil {
			return fmt.Errorf("%w: track_ids must contain valid UUIDs", ErrValidation)
		}
		if seen[tid] {
			return fmt.Errorf("%w: track_ids must not contain duplicate track IDs", ErrValidation)
		}
		seen[tid] = true
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockOwnedPlaylist(ctx, tx, playlistID, ownerID); err != nil {
		return err
	}

	rows, err := tx.Query(ctx, `SELECT track_id FROM playlist_tracks WHERE playlist_id=$1`, playlistID)
	if err != nil {
		return err
	}
	currentSet := make(map[uuid.UUID]bool)
	for rows.Next() {
		var tid uuid.UUID
		if err := rows.Scan(&tid); err != nil {
			rows.Close()
			return err
		}
		currentSet[tid] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(trackIDs) != len(currentSet) {
		return fmt.Errorf("%w: track_ids must contain exactly the playlist's current track IDs", ErrValidation)
	}
	for _, tid := range trackIDs {
		if !currentSet[tid] {
			return fmt.Errorf("%w: track_ids must equal the playlist's current track IDs", ErrValidation)
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM playlist_tracks WHERE playlist_id=$1`, playlistID); err != nil {
		return err
	}
	if len(trackIDs) > 0 {
		b := &pgx.Batch{}
		for i, tid := range trackIDs {
			b.Queue(`INSERT INTO playlist_tracks (playlist_id, position, track_id, added_by) VALUES ($1,$2,$3,$4)`, playlistID, i+1, tid, ownerID)
		}
		br := tx.SendBatch(ctx, b)
		for range b.Len() {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return err
			}
		}
		if err := br.Close(); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE playlists SET updated_at=now() WHERE id=$1`, playlistID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) Share(ctx context.Context, playlistID, ownerID uuid.UUID, enable bool) (*string, error) {
	var token *string
	if enable {
		b := make([]byte, 18)
		_, _ = rand.Read(b)
		v := base64.RawURLEncoding.EncodeToString(b)
		token = &v
	}
	err := s.pool.QueryRow(ctx, `
		UPDATE playlists SET share_token=$1::text, is_public = CASE WHEN $1::text IS NOT NULL THEN true ELSE is_public END, updated_at=now()
		WHERE id=$2 AND owner_id=$3 RETURNING share_token
	`, token, playlistID, ownerID).Scan(&token)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return token, err
}

type Favorite struct {
	ItemType  string    `json:"item_type"`
	ItemID    uuid.UUID `json:"item_id"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) AddFavorite(ctx context.Context, userID uuid.UUID, itemType string, itemID uuid.UUID) error {
	if !ValidateItemType(itemType) || itemID == uuid.Nil {
		return fmt.Errorf("%w: invalid favorite item", ErrValidation)
	}
	var exists bool
	var query string
	switch itemType {
	case "track":
		query = `SELECT EXISTS(SELECT 1 FROM tracks WHERE id=$1)`
	case "album":
		query = `SELECT EXISTS(SELECT 1 FROM albums WHERE id=$1)`
	case "artist":
		query = `SELECT EXISTS(SELECT 1 FROM artists WHERE id=$1)`
	}
	if err := s.pool.QueryRow(ctx, query, itemID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO favorites (user_id,item_type,item_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, userID, itemType, itemID)
	return err
}
func (s *Store) RemoveFavorite(ctx context.Context, userID uuid.UUID, itemType string, itemID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM favorites WHERE user_id=$1 AND item_type=$2 AND item_id=$3`, userID, itemType, itemID)
	return err
}
func (s *Store) ListFavorites(ctx context.Context, userID uuid.UUID, itemType string) ([]Favorite, error) {
	rows, err := s.pool.Query(ctx, `SELECT item_type,item_id,created_at FROM favorites WHERE user_id=$1 AND ($2='' OR item_type=$2) ORDER BY created_at DESC LIMIT 500`, userID, itemType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Favorite{}
	for rows.Next() {
		var f Favorite
		if err := rows.Scan(&f.ItemType, &f.ItemID, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

type HistoryEntry struct {
	ID               int64      `json:"id"`
	TrackID          *uuid.UUID `json:"track_id,omitempty"`
	Title            string     `json:"title"`
	Artist           string     `json:"artist"`
	PlayedAt         time.Time  `json:"played_at"`
	DurationPlayedMS int        `json:"duration_played_ms"`
	Device           string     `json:"device"`
}

func (s *Store) RecordPlay(ctx context.Context, userID uuid.UUID, trackID uuid.UUID, durationMS int, device string) error {
	if trackID == uuid.Nil || durationMS < 0 || durationMS > MaxPlayDurationMS {
		return fmt.Errorf("%w: invalid duration_played_ms or track_id", ErrValidation)
	}
	if err := validateCleanText("device", device, 128); err != nil {
		return err
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tracks WHERE id=$1)`, trackID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO play_history (user_id,track_id,duration_played_ms,device) VALUES ($1,$2,$3,$4)`, userID, trackID, durationMS, strings.TrimSpace(device))
	return err
}
func (s *Store) ListHistory(ctx context.Context, userID uuid.UUID, limit int) ([]HistoryEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT h.id, h.track_id, COALESCE(t.title,'Deleted track'),
		       COALESCE((SELECT a.name FROM track_artists ta JOIN artists a ON a.id=ta.artist_id WHERE ta.track_id=t.id AND ta.role='main' LIMIT 1),''),
		       h.played_at, h.duration_played_ms, h.device
		FROM play_history h LEFT JOIN tracks t ON t.id=h.track_id
		WHERE h.user_id=$1 ORDER BY h.played_at DESC, h.id DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var e HistoryEntry
		if err := rows.Scan(&e.ID, &e.TrackID, &e.Title, &e.Artist, &e.PlayedAt, &e.DurationPlayedMS, &e.Device); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
func (s *Store) ClearHistory(ctx context.Context, userID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM play_history WHERE user_id=$1`, userID)
	return err
}

func (s *Store) TopTracks(ctx context.Context, userID uuid.UUID, period string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	interval := "100 years"
	if period == "7d" {
		interval = "7 days"
	} else if period == "30d" {
		interval = "30 days"
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.title,
		       COALESCE((SELECT a.name FROM track_artists ta JOIN artists a ON a.id=ta.artist_id WHERE ta.track_id=t.id AND ta.role='main' LIMIT 1),'Unknown Artist') as artist,
		       count(*)::int as plays
		FROM play_history h JOIN tracks t ON t.id=h.track_id
		WHERE h.user_id=$1 AND h.played_at > now() - $2::interval
		GROUP BY t.id,t.title ORDER BY plays DESC, t.title ASC LIMIT $3`, userID, interval, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var title, artist string
		var plays int
		if err := rows.Scan(&id, &title, &artist, &plays); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "title": title, "artist": artist, "plays": plays})
	}
	return out, rows.Err()
}

type Lyrics struct {
	ID        uuid.UUID `json:"id"`
	TrackID   uuid.UUID `json:"track_id"`
	Format    string    `json:"format"`
	Content   string    `json:"content"`
	Source    string    `json:"source"`
	Language  string    `json:"language"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (s *Store) GetLyrics(ctx context.Context, trackID uuid.UUID) (*Lyrics, error) {
	var l Lyrics
	err := s.pool.QueryRow(ctx, `SELECT id,track_id,format,content,source,language,updated_at FROM lyrics WHERE track_id=$1`, trackID).Scan(&l.ID, &l.TrackID, &l.Format, &l.Content, &l.Source, &l.Language, &l.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &l, err
}
func (s *Store) UpsertLyrics(ctx context.Context, trackID uuid.UUID, format, content, source, language string) (*Lyrics, error) {
	if format == "" {
		format = "txt"
	}
	if source == "" {
		source = "manual"
	}
	switch format {
	case "lrc", "elrc", "txt":
	default:
		return nil, fmt.Errorf("%w: format must be one of lrc, elrc, txt", ErrValidation)
	}
	switch source {
	case "embedded", "file", "manual":
	default:
		return nil, fmt.Errorf("%w: source must be one of embedded, file, manual", ErrValidation)
	}
	if err := validateCleanText("language", language, 32); err != nil {
		return nil, err
	}
	if strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("%w: content is required and must not be blank", ErrValidation)
	}
	if len(content) > MaxLyricsContentBytes {
		return nil, fmt.Errorf("%w: content must be at most 256 KiB", ErrValidation)
	}
	if err := validateCleanText("content", content, 0); err != nil {
		return nil, err
	}
	if trackID == uuid.Nil {
		return nil, ErrNotFound
	}
	var trackExists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tracks WHERE id=$1)`, trackID).Scan(&trackExists); err != nil {
		return nil, err
	}
	if !trackExists {
		return nil, ErrNotFound
	}
	var l Lyrics
	err := s.pool.QueryRow(ctx, `
		INSERT INTO lyrics (id,track_id,format,content,source,language) VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (track_id) DO UPDATE SET format=EXCLUDED.format, content=EXCLUDED.content, source=EXCLUDED.source, language=EXCLUDED.language, updated_at=now()
		RETURNING id,track_id,format,content,source,language,updated_at
	`, uuid.New(), trackID, format, content, source, language).Scan(&l.ID, &l.TrackID, &l.Format, &l.Content, &l.Source, &l.Language, &l.UpdatedAt)
	return &l, err
}

func ValidateItemType(t string) bool { return t == "track" || t == "album" || t == "artist" }

func (s *Store) ExportM3U(ctx context.Context, playlistID, userID uuid.UUID) (string, string, error) {
	p, tracks, err := s.GetPlaylist(ctx, playlistID, userID)
	if err != nil {
		return "", "", err
	}
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for _, t := range tracks {
		b.WriteString(fmt.Sprintf("#EXTINF:%d,%s - %s\n", t.DurationMS/1000, t.Artist, t.Title))
		b.WriteString("/api/v1/tracks/" + t.TrackID.String() + "/stream\n")
	}
	return p.Name + ".m3u8", b.String(), nil
}

// TopAlbums returns most-played albums for a user in the given period.
func (s *Store) TopAlbums(ctx context.Context, userID uuid.UUID, period string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	interval := "100 years"
	if period == "7d" {
		interval = "7 days"
	} else if period == "30d" {
		interval = "30 days"
	}
	rows, err := s.pool.Query(ctx, `
		WITH agg AS (
			SELECT t.album_id, count(*)::int AS plays
			FROM play_history h
			JOIN tracks t ON t.id=h.track_id
			JOIN albums al ON al.id=t.album_id
			WHERE h.user_id=$1 AND h.played_at > now() - $2::interval
			GROUP BY t.album_id
		)
		SELECT al.id, al.title, COALESCE(ar.name,''), agg.plays
		FROM agg
		JOIN albums al ON al.id=agg.album_id
		LEFT JOIN artists ar ON ar.id=al.album_artist_id
		ORDER BY agg.plays DESC, al.title ASC LIMIT $3`, userID, interval, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var title, artist string
		var plays int
		if err := rows.Scan(&id, &title, &artist, &plays); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "title": title, "artist": artist, "plays": plays})
	}
	return out, rows.Err()
}

// TopArtists returns most-played main artists for a user in the given period.
func (s *Store) TopArtists(ctx context.Context, userID uuid.UUID, period string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	interval := "100 years"
	if period == "7d" {
		interval = "7 days"
	} else if period == "30d" {
		interval = "30 days"
	}
	rows, err := s.pool.Query(ctx, `
		SELECT ar.id, ar.name, count(*)::int AS plays
		FROM play_history h
		JOIN tracks t ON t.id=h.track_id
		JOIN track_artists ta ON ta.track_id=t.id AND ta.role='main'
		JOIN artists ar ON ar.id=ta.artist_id
		WHERE h.user_id=$1 AND h.played_at > now() - $2::interval
		GROUP BY ar.id, ar.name
		ORDER BY plays DESC, ar.name ASC LIMIT $3`, userID, interval, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		var plays int
		if err := rows.Scan(&id, &name, &plays); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "plays": plays})
	}
	return out, rows.Err()
}
