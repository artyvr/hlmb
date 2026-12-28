# MusicBox Flutter Client (v1.0.0)

Cross-platform Flutter client for MusicBox (`/api/v1` REST + WebSocket): Android, iOS, Windows and Linux (plus capability-aware web build support). Uses the official Flutter Material library package (`material_ui`, decoupled from the Flutter SDK in Flutter 3.50).

## Интерфейс, русская локализация и темы Catppuccin

- **Русский язык интерфейса везде (Android / iOS / Linux / Windows):** все экраны, вкладки, кнопки, поля форм, подсказки (`tooltip`), диалоги, SnackBar и пустые состояния переведены на русский; `MaterialApp` задан с `locale: ru_RU`, `localizationsDelegates: GlobalMaterialLocalizations.delegates` (системные подписи Material, например кнопка «Назад», тоже по-русски). В `lib/core/i18n.dart` находятся склонения (`pluralRu`, `tracksCount`, `albumsCount`, `artistsCount` с обработкой 11–14 и разрядами тысяч через NBSP), русские даты и относительное время (`relativeTimeRu`, `formatDateTimeRu`), подписи ролей, качества, повтора и пресетов EQ (ключи пресетов `Flat`, `Bass Boost` и т.д. на сервере остаются английскими — переводится только отображение через `presetLabel`, поэтому EQ общий с вебом).
- **Русские ошибки API:** `localizeApiMessage` (аналог вебового `apiErrors.ts`) переводит коды ошибок сервера, Nginx HTML 413/502/503/504, таймауты, сетевые ошибки и `Retry-After` на русский без сырого английского. `ApiError.toString()` и `userErrorText(e)` возвращают чистое русское сообщение без префикса `ApiError(...)`; при смене пароля неверный текущий пароль отображается как «Неверный текущий пароль», а успешная смена показывает зелёный баннер-подсказку на экране входа (`AuthController.notice`).
- **Палитры Catppuccin (4 вкуса):** `mocha` (тёмная по умолчанию), `macchiato`, `frappe` и `latte` (светлая) с точными официальными hex-цветами (`lib/ui/catppuccin_palette.dart`, `lib/ui/theme.dart`), карточками выбора и превью-палитрами в «Настройки → Оформление → Тема Catppuccin». Тема синхронизируется через настройки аккаунта `settings.theme` тем же механизмом, что и на вебе (двусторонне: смена на вебе меняет тему в приложении через WS, и наоборот; старые значения `dark`/`light` нормализуются в `mocha`/`latte`). Быстрый переключатель светлой/тёмной темы есть и на экране входа.
- **Современные иконки и иконка приложения:** векторный логотип `MusicBoxLogo` (`CustomPainter`, совпадает с SVG `LogoMark`/favicon веба — градиент mauve→blue с полосами эквалайзера) и единый набор скруглённых Material-иконок (`Icons.*_rounded`) вместо эмодзи/символов. Иконка приложения обновлена на всех целевых платформах: Android — adaptive icon (`mipmap-anydpi-v26`) + PNG для старых API, стартовый экран `#1e1e2e` без белой вспышки; Windows — мультиразмерный 32-битный `windows/runner/resources/app_icon.ico` (16–256 px с альфой); Linux — иконка окна из бандла `assets/icon/app_icon.png` в `my_application.cc`, фон окна `#1e1e2e` и иконка `hicolor` в `.deb` через `scripts/package-linux-release.sh`.
- **Защита от переполнения текста:** компактный `TrackTile` с кнопками 36 px, многоточием и `Tooltip` полного текста, фиксированной колонкой длительности; кнопки действий в детальных экранах в `Wrap` (не выходят за ширину на 360 px); прокручиваемые вкладки/сегменты поиска; диалоги со скроллом. Проверено виджет-тестами на ширине 360 px и 320 px со строками по 200+ символов без пробелов.
- **Улучшения функционала (паритет с вебом):** живой поиск с debounce 300 мс и кнопкой очистки, модальное окно «Добавить в плейлист» с количеством треков и созданием плейлиста на месте, создание плейлиста с описанием и признаком «Публичный», редактор LRC-текста песни («Изменить» → «Сохранить текст», дружелюбное пустое состояние при 404 — «текста пока нет», а не ошибка), подтверждение очистки истории с русским относительным временем, кнопки удаления/изменения плейлиста только для владельца.

### Важные нативные исправления Linux
- **Защита от SIGSEGV libmpv/LuaJIT (`linux/runner/CMakeLists.txt`):** `libflutter_linux_gtk.so` экспортирует свой встроенный LLVM `_Unwind_RaiseException`, и при стандартном порядке `DT_NEEDED` он перехватывает вызовы `libluajit` (встроенные Lua-скрипты `libmpv` штатно бросают и перехватывают ошибки через `lua_pcall`/`_Unwind_RaiseException@GCC_3.0` из системного `libgcc_s.so.1`), что приводило к SIGSEGV в фоновом потоке mpv. В CMake runner системный `gcc_s` линкуется с `-Wl,--no-as-needed` **перед** `flutter`, поэтому в `DT_NEEDED` `libgcc_s.so.1` стоит первым и динамический загрузчик разрешает `_Unwind_RaiseException` из системного `libgcc_s` (проверено через `LD_DEBUG=bindings`). Решает проблему без изменения пакета `media_kit` и без обёрток запуска. На Windows используется SEH, а не ELF-символы, поэтому этой проблемы там нет.
- **Сборка как clang, так и GCC:** clang-специфичные флаги `-Wno-deprecated-literal-operator` в `linux/CMakeLists.txt` обёрнуты в проверку `CMAKE_CXX_COMPILER_ID MATCHES "Clang"`, поэтому сборка проходит и на системах с новыми заголовками libstdc++ через GCC.
- **`--dart-define=MUSICBOX_API_BASE` теперь работает в release AOT:** в `lib/config.dart` вызовы `String.fromEnvironment` записаны как `const String.fromEnvironment(...)` (без `const` в неконстантном конструкторе `AppConfig` значение вычислялось в рантайме AOT и всегда возвращало `defaultValue`).

## Architecture & audio engines

`just_audio` and `audio_service` publish native plugins for **Android, iOS, macOS and Web only** — they have **no native Linux or Windows plugin**. The client therefore selects the audio engine per platform (`AudioBackend` abstraction in `lib/core/audio/`):

- **Android & iOS:** `JustAudioBackend` (`just_audio` ExoPlayer/AVPlayer) + `audio_service` for OS background audio, notification/lockscreen controls and audio focus.
- **Linux & Windows:** `MediaKitAudioBackend` (`media_kit` / libmpv). Native library bundles are OS-scoped: `media_kit_libs_linux` and `media_kit_libs_windows_audio` (desktop-only native libs are not pulled into Android/iOS builds). `MediaKit.ensureInitialized()` is initialized lazily on desktop only, so Android/iOS builds never touch desktop mpv native libs.
- **Desktop media controls:**
  - **Linux:** MPRIS over session D-Bus (`lib/core/media_controls/mpris_service.dart`, pure-Dart `dbus` client) — exposes `org.mpris.MediaPlayer2` and `org.mpris.MediaPlayer2.Player` so desktop media key/MPRIS applets work (`PlayerController.mediaControlsActive` tracks activation).
  - **Windows:** SMTC integration is **not wired** -> `lockScreenControls: false` (in-app playback via media_kit works; no fake media-control claim).
- **Android native 10-band EQ:** `android.media.audiofx.Equalizer` via method channel `musicbox/equalizer` (`MainActivity.kt`) attached to the real `just_audio` `androidAudioSessionId` (**never** session `0` / global mix). `MainActivity` returns whether an Equalizer effect actually attached; `EqController.nativeActive` / `effectiveEnabled` report real DSP availability, so devices whose HAL lacks an Equalizer effect disable the EQ switch honestly instead of pretending DSP is applied.
- **State & playback (`PlayerController`):** narrow `AudioBackend` interface (testable with an in-memory fake in unit/widget tests), app-level shuffle permutation over the real queue (disabling shuffle restores deterministic order; repeat `off`/`all`/`one`; queue advance deduplicated so track end advances exactly once), one-time MP3 transcode fallback when original format fails, stream-token cache pruned before expiry and cleared on session end, play history recorded per activation, position/duration streams.
- **Auth & session lifecycle (`ApiClient`, `AuthController`):**
  - Single-flight refresh on `401` (concurrent callers share one `/auth/refresh`); M3U raw body preserved on retry.
  - Stored tokens cleared **only** on explicit logout/server switch, definitive refresh `401`/`403`, or invalid token with no refresh token — transient refresh errors (network, timeout, `429`, `5xx`) and wrong-current-password `401` on `/auth/change-password` **keep** tokens.
  - Failed `/auth/login` or `/auth/register` never wipes existing stored tokens.
  - `onSessionEnded` stream synchronizes **all** controllers: `PlayerController` stops audio and clears queue/cache, `LibraryController` disconnects WebSocket and clears private data, and `AuthController` switches UI to `LoginScreen` (covers session revocation by an admin, password change from another device, and refresh rejection).
  - Server-side `POST /auth/change-password` revokes all sessions; after a successful password change in Settings the client drops its local session via `completePasswordChange()` and lands on `LoginScreen` with a sign-in notice.
- **Server URL:** configurable on Login and Settings screens (`MUSICBOX_API_BASE` via `const String.fromEnvironment` + `--dart-define` for initial default), persisted in `shared_preferences`. Switching server stops playback/WS and clears old tokens. Use the Nginx web origin on your LAN (e.g. `http://192.168.1.10:8080` or `https://music.example.lan`) — no `/api/v1` suffix needed; client appends it.
- **Token storage:** `flutter_secure_storage` (Android EncryptedSharedPreferences, iOS Keychain, Windows Credential Manager/DPAPI; Linux libsecret Secret Service) with an **in-memory fallback for the current app run** when a keyring is unavailable (never written to plaintext files). **Linux native-crash guard:** `flutter_secure_storage_linux` (`libsecret`) can throw C++ `const char*` in `SecretStorage::warmupKeyring()` that aborts the whole process via `std::terminate` across Flutter GTK frames before Dart `try/catch` runs. So on Linux `TokenStorage` first runs a non-interactive pure-Dart D-Bus probe (`token_storage_linux_probe_io.dart` via conditional `dart.library.io` import, `dbus` package): checks `DBUS_SESSION_BUS_ADDRESS` is set, `org.freedesktop.secrets` has an owner, and `ReadAlias('default')` collection `Locked` property is `false` (bounded timeout, closes `DBusClient`, never prompts). If unavailable, or after any plugin exception, native plugin is not called again and tokens stay in memory for that run. Covered by 5 unit tests in `test/token_storage_test.dart`.
- **Settings sync:** player volume/quality, Catppuccin theme (`theme` = `mocha`/`macchiato`/`frappe`/`latte`, shared with web) and EQ preferences hydrate once from `/users/me` `settings` before outbound pushes are enabled (never clobber server settings with local defaults), push debounced, and apply live WS `user.settings.updated` events without echo loops. Logout stops playback and disconnects WS.
- **WebSocket:** `LibraryController.connectWs()` awaits the real handshake (`channel.ready`) before setting `wsConnected = true`, is idempotent/in-flight-shared, ignores callbacks from stale socket generations (double `connectWs` race fixed), reconnects with backoff on drops and cancels timers on disconnect/dispose/logout.

## Truthful per-platform capability matrix

| Feature | Android | iOS | Linux | Windows | Web (support build) |
|---|---|---|---|---|---|
| Audio engine | `just_audio` | `just_audio` | `media_kit` (libmpv) | `media_kit` (libmpv) | `just_audio_web` |
| Streaming + seek (`Range`) | yes | yes | yes | yes | yes |
| Original-first + MP3 transcode fallback | yes | yes | yes | yes | yes |
| Background playback definition | OS-managed `audio_service` | OS-managed `audio_service` (`UIBackgroundModes: audio`) | Plays while window unfocused/minimized; stops if app exits | Plays while window unfocused/minimized; stops if app exits | browser tab lifecycle |
| Lockscreen / media controls | yes (`audio_service` notification + lockscreen) | yes (`audio_service`) | yes if MPRIS session D-Bus activates (`mediaControlsActive`) | **not wired (`false`)** | browser MediaSession |
| 10-band EQ | Android native Equalizer when session attach confirms (`nativeEq` platform + runtime `nativeActive`) | preferences saved only (`false`) | preferences saved only (`false`) | preferences saved only (`false`) | preferences only |
| Gapless | best effort — app-level single-track loads (`false`, brief transition gap possible) | same (`false`) | same (`false`) | same (`false`) | same (`false`) |
| Crossfade | not implemented (`false`, shown honestly in UI) | `false` | `false` | `false` | `false` |

(The **web React client** has its own Web Audio EQ, crossfade and ReplayGain — see root `README.md`. In the Flutter client crossfade DSP and gapless queue preloading are explicitly reported `false` so the UI never promises DSP it does not run.)

## Build & run prerequisites

- Flutter **stable 3.50.x** (verified with Flutter `3.50.4` / Dart `3.14.4`).
- **Android:** JDK 17+ (verified JDK 21), Android SDK platform 36, build-tools, NDK (Flutter default `28.2.13676358`), licenses accepted (`flutter doctor --android-licenses`). `minSdk` 24, `targetSdk`/`compileSdk` from Flutter defaults (36). `android:usesCleartextTraffic="true"` allows LAN `http://` servers; prefer `https://` for untrusted networks.
- **iOS:** macOS + Xcode + CocoaPods (cannot cross-compile on Linux). Bundle ID `com.musicbox.musicbox`. `Info.plist` includes `UIBackgroundModes` `audio` and `NSAppTransportSecurity` local networking (`NSAllowsLocalNetworking`) for LAN HTTP servers; HTTPS reverse proxy recommended for public/untrusted networks. Signing configured in Xcode (`Runner.xcworkspace`).
- **Linux (build):** `clang`, `cmake`, `ninja-build`, `pkg-config`, GTK3 dev headers (`libgtk-3-dev` / `gtk3`), `libsecret` dev headers (`libsecret-1-dev` / `libsecret`) for secure storage plugin, `libegl1-mesa-dev`/`libgles2` (GL headers for build) and audio output stack (PipeWire/PulseAudio). `media_kit` loads system `libmpv` via FFI (`libmpv.so` / `libmpv.so.2` / `libmpv.so.1`) — on Ubuntu/Debian install `libmpv-dev` for building.
- **Linux (runtime on user machine):** `libgtk-3-0`, `libsecret-1-0`, **`libegl1` and `libgles2`** (Flutter engine loads `libGLESv2.so.2` dynamically via `dlopen` — omitting `libgles2` on minimal installs causes startup abort!), and `libmpv2` (or `libmpv1` on Ubuntu 22.04) + `libgl1-mesa-dri` for software GL on non-GPU machines. The release `.deb` declares all of these automatically (`Depends` + `Recommends`); `scripts/package-linux-release.sh` builds that `.deb` plus a `.tar.gz` with instructions.
- **Windows:** Windows + Visual Studio 2022 (Desktop C++ workload) + CMake (cannot cross-compile on Linux). `media_kit_libs_windows_audio` bundles Windows libmpv libraries.

## Run

```bash
cd clients/flutter
flutter pub get
# Option A: configure server URL at runtime in Login -> Server: ... screen.
flutter run --dart-define=MUSICBOX_API_BASE=http://192.168.1.10:8080 -d <device>
```

## Production builds

```bash
# Android: unsigned per-ABI release APKs by default (no silent debug-key signing).
flutter build apk --release --split-per-abi
# Output: build/app/outputs/flutter-apk/app-<abi>-release.apk (unsigned when key.properties absent).

# Android signed release: create android/key.properties (NEVER commit it — gitignored):
#   storeFile=/absolute/path/upload-keystore.jks
#   storePassword=...
#   keyAlias=upload
#   keyPassword=...
flutter build apk --release --split-per-abi

# Linux release bundle:
flutter build linux --release
# Output: build/linux/x64/release/bundle/ (run ./musicbox inside the whole bundle dir so lib/ resolves).

# Windows release (run on Windows):
flutter build windows --release
# Output: build/windows/x64/runner/Release/

# iOS release without App Store codesigning (run on macOS with Xcode/CocoaPods):
flutter build ios --release --no-codesign
# For device/App Store builds use Xcode archive signing with your Apple developer team.
```

## Static checks & automated tests

```bash
flutter analyze          # No issues found! (verified, 0 issues of any severity)
flutter test             # 87 passed, 0 failed (unit, WS, MPRIS, adapter, auth/EQ, token storage guard, widget smoke & i18n/Catppuccin/overflow tests; 2 opt-in tests skipped by default)
```

Real desktop libmpv decode/seek smoke (opt-in — never touches mpv or audio hardware in default tests; muted at `volume=0.0` when run). If `MUSICBOX_MPV_URL` is omitted, the test **generates a self-contained 45-second 16-bit PCM WAV sine file** in a temporary directory and deletes it afterwards — no fixture path outside the repo is needed:

```bash
MUSICBOX_MPV_SMOKE=1 flutter test test/media_kit_real_audio_smoke_test.dart
# Optional custom source (should be >= 35s long so seek-to-20s assertion fits):
MUSICBOX_MPV_SMOKE=1 MUSICBOX_MPV_URL=file:///path/to/track.mp3 \
  flutter test test/media_kit_real_audio_smoke_test.dart
```

Live backend client integration test (`test/integration_api_test.dart` — real HTTP/WebSocket against a running backend; skips unless `MUSICBOX_SMOKE_BASE` is set):

1. Start a backend on a **dedicated test DB** with `MUSICBOX_ALLOW_REGISTRATION=true` and bootstrap admin env (`MUSICBOX_ADMIN_USERNAME`, `MUSICBOX_ADMIN_PASSWORD`).
2. Create a library root and run `POST /api/v1/admin/library/scan` so at least 1 track with a genre exists.
3. Run:

```bash
MUSICBOX_SMOKE_BASE=http://127.0.0.1:8080 \
MUSICBOX_SMOKE_USER=admin \
MUSICBOX_SMOKE_PASSWORD='<admin password>' \
  flutter test test/integration_api_test.dart
```

It verifies auth/refresh-on-401, catalog & `/genres` string parsing, exact `Range` `206` byte counts, Bearer streams (both stream routes), MP3 transcode, stream-token invalidation after session logout, playlists/M3U export+import, favorites, profile/settings merge restoration, LRC lyrics and real WebSocket handshake + second-session favorite event delivery. Uses in-memory token storage per client instance so parallel sessions never collide in an OS keyring.

## On-device UI integration smoke & background runtime tests (`integration_test/`)

Run on an **Android device or emulator** (`-d emulator-5554` or phone serial). Verified on a real Android 14 API 34 KVM emulator against both the containerized stack and `http://192.168.50.51` (Russian UI selectors; real ExoPlayer streaming playback advancing over 3s). Notes on Flutter 3.50 harness targets in our environment: `-d chrome` is rejected by CLI (`Web devices are not supported for integration tests yet.`), and `-d linux` `integration_test` failed to complete in this harness (use `test/widget_smoke_test.dart` + the real libmpv smoke + built Linux bundle for desktop verification).

`String.fromEnvironment` is a **compile-time macro**: its key must be a string literal — always pass `--dart-define` from the command line (the test reads literal keys `MUSICBOX_SMOKE_BASE`, `MUSICBOX_SMOKE_USER`, `MUSICBOX_SMOKE_PASSWORD`). Set `MUSICBOX_SMOKE_REQUIRE_LIVE=true` for live runs so an empty base URL **fails the test explicitly** instead of taking a launch-only early return.

```bash
# Reach host Nginx from emulator: either adb reverse (guest 127.0.0.1 -> host) or http://10.0.2.2:<port>
adb -s emulator-5554 reverse tcp:18089 tcp:18089

flutter test integration_test/smoke_test.dart -d emulator-5554 \
  --dart-define="MUSICBOX_SMOKE_REQUIRE_LIVE=true" \
  --dart-define="MUSICBOX_SMOKE_BASE=http://127.0.0.1:18089" \
  --dart-define="MUSICBOX_SMOKE_USER=admin" \
  --dart-define="MUSICBOX_SMOKE_PASSWORD='<admin password>'"
```

`MUSICBOX_SMOKE_BASE` / `MUSICBOX_SMOKE_USER` / `MUSICBOX_SMOKE_PASSWORD` also fall back to process env on native targets via `integration_test/support/env_reader.dart` (`String.fromEnvironment` literal defines take priority). From an Android emulator, `10.0.2.2` maps to host loopback; `adb reverse tcp:<port> tcp:<port>` maps guest `127.0.0.1:<port>` to host `<port>` and works even when the host service only binds `127.0.0.1`.

What `smoke_test.dart` asserts in live mode:
- Real login -> `AuthStatus.authenticated` (cross-check backend audit logs for `user logged in` — a green runner line alone is not proof of network traffic).
- Home/catalog tracks load from server; dynamic visible track selection (no hardcoded title) -> `player.current != null` and `player.playing == true`.
- **Real position progression:** `player.position` advances over **3 seconds of real time** (`tester.runAsync` delays — not fake async clock).
- Now Playing opens; **shuffle tap changes real `player.shuffleEnabled`** (uses `.hitTestable()` icons) and restores; Lyrics and EQ tabs open and render capability-appropriate content.
- Walks all primary sections (NavigationRail on wide, NavigationBar on phone portrait), scrolls Settings' vertical `ListView` safely to `Sign out` (retaining `ScrollableState` so off-screen anchor widgets cannot break `.first` finders), taps Sign out -> `Sign in` screen, `authProvider.status == AuthStatus.unauthenticated`, `player.playing == false` and `player.current == null` (private queue cleared on logout).

### Background playback & OS media-button runtime test (`integration_test/playback_runtime_test.dart`)

`integration_test/playback_runtime_test.dart` additionally verifies Android background behavior with repeat-one enabled (so a short track cannot naturally advance to the next track mid-test):
- 3 s foreground position delta (>1.5 s required).
- Handshake via a marker file in app cache (`/data/user/0/com.musicbox.musicbox/cache/musicbox_bg_marker.txt`, all IO inside `tester.runAsync`) with a host helper script that presses real `KEYCODE_HOME`, verifies `topResumedActivity` is the launcher, samples `dumpsys activity services` / `dumpsys notification` / `dumpsys media_session` during the background window, sends `KEYCODE_MEDIA_PAUSE` then `KEYCODE_MEDIA_PLAY` while still backgrounded, restores `MainActivity` with `am start -f 0x20000`, and captures device screenshots via `adb exec-out screencap -p`.
- Asserts: playback continues and position advances >6 s during the 8 s background window; `player.audioHandler != null`; OS media-button PAUSE stops playback **without resetting position to 0**, PLAY resumes the **same track** from the paused position; UI renders cleanly on return and logout stops playback. (Do not use `SystemNavigator.pop()` for backgrounding — it calls `Activity.finish()` on Android and destroys the test activity; use host `input keyevent KEYCODE_HOME`.)

The reference host-side Python watcher and captured evidence from the verified release run (21/21 background samples with launcher on top, `isForeground=true` `mediaPlayback` FGS and playback `NotificationRecord`; `MediaSession` `PAUSED(2), position=14775` -> `PLAYING(3)` at 14,775 ms; position advanced 8,015 ms in 8 s) are documented in `../../docs/release-checklist.md` Section 3.2.

## Platform-specific notes / troubleshooting

- **Android EQ slider disabled:** not all devices/emulators implement `android.media.audiofx.Equalizer` for third-party sessions. The UI enables EQ DSP only after native attach confirms true (`nativeActive`), and never falls back to session `0` (global output mix).
- **Android background playback:** uses `audio_service` foreground service (`mediaPlayback` foregroundServiceType, notification channel `com.musicbox.channel.audio`, lockscreen/media button receiver declared in `AndroidManifest.xml`). On battery-restricted OEM builds exclude MusicBox from battery optimization if playback is killed aggressively.
- **Linux secure storage:** requires a running Secret Service keyring (GNOME Keyring / KWallet via libsecret). Without it, tokens fall back to memory for the current session only.
- **Linux/Windows background playback:** `backgroundPlayback` means audio keeps playing while window is unfocused/minimized; it does not claim a system daemon/tray mode after the app process exits.
- **Windows / iOS release builds:** Flutter requires native OS toolchains (MSVC on Windows, Xcode on macOS). CI (`.github/workflows/ci.yml`) builds them on `windows-latest` and `macos-latest` runners. Cross-compiling those targets from Linux is not supported by Flutter.

## Manual end-to-end checklist on a new physical device

1. Sign in to `http://<lan-ip>:<nginx-port>` on Login (Server field); verify Home/Search/Library load and secure tokens survive an app cold restart.
2. Play a track; confirm audio output, seek via Now Playing slider, next/previous, queue shuffle toggle and repeat modes.
3. Press lockscreen/notification play/pause/next (Android/iOS) or desktop media keys (Linux MPRIS) and verify audio response.
4. Background the app with a real Home gesture or hardware/system Home button (`adb shell input keyevent KEYCODE_HOME` on Android — never `SystemNavigator.pop()`, which finishes the Activity): verify playback continues for several minutes and notification/lockscreen controls work.
5. Open Now Playing > Lyrics: tap a synced line to seek; check EQ tab capability label and native EQ state on Android.
6. Change volume/quality on another device signed into the same account: verify settings sync via `user.settings.updated` without overwriting local unsaved slider edits.
7. Change password in Settings: verify audio stops and app returns to Login (all sessions revoked); sign in with the new password.
