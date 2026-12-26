# MusicBox (HLMB) — Architecture (v1.0.0)

This document summarizes the **implemented** v1.0.0 system architecture. For package-by-package internals, security invariants and pipeline details, see the companion deep-dive [`docs/architecture/README.md`](docs/architecture/README.md). Early planning drafts have been superseded by the code described here.

## 1. System overview

MusicBox is a single-server, self-hosted music streaming system designed for LAN / family use and 100k+ track libraries. Audio files live on the host filesystem (mounted **read-only** into the backend); PostgreSQL 16 stores metadata, users, sessions and user content.

```
Browser (React SPA) ──HTTPS/HTTP──┐
                                 ├──► Nginx (web container) ──► static SPA + /api/ proxy
Flutter clients ─────HTTPS/HTTP──┘         (no backend/pg host ports)
                                          │
                                          ▼
                                 Go backend (chi, :8080)
                                   ├── PostgreSQL 16 (pgxpool, max 20 conns)
                                   ├── Filesystem /music (ro) via os.OpenRoot
                                   └── ffmpeg / ffprobe CLI (metadata & transcode)

Clients ◄── WebSocket /api/v1/ws ── Hub (per-user targeted + non-private global events)
```

- **Offline-LAN capable:** no external services, fonts, CDNs or cloud APIs at runtime.
- **Stateless HTTP + DB-backed sessions:** JWT access tokens are verified AND checked against live `user_sessions` + `users.is_active` on each protected request, giving immediate revocation.
- **Single backend process (v1.0):** Compose runs one backend replica (in-process WS hub, scan manager, transcode single-flight map and rate limiters assume one process). Horizontal multi-replica scaling is post-v1.

## 2. Monorepo & technology choices

| Layer | Implementation |
|---|---|
| Backend language / router | Go (`go 1.24.0` in `go.mod`, uses `os.OpenRoot`), `go-chi/chi/v5` |
| DB access / migrations | `pgx/v5` (`pgxpool`, `CopyFrom`) with explicit parameterized SQL (no ORM/sqlc codegen); `golang-migrate/migrate/v4` embedded SQL migrations (`migrations/`) |
| Realtime | `github.com/gorilla/websocket` (`internal/ws` Hub) |
| Metadata | `dhowden/tag` tags + `ffprobe` authoritative duration/codec/bitrate/sample rate/channels, ReplayGain tag fields; content-hash cover cache |
| Transcoding | `ffmpeg` subprocesses on demand, bounded by semaphore + single-flight + timeout + atomic temp rename + LRU size/age sweeps |
| Auth | Argon2id (`m=64MiB, t=3, p=2`) password hashes; HS256 JWT access tokens (`15m` default); 256-bit opaque refresh tokens stored only as SHA-256 hashes with CAS rotation |
| Web client | React 18, TypeScript, Vite, TanStack Query, Zustand, HTML5 Audio + dual-deck Web Audio DSP (EQ, ReplayGain, crossfade) |
| Flutter client | Flutter 3.50 (`material_ui` official package), Riverpod, `http`, `web_socket_channel`, `flutter_secure_storage`, platform-specific audio via `AudioBackend` adapter interface |
| Packaging | `docker-compose.yml` (`postgres`, `backend`, `web`), multi-stage `deploy/docker/Dockerfile.backend` (Go builder -> `alpine:3.21` + `ffmpeg`, non-root `10001:10001`) and `deploy/docker/Dockerfile.web` (Node 22 build -> `nginx:1.27-alpine`) |

Backend domain packages (`backend/internal/`): `auth`, `user`, `library`, `metadata`, `catalog`, `content` (playlists/favorites/history/lyrics), `streaming`, `ws`, `httpapi` (handlers, middleware, Prometheus text metrics), `db`, `config`, `observability`, `domain`. Related cross-table features intentionally share cohesive packages (e.g. `content` for user-owned playlists/favorites/history/lyrics) so multi-table transactions stay in one store.

Database migrations:
- `000001_init`: users, sessions, library roots, artists, albums, tracks, many-to-many links, genres, playlists, favorites, history, lyrics, scan runs/errors, login attempts + FTS/trgm indexes.
- `000002_album_identity`: deterministic album identity & metadata override support.
- `000003_perf_hardening`: partial active-track keyset indexes (`added_at, id`, `title_normalized, id`, year), session/rate/janitor indexes and query constraints. Every migration has an `up`/`down` pair tested by migration tests (including up -> down -> up).

## 3. Streaming & authentication model

Endpoints (both `GET` and `HEAD`): `GET /api/v1/stream/{id}` and `GET /api/v1/tracks/{id}/stream`.

Two accepted credentials (query string never accepts raw JWTs):
1. `Authorization: Bearer <access JWT>` — live session/user check.
2. `?token=<HMAC stream token>` — minted via authenticated `POST /api/v1/tracks/{id}/stream-token`. HMAC token binds `track_id + user_id + session_id` and expiry (`MUSICBOX_STREAM_TOKEN_TTL`, default `10m`); every request still verifies the user is active and the session is non-revoked/non-expired (logout invalidates outstanding stream URLs).

Serving details:
- `os.OpenRoot` anchored at validated library root plus path-component/regular-file checks prevents `..` traversal, symlink escape and TOCTOU/FIFO/device abuse.
- `http.ServeContent` provides exact `Range` (`206 Partial Content`, `Content-Range`) and `HEAD` semantics.
- Quality profiles: `quality=original` (default), `high` (MP3 320k), `medium` (MP3 192k), `low` (MP3 128k), `lossless` (FLAC), plus explicit `transcode=mp3|aac|opus|flac&br=...`.
- Limits: active stream cap (`MUSICBOX_MAX_CONCURRENT_STREAMS`, default 64 -> `503 stream_limit_reached` + `Retry-After`), transcode semaphore (`MUSICBOX_TRANSCODE_MAX_CONCURRENCY`, default 2 -> `503 transcoding_busy` + `Retry-After: 2`), single-flight per cache key, bounded job timeout and cache size/age eviction that skips recently active files.

## 4. Search & pagination at 100k scale

- **Cursor pagination:** opaque base64url keyset cursors encoding sort key, direction and last row `(sort_value, id)` tuple; partial indexes (`000003`) keep pages `Index Only Scan` friendly.
  - Page IDs are fetched in a `MATERIALIZED` CTE (`page_ids` / `page_albums` / `page_artists`), and expensive joins/enrichment and per-album/per-artist `count(*)` run only for that page's rows.
  - Cursor tuples include all tie-break columns (`COALESCE(year,-9999), added_at, id` etc.), eliminating duplicates/skips on timestamp ties (verified on 100k tracks with forced ties -> exactly 100,000 unique IDs on full traversal).
- **Search (`GET /api/v1/search?q=...`):**
  - Lexemes via `to_tsvector('simple', $q)` -> Go builds a single prefix+exact tsquery string passed as an **external query parameter `$N`** to `to_tsquery('simple', $N)`. Avoiding SQL subquery/`string_agg` RHS (`PARAM_EXEC` InitPlan) is critical: PostgreSQL then uses GIN `Index Cond` with `BitmapOr` over the tsvector GIN and trigram GIN indexes instead of scanning the whole `tracks` table.
  - Substring `LIKE` is used for alphanumeric runs >=3 chars with `\ % _` escaping; symbol-only strings use `LIKE`-only (no wasted tsquery `%` scans).
  - Trigram `%` similarity typo fallback runs **only** when primary search returns 0 tracks on the first page (or on continuation cursors flagged `fz` so pagination stays consistent).
  - Measured results: `docs/performance.md` (~10–20 ms p50 normal 3-category search; ~2.6 ms p50 page `limit=50`).

## 5. WebSocket hub design (`internal/ws`)

- `GET /api/v1/ws` authenticated by `Authorization: Bearer` header (preferred) or `?token=<access JWT>` (browser native WebSocket cannot set custom headers). `Origin` policy matches CORS policy (`same-origin` by default when `MUSICBOX_CORS_ORIGINS` empty).
- **Pre-handshake slot reservation (Phase 8 race fix):** client slots are reserved under `h.mu` and inserted into `clients`/`userClients` maps **before** calling `Upgrade`. This guarantees two properties verified by concurrency tests:
  - A message published immediately after `101 Switching Protocols` is never lost to a registration race.
  - Simultaneous handshakes never overshoot `MUSICBOX_WS_MAX_CLIENTS` (50 simultaneous dials with `MaxClients=5` yielded exactly 5 × `101` and 45 × `503` in repeated `-race` runs). Rejected handshakes clean up their reserved slot; failed upgrades unregister cleanly.
- Per-client `connMu` + closed flag, bounded outbound queue with non-blocking publish (slow consumers disconnected instead of blocking hub mutex), dedicated writer pump with `wg` + `pumpDone` shutdown synchronization, ping/pong heartbeat, 4 KiB read limit and periodic (~30 s) live session re-validation (closing sockets of revoked sessions/disabled users).
- Event privacy: global events only for non-private catalog/scan notifications (and never include absolute host paths or `share_token` of private playlists); user-private data (`favorites.updated`, private `playlist.updated`, `user.settings.updated`) uses `PublishTo(userID, ...)`.

## 6. Client audio & capability architecture

Flutter (`clients/flutter/lib/`):
- Narrow `AudioBackend` interface (`lib/core/audio/audio_backend.dart`) with adapters chosen by `audioBackendFactory`:
  - **Android / iOS:** `JustAudioBackend` wrapping `just_audio` + `audio_service` (`MusicBoxAudioHandler` bridges `PlayerController` transport — `play()` and `pause()` are explicit/idempotent, never `togglePlayPause`). Android native 10-band DSP uses `android.media.audiofx.Equalizer` attached via method channel to the real non-zero `androidAudioSessionId`, enabling UI EQ only when attach confirms success. `audio_service` foreground service (`mediaPlayback`), notification and lockscreen media buttons verified on Android 14 emulator.
  - **Linux / Windows:** `MediaKitAudioBackend` wrapping `media_kit` (libmpv). Linux exposes MPRIS (`org.mpris.MediaPlayer2`) via pure-Dart `dbus`; Windows SMTC is not wired (`lockScreenControls: false` reported honestly).
- Lifecycle & race safety:
  - `PlayerController` serializes loads via `_loadChain` and per-load `_LoadToken`s: superseded loads, `pause()`, `stop()`, logout and session end all cancel the active token so a late-completing `setSource`/`play` cannot restart audio, overwrite position with `startAt`, or trigger spurious fallback/error banners.
  - `JustAudioBackend.dispose()` drains in-flight native player calls before calling `AudioPlayer.dispose()` (avoids `just_audio` self-completing platform future bug during teardown races).
  - `ApiClient.onSessionEnded` synchronizes `AuthController` (navigates to Login on admin revocation or refresh rejection), `PlayerController` (stops audio, clears queue) and `LibraryController` (disconnects WS, clears private state). Endpoint-specific `401` after a successful refresh (e.g. wrong current password on change-password) never wipes valid tokens.

Web (`web/src/`): dual `<audio>` deck `AudioEngine` (crossfade `0..12s`, disabled on repeat-one / <2 tracks / queue end on repeat-off), Web Audio `BiquadFilter` 10-band EQ + presets, ReplayGain (`off|track|album` with compressor limiter), LRC sync & tap-to-seek, MediaSession keys, fullscreen keyboard shortcuts (`Space`, `←`/`→` ±5 s, `Esc`).

Full capability matrix and per-platform truth tables: [`clients/flutter/README.md`](clients/flutter/README.md) and [`docs/user-guide.md`](docs/user-guide.md#6-equalizer--audio-features-honest-per-platform).

## 7. Security architecture

- Passwords Argon2id; JWT secret validation (length >=32, no placeholder/repeated-char patterns), independent `MUSICBOX_STREAM_TOKEN_SECRET`, no hardcoded credentials; first-admin bootstrap under PostgreSQL advisory transaction lock (never overwrites passwords).
- Two-layer login throttling: DB failed-attempt window lockout + per-client-IP rate limit on `/auth/login`, `/auth/register`, `/auth/refresh` (trusted client IP derived only from validated `MUSICBOX_TRUST_PROXY` + `MUSICBOX_TRUSTED_PROXY_CIDRS`, never raw trust-all `X-Forwarded-For`).
- RBAC (`admin`/`user`), admin self-lockout prevention, strict JSON decoding (`DisallowUnknownFields`, body size caps), parameterized SQL everywhere, path-traversal protection both at backend (`os.OpenRoot`) and Nginx (`/api/` URIs containing `..` or `%2e%2e` rejected with `400`).
- CSP & headers on backend and Nginx (strict SPA `script-src 'self'`, API `default-src 'none'`, `nosniff`, `X-Frame-Options: DENY`, `Permissions-Policy`, HSTS on HTTPS), security headers `CORP`/`COOP` policy, public `404` for `/metrics`, query-free Nginx access logs (no `?token=` in logs).
- Nginx dynamic DNS resolver via startup entrypoint (`/etc/resolv.conf` + `valid=10s`) + variable `proxy_pass` so backend container IP changes on upgrades never leave Nginx pointing at a dead IP.

## 8. Deployment, backup/restore & observability

- Compose services: `postgres` (no published port, named volume `postgres_data`), `backend` (no published port, named volume `cache_data`, `/music` read-only host bind, `stop_grace_period: 20s`, non-root `10001`), `web` (Nginx on `${MUSICBOX_WEB_BIND}:${MUSICBOX_WEB_PORT}`). Healthchecks on all services (`/healthz` -> backend `/readyz` chain -> web `/healthz`).
- Graceful shutdown: SIGINT/SIGTERM stops new HTTP work, closes WS hub, cancels background scans/transcodes and drains HTTP with 15 s budget inside 20 s compose grace period.
- Backups: `scripts/backup.sh` (container-internal `pg_dump`, gzip + SHA-256 + `.meta` atomic sidecars in `0700` dir / `0600` files, non-sourcing `.env` parser, post-verify retention). Restores: `scripts/restore.sh` (checksum pre-check -> single-transaction `ON_ERROR_STOP` load into staging DB while live runs -> atomic DB swap -> backend migration start -> `/readyz` verification -> automatic rollback to preserved DB on failure).
- Observability: JSON `slog` to stdout (plus in-memory ring buffer for admin log viewer), audit events for auth/admin actions (secrets redacted), internal Prometheus `/metrics` endpoint. Post-deploy verification via `scripts/smoke-stack.sh` (and Playwright / container cross-stack / Android emulator suites — documented in `docs/release-checklist.md`).
