# MusicBox Server Administrator Guide

For server operators running MusicBox `1.0.0` on a Linux server. End-user help lives in `docs/user-guide.md`; deep install/TLS/config details are in `docs/deployment/README.md`, `docs/deployment/backup-restore.md` and `docs/deployment/upgrade.md`.

## 1. System requirements & architecture at a glance

- **OS:** Linux x86_64 (or arm64) with **Docker Engine 24+ + Compose v2** (or rootless Podman with a Docker-compatible socket and Compose).
- **Only host tools needed for deployment:** Docker + Compose (or Podman + `docker` CLI + `openssl`) — Go, Node/npm and FFmpeg do **not** need to be installed on the host; multi-stage builds (`deploy/docker/Dockerfile.backend`, `deploy/docker/Dockerfile.web`) build everything inside images.
- **Music:** your music directory is bind-mounted **read-only** into the backend at `/music` (or subfolders). Audio files are never stored in PostgreSQL and never modified by MusicBox.
- **Containers & network boundary:**
  - `postgres` (`postgres:16-alpine`) — named volume `<project>_postgres_data` at `/var/lib/postgresql/data`. **No host port published.**
  - `backend` (`musicbox/backend:1.0.0`, non-root UID/GID `10001:10001`, includes `ffmpeg`/`ffprobe`) — named volume `<project>_cache_data` at `/app/cache` (covers + transcode cache). **No host port published.**
  - `web` (`musicbox/web:1.0.0`, Nginx `1.27-alpine` serving the baked React SPA and proxying API) — only published port: `${MUSICBOX_WEB_BIND:-0.0.0.0}:${MUSICBOX_WEB_PORT:-80}` -> `80`.
- Logs use Docker/Podman `json-file` rotation (`10m` max size × `3` files per service).

## 2. Fresh installation

### Running prebuilt Docker Hub images instead of building (`docker-compose.hub.yml`)

If images are published on Docker Hub (see `docs/github-release-and-hub.md`), use `docker-compose.hub.yml` (no `build:` blocks, pulls `<DOCKERHUB_USERNAME>/musicbox:backend-<MUSICBOX_VERSION>` and `:web-<MUSICBOX_VERSION>`):
```bash
python3 scripts/init-hub-env.py --dockerhub-user <your-dockerhub-username> --version 1.0.0 --music-path /srv/music --port 80
docker compose -f docker-compose.hub.yml up -d
```
`docker-compose.hub.yml` also works from a standalone directory without a checkout (embeds a self-contained `.env` generator in its header comments). Same named volumes, healthchecks and security defaults; pass `COMPOSE="docker compose -f docker-compose.hub.yml"` to `scripts/backup.sh` when backing up this stack.


```bash
# 1. Generate .env (mode 0600, random 64-hex secrets, bootstrap admin password).
#    Music root on host: /srv/music. Web port: 80 (use 8080+ for rootless Podman without root).
./scripts/init-env.sh --music-path /srv/music --port 80 --admin-user admin

# 2. Build images & start (no host Go/Node needed).
docker compose up -d --build

# 3. Check health (liveness / readiness with DB check).
curl -fsS http://127.0.0.1/healthz
curl -fsS http://127.0.0.1/readyz

# 4. Inspect initial admin credentials from protected .env (never `source` .env).
grep '^MUSICBOX_ADMIN_' .env
```

First login and post-bootstrap steps:

1. Open `http://<server-ip>/`, sign in as the bootstrap admin.
2. Go to **Admin -> Library**:
   - Add library root `/music` (container path; label optional, e.g. `Music`). You can add subfolder roots like `/music/Rock` separately if you want independent scan toggles.
   - Click **Scan**. The trigger is synchronous over HTTP (`POST /api/v1/admin/library/scan` with Nginx long read timeout) and returns `{"status":"completed","summary":...}`.
3. Run the post-deploy HTTP smoke test:
   ```bash
   ./scripts/smoke-stack.sh --require-library
   # Or explicitly against a custom port/env file:
   ./scripts/smoke-stack.sh --base-url http://127.0.0.1:8080 --env-file .env --require-library
   ```
   It verifies liveness/readiness, SPA security/cache headers, static assets, `/metrics` non-exposure publicly, `401` envelopes, login, track listing, signed `Range` streaming (`206` with exact bytes), Bearer `Range`, `HEAD`, search, playlists, refresh rotation and logout revocation.
4. Create family accounts in **Admin -> Users**.
5. **Change the bootstrap admin password** in Profile & settings (revokes all existing sessions — sign back in with the new password). Then clear **both** bootstrap variables in `.env` (`MUSICBOX_ADMIN_USERNAME=` and `MUSICBOX_ADMIN_PASSWORD=`, since config requires them to be **both set or both empty**) and apply with `docker compose up -d backend`. Bootstrap never overwrites an existing admin's password and only creates an admin when none exists.

### Rootless Podman (verified flow)

If using rootless Podman via the Docker socket:
```bash
export DOCKER_HOST="unix:///run/user/$(id -u)/podman/podman.sock"
export DOCKER_BUILDKIT=0
export COMPOSE_DOCKER_CLI_BUILD=0
# Use an unprivileged host port, e.g. MUSICBOX_WEB_PORT=8080 in .env (or --port 8080 to init-env.sh).
```
Full Podman systemd socket / linger notes are in `docs/deployment/README.md`.

## 3. Admin panel & admin REST endpoints

Admin UI lives inside the web app under `/admin` (role-gated `RequireAdmin`; backend endpoints under `/api/v1/admin/*` require admin JWT + live non-revoked session).

### Users & sessions (`Admin -> Users`)

- Create users, edit display name / role (`admin` or `user`), enable/disable account (`is_active`), reset password, delete user.
- **Self-lockout protection:** an admin cannot demote, disable or delete their own last admin account (`409` self-lockout error code).
- **Immediate revocation:** disabling a user or changing/resetting a password revokes active sessions and is enforced on **every** request (JWT signature alone is never trusted without a live DB session + active-user check).
- **Active sessions:** list user sessions across all users (`GET /api/v1/admin/sessions`) and revoke individual sessions (`DELETE /api/v1/admin/sessions/{id}`). Disabling/revoking a user also disconnects their WebSockets via the hub session re-check loop and invalidates session-bound stream tokens.

### Library roots & scans (`Admin -> Library`)

- **Roots CRUD:** list, add (`path`, `label`, `is_enabled`), update (rename label, enable/disable root), delete.
  - Paths are validated/normalized on the server and must point to accessible directories inside the container mount namespace (`/music`, `/music/...`). Prefer container paths under `/music` because host paths outside the bind mount are not visible inside the container!
- **Manual scan:** `POST /api/v1/admin/library/scan` (optional JSON `{"root_id": "<uuid>"}` to scan one root; empty body `{}` scans all enabled roots). Can also be triggered automatically on interval (`MUSICBOX_SCAN_INTERVAL`, default `15m`).
- **Scan safety guarantees:**
  - Bounded metadata workers (`MUSICBOX_SCAN_WORKERS`, default `4`, range `1..64`) + single batched DB writer (`MUSICBOX_SCAN_BATCH_SIZE`, default `64`, range `1..1000`).
  - Incremental scans skip unchanged files by size + mtime; only changed/new files run `ffprobe`/tag extraction.
  - **Safe reconciliation:** tracks are marked missing/deleted only after a **complete walk with zero walk/root errors** on enabled roots. If a NAS mount drops or permission errors abort a walk, MusicBox does **not** mass-delete catalog rows.
  - Individual corrupt/unreadable files record rows in `scan_errors` (viewable per run in **Scan runs -> Errors**) without failing healthy tracks.
- **Metadata overrides:** `PATCH /api/v1/admin/library/tracks/{id}/metadata` overrides title/artist/album/track/disc/year/genre fields; `track_number` and `disc_number` overrides are supported. Scanner rescans never clobber manual overrides.
  - **Reset override:** `DELETE /api/v1/admin/library/tracks/{id}/metadata` immediately restores tags by reading the file from disk (`ffprobe`/tag extraction) when the file is available, and clears stale cache/mtime marker so subsequent scans re-sync cleanly.
- **Library stats:** counts of active tracks/albums/artists, recent tracks (`/admin/library/tracks`, `/admin/library/stats`).

### Dashboard, logs & settings (`Admin` dashboard)

- **Dashboard stats:** user/session counts, library counts, transcode/cover cache size, process uptime, active streams and connected WebSocket clients.
- **Logs:** structured server logs read from an in-memory ring buffer (`GET /api/v1/admin/logs`, plus full JSON `slog` stream via `docker compose logs backend`).
- **Runtime settings view:** read-only display of effective non-secret configuration (`GET /api/v1/admin/settings`). Server configuration is changed by editing `.env` and restarting containers (`docker compose up -d backend`) — the UI intentionally does not pretend to hot-edit server env.

## 4. Configuration reference (`MUSICBOX_*` environment variables)

All variables are validated at startup; invalid values cause a fast, clear startup failure (never silent insecure fallback). Edit `.env` and run `docker compose up -d` to apply. **Never `source .env` in a shell** (all project scripts read `.env` with pure dotenv parsing and never execute it).

| Variable | Default | Range / validation & meaning |
|---|---|---|
| `MUSICBOX_WEB_PORT` | `80` (compose) | Published host port of Nginx `web` container |
| `MUSICBOX_WEB_BIND` | `0.0.0.0` (compose) | Published host bind address (set `127.0.0.1` if fronted by a local reverse proxy) |
| `MUSICBOX_MUSIC_PATH` | `./music` / `/music` | Host directory bind-mounted read-only to container `/music` |
| `MUSICBOX_HTTP_ADDR` | `:8080` | Backend internal listen address (keep internal to Compose network) |
| `MUSICBOX_DB_HOST` / `MUSICBOX_DB_PORT` | `postgres` / `5432` (compose) | Database connection target (`5432` port range `1..65535`) |
| `MUSICBOX_DB_NAME` / `MUSICBOX_DB_USER` / `MUSICBOX_DB_PASSWORD` | `musicbox` / `musicbox` / set in `.env` | DB name/user/password; URL-escaped by config |
| `MUSICBOX_DB_SSLMODE` | `disable` (compose) | Postgres `sslmode` (`disable` appropriate on internal private bridge; use `require`+ for external DB) |
| `MUSICBOX_JWT_SECRET` | generated in `.env` | >=32 chars; rejects `change_me`/`changeme` and repeated-char placeholders |
| `MUSICBOX_STREAM_TOKEN_SECRET` | generated independently by `init-env.sh` | >=32 chars independent HMAC stream-token secret; `init-env.sh` generates 3 distinct non-colliding 64-hex secrets; if left empty, config falls back to `MUSICBOX_JWT_SECRET` |
| `MUSICBOX_JWT_ACCESS_TTL` | `15m` | `1s`..`24h` |
| `MUSICBOX_JWT_REFRESH_TTL` | `720h` (`30d`) | Must be strictly greater than access TTL |
| `MUSICBOX_STREAM_TOKEN_TTL` | `10m` | Positive duration; signed HMAC URLs expire after this (clients refresh via `/stream-token`) |
| `MUSICBOX_ALLOW_REGISTRATION` | `false` | Allow open self-registration (`true` only if you intentionally want LAN self-signup) |
| `MUSICBOX_ADMIN_USERNAME` / `MUSICBOX_ADMIN_PASSWORD` | set by `init-env.sh` | Bootstrap pair — **both or neither**; username 3–64 `[a-zA-Z0-9._-]+`, password 8–256 runes, no NUL |
| `MUSICBOX_MAX_LOGIN_ATTEMPTS` | `10` | Failed password attempts per username/IP within window before `429` lockout (>0) |
| `MUSICBOX_LOGIN_RATE_WINDOW` | `15m` | Window duration for failed-attempt lockout (>0) |
| `MUSICBOX_AUTH_RATE_LIMIT_PER_MIN` | `60` | Per-client-IP request rate on unauthenticated `/auth/login`, `/auth/register`, `/auth/refresh` (>0) |
| `MUSICBOX_TRUST_PROXY` | process default `false`; `docker-compose.yml` sets `true` | Honor `X-Forwarded-For`/`X-Real-IP` only when the immediate peer IP matches `MUSICBOX_TRUSTED_PROXY_CIDRS` (compose sets `true` because only internal Nginx reaches backend, and CIDRs cover private/loopback ranges) |
| `MUSICBOX_TRUSTED_PROXY_CIDRS` | `127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7` | Comma-separated CIDRs of trusted reverse proxies |
| `MUSICBOX_CORS_ORIGINS` | empty (same-origin) | Comma-separated allowed browser origins; `*` is an explicit insecure allow-all opt-in; also governs WebSocket `Origin` checks |
| `MUSICBOX_SCAN_INTERVAL` | `15m` | Positive duration between periodic scans |
| `MUSICBOX_SCAN_WORKERS` | `4` | `1..64` concurrent metadata extraction workers |
| `MUSICBOX_SCAN_BATCH_SIZE` | `64` | `1..1000` rows per transactional batch upsert |
| `MUSICBOX_TRANSCODE_MAX_CONCURRENCY` | `2` | `1..32` simultaneous FFmpeg processes (`503 transcoding_busy` beyond limit after acquire wait) |
| `MUSICBOX_TRANSCODE_TIMEOUT` | `5m` | Per-FFmpeg job timeout (>0) |
| `MUSICBOX_TRANSCODE_CACHE_MAX_MB` | `2048` | LRU cache size ceiling in MiB (`0` = unlimited) |
| `MUSICBOX_TRANSCODE_CACHE_MAX_AGE` | `168h` (`7d`) | Idle cache eviction age (`0` disables age eviction) |
| `MUSICBOX_MAX_CONCURRENT_STREAMS` | `64` | Max simultaneous active stream responses (>0; excess gets `503 stream_limit_reached` + `Retry-After`) |
| `MUSICBOX_WS_MAX_CLIENTS` | `1000` | Max concurrent WebSocket connections (>0; excess handshake gets `503`) |
| `MUSICBOX_HISTORY_RETENTION_DAYS` | `365` | Days of `play_history` retained by hourly janitor (`0` keeps forever) |
| `MUSICBOX_LOG_LEVEL` / `MUSICBOX_LOG_FORMAT` | `info` / `json` | `debug`/`info`/`warn`/`error` and `json`/`text` |
| `MUSICBOX_VERSION` / `MUSICBOX_BACKEND_IMAGE` / `MUSICBOX_WEB_IMAGE` | `1.0.0` / `musicbox/backend:1.0.0` / `musicbox/web:1.0.0` | Build version label and image tag overrides |

## 5. Reverse proxy, TLS & public access

- The stack's Nginx is already hardened for direct LAN HTTP (strict CSP `script-src 'self'`, `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, HSTS on HTTPS, SPA caching rules, path-traversal 400 guard on `/api/` URIs, query-free log format so `?token=` stream/WS credentials never hit access logs, `/metrics` blocked with `404` externally).
- To put MusicBox on the Internet (not required for LAN-only use):
  1. Terminate HTTPS at Caddy / Traefik / external Nginx (or use the optional TLS example `deploy/nginx/musicbox.tls.conf.example`, which includes the shared `musicbox-locations.inc` and security snippets).
  2. Forward `Host`, `X-Forwarded-Proto`, `X-Forwarded-For` and `Range` / `If-Range` headers, and support `Upgrade` / `Connection` headers on `/api/v1/ws`.
  3. Set `MUSICBOX_TRUST_PROXY=true` and `MUSICBOX_TRUSTED_PROXY_CIDRS` to the exact IP/subnet of your reverse proxy (keep it narrow on the Internet), and set `MUSICBOX_CORS_ORIGINS` to your exact public origin(s) if you embed cross-origin — same-origin needs nothing.
  4. Never expose PostgreSQL or backend port `8080` to the public Internet (Compose already keeps them unpublished).

## 6. Metrics, health & monitoring

- `GET /healthz` (public via Nginx): process liveness `{"status":"ok"}`.
- `GET /readyz` (public via Nginx): DB readiness `{"status":"ready","checks":{"db":"ok"}}`.
- `GET /metrics` (Prometheus text): served by backend on container port `8080` **only** — public Nginx returns `404` for `/metrics` intentionally so internal pool/stream metrics are not exposed to the Internet. To scrape internally from another container on the Compose network, target `http://backend:8080/metrics`, or temporarily query via `docker compose exec backend wget -qO- http://127.0.0.1:8080/metrics`.
  - Metrics include HTTP counts/latency histograms by method/status, active streams, active transcodes, connected WS clients, scan running gauge, and pgx pool connections.
- Audit and runtime logs never log passwords, refresh tokens, stream tokens or `Authorization` headers.

## 7. Backup & restore (DB) + music files

Full guide: `docs/deployment/backup-restore.md`. Key operational facts:

- **What `backup.sh` saves:** PostgreSQL database dump (`pg_dump` inside the `postgres` container using container env credentials — no DB password on host command lines), gzipped, verified (`gzip -t`) and checksummed (`.sha256`) plus `.meta` sidecar. Written atomically via temp file + rename into a `0700` directory with `0600` file modes, with retention pruning (`MUSICBOX_BACKUP_RETENTION_DAYS`, default `30` days; `0` keeps all).
- **What is NOT in DB backups:** audio files (your host music folder — back it up with your normal NAS/rsync/snapshot backup; MusicBox mounts it read-only) and the regenerable cover/transcode cache volume (rebuilt by rescan/playback). Keep `.env` secrets safe separately: **you must back up `.env` securely** (or at least `MUSICBOX_JWT_SECRET` and DB password) because restoring DB rows without the matching JWT secret only affects old tokens (users can re-login with passwords, which are Argon2 hashes stored in DB), and stream HMAC secret rotation invalidates outstanding signed URLs.
- **Scheduled backups:** ready-made systemd units are provided in `deploy/systemd/` (`musicbox-backup.service`, `musicbox-backup.timer`) — edit paths/user in them to match your install directory before enabling.
- **Manual backup:**
  ```bash
  ./scripts/backup.sh --output-dir /srv/backups/musicbox
  ```
- **Restore:**
  ```bash
  ./scripts/restore.sh backups/musicbox-YYYYMMDD-HHMMSS.sql.gz          # interactive confirmation
  ./scripts/restore.sh --yes backups/musicbox-YYYYMMDD-HHMMSS.sql.gz    # non-interactive (scripts/cron)
  ```
  Two-phase safety:
  1. Verifies `gzip` integrity and SHA-256 checksum before touching the live database.
  2. Restores into a **fresh staging database** inside a single `ON_ERROR_STOP=1` transaction while live service keeps running.
  3. Atomically swaps database names, restarts backend (which applies embedded `golang-migrate` migrations forward), waits for `/readyz`.
  4. On **any** failure (bad SQL, staging failure, backend restart or readiness failure), **automatically rolls back** to the preserved original database. Old database is dropped only after the new one passes readiness.
  - A **23-check backup/restore test matrix** was executed on real Podman containers (permissions, atomic writes, hostile `.env` content never executed, round-trip data fidelity, rollback on invalid SQL and rollback on simulated readiness failure) and passed 23/23; full clean-install verification is recorded in `docs/release-checklist.md`.

## 8. Upgrades & migrations

See `docs/deployment/upgrade.md` for the full procedure and rollback notes:

1. Take a verified backup first (`./scripts/backup.sh`).
2. Review `.env` against `.env.example` for new variables (keep secrets unchanged).
3. Pull/rebuild and recreate:
   ```bash
   docker compose build
   docker compose up -d
   ```
   Nginx uses a startup-configured dynamic resolver (`/etc/resolv.conf` DNS with `valid=10s`) plus variable `proxy_pass`, so recreating the backend container does **not** leave Nginx proxying to a stale container IP.
4. Embedded `golang-migrate` migrations run automatically before HTTP serving on backend startup. Migrations `000001`–`000003` all have tested `up`/`down` pairs (down migrations for rollback require DB restore unless non-destructive — always take a pre-upgrade backup).
5. Verify with `./scripts/smoke-stack.sh --require-library`.

## 9. Capacity planning & troubleshooting

Measured on a 4-core AMD Ryzen 3 3200G host (full report in `docs/performance.md`):

- **Catalog pagination (100k tracks):** first pages `limit=50` p50 **~2.6 ms**, p95 **~3.2–4.4 ms**; full traversal of 100,000 tracks across 500 pages returned exactly 100,000 unique IDs (0 duplicates/omissions) under keyset cursors.
- **Search (100k duplicate-heavy tracks):** normal word searches ~10–20 ms p50 for all 3 categories combined; symbol-only literals ~35–42 ms.
- **Scanner:** 2,000 real WAV files cold scan at **64.6 tracks/s** (`ffprobe`-bound); unchanged incremental rescan of 2,000 files in **56.5 ms** (~35k files/s stat/reconcile path).
- **Concurrent limits:** tune `MUSICBOX_MAX_CONCURRENT_STREAMS`, `MUSICBOX_TRANSCODE_MAX_CONCURRENCY` and `MUSICBOX_SCAN_WORKERS` together to match CPU cores and storage IOPS — original streaming is cheap, FFmpeg transcodes are the main CPU consumer.

Common errors to recognize:
- `429` with `Retry-After`: auth rate limit or failed-login lockout (check `.env` limits, check for a misconfigured reverse proxy making all users share one source IP — verify `MUSICBOX_TRUST_PROXY` and `MUSICBOX_TRUSTED_PROXY_CIDRS`).
- `503 transcoding_busy` + `Retry-After: 2`: transcode semaphore full — increase `MUSICBOX_TRANSCODE_MAX_CONCURRENCY` if CPU headroom allows, or leave users on `original` quality.
- `503 stream_limit_reached` + `Retry-After: 5`: simultaneous stream cap reached — raise `MUSICBOX_MAX_CONCURRENT_STREAMS` for larger households.
- Tracks marked missing after NAS hiccup: check Admin -> Library -> Scan runs & errors for root/walk errors; scans skip deletion reconciliation on incomplete walks, and a clean rescan once the mount is healthy restores availability.
- Backend unhealthy right after `.env` edit: run `docker compose config` to validate interpolation and `docker compose logs backend --tail 50` — startup config validation prints the exact invalid variable name(s).

---

## Client download links («Клиенты и ссылки»)

Administrators can manage where users download Android, Windows and Linux client applications. Only these three platforms are supported (iOS and macOS clients are not part of the project).

### Web UI

1. Open **Панель управления → Клиенты и ссылки** (Admin → Clients & links, route `/admin/downloads`).
2. For each of the three platforms (**Android**, **Windows**, **Linux**) you can edit:
   - **Ссылка на скачивание с GitHub** (`github_url`) — e.g. a direct asset link on `https://github.com/<owner>/<repo>/releases/download/...` or a release page URL;
   - **Локальная ссылка** (`local_url`) — either a server-relative path starting with a single `/` (for example `/api/v1/client-downloads/files/<filename>`) or a full `http://` / `https://` URL on your LAN;
   - **Источник по умолчанию** (`primary_source`) — `github` or `local` (makes that source's button primary/highlighted on the user page);
   - **Название**, **Подпись версии** and **Подсказка** — texts shown on the user download page.
3. Edit **Ссылка на страницу релизов GitHub** (`github_releases_url`) for the top-level "Все релизы на GitHub" button (leave empty to hide it).
4. Click **Сохранить ссылки**. Validation runs both in the browser and on the backend:
   - only `http://` or `https://` URLs (with a host, no whitespace) or relative paths starting with a single `/` are accepted — `javascript:` URLs, protocol-relative `//host/...` links and spaces inside URLs are rejected with HTTP `400`;
   - every platform must keep at least one non-empty link (`github_url` or `local_url`);
   - non-admin users get HTTP `403` on `PUT /api/v1/admin/client-downloads`.

Buttons **Вернуть стандартные ссылки** (prefill built-in defaults) and **Отменить изменения** (discard unsaved form edits) help recover quickly.

### Where users download

All logged-in users (not only admins) see **Скачать клиенты** in the sidebar (`/downloads`). It displays both available sources per platform (**Скачать с GitHub** and **Скачать локально**) and links to the GitHub Releases page.

API endpoints:

- `GET /api/v1/client-downloads` — any authenticated user; returns the saved configuration or defaults when nothing has been saved yet (`updated_at: null`).
- `PUT /api/v1/admin/client-downloads` — admin only; persists the full configuration in PostgreSQL (`server_settings`, key `client_downloads`) and returns it with `updated_at`.
- `GET /api/v1/client-downloads/files/{filename}` — public download endpoint (no auth header needed, so normal browser `<a href>` downloads work directly), supports `Range` requests and returns `Content-Disposition: attachment`.

### Hosting client packages locally on the server

1. Put release packages named by your choice into `./downloads/` on the host next to `docker-compose.yml` (or set `MUSICBOX_DOWNLOADS_PATH` in `.env` to another host directory). Compose mounts it read-only into the backend container at `/downloads` (`MUSICBOX_DOWNLOADS_DIR=/downloads`).
2. Allowed filenames: ASCII letters, digits, `.`, `_`, `-` (max 200 chars, must start with a letter/digit, no `..`), ending in `.apk`, `.aab`, `.zip`, `.tar.gz` or `.deb`. Subdirectories, hidden files and path traversal are refused.
3. In **Клиенты и ссылки** set each platform's `local_url` to `/api/v1/client-downloads/files/<exact filename>` (matching filename case exactly) and optionally set `primary_source` to `local`.
4. If files come from another LAN host (e.g. a local NAS), use a full `http://192.168.x.x/...` link instead — both forms work in the UI.
