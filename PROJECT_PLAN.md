# MusicBox (HLMB) — Project Plan

## 1. Vision

MusicBox is a self-hosted music streaming platform for personal/family use. It provides a centralized server with local audio storage, multi-user access, and clients for web, desktop (Windows/Linux), and mobile (Android/iOS).

This is a production-grade product (not a demo): real authentication, real library scanning, real streaming with range support, real multi-user isolation, and real deployability on a Linux server via Docker Compose.

## 2. Goals

- Deliver a complete, self-hosted music ecosystem comparable in core capability to modern streaming services.
- Keep architecture simple, reliable, and operable on a single Linux server.
- Use one backend API for all clients.
- Support large libraries (100k+ tracks) with fast search and low idle CPU.
- Work fully in a local network without Internet dependency.

## 3. Non-goals (v1)

- No public cloud dependency, no SaaS integrations required for core function.
- No DRM, no music store, no social network/feed.
- No recommendation ML service; recommendations are rule-based (history/top plays/recently added).
- No distributed cluster/multi-node orchestration in v1 (single-server first).
- No Redis/Elasticsearch unless proven necessary by measurements.

## 4. Technology Decisions

### Backend
- **Go 1.23+** (stable) — single static binary, strong concurrency, good HTTP/IO performance.
- **HTTP router:** `chi` (lightweight, idiomatic, net/http compatible).
- **DB access:** `pgx/v5` (`pgxpool` + `CopyFrom` for scale seeding) with explicit, parameterized hand-written SQL and `golang-migrate` migrations (no sqlc codegen in final v1.0).
- **Migrations:** `golang-migrate/migrate`.
- **Auth:** Argon2id (`golang.org/x/crypto/argon2`) for passwords; JWT access tokens (short-lived) + opaque refresh tokens (hashed in DB, rotatable).
- **Config:** env vars + YAML/ENV config file; validated on startup.
- **Logging:** structured JSON logs via `log/slog`.
- **Metadata:** `dhowden/tag` for tags; `ffprobe` (FFmpeg) as authoritative source for duration/codec/bitrate/sample rate/channels; cover extraction via tag or embedded art.
- **Audio processing:** FFmpeg/ffprobe CLI (transcoding on demand only).
- **WebSocket:** `github.com/gorilla/websocket` for realtime events (`internal/ws` Hub with pre-handshake slot reservation, per-user targeting and session re-checks).
- **OpenAPI:** OpenAPI 3.1 spec maintained as source (`docs/api/openapi.yaml`) and served by backend; request/response validation in handlers.
- **Metrics/health:** `/healthz`, `/readyz`, `/metrics` (Prometheus format, optional but cheap).

### Database
- **PostgreSQL 16**.
- Full-text search via `tsvector` + GIN indexes; `pg_trgm` for fuzzy matching.
- UUID primary keys for externally exposed resources.
- Explicit indexes for lookup/search/sort paths.

### Web Client
- **React 18 + TypeScript + Vite**.
- **Routing:** React Router.
- **Server state:** TanStack Query.
- **Client state:** Zustand (player/queue/UI).
- **Styling:** Plain CSS with design tokens (CSS custom properties), default dark theme plus light theme.
- **Audio:** HTML5 Audio + Web Audio API (EQ, crossfade, ReplayGain application, visualization hooks).
- **i18n-ready** structure (English default, Russian strings supported).

### Mobile/Desktop Client
- **Flutter (stable)** + Dart.
- **Audio:** `just_audio` + `audio_service` on Android/iOS (background, notification/lockscreen controls) and `media_kit` (libmpv) on Linux/Windows (`just_audio` has no Linux/Windows native plugin), with Linux MPRIS media controls over D-Bus (Windows SMTC not wired in v1.0).
- **State:** Riverpod or Bloc (choose one; Riverpod preferred for simplicity).
- **Storage:** secure storage for tokens, local DB/cache (drift/isar) for offline metadata cache (optional v1.1).

### Deployment
- Docker + Docker Compose.
- Nginx reverse proxy (TLS termination, static web, API proxy, caching headers).
- Persistent volumes for postgres/data/cache/logs.
- Music mounted read-only by default.

## 5. Architecture Summary

Monorepo with modular boundaries:

- `backend/` — Go API server (domain modules: auth, users, library, metadata, streaming, playlists, favorites, history, search, admin, ws).
- `web/` — React web app (also hosts admin UI under role-gated routes).
- `clients/flutter/` — Flutter app targeting Android/iOS/Windows/Linux.
- `deploy/` — Docker/Nginx configs.
- `docs/` — architecture, API, deployment, development.

All clients use the same `/api/v1` REST API and WebSocket events. Business logic lives only in backend.

## 6. Data Model (high-level)

Core entities:
- `users` (id, username, email?, password_hash, role, status, settings_json, created_at)
- `user_sessions` (refresh token sessions, device info, expires/revoked)
- `artists`, `albums`, `tracks` (metadata + file path + audio properties + scan state)
- `track_artists` (many-to-many), `genres` / track_genres
- `playlists`, `playlist_tracks`
- `favorites` (polymorphic: track/album/artist)
- `play_history` (per user, played_at, position, device)
- `lyrics` (track_id, source, format, content, synced)
- `scan_runs`, `scan_errors`
- `user_settings` (player/eq/quality/sync preferences) or embedded in users.settings_json with schema version

Files are referenced by path relative to configured library roots; DB never stores audio blobs.

## 7. API Strategy

- REST JSON under `/api/v1`.
- JWT bearer access token; refresh via HttpOnly secure cookie for web + token endpoint for native clients (configurable).
- Pagination: cursor-based for large lists (`limit`, `cursor`), consistent sorting.
- Errors: uniform error envelope `{ "error": { "code", "message", "details" } }`.
- Streaming: `GET`/`HEAD` `/api/v1/stream/{id}` and `/api/v1/tracks/{id}/stream` support `Range` requests (`206 Partial Content`), accept `Authorization: Bearer` or session-bound short-lived HMAC `?token=` minted via `POST /tracks/{id}/stream-token`, and support `quality` (`original`, `high`, `medium`, `low`, `lossless`) or explicit `transcode`/`br`.
- WebSocket: `/api/v1/ws` authenticated; event types for library updates, playback sync, playlist/favorite changes.

## 8. Security Baseline

- Argon2id passwords, strong params.
- JWT short TTL (e.g. 15m), refresh token rotation with revocation.
- RBAC middleware (admin/user + extensible permissions).
- Input validation on all endpoints.
- SQL only via parameterized queries (pgx/sqlc).
- Path traversal protection: resolve and verify real paths within configured library roots.
- Rate limiting on auth endpoints and expensive operations.
- CORS allowlist (configurable).
- Security headers via Nginx and backend.
- Audit log for critical admin/auth events.

## 9. Performance Strategy

- Stream files with `io.Copy`/`http.ServeContent` (no whole-file buffering).
- On-demand transcoding only when requested/required; cache transcoded segments/files in cache volume with size limit + eviction.
- Indexes for search/filter/sort; precomputed counts where helpful.
- Incremental library scanning (mtime/size/hash check) and background workers.
- Cover art cached/resized thumbnails.
- Avoid N+1 queries; use joins/batch loading.

## 10. Delivery Phases

1. **Architecture & infrastructure** — repo structure, backend skeleton, Postgres, migrations, config, docker-compose, health checks, docs.
2. **Users & security** — auth, JWT/refresh, RBAC, sessions, admin user APIs.
3. **Music library** — library roots, scanner, metadata extraction, covers, artists/albums/tracks model.
4. **Music API** — catalog/search/playlists/favorites/history/lyrics/streaming/range.
5. **Web client** — full web UI with player, EQ, lyrics, settings.
6. **Admin panel** — admin UI (can be integrated into web app).
7. **Flutter client** — Android/iOS/Windows/Linux app with native audio.
8. **Optimization** — perf, security hardening, tests, query/stream tuning.
9. **Production release** — final packaging, docs, backup/restore verification, clean-server install test.

Each phase ends with working, tested functionality and updated `TASKS.md`.

## 11. Risks and Mitigations

| Risk | Impact | Mitigation |
|---|---|---|
| Flutter background audio/lockscreen differences across platforms | High | Use `audio_service` + `just_audio`; isolate platform-specific code; test per platform early |
| Gapless/crossfade/EQ consistency across web/mobile/desktop | High | Define capability matrix; Web Audio for web, native audio pipelines for Flutter; EQ client-side only |
| Large-library scan performance | Medium | Incremental scan, worker queue, batched DB writes, configurable concurrency |
| Transcoding CPU load | Medium | Default to original; transcode on demand; cache; limit concurrent transcodes |
| Path traversal / unauthorized file access | High | Strict path resolution against allowed roots; never trust client paths; authorize track access |
| Metadata inconsistency across tag formats | Medium | Normalize tags; store raw+normalized; allow manual override in DB |
| Scope too large for one pass | High | Strict phased delivery; vertical slices; keep TASKS.md as source of truth |

## 12. Definition of Done (project)

Readiness matrix verified on 2026-12-26 (full evidence in `docs/release-checklist.md`, `docs/performance.md`):

| Criterion | Status | Verification summary |
|---|---|---|
| Deployable via Docker Compose | PASS | Self-contained Compose (builds backend + web inside images; only Docker required on host). Fresh clean install on new named volumes passed with all containers `healthy`. |
| Multi-user auth & RBAC | PASS | Argon2id, JWT + rotating refresh CAS, live session checks, roles, self-lockout prevention; tested under `-race` and concurrency. |
| Library scanning & metadata | PASS | Roots CRUD, tags + `ffprobe`, covers, incremental/batched scans, safe reconciliation on errors, overrides + reset. Verified on 5 MP3s in container stacks and 2,000 WAV files in scale test. |
| Streaming with seek (`Range`) | PASS | Byte-exact `206`, `HEAD`, Bearer & session-bound HMAC tokens revoked on logout; original + transcode profiles. |
| Playlists / favorites / history / search | PASS | CRUD, race-safe reorder/add, M3U import/export, share-token privacy, favorites, history/stats, FTS+trgm search (100k verified). |
| Lyrics (view, LRC sync, edit) | PASS | LRC/ELRC/txt CRUD + validation, synced highlight & tap-to-seek in web and Flutter; web save-banner bug fixed and tested. |
| EQ (supported clients) | PASS (capability-scoped) | Real Web Audio EQ on web, real native Equalizer DSP on Android when session attach succeeds; explicitly labeled settings-only on other platforms. |
| Settings sync | PASS | JSONB top-level merge (`PATCH /users/me`), targeted `user.settings.updated` WS events without echo loops, cross-client hydration. |
| Admin panel | PASS | Users/sessions, roots/scans/errors/metadata overrides, dashboard stats, log buffer, read-only non-secret runtime settings — tested in API tests and browser E2E. |
| Documented API | PASS | OpenAPI 3.1 (`docs/api/openapi.yaml`): 58 paths / 75 operations; strict parity check (`--include-infra --strict-param-names --strict-security`) 75/75 with 0 warnings. |
| Working web client | PASS | Vitest 99/99 (13 files), Playwright E2E 16/16 (3 runs), container cross-stack browser checks 8/8 groups. |
| Flutter core playback & smoke tests | PASS on Android/Linux | 67 host unit/widget tests pass, real libmpv decode smoke passes, live API test passes through container Nginx, Android 14 KVM emulator UI smoke and background/FGS/media-button runtime tests pass. |
| Flutter native binaries for 4 targets | PARTIAL (external OS runners required) | Android release APKs & Linux release bundle **built locally**; Windows and iOS native binaries cannot be built on Linux — CI jobs on `windows-latest` and `macos-latest` are configured and **must run before release distribution**. Physical iOS device testing likewise requires macOS + iPhone. |
| Tests for core scenarios & load/race safety | PASS | Backend `-race` with PostgreSQL: 97 top-level PASS, 0 FAIL, 2 opt-in scale SKIPs (scale suite run separately and passed); cross-package coverage 79.6%. Load/isolation/stream-cap tests green. |
| Offline-LAN operation (no external deps) | PASS | Container cross-stack browser test confirmed 0 external network requests during login/browse/playback; fonts/icons/assets served locally. |
| Backup/restore & clean-install safety | PASS | 23/23 backup/restore matrix checks passed (atomicity, non-sourcing `.env`, 0600 permissions, round-trip, auto-rollback on bad SQL and on failed readiness); clean fresh-volume install + smoke + backup passed. |
| Release checklist, version & tag | READY FOR TAG IN GIT REPO | `VERSION` = `1.0.0`, `CHANGELOG.md` and `docs/release-checklist.md` complete. Git tag `v1.0.0` intentionally not created here because this workspace has no `.git` directory; exact commands provided. |

## 13. Delivery Status (2026-12-26)

Phases **1–9 implementation is complete** in the monorepo, and every verification that can run on this Linux host (backend, PostgreSQL race/load/scale tests, web unit/E2E, Docker/Podman Compose stack smoke, backup/restore drills, fresh clean container install, Flutter unit/widget/mpv/API tests, Android builds, Linux bundle, and Android 14 KVM emulator UI/background tests) has been executed and passed with the measured numbers recorded in `docs/release-checklist.md` and `docs/performance.md`.

Remaining release steps that require external machines/accounts (documented step-by-step in `docs/release-checklist.md`):

1. Run `.github/workflows/ci.yml` on GitHub (or native hosts) so `windows-latest` produces the Windows release bundle and `macos-latest` produces the unsigned iOS build.
2. Sign Android releases with an upload keystore (`android/key.properties`) for distribution, and configure Apple signing in Xcode for iOS device/App Store builds.
3. Run physical device checks (physical iPhone and Android handset: real headset/Bluetooth buttons, OEM battery-saving behavior, acoustic playback, >=5 min background soak).
4. Put the tree in a Git repository and create annotated tag `v1.0.0` after CI on the tagged commit is green.

## Q&A Resolved by This Plan

1. **Where should admin live?** In the web app under `/admin` routes, backed by admin-only API. Keeps one web deployment.
2. **How to store music paths?** Track stores `library_root_id` + relative path; absolute path resolved at runtime. Prevents breakage when mount point moves.
3. **Original vs transcoded streaming?** Default original (no CPU cost). Transcode only when `quality` requests it or format unsupported (client-declared).
4. **How to do search without Elasticsearch?** Postgres `tsvector` + `pg_trgm` indexes, sufficient for 100k tracks on one server.
5. **How to keep clients in sync?** REST as source of truth + WebSocket events for invalidation/real-time updates. 

*This plan is a living document; update as phases complete.* 

