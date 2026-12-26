-- Roll back performance indexes added by 000003_perf_hardening.

DROP INDEX IF EXISTS play_history_played_at_idx;
DROP INDEX IF EXISTS scan_runs_running_idx;
DROP INDEX IF EXISTS playlists_public_updated_idx;
DROP INDEX IF EXISTS artists_created_idx;
DROP INDEX IF EXISTS albums_created_idx;
DROP INDEX IF EXISTS track_artists_artist_track_idx;
DROP INDEX IF EXISTS tracks_root_unreconciled_idx;
DROP INDEX IF EXISTS tracks_active_genre_list_idx;
DROP INDEX IF EXISTS tracks_active_genre_lower_idx;
DROP INDEX IF EXISTS tracks_active_track_order_idx;
DROP INDEX IF EXISTS tracks_active_year_idx;
DROP INDEX IF EXISTS tracks_active_title_idx;
DROP INDEX IF EXISTS tracks_active_added_idx;
DROP INDEX IF EXISTS auth_login_attempts_created_idx;
DROP INDEX IF EXISTS user_sessions_active_user_idx;
DROP INDEX IF EXISTS users_created_idx;
