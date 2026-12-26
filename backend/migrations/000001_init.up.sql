-- MusicBox baseline schema: identity, library metadata, and user content.

CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- ---------------------------------------------------------------------------
-- Identity & access
-- ---------------------------------------------------------------------------

CREATE TABLE users (
    id            UUID PRIMARY KEY,
    username      CITEXT NOT NULL UNIQUE,
    display_name  TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
    is_active     BOOLEAN NOT NULL DEFAULT TRUE,
    settings      JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX users_role_idx ON users (role);
CREATE INDEX users_active_idx ON users (is_active);

CREATE TABLE user_sessions (
    id                UUID PRIMARY KEY,
    user_id           UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    refresh_token_hash BYTEA NOT NULL UNIQUE,
    device_name       TEXT NOT NULL DEFAULT '',
    user_agent        TEXT NOT NULL DEFAULT '',
    ip                INET,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at        TIMESTAMPTZ NOT NULL,
    revoked_at        TIMESTAMPTZ
);

CREATE INDEX user_sessions_user_idx ON user_sessions (user_id, created_at DESC);
CREATE INDEX user_sessions_expires_idx ON user_sessions (expires_at);

CREATE TABLE auth_login_attempts (
    id        BIGSERIAL PRIMARY KEY,
    username  CITEXT,
    ip        INET,
    success   BOOLEAN NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX auth_login_attempts_lookup_idx ON auth_login_attempts (username, created_at DESC);
CREATE INDEX auth_login_attempts_ip_idx ON auth_login_attempts (ip, created_at DESC);

-- ---------------------------------------------------------------------------
-- Music library
-- ---------------------------------------------------------------------------

CREATE TABLE library_roots (
    id           UUID PRIMARY KEY,
    path         TEXT NOT NULL UNIQUE,
    label        TEXT NOT NULL DEFAULT '',
    is_enabled   BOOLEAN NOT NULL DEFAULT TRUE,
    last_scan_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE artists (
    id              UUID PRIMARY KEY,
    name            TEXT NOT NULL,
    name_normalized TEXT NOT NULL UNIQUE,
    sort_name       TEXT NOT NULL DEFAULT '',
    bio             TEXT NOT NULL DEFAULT '',
    cover_path      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX artists_name_trgm_idx ON artists USING GIN (name_normalized gin_trgm_ops);

CREATE TABLE albums (
    id               UUID PRIMARY KEY,
    title            TEXT NOT NULL,
    title_normalized TEXT NOT NULL,
    album_artist_id  UUID REFERENCES artists (id) ON DELETE SET NULL,
    year             INT,
    genre            TEXT NOT NULL DEFAULT '',
    cover_path       TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX albums_artist_title_idx ON albums (album_artist_id, title_normalized);
CREATE INDEX albums_title_trgm_idx ON albums USING GIN (title_normalized gin_trgm_ops);
CREATE INDEX albums_year_idx ON albums (year);

CREATE TABLE tracks (
    id                    UUID PRIMARY KEY,
    library_root_id       UUID NOT NULL REFERENCES library_roots (id) ON DELETE CASCADE,
    path                  TEXT NOT NULL,
    path_hash             BYTEA NOT NULL,
    title                 TEXT NOT NULL,
    title_normalized      TEXT NOT NULL,
    album_id              UUID REFERENCES albums (id) ON DELETE SET NULL,
    track_number          INT,
    disc_number           INT,
    year                  INT,
    genre                 TEXT NOT NULL DEFAULT '',
    duration_ms           INT NOT NULL DEFAULT 0,
    bitrate_kbps          INT,
    sample_rate_hz        INT,
    bit_depth             INT,
    channels              INT,
    codec                 TEXT NOT NULL DEFAULT '',
    format                TEXT NOT NULL DEFAULT '',
    file_size             BIGINT NOT NULL DEFAULT 0,
    mtime                 TIMESTAMPTZ,
    isrc                  TEXT NOT NULL DEFAULT '',
    has_embedded_cover    BOOLEAN NOT NULL DEFAULT FALSE,
    replaygain_track_gain REAL,
    replaygain_album_gain REAL,
    scan_status           TEXT NOT NULL DEFAULT 'active' CHECK (scan_status IN ('active', 'missing', 'deleted')),
    added_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Denormalized search text (title + artists + album), maintained by the scanner.
    search_text           TEXT NOT NULL DEFAULT '',
    search_vector         TSVECTOR GENERATED ALWAYS AS (to_tsvector('simple', coalesce(search_text, ''))) STORED,
    UNIQUE (library_root_id, path_hash)
);

CREATE INDEX tracks_album_idx ON tracks (album_id, disc_number, track_number);
CREATE INDEX tracks_added_idx ON tracks (added_at DESC);
CREATE INDEX tracks_genre_idx ON tracks (genre);
CREATE INDEX tracks_year_idx ON tracks (year);
CREATE INDEX tracks_status_idx ON tracks (scan_status);
CREATE INDEX tracks_search_vector_idx ON tracks USING GIN (search_vector);
CREATE INDEX tracks_title_trgm_idx ON tracks USING GIN (title_normalized gin_trgm_ops);

CREATE TABLE track_artists (
    track_id  UUID NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    artist_id UUID NOT NULL REFERENCES artists (id) ON DELETE CASCADE,
    role      TEXT NOT NULL DEFAULT 'main' CHECK (role IN ('main', 'featured', 'album_artist')),
    PRIMARY KEY (track_id, artist_id, role)
);

CREATE INDEX track_artists_artist_idx ON track_artists (artist_id);

CREATE TABLE scan_runs (
    id             UUID PRIMARY KEY,
    root_id        UUID REFERENCES library_roots (id) ON DELETE SET NULL,
    status         TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'completed', 'failed', 'cancelled')),
    started_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at    TIMESTAMPTZ,
    tracks_added   INT NOT NULL DEFAULT 0,
    tracks_updated INT NOT NULL DEFAULT 0,
    tracks_removed INT NOT NULL DEFAULT 0,
    errors_count   INT NOT NULL DEFAULT 0
);

CREATE INDEX scan_runs_started_idx ON scan_runs (started_at DESC);

CREATE TABLE scan_errors (
    id          BIGSERIAL PRIMARY KEY,
    scan_run_id UUID NOT NULL REFERENCES scan_runs (id) ON DELETE CASCADE,
    path        TEXT NOT NULL DEFAULT '',
    error       TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX scan_errors_run_idx ON scan_errors (scan_run_id);

-- ---------------------------------------------------------------------------
-- User content (per-user isolated)
-- ---------------------------------------------------------------------------

CREATE TABLE playlists (
    id          UUID PRIMARY KEY,
    owner_id    UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    cover_path  TEXT NOT NULL DEFAULT '',
    is_public   BOOLEAN NOT NULL DEFAULT FALSE,
    share_token TEXT UNIQUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX playlists_owner_idx ON playlists (owner_id, updated_at DESC);

CREATE TABLE playlist_tracks (
    playlist_id UUID NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
    position    INT NOT NULL,
    track_id    UUID NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    added_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    added_by    UUID REFERENCES users (id) ON DELETE SET NULL,
    PRIMARY KEY (playlist_id, position)
);

CREATE INDEX playlist_tracks_track_idx ON playlist_tracks (track_id);

CREATE TABLE favorites (
    user_id    UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    item_type  TEXT NOT NULL CHECK (item_type IN ('track', 'album', 'artist')),
    item_id    UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, item_type, item_id)
);

CREATE INDEX favorites_user_type_idx ON favorites (user_id, item_type, created_at DESC);

CREATE TABLE play_history (
    id                 BIGSERIAL PRIMARY KEY,
    user_id            UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    track_id           UUID REFERENCES tracks (id) ON DELETE SET NULL,
    played_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    duration_played_ms INT NOT NULL DEFAULT 0,
    device             TEXT NOT NULL DEFAULT ''
);

CREATE INDEX play_history_user_time_idx ON play_history (user_id, played_at DESC);
CREATE INDEX play_history_user_track_idx ON play_history (user_id, track_id);

CREATE TABLE lyrics (
    id         UUID PRIMARY KEY,
    track_id   UUID NOT NULL UNIQUE REFERENCES tracks (id) ON DELETE CASCADE,
    format     TEXT NOT NULL DEFAULT 'txt' CHECK (format IN ('lrc', 'elrc', 'txt')),
    content    TEXT NOT NULL,
    source     TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('embedded', 'file', 'manual')),
    language   TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
