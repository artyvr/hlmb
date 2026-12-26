# Publishing to GitHub, Client Releases & Docker Hub

This guide explains how to publish MusicBox on GitHub, configure the GitHub Actions secrets, produce ready-to-install client packages on a GitHub Release and run the server from prebuilt Docker Hub images — with **no source build on user machines**.

## 1. What is already prepared in the repository

### Repository & community files
- `LICENSE` — **MIT License** (Open Source; matches `org.opencontainers.image.licenses="MIT"` labels on Docker images and `license: MIT` in `web/package.json`).
- `README.md`, `CHANGELOG.md`, `ARCHITECTURE.md`, `PROJECT_PLAN.md`, `TASKS.md` and `docs/`.
- `SECURITY.md` — supported versions, private vulnerability reporting instructions, response expectations and security scope.
- `CONTRIBUTING.md` — local dev setup, disposable-DB safety rules, verification gates, PR and release process.
- `.gitattributes` — enforces **LF** line endings on checkout for `.sh`, `.py`, `.sql`, YAML and Docker files (critical so Windows contributors never break Linux Docker builds with CRLF); CRLF for `.bat`/`.ps1`; binary markers for images/keys/archives.
- `.gitignore` — excludes `.env`, `.env.*` (except `.env.example` and `.env.hub.example`), `*.jks`/`*.keystore`, `key.properties`, build outputs, caches, `__pycache__`, test/coverage artifacts. Also `.dockerignore` excludes `.git`, `.env*`, `clients/`, `web/node_modules/` and `web/dist/` from Docker build context.
- `.github/PULL_REQUEST_TEMPLATE.md`, `.github/ISSUE_TEMPLATE/bug_report.yml`, `.github/ISSUE_TEMPLATE/feature_request.yml`, `.github/ISSUE_TEMPLATE/config.yml` — GitHub PR and structured Issue Forms templates.
- `.github/dependabot.yml` — weekly dependency update PRs for Go (`/backend`), npm (`/web`), pub (`/clients/flutter`), GitHub Actions and Docker (`/deploy/docker`).

### GitHub Actions workflows

| Workflow | File | Triggers | What it does | Publishes? |
|---|---|---|---|---|
| **CI** | `.github/workflows/ci.yml` | Push to `main`/`master`/`v*`, PRs, manual dispatch | Backend vet + race tests on Postgres 16 + OpenAPI strict parity; web typecheck/test/build; Flutter analyze/test; Android APK, Linux, Windows and iOS (`--no-codesign`) builds; full Compose build + seed + smoke + backup/restore round-trip on Docker Engine | No — quality gate CI |
| **Release Clients** | `.github/workflows/release-clients.yml` | Tags `v*`; `workflow_dispatch` | `verify-source` gate (backend race tests, OpenAPI, web tests, Flutter tests) runs **in parallel** with client builds. Builds Android APKs + AAB, Windows zip, Linux tar.gz + deb; verifies signatures/structures; generates `SHA256SUMS.txt` and release notes from `CHANGELOG.md` | **GitHub Release** on `v*` tags (or manual `create_release=true`) |
| **Docker Hub Images** | `.github/workflows/docker-hub.yml` | Tags `v*`; `workflow_dispatch` | `verify-source` gate (backend race tests, OpenAPI, both Compose `config` validations) runs **before any push**. Builds multi-arch (`linux/amd64,linux/arm64`) backend and web images, pushes to **one** Docker Hub repo with `backend-*` and `web-*` tags, then verifies the pushed multi-arch manifests on Docker Hub | **Docker Hub images** |

All workflows default to least-privilege `permissions: contents: read`; only the `release` job in `release-clients.yml` elevates to `contents: write` (needed to create GitHub Releases with `GITHUB_TOKEN`).

---

## 2. Pushing the repository to GitHub for the first time

1. **Check `.env` and secrets are ignored before staging:**
   ```bash
   git status --short
   # Verify ignore rules catch secrets and build output:
   git check-ignore -v .env clients/flutter/android/key.properties clients/flutter/build web/node_modules
   ```
2. **Initialize and commit** (if starting from this non-git source tree):
   ```bash
   git init -b main
   git add .
   # Sanity-check what will be committed — must NOT list .env, *.jks, key.properties, build/ or node_modules/:
   git status --short | head -100
   git commit -m "MusicBox v1.0.0"
   ```
3. **Create the GitHub repository and push:**
   ```bash
   # Option A: GitHub CLI (https://cli.github.com) — creates public repo and sets origin
   gh repo create <your-username>/musicbox --public --source=. --remote=origin --push

   # Option B: create an empty repo named `musicbox` on github.com via the web UI, then:
   git remote add origin https://github.com/<your-username>/musicbox.git
   git push -u origin main
   ```
4. **Repository settings on GitHub:**
   - **Settings -> General -> Features:** enable **Issues** and **Discussions** (optional). Enable **Security -> Code security -> Private vulnerability reporting** so researchers can report bugs privately as described in `SECURITY.md`.
   - **Settings -> Branches -> Add branch ruleset** (recommended for `main`): require pull requests and require the `CI` status checks (`backend`, `web`, `flutter-analyze-test`, etc.) to pass before merging. Keep release tag creation for maintainers only.
   - **Settings -> Actions -> General -> Workflow permissions:** leave default `GITHUB_TOKEN` permissions restricted (workflows declare their own minimal `permissions:` explicitly). GitHub Actions from third parties (`subosito/flutter-action@v2`, `actions/setup-*`, `docker/*`) must be allowed (`Allow all actions and reusable workflows` or allow `actions/*`, `docker/*`, `subosito/*`).

---

## 3. Configuring GitHub Secrets & Variables (required for publishing)

Go to **Settings -> Secrets and variables -> Actions**.

### 3.1 Docker Hub (required for Docker Hub images and `docker-compose.hub.yml` deployment)

Create a Docker Hub **Personal Access Token** (never use your Docker Hub account password):
1. Sign in at `https://hub.docker.com` -> account avatar -> **Account settings** -> **Security** -> **Access Tokens** -> **Generate new token**.
2. Permissions: **Read, Write, Delete** (or **Read & Write**) for repository scope; name it e.g. `github-actions-musicbox`. Copy the token once (shown only once).
3. Set GitHub repository secrets:
   - `DOCKERHUB_USERNAME` — your Docker Hub **login username** (used by `docker/login-action`).
   - `DOCKERHUB_TOKEN` — the access token created above.
   - *(Optional)* GitHub **Variable** `DOCKERHUB_NAMESPACE` (under **Secrets and variables -> Actions -> Variables** tab, not Secrets): set this to an **organization namespace** on Docker Hub if images should be pushed under an org name different from the bot login username. If `DOCKERHUB_NAMESPACE` is unset, images go to `DOCKERHUB_USERNAME`.

Repository on Docker Hub:
- All images go into **one Docker Hub repository** named `musicbox` inside your namespace (`<namespace>/musicbox`). Docker Hub automatically creates a public repository on first push; you can also pre-create `<namespace>/musicbox` in Docker Hub UI to write its overview/description and confirm visibility is **Public**.
- If `vars.DOCKERHUB_NAMESPACE` points to an org, the token owner must have **Admin/Read & Write** team permissions on that org namespace in Docker Hub.

### 3.2 Android release signing (optional, recommended for installable release APKs and Play Store AAB)

`clients/flutter/android/app/build.gradle.kts` never signs release builds with a debug key. Behavior:
- **Without signing secrets:** `release-clients.yml` builds **unsigned** release APKs and `.aab` and verifies via `apksigner` that they are indeed unsigned (fails build if debug-signed!). The workflow emits GitHub warnings and the GitHub Release body explicitly warns users that APKs must be signed before phone installation.
- **With signing secrets configured:** `release-clients.yml` writes `android/key.properties` (mode `0600`, cleaned up after build), builds signed release APKs and `.aab`, verifies every APK with `apksigner verify --verbose` **and rejects Android Debug certificates**, and runs `jarsigner -verify` on the `.aab`. Release notes state the APKs are release-signed.

Required secrets when you want signed Android releases (set all four together):
- `ANDROID_KEYSTORE_BASE64` — base64-encoded binary upload keystore (`.jks`).
- `ANDROID_KEYSTORE_PASSWORD` — keystore store password.
- `ANDROID_KEY_ALIAS` — key alias (e.g. `upload`).
- `ANDROID_KEY_PASSWORD` — key password.

Generate upload keystore and secrets (run locally on your secure machine):
```bash
# 1. Create upload keystore (keep it backed up safely offline; never commit!)
keytool -genkeypair -v \
  -keystore upload-keystore.jks -keyalg RSA -keysize 2048 -validity 10000 \
  -alias upload -storetype JKS

# 2. Convert to single-line base64 file (Linux: base64 -w 0; macOS: base64 without line breaks by default):
base64 -w 0 upload-keystore.jks > keystore.b64        # Linux
# base64 -i upload-keystore.jks -o keystore.b64        # macOS

# 3. Upload to GitHub using GitHub CLI (avoids pasting secret text into shell history):
gh secret set ANDROID_KEYSTORE_BASE64 --repo <owner>/<repo> < keystore.b64
gh secret set ANDROID_KEYSTORE_PASSWORD --repo <owner>/<repo>   # prompts hidden
gh secret set ANDROID_KEY_ALIAS --body "upload" --repo <owner>/<repo>
gh secret set ANDROID_KEY_PASSWORD --repo <owner>/<repo>        # prompts hidden
# 4. Securely delete local keystore.b64 helper file (keep upload-keystore.jks backed up offline):
shred -u keystore.b64 2>/dev/null || rm -f keystore.b64
```

iOS note: installable iOS builds require an Apple Developer Program account and provisioning in Xcode, so public release workflows intentionally do not distribute unsigned iOS binaries; `ci.yml` verifies `flutter build ios --release --no-codesign` compiles on `macos-latest`.

---

## 4. How the release workflows run

### Version consistency rule (prevents mismatched releases)
Both release workflows read `VERSION` (currently `1.0.0`) and check it against the git tag:
- Tag `v1.0.0` -> version `1.0.0`. If `VERSION` file contains anything else, `prepare` fails immediately with a clear error before building or pushing anything.
- Client build version comes from `clients/flutter/pubspec.yaml` (`version: 1.0.0+1`), and web from `web/package.json` — keep these in sync with `VERSION` and `CHANGELOG.md` (`## [1.0.0] - YYYY-MM-DD`) before tagging.

### Publishing a release with one tag push
```bash
# 1. Ensure VERSION, pubspec.yaml version, web/package.json version and CHANGELOG.md section are aligned, and main is green in CI.
git tag -a v1.0.0 -m "MusicBox v1.0.0"
git push origin v1.0.0
```

On tag push `v1.0.0` three workflows run:
1. `CI` — full repository quality gates on `main` toolchain.
2. `Release Clients` — runs `verify-source` gate + builds client packages concurrently, then publishes a **GitHub Release** titled `MusicBox 1.0.0` with these exact files (10 assets total):
   - `musicbox-1.0.0-android-universal.apk`
   - `musicbox-1.0.0-android-arm64-v8a.apk`
   - `musicbox-1.0.0-android-armeabi-v7a.apk`
   - `musicbox-1.0.0-android-x86_64.apk`
   - `musicbox-1.0.0-android.aab`
   - `musicbox-1.0.0-windows-x64.zip` (extract whole zip: `musicbox.exe` at root, `data/` and bundled `libmpv-2.dll`)
   - `musicbox-1.0.0-linux-amd64.tar.gz` (top-level folder `musicbox-1.0.0/` + `README.txt` with runtime instructions)
   - `musicbox_1.0.0_amd64.deb` (installs to `/opt/musicbox`, `/usr/bin/musicbox` symlink and `.desktop` launcher; `Depends` includes `libgtk-3-0`, `libsecret-1-0`, `libegl1`, `libgles2`, `libmpv2 | libmpv1` and `Recommends` `libgl1-mesa-dri, dbus`)
   - `SHA256SUMS.txt` (checksums of all the above files, verified before upload)
   - `docker-compose.hub.yml` (prebuilt Docker Hub Compose file)
   - Release body: `CHANGELOG.md` `[version]` section + Docker Hub run instructions + download descriptions. Re-running the workflow on an existing tag **updates** notes and uploads assets with `--clobber` instead of failing on duplicate release.
3. `Docker Hub Images` — runs `verify-source` gate first, then builds and pushes to `<namespace>/musicbox` (single Docker Hub repo):
   - Backend tags: `backend-1.0.0`, `backend-1.0` (for standard `X.Y.Z` versions), and `backend-latest` (only for stable non-prerelease `X.Y.Z` tags, or when manually forced).
   - Web tags: `web-1.0.0`, `web-1.0`, and `web-latest` under the same rules.
   - All tags are multi-arch (`linux/amd64` and `linux/arm64`), with `provenance: false` for clean classic OCI/Docker manifests and GitHub Actions layer cache (`scope=hub-backend` / `scope=hub-web`). After push, a verification step inspects the pushed registry manifest JSON and fails if `linux/amd64` or `linux/arm64` is missing.
   - Prerelease tags like `v1.0.0-rc1` publish `backend-1.0.0-rc1` and `web-1.0.0-rc1` **without** overwriting `-latest` tags automatically.

### Manual test runs without releasing
- **Client test build (no GitHub Release):**
  In GitHub Actions UI -> **Release Clients** -> **Run workflow** -> leave `create_release` unchecked (`false`). Builds all packages and uploads them as workflow run **Artifacts** (kept 30 days) without publishing a release. Optionally pass `version_label` like `1.0.0-rc1` (no `VERSION` match required when not creating a release).
- **Manual Docker Hub push (test tag, no `latest` overwrite):**
  Actions UI -> **Docker Hub Images** -> **Run workflow** -> set `version` to e.g. `1.0.0-rc1` or `dev-test` (safe characters `X.Y.Z` or `X.Y.Z-suffix`) and `push_latest` unchecked -> pushes `backend-<version>` and `web-<version>` tags only.
  Via CLI: `gh workflow run "Docker Hub Images" -f version=1.0.0-rc1 -f push_latest=false`.

---

## 5. Docker Hub image tag scheme and `docker-compose.hub.yml`

Because you chose **one Docker Hub repository** per namespace, component identity is in the **tag prefix**:

| Component | Image reference pattern | Example for `DOCKERHUB_USERNAME=alice`, `MUSICBOX_VERSION=1.0.0` |
|---|---|---|
| Backend API (`Go + FFmpeg`, non-root `10001`) | `<DOCKERHUB_USERNAME>/musicbox:backend-<MUSICBOX_VERSION>` | `alice/musicbox:backend-1.0.0` |
| Web SPA + Nginx (`Nginx` proxy) | `<DOCKERHUB_USERNAME>/musicbox:web-<MUSICBOX_VERSION>` | `alice/musicbox:web-1.0.0` |
| PostgreSQL 16 | `postgres:16-alpine` (official image, configurable via `MUSICBOX_POSTGRES_IMAGE`) | `postgres:16-alpine` |

`docker-compose.hub.yml`:
- Contains **no `build:` sections** and requires **no source checkout** — pure `image:` pull and run.
- Keeps the exact same hardening, env names and named volumes as `docker-compose.yml`: `postgres` and `backend` ports unpublished, host music directory mounted read-only at `/music:ro`, named volumes `postgres_data` and `cache_data`, healthchecks on all 3 services, log rotation `10m × 3`, `stop_grace_period` budgets, trusted-proxy and auth limits. All existing `.env` files from `scripts/init-env.sh` remain compatible (just add `DOCKERHUB_USERNAME`).

### Option A — with repository checkout (easiest, recommended)

Generate `.env` (mode `0600`, random secrets, atomic write, overwrite-protected, validated by `docker compose config`):
```bash
python3 scripts/init-hub-env.py \
  --dockerhub-user <your-dockerhub-username> \
  --version 1.0.0 \
  --music-path /srv/music \
  --port 80 \
  --admin-user admin

docker compose -f docker-compose.hub.yml up -d
# Or when using a specific .env path: add --env-file .env
grep MUSICBOX_ADMIN_PASSWORD .env
```
Use `--version latest` (the default) to track moving `backend-latest` / `web-latest` tags; pin `--version 1.0.0` for reproducible version-pinned deployments.

Or copy `.env.hub.example` to `.env` and fill `DOCKERHUB_USERNAME`, `MUSICBOX_VERSION` and all `CHANGE_ME...` secrets manually (backend rejects `CHANGE_ME` placeholders at startup on purpose).

### Option B — with ONLY `docker-compose.hub.yml` downloaded (clean server without git)

1. Put `docker-compose.hub.yml` into an empty folder (download it from a GitHub Release or directly from the repo URL).
2. Copy the standalone `python3` heredoc block from the top comments of `docker-compose.hub.yml` (or from Section `Docker Hub` of the GitHub Release notes) to generate `.env` with random secrets and `chmod 0600`. Change `DOCKERHUB_USERNAME`, `MUSICBOX_MUSIC_PATH` and `MUSICBOX_WEB_PORT` inside `.env` to your values.
3. Start:
   ```bash
   docker compose -f docker-compose.hub.yml up -d
   ```

### After startup (either option)
1. Check health:
   ```bash
   docker compose -f docker-compose.hub.yml ps
   curl -fsS http://127.0.0.1:<port>/healthz
   curl -fsS http://127.0.0.1:<port>/readyz
   ```
2. Sign in to `http://<server-ip>:<port>/`, go to **Admin -> Library**, add container path `/music`, click **Scan**.
3. Create user accounts, change admin password, then set `MUSICBOX_ADMIN_USERNAME=` and `MUSICBOX_ADMIN_PASSWORD=` both empty in `.env` (`docker compose -f docker-compose.hub.yml up -d backend`).

### Upgrades, backups, smoke tests with `docker-compose.hub.yml`
```bash
# Upgrade images (after running ./scripts/backup.sh first!):
docker compose -f docker-compose.hub.yml pull
docker compose -f docker-compose.hub.yml up -d
# For pinned upgrades: edit MUSICBOX_VERSION=1.0.1 in .env, then pull + up -d.

# Backups and smoke tests using repo scripts with Hub compose file:
COMPOSE="docker compose -f docker-compose.hub.yml" ./scripts/backup.sh
./scripts/smoke-stack.sh --env-file .env --base-url http://127.0.0.1:<port> --require-library
```
Backup/restore details: `docs/deployment/backup-restore.md`. Upgrade details: `docs/deployment/upgrade.md`.

---

## 6. Pre-publication checklist

- [ ] `.env` and all keystores excluded (`git status` clean of secrets; `.gitattributes` committed so line endings stay LF).
- [ ] `VERSION` (`1.0.0`), `clients/flutter/pubspec.yaml` (`1.0.0+1`), `web/package.json` (`1.0.0`) and `CHANGELOG.md` (`## [1.0.0] ...`) match.
- [ ] GitHub secrets set: `DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN` (+ optional `DOCKERHUB_NAMESPACE` variable, optional four `ANDROID_KEYSTORE_*` secrets).
- [ ] Private Vulnerability Reporting enabled under GitHub **Security** settings (`SECURITY.md` points users there).
- [ ] Push to `main` -> `CI` green on native Linux/Windows/macOS runners.
- [ ] First release: push `v1.0.0` tag -> check `Release Clients` and `Docker Hub Images` runs go green:
  - GitHub Release `v1.0.0` contains 10 assets including `SHA256SUMS.txt` and `docker-compose.hub.yml`.
  - Docker Hub `<namespace>/musicbox` repository is Public and shows `backend-1.0.0`, `web-1.0.0`, `backend-latest`, `web-latest` tags with `amd64` + `arm64` architectures.
  - Install test on a clean Linux host from ONLY `docker-compose.hub.yml` + `.env`: `docker compose -f docker-compose.hub.yml up -d` pulls from Docker Hub, all containers become healthy, login + library scan + playback work.
  - Install test of published Windows zip on a Windows 10/11 PC, Linux `.deb` (`sudo apt install ./musicbox_1.0.0_amd64.deb`) and `.tar.gz` on Ubuntu/Debian, and signed Android APK on an Android phone (only if Android signing secrets were configured).
