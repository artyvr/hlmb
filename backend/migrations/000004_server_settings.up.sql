-- Key-value storage for administrator-managed runtime settings persisted in PostgreSQL.
-- Used for client download links (key = 'client_downloads') and future server-side settings.

CREATE TABLE server_settings (
    key        TEXT PRIMARY KEY,
    value      JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
