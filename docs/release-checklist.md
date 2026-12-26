# MusicBox v1.0.0 — Release Checklist & Verification Report

Date of verification on this environment: **2026-12-26**. Version file: `VERSION` = `1.0.0`.

This document records what was **actually built and executed**, the exact numbers obtained, and what still requires native OS runners or a Git repository outside this Linux workspace. Nothing below is marked done on assumption.

## 1. Scope & honest platform boundaries

| Item | Status in this workspace | Evidence / explanation |
|---|---|---|
| Git tag `v1.0.0` | **Not created yet** (commands below) | At the initial release verification this workspace had no `.git`. For GitHub publication a local `.git` (branch `main`, **zero commits/tags/remotes**) is now initialized so you can review `git status` before the first commit. Tag commands are in Section 8. |
| Backend Go (Linux x86_64, static) | **Built & tested locally** | `go build ./...`, `go vet ./...`, `gofmt` clean, `go test -race` with PostgreSQL 16 |
| Web SPA bundle (`web/dist`) | **Built & tested locally** | `npm run typecheck`, `npm run test` (Vitest), `npm run build`, Playwright E2E |
| Docker images `musicbox/backend:1.0.0`, `musicbox/web:1.0.0` | **Built & verified locally** | Built from `deploy/docker/Dockerfile.backend` and `deploy/docker/Dockerfile.web` via rootless Podman socket + Docker Compose |
| Flutter Android debug + release APKs | **Built & verified locally** | Debug APK installed on Android 14 KVM emulator; release per-ABI APKs (`armeabi-v7a`, `arm64-v8a`, `x86_64`) built with final client code |
| Flutter Linux release bundle | **Built & tested locally** | `flutter build linux --release` -> `build/linux/x64/release/bundle/musicbox`; real libmpv decode smoke |
| Flutter Windows release `.exe` bundle | **Config done; binary NOT built on Linux** | Flutter requires Windows + Visual Studio 2022/MSVC; cannot cross-compile Windows desktop from Linux. CI job on `windows-latest` (`flutter build windows --release`) is configured in `.github/workflows/ci.yml`. **Must run on `windows-latest` CI before shipping Windows binary.** |
| Flutter iOS `.app` / archive | **Config done; binary NOT built on Linux** | Apple/Flutter requires macOS + Xcode (and CocoaPods for plugins); impossible on Linux. CI job on `macos-latest` (`flutter build ios --release --no-codesign`) is configured. **Must run on macOS CI and be tested on a physical iPhone before claiming iOS release readiness.** |
| Physical phone tests (real iPhone / physical Android handset) | **Emulator verified; physical iOS not possible here** | Android verified on Google APIs x86_64 API 34 KVM emulator. Physical handset checks (real Bluetooth headset buttons, OEM battery-killer behavior, acoustic output) remain for release engineer devices. |

## 2. Automated test & static verification gates (final run)

### Backend (Go)

Environment: Go `1.27.5 linux/amd64` (`go.mod` `go 1.24.0`), PostgreSQL `16-alpine` in container `musicbox-flutter-pg` on dedicated disposable DB `musicbox_backend_test`.

| Gate | Command | Result |
|---|---|---|
| Formatting | `gofmt -l .` | Empty (0 unformatted files) |
| Static analysis | `go vet ./...` | Pass (0 findings) |
| Full unit + HTTP DB integration + load + binary tests with race detector | `MUSICBOX_TEST_DATABASE_URL=...musicbox_backend_test go test -count=1 -race -v -coverpkg=./internal/... -coverprofile=coverage.out ./...` | **97 top-level PASS, 0 FAIL, 2 SKIP**; all package suites `ok`; 0 data races |
| Skipped tests explanation | — | Only `TestScalePerf100k` and `TestScaleSearchStepsDiag`, which require explicit `MUSICBOX_SCALE_TEST=1` opt-in (both were **executed separately and passed** — see `docs/performance.md`) |
| Cross-package statement coverage (`./internal/...`) | `go tool cover -func` | **79.6%** (`4056/5095` statements): `auth` 80.5%, `catalog` 81.1%, `config` 90.6%, `content` 79.4%, `db` 72.5%, `httpapi` 77.2%, `library` 78.4%, `metadata` 65.9%, `observability` 64.7%, `streaming` 85.9%, `user` 82.2%, `ws` 93.4% |
| OpenAPI 3.1 structure, `$refs` and strict router parity | `python3 scripts/verify-openapi.py --include-infra --strict-param-names --strict-security` | **PASS**: 58 paths, 75 operations, 75/75 router routes matched, exact parameter names, security schemes verified, 0 warnings (run standalone — the checker creates/removes a temporary `_test.go` under `backend/internal/httpapi`, so never run it concurrently with `go test`) |
| Shell scripts syntax | `bash -n scripts/*.sh` | All pass (`init-env.sh`, `backup.sh`, `restore.sh`, `smoke-stack.sh`) |
| Module metadata | `GOPROXY=off go mod tidy` + `go vet ./...` | `gorilla/websocket` normalized to direct dependency; no version changes; vet still clean |

### Web client (React 18 + TypeScript + Vite)

Environment: Node `22.24.0`, npm `10.9.9` (any standard Node 22 + npm 10 installation works).

| Gate | Command | Result |
|---|---|---|
| Typecheck | `npm run typecheck` (`tsc --noEmit`) | Pass (0 errors) |
| Unit/component tests | `npm run test` (`vitest run`) | **13 files passed, 103 tests passed** (verified final run after player fixes — includes 2 new regression tests for `loadNonce` same-track replay in `PlayerContext.test.tsx` and 2 for stale seek listener cleanup in `audioEngine.test.ts`) |
| Production build | `npm run build` | Pass (`dist/assets/index-UexSMQNV.js` ~309.6 kB, ~90.8 kB gzip; also baked into rebuilt `musicbox/web:1.0.0` container image and verified served by Nginx) |
| Browser E2E | `npm run test:e2e` (`web/scripts/e2e-smoke.mjs`, Playwright Chromium, self-seeded ffmpeg fixtures with **default** `os.tmpdir()` paths and auto-detected Playwright/Chrome) | **16/16 steps passed** in two consecutive final runs on the final web code (**41.32 s** and **42.33 s**, step 6 down from 8.8 s timeout to ~1.75 s) against fresh host backend on a disposable PostgreSQL DB |
| Containerized cross-stack verification | **`scripts/cross-stack-verify.cjs` (in repo, also runnable via `make cross-stack`)** through `musicboxrel` Nginx on rebuilt `musicbox/web:1.0.0` (serving exact final bundle hash) | **8/8 groups PASS** (37.26 s on final rebuilt image; also passed 8/8 without `MUSIC_HOST_DIR` using pure HTTP byte-slice comparison): byte-identical Range checks, HEAD, transcoding, `/api/` traversal rejected `400`, fuzzing without 5xx, cross-user privacy isolation, raw-socket WS Origin checks & targeted event privacy, real browser playback/seek/CSP, 0 external requests offline-LAN, 390 px mobile without horizontal overflow, and non-vacuous Nginx log check (500 lines read, 0 `token=`) |

### Flutter client (`clients/flutter`)

Toolchain: Flutter `3.50.4` / Dart `3.14.4`, JDK 21, Android SDK 36 (NDK `28.2.13676358`), clang 18.1.8, CMake/Ninja, real libmpv.

| Gate | Result |
|---|---|
| `flutter analyze` | **No issues found!** (0 errors, 0 warnings, 0 infos) |
| `flutter test` (default suite) | **72 passed, 0 failed, 2 skipped** (includes 5 new `token_storage_test.dart` tests for the Linux keyring D-Bus safety guard; the 2 skips are opt-in `media_kit_real_audio_smoke_test.dart` and live `integration_api_test.dart`) |
| Real libmpv audio smoke (`MUSICBOX_MPV_SMOKE=1`) | **PASS** — self-generates a 45 s PCM WAV in system temp (no hardcoded path dependency), decodes via libmpv at zero volume, verifies position advancement, seeks to 20 s (`±3 s`), pauses |
| Live API integration (`test/integration_api_test.dart` with `MUSICBOX_SMOKE_BASE=http://127.0.0.1:18089`) | **PASS** against containerized Nginx stack `musicboxrel` (auth, refresh-on-401, exact 206 byte counts, Bearer & HMAC streams, transcode, stream-token revocation on logout, playlists/M3U, favorites, settings merge & restore, LRC lyrics, real WebSocket events) |
| Linux release build | **PASS** — `flutter build linux --release` -> `build/linux/x64/release/bundle/musicbox` (built with final client code at 22:09) |
| Android release APK build | **PASS** — `flutter build apk --release --split-per-abi` built 3 unsigned release APKs (`armeabi-v7a` 18.3 MB, `arm64-v8a` 20.5 MB, `x86_64` 21.9 MB) |

## 3. On-device Android KVM emulator verification (Android 14, API 34, x86_64, KVM)

Stack under test: production container stack `musicboxrel` behind Nginx at `http://127.0.0.1:18089` (containers rebuilt with final backend code; music root `/music` read-only with 5 MP3 tracks of ~25 s duration). Emulator reached host Nginx via `adb reverse tcp:18089 tcp:18089` -> `http://127.0.0.1:18089` inside app (`10.0.2.2` NAT also available on standard emulators).

### 3.1 Full UI smoke (`integration_test/smoke_test.dart`)

Command:
```bash
flutter test integration_test/smoke_test.dart -d emulator-5554 \
  --dart-define="MUSICBOX_SMOKE_REQUIRE_LIVE=true" \
  --dart-define="MUSICBOX_SMOKE_BASE=http://127.0.0.1:18089" \
  --dart-define="MUSICBOX_SMOKE_USER=..." \
  --dart-define="MUSICBOX_SMOKE_PASSWORD=..."
```
- **Result:** `All tests passed!` (final run on final client code: login at `19:11:19.904Z`, logout at `19:11:40.395Z` in server JSON logs — same session ID, 20.5 s live session).
- **What it proved (assertions on real Riverpod state + UI):**
  - Cold start -> Sign in screen -> real login against server (verified in container backend `user logged in` audit log).
  - Library/catalog tracks loaded from server; track selected and playback started.
  - `player.current != null` and `player.playing == true`, and ExoPlayer position **advanced over 3 seconds of real time** (`posAfter > posBefore`).
  - Shuffle toggle changed real `player.shuffleEnabled` and restored; Now Playing opened; Lyrics and EQ tabs rendered.
  - Settings scroll to `Sign out` -> tapped -> `Sign in` screen, `authProvider.status == AuthStatus.unauthenticated`, `player.playing == false`, `player.current == null`, server `user logged out` logged for that session.

### 3.2 Background playback, FGS, OS media buttons & UI recovery (`integration_test/playback_runtime_test.dart`)

Method: test writes handshake markers to an app-cache file (polled by host via `adb exec-out run-as`); host presses real Android `KEYCODE_HOME`, samples `dumpsys` every ~0.4 s, sends real OS media key events (`KEYCODE_MEDIA_PAUSE`, `KEYCODE_MEDIA_PLAY`), and relaunches MainActivity with `FLAG_ACTIVITY_REORDER_TO_FRONT`.

Verified results:
- **Foreground progress:** position advanced **3007 ms** over 3 s foreground window.
- **Confirmed background window (8 s):**
  - Host confirmed `topResumedActivity` became `com.google.android.apps.nexuslauncher/.NexusLauncherActivity` after HOME.
  - **All 21 host `dumpsys` samples** during the 8 s window had `topResumedActivity` = launcher (0 samples with MusicBox on screen).
  - **All 21/21 samples** showed `com.ryanheise.audioservice.AudioService` with **`isForeground=true foregroundId=1124 types=00000002`** (`mediaPlayback` foreground service type).
  - **21/21 samples** had a posted `NotificationRecord` for package `com.musicbox.musicbox` (channel `com.musicbox.channel.audio`, `category=transport`, 3 action buttons).
  - System `MediaSession` reported `state=PLAYING(3)`, `speed=1.0` with track metadata (`Starlight`/`Nightfall`, artist/album present).
  - In-process `player.position` advanced by **8015 ms** across the 8.0 s window (`playing=true` in all 17 internal samples).
- **OS media buttons while app still backgrounded (`topResumed` = launcher):**
  - `KEYCODE_MEDIA_PAUSE` paused playback: `player.playing == false`, position stayed at **14,775 ms** (was 14,438 ms before pause delivery — **not reset to 0**). `dumpsys media_session` showed `state=PlaybackState {state=PAUSED(2), position=14775, ...}`.
  - `KEYCODE_MEDIA_PLAY` resumed playback: `player.playing == true`, position continued from **14,775 ms** to **17,174 ms**, on the **same track** (`Nightfall`). `dumpsys media_session` showed `state=PLAYING(3), position=14775`.
- **Return to foreground:** `MainActivity` back as `topResumedActivity`, Now Playing screen rendered, `player.playing == true`. Screenshot (`android-background-resumed-playing.png`) visually inspected: Now Playing shows track/artist/album, pause button, repeat-one highlighted, queue, `Original` quality label.
- **Logout:** stopped playback and returned to Sign in cleanly.

### 3.3 Real bugs found by these checks and fixed

1. **False-positive test configuration (`String.fromEnvironment` macro semantics):** passing a variable key to `String.fromEnvironment(key)` always returns the default value (`""`), so an earlier run skipped to a trivial launch-only pass without touching the server (caught by cross-checking container login logs — there were no logins!). Fixed `smoke_test.dart` and `playback_runtime_test.dart` to use **literal** `const String.fromEnvironment('KEY')` keys and added `MUSICBOX_SMOKE_REQUIRE_LIVE=true` which **fails explicitly** if live base URL is empty. Live test runs now verify server-side login/logout audit events.
2. **`JustAudioBackend` dispose vs `stop()` race:** `AudioPlayer.dispose()` racing `AudioPlayer.stop()`'s internal `setPlatform()` (`if (_disposed) return _platform;` inside `just_audio`) caused `ArgumentError: Cannot complete a future with itself` during teardown (also reproducible on real provider/server teardown). Fixed `JustAudioBackend.dispose()` to track in-flight native player futures, drain them (bounded 3 s cap) before calling `AudioPlayer.dispose()`, and swallow expected interruption/teardown errors. Covered by `test/just_audio_backend_test.dart`.
3. **`PlayerController` pause-during-load position clobber (real playback race):** when a track load/transition (`_performLoad`) was still awaiting `setSource()`/`backend.play()` (multi-second on slow prepare or queued transitions) and `pause()` (user button or lockscreen media pause) arrived, `pause()` did not cancel the load token. When `_performLoad` resumed, `_isCurrentRequest` still matched and it overwrote `_position` with `startAt` (`0`) and flipped `_playing` temporarily, producing a `pos=0` jump during pause (proven with ms-precision assignment logging on device: `prev=7358 now=0` from the post-`play()` line). Fixed with per-load cancellation tokens (`_LoadToken`): `pause()` marks the active load token cancelled immediately and updates UI state synchronously; `_performLoad` checks the token after every `await` and never overwrites `_position`/`_playing` of a cancelled load; `play()` while a load is still in flight queues a serialized resume preserving current position. Covered by 3 deterministic unit tests in `player_controller_test.dart` plus the live Android media-button test above.
4. **Flutter test discovery/setup bugs fixed:** isolated `secureStore` between widget tests, image server bound once, robust lazy-`ListView` scrolling (retaining `ScrollableState` before scrolling so off-screen anchor widgets cannot trigger `.first` `Bad state: No element`), and exact `TextField` label finders.
5. **Web `LyricsView.tsx`:** fixed save-status effect that cleared `'Lyrics saved'` immediately due to `lyrics.content` dependency change; added `LyricsView.test.tsx`.
6. **Web `PlayerContext.tsx` same-track replay (`loadNonce`):** load effect depended only on `currentTrack?.id` and `quality`, while `goto()` reset `loadedKeyRef` (a non-reactive ref). Clicking Play on an **already-current track** (or advancing a 1-track queue to itself, or removing current row in favor of a duplicate track ID) only set UI `playing = true` (`Pause` button shown) **without reloading or unpausing `<audio>`**. Caught by running E2E on default paths (position froze at `1 s` for 8 s while `playingNow` was true). Fixed with reactive `loadNonce` state bumped in `goto` and current-row queue replacement + included in load effect dependencies (also cleans stale `loadedmetadata` callbacks via effect cleanup). Covered by 2 regression tests in `PlayerContext.test.tsx`.
7. **Web `AudioEngine.seekElement` stale `loadedmetadata` listener:** seeking an already-loaded track (`readyState >= 1`) still attached a future `loadedmetadata` listener that never fired for that seek — instead it fired on the **next track's** metadata load and seeked the new track to the **old seek target** (e.g. new song jumps straight to 62 s). Fixed by only attaching the fallback listener while `readyState < 1` and clearing pending seek listeners on `load()` and deck retirement. Covered by 2 tests in `audioEngine.test.ts`.
8. **E2E & cross-stack tooling reproducibility/hardening:** `web/scripts/e2e-smoke.mjs` defaults moved off hardcoded agent `/tmp` paths to `os.tmpdir()`, Playwright/Chrome auto-detection added (no hardcoded executable paths required), `startProxyServer` now aborts upstream requests on client disconnect (no leaked stream slots on seeks), and secret-leak assertion checks real configured secrets (min length 12 so common words like `musicbox` don't match `db_name`). `scripts/cross-stack-verify.cjs` added to repo with non-vacuous Range comparison (works even without `MUSIC_HOST_DIR`) and non-vacuous Nginx log redaction check.

## 4. Clean Linux install from scratch (brand-new volumes) — verified

Project `musicboxfresh` (web bound to `127.0.0.1:18091`, music mounted from host MP3 fixture folder) with `.env` generated by `./scripts/init-env.sh` (mode `0600`), using `docker compose up -d --no-build` with prebuilt `musicbox/backend:1.0.0` and `musicbox/web:1.0.0` images (no host Go/Node needed):

1. Confirmed no pre-existing `musicboxfresh_*` volumes.
2. All 3 containers became `healthy` (checked via container health status, not just running state).
3. `PortBindings` confirmed: `postgres` `{}`, `backend` `{}` (zero host-published ports), `web` only `{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"18091"}]}`.
4. Bootstrap admin `freshadmin` logged in on empty DB -> `role == "admin"`.
5. Added root `path=/music`, triggered `POST /api/v1/admin/library/scan` -> `status: "completed"`, scanned **5 tracks**.
6. `./scripts/smoke-stack.sh --base-url http://127.0.0.1:18091 --env-file ... --require-library` -> **`ALL CHECKS PASSED`**.
7. `backup.sh` produced `.sql.gz` + `.meta` + `.sha256` in a `0700` directory; **all three files mode `0600`**, gzip + SHA-256 verified.
8. Torn down with `docker compose -p musicboxfresh down -v`: verified **zero** remaining `musicboxfresh` containers and named volumes, and existing `musicboxrel` stack remained `ready` afterwards.

Earlier backup/restore matrix on a dedicated test stack passed **23/23 checks**, covering permissions, atomic writes, non-execution of hostile `.env` values, round-trip restore data fidelity, automatic rollback on corrupt SQL, and automatic rollback when post-restore readiness check fails.

## 5. Scale, load & security gates (summary)

Full methodology and all numbers in `docs/performance.md`:

- **100k-track synthetic catalog** (100,000 tracks, 10,000 albums, 2,000 artists, deliberate timestamp ties and duplicate titles): full keyset traversal across `added`/`title`/`year` returned exactly 100,000 unique tracks (0 duplicates, 0 omissions); 10,000 albums and 2,000 artists exact. Page `limit=50` p50 ~2.6 ms, p95 ~3.2–4.4 ms. Normal search p50 ~10–20 ms (end-to-end 3-category `Search`).
- **Real-file scan (2,000 WAV files with real `ffprobe` extraction):** cold scan 64.6 tracks/s (30.95 s, 0 errors); unchanged incremental scan 56.5 ms; 5% partial touch re-extracted only 100 files.
- **Load & race tests (`-race`, real PostgreSQL):** 20 concurrent users / 200 workflow steps isolation; 50 concurrent playlist `AddTrack` (all 204, no PK conflicts); 32 concurrent byte-exact Range reads; single-flight transcode with concurrency semaphore; stream cap burst (`MaxConcurrentStreams=3` + 16 burst -> clean `503` and recovery); concurrent refresh CAS (at most one `200`); WS 50 concurrent handshakes at `MaxClients=5` -> exactly 5 × `101` and 45 × `503` (0 slot overshoot).

## 6. Native-runner CI gates & release packaging (run before shipping platform binaries)

Workflows configured in `.github/workflows/` (full guide: [`github-release-and-hub.md`](github-release-and-hub.md)):
- **`ci.yml`** — full quality gates on every PR/push (jobs below).
- **`release-clients.yml`** — builds and packages ready release clients for Android (universal/per-ABI APKs + AAB), Windows (`.zip` verified structure + libmpv DLL) and Linux (`.tar.gz` + `.deb`), publishes GitHub Release with `SHA256SUMS.txt` on `v*` tags. Linux `.tar.gz` and `.deb` packaging scripts were **executed and verified here** on disposable `ubuntu:24.04` containers: `apt-get install` of `.deb` resolved dependencies (`libgtk-3-0`, `libsecret-1-0`, `libegl1`, `libgles2`, `libmpv2`) and installed cleanly; both installed and unpacked binaries launched and ran under Xvfb for the full 5–6 s timeout (without D-Bus and inside `dbus-run-session` without a keyring daemon — previously crashing from `libGLESv2` and libsecret `std::terminate`, both fixed and covered above). Dockerfiles were also rebuilt with classic Podman builder and `TARGETARCH=arm64` cross-compile verified to produce a real ARM aarch64 ELF binary.
- **`docker-hub.yml`** — builds and pushes multi-arch `linux/amd64,linux/arm64` images to one Docker Hub repo with `backend-*`/`web-*` tags (requires GitHub secrets `DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN`). Requires GitHub/Docker Hub accounts to execute; YAML, shell steps, Compose config and Dockerfile builds/cross-compilation verified locally.

Jobs in `ci.yml`:
- Backend: `go vet`, PostgreSQL 16 service-backed `go test -race`, OpenAPI parity with strict flags.
- Web: `npm ci`, typecheck, Vitest, production build.
- Flutter common: `flutter analyze`, `flutter test`.
- Android: `flutter build apk --release --split-per-abi` (unsigned unless `key.properties` provided — CI verifies unsigned build succeeds cleanly without debug-key signing).
- Linux: `flutter build linux --release` on Ubuntu runner with required GTK/clang/ninja/libsecret packages.
- **Windows (`windows-latest`):** `flutter build windows --release` — **run this in CI and download the Release artifact; test launch + playback on a Windows 10/11 machine.**
- **macOS (`macos-latest`):** `flutter build ios --release --no-codesign` (plus iOS simulator smoke if desired) — **run this in CI and open the Xcode project / `xcarchive` to validate signing with your Apple Developer Team.**
- Stack E2E job on Docker Engine: build Compose images, seed library, run `smoke-stack.sh`, backup & restore round-trip.

## 7. Android release signing (for Play Store / distribution)

Code: `clients/flutter/android/app/build.gradle.kts`.

- **Default (no `key.properties`):** `release` builds are **UNSIGNED** (never silently signed with a debug key). Unsigned APKs cannot be installed directly on Android without signing — install debug builds for testing or sign the release APK.
- **To produce signed release APKs locally:**
  1. Generate an upload keystore (keep private, back it up):
     ```bash
     keytool -genkeypair -v -keystore /secure/path/upload-keystore.jks -keyalg RSA -keysize 2048 -validity 10000 -alias upload
     ```
  2. Create `clients/flutter/android/key.properties` (already in `.gitignore` — never commit it):
     ```properties
     storeFile=/secure/path/upload-keystore.jks
     storePassword=<store-password>
     keyAlias=upload
     keyPassword=<key-password>
     ```
  3. Build: `cd clients/flutter && flutter build apk --release --split-per-abi` (or `flutter build appbundle --release` for Play Store AAB).
  4. Verify signature: `apksigner verify --print-certs build/app/outputs/flutter-apk/app-arm64-v8a-release.apk` (in `$ANDROID_HOME/build-tools/<version>/`).
  5. Keep `key.properties` out of shared shells/CI logs (use CI secret files or GitHub Actions secrets + temporary file step).

## 8. Git tag `v1.0.0` (run inside a Git repository)

No commit or tag was created here. A local `.git` repository on branch `main` is initialized (with no commits yet); once you commit the initial tree (see `docs/github-release-and-hub.md` Section 2) or place this tree in a Git clone:

```bash
# Inspect state first — do not commit local secrets, build artifacts or keystores.
git status
# Confirm ignore rules exclude .env, android/key.properties, *.jks, build/ and web/node_modules:
git check-ignore -v .env clients/flutter/android/key.properties web/dist

git add .
git commit -m "Release MusicBox v1.0.0"        # or include in your release PR merge
git tag -a v1.0.0 -m "MusicBox v1.0.0"
# Push only after CI passes on the exact tagged commit:
# git push origin <branch>
# git push origin v1.0.0
```

Verify CI on the tagged commit (`windows-latest` and `macos-latest` jobs green) **before** publishing GitHub Release assets.

## 9. Final pre-publish manual checklist (release engineer)

- [ ] All local gates in Section 2 re-run clean on the release commit (with `MUSICBOX_TEST_DATABASE_URL` pointing to a **dedicated disposable DB** — never production DB).
- [ ] `windows-latest` and `macos-latest` CI jobs green; Windows bundle and iOS build artifacts downloaded and smoke-launched on their native OSes.
- [ ] Android release AAB/APK signed with upload keystore (`apksigner verify` passes, keystore backed up offline, passwords not in VCS).
- [ ] Physical Android handset and physical iPhone tested: login over LAN HTTPS/HTTP, playback/seek, lockscreen & headset buttons, Home background playback for >=5 minutes (not just 8 s), EQ capability UI matches hardware, logout revokes stream token and WS.
- [ ] Fresh-server install from `git clone` tested with only Docker installed: `init-env.sh` -> `docker compose up -d --build` -> `/music` root + scan -> `smoke-stack.sh --require-library` -> `backup.sh` -> test `restore.sh` onto a staging copy.
- [ ] Off-site backup copy of `.env`/secrets and database dump verified; restore drill completed (not just backup creation).
- [ ] `CHANGELOG.md` and docs match final behavior; no leftover `TODO`/`PLACEHOLDER` secrets; no `token=` in reverse-proxy access logs.
