# MusicBox — Tasks

Status legend: `[ ]` todo, `[~]` in progress, `[x]` done, `[!]` blocked

## Phase 1 — Architecture & Infrastructure
- [x] Analyze requirements and define architecture
- [x] Create `PROJECT_PLAN.md`
- [x] Create `ARCHITECTURE.md`
- [x] Create `TASKS.md`
- [x] Create monorepo structure (`backend/`, `web/`, `clients/flutter/`, `deploy/`, `docs/`, `scripts/`)
- [x] Initialize Go backend module and base skeleton (`cmd/server`, `internal/config`, `internal/db`, `internal/httpapi`, `internal/observability`)
- [x] Add configuration loading (env) with validation and safe defaults
- [x] Add structured logging (`slog`)
- [x] Add PostgreSQL connection pool and readiness checks
- [x] Set up migrations framework and baseline schema migration
- [x] Implement health endpoints (`/healthz`, `/readyz`)
- [x] Add Dockerfile for backend
- [x] Add `docker-compose.yml` (postgres + backend + nginx/web)
- [x] Add `.env.example` and `.dockerignore`
- [x] Add basic Nginx config for API proxy/static serving
- [x] Add Makefile/scripts for common dev tasks (including DB backup)
- [x] Add backend smoke + config + migration/DB integration tests
- [x] Verify compose stack brings up postgres + backend + web healthy (validated with rootless Podman)
- [x] Update docs (`README.md`, deployment/dev/architecture/API notes)

**Phase 1 exit criteria:** server starts, connects to Postgres, migrations run, health endpoints respond, Docker Compose works on clean setup. **DONE.**

## Phase 2 — Users & Security
- [x] User model and migrations (`users`, `user_sessions`, login attempts)
- [x] Password hashing (Argon2id)
- [x] JWT access token generation/validation
- [x] Refresh token issuance, rotation, revocation (hashed storage)
- [x] Auth endpoints: login/logout/refresh/register/change-password
- [x] Auth middleware and current-user context
- [x] RBAC middleware (admin/user)
- [x] Session management endpoints (list/revoke own sessions)
- [x] Admin user management endpoints (CRUD, block/unblock, reset password, role)
- [x] Rate limiting for auth endpoints
- [x] Input validation and consistent error responses
- [x] Security tests (auth, RBAC, session revocation, rate limit)

**Exit criteria:** admin can create/manage users; users can login/refresh/logout; roles enforced; tests pass. **DONE.**

## Phase 3 — Music Library
- [x] Library roots model and admin CRUD endpoints
- [x] Filesystem walker with allowed-root validation
- [x] Metadata extraction (tags + ffprobe)
- [x] Cover extraction and cache storage
- [x] Artists/albums/tracks upsert logic (normalization/dedup)
- [x] Initial scan + incremental rescan
- [x] Scan scheduler (periodic) and manual scan trigger
- [x] Scan run tracking and error recording
- [x] Missing/deleted file handling
- [x] Duplicate detection strategy (path hash per root; audio fingerprint deferred)
- [x] Manual metadata override endpoints (admin)
- [x] Library tests (scan, rescan, metadata, deletion detection)

**Exit criteria:** server scans configured directory, populates artists/albums/tracks, exposes metadata. **DONE.**

## Phase 4 — Music API
- [x] Catalog endpoints (tracks/albums/artists with cursor pagination/filter/sort)
- [x] Track detail endpoint
- [x] Search endpoint (FTS + trigram) with categorized results
- [x] Playlist CRUD + track ordering + import/export M3U/M3U8
- [x] Favorites endpoints (track/album/artist)
- [x] History endpoints + stats endpoints (top tracks/albums/artists)
- [x] Lyrics storage + LRC parsing/serving + upload/edit
- [x] Streaming endpoint with HTTP Range support
- [x] Signed stream tokens for clients that cannot set headers
- [x] Transcoding profiles (mp3/aac/opus) and on-demand FFmpeg transcode/cache
- [x] WebSocket hub and basic events (scan/library/playlist/favorites)
- [x] OpenAPI 3.1 spec for implemented endpoints (`docs/api/openapi.yaml`)
- [x] API/streaming tests (range requests, auth, search, playlists, transcode, WS)

**Exit criteria:** web/mobile clients can browse, search, stream, seek, manage playlists/favorites/history via API. **DONE.**

## Phase 5 — Web Client
- [x] Initialize React+TS+Vite app structure
- [x] API client, auth flow, session handling
- [x] App shell/layout (sidebar, bottom player, responsive)
- [x] Dark/light theme and design tokens
- [x] Login/profile/settings screens
- [x] Home screen (recent, continue, top, new)
- [x] Library screens (tracks/albums/artists)
- [x] Album/artist/playlist detail screens
- [x] Search UI with categories
- [x] Player core (queue, controls, seek, volume, shuffle/repeat)
- [x] Fullscreen player and mini-player
- [x] 10-band EQ + presets + persistence
- [x] Lyrics view (LRC sync, fullscreen, font size)
- [x] Playlists/favorites/history UI
- [x] WebSocket integration for live updates
- [x] Web client tests (critical flows)

**Exit criteria:** usable web music player against real backend. **DONE.**

## Phase 6 — Admin Panel
- [x] Admin route guard and layout
- [x] Dashboard stats (users, library, storage, active sessions/streams)
- [x] User management UI
- [x] Library roots management and scan controls
- [x] Scan status/errors view
- [x] System settings UI
- [x] Logs view
- [x] Admin panel tests

**Exit criteria:** admin can operate server from web UI. **DONE.**

## Phase 7 — Flutter Client
- [x] Initialize Flutter project and app architecture
- [x] API/auth integration
- [x] Core navigation and screens (home/search/library/playlists/settings)
- [x] Audio player integration (just_audio/audio_service)
- [x] Background playback + notifications + lockscreen controls
- [x] Queue/seek/shuffle/repeat
- [x] Lyrics and EQ (capability-aware per platform)
- [x] Android build/config
- [ ] ~~iOS/macOS build/config~~ — removed 2026-12-29 (project decision: only Android, Linux, Windows are supported)
- [x] Windows build/config
- [x] Linux build/config
- [x] Client integration tests/smoke tests

**Exit criteria:** Flutter app builds for Android, Windows and Linux and supports core playback flows (iOS/macOS support removed 2026-12-29). **Verified status (2026-12-26):** Android (debug + per-ABI release APKs) and Linux release bundles build and core playback flows were verified on this Linux host (67 host unit/widget tests + real libmpv smoke + live API integration + Android 14 KVM emulator UI smoke and background/FGS/media-button runtime tests). Windows build/config is implemented; its native binary is built by `windows-latest` CI (job configured in `.github/workflows/ci.yml`; cannot be built on Linux). iOS/macOS targets were removed.

## Phase 8 — Optimization
- [x] DB query review and indexes for real workloads
- [x] Large-library scan profiling and tuning
- [x] Streaming/transcoding concurrency limits and cache eviction
- [x] Security hardening pass (validation, rate limits, headers, path safety)
- [x] Load/concurrency tests (multiple users/streams)
- [x] Bug fixes and UX polish
- [x] Test coverage review for critical paths

**Exit criteria:** stable performance and security for target scenarios. **Verified (2026-12-26):** see `docs/performance.md` — 100k-track cursor pagination ~2.6 ms p50 (`limit=50`), full traversal of 100,000 tracks returns exactly 100,000 unique IDs with 0 duplicates/omissions; normal search ~10–20 ms p50; real 2,000-file `ffprobe` cold scan 64.6 tracks/s and unchanged incremental scan 56.5 ms; load/concurrency tests pass under `-race` (97 top-level PASS, 0 FAIL, 2 opt-in scale SKIPs — both scale tests also run explicitly and passed; cross-package coverage 79.6%).

## Phase 9 — Production Release
- [x] Final Docker Compose/Nginx production config
- [x] Backup/restore scripts and docs
- [x] Upgrade/migration instructions
- [x] Clean Linux server install verification
- [x] Final OpenAPI and user/admin docs
- [x] Release checklist and version/tag (checklist, `VERSION`, `CHANGELOG.md` and tag commands done; `git tag` itself pending a Git repository — see note)

**Exit criteria:** project meets readiness criteria from spec (see `PROJECT_PLAN.md` Section 12 and `docs/release-checklist.md` for the honest per-item matrix: all locally verifiable criteria passed; Windows/iOS native binaries require `windows-latest`/`macos-latest` CI, physical iOS testing requires macOS/device, and `git tag v1.0.0` requires running inside a Git repository because this workspace has no `.git`).

## Library Management Hardening (`МУЗЫКАЛЬНАЯ БИБЛИОТЕКА` §7.1–7.3)
- [x] 7.1 Сканирование: incremental mtime/size skip, bad-file cache, missing→deleted reconciliation only after clean walks, targeted `ScanPaths`/`ReprocessFile`, fsnotify events + periodic/overflow fallback, duplicate reporting; **new**: global worker budget shared across parallel roots and ffprobe process-group termination so hung child processes cannot keep a scan worker hostage.
- [x] 7.2 Метаданные: native ID3v2.2/2.3/2.4+v1, FLAC/Vorbis, Ogg/Opus, MP4/AAC, WAV parsers, multi-artist/compilation/multi-disc/alt-title handling, NFC + cp1251 Cyrillic repair, user overrides preserved; **new**: cp1251 repair for MP4 text atoms (UTF-8/class-0) and `ARTISTS`/`ALBUMARTISTS`/`SUBTITLE` freeform aliases.
- [x] 7.3 Обложки: content-hash originals, lazy `s`/`m`/`l` variants with singleflight/ETag/Web lazy loading; **new**: front-cover/resolution/decodability ranking (not raw byte length), oversized embedded originals bounded once at ingest, source-opacity format selection for opaque JPEG thumbnails, and size-aware thumbnail URLs + bounded decode width in the Flutter client.

**Verified (2027-01-02):** full `go test -race -coverpkg=./internal/... ./...` on PostgreSQL 16 green (69.8% cross-package coverage with all DB-backed tests enabled), Web Vitest 114/114 + `tsc --noEmit`, Flutter `analyze` 0 issues / `flutter test` 89 passed / Linux release bundle, live backend `integration_api_test.dart` and Linux desktop `integration_test/smoke_test.dart` (including clean logout) passed.

---

## Current Focus
**Release handoff (external gates only).** Code, tests, production packaging, docs and all locally verifiable release gates for Phases 1–9 are complete and green as of 2026-12-26. Remaining external gates: `windows-latest` CI builds Windows bundle (`flutter build windows --release`), physical Android handset checks (Bluetooth buttons, OEM battery management), and creating annotated release tag `v1.0.0` in Git after CI passes. iOS/macOS targets removed.

## Notes / Decisions Log
- 2026-12-22: Planning documents created. Chosen stack: Go + PostgreSQL + React/Vite + Flutter. Search via Postgres FTS+trgm. No Redis/Elasticsearch. Audio files stay on filesystem. Admin integrated into web app.
- 2026-12-22: Phase 1 completed and tested. Embedded `golang-migrate` migrations applied automatically; fixed migrator connection leak (`m.Close()`) found by DB integration test. Compose stack (postgres/backend/nginx) verified healthy via rootless Podman on port 8088; backup script verified.
- 2026-12-22: Phase 2 completed and tested. Live DB checks on every protected request for immediate revocation; refresh token rotation on same session; Argon2id; rate limiting counts failed attempts only; self-lockout protection. Integration tests caught and fixed `GetCredentialsByID` and rate-limit counting bugs.
- 2026-12-23: Phase 3 completed and tested. Library roots admin CRUD, scanner with symlink-safe path validation, ffprobe/tag metadata extraction, cover cache by content hash, upsert/dedup by normalized artist/album/path hash, incremental rescan, manual/periodic scan manager, missing->deleted detection, admin metadata overrides preserved across rescans. Integration tests caught ffprobe `-nostdin` arg bug and a typed-parameter SQL issue.
- 2026-12-23: Phase 4 completed and tested. Catalog/search, playlists (M3U import/export), favorites, history/stats, lyrics + LRC parsing, original Range streaming, HMAC signed stream tokens, cached FFmpeg transcoding, authenticated WebSocket events, OpenAPI 3.1 spec. Tests caught ffmpeg `-y` and typed SQL param in share token, and missing `http.Hijacker` passthrough in response logger middleware (required for WebSocket upgrade).
- 2026-12-24: Phase 5 completed and tested. React 18 + TS + Vite web player: auth/session refresh, responsive shell (with mobile navigation drawer), dark/light tokens, home/library/detail/search screens, queue/player core, fullscreen + bottom player, client-side Web Audio 10-band EQ with presets and persistence, LRC-synced lyrics with font size, playlists/favorites/history, live WS updates. Browser cannot set WS headers, so `/api/v1/ws` accepts a short-lived access token via `?token=` through `authenticateWS` only (REST endpoints still require `Authorization: Bearer`). Verified against real PostgreSQL + scanned MP3 library in a headless browser (login, browsing, playback/Range, transcoding, EQ/preset persistence, LRC editing/seek, favorites/playlists/history, WS events, 390px responsive layout); 19 Vitest tests and all backend race tests pass.
- 2026-12-25: Phase 6 completed and tested. Admin UI inside the web app behind `RequireAdmin` + admin-only `/api/v1/admin/*`: dashboard stats (users, sessions, library counts, cache size, uptime, active streams/WS clients), user management (create/edit/disable/delete/reset password, active sessions & revocation), library roots + manual/full scans, scan runs status and per-run error details, recent tracks, structured logs from an in-memory `slog` ring buffer (read-only runtime settings view showing active non-secret config; settings are changed via env/compose and restart, no fake mutation). Added `/admin/stats`, `/admin/settings`, `/admin/logs` endpoints and OpenAPI entries. Verified against real PostgreSQL + backend + Vite in a headless browser (all five admin views, scan errors dialog, user creation, non-admin redirect, no console errors); 25 Vitest tests and all backend race integration tests pass.

- 2026-12-26: Phase 7 implementation started/completed in code (smoke tests still pending). Flutter 3.50.4/Dart 3.14.4 installed locally at `/home/art/.local/share/flutter` (not on system PATH). Scaffolded `clients/flutter/` (Android/iOS/Windows/Linux targets) with Riverpod + `http` + secure token storage + `just_audio` + `audio_service` + WS + persisted server URL. Implemented auth (login/register/restore/refresh/logout/profile/password/sessions), core screens (home/search/library/albums/artists/playlists/detail/settings/now playing), queue/seek/shuffle/repeat, original-first signed stream playback with optional transcode, lyrics (LRC) view, capability-aware 10-band EQ (native Android method channel; preferences-only on unsupported platforms), and Android audio-service manifest wiring. `flutter pub get`, `flutter analyze` (only framework deprecation infos + one interpolation style info remaining), and `flutter test` (6 passing unit tests) succeed. Real device/backend integration smoke tests and platform builds were not executed in this environment (no Android SDK/Xcode/desktop toolchains/device runners configured).

- 2026-12-26: Phase 7 client smoke/integration verification completed on real backends and Android KVM emulator. Fixed two test traps that initially produced a false-green smoke: `String.fromEnvironment(variableKey)` is a compile-time macro and always returns `""` with a variable key (fixed to literal `const String.fromEnvironment('...')` keys and added `MUSICBOX_SMOKE_REQUIRE_LIVE=true` fail-fast flag), and assertions were tightened to check real `PlayerController` state via `ProviderScope.containerOf` (track non-null, `playing`, position advancing over 3s of real time, shuffle state toggling, logout clearing queue/audio and returning to unauthenticated `AuthStatus`). Verified on Android 14 API 34 KVM emulator through container Nginx (`musicboxrel` at `:18089` via `adb reverse`): `integration_test/smoke_test.dart` passed with matching server audit log `user logged in`/`user logged out` (20.5 s live session). Added `integration_test/playback_runtime_test.dart` and verified background playback with host-side `dumpsys` evidence: HOME moved `topResumedActivity` to NexusLauncher (0/21 samples with MusicBox on top), foreground service `isForeground=true` with `types=0x2` (`mediaPlayback`) in 21/21 samples, playback `NotificationRecord` present in 21/21, position advanced 8015 ms in 8.0 s background, OS `KEYCODE_MEDIA_PAUSE`/`KEYCODE_MEDIA_PLAY` paused/resumed at preserved position (14,775 ms in `MediaSession`) on the same track while backgrounded, and UI recovered cleanly on return.
- 2026-12-26: Real Flutter playback lifecycle races found by device tests and fixed: (1) `JustAudioBackend.dispose()` racing `AudioPlayer.stop()`'s internal `setPlatform()` hit upstream `just_audio` self-completing future (`if (_disposed) return _platform;`) -> `dispose()` now tracks in-flight native player futures and drains them (3 s bound) before calling `AudioPlayer.dispose()`; covered by `just_audio_backend_test.dart`. (2) `PlayerController.pause()` did not cancel an in-flight `_performLoad`, so a late `await backend.play()` completion passed `_isCurrentRequest` and overwrote `_position` with `startAt` (`0`) during pause -> introduced per-load cancellation tokens (`_LoadToken`) checked after each `await`, `pause()` cancels token + updates state synchronously, stale loads pause defensively and never touch position/playing, and `play()` during an active load queues a serialized resume preserving current position; covered by 3 deterministic tests in `player_controller_test.dart`. Final Flutter numbers: `flutter analyze` 0 issues; `flutter test` **67 passed, 0 failed, 2 opt-in skipped**; `MUSICBOX_MPV_SMOKE=1` real libmpv smoke passes with self-generated 45 s PCM WAV (removed hardcoded temp fixture path); live `integration_api_test.dart` passes through container Nginx; Linux release bundle and 3 per-ABI unsigned Android release APKs rebuilt with final code.
- 2026-12-26: Phases 8 and 9 verified end-to-end. Backend: `gofmt` clean, `go vet ./...` clean, `go mod tidy` normalized `gorilla/websocket` to direct dependency (versions unchanged); full `go test -race -coverpkg=./internal/...` on PostgreSQL 16 -> **97 PASS / 0 FAIL / 2 SKIP** (only opt-in scale tests skipped, both separately run and passed), **79.6%** statement coverage (`4056/5095`). Fixed WS hub real races (pre-handshake slot reservation under `h.mu` eliminating post-101 message loss and `MaxClients` overshoot, `connMu`/`pumpDone` cleanup sync — verified by repeated `-race` handshakes at `MaxClients=5` yielding exactly 5×`101` and 45×`503`). Search rewritten for 100k (external `$param` `to_tsquery` enabling GIN `BitmapOr` + page-ID materialized CTEs + `fz` consistent fuzzy cursor fallback). Web: Vitest **103/103** (13 files, incl. new player regression tests), typecheck/build clean, Playwright E2E **16/16** (verified 3x earlier and 2 consecutive clean-default runs on final code: 41.32 s, 42.33 s), `scripts/cross-stack-verify.cjs` (now in repo, `make cross-stack`) **8/8** groups on rebuilt final `web:1.0.0` image; fixed `LyricsView` save-banner reset bug, plus two real web player bugs found by clean-default E2E: `PlayerContext` `goto` on unchanged `currentTrack.id` set UI `playing=true` without unpausing `<audio>` (fixed with reactive `loadNonce` in load effect deps) and `audioEngine.seekElement` leaking a `loadedmetadata` listener onto the next track (fixed via `readyState` guard + cleanup in `load()`). Added `scripts/cross-stack-verify.cjs` to repo with non-vacuous checks and portable `e2e-smoke.mjs` defaults. Backup/restore matrix **23/23** passed. Fresh clean install on brand-new named volumes (`musicboxfresh`, `127.0.0.1:18091`, prebuilt `1.0.0` images, no rebuild) verified: all 3 healthy, `postgres`/`backend` ports unpublished (`PortBindings {}`), bootstrap admin login, `/music` root + scan (5 tracks), `smoke-stack.sh --require-library` all passed, `backup.sh` produced `0600` artifacts in `0700` dir, `down -v` cleaned only `musicboxfresh`. OpenAPI strict check `--include-infra --strict-param-names --strict-security`: **75/75** operations, 0 warnings. Docs added/updated: root `README.md`, `ARCHITECTURE.md`, `PROJECT_PLAN.md`, `TASKS.md`, `CHANGELOG.md`, `docs/user-guide.md`, `docs/admin-guide.md`, `docs/performance.md`, `docs/release-checklist.md`, `clients/flutter/README.md`, `docs/development/README.md`. `git tag v1.0.0` intentionally not created because `.git` is absent; Windows/iOS binaries not built on Linux and explicitly deferred to configured CI runners.
- 2026-12-29: Client platforms narrowed to **Android, Linux, Windows only** — iOS/macOS support fully removed (`clients/flutter/ios/`, `ios` capability/audio-service branches, `flutter-ios` macOS CI job, release-notes iOS section and docs). Added server-persisted client download links (`server_settings` table, migration `000004`): `GET /api/v1/client-downloads`, admin `PUT /api/v1/admin/client-downloads`, public local package download `GET /api/v1/client-downloads/files/{filename}` (Range + strict filename/extension allowlist from `MUSICBOX_DOWNLOADS_DIR`), web `/downloads` page with GitHub and local download buttons and admin tab «Клиенты и ссылки» (`/admin/downloads`). Verified: backend race integration tests, `migrate_roundtrip` up/down/up, OpenAPI strict parity 78/78, Flutter analyze 0 issues / 87 tests pass, Web Vitest 114/114 and `tsc` clean, `actionlint` clean.

- 2027-01-02: `МУЗЫКАЛЬНАЯ БИБЛИОТЕКА` §7.1–7.3 audit and hardening. Fixed pre-existing compile errors in `backend/tests/scan_sec7_integration_test.go` (uncompiled since commit) and its stale unauthenticated search/catalog calls, tightened aspect-ratio/alpha tolerance for CatmullRom rounding, and made `ffprobe` timeouts kill the whole process group on Unix (`probe_unix.go`/`probe_windows.go`). Bounded total scan extraction workers across parallel roots, improved embedded picture ranking and bounded oversized cached originals once at ingest, added MP4 cp1251 repair + multi-artist/album-artist/subtitle aliases, and switched Flutter covers to size-aware thumbnail URLs with `cacheWidth`. All local verification gates passed; Android/Windows native builds remain external CI gates.

## Risks to Watch
- Native Windows binaries are built by CI `windows-latest` (cannot cross-compile from Linux); physical Android handset checks remain for release devices. iOS/macOS clients are not supported.
- Flutter EQ/background behavior differs per platform: native DSP EQ exists only on Android (HAL-dependent session attach) and web (Web Audio); on Linux/Windows EQ is settings-only by design. Windows SMTC media controls not wired.
- Transcoding can overload CPU if many clients request non-original quality concurrently; defaults bound FFmpeg to 2 concurrent jobs, prefer `original` streaming and keep caps tuned to hardware.
- Single backend replica in v1.0: upgrades/restores have a brief restart window (two-phase restore minimizes DB load downtime and auto-rolls back on failure); stateful in-process hub/scan assumptions preclude naive multi-replica `docker compose scale backend=2` without sticky/shared coordination work.
- Path safety remains critical: never bypass `os.OpenRoot` root checks or change Nginx `/api/` traversal guard without re-running traversal/fuzz tests.
