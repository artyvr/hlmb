# Contributing to MusicBox

Thank you for helping improve MusicBox! This guide covers local setup, mandatory verification gates and release workflows.

## Ground rules

- **Never commit secrets or local state:** `.env`, `.env.*` (except `.env.example` and `.env.hub.example`), `android/key.properties`, `*.jks`/`*.keystore`/`*.p12` are git-ignored — keep them out of commits and screenshots. If you suspect a secret leaked, rotate it immediately.
- **Never run DB integration tests against a shared or production database.** Tests in `backend/tests/` run `TRUNCATE ... CASCADE`. Always use a **dedicated disposable test database** (`MUSICBOX_TEST_DATABASE_URL` pointing to e.g. `musicbox_test` on a local throwaway Postgres container). Scale tests (`MUSICBOX_SCALE_TEST=1`) need a **separate dedicated scale DB**.
- Keep `gofmt`, strict OpenAPI parity, TypeScript typecheck, Flutter `analyze` and unit/widget tests green on every PR.

## Repository layout

- `backend/` — Go API server (`chi`, `pgx`, `golang-migrate`, `gorilla/websocket`). Go version in `backend/go.mod` (`go 1.24.0`, tested on Go 1.24+ and Go 1.27).
- `web/` — React 18 + TypeScript + Vite SPA and admin UI (Node 22, npm lockfile committed).
- `clients/flutter/` — Flutter client (`3.50.4` pinned in workflows) for Android, iOS, Windows and Linux (`just_audio`/`audio_service` on Android/iOS, `media_kit` on Linux/Windows).
- `deploy/` — Dockerfiles (`deploy/docker/`), hardened Nginx configs (`deploy/nginx/`), systemd backup timer examples (`deploy/systemd/`).
- `scripts/` — production & verification scripts (`init-env.sh`, `init-hub-env.py`, `backup.sh`, `restore.sh`, `smoke-stack.sh`, `cross-stack-verify.cjs`, `verify-openapi.py`, packaging scripts).
- `docs/` — architecture, OpenAPI spec, deployment, backup/restore, performance and release docs.

## Local setup & dev servers

See `docs/development/README.md` for detailed environment instructions. Common loop:

```bash
# Backend (PostgreSQL 16 running locally; URL points to a DEDICATED test DB)
cd backend
go vet ./...
MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:5432/musicbox_test?sslmode=disable' \
  go test -race -count=1 ./...

# Web (Node 22)
cd web
npm ci
npm run typecheck
npm run test
npm run build
npm run test:e2e   # Playwright browser E2E (self-seeds ffmpeg fixtures)

# Flutter
cd clients/flutter
flutter pub get
flutter analyze
flutter test
```

Or run the combined local gate:
```bash
make release-check MUSICBOX_TEST_DATABASE_URL='postgres://...'  # or pass MUSICBOX_TEST_DATABASE_URL env to make
```

### Important gotchas (learned from real failures)

- **Never run `scripts/verify-openapi.py` concurrently with `go test`.** The checker temporarily writes and deletes a `*_test.go` file in `backend/internal/httpapi` to walk chi routes; concurrent compilation can fail with "file not found". Run sequentially (or via `make release-check`, which orders steps sequentially).
- Always use **literal** keys in `String.fromEnvironment('KEY')` — `String.fromEnvironment(variable)` is a compile-time macro that returns `""`. For live Flutter UI smoke on Android emulator pass `--dart-define="MUSICBOX_SMOKE_REQUIRE_LIVE=true"` and verify login/logout in backend logs.
- Linux/Windows desktop audio uses `media_kit` (libmpv); Linux runtime requires `libmpv2`/`libmpv1` on user machines. `just_audio`/`audio_service` are used on Android/iOS only (no native Linux/Windows plugin exists).
- Keep `material_ui` dependency in Flutter — it is the official Flutter 3.50 Material library package, not a random third-party lookalike.

## Pull requests

1. Fork the repository and create a feature branch from `main` (`git checkout -b feat/short-description`).
2. Make focused, minimal changes matching surrounding style (`gofmt` for Go, `dart format` for Dart, project TS/ESLint style for web).
3. Update `docs/api/openapi.yaml` whenever adding/changing/removing any route or parameter and verify strict parity:
   `python3 scripts/verify-openapi.py --include-infra --strict-param-names --strict-security`
4. Add or update tests covering your change (unit + DB integration + component/widget where applicable).
5. Update `CHANGELOG.md` under `[Unreleased]` or the upcoming release section if user-facing behavior changes, and update affected docs.
6. Open a PR using the repository PR template. CI (`.github/workflows/ci.yml`) runs:
   - Backend vet, race tests on PostgreSQL 16, OpenAPI strict parity.
   - Web typecheck, Vitest and production build.
   - Flutter analyze & unit/widget tests, Android APK, Linux, Windows and iOS (`--no-codesign`) release builds.
   - Full Docker Compose build -> seed -> `smoke-stack.sh` -> backup & restore round-trip on Docker Engine.

## Releases, GitHub client packages and Docker Hub

Release and publishing workflows (details in `docs/github-release-and-hub.md`):

- **`release-clients.yml`** (`Release Clients`): builds signed (when secrets set) or unsigned Android release APKs/AAB, Windows `.zip`, Linux `.tar.gz` and `.deb`, verifies artifacts and publishes a GitHub Release on tag `v*` (with `SHA256SUMS.txt` and `docker-compose.hub.yml`). Manual `workflow_dispatch` runs build artifacts without publishing a release by default.
- **`docker-hub.yml`** (`Docker Hub Images`): builds multi-arch (`linux/amd64,linux/arm64`) backend and web images and pushes them to **one Docker Hub repository** (`<namespace>/musicbox`) with tags `backend-<version>` / `web-<version>` (plus minor and `-latest` tags for stable releases). Runs on tag `v*` and `workflow_dispatch`.

Before tagging a release:
1. Update `VERSION`, `clients/flutter/pubspec.yaml` `version:` and `web/package.json` `version:` consistently, and add a matching `## [X.Y.Z] - YYYY-MM-DD` section to `CHANGELOG.md`.
2. Run `make release-check` (with a disposable `MUSICBOX_TEST_DATABASE_URL`) locally and ensure `CI` passes on `main`.
3. Configure required GitHub secrets (`DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN` and optional `ANDROID_KEYSTORE_*` signing secrets).
4. Push tag `vX.Y.Z` (tag workflows assert `VERSION` file matches the tag version and fail fast on mismatch).

## Code of conduct

Be respectful, constructive and kind in reviews and issues. No harassment, personal attacks or discriminatory language. Maintainers may remove comments or contributions that violate this expectation.
