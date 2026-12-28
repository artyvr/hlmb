# MusicBox Development Guide

## 1. Prerequisites

| Toolchain | Required version | Notes |
|---|---|---|
| Go | `go.mod` declares `go 1.24.0` — use **Go 1.24+** (developed/tested with newer toolchains too, e.g. Go 1.27.5). Production image uses `golang:1.25-alpine` with `GOTOOLCHAIN=auto`. | Go 1.24 stdlib features (`os.OpenRoot`) are used. `go env CGO_ENABLED=0` builds static binary. |
| Node.js + npm | **Node 22** (LTS) with `npm` 10 (`web/package-lock.json` lockfile is committed — always use `npm ci`, not `npm install`, for reproducible installs) | App calls same-origin relative `/api/v1` URLs; Vite dev server proxies `/api` (incl. WebSocket) to `VITE_API_PROXY` (default `http://127.0.0.1:8080`). |
| PostgreSQL | **PostgreSQL 16** (`postgres:16-alpine`, extensions `citext` and `pg_trgm` created by migrations) | Needed for integration tests, migrations tests against DB, and running backend locally. |
| Docker / Podman | Docker Engine 24+ with Compose v2, or rootless Podman 5/6 | Only needed for Compose stack runs & image builds, not for `go test` on unit packages. |
| `ffmpeg` / `ffprobe` | Any recent FFmpeg (4.x/5.x/6.x/7.x) | Needed on host for transcode tests and generating audio fixtures; already baked into backend runtime image. |
| Flutter (optional per change) | Flutter stable matching client (`clients/flutter/pubspec.yaml`; local release toolchain **Flutter 3.50.4**, Dart 3.14.4) | Pass path via `FLUTTER` Make variable or `PATH` if not globally installed (e.g. `make flutter-test FLUTTER=/path/to/flutter/bin/flutter`). |
| Python 3 + PyYAML + `curl` + `openssl` | Python 3.10+ with `yaml` module | Used by `scripts/verify-openapi.py`, `scripts/smoke-stack.sh`, `scripts/init-env.sh` fallback, and CI smoke orchestration. |

---

## 2. Local PostgreSQL for integration tests (IMPORTANT SAFETY RULE)

> **NEVER point `MUSICBOX_TEST_DATABASE_URL` at a development database containing data you care about, and NEVER point it at a production database.**
> Backend integration tests under `backend/tests/` execute `TRUNCATE ... CASCADE` between test cases and will wipe every user, playlist, and track row in the target database.

Start a dedicated disposable PostgreSQL 16 container:

```bash
# Using Podman (or replace `podman` with `docker`):
podman run -d --name musicbox-dev-pg \
  -e POSTGRES_USER=musicbox \
  -e POSTGRES_PASSWORD=musicbox \
  -e POSTGRES_DB=musicbox_test \
  -p 127.0.0.1:15432:5432 \
  docker.io/library/postgres:16-alpine

# Wait for readiness:
for i in $(seq 1 30); do
  podman exec musicbox-dev-pg pg_isready -U musicbox -d musicbox_test && break
  sleep 1
done

export MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:15432/musicbox_test?sslmode=disable'
```

**Concurrency / parallel agents or worktrees:** Because tests `TRUNCATE` tables, two concurrent `go test` runs against the **same database name** will interfere and cause flaky failures. Use a separate database per worktree/test process, e.g.:
```bash
podman exec musicbox-dev-pg psql -U musicbox -d postgres -c 'CREATE DATABASE musicbox_test_agent2 OWNER musicbox;'
export MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:15432/musicbox_test_agent2?sslmode=disable'
```

When you are done testing, remove **only** that disposable test container:
```bash
podman rm -f musicbox-dev-pg
```

---

## 3. Running backend locally without Compose

Backend configuration comes from `MUSICBOX_*` env vars (`backend/internal/config/config.go`). For local dev without `.env` (or exported in your shell):
```bash
cd backend
export MUSICBOX_HTTP_ADDR=':8080'
export MUSICBOX_DB_HOST=127.0.0.1
export MUSICBOX_DB_PORT=15432
export MUSICBOX_DB_USER=musicbox
export MUSICBOX_DB_PASSWORD=musicbox
export MUSICBOX_DB_NAME=musicbox_test
export MUSICBOX_DB_SSLMODE=disable
export MUSICBOX_JWT_SECRET="$(openssl rand -hex 32)"
export MUSICBOX_STREAM_TOKEN_SECRET="$(openssl rand -hex 32)"
export MUSICBOX_CACHE_DIR=/tmp/musicbox-dev-cache
export MUSICBOX_MUSIC_PATH=/path/to/music/on/host
# Local dev convenience: enable public registration or bootstrap an admin via env:
export MUSICBOX_ALLOW_REGISTRATION=true
# Or create an initial admin on an empty DB (never logs or overwrites passwords):
export MUSICBOX_ADMIN_USERNAME=admin
export MUSICBOX_ADMIN_PASSWORD='DevOnlyPassword123!'

mkdir -p "$MUSICBOX_CACHE_DIR"
go run ./cmd/server
```
- Migrations apply automatically on startup (`backend/internal/db/db.go` -> `database.Migrate`).
- Check health: `curl http://127.0.0.1:8080/healthz` and `curl http://127.0.0.1:8080/readyz`.
- Prometheus metrics: `curl http://127.0.0.1:8080/metrics` (root path, **not** `/api/v1/metrics` — unpublished by public Nginx in Compose).
- `config.Validate()` rejects `MUSICBOX_JWT_SECRET` shorter than 32 chars, `CHANGE_ME`/`changeme` placeholders, all-same-character strings, mismatched admin username/password pairs (both must be set or both empty), out-of-range concurrency/timeout/cache values, and invalid `MUSICBOX_TRUSTED_PROXY_CIDRS` (accepts CIDRs or bare IPs).

### Direct Nginx tests without full Compose
You can validate Nginx configs using stock `nginx:1.27-alpine` by mounting `deploy/nginx/musicbox.conf` to `/etc/nginx/conf.d/default.conf:ro` and the `deploy/nginx/*.inc` snippets to `/etc/nginx/snippets/<name>:ro`, then running `nginx -t` (add self-signed certs for `musicbox.tls.conf.example`). `deploy/docker/Dockerfile.web` bakes all snippets at `/etc/nginx/snippets/` and installs `/docker-entrypoint.d/11-musicbox-resolver.sh` which writes `/etc/nginx/snippets/musicbox-resolver.inc` from container `/etc/resolv.conf` at startup.

---

## 4. Web client development

```bash
cd web
npm ci --no-audit --no-fund     # exact lockfile install (commit package-lock.json!)
npm run dev                     # Vite dev server on :5173, proxies /api (HTTP + WS) to VITE_API_PROXY or http://127.0.0.1:8080
npm run typecheck               # tsc --noEmit
npm run test                    # vitest run (jsdom + Testing Library)
npm run build                   # tsc -b && vite build -> web/dist (production bundle)
```
- `VITE_API_PROXY` is a **dev-server only** setting (`web/vite.config.ts` `server.proxy`); it is not embedded into the production SPA bundle. Production builds use same-origin relative `/api/v1` requests and relative WebSocket URL derived from `window.location`, so one `web` image serves on any host/port/domain without rebuilds.
- Unit tests live next to source (`src/**/*.test.{ts,tsx}`) and use `src/test/setup.ts`. Avoid writing to `web/` while testing another agent's uncommitted edits — run `cp -a web /tmp/web-test-copy` to test an isolated snapshot if needed.
- Browser E2E / live UI scripts: check `web/` for `scripts/e2e-smoke.mjs` or Playwright helpers and `web/README.md` if present in your checkout (added during release hardening; run with Node 22 and a running backend/stack). Without an external script you can always run `./scripts/smoke-stack.sh --base-url ...` from repo root for HTTP/API/Nginx contract verification against a built Compose deployment.

---

## 5. Flutter client development

Flutter lives in `clients/flutter/` (Riverpod state, `flutter_secure_storage`, `web_socket_channel`, and `material_ui` official Material package from Flutter 3.50). Playback uses a platform-selected `AudioBackend` adapter (`lib/core/audio/`): `just_audio` + `audio_service` on Android/iOS and `media_kit` (libmpv) on Linux/Windows, because `just_audio` has no native Linux/Windows plugin.

```bash
FLUTTER=/path/to/flutter/bin/flutter    # e.g. Flutter 3.50.4 stable

cd clients/flutter
"$FLUTTER" pub get
"$FLUTTER" analyze
"$FLUTTER" test
```
Run on a device/desktop:
```bash
"$FLUTTER" run --dart-define=MUSICBOX_API_BASE=http://127.0.0.1:8080 \
               --dart-define=MUSICBOX_DEVICE_NAME=dev-laptop
```
Build defines:
- `MUSICBOX_API_BASE`: server **origin** URL **without** trailing slash and **without** `/api/v1` (e.g. `http://127.0.0.1:8080` — `AppConfig.apiV1` appends `/api/v1` itself; see `clients/flutter/lib/config.dart`).
- `MUSICBOX_DEVICE_NAME`: label for session/device list.

### Live backend test (`test/integration_api_test.dart`)
Runs real HTTP + WebSocket client flows against a live MusicBox server. It skips automatically when `MUSICBOX_SMOKE_BASE` is unset:
```bash
MUSICBOX_SMOKE_BASE=http://127.0.0.1:8080 \
MUSICBOX_SMOKE_USER=admin \
MUSICBOX_SMOKE_PASSWORD='<admin-password>' \
  "$FLUTTER" test test/integration_api_test.dart
```
Use a **disposable test server/library** (the test exercises playlists/favorites/lyrics/history/playback state on its target library and expects at least one indexed track).

### UI integration tests on a device/emulator (`integration_test/`)

> **Important — verified behavior of Flutter 3.50 `integration_test` harness:**
> - `-d chrome` is rejected by the CLI (`Web devices are not supported for integration tests yet.`). Use Playwright for web E2E (`cd web && npm run test:e2e`).
> - `integration_test` with `-d linux` in our verification environment failed before running tests (harness reported `did not complete` / `No tests were found`), even though the built Linux bundle itself launches and runs fine. Desktop logic is covered by `test/widget_smoke_test.dart` (widget tests) + `MUSICBOX_MPV_SMOKE=1` real libmpv smoke, and full on-device UI smoke is run on **Android** (`-d emulator-5554` or a physical device serial). `SystemNavigator.pop()` is **not** used for background tests because on Android it calls `Activity.finish()` and destroys the test activity.

`integration_test/smoke_test.dart` supports `--dart-define` configuration. Always pass **literal** `--dart-define` keys — in Dart, `String.fromEnvironment(variableKey)` with a non-literal key is a compile-time macro that always evaluates to `""` (this once caused a silent launch-only pass!). Set `MUSICBOX_SMOKE_REQUIRE_LIVE=true` so a missing base URL **fails** the test instead of doing launch-only smoke:

```bash
# Reach host Nginx from Android emulator (or use http://10.0.2.2:18089 without adb reverse):
adb -s emulator-5554 reverse tcp:18089 tcp:18089

"$FLUTTER" test integration_test/smoke_test.dart -d emulator-5554 \
  --dart-define="MUSICBOX_SMOKE_REQUIRE_LIVE=true" \
  --dart-define="MUSICBOX_SMOKE_BASE=http://127.0.0.1:18089" \
  --dart-define="MUSICBOX_SMOKE_USER=admin" \
  --dart-define="MUSICBOX_SMOKE_PASSWORD='<admin-password>'"
```

What the live UI smoke asserts on device (verified passing on Android 14 KVM emulator):
- Cold start -> Login -> real login (check backend logs for `user logged in` — do not trust `All tests passed!` alone, cross-check server audit logs!).
- Catalog tracks loaded -> tap a dynamically chosen visible track -> `PlayerController.current != null` and `playing == true` -> ExoPlayer position **advances over 3 seconds of real time** via `tester.runAsync`.
- Now Playing opens; shuffle tap toggles real `player.shuffleEnabled`; Lyrics and EQ tabs open.
- Walks main sections, scrolls Settings' vertical `ListView` to `Sign out`, taps it -> verifies `AuthStatus.unauthenticated`, `player.playing == false`, `player.current == null` and backend `user logged out` event.

### Background playback & media-button runtime test (`integration_test/playback_runtime_test.dart`)

Tests real Android background playback: 3 s foreground progress -> host presses `KEYCODE_HOME` (confirmed `topResumedActivity` is launcher) -> 8 s background position sampling -> host sends OS `KEYCODE_MEDIA_PAUSE` and `KEYCODE_MEDIA_PLAY` while app is still in background -> asserts position does **not** reset to 0 and same track resumes -> host restores activity and takes screenshots.

Run with the same `--dart-define` parameters (`MUSICBOX_SMOKE_REQUIRE_LIVE=true`, `MUSICBOX_SMOKE_BASE`, `MUSICBOX_SMOKE_USER`, `MUSICBOX_SMOKE_PASSWORD`). The test synchronizes with a host helper by writing tokens (`FOREGROUND_PLAYING`, `ENTER_BACKGROUND`, `READY_MEDIA_PAUSE`, `READY_MEDIA_PLAY`, `READY_RESTORE`, `READY_FOR_SHOT`) to `/data/user/0/com.musicbox.musicbox/cache/musicbox_bg_marker.txt` inside `tester.runAsync` and waiting for host replies (`BG_CONFIRMED`, `PAUSE_SENT`, `PLAY_SENT`, `RESTORED`, `RESTORE_DONE`). All file reads/writes in `integration_test` must be inside `tester.runAsync` (file futures outside `runAsync` run in the fake-async zone and never complete). Host replies via:
`adb -s emulator-5554 shell "run-as com.musicbox.musicbox sh -c 'echo -n <TOKEN> > cache/musicbox_bg_marker.txt'"`.
Without a host helper the test times out cleanly at the marker wait with a clear message. A reference host watcher script + verified evidence (21/21 `dumpsys` samples `isForeground=true` + notification, `PAUSED(2), position=14775` -> `PLAYING(3)` in `MediaSession`) is recorded in `docs/release-checklist.md` Section 3.2.

Linux desktop requires host GTK/clang/cmake/ninja dev packages and `libsecret-1-dev` (see `.github/workflows/ci.yml` `flutter-linux` job for the exact apt list). Android builds use JDK 21 + Android SDK (`platforms;android-36`, NDK `28.2.13676358`, CMake via Flutter config).

---

## 6. Test commands and coverage

From repo root (Makefile wraps all common commands):

| Make target | Underlying command | Needs DB? |
|---|---|---|
| `make build` | `cd backend && go build -o musicbox ./cmd/server` | No (compile only) |
| `make test` | `cd backend && go test ./...` | Runs unit tests; API integration tests in `backend/tests/` **skip** when `MUSICBOX_TEST_DATABASE_URL` is unset |
| `make test-race` | `cd backend && go test -race -count=1 ./...` | Same — set `MUSICBOX_TEST_DATABASE_URL` to also race-test integration paths (strongly recommended) |
| `make vet` | `cd backend && go vet ./...` | No |
| `make fmt` | `cd backend && gofmt -w .` | No |
| `make web-typecheck` / `web-test` / `web-build` | `npm run ...` in `web/` | No |
| `make flutter-analyze` / `flutter-test` | `flutter analyze` / `flutter test` | No (`integration_api_test.dart` self-skips without `MUSICBOX_SMOKE_BASE`) |
| `make test-all` | Runs backend `-race` tests, web typecheck/test/build, Flutter analyze/test sequentially (order-safe even under `make -j`) | DB tests included if env set |
| `make verify-openapi` | `python3 scripts/verify-openapi.py --include-infra --strict-param-names --strict-security` | No (builds & runs temporary Go test for router walk — **never run concurrently with `go test`** because the checker temporarily writes and deletes `internal/httpapi/*_test.go`, which can break a concurrent compilation) |
| `make up` / `down` / `ps` / `logs` | `$(COMPOSE) ...` (override `COMPOSE='podman compose'`) | Starts full local stack |

Full PostgreSQL-backed verification (recommended before any PR):
```bash
export MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:15432/musicbox_test?sslmode=disable'
make vet
make test-race
```

Benchmarks & scale tests (opt-in — never run on a shared/production DB because they seed and truncate large tables):
```bash
cd backend
# Dedicated disposable scale DB (e.g. musicbox_backend_scale), NOT your app DB or shared test DB:
export SCALE_DB='postgres://musicbox:musicbox@127.0.0.1:5439/musicbox_backend_scale?sslmode=disable'

# Full 100k seed + cursor/traversal/search timings + real 2,000 WAV file scan benchmark (MUSICBOX_SCALE_SCAN_TEST=1):
MUSICBOX_SCALE_TEST=1 MUSICBOX_SCALE_SCAN_TEST=1 \
MUSICBOX_TEST_DATABASE_URL="$SCALE_DB" \
  go test -count=1 -v -run '^TestScalePerf100k$' ./tests -timeout=15m

# Micro-benchmarks after seeding (BenchmarkScaleListTracksCursor, BenchmarkScaleSearch, ...):
MUSICBOX_SCALE_TEST=1 \
MUSICBOX_TEST_DATABASE_URL="$SCALE_DB" \
  go test -count=1 -run '^$' -bench 'BenchmarkScale' -benchmem -benchtime=3s ./tests
```
Expected regular-suite skips without these env flags: `TestScalePerf100k` and `TestScaleSearchStepsDiag` are the **only** 2 skipped tests in the normal backend run. Measured results from the release run are recorded in `docs/performance.md`.

### Shell script checks
```bash
bash -n scripts/*.sh deploy/docker/musicbox-resolver.sh
shellcheck scripts/*.sh deploy/docker/musicbox-resolver.sh
```
All shell scripts are written with `set -euo pipefail` (or explicit exit handling in `smoke-stack.sh`), pass `bash -n` (ShellCheck runs in `make release-check` where installed), and never `source .env` or use `eval`.

Release/support helper scripts (also runnable locally for testing):
- `scripts/init-hub-env.py` — pure-stdlib `.env` generator for `docker-compose.hub.yml` (Docker Hub prebuilt images).
- `scripts/package-linux-release.sh` — packages Flutter Linux release bundle into `.tar.gz` and `.deb` (requires `dpkg-deb`).
- `scripts/package-windows-release.ps1` — packages Flutter Windows release bundle into `.zip` and verifies zip structure (PowerShell 5.1+/pwsh).
- `scripts/generate-release-notes.py` — builds GitHub release notes from `CHANGELOG.md` and verified assets.
- `scripts/cross-stack-verify.cjs` — independent Nginx + browser cross-stack verifier (`make cross-stack` or `node scripts/cross-stack-verify.cjs` with `BASE_URL`/`ADMIN_PASSWORD`).

---

## 7. Database migrations workflow

Location: `backend/migrations/`, embedded via `backend/migrations/embed.go` (`embed.FS`).

Rules:
1. **Every migration must have BOTH `NNNNNN_description.up.sql` AND `NNNNNN_description.down.sql`** (`migrations/migrations_test.go` fails if any pair is missing or unexpected filenames exist).
2. **Never edit a migration that has been released or applied anywhere.** Create the next sequential number (current set: `000001_init`, `000002_album_identity`, `000003_perf_hardening` — check `ls backend/migrations` for newer ones).
3. `000003_perf_hardening` uses plain `CREATE INDEX IF NOT EXISTS ...` (non-concurrent) **intentionally so `golang-migrate` can run each migration inside its transaction**. Do not put `CREATE INDEX CONCURRENTLY` inside a `golang-migrate` transactional migration (Postgres rejects `CONCURRENTLY` inside a transaction block).
4. Down migrations must cleanly reverse up migrations (drop indexes/tables/columns added, restore prior constraints/functions) — test both directions on a disposable database:
   ```bash
   # Apply migrations via binary or golang-migrate, or test via Go migrate CLI / integration tests:
   # With golang-migrate CLI against a disposable DB:
   migrate -path backend/migrations -database "$MIGRATE_DATABASE_URL" up
   migrate -path backend/migrations -database "$MIGRATE_DATABASE_URL" down 1
   migrate -path backend/migrations -database "$MIGRATE_DATABASE_URL" up
   ```
   `MIGRATE_DATABASE_URL` format for migrate CLI: `postgres://musicbox:musicbox@127.0.0.1:15432/musicbox_test?sslmode=disable` (add `x-migrations-table=schema_migrations` only if using custom table name — default matches).
5. Production rollback across schema changes must restore the matching pre-upgrade DB backup **and** the older binary (see [Upgrade & Rollback](../deployment/upgrade.md#4-rollback-procedures)). Never run `.down.sql` by hand on production without a verified backup.

---

## 8. API changes and OpenAPI parity

1. Business logic belongs in dedicated packages under `backend/internal/` (`auth`, `user`, `catalog`, `content`, `library`, `metadata`, `streaming`, `ws`, `db`, `domain`) — HTTP handlers in `backend/internal/httpapi` should do validation (`decodeJSON` with `DisallowUnknownFields` and body size limit), auth/RBAC context extraction, error mapping (`writeError` uniform JSON `{"error":{"code","message"}}`), and JSON responses.
2. Register new routes in `backend/internal/httpapi/router.go` `NewRouter()` inside the appropriate group (`/api/v1`, authenticated `authed`, role-gated `admin`, or stream/WS public-token groups). Note timeouts: ordinary JSON endpoints have a short server timeout, while streams (`/stream/{id}`, `/tracks/{id}/stream`), `/ws`, and `/admin/library/scan` must remain exempt from short middleware timeouts so multi-hour playback and large scans don't abort.
3. Update `docs/api/openapi.yaml` (OpenAPI 3.1) **in the same change**:
   - Method and path template must match the router (parameter names match by default — checker warns on shape-equal name differences and can enforce them with `--strict-param-names`).
   - Every operation must have non-empty `responses` including a success code (`2xx`, `101` for WebSocket, or `default`).
   - Security: root `security` plus explicit `security: []` on public endpoints (`login`, `register`, `refresh`, covers, HMAC-token streams) or `bearerAuth` refs as appropriate. Run `python3 scripts/verify-openapi.py --strict-security` to fail on any missing `security` fields.
   - Stream endpoints document BOTH `get` and `head` (per streaming contract). Alias routes (like `/tracks/{id}/stream` alongside `/stream/{id}`, or reorder alias if registered) should both be documented so `verify-openapi.py` reports zero missing and zero extra operations.
4. Run the checker:
   ```bash
   python3 scripts/verify-openapi.py
   ```
   How it works:
   - Validates `openapi` starts with `3.1`, non-empty `info.title`/`info.version`, and recursively resolves every `$ref: '#...'` JSON pointer (handling `~1`/`~0` escapes). External non-fragment refs fail offline self-containment check.
   - Captures live chi routes by writing a uniquely named temporary Go test file `backend/internal/httpapi/zz_openapi_routes_temp_<pid>_<rand>_test.go` (opened with `O_EXCL` so it never overwrites a real file), running `go test ./internal/httpapi -run '^TestZZOpenAPIRouteWalkTemp$' -count=1 -v` with `MUSICBOX_ROUTES_OUT` pointing to a `/tmp` file, and **always deleting the temp `.go` file in Python `finally:`** (even on KeyboardInterrupt or failure).
   - Compares `(METHOD, path)` sets (stripping chi mount wildcard aliases `/path/*` and trailing slashes, comparing `{param}` shapes and warning on name-only differences).
   - Non-versioned infra endpoints `/healthz`, `/readyz`, `/metrics` are excluded from `/api/v1` parity by default and listed explicitly in output (pass `--include-infra` to include them — only use `--include-infra` if `docs/api/openapi.yaml` also documents them).
   - `--routes-json file.json` uses pre-captured routes instead of invoking `go test` (useful on docs-only machines without Go).

---

## 9. Pre-release gate (`make release-check`) and CI

### Local gate
`make release-check` is intentionally strict about integration tests so release sign-off cannot be claimed on skipped DB tests:
```bash
export MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:15432/musicbox_test?sslmode=disable'
make release-check
```
Without `MUSICBOX_TEST_DATABASE_URL` it exits immediately with an error explaining that integration tests `TRUNCATE` and require a dedicated DB. With it, it runs:
1. Backend `go vet ./...` and `go test -race -count=1 ./...` with DB URL,
2. Migration pair tests (`go test -count=1 ./migrations/... -v`),
3. Web `npm run typecheck && npm run test && npm run build`,
4. `python3 scripts/verify-openapi.py`,
5. `bash -n` on all shell scripts + `shellcheck` when installed,
6. `flutter analyze` and `flutter test` when `flutter` (or `FLUTTER=/path`) is installed (prints explicit `NOTE` skip when tool absent).

For a completely clean image check (proves `docker-compose.yml` works from scratch without host `web/dist` or `data/`):
```bash
docker compose build --no-cache   # or docker compose up -d --build
./scripts/smoke-stack.sh --require-library
```

### CI workflow (`.github/workflows/ci.yml`)
Triggered on push to `main`/`master`, tags `v*`, pull requests, and manual `workflow_dispatch`.
Jobs:
- `backend`: Ubuntu + `postgres:16-alpine` service container (healthcheck `pg_isready`), `actions/setup-go@v5` from `backend/go.mod`, `ffmpeg` + `python3-yaml` installed, `go vet`, `go test -race -coverprofile=coverage.out ./...` with `MUSICBOX_TEST_DATABASE_URL`, `python3 scripts/verify-openapi.py`.
- `web`: Node 22 `npm ci` + typecheck + Vitest + build.
- `flutter-analyze-test`: `subosito/flutter-action@v2` pinned to Flutter `3.50.4` stable (`FLUTTER_VERSION` env at workflow top), `flutter pub get`, `analyze`, `test`.
- `flutter-android` (`ubuntu-latest`, Temurin JDK 21): `flutter build apk --release` (debug signing config currently in Gradle — store release signing setup is a release checklist item).
- `flutter-linux` (`ubuntu-latest`): installs `clang cmake ninja-build pkg-config libgtk-3-dev libsecret-1-dev libblkid-dev libmpv-dev libegl1-mesa-dev` and runs `flutter build linux --release`.
- `flutter-windows` (`windows-latest`): `flutter build windows --release` (native Visual Studio toolchain — cannot be cross-compiled on Linux).
- `flutter-ios` (`macos-latest`): `flutter build ios --release --no-codesign` (native Xcode toolchain, verifies AOT release compilation without requiring Apple signing certificates).
- `compose-smoke` (`needs: [backend, web]`, real Docker Engine on `ubuntu-latest`): generates MP3 fixtures with FFmpeg, runs `./scripts/init-env.sh --port 18080`, `docker compose up -d --build`, adds `/music` root and scans via REST API, runs `scripts/smoke-stack.sh --require-library`, runs real `scripts/backup.sh` + `sha256sum -c` + `gzip -t` + `scripts/restore.sh --yes` + post-restore smoke test, and dumps logs + `docker compose down -v` in an `if: always()` step.

Only after native CI jobs pass and the manual items in [`docs/release-checklist.md`](../release-checklist.md) are signed off should a release tag be published.
