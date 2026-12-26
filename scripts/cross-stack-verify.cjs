/**
 * Independent cross-stack release verification for MusicBox.
 * Exercises a real Nginx + Go backend + PostgreSQL deployment over HTTP + real browser.
 * Never edits application source. Safe to re-run against a dedicated test stack.
 *
 * Usage:
 *   BASE_URL=http://127.0.0.1:8080 \
 *   ADMIN_USER=admin \
 *   ADMIN_PASSWORD='<admin-password>' \
 *   WEB_CONTAINER=musicbox-web-1 \
 *   node scripts/cross-stack-verify.cjs
 *
 * Env:
 *   BASE_URL          Public Nginx base URL (default http://127.0.0.1:18089)
 *   ADMIN_USER        Admin username (default admin)
 *   ADMIN_PASSWORD    Admin password (or set INFO_FILE to a JSON with admin_password; required)
 *   INFO_FILE         Optional JSON file (mode 0600) with {admin_user, admin_password, compose_cmd}
 *   WEB_CONTAINER     Optional explicit Nginx container name for access-log redaction check
 *   CHROME_PATH       Optional Chrome/Chromium executable (auto-detected otherwise)
 *   PLAYWRIGHT_MODULE Optional Playwright module path override
 *   OUT_DIR           Output directory for results.json & screenshots (default <os.tmpdir()>/musicbox-cross-stack-verify)
 *   MUSIC_HOST_DIR    Optional host music directory for extra disk-vs-stream SHA comparison
 */
const fs = require('fs');
const path = require('path');
const net = require('net');
const crypto = require('crypto');
const os = require('os');

function loadPlaywright() {
  const candidates = [
    process.env.PLAYWRIGHT_MODULE,
    'playwright',
    'playwright-core',
    '/usr/lib/node_modules/@playwright/cli/node_modules/playwright',
  ].filter(Boolean);
  for (const c of candidates) {
    try { return require(c); } catch (_) {}
  }
  throw new Error('Cannot load playwright — install playwright or set PLAYWRIGHT_MODULE');
}
const { chromium } = loadPlaywright();

const BASE_URL = (process.env.BASE_URL || 'http://127.0.0.1:18089').replace(/\/+$/, '');
const INFO_FILE = process.env.INFO_FILE || '';
let info = {};
if (INFO_FILE && fs.existsSync(INFO_FILE)) {
  try { info = JSON.parse(fs.readFileSync(INFO_FILE, 'utf8')); } catch (_) {}
}
const ADMIN_USER = process.env.ADMIN_USER || info.admin_user || 'admin';
const ADMIN_PASS = process.env.ADMIN_PASSWORD || info.admin_password || process.env.MUSICBOX_ADMIN_PASSWORD;
if (!ADMIN_PASS) { console.error('ADMIN_PASSWORD required (env ADMIN_PASSWORD or INFO_FILE with admin_password)'); process.exit(2); }

function chromeLaunchOpts() {
  const opts = { args: ['--no-sandbox'] };
  if (process.env.CHROME_PATH) { opts.executablePath = process.env.CHROME_PATH; return opts; }
  for (const c of ['/opt/google/chrome/chrome', '/usr/bin/google-chrome', '/usr/bin/google-chrome-stable', '/usr/bin/chromium', '/usr/bin/chromium-browser']) {
    if (fs.existsSync(c)) { opts.executablePath = c; break; }
  }
  return opts;
}

const OUT_DIR = path.resolve(process.env.OUT_DIR || path.join(os.tmpdir(), 'musicbox-cross-stack-verify'));
const SHOT_DIR = path.join(OUT_DIR, 'screenshots');
fs.mkdirSync(SHOT_DIR, { recursive: true });

const results = [];
const startedAll = Date.now();
function log(msg) { console.log(`[${new Date().toISOString().slice(11, 19)}] ${msg}`); }
async function group(name, fn) {
  const t0 = Date.now();
  try {
    const detail = await fn();
    const ms = Date.now() - t0;
    results.push({ group: name, ok: true, ms, detail: detail || null });
    log(`PASS ${name} (${ms}ms)`);
  } catch (err) {
    const ms = Date.now() - t0;
    results.push({ group: name, ok: false, ms, error: err && err.stack ? err.stack : String(err) });
    log(`FAIL ${name}: ${err && err.message ? err.message : err}`);
  }
}
function assert(cond, msg) { if (!cond) throw new Error(`Assertion failed: ${msg}`); }
function sha256(buf) { return crypto.createHash('sha256').update(buf).digest('hex'); }

async function api(method, apiPath, { token, body, headers = {}, raw = false } = {}) {
  const h = { ...headers };
  if (token) h.Authorization = `Bearer ${token}`;
  let payload;
  if (body !== undefined) {
    if (typeof body === 'string' || Buffer.isBuffer(body)) payload = body;
    else { payload = JSON.stringify(body); h['Content-Type'] = h['Content-Type'] || 'application/json'; }
  }
  const res = await fetch(BASE_URL + apiPath, { method, headers: h, body: payload, redirect: 'manual' });
  const buf = Buffer.from(await res.arrayBuffer());
  if (raw) return { status: res.status, headers: res.headers, body: buf };
  let json = null;
  try { json = JSON.parse(buf.toString('utf8')); } catch (_) {}
  return { status: res.status, headers: res.headers, body: buf, json };
}

async function login(username, password, device = 'cross-stack-verify') {
  const r = await api('POST', '/api/v1/auth/login', { body: { username, password, device_name: device }, headers: { 'User-Agent': 'musicbox-release-verify/1.0' } });
  assert(r.status === 200 && r.json && r.json.access_token, `login ${username} failed: ${r.status} ${r.body.toString().slice(0, 200)}`);
  return r.json;
}

function wsHandshakeRaw({ hostHeader, origin, pathAndQuery }) {
  return new Promise((resolve, reject) => {
    const url = new URL(BASE_URL);
    const port = Number(url.port || (url.protocol === 'https:' ? 443 : 80));
    const sock = net.createConnection({ host: url.hostname, port }, () => {
      const key = crypto.randomBytes(16).toString('base64');
      const lines = [
        `GET ${pathAndQuery} HTTP/1.1`,
        `Host: ${hostHeader || url.host}`,
        'Upgrade: websocket',
        'Connection: Upgrade',
        `Sec-WebSocket-Key: ${key}`,
        'Sec-WebSocket-Version: 13',
      ];
      if (origin !== undefined) lines.push(`Origin: ${origin}`);
      lines.push('\r\n');
      sock.write(lines.join('\r\n'));
    });
    let data = '';
    const timer = setTimeout(() => { sock.destroy(); reject(new Error('WS raw handshake timeout: ' + data.slice(0, 120))); }, 5000);
    sock.on('data', (chunk) => {
      data += chunk.toString('latin1');
      if (data.includes('\r\n\r\n')) {
        clearTimeout(timer);
        const statusLine = data.split('\r\n')[0];
        const code = Number(statusLine.split(' ')[1]);
        sock.destroy();
        resolve({ code, statusLine });
      }
    });
    sock.on('error', (e) => { clearTimeout(timer); reject(e); });
  });
}

async function main() {
  const admin = await login(ADMIN_USER, ADMIN_PASS, 'release-verify-admin');
  const adminToken = admin.access_token;
  let tracks = [];
  let trackDetailRows = [];

  await group('01 health/readiness/metrics/security-headers', async () => {
    const hz = await api('GET', '/healthz', { raw: true });
    assert(hz.status === 200 && JSON.parse(hz.body.toString()).status === 'ok', `healthz ${hz.status}`);
    const rz = await api('GET', '/readyz', { raw: true });
    assert(rz.status === 200 && JSON.parse(rz.body.toString()).status === 'ready', `readyz ${rz.status}`);
    assert(hz.headers.get('x-content-type-options') === 'nosniff', 'missing nosniff header');
    assert(hz.headers.get('x-frame-options') === 'DENY', 'missing X-Frame-Options DENY');
    const root = await api('GET', '/', { raw: true });
    assert(root.status === 200, `GET / status ${root.status}`);
    const csp = root.headers.get('content-security-policy');
    assert(csp && csp.includes("script-src 'self'"), `missing strict script-src CSP: ${csp}`);
    assert((root.headers.get('cache-control') || '').includes('no-cache'), `index should be no-cache, got ${root.headers.get('cache-control')}`);
    const html = root.body.toString();
    const m = html.match(/src="(\/assets\/[^"]+\.js)"/);
    assert(m, 'hashed script asset not found in index.html');
    const asset = await api('GET', m[1], { raw: true });
    assert(asset.status === 200, `asset status ${asset.status}`);
    assert((asset.headers.get('cache-control') || '').includes('immutable'), `asset cache header ${asset.headers.get('cache-control')}`);
    assert(asset.headers.get('x-content-type-options') === 'nosniff', 'asset missing nosniff (location add_header override bug?)');
    // Metrics must NOT be publicly exposed as Prometheus text through public Nginx.
    const met = await api('GET', '/metrics', { raw: true });
    const ct = met.headers.get('content-type') || '';
    assert(!(ct.includes('text/plain') && met.body.toString().includes('musicbox_')), `/metrics publicly exposed on Nginx: ${met.status} ${ct}`);
    return { csp, assetCache: asset.headers.get('cache-control') };
  });

  await group('02 auth errors, validation & settings merge', async () => {
    const noAuth = await api('GET', '/api/v1/tracks');
    assert(noAuth.status === 401 && noAuth.json && noAuth.json.error && noAuth.json.error.code, `unauth tracks ${noAuth.status} ${noAuth.body}`);
    const badUser = `no_such_${Date.now().toString(36).slice(-5)}`;
    const badLogin = await api('POST', '/api/v1/auth/login', { body: { username: badUser, password: 'WrongPassword123!' } });
    assert(badLogin.status === 401 && badLogin.json?.error?.code === 'invalid_credentials', `bad login got ${badLogin.status}`);
    const unknownField = await api('POST', '/api/v1/auth/login', { token: undefined, body: { username: badUser, password: 'x', hacker_field: 1 } });
    assert(unknownField.status === 400 && unknownField.json?.error, `unknown field status ${unknownField.status}`);

    const me0 = await api('GET', '/api/v1/users/me', { token: adminToken });
    assert(me0.status === 200, 'me failed');
    const s1 = await api('PATCH', '/api/v1/users/me', { token: adminToken, body: { settings: { crossfade_seconds: 4, volume: 0.65 } } });
    assert(s1.status === 200 && s1.json.settings.crossfade_seconds === 4, `settings patch 1 failed: ${s1.status} ${s1.body}`);
    const s2 = await api('PATCH', '/api/v1/users/me', { token: adminToken, body: { settings: { lyrics_font_size: 21 } } });
    assert(s2.status === 200 && s2.json.settings.crossfade_seconds === 4 && s2.json.settings.volume === 0.65 && s2.json.settings.lyrics_font_size === 21,
      `settings merge lost previous keys: ${JSON.stringify(s2.json?.settings)}`);
    const s3 = await api('PATCH', '/api/v1/users/me', { token: adminToken, body: { settings: { crossfade_seconds: 0, lyrics_font_size: 18, volume: 0.8 } } });
    assert(s3.status === 200, 'restore settings failed');

    const nul = await api('PATCH', '/api/v1/users/me', { token: adminToken, body: { display_name: 'bad\u0000name' } });
    assert(nul.status === 400, `NUL display_name should 400, got ${nul.status}`);
    const badPlaylist = await api('POST', '/api/v1/playlists', { token: adminToken, body: { name: '   ' } });
    assert(badPlaylist.status === 400, `blank playlist name should 400, got ${badPlaylist.status}`);
    const longPlaylist = await api('POST', '/api/v1/playlists', { token: adminToken, body: { name: 'x'.repeat(250) } });
    assert(longPlaylist.status === 400, `long playlist name should 400, got ${longPlaylist.status}`);
    const badFav = await api('POST', '/api/v1/favorites', { token: adminToken, body: { item_type: 'track', item_id: crypto.randomUUID() } });
    assert(badFav.status === 404, `nonexistent favorite item should 404, got ${badFav.status}: ${badFav.body}`);
    return { mergedKeys: Object.keys(s2.json.settings) };
  });

  await group('02b API fuzz: never 5xx and uniform JSON errors', async () => {
    const weird = [
      "'", '"', '\\', '--', ';', '/*', '*/', '%00', '\u0000', 'abc\u0000def',
      "' OR 1=1--", '1; DROP TABLE tracks;--', '$1', '${7*7}', '{{7*7}}',
      '!', '&', '|', ':', '(', ')', '*', '\\:', 'a & & b', '(((((', "'; SELECT pg_sleep(5)--",
      '💥-测试-𝄞', 'x'.repeat(1800), '[]{}', '../../etc/passwd', '127.0.0.1:5432',
    ];
    let checked = 0;
    const nonJsonErrors = [];
    for (const w of weird) {
      const e = encodeURIComponent(w);
      const urls = [
        `/api/v1/tracks?q=${e}&limit=5`,
        `/api/v1/tracks?genre=${e}&sort=title&order=desc&limit=5`,
        `/api/v1/search?q=${e}&limit=5`,
        `/api/v1/albums?q=${e}&limit=5`,
        `/api/v1/artists?q=${e}&limit=5`,
      ];
      for (const u of urls) {
        const r = await api('GET', u, { token: adminToken, raw: true });
        checked++;
        assert(r.status < 500, `5xx on GET ${u.slice(0, 100)} for input ${JSON.stringify(w.slice(0, 30))}: got ${r.status} body=${r.body.toString().slice(0, 160)}`);
        if (r.status >= 400) {
          const ct = r.headers.get('content-type') || '';
          if (ct.includes('json')) {
            try { JSON.parse(r.body.toString()); } catch (_) { nonJsonErrors.push(`bad json ${r.status} ${u.slice(0, 60)}`); }
          }
        }
      }
      // Bad query parameter values that must be rejected or defaulted cleanly (<500).
      const badParams = [
        `/api/v1/tracks?album_id=${e}`,
        `/api/v1/tracks?artist_id=${e}`,
        `/api/v1/tracks?sort=${e}&order=${e}`,
        `/api/v1/tracks?limit=${e}`,
        `/api/v1/tracks?cursor=${e}`,
        `/api/v1/search?q=${e}&limit=${e}`,
      ];
      for (const u of badParams) {
        const r = await api('GET', u, { token: adminToken, raw: true });
        checked++;
        assert(r.status < 500, `5xx on GET ${u.slice(0, 100)} for ${JSON.stringify(w.slice(0, 30))}: ${r.status}`);
      }
    }
    const badIds = ['/api/v1/tracks/not-a-uuid', '/api/v1/tracks/%00', '/api/v1/playlists/not-a-uuid', '/api/v1/albums/12345', '/api/v1/artists/undefined', '/api/v1/stream/not-a-uuid?token=garbage'];
    for (const u of badIds) {
      const r = await api('GET', u, { token: adminToken, raw: true });
      checked++;
      assert(r.status < 500, `5xx on invalid id path ${u}: ${r.status}`);
      const ct = r.headers.get('content-type') || '';
      if (!u.includes('%00')) assert(ct.includes('json'), `Non-JSON error on ${u}: ${r.status} ${ct} ${r.body.toString().slice(0, 80)}`);
    }
    for (const badSettings of [[], 'string', 42, true, { nested: 'x'.repeat(70000) }]) {
      const r = await api('PATCH', '/api/v1/users/me', { token: adminToken, body: { settings: badSettings } });
      checked++;
      assert(r.status >= 400 && r.status < 500, `bad settings shape expected 4xx got ${r.status}: ${JSON.stringify(badSettings).slice(0, 40)}`);
    }
    const nullSettings = await api('PATCH', '/api/v1/users/me', { token: adminToken, body: { settings: null } });
    checked++;
    assert(nullSettings.status < 500, `null settings caused 5xx: ${nullSettings.status}`);
    assert(nonJsonErrors.length === 0, nonJsonErrors.join('; '));
    return { requestsChecked: checked, fiveXx: 0 };
  });

  await group('03 library scan, byte-exact Range, HEAD, transcode & path safety', async () => {
    const rootsR = await api('GET', '/api/v1/admin/library/roots', { token: adminToken });
    assert(rootsR.status === 200, 'list roots failed');
    let root = (rootsR.json.items || []).find((x) => x.path === '/music');
    if (!root) {
      const cr = await api('POST', '/api/v1/admin/library/roots', { token: adminToken, body: { path: '/music', label: 'Main music' } });
      assert(cr.status === 201, `create /music root failed: ${cr.status} ${cr.body}`);
      root = cr.json;
    }
    const scan = await api('POST', '/api/v1/admin/library/scan', { token: adminToken, body: { root_id: root.id } });
    assert(scan.status === 200, `scan failed: ${scan.status} ${scan.body.toString().slice(0, 300)}`);

    const tr = await api('GET', '/api/v1/tracks?limit=50', { token: adminToken });
    assert(tr.status === 200 && tr.json.items.length >= 2, `expected >=2 tracks, got ${tr.json?.items?.length}`);
    tracks = tr.json.items;
    const admTracks = await api('GET', '/api/v1/admin/library/tracks?limit=200', { token: adminToken });
    trackDetailRows = admTracks.json.items || [];

    // Pick a track with known relative path from admin listing.
    const row = trackDetailRows.find((r) => tracks.some((t) => t.id === r.id) && r.scan_status === 'active') || trackDetailRows[0];
    assert(row && row.path, 'admin track row with relative path missing');
    {
      const fullRes = await api('GET', `/api/v1/stream/${row.id}`, { token: adminToken, raw: true });
      assert(fullRes.status === 200 && fullRes.body.length > 4096, `full stream fetch failed for byte-comparison: ${fullRes.status} len=${fullRes.body?.length}`);
      let fileBuf = fullRes.body;
      if (process.env.MUSIC_HOST_DIR) {
        const localPath = path.join(process.env.MUSIC_HOST_DIR, row.path);
        if (fs.existsSync(localPath) && fs.statSync(localPath).isFile()) fileBuf = fs.readFileSync(localPath);
      }
      const off = Math.min(65536, Math.max(0, fileBuf.length - 4096));
      const end = off + 1999;
      const rg = await api('GET', `/api/v1/stream/${row.id}`, {
        token: adminToken, raw: true, headers: { Range: `bytes=${off}-${end}` },
      });
      assert(rg.status === 206, `Bearer Range stream expected 206, got ${rg.status}: ${rg.body.toString().slice(0, 120)}`);
      assert(rg.body.length === 2000, `Range length ${rg.body.length} != 2000`);
      assert(rg.headers.get('content-range'), 'missing Content-Range');
      assert(sha256(rg.body) === sha256(fileBuf.subarray(off, end + 1)), 'streamed Range bytes do NOT match disk file bytes!');

      const head = await api('HEAD', `/api/v1/tracks/${row.id}/stream`, { token: adminToken, raw: true });
      assert(head.status === 200, `HEAD stream status ${head.status}`);
      assert(head.body.length === 0, `HEAD body should be 0 bytes, got ${head.body.length}`);
      assert(Number(head.headers.get('content-length')) === fileBuf.length, `HEAD Content-Length ${head.headers.get('content-length')} != ${fileBuf.length}`);

      // Multi-user & disabled root checks happen elsewhere; test stream token lifecycle:
      const st = await api('POST', `/api/v1/tracks/${row.id}/stream-token`, { token: adminToken });
      assert(st.status === 200 && st.json.token, 'stream token issue failed');
      const tokUrl = st.json.url || `/api/v1/stream/${row.id}?token=${encodeURIComponent(st.json.token)}`;
      const tokRange = await api('GET', tokUrl, { raw: true, headers: { Range: 'bytes=0-99' } });
      assert(tokRange.status === 206 && tokRange.body.length === 100, `token range failed ${tokRange.status} len ${tokRange.body.length}`);

      // Transcode quality param per spec.
      const tc = await api('GET', `${tokUrl}&quality=low`, { raw: true });
      assert(tc.status === 200 && (tc.headers.get('content-type') || '').includes('audio/mpeg') && tc.body.length > 500,
        `quality=low transcode failed: ${tc.status} ${tc.headers.get('content-type')} len ${tc.body.length}`);
      const tcRange = await api('GET', `${tokUrl}&transcode=mp3&br=128k`, { raw: true, headers: { Range: 'bytes=0-49' } });
      assert(tcRange.status === 206 && tcRange.body.length === 50, `cached transcode range failed ${tcRange.status} len ${tcRange.body.length}`);
      const badQ = await api('GET', `${tokUrl}&quality=bogus`, { raw: true });
      assert(badQ.status === 400 && (badQ.headers.get('content-type') || '').includes('json'), `bad quality expected JSON 400, got ${badQ.status} ${badQ.headers.get('content-type')}`);

      // Signed token invalidated by logout of the issuing session (separate session so admin remains logged in).
      const sess = await login(ADMIN_USER, ADMIN_PASS, 'stream-session-revoke-test');
      const st2 = await api('POST', `/api/v1/tracks/${row.id}/stream-token`, { token: sess.access_token });
      const url2 = st2.json.url || `/api/v1/stream/${row.id}?token=${encodeURIComponent(st2.json.token)}`;
      const pre = await api('GET', url2, { raw: true, headers: { Range: 'bytes=0-15' } });
      assert(pre.status === 206, `pre-logout stream failed ${pre.status}`);
      const lo = await api('POST', '/api/v1/auth/logout', { token: sess.access_token });
      assert(lo.status === 204 || lo.status === 200, `logout failed ${lo.status}`);
      const post = await api('GET', url2, { raw: true, headers: { Range: 'bytes=0-15' } });
      assert(post.status === 401, `stream token still works after issuing session logout: got ${post.status}`);
    }

    // Cover path traversal & cover headers.
    const trav = await api('GET', '/api/v1/covers/..%2f..%2f..%2fetc%2fpasswd', { raw: true });
    assert(trav.status === 400 || trav.status === 404, `cover traversal status ${trav.status} (must not normalize to SPA 200)`);
    assert(!trav.body.toString().includes('root:x:'), 'passwd content leaked!');
    const withCover = tracks.find((t) => t.cover_path);
    if (withCover) {
      const cv = await api('GET', `/api/v1/covers/${encodeURIComponent(withCover.cover_path)}`, { raw: true });
      assert(cv.status === 200 && (cv.headers.get('content-type') || '').startsWith('image/'), `cover fetch failed ${cv.status}`);
      assert((cv.headers.get('cache-control') || '').includes('immutable'), 'cover cache not immutable');
    }
    return { tracksCount: tracks.length, testedTrack: row.path };
  });

  await group('04 multi-user isolation, content validation & session revocation', async () => {
    const suffix = Date.now().toString(36).slice(-6);
    const uname = `verify_u_${suffix}`.slice(0, 32);
    const upass0 = 'InitPass-' + suffix + '!9x';
    const upass1 = 'NextPass-' + suffix + '!7z';
    const cr = await api('POST', '/api/v1/admin/users', { token: adminToken, body: { username: uname, password: upass0, display_name: 'Verify User', role: 'user' } });
    assert(cr.status === 201, `create user B failed ${cr.status}: ${cr.body}`);
    const userBId = cr.json.id;
    try {
      const ub = await login(uname, upass0, 'verify-user-b');
      const bTok = ub.access_token;
      // Admin private playlist + public playlist with share token.
      const plR = await api('POST', '/api/v1/playlists', { token: adminToken, body: { name: `Private-${suffix}`, is_public: false } });
      assert(plR.status === 201, `create playlist failed ${plR.status}`);
      const plId = plR.json.id;
      try {
        await api('POST', `/api/v1/playlists/${plId}/tracks`, { token: adminToken, body: { track_id: tracks[0].id } });
        const shareR = await api('POST', `/api/v1/playlists/${plId}/share`, { token: adminToken, body: { enable: true } });
        assert(shareR.status === 200 && shareR.json.share_token, 'share enable failed');
        // Disable share -> should disable token; also make public to test share_token hiding.
        const pubR = await api('PATCH', `/api/v1/playlists/${plId}`, { token: adminToken, body: { is_public: true } });
        assert(pubR.status === 200, 'make public failed');

        const bList = await api('GET', '/api/v1/playlists', { token: bTok });
        const seen = (bList.json.items || []).find((p) => p.id === plId);
        assert(seen && !seen.share_token, `non-owner saw share_token: ${JSON.stringify(seen)}`);
        const bGet = await api('GET', `/api/v1/playlists/${plId}`, { token: bTok });
        assert(bGet.status === 200 && !bGet.json.playlist?.share_token, `non-owner detail leaked share_token: ${bGet.status}`);
        // Non-owner mutations must be forbidden (403/404), never succeed.
        const muts = [
          await api('PATCH', `/api/v1/playlists/${plId}`, { token: bTok, body: { name: 'hacked' } }),
          await api('POST', `/api/v1/playlists/${plId}/tracks`, { token: bTok, body: { track_id: tracks[1] ? tracks[1].id : tracks[0].id } }),
          await api('PUT', `/api/v1/playlists/${plId}/reorder`, { token: bTok, body: { track_ids: [tracks[0].id] } }),
          await api('DELETE', `/api/v1/playlists/${plId}`, { token: bTok }),
        ];
        for (const m of muts) assert(m.status === 403 || m.status === 404, `non-owner mutation succeeded or wrong status: ${m.status}`);

        // Reorder invalid track IDs as owner -> 400.
        const badOrder = await api('PUT', `/api/v1/playlists/${plId}/reorder`, { token: adminToken, body: { track_ids: [crypto.randomUUID()] } });
        assert(badOrder.status === 400, `invalid reorder expected 400 got ${badOrder.status}`);
        // Bad lyrics format -> 400, not 500.
        const badLyr = await api('PUT', `/api/v1/tracks/${tracks[0].id}/lyrics`, { token: adminToken, body: { format: 'exe', content: 'bad' } });
        assert(badLyr.status === 400, `invalid lyrics format expected 400 got ${badLyr.status}: ${badLyr.body}`);
        // Negative history duration -> 400.
        const badHist = await api('POST', '/api/v1/history/played', { token: adminToken, body: { track_id: tracks[0].id, duration_played_ms: -50 } });
        assert(badHist.status === 400, `negative duration expected 400 got ${badHist.status}`);

        // Disable user B -> access tokens and login fail immediately; re-enable for next steps.
        const dis = await api('PATCH', `/api/v1/admin/users/${userBId}`, { token: adminToken, body: { is_active: false } });
        assert(dis.status === 200, `disable user failed ${dis.status}`);
        const meDis = await api('GET', '/api/v1/users/me', { token: bTok });
        assert(meDis.status === 401 || meDis.status === 403, `disabled user token still works: ${meDis.status}`);
        const en = await api('PATCH', `/api/v1/admin/users/${userBId}`, { token: adminToken, body: { is_active: true } });
        assert(en.status === 200, 're-enable user failed');

        // Change password revokes ALL sessions and old password stops working.
        const ub2 = await login(uname, upass0, 'password-change-test');
        const chg = await api('POST', '/api/v1/auth/change-password', { token: ub2.access_token, body: { current_password: upass0, new_password: upass1 } });
        assert(chg.status === 204 || chg.status === 200, `change password failed ${chg.status}`);
        const oldTok = await api('GET', '/api/v1/users/me', { token: ub2.access_token });
        assert(oldTok.status === 401, `session token still valid after password change: ${oldTok.status}`);
        await login(uname, upass1, 'login-new-password');
        const oldPass = await api('POST', '/api/v1/auth/login', { body: { username: uname, password: upass0 } });
        assert(oldPass.status === 401, `old password still works after change: ${oldPass.status}`);
      } finally {
        await api('DELETE', `/api/v1/playlists/${plId}`, { token: adminToken });
      }
    } finally {
      await api('DELETE', `/api/v1/admin/users/${userBId}`, { token: adminToken });
    }
    return { isolation: 'ok' };
  });

  await group('05 WebSocket origin checks, Nginx upgrade, targeted user events & no path leak', async () => {
    const tok = admin.access_token;
    const q = `/api/v1/ws?token=${encodeURIComponent(tok)}`;
    const same = await wsHandshakeRaw({ origin: BASE_URL, pathAndQuery: q });
    assert(same.code === 101, `same-origin WS handshake expected 101, got ${same.statusLine}`);
    const evil = await wsHandshakeRaw({ origin: 'https://evil.invalid', pathAndQuery: q });
    assert(evil.code === 403 || evil.code === 401 || evil.code === 400, `cross-site WS Origin should be rejected, got ${evil.statusLine}`);
    const spoofOrigin = await wsHandshakeRaw({ origin: 'https://evil.invalid', pathAndQuery: q });
    assert(spoofOrigin.code !== 101, 'spoofed Origin got 101');

    // Real browser WebSocket clients through Nginx for user A (admin) and user B (fresh user).
    const suffix = Date.now().toString(36).slice(-5);
    const uB = `wsu_${suffix}`;
    const pB = 'WsPass12345!' + suffix;
    const cr = await api('POST', '/api/v1/admin/users', { token: adminToken, body: { username: uB, password: pB, role: 'user' } });
    assert(cr.status === 201, `create ws user failed ${cr.status}`);
    const b = await login(uB, pB, 'ws-b');
    const browser = await chromium.launch(chromeLaunchOpts());
    try {
      const ctxA = await browser.newContext();
      const ctxB = await browser.newContext();
      const pA = await ctxA.newPage();
      const pBPage = await ctxB.newPage();
      await pA.goto(BASE_URL + '/login');
      await pBPage.goto(BASE_URL + '/login');
      await Promise.all([
        pA.evaluate((t) => new Promise((resolve, reject) => {
          const ws = new WebSocket(`${location.origin.replace('http', 'ws')}/api/v1/ws?token=${encodeURIComponent(t)}`);
          window.__wsA = { open: false, events: [] };
          ws.onopen = () => { window.__wsA.open = true; resolve(true); };
          ws.onerror = () => reject(new Error('WS A error'));
          ws.onmessage = (e) => { try { window.__wsA.events.push(JSON.parse(e.data)); } catch (_) {} };
          setTimeout(() => reject(new Error('WS A open timeout')), 8000);
        }), tok),
        pBPage.evaluate((t) => new Promise((resolve, reject) => {
          const ws = new WebSocket(`${location.origin.replace('http', 'ws')}/api/v1/ws?token=${encodeURIComponent(t)}`);
          window.__wsB = { open: false, events: [] };
          ws.onopen = () => { window.__wsB.open = true; resolve(true); };
          ws.onerror = () => reject(new Error('WS B error'));
          ws.onmessage = (e) => { try { window.__wsB.events.push(JSON.parse(e.data)); } catch (_) {} };
          setTimeout(() => reject(new Error('WS B open timeout')), 8000);
        }), b.access_token),
      ]);

      await api('POST', '/api/v1/favorites', { token: adminToken, body: { item_type: 'track', item_id: tracks[0].id } });
      await api('PATCH', '/api/v1/users/me', { token: adminToken, body: { settings: { ws_probe_marker: suffix } } });
      await api('POST', '/api/v1/admin/library/scan', { token: adminToken, body: {} }).catch(() => {});
      await new Promise((r) => setTimeout(r, 2500));

      const evA = await pA.evaluate(() => window.__wsA.events);
      const evB = await pBPage.evaluate(() => window.__wsB.events);
      assert(evA.some((e) => e.type === 'favorites.updated'), `user A did not receive own favorites.updated: ${JSON.stringify(evA.map((x) => x.type))}`);
      assert(evA.some((e) => e.type === 'user.settings.updated'), `user A did not receive own user.settings.updated: ${JSON.stringify(evA.map((x) => x.type))}`);
      assert(!evB.some((e) => e.type === 'favorites.updated' || e.type === 'user.settings.updated'),
        `cross-user WS event leak to user B: ${JSON.stringify(evB)}`);
      const rootEv = [...evA, ...evB].filter((e) => e.type === 'library.root.updated');
      for (const e of rootEv) assert(!e.payload || !('path' in e.payload), `library.root.updated leaked server path: ${JSON.stringify(e)}`);
      await api('DELETE', `/api/v1/favorites/track/${tracks[0].id}`, { token: adminToken });
      await api('PATCH', '/api/v1/users/me', { token: adminToken, body: { settings: { ws_probe_marker: null } } });
      return { aEvents: [...new Set(evA.map((e) => e.type))], bEvents: [...new Set(evB.map((e) => e.type))] };
    } finally {
      await browser.close();
      await api('DELETE', `/api/v1/admin/users/${cr.json.id}`, { token: adminToken });
    }
  });

  await group('06 Real browser prod UI, playback/seek, settings persistence, CSP & zero external requests', async () => {
    const browser = await chromium.launch({
      ...chromeLaunchOpts(),
      args: ['--no-sandbox', '--autoplay-policy=no-user-gesture-required'],
    });
    const external = [];
    const pageErrors = [];
    const cspErrors = [];
    const consoleErrors = [];
    try {
      const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
      const page = await ctx.newPage();
      page.on('request', (req) => {
        try {
          const u = new URL(req.url());
          if (!['127.0.0.1', 'localhost'].includes(u.hostname) && !u.protocol.startsWith('data') && !u.protocol.startsWith('blob')) {
            external.push(req.url());
          }
        } catch (_) {}
      });
      page.on('pageerror', (err) => pageErrors.push(String(err)));
      page.on('console', (m) => {
        const t = m.text();
        if (t.includes('Content Security Policy') || t.includes('Refused to')) cspErrors.push(t);
        if (m.type() === 'error') consoleErrors.push(t);
      });

      await page.goto(BASE_URL + '/login', { waitUntil: 'networkidle' });
      await page.fill('#username', ADMIN_USER);
      await page.fill('#password', ADMIN_PASS);
      await page.click('button[type="submit"]');
      await page.waitForURL(BASE_URL + '/', { timeout: 20000 });
      await page.waitForSelector('text=MusicBox', { timeout: 15000 });
      await page.waitForTimeout(1500);
      await page.screenshot({ path: path.join(SHOT_DIR, '01-home-desktop.png'), fullPage: false });

      // Library & album detail.
      await page.click('a.nav-link[href="/library"]');
      await page.waitForURL('**/library');
      await page.waitForTimeout(800);
      await page.screenshot({ path: path.join(SHOT_DIR, '02-library-desktop.png') });

      // Search.
      await page.click('a.nav-link[href="/search"]');
      await page.waitForURL('**/search');
      const searchInput = page.locator('input[type="search"], input[placeholder*="Search" i], input').first();
      const firstTitle = (tracks[0] && tracks[0].title) ? tracks[0].title : '';
      if (firstTitle) {
        await searchInput.fill(firstTitle.slice(0, Math.min(12, firstTitle.length)));
        await page.waitForTimeout(1200);
      }

      // Seed lyrics on a long track (prefer >65s to test >60s seek) so Lyrics view has content, then play from library.
      const playTrack = tracks.find((t) => (t.duration_ms || 0) > 65000) || tracks[0];
      const lrc = '[00:00.00]Release verification line one\n[00:03.00]Release verification line two\n[00:08.00]Release verification line three\n[00:20.00]Release verification line four\n';
      await api('PUT', `/api/v1/tracks/${playTrack.id}/lyrics`, { token: adminToken, body: { format: 'lrc', content: lrc, source: 'manual', language: 'en' } });

      await page.click('a.nav-link[href="/library"]');
      await page.waitForTimeout(1200);
      await page.getByRole('tab', { name: 'Tracks', exact: true }).click().catch(() => {});
      await page.waitForTimeout(800);
      const streamRespPromise = page.waitForResponse((r) => r.url().includes('/stream') && (r.status() === 200 || r.status() === 206), { timeout: 20000 });
      const playBtn = page.getByRole('button', { name: `Play ${playTrack.title}`, exact: true }).first();
      await playBtn.waitFor({ timeout: 10000 });
      await playBtn.click();
      const streamResp = await streamRespPromise;
      assert(streamResp.status() === 200 || streamResp.status() === 206, `playback stream status ${streamResp.status()}`);
      await page.getByRole('button', { name: /pause/i }).first().waitFor({ timeout: 15000 }).catch(() => {});

      // Verify time advances on bottom player (format m:ss before and after).
      const seekInput = page.locator('.bottom-player input[aria-label="Seek"], input[aria-label="Seek"]').first();
      await seekInput.waitFor({ timeout: 10000 });
      const t0 = await page.evaluate(() => {
        const spans = document.querySelectorAll('.bp-progress span');
        return spans.length ? spans[0].textContent : '';
      });
      await page.waitForTimeout(2500);
      const t1 = await page.evaluate(() => {
        const spans = document.querySelectorAll('.bp-progress span');
        return spans.length ? spans[0].textContent : '';
      });
      assert(t0 !== t1, `playback position did not advance (${t0} -> ${t1})`);

      // Seek past 60s on a long track (if duration > 65s, else to half).
      const maxVal = await seekInput.getAttribute('max');
      const dur = Number(maxVal || 0);
      const seekTarget = dur > 65 ? 62 : Math.max(1, Math.floor(dur / 2));
      await seekInput.evaluate((el, v) => {
        const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
        setter.call(el, String(v));
        el.dispatchEvent(new Event('input', { bubbles: true }));
        el.dispatchEvent(new Event('change', { bubbles: true }));
      }, seekTarget);
      await page.waitForTimeout(1200);
      const seekedPos = await page.evaluate(() => {
        const spans = document.querySelectorAll('.bp-progress span');
        return spans.length ? spans[0].textContent : '';
      });
      const parseClock = (s) => String(s || '').split(':').reduce((acc, part) => acc * 60 + Number(part || 0), 0);
      const seekedSec = parseClock(seekedPos);
      assert(seekedSec >= seekTarget - 3 && seekedSec <= seekTarget + 15, `Seek target ${seekTarget}s but position is ${seekedPos} (${seekedSec}s)`);
      log(`After seek target=${seekTarget}s UI position=${seekedPos}`);

      // Fullscreen player, lyrics, EQ preset.
      await page.click('button[aria-label="Fullscreen player"]');
      const fsDialog = page.getByRole('dialog', { name: /fullscreen player/i });
      await fsDialog.waitFor({ timeout: 10000 });
      await fsDialog.locator('.fs-header button').filter({ hasText: /^Lyrics$/ }).first().click();
      await page.waitForTimeout(700);
      await page.screenshot({ path: path.join(SHOT_DIR, '03-fullscreen-lyrics.png') });
      await fsDialog.locator('.fs-header button').filter({ hasText: /^Equalizer$/ }).first().click();
      await page.waitForTimeout(500);
      await page.screenshot({ path: path.join(SHOT_DIR, '04-fullscreen-eq.png') });
      await page.keyboard.press('Escape');
      await fsDialog.waitFor({ state: 'hidden', timeout: 5000 });

      // Admin views.
      await page.click('a.nav-link[href="/admin"]');
      await page.waitForURL('**/admin**');
      await page.waitForTimeout(1000);
      await page.screenshot({ path: path.join(SHOT_DIR, '05-admin-dashboard.png') });
      for (const sub of ['users', 'library', 'logs', 'settings']) {
        await page.goto(`${BASE_URL}/admin/${sub}`, { waitUntil: 'networkidle' }).catch(() => {});
        await page.waitForTimeout(500);
      }
      await page.screenshot({ path: path.join(SHOT_DIR, '06-admin-settings.png') });

      // Profile settings theme & volume persistence across reload.
      await page.goto(BASE_URL + '/profile', { waitUntil: 'networkidle' });
      const themeSelect = page.locator('#theme-select');
      if (await themeSelect.count()) {
        const before = await themeSelect.inputValue();
        const next = before === 'dark' ? 'light' : 'dark';
        await themeSelect.selectOption(next);
        await page.waitForTimeout(1500);
        await page.reload({ waitUntil: 'networkidle' });
        await page.waitForTimeout(800);
        const after = await page.locator('#theme-select').inputValue();
        assert(after === next, `theme setting did not persist after reload (${before}->${next}, got ${after})`);
        // Restore dark default.
        await page.locator('#theme-select').selectOption('dark');
      }

      // RBAC UI check for non-admin.
      const suffix = Date.now().toString(36).slice(-5);
      const uB = `rbac_${suffix}`;
      const pB = 'RbacPass1234!' + suffix;
      const created = await api('POST', '/api/v1/admin/users', { token: adminToken, body: { username: uB, password: pB, role: 'user' } });
      assert(created.status === 201, `create rbac user failed ${created.status}`);
      try {
        const ctxB = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        const pBPage = await ctxB.newPage();
        await pBPage.goto(BASE_URL + '/login');
        await pBPage.fill('#username', uB);
        await pBPage.fill('#password', pB);
        await pBPage.click('button[type="submit"]');
        await pBPage.waitForURL(BASE_URL + '/', { timeout: 15000 });
        assert(await pBPage.locator('a.nav-link[href="/admin"]').count() === 0, 'non-admin sees admin nav link');
        await pBPage.goto(BASE_URL + '/admin');
        await pBPage.waitForTimeout(1000);
        const bAuth = await login(uB, pB, 'rbac-api-check');
        const adminUsersApi = await pBPage.evaluate(async (tok) => {
          const r = await fetch('/api/v1/admin/users', { headers: { Authorization: 'Bearer ' + tok } });
          return r.status;
        }, bAuth.access_token);
        assert(adminUsersApi === 403 || adminUsersApi === 401, `non-admin admin API via browser got ${adminUsersApi}`);
        await ctxB.close();
      } finally {
        await api('DELETE', `/api/v1/admin/users/${created.json.id}`, { token: adminToken });
      }

      // Mobile layout overflow checks.
      const ctxM = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
      const pm = await ctxM.newPage();
      await pm.goto(BASE_URL + '/login');
      await pm.fill('#username', ADMIN_USER);
      await pm.fill('#password', ADMIN_PASS);
      await pm.click('button[type="submit"]');
      await pm.waitForURL(BASE_URL + '/', { timeout: 15000 });
      await pm.waitForTimeout(1000);
      for (const route of ['/', '/library', '/search', '/playlists', '/favorites', '/profile']) {
        await pm.goto(BASE_URL + route, { waitUntil: 'networkidle' }).catch(() => {});
        await pm.waitForTimeout(500);
        const dims = await pm.evaluate(() => ({ sw: document.documentElement.scrollWidth, iw: window.innerWidth }));
        assert(dims.sw <= dims.iw + 1, `horizontal overflow on mobile ${route}: scrollWidth=${dims.sw} innerWidth=${dims.iw}`);
      }
      await pm.screenshot({ path: path.join(SHOT_DIR, '07-mobile-profile.png') });
      await pm.goto(BASE_URL + '/', { waitUntil: 'networkidle' });
      await pm.screenshot({ path: path.join(SHOT_DIR, '08-mobile-home.png') });
      await ctxM.close();

      assert(external.length === 0, `External network requests detected (breaks offline-LAN!): ${external.slice(0, 10).join(', ')}`);
      assert(cspErrors.length === 0, `CSP violations in browser: ${cspErrors.slice(0, 5).join(' | ')}`);
      assert(pageErrors.length === 0, `Page errors: ${pageErrors.slice(0, 5).join(' | ')}`);
      assert(consoleErrors.length === 0, `Console errors: ${consoleErrors.slice(0, 5).join(' | ')}`);
      return { timeAdvanced: `${t0}->${t1}`, seekedTo: seekTarget, screenshots: fs.readdirSync(SHOT_DIR).length };
    } finally {
      await browser.close();
    }
  });

  await group('07 Nginx access logs do not leak stream tokens', async () => {
    const infoDir = info.compose_workdir || info.project_dir;
    const { execFileSync } = require('child_process');
    const runTry = (cmd, args) => execFileSync(cmd, args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], timeout: 20000 });
    let logs = '';
    const candidates = [];
    if (process.env.WEB_CONTAINER) {
      candidates.push(['podman', ['logs', process.env.WEB_CONTAINER, '--tail=500']]);
      candidates.push(['docker', ['logs', process.env.WEB_CONTAINER, '--tail=500']]);
    }
    if (info.compose_cmd) {
      candidates.push(['bash', ['-lc', `${info.compose_cmd} logs web --tail=500`]]);
    }
    for (const tool of ['docker', 'podman']) {
      try {
        const psArgs = ['ps', '--filter', 'label=com.docker.compose.service=web', '-q'];
        if (infoDir) {
          // Prefer current project label filter when discoverable via compose ps.
        }
        const out = runTry(tool, psArgs).trim().split('\n').filter(Boolean);
        for (const cid of out.slice(0, 3)) {
          candidates.push([tool, ['logs', cid, '--tail=500']]);
        }
      } catch (_) {}
    }
    let errMsg = '';
    for (const [cmd, args] of candidates) {
      try {
        const out = runTry(cmd, args);
        if (out && out.length > 0) { logs = out; break; }
      } catch (e) { errMsg = e.message; }
    }
    assert(logs.length > 0, `could not read Nginx web container logs (set WEB_CONTAINER=<name> or INFO_FILE with compose_cmd): ${errMsg.slice(0, 160)}`);
    const tokenLines = logs.split('\n').filter((l) => l.includes('token='));
    assert(tokenLines.length === 0, `Nginx logs leaked token query params (${tokenLines.length} lines): ${tokenLines[0]}`);
    return { logLinesChecked: logs.split('\n').filter(Boolean).length };
  });

  fs.writeFileSync(path.join(OUT_DIR, 'results.json'), JSON.stringify({ baseUrl: BASE_URL, durationMs: Date.now() - startedAll, results }, null, 2));
  const failed = results.filter((r) => !r.ok);
  log(`SUMMARY: ${results.length - failed.length}/${results.length} groups passed, ${failed.length} failed, total ${Date.now() - startedAll}ms`);
  process.exit(failed.length ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(2); });
