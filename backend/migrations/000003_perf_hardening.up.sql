-- Performance indexes and partial index coverage for cursor pagination, catalog filters,
-- reconciliation, active sessions, and background retention maintenance.
-- Non-concurrent CREATE INDEX IF NOT EXISTS so golang-migrate can run in a transaction.

CREATE INDEX IF NOT EXISTS users_created_idx
    ON users (created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS user_sessions_active_user_idx
    ON user_sessions (user_id, expires_at) WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS auth_login_attempts_created_idx
    ON auth_login_attempts (created_at);

CREATE INDEX IF NOT EXISTS tracks_active_added_idx
    ON tracks (added_at DESC, id DESC) WHERE scan_status = 'active';

CREATE INDEX IF NOT EXISTS tracks_active_title_idx
    ON tracks (title_normalized, id) WHERE scan_status = 'active';

CREATE INDEX IF NOT EXISTS tracks_active_year_idx
    ON tracks ((COALESCE(year, -9999)), added_at, id) WHERE scan_status = 'active';

CREATE INDEX IF NOT EXISTS tracks_active_track_order_idx
    ON tracks (album_id, (COALESCE(disc_number, 1)), (COALESCE(track_number, 0)), title_normalized, id)
    WHERE scan_status = 'active';

CREATE INDEX IF NOT EXISTS tracks_active_genre_lower_idx
    ON tracks (lower(genre)) WHERE scan_status = 'active';

CREATE INDEX IF NOT EXISTS tracks_active_genre_list_idx
    ON tracks (genre) WHERE scan_status = 'active' AND genre <> '';

CREATE INDEX IF NOT EXISTS tracks_root_unreconciled_idx
    ON tracks (library_root_id, path_hash) WHERE scan_status IN ('active', 'missing');

CREATE INDEX IF NOT EXISTS track_artists_artist_track_idx
    ON track_artists (artist_id, track_id);

CREATE INDEX IF NOT EXISTS albums_created_idx
    ON albums (created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS artists_created_idx
    ON artists (created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS playlists_public_updated_idx
    ON playlists (updated_at DESC, id DESC) WHERE is_public = true;

CREATE INDEX IF NOT EXISTS scan_runs_running_idx
    ON scan_runs (started_at) WHERE status = 'running';

CREATE INDEX IF NOT EXISTS play_history_played_at_idx
    ON play_history (played_at, id);
