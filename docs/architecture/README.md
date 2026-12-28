# MusicBox Architecture (Implemented v1.0)

The original design specification is in the root [`../../ARCHITECTURE.md`](../../ARCHITECTURE.md). This document describes the architecture **as actually implemented and deployed in v1.0.0**, including directory layout, runtime topology, and cross-cutting pipelines.

## 1. High-level system overview

```
+--------------------------------+       +--------------------------------+
| Web SPA (React 18 + TS + Vite) |       | Flutter Client (Riverpod)      |
| Dual-deck Web Audio engine     |       | Android / iOS / Win / Linux    |
| 10-band EQ, RG, crossfade      |       | just_audio / audio_service     |
+---------------+---------------+       +---------------+---------------+
                | Same-origin HTTPS/HTTP                | Configured MUSICBOX_API_BASE URL
                | /api/v1 REST + /api/v1/ws WS          | (HTTP or HTTPS) + Bearer / stream tokens
                v                                       v
        +---------------------------------------------------------------------------+
        | Reverse proxy ingress (MusicBox Nginx 1.27 in `web` image, or host TLS     |
        | terminator in front of it): TLS, static SPA, header policy, WS upgrade,    |
        | Range pass-through, dynamic backend DNS (valid=10s), sanitized access logs |
        +-------------------------------------+-------------------------------------+
                                              |
                                Docker network `musicbox` (bridge)
                                              |
                    +-------------------------+--------------------------+
                    |                                                    |
        +-----------v--------------------------------+        +----------v-----------+
        | Backend Go process (cmd/server)            | SQL    | PostgreSQL 16        |
        | HTTP API + auth/RBAC + scanner + catalog   |------->| (internal bridge     |
        | + streaming + FFmpeg + transcode cache +   | pgx/v5 |  only, named volume  |
        | WS hub + janitor + metrics + ring logs     |        |  postgres_data,      |
        +---+-----------------------+--------------+--+        |  citext, pg_trgm)    |
            | read-only             | read/write   |           +----------------------+
            v                       v              v
     /music (RO mount)       /app/cache (covers  FFmpeg child processes (transcode
     Host music files        + transcode cache   + metadata `ffprobe`)
                             named volume)       os.OpenRoot safe file handles
```

Single-backend process topology:
- One Go HTTP server binary (`backend/cmd/server`) handles REST, WebSockets, scanning schedules, background janitor maintenance, and transcode coordination in-process.
- There is **no Redis, message broker, or separate worker daemon**. Multi-instance horizontal scaling is intentionally out of scope for v1.0 (rate-limit token buckets are in-memory per backend process; WebSocket hub and scan manager are process-local; DB-backed sessions and login attempts work across requests within the single backend).
- Backend HTTP server settings: `ReadHeaderTimeout: 10s`, `IdleTimeout: 120s`, no short global `WriteTimeout` (streams and WebSockets run for hours); ordinary JSON requests wrapped in short timeout middleware (~60s) with explicit longer/exempt routes for streams, WebSockets, and library scan trigger.

## 2. Actual backend package layout

Code lives under `backend/` (`module github.com/musicbox/hlmb/backend`, `go 1.24.0`).

```
backend/
  cmd/server/main.go          Entrypoint: config.Load -> slog + ring buffer logger -> db.Connect ->
                              database.Migrate -> auth.BootstrapInitialAdmin -> httpapi.NewServer ->
                              ScanManager.Start -> http.Server ListenAndServe -> signal handling ->
                              graceful Shutdown (WS hub close, background cancel, 15s shutdown ctx) -> DB close
  migrations/                 Embedded SQL migrations (000001_init, 000002_album_identity,
                              000003_perf_hardening, plus any newer pairs) with embed.go and up/down pair tests
  internal/
    config/                   Env loading (MUSICBOX_*) + Validate() invariants, secret placeholder rejection,
                              trusted proxy CIDR defaults & normalization, URL-escaped DatabaseURL
    observability/            slog JSON/text logger with shared in-memory RingBuffer (for /admin/logs)
    db/                       pgxpool setup (MaxConns 20, lifetimes/health checks) and golang-migrate runner
    domain/                   Shared User, Session models and role constants (admin, user)
    user/                     User validation (username/password/display name rules), CRUD, password hashing
                              updates, cursor-paginated listing, settings JSONB merge
    auth/                     Argon2id password hashing (m=64MiB, t=3, p=2 PHC encoding), HS256 JWT issue/verify,
                              refresh token rotation & session store integration, failed-login rate limiting,
                              initial admin bootstrap (advisory lock, never overwrites passwords)
    library/                  Root path normalization/validation, SafeJoin/safe path helpers, content-hash cover
                              cache, catalog/root store, concurrent metadata scanner & batch DB writer,
                              periodic/manual scan Manager (single-flight trigger, run status, janitor hooks)
    metadata/                 Audio tag reading (dhowden/tag), ffprobe fallback/duration/stream info,
                              ReplayGain tag extraction, metadata normalization & cover extraction
    catalog/                  Track/album/artist/genre queries, keyset cursor pagination (whitelisted sort/order),
                              FTS (external-param prefix+exact `to_tsquery('simple', $N)` with GIN BitmapOr), escaped
                              substring LIKE, trigram `%` fallback on 0-hit first pages, top track/album/artist queries
    content/                  Playlists CRUD, race-safe track add/remove & exact-set reorder, M3U/M3U8 import/export,
                              share tokens, favorites, play history & stats, lyrics CRUD + LRC/ELRC parser
    streaming/                HMAC stream token signing/verification (session-bound), HTTP Range stream serving,
                              quality/transcode bitrate profile parsing & validation, Transcoder (FFmpeg exec,
                              semaphore limit, single-flight map, size/age LRU cache sweeps)
    ws/                       WebSocket Hub: client registry, non-blocking buffered per-client outbound queues,
                              writer goroutines, ping/pong heartbeat & read deadlines, 4 KiB read limit, slow-consumer
                              disconnect, session-active recheck loop, Origin policy, Publish vs PublishTo(userID)
    httpapi/                  chi router (`router.go`), custom trusted-proxy IP middleware, security headers,
                              CORS middleware, per-IP auth rate limit middleware, JWT/session authenticate &
                              requireRole middleware, scan/stream/WS timeout exemptions, strict JSON decoding
                              (`DisallowUnknownFields`, 1 MiB cap), uniform error envelope, handlers split by domain
                              (`auth_handlers`, `user_handlers`, `admin_handlers`, `admin_dashboard_handlers`,
                              `admin_settings_handlers`, `library_handlers`, `catalog_handlers`,
                              `content_handlers`, `stream_handlers`, `stream_file.go`, `ws_handlers`),
                              Prometheus text metrics (`metrics.go`)
  tests/                      Black-box HTTP API integration tests against real PostgreSQL
                              (auth_api_test, library_api_test, phase4_api_test, admin_panel_api_test + new tests)
```

Why some packages differ from early design names in root `ARCHITECTURE.md`:
- `playlist/`, `favorite/`, `history/`, `lyrics/`, `search/`, `stats/`, and `admin` domain queries live inside cohesive stores (`internal/content` for user-owned library interactions & lyrics, `internal/catalog` for search/catalog/stats, and `httpapi` handlers + domain stores for admin endpoints) rather than one micro-package per resource. This keeps cross-table SQL transactions (e.g. playlist + playlist_tracks reorder/add) in a single package.
- Background periodic work (`scan scheduler`, `retention/history/session janitor`) lives in `internal/library` (`scheduler.go` / scan manager) and background maintenance routines rather than a separate top-level `worker/` binary package. Streams and WS live in `internal/streaming` and `internal/ws`.

## 3. Deployment topology & network trust boundary

Production stack (`docker-compose.yml`):
- Two self-contained multi-stage images built from source:
  - `musicbox/backend:1.0.0` (`deploy/docker/Dockerfile.backend`): `golang:1.25-alpine` (`GOTOOLCHAIN=auto`) static `CGO_ENABLED=0` build (`-trimpath -ldflags="-s -w"`) -> `alpine:3.21` runtime with `ca-certificates`, `ffmpeg`, `tzdata`. Runs as fixed non-root `10001:10001`. Uses `busybox wget` healthcheck against `/readyz`.
  - `musicbox/web:1.0.0` (`deploy/docker/Dockerfile.web`): `node:22-alpine` `npm ci` + `npm run build` -> `nginx:1.27-alpine`. Bakes `/usr/share/nginx/html` (Vite `dist/`) and all Nginx config into `/etc/nginx/conf.d/default.conf` and `/etc/nginx/snippets/*.inc`. Startup hook `/docker-entrypoint.d/11-musicbox-resolver.sh` populates `/etc/nginx/snippets/musicbox-resolver.inc` from live `/etc/resolv.conf` (works with Docker `127.0.0.11` embedded DNS and Podman `aardvark-dns` gateway IPs).
  - `postgres:16-alpine` (stock image).
- Volumes:
  - Named volumes `<project>_postgres_data` (`/var/lib/postgresql/data`) and `<project>_cache_data` (`/app/cache`) — Docker/Podman initialize ownership from image mountpoints (`10001` for `/app/cache`) avoiding host UID chown failures.
  - Host `${MUSICBOX_MUSIC_PATH}` bind-mounted **read-only** at `/music` (`:ro`). Backend validates library roots exist inside the container (admins enter `/music` or `/music/Subdir`, not the host path).
- Network:
  - Bridge network `musicbox`. Only `web` publishes a host port (`${MUSICBOX_WEB_BIND}:${MUSICBOX_WEB_PORT}->80`). Neither `backend:8080` nor `postgres:5432` is published to host interfaces.
  - Trust chain: Client -> Nginx -> Backend. Backend trusts `X-Real-IP` only when `MUSICBOX_TRUST_PROXY=true` AND immediate `RemoteAddr` IP belongs to `MUSICBOX_TRUSTED_PROXY_CIDRS`. Nginx overwrites `X-Real-IP` with `$remote_addr` and sets `X-Forwarded-For` via `$proxy_add_x_forwarded_for`. Custom backend middleware replaces chi's default trust-all `middleware.RealIP`.
  - `/metrics` is bound to backend root (outside `/api/v1`) and explicitly **not proxied** by public Nginx (`location = /metrics { return 404; }` + `/metrics/`). Prometheus scraping happens on internal network (`docker compose exec backend wget -qO- http://127.0.0.1:8080/metrics`) or via an operator-controlled temporary loopback port override.

### Nginx serving & streaming rules
- `map $http_upgrade $connection_upgrade` maps empty upgrade to `""` (normal keepalive HTTP preserved) and upgrade tokens to `upgrade`.
- Proxying uses `set $musicbox_backend http://backend:8080; proxy_pass $musicbox_backend;` (variable without URI part -> original request URI + query preserved, runtime DNS lookup via server-level `resolver ... valid=10s ipv6=off;` so backend container IP changes are picked up within seconds without restarting Nginx).
- Headers forwarded: `Host $http_host` (retains port so WebSocket `Origin` host:port matches `Host`), `X-Forwarded-Host`, `X-Forwarded-Proto`, `X-Real-IP $remote_addr`, `X-Forwarded-For $proxy_add_x_forwarded_for`, `Range $http_range`, `If-Range $http_if_range`, `Upgrade`/`Connection`.
- Buffering: `proxy_buffering off` and `proxy_request_buffering off` for API/streams/WS. `client_max_body_size 2m` (fits backend 1 MiB JSON/M3U body limit + overhead). Timeouts: `3600s` for streams, WS, and `/api/v1/admin/library/scan`; `300s` for general `/api/` (backend enforces its own JSON timeout); `10s` for health probes.
- Caching & `add_header` inheritance: Nginx `add_header` does not merge across levels when a child defines its own `add_header`. Config therefore includes shared header snippet `musicbox-spa-security.inc` inside every location that sets `Cache-Control` (`/assets/`, `= /index.html`, `/`) and `musicbox-security-headers.inc` inside proxy common. Proxy common also `proxy_hide_header` for the five baseline headers backend sends so each response carries each header **exactly once** (verified live) and upstream `Content-Security-Policy: default-src 'none'` and `Cross-Origin-Resource-Policy` (including `cross-origin` on `/covers/{name}`) pass through unchanged.
- Cache policy: `/assets/` fingerprinted bundles `Cache-Control: public, max-age=31536000, immutable` and `try_files $uri =404` (never SPA HTML on missing chunk); `/index.html` and SPA routes `Cache-Control: no-cache`. Optional TLS config adds `Strict-Transport-Security: max-age=31536000; includeSubDomains` on static locations (plain HTTP config deliberately has **no** HSTS).
- Logging: `log_format musicbox_safe` logs `$uri` without query string; streams, WebSockets and health locations use `access_log off`. `server_tokens off` hides Nginx version.

## 4. Scanning pipeline (`internal/library` + `internal/metadata`)

1. **Roots & scheduler**: `library_roots` stores absolute container paths, labels, `is_enabled`, `last_scan_at`. `library.Manager` runs periodic scans every `MUSICBOX_SCAN_INTERVAL` (default `15m`) and synchronous/manual triggers (`POST /api/v1/admin/library/scan` returns `200 {"status":"completed","summary":...}` under a long route timeout; emits `library.scan.started` WebSocket event **before** scanning begins).
2. **Walk phase**: Filesystem walk collects candidate audio files under enabled roots (path validation, hidden/temp filtering, extension whitelist). File hashing and metadata extraction run across a bounded worker pool (`MUSICBOX_SCAN_WORKERS`, default `4`, range `1..64`).
3. **Metadata phase**: `internal/metadata` extracts tags via `tag` library and falls back to / supplements with `ffprobe` (duration, bitrate, sample rate, channels, codec/bit depth); extracts ReplayGain track/album gains into `replaygain_track_gain` / `replaygain_album_gain` and cover art into content-addressed `CoverCache` (`/app/cache/covers`, SHA-256 named so `/api/v1/covers/{name}` is an unguessable public capability with immutable caching and `CORP: cross-origin`).
4. **Single writer / batched persistence**: Extracted records flow to a single DB writer stage that upserts in batches of `MUSICBOX_SCAN_BATCH_SIZE` (default `64`, range `1..1000`) inside transactions — avoiding per-file round-trip storms and concurrent writer lock contention while keeping `metadata_workers` parallel. Albums use deterministic album identity (migration `000002_album_identity`) and preserve manual metadata overrides (`metadata_override` columns/tables — scanner never clobbers admin overrides).
5. **Reconciliation safety**: Deletions/markings of missing tracks (`scan_status` `missing`/`deleted` rather than blind SQL cascade loss) happen **only after a complete walk with zero walk/root errors** and only for roots that were fully scanned — a disconnected NAS mount or permission error cannot wipe the catalog. Corrupt individual files produce `scan_errors` rows and summary error counts while healthy tracks still index.
6. **Janitor / maintenance**: Hourly background janitor deletes `play_history` older than `MUSICBOX_HISTORY_RETENTION_DAYS` (`0` keeps all history), expired/old revoked sessions, stale `auth_login_attempts` outside retention windows, and stale `running` scan runs left by crashed processes (orphaned run cleanup also runs at startup).

## 5. Streaming & transcode pipeline (`internal/streaming` + `httpapi`)

- **Endpoints** (all support `GET` and `HEAD`):
  - `/api/v1/stream/{id}`
  - `/api/v1/tracks/{id}/stream`
- **Two authentication modes** (neither accepts raw JWTs in query string):
  1. `Authorization: Bearer <access JWT>` -> normal `s.Auth.Authenticate` (checks signature + expiry AND live non-revoked, non-expired `user_sessions` row AND `is_active` user).
  2. `?token=<HMAC stream token>` -> minted via authenticated `POST /api/v1/tracks/{id}/stream-token` (returns `{token, expires_at, url}`). HMAC key is `MUSICBOX_STREAM_TOKEN_SECRET` (fallback JWT secret), TTL `MUSICBOX_STREAM_TOKEN_TTL` (default `10m`). Verification is constant-time and **session-bound** (token tied to track ID + user ID + issuing session ID): still verifies user `is_active` and that bound session has `revoked_at IS NULL` and `expires_at > now()` — logging out revokes active stream URLs.
- **Safe file open**: Track must exist and have `scan_status = 'active'` (disabled root or unsafe/missing file -> `404 not_found`, never a filesystem path leak). Opening uses Go 1.24 `os.OpenRoot` rooted at validated library root plus component checks (reject `..`, NUL, escaping symlinks) and `f.Stat()` regular-file verification so symlinks/TOCTOU swaps/FIFOs/devices cannot be read outside root or hang a connection.
- **Serving**: `http.ServeContent` handles `Range` (`206 Partial Content`, `Accept-Ranges: bytes`, `Content-Range`) and `HEAD` automatically with accurate MIME content type and `Cache-Control: private, no-transform` + `X-Content-Type-Options: nosniff`. Streams are exempt from the 60s JSON timeout.
- **Profiles**:
  - Default / `quality=original` -> original file bytes.
  - `quality=high` -> MP3 320k; `quality=medium` -> MP3 192k; `quality=low` -> MP3 128k; `quality=lossless` -> FLAC (`audio/flac`).
  - Backwards-compatible explicit `transcode=mp3|aac|opus|flac` + `br=96k|128k|192k|256k|320k` (numeric `128` also normalized; `transcode` takes precedence over `quality`). Unsupported or malformed `quality`/`transcode`/`br` returns `400 validation_error` JSON (never silently coerced).
- **Bounded transcode execution** (`Transcoder`):
  - Semaphore caps simultaneous FFmpeg processes at `MUSICBOX_TRANSCODE_MAX_CONCURRENCY` (default `2`, range `1..32`); bounded acquire wait with `ctx.Done()` — on saturation returns `503 transcoding_busy` + `Retry-After: 2`.
  - Single-flight per cache key: identical concurrent requests run one FFmpeg job and share its result (others wait cancellably via request context).
  - `exec.CommandContext` with `-nostdin`, bounded `-threads 2`, context timeout `MUSICBOX_TRANSCODE_TIMEOUT` (default `5m`), capped stderr capture (~16 KiB logged server-side only — never leaked to client), writes to temp file `.transcode-*` and atomic rename on success with `0640` permissions; temp files removed on error/cancellation.
  - Cache maintenance evicts LRU files down to `MUSICBOX_TRANSCODE_CACHE_MAX_MB` MiB (`0` = unlimited) and idle files older than `MUSICBOX_TRANSCODE_CACHE_MAX_AGE` (`168h` default, `0` disables age eviction; cache hits refresh access time at most hourly), skipping recently active files so files being streamed are never unlinked mid-playback. Stale `.transcode-*` temp files older than 1h are cleaned by sweep.
- **Concurrency & error envelope**: Active authenticated streams tracked against `MUSICBOX_MAX_CONCURRENT_STREAMS` (default `64`; excess gets `503 stream_limit_reached` + `Retry-After: 5`). All stream/transcode errors use the uniform JSON error envelope `{ "error": { "code": "...", "message": "..." } }` (`400`, `401`, `404`, `429`+`Retry-After`, `501 not_supported` when FFmpeg missing, `502 transcode_failed`, `503`).

## 6. Auth, sessions, RBAC & secrets model (`internal/auth`, `user`, `httpapi`)

- **Passwords**: Argon2id `m=64MiB, t=3, p=2` with random 16-byte salt, PHC-format strings; constant-time comparison. Password policy enforced by `user.ValidatePassword` (length bounds; max byte length protects Argon2 input DoS).
- **Access JWTs**: HS256 (`MUSICBOX_JWT_SECRET` >=32 chars, `Validate()` rejects `change_me`/`changeme` and single-char repeats), default TTL `15m` (`MUSICBOX_JWT_ACCESS_TTL`, max 24h). Every protected request validates JWT signature/claims AND queries live DB state (`user_sessions` non-revoked/non-expired AND `users.is_active`) so revocation, role change, or disabling a user takes effect **immediately** rather than at JWT expiry.
- **Refresh tokens**: 256-bit cryptographic random strings; only SHA-256 hashes stored in `user_sessions.refresh_token_hash` (DB leak cannot be replayed directly as token). `POST /auth/refresh` rotates token atomically (compare-and-swap on current hash/session row) and returns new access + refresh pair. Reusing an old rotated token returns `401 invalid_token` (audit-logged server-side without token value). Default refresh TTL `720h` (30 days, `MUSICBOX_JWT_REFRESH_TTL` > access TTL).
- **Login throttling (two layers)**:
  - Database failed-attempt rate limiting per username/IP window (`MUSICBOX_MAX_LOGIN_ATTEMPTS` default `10` in `MUSICBOX_LOGIN_RATE_WINDOW` default `15m` -> `429 too_many_requests` + `Retry-After`).
  - In-memory per-client-IP fixed-window/token-bucket limiter on unauthenticated `/auth/login`, `/auth/register`, `/auth/refresh` (`MUSICBOX_AUTH_RATE_LIMIT_PER_MIN` default `60` req/min -> `429` + `Retry-After`, bounded map size prevents memory DoS from rotating source IPs — key is validated `RemoteAddr` after trusted proxy middleware so IP spoofing cannot evade or inflate buckets).
- **RBAC**: Roles `admin` and `user`. `requireRole(domain.RoleAdmin)` guards `/api/v1/admin/*`. Admin handlers prevent self-lockout (`409 self_lockout` / `self_delete` on self-demote/disable/delete). Password changes/resets revoke existing sessions.
- **Initial admin bootstrap**: `MUSICBOX_ADMIN_USERNAME` + `MUSICBOX_ADMIN_PASSWORD` (validated as pair: both or neither; username 3–64 `[a-zA-Z0-9._-]+`; password 8–256 runes no NUL). Called after migrations before serving HTTP inside a transaction with PostgreSQL `pg_advisory_xact_lock` (safe against racing replicas): if an active admin already exists -> skip; if username already exists and zero active admins -> promote/preserve password policy per bootstrap logic without changing password; otherwise create new admin with Argon2id hash. Never logs password and never overwrites an existing user's password. When both env vars empty and zero admins exist -> logs clear WARN instead of crashing (local dev convenience), no insecure default credentials ever created.
- **Audit logging**: `slog` events for login success/failure, logout, refresh failures/replay, password change/reset, admin user create/update/delete, role/block changes, session revocation, root CRUD, metadata override/reset, scan trigger — never logging passwords, refresh tokens, stream tokens, or `Authorization` headers.
- **CORS & WebSocket origin**:
  - `MUSICBOX_CORS_ORIGINS` empty -> CORS same-origin only; WebSocket `Origin` allowed if no `Origin` header (native Flutter clients) OR `Origin` host (hostname:port normalized) equals request `Host`.
  - `MUSICBOX_CORS_ORIGINS` listing `*` -> explicit insecure allow-all opt-in.
  - Otherwise exact match against listed origins for both REST CORS and WebSocket handshake.
- **Security headers on backend responses**: `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Permissions-Policy: camera=(), microphone=(), geolocation=()`, `Cross-Origin-Resource-Policy: same-origin` (overridden to `cross-origin` on `/covers/{name}`), `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'`, and `Strict-Transport-Security: max-age=31536000; includeSubDomains` only when request arrives over HTTPS or has `X-Forwarded-Proto: https` from a trusted proxy peer. SPA CSP served by Nginx is broader only for static HTML/assets (`script-src 'self'`, `connect-src 'self' ws: wss:`, `style-src 'self' 'unsafe-inline'`, etc.).

## 7. WebSocket hub & event targeting (`internal/ws`)

- Handshake: `GET /api/v1/ws` authenticated via `Authorization: Bearer` header or `?token=<access JWT>` **only when no Bearer header is present** (unlike stream endpoints, WS allows query JWT for native/browser convenience — documented so clients prefer header where possible and Nginx never logs query strings). Origin policy matches REST CORS above. Global connection cap `MUSICBOX_WS_MAX_CLIENTS` (default `1000`).
- Internal hub design:
  - **Pre-handshake slot reservation & `MaxClients` enforcement (Phase 8 race fix):** capacity slot is claimed and client registered in `clients` / `userClients` under `h.mu` **before** calling `Upgrade`. A publish immediately after `101 Switching Protocols` therefore cannot be lost to a registration race, and concurrent handshakes cannot exceed `MUSICBOX_WS_MAX_CLIENTS` (verified by `TestHubMaxClientsConcurrentHandshakesNeverOvershoot`: 50 simultaneous dials at `MaxClients=5` -> exactly 5 × `101` and 45 × `503` over repeated rounds). Failed upgrades clean up their reserved slot; connection close is guarded by per-client `connMu`/closed flag and pump teardown waits on `pumpDone` before `wg.Done()` so a writer goroutine never outlives its client registration.
  - Non-blocking `Publish`/`PublishTo`: hub mutex never held while writing to sockets. Each client has a bounded buffered outbound queue and dedicated writer goroutine; slow consumers whose queue fills are disconnected (drops slow client rather than blocking global hub or dropping events to healthy clients).
  - Heartbeat: server ping ticker + pong handler extending read deadline; `4 KiB` read limit (clients don't send large payloads to hub); dead peers reaped on read/pong timeout.
  - Session re-check loop (periodically, ~30s): rechecks bound user session still active (`revoked_at IS NULL`, `expires_at > now()`) and user `is_active`, closing WebSockets of logged-out or disabled users even when no messages are sent.
  - `Hub.Close()` called during graceful server shutdown closes all sockets cleanly.
- Envelope: `{"type":"...","payload":{...},"ts":"..."}`.
- Event privacy rules:
  - Global `Hub.Publish` is for **non-private catalog/library** events only: `library.scan.started`, `library.scan.completed`, `library.scan.finished` (legacy alias), `library.scan.failed`, `library.root.updated` (`{id,label,is_enabled,...}` — **no absolute filesystem `path`**), `library.track.added|updated|deleted` (IDs/counts only).
  - Targeted `Hub.PublishTo(userID, ...)` for user-private data:
    - `favorites.updated` (`{"user_id":"..."}`) -> that user only,
    - private `playlist.updated` -> playlist owner only (public playlist updates broadcast without leaking private share tokens),
    - `user.settings.updated` (`{"settings":{...merged...}}`) -> target user only.

## 8. Catalog, content & settings consistency (`internal/catalog`, `internal/content`, `internal/user`)

- **Cursor pagination**: Opaque base64url cursors bind sort field, direction, and last returned row's `(sort_value, id)` tuple (never an extra fetched row's timestamp — fixed Phase 8 cursor bug). Whitelisted `sort` (`added`, `title`, `year`) and `order` (`asc`, `desc`) prevent SQL identifier injection. Default `limit` 50 (`1..200`, invalid limit falls back to default for compatibility; malformed cursor shape returns `400`).
- **Search pipeline & page materialization (Phase 8 tuning, measured on 100k tracks):** `ListTracks`/`Search` fetch page IDs inside a materialized CTE (`page_ids`/`page_albums`/`page_artists` with `WHERE scan_status='active'` and keyset predicate + `ORDER BY ... LIMIT N+1`) and only then join/enrich those `N` page rows (per-album/per-artist `count(*)` computed only for page rows). Search builds an external-parameter tsquery text in Go (`SELECT tsvector_to_array(to_tsvector('simple', $1))` lexemes -> `(exact) | (prefix:*)` OR) passed to `to_tsquery('simple', $param)` so the planner sees `PARAM_EXTERN` and uses GIN `BitmapOr` across tsvector + trigram GIN indexes instead of an `InitPlan` parameter fallback scanning `tracks`. Substring `LIKE` uses >=3 alphanumeric runes with `\ % _` escaping (symbol-only strings use escaped `LIKE` directly, never empty `tsquery`); trigram `%` similarity fallback runs only when page 1 of primary search returns 0 rows (or cursor has `fz=1` for consistent fuzzy continuation). Measured release timings (100k synthetic tracks, 4-core Ryzen 3 3200G): `limit=50` page p50 ~2.6 ms / p95 ~3.2–4.4 ms; normal 3-category search ~10–20 ms p50; full 100k traversal across `added`/`title`/`year` returns exactly 100,000 unique IDs with 0 duplicates/omissions — see [`../performance.md`](../performance.md).
- **Indexes**: Migration `000003_perf_hardening` adds partial indexes on active tracks (`scan_status='active'`) for `(added_at DESC, id DESC)`, `(title_normalized, id)`, year/order variants, genre, album track ordering (`disc_number`, `track_number`, `title_normalized`), active session lookup, and retention janitor scans — supporting 100k+ track pages and FTS/trigram queries efficiently.
- **Albums/Artists**: `GET /albums/{id}` returns `{"album":..., "tracks":[...]}` with **all** active album tracks ordered by `COALESCE(disc_number,1), COALESCE(track_number,0), title_normalized` (no 50-track truncation). `GET /artists/{id}` returns `{"artist":..., "albums":[...], "tracks":[...]}`.
- **Playlists**: Name trimmed 1..200 runes, description <=2000 runes. `Reorder` requires `track_ids` non-null, no duplicates, set exactly equal to current playlist track IDs (else `400 validation_error`), executed under row lock / transaction. `AddTrack` race-safe under row lock; invalid/nonexistent track ID -> `404`/`400` rather than `500`. `share_token` is `null`/omitted for non-owners (`ListPlaylists`, `GetPlaylist`), can be rotated/disabled via share endpoints, and is never emitted to unauthorized users. Import accepts `text/plain` M3U/M3U8 (<=1 MiB); export sets sanitized `Content-Disposition` filename with RFC 5987 encoding.
- **Favorites / History / Lyrics**: Favorites validate `item_type` and referenced row existence (`404 not_found` for nonexistent items). `POST /history/played` validates track existence, `duration_played_ms` in `0..86400000` (24h), `device` <=128 chars. Lyrics `PUT` validates `format` (`lrc|elrc|txt`, default `txt`), `source` (`embedded|file|manual`, default `manual`), UTF-8 non-empty non-NUL content <=256 KiB, `language` <=32 chars -> invalid values return `400 validation_error` (never DB constraint `500`).
- **Settings sync**: `PATCH /api/v1/users/me` with `settings` performs PostgreSQL JSONB top-level shallow merge (`settings || patch`) — partial updates from Web and Flutter clients don't wipe other top-level preference keys. Payload must be JSON object <=64 KiB with no NUL characters. Response is full updated `User`, and server publishes `user.settings.updated` to that user only so multiple open tabs/devices stay in sync.

## 9. Client audio & platform capability matrix

| Capability | Web SPA (`web/src/player/`) | Flutter (`clients/flutter/`) |
|---|---|---|
| Playback transport | Dual `<audio>` deck (`AudioEngine`) — active element switches to incoming deck immediately on crossfade start | Platform `AudioBackend` adapter: `JustAudioBackend` (`just_audio` ExoPlayer/AVPlayer) + `audio_service` (`MusicBoxAudioHandler` explicit `play`/`pause`) on **Android/iOS**; `MediaKitAudioBackend` (`media_kit`/libmpv) on **Linux/Windows**. Background service/notification/lockscreen via `audio_service` on Android/iOS; Linux MPRIS D-Bus controls (`mediaControlsActive`), Windows SMTC not wired (`lockScreenControls: false`) |
| EQ (10-band) | Web Audio `BiquadFilterNode` peaking filters at `32, 64, 125, 250, 500, 1000, 2000, 4000, 8000, 16000` Hz; presets, enable/disable, local persistence | Native Android `android.media.audiofx.Equalizer` attached via method channel to the real non-zero `androidAudioSessionId` (UI enabled only when attach returns `true` -> `nativeActive`); other Flutter platforms persist settings/presets honestly (`nativeEq: false`, no fake DSP) |
| ReplayGain | `replaygain.ts` (`off`/`track`/`album` modes, track gain fallback to album and vice versa, dB clamped to `[-24, +24]` mapped via amplitude law `10^(dB/20)` with `0.1..4.0` linear multiplier bounds, followed by `DynamicsCompressor` safety limiter in Web Audio graph; graceful fallback to 1x when Web Audio unavailable) | ReplayGain fields extracted into API metadata; Flutter player does not apply ReplayGain amplitude DSP (documented limitation, not claimed) |
| Crossfade / Gapless | `crossfade.ts` policy (`0..12s`, disabled when repeat-one, queue <2 tracks, or end-of-queue repeat-off; manual `next()` crossfades immediately) using dual-deck `GainNode` linear ramps when Web Audio available | Explicitly `crossfade: false` and `gapless: false` in Flutter UI (`PlayerController.capabilities`) — app-level single-track loads only; never pretends DSP it doesn't run |
| Stream URL auth | Fetches `POST /tracks/{id}/stream-token` (signed session-bound HMAC URL) for `<audio>` `src` compatibility, refreshes on 401/expiry; Bearer header supported for fetch-based flows | Same `POST /tracks/{id}/stream-token` -> `/stream/{id}?token=...` signed URL flow via player HTTP headers/URL; quality selector chooses `quality` or transcode params |
| WebSocket | `useEvents` hook (`/api/v1/ws` via access token query/header per client implementation) invalidates/re-fetches queries on scan/catalog/playlist/favorites/settings events | `/api/v1/ws?token=<access>` via `web_socket_channel` with live refresh on library/scan updates |
| Secrets storage | Browser `localStorage` for access/refresh tokens (mitigated by strict CSP `script-src 'self'`, XSS-safe React rendering, short 15m access TTL + live session revocation) | `flutter_secure_storage` (platform keystore/keychain where supported) for tokens |

## 10. Cross-cutting reliability & observability

- **Graceful shutdown**: `main.go` handles `SIGINT`/`SIGTERM` via `signal.NotifyContext`, calls `srv.Shutdown(ctx)` with a 15s timeout (closes WS hub and cancels background scans/transcodes and HTTP connections via `httpServer.Shutdown`), then closes PostgreSQL pool. Compose `stop_grace_period: 20s` gives that 15s budget room to finish before SIGKILL.
- **DB pool limits**: pgxpool `MaxConns: 20`, `MinConns: 1`, `MaxConnLifetime: 30m`, `MaxConnIdleTime: 5m`, `HealthCheckPeriod: 1m` — fits comfortably under PostgreSQL default `max_connections=100` even on small servers.
- **JSON handling**: Handlers decode with `json.Decoder.DisallowUnknownFields()` and capped body reader (`http.MaxBytesReader` 1 MiB for JSON API bodies; lyrics cap 256 KiB; M3U import cap 1 MiB). Validation errors consistently return `400 validation_error` instead of leaking database constraint errors as `500`.
- **Metrics**: In-memory counters/histograms exposed in Prometheus text format at `GET /metrics` (outside `/api/v1`): HTTP request counts by method/status, request duration sum/count/buckets, active streams, active transcodes, connected WS clients, scan running gauge, and pgx pool acquired/idle connections. No external push metrics dependencies — scrape internally when needed.
- **Backups & restore**: Separate from runtime caches, handled by host-side `scripts/backup.sh` (atomic `pg_dump` + gzip + SHA-256 + sidecars + 0600 + safe non-sourcing env) and `scripts/restore.sh` (two-phase staging DB load in single `ON_ERROR_STOP` transaction + atomic rename swap + backend restart/migration + `/readyz` check + automatic rollback). See [`docs/deployment/backup-restore.md`](../deployment/backup-restore.md).
