-- Roll back 000005 PostgreSQL index changes to exact v4 index set.

DROP INDEX IF EXISTS tracks_active_genre_lower_added_idx;

DROP INDEX IF EXISTS play_history_user_time_idx;
CREATE INDEX IF NOT EXISTS play_history_user_time_idx
    ON play_history (user_id, played_at DESC);

CREATE INDEX IF NOT EXISTS play_history_user_track_idx
    ON play_history (user_id, track_id);

CREATE INDEX IF NOT EXISTS play_history_played_at_idx
    ON play_history (played_at, id);

DROP INDEX IF EXISTS scan_runs_root_idx;
DROP INDEX IF EXISTS playlist_tracks_added_by_idx;
DROP INDEX IF EXISTS play_history_track_idx;
