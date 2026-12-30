import type {
  AdminDashboardStats,
  AdminLogEntry,
  AdminTrackInfo,
  Album,
  ClientDownloadsConfig,
  ClientDownloadsUpdateRequest,
  Artist,
  AuthResult,
  Favorite,
  FavoriteType,
  HistoryEntry,
  LibraryRoot,
  LibraryStats,
  LRCLine,
  LyricsRecord,
  LyricsResponse,
  Page,
  Playlist,
  PlaylistTrackEntry,
  ScanError,
  ScanRun,
  SearchResult,
  Session,
  StreamToken,
  TopItem,
  Track,
  User,
} from './types';
import { localizeApiMessage } from '../utils/apiErrors';

const API_BASE = '/api/v1';
const ACCESS_KEY = 'musicbox.access_token';
const REFRESH_KEY = 'musicbox.refresh_token';
const USER_KEY = 'musicbox.user';
const DEFAULT_TIMEOUT_MS = 30_000;
const REFRESH_TIMEOUT_MS = 20_000;
const SCAN_TIMEOUT_MS = 30 * 60 * 1000; // Full-library scans can take many minutes.

export class ApiError extends Error {
  retryAfter?: number;

  constructor(
    public status: number,
    public code: string,
    message: string,
    public cause?: unknown,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

type StorageLike = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;

function tokenStore(): StorageLike {
  try {
    return window.localStorage;
  } catch {
    const mem = new Map<string, string>();
    return {
      getItem: (k) => mem.get(k) ?? null,
      setItem: (k, v) => void mem.set(k, v),
      removeItem: (k) => void mem.delete(k),
    };
  }
}

const store = tokenStore();

export const tokens = {
  get access() {
    return store.getItem(ACCESS_KEY);
  },
  set access(value: string | null) {
    const prev = store.getItem(ACCESS_KEY);
    if (value) store.setItem(ACCESS_KEY, value);
    else store.removeItem(ACCESS_KEY);
    if (prev !== (value ?? null) && typeof window !== 'undefined') {
      window.dispatchEvent(new Event('musicbox:tokens'));
    }
  },
  get refresh() {
    return store.getItem(REFRESH_KEY);
  },
  set refresh(value: string | null) {
    if (value) store.setItem(REFRESH_KEY, value);
    else store.removeItem(REFRESH_KEY);
  },
  get cachedUser(): User | null {
    const raw = store.getItem(USER_KEY);
    if (!raw) return null;
    try {
      return JSON.parse(raw) as User;
    } catch {
      return null;
    }
  },
  set cachedUser(value: User | null) {
    if (value) store.setItem(USER_KEY, JSON.stringify(value));
    else store.removeItem(USER_KEY);
  },
  clear() {
    store.removeItem(REFRESH_KEY);
    store.removeItem(USER_KEY);
    store.removeItem(ACCESS_KEY);
    if (typeof window !== 'undefined') {
      window.dispatchEvent(new Event('musicbox:tokens'));
    }
  },
};

export function authBearer(): string | undefined {
  return tokens.access ? `Bearer ${tokens.access}` : undefined;
}

export function parseRetryAfter(value: string | null): number | undefined {
  if (!value) return undefined;
  const seconds = Number(value);
  if (Number.isFinite(seconds) && seconds >= 0) return Math.min(seconds, 300);
  const date = Date.parse(value);
  if (Number.isFinite(date)) return Math.max(0, Math.min(300, (date - Date.now()) / 1000));
  return undefined;
}

let refreshInFlight: Promise<AuthResult | null> | null = null;

/**
 * Single-flight refresh against /auth/refresh. Never calls request() (so it cannot
 * recurse on 401). Only clears credentials on definitive 401/403 session rejection,
 * never on transient network/5xx failures, and only if the refresh token is unchanged.
 */
export function refreshSession(): Promise<AuthResult | null> {
  if (refreshInFlight) return refreshInFlight;
  const rt = tokens.refresh;
  if (!rt) return Promise.resolve(null);

  refreshInFlight = (async () => {
    const controller = new AbortController();
    const timer = window.setTimeout(() => controller.abort(), REFRESH_TIMEOUT_MS);
    let res: Response;
    try {
      res = await fetch(`${API_BASE}/auth/refresh`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ refresh_token: rt }),
        signal: controller.signal,
      });
    } catch {
      // Network failure or timeout: keep tokens so offline blips don't log the user out.
      return null;
    } finally {
      window.clearTimeout(timer);
    }

    if (!res.ok) {
      if ((res.status === 401 || res.status === 403) && tokens.refresh === rt) {
        tokens.clear();
      }
      return null;
    }

    try {
      const result = (await res.json()) as AuthResult;
      if (!result?.access_token || !result?.refresh_token) return null;
      // Avoid clobbering a newer session that logged in while refresh was in flight.
      if (tokens.refresh !== rt) return null;
      tokens.access = result.access_token;
      tokens.refresh = result.refresh_token;
      if (result.user) tokens.cachedUser = result.user;
      return result;
    } catch {
      return null;
    }
  })().finally(() => {
    refreshInFlight = null;
  });

  return refreshInFlight;
}

export interface RequestOptions {
  method?: string;
  body?: unknown;
  rawBody?: string;
  contentType?: string;
  signal?: AbortSignal;
  auth?: boolean;
  /** Client-side timeout in ms; defaults to 30s. Pass 0 to disable. */
  timeoutMs?: number;
  responseType?: 'auto' | 'text';
}

function isPublicAuthPath(path: string): boolean {
  return (
    path.startsWith('/auth/login') ||
    path.startsWith('/auth/register') ||
    path.startsWith('/auth/refresh')
  );
}

function makeSignal(external: AbortSignal | undefined, timeoutMs: number) {
  if (!timeoutMs || timeoutMs <= 0) return { signal: external, cleanup: () => undefined, timedOut: () => false };
  const controller = new AbortController();
  let timedOut = false;
  const onAbort = () => controller.abort(external?.reason);
  if (external) {
    if (external.aborted) controller.abort(external.reason);
    else external.addEventListener('abort', onAbort, { once: true });
  }
  const timer = window.setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, timeoutMs);
  return {
    signal: controller.signal,
    cleanup: () => {
      window.clearTimeout(timer);
      external?.removeEventListener('abort', onAbort);
    },
    timedOut: () => timedOut,
  };
}

async function doFetch(
  path: string,
  opts: RequestOptions,
  bearer: string | undefined,
  signal: AbortSignal | undefined,
): Promise<Response> {
  const { method = 'GET', body, rawBody, contentType, auth = true } = opts;
  const headers: Record<string, string> = {};
  if (auth && bearer) headers.Authorization = bearer;
  if (contentType) headers['Content-Type'] = contentType;
  else if (body !== undefined) headers['Content-Type'] = 'application/json';

  const payload = rawBody !== undefined ? rawBody : body !== undefined ? JSON.stringify(body) : undefined;
  try {
    return await fetch(`${API_BASE}${path}`, { method, headers, body: payload, signal });
  } catch (err) {
    if ((err as Error | undefined)?.name === 'AbortError') throw err;
    throw new ApiError(0, 'network_error', localizeApiMessage('network_error', 0), err);
  }
}

async function parseErrorResponse(res: Response, retryAfter?: number): Promise<{ code: string; message: string }> {
  let code = 'request_failed';
  let rawMessage = '';
  try {
    const text = await res.text();
    const ct = res.headers.get('content-type') ?? '';
    if (text && (ct.includes('json') || text.trimStart().startsWith('{'))) {
      const data = JSON.parse(text) as {
        error?: { code?: string; message?: string } | string;
        message?: string;
      };
      if (data && typeof data === 'object') {
        if (data.error && typeof data.error === 'object') {
          code = data.error.code || code;
          rawMessage = data.error.message || '';
        } else if (typeof data.error === 'string') {
          rawMessage = data.error;
        } else if (typeof data.message === 'string') {
          rawMessage = data.message;
        }
      }
    }
  } catch {
    // Non-JSON (e.g. Nginx HTML 502/413 page) -> localized status fallback below.
  }
  return { code, message: localizeApiMessage(code, res.status, rawMessage, retryAfter) };
}

export async function request<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const { signal: externalSignal, auth = true, timeoutMs = DEFAULT_TIMEOUT_MS, responseType = 'auto' } = opts;
  const canRefresh = auth && !isPublicAuthPath(path);
  const initialToken = tokens.access;
  const sig = makeSignal(externalSignal, timeoutMs);
  try {
    let res = await doFetch(path, opts, auth ? authBearer() : undefined, sig.signal);
    const hadRefreshToken = Boolean(tokens.refresh);
    let refreshedOk = false;

    if (res.status === 401 && canRefresh && tokens.refresh) {
      const refreshed = await refreshSession();
      refreshedOk = Boolean(refreshed);
      if (refreshed && !sig.signal?.aborted) {
        res = await doFetch(path, opts, `Bearer ${refreshed.access_token}`, sig.signal);
      }
    }

    if (!res.ok) {
      const retryAfter = parseRetryAfter(res.headers.get('retry-after'));
      const { code, message } = await parseErrorResponse(res, retryAfter);
      // Clear tokens only when: no refresh token existed for a 401 authenticated call,
      // OR refresh succeeded and the retried request still got 401.
      // If refresh failed transiently (network/5xx) we never wipe tokens here; if refresh
      // failed with definitive 401/403, refreshSession already cleared tokens itself.
      const definitiveSessionFailure = !hadRefreshToken || refreshedOk;
      if (
        res.status === 401 &&
        canRefresh &&
        definitiveSessionFailure &&
        // 401 on change-password means wrong current password, not a dead session.
        !path.startsWith('/auth/change-password') &&
        // Don't let a late 401 from an old session wipe credentials for a newly logged-in user.
        (tokens.access === initialToken || tokens.access === null)
      ) {
        tokens.clear();
      }
      const err = new ApiError(res.status, code, message);
      err.retryAfter = retryAfter;
      throw err;
    }

    if (res.status === 204 || res.status === 205) return undefined as T;
    const text = await res.text();
    if (responseType === 'text') return text as unknown as T;
    const ct = res.headers.get('content-type') ?? '';
    if (!text) return undefined as T;
    if (ct.includes('application/json') || text.trimStart().startsWith('{') || text.trimStart().startsWith('[')) {
      try {
        return JSON.parse(text) as T;
      } catch {
        throw new ApiError(res.status, 'invalid_response', localizeApiMessage('invalid_response', res.status));
      }
    }
    return text as unknown as T;
  } catch (err) {
    if (sig.timedOut()) {
      throw new ApiError(0, 'timeout', localizeApiMessage('timeout', 0), err);
    }
    throw err;
  } finally {
    sig.cleanup();
  }
}

function qs(params: Record<string, string | number | undefined | null>): string {
  const search = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') search.set(k, String(v));
  }
  const s = search.toString();
  return s ? `?${s}` : '';
}

function normalizePlaylistTrack(raw: PlaylistTrackEntry): Track {
  const id = String(raw.id ?? raw.track_id ?? '');
  return {
    id,
    title: raw.title ?? '',
    artist: raw.artist ?? '',
    album: raw.album ?? '',
    album_artist: raw.album_artist ?? raw.artist ?? '',
    genre: raw.genre ?? '',
    duration_ms: raw.duration_ms ?? 0,
    codec: (raw.codec as string) ?? '',
    format: (raw.format as string) ?? '',
    cover_path: raw.cover_path,
    added_at: (raw.added_at as string) ?? '',
  };
}

export interface FilePathOutcome {
  path: string;
  action: 'added' | 'updated' | 'missing' | 'unchanged' | 'skipped' | 'error' | string;
  track_id?: string;
  error?: string;
}

export interface DuplicateTrack {
  id: string;
  title: string;
  artist: string;
  album: string;
  path: string;
  duration_ms: number;
  file_size: number;
  isrc?: string;
}

export interface DuplicateGroup {
  key: string;
  kind: 'isrc' | 'metadata' | string;
  items: DuplicateTrack[];
}

export interface DuplicateReport {
  by_isrc: DuplicateGroup[];
  by_metadata: DuplicateGroup[];
}

export interface TrackMetadataPatch {
  title?: string;
  artist?: string;
  album?: string;
  album_artist?: string;
  genre?: string;
  year?: number;
  track_number?: number;
  disc_number?: number;
}

export const api = {
  // Auth
  login: (username: string, password: string, deviceName = 'Web') =>
    request<AuthResult>('/auth/login', {
      method: 'POST',
      auth: false,
      body: { username, password, device_name: deviceName },
    }),
  register: (username: string, password: string, displayName: string, deviceName = 'Web') =>
    request<AuthResult>('/auth/register', {
      method: 'POST',
      auth: false,
      body: { username, password, display_name: displayName, device_name: deviceName },
    }),
  logout: () => request<void>('/auth/logout', { method: 'POST', timeoutMs: 10_000 }),
  changePassword: (currentPassword: string, newPassword: string) =>
    request<void>('/auth/change-password', {
      method: 'POST',
      body: { current_password: currentPassword, new_password: newPassword },
    }),

  // Me & sessions
  getMe: () => request<User>('/users/me'),
  updateMe: (patch: { display_name?: string; settings?: Record<string, unknown> }) =>
    request<User>('/users/me', { method: 'PATCH', body: patch }),
  mySessions: () => request<{ items: Session[] }>('/users/me/sessions'),
  revokeMySession: (id: string) => request<void>(`/users/me/sessions/${id}`, { method: 'DELETE' }),

  // Admin
  adminStats: () => request<AdminDashboardStats>('/admin/stats'),
  adminSettings: () => request<Record<string, unknown>>('/admin/settings'),
  clientDownloads: () => request<ClientDownloadsConfig>('/client-downloads'),
  adminUpdateClientDownloads: (body: ClientDownloadsUpdateRequest) =>
    request<ClientDownloadsConfig>('/admin/client-downloads', { method: 'PUT', body }),
  adminLogs: (limit = 200) => request<{ items: AdminLogEntry[] }>(`/admin/logs${qs({ limit })}`),
  adminListUsers: (limit = 100, cursor = '') => request<Page<User>>(`/admin/users${qs({ limit, cursor: cursor || undefined })}`),
  adminCreateUser: (body: { username: string; password: string; display_name?: string; role?: 'admin' | 'user' }) =>
    request<User>('/admin/users', { method: 'POST', body }),
  adminUpdateUser: (id: string, body: { display_name?: string; role?: 'admin' | 'user'; is_active?: boolean }) =>
    request<User>(`/admin/users/${id}`, { method: 'PATCH', body }),
  adminDeleteUser: (id: string) => request<void>(`/admin/users/${id}`, { method: 'DELETE' }),
  adminResetPassword: (id: string, newPassword: string) =>
    request<void>(`/admin/users/${id}/reset-password`, { method: 'POST', body: { new_password: newPassword } }),
  adminSessions: () => request<{ items: Array<Session & { username?: string }> }>('/admin/sessions'),
  adminRevokeSession: (id: string) => request<void>(`/admin/sessions/${id}`, { method: 'DELETE' }),
  adminRoots: () => request<{ items: LibraryRoot[] }>('/admin/library/roots'),
  adminCreateRoot: (body: { path: string; label?: string; is_enabled?: boolean }) =>
    request<LibraryRoot>('/admin/library/roots', { method: 'POST', body }),
  adminUpdateRoot: (id: string, body: { label?: string; is_enabled?: boolean }) =>
    request<LibraryRoot>(`/admin/library/roots/${id}`, { method: 'PATCH', body }),
  adminDeleteRoot: (id: string) => request<void>(`/admin/library/roots/${id}`, { method: 'DELETE' }),
  adminTriggerScan: (rootId?: string) =>
    request<{ status: string; summary: unknown }>('/admin/library/scan', {
      method: 'POST',
      body: rootId ? { root_id: rootId } : {},
      timeoutMs: SCAN_TIMEOUT_MS,
    }),
  adminScanStatus: () => request<{ running: boolean; last_run: ScanRun | null; watch_mode?: string }>('/admin/library/scan/status'),
  adminScanRuns: (limit = 50) => request<{ items: ScanRun[] }>(`/admin/library/scan/runs${qs({ limit })}`),
  adminScanErrors: (runId: string) => request<{ items: ScanError[] }>(`/admin/library/scan/runs/${runId}/errors`),
  adminLibraryStats: () => request<LibraryStats>('/admin/library/stats'),
  adminLibraryTracks: (limit = 100) => request<{ items: AdminTrackInfo[] }>(`/admin/library/tracks${qs({ limit })}`),
  adminOverrideMetadata: (trackId: string, patch: TrackMetadataPatch) =>
    request<AdminTrackInfo>(`/admin/library/tracks/${trackId}/metadata`, { method: 'PATCH', body: patch }),
  adminResetMetadata: (trackId: string) =>
    request<void>(`/admin/library/tracks/${trackId}/metadata`, { method: 'DELETE' }),
  adminReprocessFile: (body: { track_id?: string; root_id?: string; path?: string }) =>
    request<FilePathOutcome>('/admin/library/reprocess', { method: 'POST', body }),
  adminLibraryDuplicates: (limit = 50) =>
    request<DuplicateReport>(`/admin/library/duplicates${qs({ limit })}`),

  // Catalog
  listTracks: (params: Record<string, string | number | undefined> = {}, signal?: AbortSignal) =>
    request<Page<Track>>(`/tracks${qs(params)}`, { signal }),
  getTrack: (id: string) => request<Track>(`/tracks/${id}`),
  listAlbums: (params: Record<string, string | number | undefined> = {}, signal?: AbortSignal) =>
    request<Page<Album>>(`/albums${qs(params)}`, { signal }),
  getAlbum: (id: string) => request<{ album: Album; tracks: Track[] }>(`/albums/${id}`),
  listArtists: (params: Record<string, string | number | undefined> = {}, signal?: AbortSignal) =>
    request<Page<Artist>>(`/artists${qs(params)}`, { signal }),
  getArtist: (id: string) =>
    request<{ artist: Artist; albums: Album[]; tracks: Track[] }>(`/artists/${id}`),
  genres: () => request<{ items: string[] }>('/genres'),
  search: (q: string, limit = 20, signal?: AbortSignal) =>
    request<SearchResult>(`/search${qs({ q: q.trim().slice(0, 200), limit })}`, { signal, timeoutMs: 20_000 }),

  // Streaming
  streamToken: (trackId: string) => request<StreamToken>(`/tracks/${trackId}/stream-token`, { method: 'POST' }),
  getLyrics: (trackId: string) => request<LyricsResponse>(`/tracks/${trackId}/lyrics`),
  putLyrics: (trackId: string, body: { format: string; content: string; source?: string; language?: string }) =>
    request<LyricsRecord>(`/tracks/${trackId}/lyrics`, { method: 'PUT', body }),

  // Playlists
  listPlaylists: () => request<{ items: Playlist[] }>('/playlists'),
  createPlaylist: (body: { name: string; description?: string; is_public?: boolean }) =>
    request<Playlist>('/playlists', { method: 'POST', body }),
  getPlaylist: async (id: string) => {
    const res = await request<{ playlist: Playlist; tracks: PlaylistTrackEntry[] | Track[] | null }>(`/playlists/${id}`);
    const raw = res.tracks ?? [];
    return {
      playlist: res.playlist,
      tracks: raw.map((t) => normalizePlaylistTrack(t as PlaylistTrackEntry)),
    };
  },
  updatePlaylist: (id: string, body: { name?: string; description?: string; is_public?: boolean }) =>
    request<Playlist>(`/playlists/${id}`, { method: 'PATCH', body }),
  deletePlaylist: (id: string) => request<void>(`/playlists/${id}`, { method: 'DELETE' }),
  addPlaylistTrack: (id: string, trackId: string) =>
    request<void>(`/playlists/${id}/tracks`, { method: 'POST', body: { track_id: trackId } }),
  removePlaylistTrack: (id: string, trackId: string) =>
    request<void>(`/playlists/${id}/tracks/${trackId}`, { method: 'DELETE' }),
  reorderPlaylist: (id: string, trackIds: string[]) =>
    request<void>(`/playlists/${id}/reorder`, { method: 'PUT', body: { track_ids: trackIds } }),
  sharePlaylist: (id: string, enable: boolean) =>
    request<{ share_token: string | null }>(`/playlists/${id}/share`, { method: 'POST', body: { enable } }),
  importPlaylist: (id: string, m3u: string) =>
    request<{ added: number }>(`/playlists/${id}/import`, {
      method: 'POST',
      rawBody: m3u,
      contentType: 'text/plain',
    }),
  exportPlaylist: async (id: string, fallbackName = 'playlist'): Promise<{ filename: string; content: string }> => {
    const content = await request<string>(`/playlists/${id}/export`, { responseType: 'text' });
    const safeBase = fallbackName.replace(/[^\w .-]+/g, '_').trim() || 'playlist';
    return { filename: `${safeBase}.m3u8`, content };
  },
  exportPlaylistUrl: (id: string) => `${API_BASE}/playlists/${id}/export`,

  // Favorites, history, stats
  listFavorites: (type?: FavoriteType) =>
    request<{ items: Favorite[] }>(`/favorites${qs({ type })}`),
  addFavorite: (itemType: FavoriteType, itemId: string) =>
    request<void>('/favorites', { method: 'POST', body: { item_type: itemType, item_id: itemId } }),
  removeFavorite: (type: FavoriteType, id: string) =>
    request<void>(`/favorites/${type}/${id}`, { method: 'DELETE' }),
  history: (limit = 50) => request<{ items: HistoryEntry[] }>(`/history${qs({ limit })}`),
  clearHistory: () => request<void>('/history', { method: 'DELETE' }),
  recordPlay: (trackId: string, durationPlayedMS = 0, device = 'Web') =>
    request<void>('/history/played', {
      method: 'POST',
      body: { track_id: trackId, duration_played_ms: durationPlayedMS, device },
    }),
  topTracks: (period = 'all', limit = 20) =>
    request<{ items: TopItem[] }>(`/stats/top-tracks${qs({ period, limit })}`),
  topAlbums: (period = 'all', limit = 20) =>
    request<{ items: TopItem[] }>(`/stats/top-albums${qs({ period, limit })}`),
  topArtists: (period = 'all', limit = 20) =>
    request<{ items: TopItem[] }>(`/stats/top-artists${qs({ period, limit })}`),
};

/**
 * Lightweight stream probe (Range bytes=0-1 with Bearer header) used to diagnose
 * <audio> errors: distinguishes 503 transcoding_busy / stream_limit_reached from
 * codec failures that should fall back to MP3 transcoding.
 */
export async function probeStream(
  url: string,
  opts: { timeoutMs?: number } = {},
): Promise<{ status: number; code?: string; message?: string; retryAfter?: number }> {
  const controller = new AbortController();
  const timer = window.setTimeout(() => controller.abort(), opts.timeoutMs ?? 5000);
  try {
    const headers: Record<string, string> = { Range: 'bytes=0-1' };
    const bearer = authBearer();
    if (bearer) headers.Authorization = bearer;
    const res = await fetch(url, { method: 'GET', headers, signal: controller.signal });
    const retryAfter = parseRetryAfter(res.headers.get('retry-after'));
    if (res.status === 503 || res.status === 429 || !res.ok) {
      let code: string | undefined;
      let message: string | undefined;
      try {
        const data = (await res.json()) as { error?: { code?: string; message?: string } };
        code = data?.error?.code;
        message = data?.error?.message;
      } catch {
        await res.body?.cancel().catch(() => undefined);
      }
      return { status: res.status, code, message, retryAfter };
    }
    // Cancel body so the browser does not download audio during a diagnostic probe.
    await res.body?.cancel().catch(() => undefined);
    return { status: res.status };
  } catch {
    return { status: 0 };
  } finally {
    window.clearTimeout(timer);
  }
}

const COVER_NAME_RE = /^[a-fA-F0-9]{64}\.(?:jpg|jpeg|png|webp|gif)$/i;

export function coverUrl(coverPath?: string, size?: 's' | 'm' | 'l'): string | undefined {
  if (!coverPath || typeof coverPath !== 'string') return undefined;
  const trimmed = coverPath.trim();
  if (!trimmed || trimmed.startsWith('//') || /^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(trimmed)) return undefined;
  const name = trimmed.split(/[\\/]/).pop() ?? '';
  if (!COVER_NAME_RE.test(name)) return undefined;
  const base = `${API_BASE}/covers/${encodeURIComponent(name)}`;
  if (size === 's' || size === 'm' || size === 'l') return `${base}?size=${size}`;
  return base;
}

export function formatLyricsLines(content: string): LRCLine[] {
  const re = /\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]/g;
  const lines: LRCLine[] = [];
  for (const raw of content.split(/\r?\n/)) {
    const stamps = [...raw.matchAll(re)];
    if (!stamps.length) continue;
    const text = raw.replace(re, '').trim();
    for (const m of stamps) {
      let frac = 0;
      if (m[3]) frac = Number((m[3] + '000').slice(0, 3));
      lines.push({ time_ms: (Number(m[1]) * 60 + Number(m[2])) * 1000 + frac, text });
    }
  }
  return lines.sort((a, b) => a.time_ms - b.time_ms);
}
