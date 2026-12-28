# MusicBox (HLMB) — v1.0.0

Self-hosted music streaming platform for personal/family use: Go API + PostgreSQL 16 metadata, local audio files on disk (mounted read-only), a full React web player with built-in admin panel, and a Flutter client for Android, iOS, Windows and Linux. Designed to run fully offline on a home LAN.

**Version:** `1.0.0` (see `VERSION`, `CHANGELOG.md`, `docs/release-checklist.md`).

## Features

- **Multi-user security:** roles (`admin`/`user`), Argon2id password hashing, JWT access tokens + rotating hashed refresh sessions with atomic compare-and-swap, live session revocation checks on every protected request, admin self-lockout protection, first-admin bootstrap via env, login failure lockout + per-IP auth rate limiting, proxy-IP trust only from configured CIDRs.
- **Music library:** directory roots (validated real paths, symlink-safe), metadata via tags + `ffprobe`, embedded cover extraction & content-hash cache, batch upserts by worker pool, periodic & manual scans, safe missing/deleted reconciliation (skipped on incomplete walks/cancellation), manual metadata overrides that survive rescans and restore cleanly from tags on reset.
- **Catalog & content:** cursor-paginated tracks/albums/artists (`sort` + `order`, ReplayGain metadata), FTS + prefix + trigram search (GIN `BitmapOr` and typo fallback, wildcard-escaped), playlists (CRUD, ordering, M3U/M3U8 import/export, share token, owner isolation), favorites (track/album/artist), listening history & top stats, LRC-synced lyrics.
- **Streaming:** `Range`/`206` and `HEAD` support on original files and cached transcodes, `quality=original|high|medium|low|lossless` or `transcode=mp3|aac|opus|flac&br=...`, Bearer OR short-lived session-bound HMAC stream tokens (revoked sessions/users immediately rejected), bounded FFmpeg concurrency with single-flight deduplication, context cancellation and size/age LRU cache eviction, stream concurrency caps.
- **Realtime & settings sync:** WebSocket hub with pre-handshake registration (no lost first events), per-user targeted events (`favorites.updated`, `playlist.updated`, `user.settings.updated`), strict Origin checks, heartbeat, slow-consumer protection and session re-checks; user player/EQ/theme settings persisted to account JSONB and synced across clients.
- **Web player + admin UI:** полностью русский интерфейс (`<html lang="ru">`, русские подписи, `aria-label`, сообщения ошибок API и склонения «1 трек / 2 трека / 5 треков», даты и числа `ru-RU`), палитры **Catppuccin** (Mocha по умолчанию, Macchiato, Frappé и Latte, с превью палитры в профиле и миграцией старых `dark`/`light`), современные локальные SVG-иконки и SVG-логотип/favicon без внешних CDN, защита карточек и списков от переполнения длинными названиями (ellipsis + `table-layout: fixed`). Home, Library (tracks/albums/artists/genres), detail pages, categorized search, playlists, favorites, history, queue/shuffle/repeat, fullscreen player, 10-band Web Audio EQ with presets, crossfade (two audio decks, 0–12s), ReplayGain (`off`/`track`/`album`), LRC sync & tap-to-seek, MediaSession keys, responsive mobile layout. Admin panel: dashboard stats, user management & session revocation, library roots & scans & per-run error details & metadata overrides, live log ring buffer view, read-only non-secret runtime settings.
- **Flutter client (Windows / Linux / Android / iOS):** русский интерфейс и русские ошибки API во всех экранах (склонения «1 трек / 2 трека / 5 треков», даты `ru-RU`, локализации Material `ru_RU`), 4 темы Catppuccin (`mocha`, `macchiato`, `frappe`, `latte`) с синхронизацией через `settings.theme` между вебом и приложениями, современные Material-иконки и векторный логотип MusicBox, новые иконки приложения (Android adaptive + PNG, Windows multi-size `.ico`, Linux bundle/hicolor), защита карточек/списков от переполнения длинными названиями, модальное «Добавить в плейлист», живой поиск с debounce и редактор LRC-текста. Riverpod + secure token storage (in-memory fallback when keyring unavailable), auth/refresh/profile/sessions, real audio backends: `just_audio` + `audio_service` on Android/iOS (background, notification/lockscreen, native Android 10-band audio-effect EQ attached to real session) and `media_kit` (libmpv) on Windows/Linux (with Linux MPRIS media controls and Linux `libgcc_s` unwinder-order fix for libmpv LuaJIT stability), LRC lyrics with tap-to-seek, capability-aware UI, cross-device settings sync, WS live updates.

## Prebuilt clients & prebuilt server images (GitHub Release + Docker Hub)

Prebuilt client packages and prebuilt server images are built by GitHub Actions (`.github/workflows/`):

- **`Release Clients`** (`release-clients.yml`) — builds Android release APKs (universal + per-ABI) and `.aab` (signed with `apksigner` verification when `ANDROID_KEYSTORE_*` secrets are set; unsigned with warnings otherwise), Windows x64 `.zip` bundle and Linux `.tar.gz` + `.deb` packages. On pushing a tag `v*` it publishes a **GitHub Release** with `SHA256SUMS.txt`, release notes from `CHANGELOG.md` and `docker-compose.hub.yml` attached. Manual `workflow_dispatch` runs build test artifacts without releasing unless `create_release=true`.
- **`Docker Hub Images`** (`docker-hub.yml`) — builds multi-arch (`linux/amd64`, `linux/arm64`) server images and publishes them to **one Docker Hub repository** `<DOCKERHUB_USERNAME>/musicbox` with tags `backend-<version>` / `web-<version>` (plus `backend-latest` / `web-latest` for stable tags). Runs on tags `v*` or manual `workflow_dispatch` (requires GitHub secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` access token).
- **Run server from prebuilt Docker Hub images (no build, no source checkout needed)** using `docker-compose.hub.yml` and `.env` created by `scripts/init-hub-env.py` (mode `0600`, random secrets, compose-validated):
  ```bash
  python3 scripts/init-hub-env.py --dockerhub-user <your-dockerhub-namespace> --version 1.0.0 --music-path /srv/music --port 80
  docker compose -f docker-compose.hub.yml up -d
  ```
  To run from `docker-compose.hub.yml` downloaded standalone (without repo checkout), use the self-contained `python3` `.env` generator block documented at the top of `docker-compose.hub.yml` or in GitHub Release notes.

Full step-by-step guide to GitHub publication, secrets, tags, workflows and Docker Hub deployment: **`docs/github-release-and-hub.md`**. Security policy and contribution guide: `SECURITY.md` and `CONTRIBUTING.md`.

## Quick start on a Linux server (Docker Compose)

Only **Docker Engine + Docker Compose v2** (or Podman with Docker-compatible compose) and `openssl` are needed — backend and web build in multi-stage Dockerfiles (`web/dist` is built inside the image; host Node/Go are NOT required).

```bash
# 1. Generate .env with random strong secrets, initial admin credentials (mode 0600)
#    and point MUSICBOX_MUSIC_PATH to your music directory on the host.
./scripts/init-env.sh --music-path /srv/music --port 80 --admin-user admin

# 2. Start stack (builds backend, frontend+nginx, pulls postgres:16-alpine).
docker compose up -d --build

# 3. Check health and smoke test.
curl -fsS http://127.0.0.1/healthz
curl -fsS http://127.0.0.1/readyz
./scripts/smoke-stack.sh --require-library   # after adding /music root & scanning in Admin -> Library

# 4. Read initial admin password from protected .env:
grep '^MUSICBOX_ADMIN_' .env
```

After first sign-in at `http://<server>/`:

1. Go to **Панель управления -> Библиотека**, add root path `/music` (container mount path; use `/music/Subdir` for a subfolder), click **Сканировать все**. Music is mounted **read-only** (`/music:ro`).
2. Create family accounts in **Панель управления -> Пользователи** (or temporarily enable `MUSICBOX_ALLOW_REGISTRATION=true`).
3. Change the bootstrap admin password in **Профиль и настройки -> Смена пароля** (this revokes all sessions, so sign in again), then remove `MUSICBOX_ADMIN_PASSWORD` from `.env` (or leave `MUSICBOX_ADMIN_USERNAME`/`MUSICBOX_ADMIN_PASSWORD` empty on restarts — bootstrap never overwrites existing passwords).

Rootless Podman notes and full env/TLS reference: `docs/deployment/README.md`. For rootless Podman set `MUSICBOX_WEB_PORT` to an unprivileged port (e.g. `8080`/`18089`); if you connect to Podman's Docker-compatible socket with Docker Compose, see the verified commands in the deployment doc.

## Backup, restore, upgrade & smoke verification

```bash
./scripts/backup.sh                         # atomic verified .sql.gz (0600) + .sha256 + .meta + retention
./scripts/restore.sh backups/<file>.sql.gz   # interactive confirm; --yes for non-interactive
# Two-phase restore: verifies gzip + SHA-256, loads into a staging DB inside a single transaction,
# swaps DBs only after load succeeds, restarts backend (which applies migrations), checks readiness
# and rolls back automatically if readiness fails. Music files and regenerable cache are not in DB dumps.

./scripts/verify-openapi.py                 # or python3 scripts/verify-openapi.py --include-infra --strict-param-names --strict-security
# Deep cross-stack + real-browser verification against a running stack (8 groups):
BASE_URL=http://127.0.0.1:8080 ADMIN_USER=admin ADMIN_PASSWORD='...' WEB_CONTAINER=musicbox-web-1 \
  node scripts/cross-stack-verify.cjs       # or: make cross-stack BASE_URL=... ADMIN_PASSWORD=...
make help                                   # common dev & ops targets
```

Detailed guides: `docs/deployment/README.md`, `docs/deployment/backup-restore.md`, `docs/deployment/upgrade.md`.

## Local development & tests

```bash
# Backend (Go 1.24+; module go 1.24.0; verified with Go 1.27.5)
cd backend
go vet ./...
go test ./...            # unit tests run without DB; DB integration tests skip unless URL set
MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:5432/musicbox_test?sslmode=disable' \
  go test -race -count=1 ./...   # NEVER point this at a non-disposable DB: tests TRUNCATE tables

# Web (Node 22 + npm; `npm ci` uses committed package-lock.json)
cd web
npm ci
npm run typecheck
npm run test             # Vitest unit/component tests
npm run build            # writes web/dist
npm run test:e2e         # Playwright browser E2E (self-seeds ffmpeg fixtures; see web/README.md)

# Flutter (Flutter 3.50 / Dart 3.14; `material_ui` package used by Flutter 3.50 SDK)
cd clients/flutter
flutter pub get
flutter analyze
flutter test
```

Scale profiling (opt-in, runs on a dedicated scale DB only): `MUSICBOX_SCALE_TEST=1 MUSICBOX_SCALE_SCAN_TEST=1 MUSICBOX_TEST_DATABASE_URL=... go test -v -run TestScalePerf100k ./tests` and `go test -run '^$' -bench BenchmarkScale -benchmem ./tests`. Measured numbers are in `docs/performance.md`.

CI (`.github/workflows/ci.yml`) runs backend race tests + OpenAPI parity on PostgreSQL 16, web typecheck/tests/build, Flutter analyze/tests, Android APK, Linux, native Windows and native macOS iOS release builds, and an end-to-end Compose build/seed/smoke/backup/restore job on Docker Engine.

## Platform verification status (honest scope)

| Client target | Code / config | Verified on this Linux host | Native-runner CI configured |
|---|---|---|---|
| Web (Chrome/Firefox desktop & mobile viewports) | Done | Unit tests (110 Vitest), 16-step browser E2E (Russian UI selectors, Catppuccin theme & overflow checks, portable self-seeding fixtures), `scripts/cross-stack-verify.cjs` (8 groups) against Nginx container stack | Build & unit in CI; stack smoke in CI |
| Android | Done | Debug APK + unsigned per-ABI release APKs built; live API smoke; KVM Android emulator UI & playback checks | `flutter build apk --release --split-per-abi` |
| Linux desktop | Done | Debug & release bundles built via libmpv (`media_kit`) and clang; real libmpv decode/seek smoke (self-generated WAV); widget smoke tests in Flutter harness (on-device UI smoke verified on Android emulator) | `flutter build linux --release` |
| Windows | Config done (`media_kit` + `media_kit_libs_windows_audio`, runners, CMake) | Cannot cross-compile on Linux (Flutter requires Windows + Visual Studio); Windows SMTC lockscreen controls not wired (`lockScreenControls=false` reported honestly; audio plays via media_kit) | `windows-latest`: `flutter build windows --release` |
| iOS | Config done (AVAudioSession/`audio_service` background mode, ATS local networking, `flutter_secure_storage`) | Cannot cross-compile on Linux (Apple requires macOS + Xcode); native EQ unavailable (`nativeEq=false` reported honestly) | `macos-latest`: `flutter build ios --release --no-codesign` |

A git tag `v1.0.0` has not been created in this workspace because the directory is not a git repository (`.git` absent); exact tag commands are in `docs/release-checklist.md`. CI native-runner jobs for Windows/iOS and physical iOS device runs must execute on their respective OS hosts before claiming signed store binaries.

## Project layout

```
backend/           Go API, embedded migrations (000001..000003), services & integration/load/scale tests
web/               React 18 + TypeScript + Vite web player and admin UI, Vitest tests, Playwright E2E script
clients/flutter/   Flutter client (Android/iOS/Windows/Linux), Riverpod, just_audio, media_kit, tests & UI smoke
deploy/docker/     Multi-stage Dockerfiles for backend (Go+FFmpeg, cross-arch support) and web (Node build -> Nginx)
docker-compose.hub.yml  Run prebuilt Docker Hub images (single repo <DOCKERHUB_USERNAME>/musicbox, backend-/web- tags)
.env.hub.example   Environment template for docker-compose.hub.yml (see scripts/init-hub-env.py)
deploy/nginx/      Hardened Nginx config (CSP/security headers, WS proxy, no token query logging, TLS example)
deploy/systemd/    Backup systemd service/timer examples
docs/              Deployment, backup/restore, upgrade, API + OpenAPI, user/admin guides, architecture, performance
scripts/           init-env, backup, atomic restore, smoke-stack, cross-stack-verify.cjs, OpenAPI router-parity checker
docker-compose.yml Self-contained production stack (postgres + backend + web/nginx, named volumes, log rotation)
```

## Documentation index

- `PROJECT_PLAN.md` — goals, architecture decisions, phase delivery status, definition of done
- `ARCHITECTURE.md` — system design, modules, schema, security, player engines, deployment
- `TASKS.md` — phase-by-phase task checklist with verification notes and decisions log
- `CHANGELOG.md`, `VERSION`, `docs/release-checklist.md` — release notes, version, release gates & tag steps
- `docs/github-release-and-hub.md` — publishing to GitHub, secrets, client release & Docker Hub workflows, Hub compose usage
- `LICENSE`, `SECURITY.md`, `CONTRIBUTING.md` — MIT license, private security reporting policy, contribution guide
- `docs/api/README.md`, `docs/api/openapi.yaml` — API guide and OpenAPI 3.1 specification
- `docs/user-guide.md` — end-user guide (web & Flutter apps)
- `docs/admin-guide.md` — server administrator guide (admin UI, roots, users, scans, logs)
- `docs/deployment/` — install/TLS/config reference, backup & restore, upgrade & rollback
- `docs/development/README.md` — dev environment, testing, scale benchmarks, conventions
- `docs/architecture/README.md` — package-level architecture notes
- `docs/performance.md` — measured load/scale/streaming/scanning results
- `clients/flutter/README.md`, `web/README.md` — client-specific build, capability and test guides

## License

Released under the **MIT License** — see `LICENSE`. Audio files remain on your filesystem and are never uploaded to third parties. No external streaming services, CDNs or web fonts are required at runtime. Third-party dependencies retain their respective licenses.
