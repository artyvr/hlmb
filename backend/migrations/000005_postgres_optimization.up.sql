-- PostgreSQL schema optimization measured on large-scale EXPLAIN ANALYZE dataset
-- (100k tracks, 1M history rows, 300k playlist_tracks, 200k sessions, 50k scan_runs).
--
-- 1. Cover foreign keys lacking child indexes (prevents Seq Scan of play_history / playlist_tracks
--    during ON DELETE SET NULL triggers). Partial (WHERE col IS NOT NULL) keeps indexes lean on NULLs.
CREATE INDEX IF NOT EXISTS play_history_track_idx
    ON play_history (track_id) WHERE track_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS playlist_tracks_added_by_idx
    ON playlist_tracks (added_by) WHERE added_by IS NOT NULL;

CREATE INDEX IF NOT EXISTS scan_runs_root_idx
    ON scan_runs (root_id) WHERE root_id IS NOT NULL;

-- 2. History keyset index matching exact ORDER BY (user_id, played_at DESC, id DESC) and drop unused indexes:
--    ListHistory used play_history_played_at_idx (30 MB) with filter discards on heavy users; user_track (40 MB)
--    was not used for time-ordered lookups. Dropping unused secondary indexes also cuts INSERT overhead.
DROP INDEX IF EXISTS play_history_user_time_idx;
CREATE INDEX IF NOT EXISTS play_history_user_time_idx
    ON play_history (user_id, played_at DESC, id DESC);

DROP INDEX IF EXISTS play_history_user_track_idx;
DROP INDEX IF EXISTS play_history_played_at_idx;

-- 3. Genre filter keyset index: ListTracks filters lower(genre) and orders by (added_at DESC, id DESC).
--    Partial index streams sorted rows directly (LIMIT 51) instead of bitmap-fetching 10k+ rows and sorting.
CREATE INDEX IF NOT EXISTS tracks_active_genre_lower_added_idx
    ON tracks (lower(genre), added_at DESC, id DESC) WHERE scan_status = 'active';
