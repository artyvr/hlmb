# MusicBox Web Client

React 18 + TypeScript + Vite web player for MusicBox. Built with zero external runtime CDN/font dependencies so it works fully offline on a LAN.

- **Русский язык интерфейса:** все экраны, кнопки, вкладки, формы, `placeholder`, `title`/`aria-label`, админ-панель и ошибки API отображаются по-русски (`localizeApiMessage` в `src/utils/apiErrors.ts`), склонения числительных — через `pluralRu`/`tracksCount` в `src/utils/i18n.ts`, даты и числа — `ru-RU`.
- **Темы Catppuccin:** четыре официальные палитры — `mocha` (Catppuccin Mocha, тёмная по умолчанию), `macchiato` (Macchiato), `frappe` (Frappé) и `latte` (Latte, светлая). Хранятся в `settings.theme` и `localStorage('musicbox.theme')`; прежние значения `dark`/`light` автоматически нормализуются в `mocha`/`latte`. Точные hex-токены в `src/styles/tokens.css`, превью палитры — на странице «Профиль и настройки».
- **Современные SVG-иконки и защита от переполнения:** `src/components/Icon.tsx` (`Icon`, `LogoMark`) вместо эмодзи и текстовых символов, новый `public/favicon.svg`. Карточки (`.card`, `.card-title`, `.card-sub`) и таблицы треков (`.track-list` с `table-layout: fixed` и фиксированными ширинами колонок действий) обрезают длинный текст многоточием и не выходят за ширину экрана на 1440px, 390px и 360px.

## Quick commands

Requires Node 22+ and npm 10+ (if `npm` is not installed globally in your environment, prepend your Node 22 toolchain path, e.g. `export PATH=/path/to/node22/bin:$PATH`).

```bash
npm ci
npm run dev          # Vite dev server on :5173 (proxies /api to VITE_API_PROXY or http://127.0.0.1:8080)
npm run typecheck    # tsc --noEmit
npm run test         # Vitest + Testing Library unit/component tests (jsdom)
npm run build        # tsc -b && vite build -> web/dist
npm run preview      # Preview built dist with /api proxy (VITE_API_PROXY env override supported)
```

## Production build & strict CSP

`npm run build` outputs a static SPA in `dist/` with an external `<script type="module">` bundle, external stylesheet, and `/favicon.svg`. `index.html` contains **no inline `<script>`**.

Recommended Nginx headers / CSP for serving `dist/` (tested in Chrome with these exact directives):

```nginx
add_header X-Content-Type-Options "nosniff" always;
add_header X-Frame-Options "DENY" always;
add_header Referrer-Policy "no-referrer" always;
add_header Content-Security-Policy "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'" always;
```

Notes:
- `style-src` needs `'unsafe-inline'` because React uses inline `style={{ ... }}` attributes (CSP Level 2/3 `style-src` governs style attributes).
- `connect-src 'self'` covers same-origin `fetch` and same-origin `ws:`/`wss:` WebSockets in modern Chromium/Firefox/Safari (verified in Chrome 159). Proxy `/api/` including WebSocket upgrades (`Upgrade` / `Connection` headers) and support long-lived audio streams (`proxy_buffering off` or generous `proxy_read_timeout` for transcodes/scans).
- `/admin/library/scan` is synchronous and can take minutes on large libraries: give Nginx a long `proxy_read_timeout` (e.g. `1800s`) for `/api/v1/admin/library/scan`. The web client itself uses a 30-minute timeout for that call (30s default for normal JSON calls).

## Architecture

- `src/api/client.ts` — typed API client, Bearer + single-flight refresh on 401 (never recurses on `/auth/refresh`, never clears tokens on network/5xx refresh failures, never clears tokens on failed `/auth/login` or wrong current password on `/auth/change-password`), clean JSON/non-JSON error handling, 30s default timeout (`timeoutMs` override; 30min for library scan). `coverUrl()` only emits `/api/v1/covers/<64hex>.<ext>` for valid cover hashes.
- `src/auth/AuthContext.tsx` — session/user state, optimistic settings patch updates (`updateSettings` sends only patch keys; server shallow-merges), per-key sequence guards against out-of-order PATCH responses or post-logout resurrection, applies WS `user.settings.updated` to `user.settings`, handles password-change session revocation (clears local session and shows login notice).
- `src/ws/useEvents.ts` — authenticated WebSocket (`?token=<JWT>`) with capped exponential backoff + jitter, token-change & cross-tab storage reconnection, pre-reconnect session/token refresh check, malformed-JSON guard, scan-alias deduplication, plus `useEventRefresh` hook (debounced, auto-cleanup, no render-body listener leaks).
- `src/player/PlayerContext.tsx` — queue, currentIndex (single source of truth), repeat (`off`/`all`/`one`), shuffle bag + play history for `prev`, play-generation-based single `recordPlay` per track activation, one-time initial resume seek bound to saved `trackId`, per-user state/token-cache cleanup on logout or user switch, type-keyed in-memory favorites (`${type}:${id}`) with functional updates & precise per-key rollback, 503 `transcoding_busy` bounded retry and one-time MP3 transcode fallback on original-format codec error, and crossfade orchestration.
- `src/player/audioEngine.ts` — `AudioEngine` with **two fixed `<audio>` decks**:
  - Graph (when Web Audio available): per deck `MediaElementSource -> deckGain (crossfade envelope) -> rgGain (ReplayGain)`; both `rgGain`s feed `10 peaking BiquadFilters -> masterGain (user volume/mute) -> DynamicsCompressor limiter -> destination`.
  - Crossfade ownership switches to the incoming deck **at crossfade start** (UI active track, position, lyrics, favorite all follow incoming deck). Outgoing deck fades `1 -> 0` and incoming `0 -> 1` via `linearRampToValueAtTime` (fallback: animated `audio.volume` envelopes when Web Audio unavailable). On finish/cancel the retired deck is paused, `src` removed and gain reset to 1 so streams never leak.
  - Pause/seek during crossfade cancel fade cleanly (active deck envelope reset to 1). Rapid next/track clicks cancel prior fade before starting a new one. Repeat-one, queue length 1, or repeat-off last track never crossfade. Browser autoplay rejections (`NotAllowedError`) roll back to the outgoing deck and surface a clear message.
- `src/player/replaygain.ts` — ReplayGain modes `'off'` (default), `'track'` (track gain, album fallback), `'album'` (album gain, track fallback). Amplitude multiplier uses the dB amplitude law `10^(gainDb/20)`, with dB clamp `[-24, +24]` and multiplier clamp `[0.1, 4.0]` plus compressor limiter.
- Crossfade duration setting: `crossfade_seconds` in account settings, `0` (off, default) to `12` seconds. Crossfades happen on auto-advance within the final `crossfade_seconds` window (or manual Next when enabled).
- Settings sync (`volume`, `eq`, `quality`, `lyrics_font_size`, `crossfade_seconds`, `replaygain_mode`): hydrated from server once per user before enabling outbound push; user-initiated changes debounced 450ms and sent as patch keys; remote WS changes applied without echo loops, without overwriting pending local slider edits, and brand-new accounts with `{}` settings are not polluted by localStorage defaults.

## Real browser E2E (`scripts/e2e-smoke.mjs`)

`web/scripts/e2e-smoke.mjs` is a self-contained Node ESM script using Playwright from the global install (override with `PLAYWRIGHT_MODULE` if elsewhere). By default it serves `web/dist` from a tiny built-in Node static + reverse proxy (HTTP + WebSocket upgrade tunnel) on an ephemeral port so the browser origin is same-origin for API, covers, Range audio streams and `/api/v1/ws`. You can also point it at an external Nginx URL with `MUSICBOX_E2E_BASE`.

Prerequisites:
1. A running MusicBox backend + PostgreSQL (`MUSICBOX_BACKEND_URL`). For repeated E2E runs from `127.0.0.1`, set `MUSICBOX_MAX_LOGIN_ATTEMPTS=1000` (and optionally `MUSICBOX_AUTH_RATE_LIMIT_PER_MIN=300`) on that dedicated test backend — backend failed-login protection counts failed attempts per IP over `MUSICBOX_LOGIN_RATE_WINDOW` (default 15m, default max 10), so intentional bad-password negative tests across several consecutive runs would otherwise temporarily lock out `127.0.0.1` with HTTP 429.
2. Admin credentials (`MUSICBOX_E2E_ADMIN_USER` / `MUSICBOX_E2E_ADMIN_PASSWORD`; bootstrap env `MUSICBOX_ADMIN_USERNAME`/`MUSICBOX_ADMIN_PASSWORD` on backend or pre-seeded admin).
3. `ffmpeg` available (fixtures auto-generated into `/tmp` dirs if missing: 75s MP3 + short 8–14s MP3s across 2 artists/albums/genres, embedded PNG cover art, ReplayGain tags, and a broken `broken.mp3` for real scan errors).
4. Built `dist` (`npm run build`) and Chromium (default `/opt/google/chrome/chrome`, override `CHROME_PATH`).

Run:

```bash
npm run build
MUSICBOX_BACKEND_URL=http://127.0.0.1:18103 \
MUSICBOX_E2E_ADMIN_USER=admin \
MUSICBOX_E2E_ADMIN_PASSWORD='your-admin-password' \
npm run test:e2e
# or directly:
node scripts/e2e-smoke.mjs
```

Environment variables:
- `MUSICBOX_BACKEND_URL` (default `http://127.0.0.1:18103`) — backend proxied to by the internal static server and used for direct API assertions.
- `MUSICBOX_E2E_BASE` (optional) — test an external origin (e.g. Nginx) instead of starting the internal static server.
- `MUSICBOX_E2E_ADMIN_USER` (default `admin`), `MUSICBOX_E2E_ADMIN_PASSWORD` (default `WebAgentTest!2026x`).
- `MUSICBOX_E2E_MUSIC_DIR` (default `<os.tmpdir()>/musicbox-e2e-music`), `MUSICBOX_E2E_MUSIC_DIR2` (default `<os.tmpdir()>/musicbox-e2e-music2`) — fixtures are generated automatically via `ffmpeg` on first run (no manual audio preparation needed; needs host `ffmpeg` and a backend able to read those host paths, i.e. host-run backend or matching bind mounts).
- `MUSICBOX_E2E_SETUP_LIBRARY` (`1` default) — idempotently register primary root and trigger a scan via admin API.
- `MUSICBOX_E2E_SCREENSHOTS` (default `<os.tmpdir()>/musicbox-e2e-screenshots`).
- `PLAYWRIGHT_MODULE` (optional override; default auto-detects `require('playwright')`, `playwright-core` or system Playwright), `CHROME_PATH` (optional override; default auto-detects installed system Chrome/Chromium, falling back to Playwright's bundled Chromium), `MUSICBOX_E2E_CSP` (optional extra CSP header to inject on HTML).
- Optional `MUSICBOX_E2E_JWT_SECRET` and `MUSICBOX_E2E_DB_PASSWORD` — if passed, the admin settings non-leak check explicitly asserts these exact secrets never appear in `/admin/settings` JSON or UI text.

Scenarios covered: login/bad-password session preservation, catalog tabs/sort/album order/covers/artist pages, search debounce & clear, 75s playback + seek past 60s + Range offset >1MB, EQ persist local + server + reload, LRC editor save + synced highlight + font size + tap-to-seek, per-type favorites + live WS multi-tab sync + cross-user isolation, full playlist lifecycle + M3U import/export + share, theme/crossfade/ReplayGain persistence, real crossfade playback, remote API settings sync over WS without clobbering local keys, password-change session revocation and old/new password checks, RBAC + admin user CRUD + session revoke (401 + WS closed), all 5 admin views incl. real `broken.mp3` scan errors and metadata override/reset, security headers and session-bound stream token revocation on logout, mobile 390px & 360px layout/drawer/fullscreen with zero horizontal overflow, strict CSP header verification, and a final zero-unexpected console/pageerror/network audit. Script exits non-zero on any failure and is safe to re-run. Its internal reverse proxy aborts upstream requests when the browser closes/aborts media connections (no leaked backend stream slots across seeks). Cross-stack container+Nginx verification (byte-exact Range, WS Origin/privacy, isolation, real browser playback/CSP, token redaction in logs) also lives in the repo at `../scripts/cross-stack-verify.cjs` (`make cross-stack`).
