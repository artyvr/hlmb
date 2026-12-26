-- Deterministic album identity and catalog view for scanner upserts.
CREATE UNIQUE INDEX albums_identity_key
    ON albums (title_normalized, COALESCE(album_artist_id, '00000000-0000-0000-0000-000000000000'::uuid));

-- Admin metadata overrides survive subsequent filesystem rescans.
ALTER TABLE tracks ADD COLUMN metadata_override JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE VIEW track_details AS
SELECT
    t.id, t.library_root_id, t.path, t.title, t.title_normalized,
    COALESCE(main_artist.name, 'Unknown Artist') AS artist,
    COALESCE(al.title, 'Unknown Album') AS album,
    COALESCE(album_artist.name, COALESCE(main_artist.name, 'Unknown Artist')) AS album_artist,
    t.track_number, t.disc_number, t.year, t.genre, t.duration_ms,
    t.bitrate_kbps, t.sample_rate_hz, t.bit_depth, t.channels,
    t.codec, t.format, t.file_size, t.mtime, t.isrc,
    t.has_embedded_cover, t.replaygain_track_gain, t.replaygain_album_gain,
    COALESCE(al.cover_path, '') AS cover_path,
    t.scan_status, t.added_at, t.updated_at, t.search_text, t.metadata_override
FROM tracks t
LEFT JOIN albums al ON al.id = t.album_id
LEFT JOIN LATERAL (
    SELECT a.name FROM track_artists ta
    JOIN artists a ON a.id = ta.artist_id
    WHERE ta.track_id = t.id AND ta.role = 'main'
    LIMIT 1
) main_artist ON TRUE
LEFT JOIN artists album_artist ON album_artist.id = al.album_artist_id;
