package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// DuplicateTrack is a compact track summary inside a duplicate group.
type DuplicateTrack struct {
	ID         uuid.UUID `json:"id"`
	Title      string    `json:"title"`
	Artist     string    `json:"artist"`
	Album      string    `json:"album"`
	Path       string    `json:"path"`
	DurationMS int       `json:"duration_ms"`
	FileSize   int64     `json:"file_size"`
	ISRC       string    `json:"isrc,omitempty"`
}

// DuplicateGroup groups probable duplicate active tracks found in the library.
type DuplicateGroup struct {
	Key   string           `json:"key"`
	Kind  string           `json:"kind"` // "isrc" or "metadata"
	Items []DuplicateTrack `json:"items"`
}

// DuplicateReport contains read-only duplicate candidates. The scanner never deletes duplicates
// automatically (different pressings or album versions can legitimately share titles/durations).
type DuplicateReport struct {
	ByISRC     []DuplicateGroup `json:"by_isrc"`
	ByMetadata []DuplicateGroup `json:"by_metadata"`
}

// ListDuplicateGroups finds active-track duplicate candidates grouped by ISRC (authoritative recording ID)
// and separately by normalized title + primary artist with duration spread <= 3 seconds (catches cross-format
// duplicates such as FLAC vs MP3 rips). Each section returns at most limit groups.
func (s *Store) ListDuplicateGroups(ctx context.Context, limit int) (*DuplicateReport, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rep := &DuplicateReport{ByISRC: []DuplicateGroup{}, ByMetadata: []DuplicateGroup{}}

	// 1. Exact ISRC duplicates (indexed via partial tracks_isrc_idx).
	isrcRows, err := s.pool.Query(ctx, `
		WITH dup_keys AS (
			SELECT isrc FROM tracks
			WHERE isrc <> '' AND scan_status = 'active'
			GROUP BY isrc HAVING count(*) > 1
			ORDER BY isrc ASC LIMIT $1
		)
		SELECT t.isrc, t.id, t.title, COALESCE(ma.name, 'Unknown Artist'), COALESCE(al.title, ''),
		       t.path, t.duration_ms, t.file_size, t.isrc
		FROM tracks t
		JOIN dup_keys dk ON dk.isrc = t.isrc
		LEFT JOIN albums al ON al.id = t.album_id
		LEFT JOIN LATERAL (
			SELECT a.name FROM track_artists ta JOIN artists a ON a.id = ta.artist_id
			WHERE ta.track_id = t.id AND ta.role = 'main' LIMIT 1
		) ma ON true
		WHERE t.scan_status = 'active' AND t.isrc <> ''
		ORDER BY t.isrc ASC, t.path ASC
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("query isrc duplicates: %w", err)
	}
	isrcOrder := make([]string, 0)
	isrcGroups := make(map[string]*DuplicateGroup)
	for isrcRows.Next() {
		var key string
		var dt DuplicateTrack
		if err := isrcRows.Scan(&key, &dt.ID, &dt.Title, &dt.Artist, &dt.Album, &dt.Path, &dt.DurationMS, &dt.FileSize, &dt.ISRC); err != nil {
			isrcRows.Close()
			return nil, err
		}
		g, ok := isrcGroups[key]
		if !ok {
			g = &DuplicateGroup{Key: key, Kind: "isrc", Items: []DuplicateTrack{}}
			isrcGroups[key] = g
			isrcOrder = append(isrcOrder, key)
		}
		g.Items = append(g.Items, dt)
	}
	isrcRows.Close()
	if err := isrcRows.Err(); err != nil {
		return nil, err
	}
	for _, k := range isrcOrder {
		if g := isrcGroups[k]; len(g.Items) > 1 {
			rep.ByISRC = append(rep.ByISRC, *g)
		}
	}

	// 2. Metadata duplicates: candidate normalized titles with close durations, grouped by (titleNorm, artist).
	metaRows, err := s.pool.Query(ctx, `
		WITH cand_titles AS (
			SELECT title_normalized FROM tracks
			WHERE scan_status = 'active' AND title_normalized <> '' AND duration_ms > 0
			GROUP BY title_normalized
			HAVING count(*) > 1 AND max(duration_ms) - min(duration_ms) <= 3000
			ORDER BY title_normalized ASC LIMIT $1
		)
		SELECT t.title_normalized, t.id, t.title, COALESCE(ma.name, 'Unknown Artist'), COALESCE(al.title, ''),
		       t.path, t.duration_ms, t.file_size, t.isrc
		FROM tracks t
		JOIN cand_titles c ON c.title_normalized = t.title_normalized
		LEFT JOIN albums al ON al.id = t.album_id
		LEFT JOIN LATERAL (
			SELECT a.name FROM track_artists ta JOIN artists a ON a.id = ta.artist_id
			WHERE ta.track_id = t.id AND ta.role = 'main' LIMIT 1
		) ma ON true
		WHERE t.scan_status = 'active'
		ORDER BY t.title_normalized ASC, ma.name ASC NULLS LAST, t.duration_ms ASC, t.path ASC
	`, limit*2)
	if err != nil {
		return nil, fmt.Errorf("query metadata duplicates: %w", err)
	}
	type metaBucket struct {
		title  string
		artist string
		items  []DuplicateTrack
	}
	buckets := map[string]*metaBucket{}
	var order []string
	for metaRows.Next() {
		var tnorm string
		var dt DuplicateTrack
		if err := metaRows.Scan(&tnorm, &dt.ID, &dt.Title, &dt.Artist, &dt.Album, &dt.Path, &dt.DurationMS, &dt.FileSize, &dt.ISRC); err != nil {
			metaRows.Close()
			return nil, err
		}
		bk := tnorm + "\x00" + strings.ToLower(dt.Artist)
		b, ok := buckets[bk]
		if !ok {
			b = &metaBucket{title: dt.Title, artist: dt.Artist, items: []DuplicateTrack{}}
			buckets[bk] = b
			order = append(order, bk)
		}
		b.items = append(b.items, dt)
	}
	metaRows.Close()
	if err := metaRows.Err(); err != nil {
		return nil, err
	}
	count := 0
	for _, bk := range order {
		if count >= limit {
			break
		}
		b := buckets[bk]
		if len(b.items) < 2 {
			continue
		}
		// Verify duration spread within bucket (sorted by duration ascending within same titleNorm+artist).
		minD, maxD := b.items[0].DurationMS, b.items[0].DurationMS
		for _, it := range b.items {
			if it.DurationMS < minD {
				minD = it.DurationMS
			}
			if it.DurationMS > maxD {
				maxD = it.DurationMS
			}
		}
		if maxD-minD > 3000 {
			continue
		}
		rep.ByMetadata = append(rep.ByMetadata, DuplicateGroup{
			Key:   b.title + " | " + b.artist,
			Kind:  "metadata",
			Items: b.items,
		})
		count++
	}
	return rep, nil
}
