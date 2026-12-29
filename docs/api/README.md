# MusicBox HTTP & WebSocket API (v1)

OpenAPI 3.1 specification: [`openapi.yaml`](openapi.yaml) (checked against the live chi router — all 78 route/method pairs match, including `HEAD` and infra probes).

Verify spec integrity and router parity from the repository root:

```bash
python3 scripts/verify-openapi.py --include-infra --strict-param-names --strict-security
```

## Conventions

- Versioned REST base: `/api/v1`.
- Operational endpoints (outside `/api/v1`): `/healthz`, `/readyz`, `/metrics`. Only `/healthz` and `/readyz` are proxied by public Nginx; `/metrics` is available on the backend container network only.
- JSON requests/responses (`Content-Type: application/json`), max body **1 MiB** (lyrics max 256 KiB, user `settings` object max 64 KiB). Unknown JSON fields are rejected (`400 validation_error`) and NUL bytes / invalid UTF-8 are rejected.
- Pagination: `?limit=<1..200>&cursor=<opaque>`; response `{"items":[...],"next_cursor":"..."}` (`next_cursor` omitted/empty when there is no next page). A cursor is bound to the query's sort/order parameters.
- Uniform error envelope:

```json
{ "error": { "code": "validation_error", "message": "..." } }
```

| HTTP status | Typical `error.code` values |
|---|---|
| 400 | `validation_error`, `bad_request` |
| 401 | `unauthorized`, `invalid_token`, `invalid_credentials` |
| 403 | `forbidden`, `registration_disabled`, `account_disabled` |
| 404 | `not_found` |
| 409 | `username_taken`, `self_lockout`, `self_delete`, `scan_in_progress`, `conflict` |
| 429 | `too_many_requests` (with `Retry-After` seconds where applicable) |
| 500 | `internal_error` (never leaks SQL/filesystem details) |
| 501 | `not_supported` (transcoding requested while `ffmpeg` is unavailable) |
| 502 | `transcode_failed` |
| 503 | `transcoding_busy`, `stream_limit_reached`, `service_unavailable` (with `Retry-After` where applicable) |

Security headers are sent on every backend response (`X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Permissions-Policy`, CSP `default-src 'none'; frame-ancestors 'none'`, HSTS only on HTTPS or trusted-proxy `X-Forwarded-Proto: https`). Covers are served with `Cross-Origin-Resource-Policy: cross-origin` so `<img>` and notification artwork work cross-origin.

## Authentication & sessions

- `Authorization: Bearer <access_token>` (JWT HS256, default 15 min TTL). Every protected request checks live `user_sessions` and `users` rows, so revoking a session, changing password, disabling or deleting a user takes effect immediately.
- Refresh tokens are opaque random values; only SHA-256 hashes are stored. `POST /auth/refresh` rotates atomically (compare-and-swap): concurrent use of the same refresh token has **at most one** `200` winner; older tokens return `401 invalid_token`.
- Passwords: Argon2id PHC hashes. Non-existent usernames run a dummy Argon2 verification to equalize login timing.
- Rate limiting (both enforced):
  - Database failed-login limiter by username/IP: `MUSICBOX_MAX_LOGIN_ATTEMPTS` (default 10) failures within `MUSICBOX_LOGIN_RATE_WINDOW` (default 15m). Successful logins do not count toward failed attempts.
  - Per-client-IP in-memory request limiter on unauthenticated `/auth/login`, `/auth/register`, `/auth/refresh`: `MUSICBOX_AUTH_RATE_LIMIT_PER_MIN` (default 60 req/min) -> `429` JSON + `Retry-After`.
  - Client IP is taken from `X-Real-IP` / `X-Forwarded-For` **only** when `MUSICBOX_TRUST_PROXY=true` and the immediate peer is inside `MUSICBOX_TRUSTED_PROXY_CIDRS`.
- Public registration is disabled by default (`MUSICBOX_ALLOW_REGISTRATION=false`); when enabled it always creates `role=user` accounts.
- **First admin** is created automatically at startup when `MUSICBOX_ADMIN_USERNAME` and `MUSICBOX_ADMIN_PASSWORD` are set and no active admin exists (or that exact username exists and no active admin exists). Backend never overwrites an existing user's password via this mechanism.

### Auth endpoints

| Method | Path | Auth | Description |
|---|---|---|---|
| POST | `/api/v1/auth/login` | none | Body `{username,password,device_name?}` -> `AuthResult` (`access_token`, `refresh_token`, `token_type`, `expires_in`, `session_id`, `user`). Status `200`. |
| POST | `/api/v1/auth/register` | none | Body `{username,password,display_name?,device_name?}` -> `201 AuthResult` (`403 registration_disabled` if disabled). |
| POST | `/api/v1/auth/refresh` | none | Body `{refresh_token}` -> `200 AuthResult` (rotates refresh token). |
| POST | `/api/v1/auth/logout` | user | Revokes current session -> `204`. |
| POST | `/api/v1/auth/change-password` | user | Body `{current_password,new_password}`; wrong current password -> `401` **without** revoking session; success sets new password, revokes **all** user sessions -> `204`. |
| GET | `/api/v1/users/me` | user | Current `User` object (`settings` JSON object included). |
| PATCH | `/api/v1/users/me` | user | Body `{display_name?, settings?}`. `settings` is a JSON object **shallow-merged** into existing `settings` (top-level keys merged; max 64 KiB). Returns full updated `User`. Emits targeted WS `user.settings.updated`. |
| GET | `/api/v1/users/me/sessions` | user | `{"items":[SessionView...]}` active own sessions. |
| DELETE | `/api/v1/users/me/sessions/{id}` | user | Revoke own session -> `204` (`404` if not owned/not active). |

Username rules: `3..64` chars `[a-zA-Z0-9._-]`. Password: `8..256` characters. `display_name`: <=128 chars.

## Administration (role `admin` required; others get `403`)

Admin self-protection: an admin cannot demote (`role != admin`), disable (`is_active=false`) or delete their own account (`409 self_lockout` / `409 self_delete`).

| Method | Path | Description |
|---|---|---|
| GET | `/api/v1/admin/users` | Query `limit` (1..200), `cursor` -> `{"items":[User...],"next_cursor":"..."}` |
| POST | `/api/v1/admin/users` | Body `{username,password,display_name?,role?}` -> `201 User` (`role` defaults `user`) |
| GET | `/api/v1/admin/users/{id}` | `User` or `404` |
| PATCH | `/api/v1/admin/users/{id}` | Partial `{display_name?, role?, is_active?}` -> `User` |
| DELETE | `/api/v1/admin/users/{id}` | Delete user -> `204` |
| POST | `/api/v1/admin/users/{id}/reset-password` | Body `{new_password}`; sets password & revokes all user sessions -> `204` |
| GET | `/api/v1/admin/sessions` | Active sessions across users (`{"items":[SessionView...]}`) |
| DELETE | `/api/v1/admin/sessions/{id}` | Revoke any session -> `204` |
| GET | `/api/v1/admin/stats` | Dashboard: server uptime, users, active sessions, library counts, cache bytes, WS clients, active streams |
| GET | `/api/v1/admin/logs` | `?limit=1..1000` recent structured log entries from in-memory ring buffer (`{"items":[...]}`) |
| GET | `/api/v1/admin/settings` | Active non-secret runtime settings (`GET` only; settings are env-configured and applied at startup, secrets are never returned) |

### Library administration

| Method | Path | Description |
|---|---|---|
| GET | `/api/v1/admin/library/roots` | `{"items":[Root...]}` (`Root` includes container-side `path`, `label`, `is_enabled`) |
| POST | `/api/v1/admin/library/roots` | Body `{path, label?, is_enabled?}` — `path` must be an absolute directory **inside backend filesystem/container** (e.g. `/music`) -> `201 Root` |
| PATCH | `/api/v1/admin/library/roots/{id}` | `{label?, is_enabled?}` -> `Root` |
| DELETE | `/api/v1/admin/library/roots/{id}` | Delete root and its tracks -> `204` |
| POST | `/api/v1/admin/library/scan` | Optional body `{root_id?}` (omit for all enabled roots). Synchronous `200 {"status":"completed","summary":...}` (`409` if already running; timeout budget 30m). |
| GET | `/api/v1/admin/library/scan/status` | `{"running":bool,"last_run":ScanRun|null}` |
| GET | `/api/v1/admin/library/scan/runs` | `?limit=1..200` recent scan runs `{"items":[ScanRun...]}` |
| GET | `/api/v1/admin/library/scan/runs/{id}/errors` | `{"items":[ScanError...]}` (up to 500 per run) |
| GET | `/api/v1/admin/library/stats` | `{roots, tracks, albums, artists, missing, scan_runs}` |
| GET | `/api/v1/admin/library/tracks` | `?limit=1..200` admin track view including missing/deleted tracks (`TrackInfo` with relative `path`, `scan_status`) |
| PATCH | `/api/v1/admin/library/tracks/{id}/metadata` | Manual metadata override (`title`, `artist`, `album`, `album_artist`, `year`, `genre`, `track_number`, `disc_number`) -> `200 TrackInfo`; persisted in `metadata_override` and preserved across rescans |
| DELETE | `/api/v1/admin/library/tracks/{id}/metadata` | Clear overrides, restore tag values immediately from file (and mark for tag re-extraction) -> `204` |

Library scanning never follows symlinks and reconciles missing/deleted tracks **only** after a complete walk without root/directory walk errors and without cancellation.

## Catalog, genres & search (auth required)

| Method | Path | Description |
|---|---|---|
| GET | `/api/v1/tracks` | Query: `album_id`, `artist_id`, `genre`, `q` (1..200 runes), `sort=added|title|year|track`, `order=asc|desc` (defaults: `added`/`year` desc, `title`/`track` asc), `limit` (1..200), `cursor` -> `TrackPage` |
| GET | `/api/v1/tracks/{id}` | Active `Track` (`replaygain_track_gain`, `replaygain_album_gain` included when tagged) |
| GET | `/api/v1/albums` | Query `q`, `limit` (1..200), `cursor` -> `AlbumPage` |
| GET | `/api/v1/albums/{id}` | `{"album":Album,"tracks":[Track...]}` — all active album tracks ordered disc/track ascending |
| GET | `/api/v1/artists` | Query `q`, `limit` (1..200), `cursor` -> `ArtistPage` |
| GET | `/api/v1/artists/{id}` | `{"artist":Artist,"albums":[Album...],"tracks":[Track...]}` |
| GET | `/api/v1/genres` | `{"items":["Rock","Jazz",...]}` — array of genre strings |
| GET | `/api/v1/search?q=...&limit=...` | Categorized `{"tracks":[...],"albums":[...],"artists":[...]}` (`limit` 1..50, default 10; `q` required, 1..200 runes) |
| GET/HEAD | `/api/v1/covers/{name}` | Unauthenticated content-hash cover image (`name` = `<64hex>.(jpg|jpeg|png|webp|gif)`), `Cache-Control: public, max-age=..., immutable`, `Cross-Origin-Resource-Policy: cross-origin` |

Search behavior: PostgreSQL `tsvector` (`simple` config) exact+prefix tsquery and escaped trigram `LIKE` combined via GIN `BitmapOr` where possible; trigram similarity fallback runs on an empty first page to catch typos (paginated via a cursor flag). `LIKE` wildcards `%` and `_` are escaped so searching `%` matches only literal `%`.

## Streaming (bearer OR HMAC stream token)

Routes (both aliases identical behavior):
- `GET` and `HEAD` `/api/v1/stream/{id}`
- `GET` and `HEAD` `/api/v1/tracks/{id}/stream`

**Authentication** (either one):
1. `Authorization: Bearer <access JWT>` — validated against live session/user state.
2. `?token=<HMAC stream token>` — from `POST /api/v1/tracks/{id}/stream-token` (bearer-authenticated) -> `200 {"token":"...","expires_at":"...","url":"/api/v1/stream/<id>?token=..."}`.

Stream tokens are HMAC-SHA256 signed (secret `MUSICBOX_STREAM_TOKEN_SECRET` or fallback `MUSICBOX_JWT_SECRET`, TTL `MUSICBOX_STREAM_TOKEN_TTL` default `10m`) and bound to **track ID, user ID, and issuing session ID**. Verification checks signature, track, expiry, user still active, and session not revoked/expired — after logout, password change, admin revoke or account disable, subsequent requests with old tokens return `401`. (`?token=` on stream endpoints never accepts access JWTs; access JWT query tokens are accepted only on `/ws`.)

**Query parameters:**
- `quality`:
  - `original` (default) — original audio file bytes streamed directly (no FFmpeg CPU cost).
  - `high` — MP3 `320k`; `medium` — MP3 `192k`; `low` — MP3 `128k`.
  - `lossless` — FLAC (`audio/flac`).
- `transcode`: explicit format `mp3|aac|opus|flac` (if non-empty, takes precedence over `quality`).
- `br`: lossy bitrate `96k|128k|192k|256k|320k` (default `192k`, ignored for FLAC). Unknown values return `400 validation_error` JSON.

**Responses & headers:**
- Original and cached transcode responses support HTTP `Range` (`206 Partial Content`, `Content-Range`, `Accept-Ranges: bytes`) and `If-Range`, exact `Content-Length` and MIME type, `Cache-Control: private, no-transform`, `nosniff`.
- Non-streaming limits: `MUSICBOX_MAX_CONCURRENT_STREAMS` (default 64) simultaneous streams -> `503 stream_limit_reached` + `Retry-After: 5` when exceeded; `MUSICBOX_TRANSCODE_MAX_CONCURRENCY` (default 2) concurrent FFmpeg processes with single-flight deduplication per `(file, size, mtime, profile, bitrate)` and bounded wait -> `503 transcoding_busy` + `Retry-After: 2` if saturated.
- Cache eviction: size cap `MUSICBOX_TRANSCODE_CACHE_MAX_MB` (default 2048 MiB, 0 = unlimited, LRU eviction by last-access touch) and idle age `MUSICBOX_TRANSCODE_CACHE_MAX_AGE` (default `168h`); files currently being served are never unlinked.
- Safe file access: track must be `scan_status='active'` on an enabled root; path checked under root (`SafeJoin` + Go `os.OpenRoot` bounded open, regular file check, no symlink escape).

## Playlists, favorites, history, lyrics (auth required)

| Method | Path | Description |
|---|---|---|
| GET | `/api/v1/playlists` | `{"items":[Playlist...]}` — own + public playlists; `share_token` visible **only to owner** |
| POST | `/api/v1/playlists` | `{name (1..200), description? (<=2000), is_public?}` -> `201 Playlist` |
| GET | `/api/v1/playlists/{id}` | `{"playlist":Playlist,"tracks":[PlaylistTrack...]}` (owner or public; others `403/404`; `share_token` hidden from non-owners) |
| PATCH | `/api/v1/playlists/{id}` | Owner only: `{name?, description?, is_public?}` -> `200 Playlist` |
| DELETE | `/api/v1/playlists/{id}` | Owner only -> `204` |
| POST | `/api/v1/playlists/{id}/tracks` | Owner only `{track_id}` -> `204` (atomic position assignment under row lock) |
| DELETE | `/api/v1/playlists/{id}/tracks/{trackID}` | Owner only -> `204` |
| PUT | `/api/v1/playlists/{id}/reorder` | Owner only `{track_ids:[...]}` -> `204`; `track_ids` must be a permutation of the playlist's current tracks (else `400`) |
| PUT | `/api/v1/playlists/{id}/tracks/order` | Alias of `/reorder` |
| POST | `/api/v1/playlists/{id}/share` | Owner only `{enable: true|false}` -> `200 {"share_token":"..."|null}` (`enable:true` also sets `is_public=true`; `enable:false` clears token without changing `is_public`) |
| DELETE | `/api/v1/playlists/{id}/share` | Owner only -> `200 {"share_token":null}` |
| POST | `/api/v1/playlists/{id}/import` | Owner only `text/plain` M3U/M3U8 body -> `200 {"added":N}` |
| GET | `/api/v1/playlists/{id}/export` | `audio/x-mpegurl` M3U8 download with safe RFC 5987 `Content-Disposition` filename |
| GET | `/api/v1/favorites?type=track|album|artist` | `{"items":[{item_type,item_id,created_at}...]}` (limit 500) |
| POST | `/api/v1/favorites` | `{item_type,item_id}` — target item must exist (`404` otherwise) -> `204` |
| DELETE | `/api/v1/favorites/{type}/{id}` | Remove favorite -> `204` |
| GET | `/api/v1/history?limit=...` | `{"items":[HistoryEntry...]}` (limit 1..200, default 50) |
| POST | `/api/v1/history/played` | `{track_id, duration_played_ms? (0..86400000), device? (<=128)}` -> `204` |
| DELETE | `/api/v1/history` | Clear own history -> `204` |
| GET | `/api/v1/stats/top-tracks?period=7d|30d|all&limit=...` | Most played tracks (`{"items":[...]}`) |
| GET | `/api/v1/stats/top-albums?period=...&limit=...` | Most played albums |
| GET | `/api/v1/stats/top-artists?period=...&limit=...` | Most played artists |
| GET | `/api/v1/tracks/{id}/lyrics` | `200 {"lyrics":Lyrics,"lines":[{time_ms,text}...]}` when lyrics exist; `404 not_found` when track has no lyrics (`lines` is `null` for plain text format, list of timestamped lines for `lrc`/`elrc`) |
| PUT | `/api/v1/tracks/{id}/lyrics` | `{format:lrc|elrc|txt (default txt), content (non-empty, <=256 KiB), source:embedded|file|manual (default manual), language? (<=32)}` -> `200 Lyrics` |

## WebSocket (`GET /api/v1/ws`)

- Upgrade to WebSocket (`101 Switching Protocols`). Authenticate with `Authorization: Bearer <access JWT>` or `?token=<access JWT>` (query param supported here because browsers cannot set WS headers).
- `Origin` policy: no `Origin` header (native clients) allowed; if `MUSICBOX_CORS_ORIGINS` unset -> same-origin only (`Origin` host:port must match request `Host`); if list contains `*` -> allow any (explicit opt-in, not for production); otherwise exact origins in list only.
- Envelope: `{"type":"...","payload":{...},"ts":"..."}`.
- Global events (all connected clients): `library.scan.started`, `library.scan.completed` (plus legacy alias `library.scan.finished`), `library.scan.failed`, `library.root.updated` (payload `{id,label,is_enabled,deleted?}` — **never includes server filesystem `path`**), `library.track.added|updated|deleted`.
- User-targeted events (delivered **only** to that user's active sessions):
  - `favorites.updated` (`{user_id}`)
  - `playlist.updated` (owner sessions)
  - `user.settings.updated` (`{"settings":{...merged...}}`)
- Hub behavior: non-blocking per-client buffered queues, slow consumers disconnected; ping/pong heartbeat and read deadlines reap dead sockets; max connections `MUSICBOX_WS_MAX_CLIENTS` (default 1000, excess gets `503` + `Retry-After: 5` before upgrade); client slots registered before `101` so an immediate event after connect is never lost; session validity re-checked periodically and sockets closed promptly on revocation/password change.

## Quick examples

```bash
# Login
TOK=$(curl -fsS http://localhost/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"...","device_name":"curl"}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["access_token"])')

# Range stream with Bearer header (206 Partial Content)
curl -fsS -r 0-1023 -H "Authorization: Bearer $TOK" \
  http://localhost/api/v1/tracks/<track-uuid>/stream -o first-1k.bin

# Or signed URL without headers (e.g. HTMLAudioElement / native player)
curl -fsS -X POST -H "Authorization: Bearer $TOK" \
  http://localhost/api/v1/tracks/<track-uuid>/stream-token
curl -fsS "http://localhost/api/v1/stream/<track-uuid>?token=<token>&quality=low" -o preview.mp3
```

### Client download links & local package downloads

- `GET /client-downloads` (`bearerAuth`) — returns `{ github_releases_url, platforms, updated_at }` for `android`, `windows` and `linux` (defaults until admin saves custom links).
- `PUT /admin/client-downloads` (`bearerAuth`, admin role) — replaces and validates links (`github_url`, `local_url` — http(s) or single-`/` relative path, `primary_source`, `title`, `version_label`, `hint`) plus `github_releases_url`; persisted in PostgreSQL `server_settings`.
- `GET /client-downloads/files/{filename}` (`security: []`, public) — streams a package file from `MUSICBOX_DOWNLOADS_DIR` with `Content-Disposition: attachment` and `Range` support (filename allowlist + extension check).

