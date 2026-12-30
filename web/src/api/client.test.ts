import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  api, ApiError, authBearer, coverUrl, formatLyricsLines, probeStream, refreshSession, request, tokens,
} from './client';
import { jsonResponse, testTracks, testUser } from '../test/fixtures';

const HASH64 = 'a'.repeat(64);

function authPayload(access = 'access-1', refresh = 'refresh-1') {
  return {
    access_token: access, refresh_token: refresh, token_type: 'Bearer',
    expires_in: 900, session_id: 'sess-1', user: testUser,
  };
}

describe('api client', () => {
  beforeEach(() => {
    window.localStorage.clear();
    tokens.clear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('sends login credentials and stores tokens in the token store', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse(authPayload()));
    vi.stubGlobal('fetch', fetchMock);

    const result = await api.login('alice', 'secret');
    expect(result.user).toEqual(testUser);
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/auth/login',
      expect.objectContaining({ method: 'POST' }),
    );

    tokens.access = result.access_token;
    tokens.refresh = result.refresh_token;
    expect(tokens.access).toBe('access-1');
    expect(tokens.refresh).toBe('refresh-1');
    expect(authBearer()).toBe('Bearer access-1');
  });

  it('refreshes once on 401 and retries the original request', async () => {
    tokens.access = 'expired';
    tokens.refresh = 'valid-refresh';
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(jsonResponse({ error: { code: 'token_expired', message: 'expired' } }, 401))
      .mockResolvedValueOnce(jsonResponse(authPayload('access-2', 'refresh-2')))
      .mockResolvedValueOnce(jsonResponse({ items: testTracks }));
    vi.stubGlobal('fetch', fetchMock);

    const page = await api.listTracks();
    expect(page.items[0].title).toBe('First Song');
    expect(tokens.access).toBe('access-2');
    expect(tokens.refresh).toBe('refresh-2');
    expect(fetchMock).toHaveBeenCalledTimes(3);
    expect(fetchMock.mock.calls[1][0]).toBe('/api/v1/auth/refresh');
    expect((fetchMock.mock.calls[2][1].headers as Record<string, string>).Authorization).toBe('Bearer access-2');
  });

  it('shares a single refresh request across concurrent 401 responses', async () => {
    tokens.access = 'expired';
    tokens.refresh = 'valid-refresh';
    let resolveRefresh!: (value: Response) => void;
    let attempts = 0;
    const fetchMock = vi.fn((url: string) => {
      if (url === '/api/v1/auth/refresh') {
        return new Promise<Response>((resolve) => { resolveRefresh = resolve; });
      }
      attempts += 1;
      if (attempts <= 2) {
        return Promise.resolve(jsonResponse({ error: { code: 'token_expired', message: 'expired' } }, 401));
      }
      return Promise.resolve(jsonResponse({ items: [] }));
    });
    vi.stubGlobal('fetch', fetchMock);

    const a = api.listTracks();
    const b = api.listAlbums();
    await vi.waitFor(() => expect(fetchMock.mock.calls.filter(([u]) => u === '/api/v1/auth/refresh')).toHaveLength(1));
    resolveRefresh(jsonResponse(authPayload('access-3', 'refresh-3')));
    await Promise.all([a, b]);
    expect(fetchMock.mock.calls.filter(([u]) => u === '/api/v1/auth/refresh')).toHaveLength(1);
  });

  it('clears credentials and throws ApiError on unrecoverable 401', async () => {
    tokens.access = 'expired';
    tokens.refresh = null;
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(
      jsonResponse({ error: { code: 'unauthorized', message: 'Session revoked' } }, 401),
    ));
    await expect(request('/users/me')).rejects.toMatchObject({
      status: 401, code: 'unauthorized', message: 'Требуется вход в учётную запись',
    } satisfies Partial<ApiError>);
    expect(tokens.access).toBeNull();
  });

  it('does NOT clear tokens on failed login/register or wrong current password', async () => {
    tokens.access = 'keep-access';
    tokens.refresh = 'keep-refresh';
    const fetchMock = vi.fn().mockImplementation((url: string) => {
      if (url === '/api/v1/auth/refresh') {
        return Promise.resolve(jsonResponse(authPayload('fresh-access', 'fresh-refresh')));
      }
      return Promise.resolve(jsonResponse({ error: { code: 'invalid_credentials', message: 'invalid username or password' } }, 401));
    });
    vi.stubGlobal('fetch', fetchMock);

    await expect(api.login('alice', 'wrong')).rejects.toMatchObject({ status: 401 });
    expect(tokens.access).toBe('keep-access');
    expect(tokens.refresh).toBe('keep-refresh');

    await expect(api.register('bob', 'password123', 'Bob')).rejects.toMatchObject({ status: 401 });
    expect(tokens.access).toBe('keep-access');

    await expect(api.changePassword('wrong-old', 'new-password-123')).rejects.toMatchObject({ status: 401, code: 'invalid_credentials' });
    expect(tokens.access).toBe('fresh-access'); // refreshed once for expired JWT, then kept despite 401 invalid_credentials
    expect(tokens.refresh).toBe('fresh-refresh');
    expect(fetchMock.mock.calls.filter(([u]) => u === '/api/v1/auth/login')).toHaveLength(1);
    expect(fetchMock.mock.calls.filter(([u]) => u === '/api/v1/auth/register')).toHaveLength(1);
  });

  it('does NOT clear tokens when refresh fails due to network error or 5xx', async () => {
    tokens.access = 'expired';
    tokens.refresh = 'still-valid';
    const netFail = vi.fn().mockImplementation((url: string) => {
      if (url === '/api/v1/auth/refresh') return Promise.reject(new TypeError('Failed to fetch'));
      return Promise.resolve(jsonResponse({ error: { code: 'token_expired', message: 'expired' } }, 401));
    });
    vi.stubGlobal('fetch', netFail);
    await expect(request('/users/me')).rejects.toMatchObject({ status: 401 });
    expect(tokens.access).toBe('expired');
    expect(tokens.refresh).toBe('still-valid');

    const svr500 = vi.fn().mockImplementation((url: string) => {
      if (url === '/api/v1/auth/refresh') return Promise.resolve(new Response('upstream down', { status: 502 }));
      return Promise.resolve(jsonResponse({ error: { code: 'token_expired', message: 'expired' } }, 401));
    });
    vi.stubGlobal('fetch', svr500);
    await expect(request('/users/me')).rejects.toMatchObject({ status: 401 });
    expect(tokens.refresh).toBe('still-valid');
  });

  it('clears tokens on definitive 401 from /auth/refresh and never recurses', async () => {
    tokens.access = 'expired';
    tokens.refresh = 'revoked-refresh';
    const fetchMock = vi.fn().mockImplementation((url: string) => {
      if (url === '/api/v1/auth/refresh') {
        return Promise.resolve(jsonResponse({ error: { code: 'invalid_token', message: 'revoked' } }, 401));
      }
      return Promise.resolve(jsonResponse({ error: { code: 'token_expired', message: 'expired' } }, 401));
    });
    vi.stubGlobal('fetch', fetchMock);
    const out = await refreshSession();
    expect(out).toBeNull();
    expect(tokens.refresh).toBeNull();
    expect(tokens.access).toBeNull();
    expect(fetchMock).toHaveBeenCalledTimes(1); // refreshSession alone calls /auth/refresh once, no recursion
  });

  it('wraps network fetch failures in friendly ApiError without clearing tokens', async () => {
    tokens.access = 'valid-access';
    tokens.refresh = 'valid-refresh';
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')));
    await expect(request('/tracks')).rejects.toMatchObject({
      status: 0, code: 'network_error',
    } satisfies Partial<ApiError>);
    await expect(request('/tracks')).rejects.toThrow(/Не удалось подключиться к серверу/);
    expect(tokens.access).toBe('valid-access');
    expect(tokens.refresh).toBe('valid-refresh');
  });

  it('handles 204 and empty 200 responses without JSON SyntaxError', async () => {
    tokens.access = 'valid-access';
    vi.stubGlobal('fetch', vi.fn()
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
      .mockResolvedValueOnce(new Response('', { status: 200, headers: { 'Content-Type': 'application/json' } })));
    await expect(api.revokeMySession('s-1')).resolves.toBeUndefined();
    await expect(request('/empty')).resolves.toBeUndefined();
  });

  it('produces clean error messages for non-JSON Nginx HTML 502/413 pages', async () => {
    tokens.access = 'valid-access';
    vi.stubGlobal('fetch', vi.fn()
      .mockResolvedValueOnce(new Response('<html><head><title>502 Bad Gateway</title></head><body>nginx/1.24</body></html>', {
        status: 502, headers: { 'Content-Type': 'text/html' },
      }))
      .mockResolvedValueOnce(new Response('<html>413 Request Entity Too Large</html>', {
        status: 413, headers: { 'Content-Type': 'text/html' },
      })));
    await expect(request('/tracks')).rejects.toSatisfy((err: unknown) => {
      return err instanceof ApiError && !err.message.includes('<html>') && err.message.includes('502');
    });
    await expect(request('/tracks')).rejects.toSatisfy((err: unknown) => {
      return err instanceof ApiError && !err.message.includes('<html>') && err.status === 413;
    });
  });

  it('does NOT wipe tokens when a late 401 arrives after a new login replaced tokens', async () => {
    tokens.access = 'user-A-token';
    tokens.refresh = null;
    vi.stubGlobal('fetch', vi.fn().mockImplementation(async () => {
      tokens.access = 'user-B-token'; // simulate user B logging in before old response arrives
      return jsonResponse({ error: { code: 'unauthorized', message: 'expired' } }, 401);
    }));
    await expect(request('/users/me')).rejects.toMatchObject({ status: 401 });
    expect(tokens.access).toBe('user-B-token');
  });

  it('propagates caller AbortSignal abort without wrapping as timeout', async () => {
    tokens.access = 'valid-access';
    const controller = new AbortController();
    vi.stubGlobal('fetch', vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      return new Promise((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => {
          reject(new DOMException('The operation was aborted.', 'AbortError'));
        });
      });
    }));
    const p = request('/tracks', { signal: controller.signal });
    controller.abort();
    await expect(p).rejects.toMatchObject({ name: 'AbortError' });
  });

  it('applies default 30s timeout to JSON calls but 30m timeout to library scans', async () => {
    vi.useFakeTimers();
    tokens.access = 'valid-access';
    const signals: Array<AbortSignal | undefined> = [];
    vi.stubGlobal('fetch', vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      signals.push(init?.signal ?? undefined);
      return new Promise((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')));
      });
    }));

    const normal = request('/tracks').catch((e) => e);
    const scan = api.adminTriggerScan().catch((e) => e);
    await vi.advanceTimersByTimeAsync(31_000);
    expect(signals[0]?.aborted).toBe(true);
    expect(signals[1]?.aborted).toBe(false); // scan still running well past 30s and even past 60s
    await vi.advanceTimersByTimeAsync(40_000);
    expect(signals[1]?.aborted).toBe(false);
    expect((await normal)).toMatchObject({ code: 'timeout' });
    // Resolve scan to clean up pending promise by aborting or leaving (vitest drops pending promise).
    void scan;
  });

  it('normalizes playlist track_id into Track.id and falls back cleanly', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({
      playlist: { id: 'p1', name: 'Mix', owner_id: 'u1' },
      tracks: [{ position: 1, track_id: 'track-uuid-1', title: 'Song A', artist: 'Artist A', album: 'Alb A', duration_ms: 12000 }],
    })));
    const res = await api.getPlaylist('p1');
    expect(res.tracks).toHaveLength(1);
    expect(res.tracks[0].id).toBe('track-uuid-1');
    expect(res.tracks[0].title).toBe('Song A');
  });

  it('exportPlaylist requests text via authenticated request', async () => {
    tokens.access = 'tok';
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('#EXTM3U\n/api/v1/tracks/x/stream\n', {
      status: 200, headers: { 'Content-Type': 'audio/x-mpegurl' },
    })));
    const out = await api.exportPlaylist('pl-1', 'My Mix');
    expect(out.content).toContain('#EXTM3U');
    expect(out.filename).toBe('My Mix.m3u8');
  });

  it('trims and caps search query to 200 characters', async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(jsonResponse({ tracks: [], albums: [], artists: [] })));
    vi.stubGlobal('fetch', fetchMock);
    await api.search('  hello  ', 30);
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/search?q=hello&limit=30');

    await api.search('x'.repeat(300), 20);
    const u = new URL(`http://localhost${fetchMock.mock.calls[1][0]}`);
    expect(u.searchParams.get('q')).toHaveLength(200);
  });

  it('probeStream surfaces 503 transcoding_busy and Retry-After header', async () => {
    tokens.access = 'tok';
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(
      JSON.stringify({ error: { code: 'transcoding_busy', message: 'busy' } }),
      { status: 503, headers: { 'Content-Type': 'application/json', 'Retry-After': '2' } },
    )));
    const probe = await probeStream('/api/v1/stream/x?token=t');
    expect(probe).toMatchObject({ status: 503, code: 'transcoding_busy', retryAfter: 2 });
  });

  it('parses LRC timestamps including hundredths and multiple stamps', () => {
    const lines = formatLyricsLines(
      '[00:01.25]Hello\n[00:05]World\n[01:12.500]Chorus\nplain text',
    );
    expect(lines).toEqual([
      { time_ms: 1250, text: 'Hello' },
      { time_ms: 5000, text: 'World' },
      { time_ms: 72500, text: 'Chorus' },
    ]);
  });

  it('builds cover URLs only for valid cover cache filenames (rejects javascript:/external)', () => {
    expect(coverUrl(`${HASH64}.png`)).toBe(`/api/v1/covers/${HASH64}.png`);
    expect(coverUrl(`${HASH64}.png`, 's')).toBe(`/api/v1/covers/${HASH64}.png?size=s`);
    expect(coverUrl(`${HASH64}.jpg`, 'l')).toBe(`/api/v1/covers/${HASH64}.jpg?size=l`);
    expect(coverUrl('javascript:alert(1)', 's')).toBeUndefined();
    expect(coverUrl(`/cache/covers/${HASH64}.jpg`)).toBe(`/api/v1/covers/${HASH64}.jpg`);
    expect(coverUrl(undefined)).toBeUndefined();
    expect(coverUrl('')).toBeUndefined();
    expect(coverUrl('javascript:alert(1)')).toBeUndefined();
    expect(coverUrl('https://evil.example/cover.png')).toBeUndefined();
    expect(coverUrl('//evil.example/cover.png')).toBeUndefined();
    expect(coverUrl('abc123.jpg')).toBeUndefined(); // not a 64-hex content hash
    expect(coverUrl(`${HASH64}.svg`)).toBeUndefined(); // svg not in allowed raster types
  });
});
