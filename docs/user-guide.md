# MusicBox User Guide (Web & Native Clients)

This guide covers listening to music on a MusicBox server (version `1.0.0`) using the browser web app or the Flutter app on Android, Linux or Windows (clients are supported only for Android, Linux and Windows — iOS/macOS are not supported).

## 1. Connecting & signing in

1. Open your server URL in a browser, e.g. `http://192.168.1.20/` (or `http://192.168.1.20:8080` / your LAN HTTPS domain). MusicBox works entirely inside your LAN — no Internet account, cloud sync or external CDN is needed.
2. In the Flutter app, enter the **server base URL** in the `Server` field on the Login screen (e.g. `http://192.168.1.20:8080` or `https://music.example.lan`). Use the public Nginx web origin — **without** an `/api/v1` suffix (the client appends `/api/v1` itself).
3. Enter your username and password. Accounts are created by an administrator (self-registration is **disabled** by default on servers).
4. Sessions are remembered on the device:
   - Web stores tokens in browser storage (cleared if you sign out or clear site data).
   - Flutter stores tokens in platform secure storage (`flutter_secure_storage`). On Linux desktops without a running Secret Service keyring, tokens are held in memory only for that app run.
5. Access tokens are short-lived (15 minutes by default) and refresh automatically in the background. Signing out (or password change, or an administrator revoking your session) stops playback, clears your local queue/private cache and returns you to the Sign in screen.

### Profile, password & active sessions

In **Profile / Settings** (web) or **Settings** (Flutter):

- Edit display name and preferences.
- Change your password: you need your current password. Because the server revokes **all** sessions on a password change, you will be signed out locally and asked to sign in again with the new password.
- View active sessions (device name / IP / last used) and revoke any session you no longer recognize.
- If your current password was typed incorrectly, the request returns an error message **without** logging you out.

## 2. Finding music

- **Home:** recently added tracks, albums, quick "Play recent" / shuffle shortcuts.
- **Library:** browse **Tracks**, **Albums**, **Artists**, and **Genres**. Tracks, albums and artists use cursor pagination (`limit` + `cursor`); tracks support sorting by `added` (date added), `title` or `year` in ascending/descending order.
- **Album detail** lists **all** tracks of the album in disc/track order (never truncated to 50).
- **Search:** type in Search to query tracks, albums and artists together (web shows categorized results).
  - Matching uses PostgreSQL full-text search (prefix-aware, `simple` dictionary supporting Latin/Cyrillic) combined with substring matching and trigram typo-tolerance fallback when primary search returns no matches on the first page.
  - Typing quotes, punctuation or symbols like `%`, `_`, `!!!`, `& | : ( )` is safe and returns literal/substring results rather than SQL errors.

## 3. Playing music & the player

### Playback basics

- Tap a track to start playing it (starting from a list plays that list as the queue).
- **Queue:** view upcoming tracks, jump to a track, or add tracks via context menus (heart/three-dots/add-to-queue icons where present).
- **Shuffle & Repeat:** shuffle randomizes order deterministically (turning shuffle off restores original list order). Repeat cycles `off` -> `all` -> `one` (repeat-one repeats the current track).
- **Seek:** drag the position slider (works via HTTP `Range` byte ranges). Original files are streamed directly without server re-encoding by default.
- **Volume:** app volume slider in Now Playing; system volume keys/media keys adjust device output.

### Sound quality (original vs transcoding)

The quality selector offers:

| Quality option | What the server sends | Notes |
|---|---|---|
| `original` (default) | Exact original file bytes (FLAC/MP3/etc. via `Range`) | Zero transcoding CPU; best quality |
| `high` | MP3 at `320k` | Useful on slow Wi-Fi/mobile |
| `medium` | MP3 at `192k` | Balanced bandwidth |
| `low` | MP3 at `128k` | Lowest bandwidth |
| `lossless` | FLAC | Transcoded lossless stream |

- On **web**, all modern browsers play MP3/FLAC natively; transcoding is optional.
- On **Flutter**, playback is original-first and automatically falls back once to an MP3 transcode if the native decoder rejects a file format.

### Keyboard & media keys (web)

- In the **fullscreen player**: `Space` toggles play/pause (ignored while typing in an input/button), `ArrowRight` seeks **+5 s**, `ArrowLeft` seeks **-5 s**, `Escape` closes the fullscreen view.
- Media hardware keys and OS media widgets (browser MediaSession on web; lockscreen/notification on Android; MPRIS media keys on Linux) control playback.
  - `Play` and `Pause` are explicit and idempotent: pressing Play when already playing keeps playing.

## 4. Lyrics

- Open **Lyrics** in the player / Now Playing view.
- Unsynced plain lyrics display as text; `.lrc` / `.elrc` synced lyrics **highlight the active line** following playback position, and tapping a line seeks to its timestamp.
- If you have write permission on the server, **Edit** lets you paste or edit LRC lyrics; saving updates lyrics immediately (and is visible to other devices via live events).

## 5. Favorites, playlists, history & stats

- **Favorites (hearts):** favorite tracks, albums or artists. Your favorites are private to your account.
- **Playlists:** create, rename, reorder (drag or reorder controls), add/remove tracks and delete playlists.
  - **Privacy:** private playlists and their `share_token` are visible only to you (playlist owner). Administrators cannot accidentally expose your private `share_token` in playlists listing events.
  - **M3U import/export:** export a playlist as an `.m3u`/`.m3u8` file, or import an M3U file (up to 1 MiB) to build a playlist from track filenames/paths.
  - **Share links:** playlists with sharing enabled can be shared via a `share_token` link; disable/regenerate sharing in playlist actions to revoke old links.
- **History & stats:** tracks you play are recorded in your listening history; view History and top tracks/albums/artists statistics. Clear history in profile/history settings if desired. Servers may retain history for a limited number of days (administrator-configured, default 365 days).

## 6. Equalizer & audio features (honest per platform)

| Feature | Web SPA | Android (Flutter) | Linux (Flutter) | Windows (Flutter) |
| --- | --- | --- | --- | --- |
| 10-band EQ (`32 Hz` – `16 kHz`) + presets | Real Web Audio `BiquadFilter` DSP | Real native `android.media.audiofx.Equalizer` DSP **only if** your device audio HAL attaches an effect to MusicBox's session | Settings/presets saved, **no DSP** | Settings/presets saved, **no DSP** |
| Crossfade (`0–12 s`) | Two-deck crossfade (disabled when repeat-one is active or fewer than 2 tracks) | Not implemented (UI reports `false`) | Not implemented (`false`) | Not implemented (`false`) |
| Gapless queue preloading | Dual-deck policy | Best-effort single-track loads (brief gap possible) | Same | Same |
| Lockscreen / media controls | Browser MediaSession | `audio_service` notification + lockscreen controls | Linux MPRIS media controls when session D-Bus is available | In-app controls (SMTC lockscreen integration not wired) |

Why is the Android EQ switch sometimes disabled or shown as unavailable?
On many phones and emulators the vendor audio HAL does not expose an `Equalizer` effect for third-party audio sessions. MusicBox only enables native EQ when Android confirms an effect actually attached to the real playback audio session (never a fake/global session `0`). You can still adjust and sync EQ presets across devices.

## 7. Background playback & lockscreen controls

- **Android:** MusicBox runs an `audio_service` foreground service of type `mediaPlayback`. Playback continues when you press **Home**, switch apps or turn the screen off, with a playback notification (`MusicBox playback` channel) and lockscreen/media-button support (Play, Pause, Previous, Next). If your phone manufacturer aggressively kills background apps, exempt MusicBox from battery optimization in Android system settings.
- **Linux desktop:** audio keeps playing while the window is unfocused or minimized and stops if you quit the app (no system daemon mode). MPRIS media controls work when D-Bus session bus is present.
- **Windows desktop:** audio keeps playing while unfocused/minimized and stops on app exit.

## 8. Live updates & offline-LAN behavior

- MusicBox keeps an authenticated WebSocket connection (`/api/v1/ws`) for live updates: library scans, favorites, playlist and settings changes sync across your devices without reloading. Private events are sent only to your account.
- If the connection drops, the client reconnects with backoff.
- Everything (UI assets, fonts, API, covers, audio streams) is served from your server — clients make **no external requests** during normal playback. Only local album art you uploaded/embedded is shown.

## 9. Troubleshooting

| Symptom | Likely cause / what to do |
|---|---|
| `401` right after login or "session expired" | Session was revoked (password change on another device, admin revoked session, or refresh token rotation replay). Sign in again. |
| `429` on login (`too_many_requests` / `Retry-After`) | Too many failed attempts or too many auth requests per minute from your IP. Wait for the `Retry-After` duration; verify password carefully. |
| `503` with `stream_limit_reached` | Server reached simultaneous stream cap (`MUSICBOX_MAX_CONCURRENT_STREAMS`). Retry after a few seconds (`Retry-After` is provided). |
| `503` with `transcoding_busy` | All FFmpeg transcode slots are busy (original-quality streams are unaffected). Retry shortly or switch quality to `original`. |
| Track won't play in original quality on Flutter | Client automatically retries once with MP3 transcode; check server FFmpeg presence and library root permissions with your admin. |
| Album cover missing | Cover art was not embedded or readable; scanner caches extracted art by content hash after a scan. |
| EQ switch disabled on Android | Device HAL did not attach a native Equalizer effect to this audio session (expected on some devices/emulators). |
| Desktop tokens not remembered after restart | No Secret Service keyring running on Linux — in-memory fallback keeps tokens only for the current app run (secure by design, no plaintext file write). |

## 9. Downloading client apps (Android, Windows, Linux)

1. Open **Скачать клиенты** (Downloads) in the left sidebar (`/downloads`). Administrators can also click **Редактировать ссылки** on that page.
2. For each platform (Android, Windows, Linux) you get up to two download buttons, as configured by the server administrator:
   - **Скачать с GitHub** — downloads a package from GitHub Releases (`github.com`) in a new tab;
   - **Скачать локально** — downloads directly from the local MusicBox server (files placed in the server's `downloads/` directory) or from a local-network URL configured by the admin.
3. Administrator configuration lives in **Панель управления → Клиенты и ссылки** (`/admin/downloads`): edit GitHub URLs, local URLs, default source, labels and hints per platform, plus the GitHub Releases page URL. Changes are stored in the PostgreSQL database and apply to all users immediately after saving.
4. To host client packages locally without GitHub, put `.apk`, `.zip`, `.deb` or `.tar.gz` files into the `./downloads/` directory next to `docker-compose.yml` (bind-mounted read-only into the backend container at `/downloads`, env `MUSICBOX_DOWNLOADS_DIR=/downloads`) and set the local link to `/api/v1/client-downloads/files/<exact filename>`. Only plain package filenames are served (no subdirectories or path traversal).
