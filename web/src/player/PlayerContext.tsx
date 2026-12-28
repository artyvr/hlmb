import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { api, ApiError, coverUrl, formatLyricsLines, probeStream, tokens } from '../api/client';
import type { FavoriteType, LRCLine, LyricsResponse, Track } from '../api/types';
import { useAuth } from '../auth/AuthContext';
import { AudioEngine } from './audioEngine';
import {
  CROSSFADE_MAX_SECONDS,
  effectiveCrossfadeDuration,
  normalizeCrossfadeSeconds,
  shouldCrossfade,
} from './crossfade';
import { defaultEQ, loadEQ, normalizeEQ, presetEQ, saveEQ, type EQState } from './eq';
import {
  normalizeReplayGainMode,
  replayGainMultiplierForTrack,
  type ReplayGainMode,
} from './replaygain';
import { subscribeRefresh } from '../ws/useEvents';

export type RepeatMode = 'off' | 'all' | 'one';
export type StreamQuality = 'original' | 'mp3' | 'aac' | 'opus';

export interface PlayerContextValue {
  queue: Track[];
  currentTrack: Track | null;
  currentIndex: number;
  playing: boolean;
  currentTime: number;
  duration: number;
  volume: number;
  muted: boolean;
  shuffle: boolean;
  repeat: RepeatMode;
  quality: StreamQuality;
  eq: EQState;
  fullscreen: boolean;
  lyricsFontSize: number;
  crossfadeSeconds: number;
  replaygainMode: ReplayGainMode;
  favoriteIds: Set<string>;
  lyrics: LyricsResponse | null;
  loadingStream: boolean;
  error: string | null;
  playTracks: (tracks: Track[], startIndex?: number) => void;
  playTrack: (track: Track) => void;
  togglePlay: () => void;
  next: (auto?: boolean) => void;
  prev: () => void;
  seek: (seconds: number) => void;
  setVolume: (volume: number) => void;
  toggleMute: () => void;
  toggleShuffle: () => void;
  cycleRepeat: () => void;
  addToQueue: (tracks: Track[]) => void;
  removeFromQueue: (index: number) => void;
  clearQueue: () => void;
  playAtIndex: (index: number) => void;
  setQuality: (quality: StreamQuality) => void;
  setEQ: (eq: EQState) => void;
  setEQBand: (index: number, value: number) => void;
  toggleEQ: () => void;
  applyEQPreset: (name: string) => void;
  setFullscreen: (open: boolean) => void;
  setLyricsFontSize: (size: number) => void;
  setCrossfadeSeconds: (seconds: number) => void;
  setReplaygainMode: (mode: ReplayGainMode) => void;
  isFavorite: (type: FavoriteType, id: string) => boolean;
  toggleFavorite: (type: FavoriteType, id: string) => Promise<void>;
  refreshFavorites: () => Promise<void>;
  saveLyrics: (trackId: string, content: string, format?: string) => Promise<void>;
  activeLyricLine: (lines?: LRCLine[]) => number;
  clearError: () => void;
}

const PlayerContext = createContext<PlayerContextValue | null>(null);
const PLAYER_KEY = 'musicbox.player';
const LEGACY_FAVORITE_KEY = 'musicbox.favorites';
const SETTINGS_DEBOUNCE_MS = 450;
const SETTINGS_KEYS = [
  'volume', 'eq', 'quality', 'lyrics_font_size', 'crossfade_seconds', 'replaygain_mode',
] as const;

type SettingKey = (typeof SETTINGS_KEYS)[number];

interface PersistedPlayer {
  queue?: Track[];
  index?: number;
  trackId?: string;
  currentTime?: number;
  volume?: number;
  shuffle?: boolean;
  repeat?: RepeatMode;
  quality?: StreamQuality;
  lyricsFontSize?: number;
  crossfadeSeconds?: number;
  replaygainMode?: ReplayGainMode;
}

interface PlayerPrefs {
  volume: number;
  eq: EQState;
  quality: StreamQuality;
  lyrics_font_size: number;
  crossfade_seconds: number;
  replaygain_mode: ReplayGainMode;
}

const clamp = (v: number, min: number, max: number) => Math.max(min, Math.min(max, v));

function isStreamQuality(v: unknown): v is StreamQuality {
  return v === 'original' || v === 'mp3' || v === 'aac' || v === 'opus';
}

function isRepeatMode(v: unknown): v is RepeatMode {
  return v === 'off' || v === 'all' || v === 'one';
}

function isValidTrack(t: unknown): t is Track {
  return Boolean(t && typeof t === 'object' && typeof (t as Track).id === 'string' && typeof (t as Track).title === 'string');
}

export function readPersisted(): PersistedPlayer {
  try {
    const raw = window.localStorage.getItem(PLAYER_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as PersistedPlayer;
    const queue = Array.isArray(parsed.queue) ? parsed.queue.filter(isValidTrack) : [];
    return { ...parsed, queue };
  } catch {
    return {};
  }
}

function prefsFromSettings(s: Record<string, unknown> | null | undefined, base: PlayerPrefs): PlayerPrefs {
  const out: PlayerPrefs = { ...base };
  if (typeof s?.volume === 'number' && Number.isFinite(s.volume)) out.volume = clamp(s.volume, 0, 1);
  if (s?.eq && typeof s.eq === 'object') out.eq = normalizeEQ(s.eq);
  if (isStreamQuality(s?.quality)) out.quality = s.quality;
  if (typeof s?.lyrics_font_size === 'number' && Number.isFinite(s.lyrics_font_size)) {
    out.lyrics_font_size = clamp(s.lyrics_font_size, 12, 36);
  }
  if (typeof s?.crossfade_seconds === 'number' && Number.isFinite(s.crossfade_seconds)) {
    out.crossfade_seconds = normalizeCrossfadeSeconds(s.crossfade_seconds);
  }
  if (s?.replaygain_mode === 'off' || s?.replaygain_mode === 'track' || s?.replaygain_mode === 'album') {
    out.replaygain_mode = s.replaygain_mode;
  }
  return out;
}

export function serializePlayerPrefs(p: PlayerPrefs): string {
  // Stable key order (defined in this literal order).
  return JSON.stringify({
    volume: p.volume,
    eq: { enabled: p.eq.enabled, preset: p.eq.preset, bands: p.eq.bands },
    quality: p.quality,
    lyrics_font_size: p.lyrics_font_size,
    crossfade_seconds: p.crossfade_seconds,
    replaygain_mode: p.replaygain_mode,
  });
}

function prefsToPatch(p: PlayerPrefs): Record<string, unknown> {
  return {
    volume: p.volume,
    eq: p.eq,
    quality: p.quality,
    lyrics_font_size: p.lyrics_font_size,
    crossfade_seconds: p.crossfade_seconds,
    replaygain_mode: p.replaygain_mode,
  };
}

function buildShuffleBag(length: number, excludeIndex: number): number[] {
  const arr: number[] = [];
  for (let i = 0; i < length; i++) if (i !== excludeIndex) arr.push(i);
  for (let i = arr.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [arr[i], arr[j]] = [arr[j], arr[i]];
  }
  return arr;
}

export function PlayerProvider({ children }: { children: ReactNode }) {
  const { user, updateSettings } = useAuth();
  const userId = user?.id ?? null;
  const initial = useMemo(readPersisted, []);

  const engineRef = useRef<AudioEngine | null>(null);
  if (!engineRef.current) engineRef.current = new AudioEngine();
  const engine = engineRef.current;

  const [queue, setQueue] = useState<Track[]>(initial.queue ?? []);
  const [currentIndex, setCurrentIndex] = useState<number>(() =>
    clamp(initial.index ?? 0, 0, Math.max(0, (initial.queue ?? []).length - 1)),
  );
  const [playing, setPlaying] = useState(false);
  const [currentTime, setCurrentTime] = useState(initial.currentTime ?? 0);
  const [duration, setDuration] = useState(0);
  const [volume, setVolumeState] = useState(() => clamp(initial.volume ?? 1, 0, 1));
  const [muted, setMuted] = useState(false);
  const [shuffle, setShuffle] = useState(initial.shuffle ?? false);
  const [repeat, setRepeat] = useState<RepeatMode>(isRepeatMode(initial.repeat) ? initial.repeat : 'off');
  const [quality, setQualityState] = useState<StreamQuality>(isStreamQuality(initial.quality) ? initial.quality : 'original');
  const [eq, setEQState] = useState<EQState>(loadEQ);
  const [fullscreen, setFullscreen] = useState(false);
  const [lyricsFontSize, setLyricsFontSizeState] = useState(() => clamp(initial.lyricsFontSize ?? 18, 12, 36));
  const [crossfadeSeconds, setCrossfadeSecondsState] = useState(() => normalizeCrossfadeSeconds(initial.crossfadeSeconds ?? 0));
  const [replaygainMode, setReplaygainModeState] = useState<ReplayGainMode>(() => normalizeReplayGainMode(initial.replaygainMode));

  // Favorites are tracked by `${type}:${id}` keys and kept strictly in memory per user
  // (never shared across accounts through localStorage).
  const [favoriteKeys, setFavoriteKeys] = useState<Set<string>>(() => new Set());
  const favKeysRef = useRef<Set<string>>(favoriteKeys);
  const favOpSeqRef = useRef(new Map<string, number>());

  const [lyrics, setLyrics] = useState<LyricsResponse | null>(null);
  const [loadingStream, setLoadingStream] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const currentTrack = queue[currentIndex] ?? null;

  // Refs mirroring latest state for event callbacks, debounced timers and async races.
  const currentTimeRef = useRef(currentTime);
  currentTimeRef.current = currentTime;
  const stateRef = useRef<{
    queue: Track[]; currentIndex: number; currentTrack: Track | null; duration: number;
    playing: boolean; currentTime: number; repeat: RepeatMode; shuffle: boolean;
    quality: StreamQuality; crossfadeSeconds: number; replaygainMode: ReplayGainMode;
    volume: number; lyricsFontSize: number; eq: EQState; userId: string | null;
  }>({
    queue, currentIndex, currentTrack, duration, playing, currentTime,
    repeat, shuffle, quality, crossfadeSeconds, replaygainMode, volume, lyricsFontSize, eq,
    userId,
  });
  stateRef.current = {
    queue, currentIndex, currentTrack, duration, playing, currentTime,
    repeat, shuffle, quality, crossfadeSeconds, replaygainMode, volume, lyricsFontSize, eq,
    userId,
  };

  const latestPrefsRef = useRef<PlayerPrefs>({
    volume, eq, quality, lyrics_font_size: lyricsFontSize, crossfade_seconds: crossfadeSeconds, replaygain_mode: replaygainMode,
  });
  latestPrefsRef.current = {
    volume, eq, quality, lyrics_font_size: lyricsFontSize, crossfade_seconds: crossfadeSeconds, replaygain_mode: replaygainMode,
  };

  const autoPlayRef = useRef(false);
  const tokenCacheRef = useRef(new Map<string, { url: string; exp: number }>());
  const loadedKeyRef = useRef<{ trackId: string | null; quality: StreamQuality }>({ trackId: null, quality });
  // Reactive load generation: `goto` / forced reloads also bump this so the load
  // effect re-runs even when `currentTrack.id` is unchanged (e.g. re-clicking play on
  // an already-loaded current track, or advancing a 1-track queue to itself).
  const [loadNonce, setLoadNonce] = useState(0);
  const loadSeqRef = useRef(0);
  const mountedRef = useRef(true);
  const transitionSeqRef = useRef(0);
  const playGenRef = useRef(0);
  const playRecordedGenRef = useRef(-1);
  const fallbackAttemptedRef = useRef(false);
  const busyRetryCountRef = useRef(0);
  const busyRetryTimerRef = useRef<number | undefined>(undefined);
  const errorHandlingLoadSeqRef = useRef(-1);
  const shuffleBagRef = useRef<number[]>([]);
  const shuffleHistoryRef = useRef<number[]>([]);
  const lastTimePersistRef = useRef(0);

  const initialResumeTrackId = initial.trackId ?? initial.queue?.[initial.index ?? 0]?.id;
  const initialResumeTime = initial.currentTime ?? 0;
  const resumeRef = useRef<{ trackId?: string; time: number; pending: boolean }>({
    trackId: initialResumeTrackId,
    time: initialResumeTime,
    pending: Boolean(initialResumeTrackId && initialResumeTime > 0),
  });

  const clearBusyTimer = useCallback(() => {
    if (busyRetryTimerRef.current !== undefined) {
      window.clearTimeout(busyRetryTimerRef.current);
      busyRetryTimerRef.current = undefined;
    }
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; };
  }, []);

  useEffect(() => {
    // Remove legacy shared favorites cache so user B never sees user A's cached favorites.
    try { window.localStorage.removeItem(LEGACY_FAVORITE_KEY); } catch { /* ignore */ }
    const onPageHide = () => {
      try {
        const st = stateRef.current;
        const snapshot: PersistedPlayer = {
          queue: st.queue,
          index: st.currentIndex,
          trackId: st.currentTrack?.id,
          currentTime: engine.audio.currentTime || st.currentTime,
          volume: st.volume,
          shuffle: st.shuffle,
          repeat: st.repeat,
          quality: st.quality,
          lyricsFontSize: st.lyricsFontSize,
          crossfadeSeconds: st.crossfadeSeconds,
          replaygainMode: st.replaygainMode,
        };
        window.localStorage.setItem(PLAYER_KEY, JSON.stringify(snapshot));
      } catch { /* ignore */ }
    };
    window.addEventListener('pagehide', onPageHide);
    return () => window.removeEventListener('pagehide', onPageHide);
  }, [engine]);

  // ---- Favorites ------------------------------------------------------------
  const refreshFavorites = useCallback(async () => {
    if (!userId) {
      favKeysRef.current = new Set();
      setFavoriteKeys(new Set());
      return;
    }
    try {
      const res = await api.listFavorites();
      if (stateRef.current.userId !== userId) return;
      const keys = new Set((res.items ?? []).map((f) => `${f.item_type}:${f.item_id}`));
      favKeysRef.current = keys;
      setFavoriteKeys(keys);
    } catch {
      // Keep current in-memory favorites on transient network failure.
    }
  }, [userId]);

  useEffect(() => {
    favKeysRef.current = new Set();
    setFavoriteKeys(new Set());
    void refreshFavorites();
  }, [refreshFavorites]);

  // Debounced WS favorites.updated -> refresh from server (multi-tab / second device).
  useEffect(() => {
    let timer: number | undefined;
    const unsub = subscribeRefresh((event) => {
      if (event.type !== 'favorites.updated') return;
      const targetUser = event.payload?.user_id;
      if (typeof targetUser === 'string' && userId && targetUser !== userId) return;
      if (timer !== undefined) window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        timer = undefined;
        void refreshFavorites();
      }, 300);
    });
    return () => {
      unsub();
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [userId, refreshFavorites]);

  const isFavorite = useCallback(
    (type: FavoriteType, id: string) => favoriteKeys.has(`${type}:${id}`),
    [favoriteKeys],
  );

  const toggleFavorite = useCallback(
    async (type: FavoriteType, id: string) => {
      if (!stateRef.current.userId) return;
      const key = `${type}:${id}`;
      const seq = (favOpSeqRef.current.get(key) ?? 0) + 1;
      favOpSeqRef.current.set(key, seq);

      const exists = favKeysRef.current.has(key);
      const optimistic = new Set(favKeysRef.current);
      if (exists) optimistic.delete(key);
      else optimistic.add(key);
      favKeysRef.current = optimistic;
      setFavoriteKeys(optimistic);

      try {
        if (exists) await api.removeFavorite(type, id);
        else await api.addFavorite(type, id);
      } catch (err) {
        // Precise rollback: only revert this key if no newer toggle for it superseded us.
        if (favOpSeqRef.current.get(key) === seq) {
          const rolled = new Set(favKeysRef.current);
          if (exists) rolled.add(key);
          else rolled.delete(key);
          favKeysRef.current = rolled;
          setFavoriteKeys(rolled);
          setError(err instanceof Error ? err.message : 'Не удалось обновить избранное');
        }
      }
    },
    [],
  );

  // Keep favoriteIds compatible for callers that inspect raw IDs (track favorites).
  const favoriteIds = useMemo(() => {
    const out = new Set<string>();
    for (const k of favoriteKeys) {
      if (k.startsWith('track:')) out.add(k.slice('track:'.length));
    }
    return out;
  }, [favoriteKeys]);

  // ---- Persist local player state (never write localStorage on every timeupdate) ----
  useEffect(() => {
    try {
      const data: PersistedPlayer = {
        queue,
        index: currentIndex,
        trackId: currentTrack?.id,
        currentTime: currentTimeRef.current,
        volume,
        shuffle,
        repeat,
        quality,
        lyricsFontSize,
        crossfadeSeconds,
        replaygainMode,
      };
      window.localStorage.setItem(PLAYER_KEY, JSON.stringify(data));
    } catch {
      // ignore storage quota / privacy mode
    }
  }, [queue, currentIndex, currentTrack?.id, volume, shuffle, repeat, quality, lyricsFontSize, crossfadeSeconds, replaygainMode]);

  // Apply EQ and volume to the audio engine.
  useEffect(() => {
    engine.setEQ(eq);
    saveEQ(eq);
  }, [engine, eq]);

  useEffect(() => {
    engine.setVolume(volume);
    engine.setMuted(muted);
  }, [engine, volume, muted]);

  // ---- Account settings: hydration, debounced push, cross-device sync ------------
  const [settingsHydrated, setSettingsHydrated] = useState(false);
  const hydratedUserIdRef = useRef<string | null>(null);
  const lastSyncedPrefsJsonRef = useRef('');
  const pendingLocalKeysRef = useRef(new Set<SettingKey>());
  const settingsTimerRef = useRef<number | undefined>(undefined);
  const userRef = useRef(user);
  userRef.current = user;

  const clearSettingsTimer = useCallback(() => {
    if (settingsTimerRef.current !== undefined) {
      window.clearTimeout(settingsTimerRef.current);
      settingsTimerRef.current = undefined;
    }
  }, []);

  const applyPrefsToState = useCallback((p: PlayerPrefs) => {
    setVolumeState(p.volume);
    setEQState(p.eq);
    setQualityState(p.quality);
    setLyricsFontSizeState(p.lyrics_font_size);
    setCrossfadeSecondsState(p.crossfade_seconds);
    setReplaygainModeState(p.replaygain_mode);
  }, []);

  // Hydrate once per logged-in user id BEFORE enabling outbound settings pushes.
  useEffect(() => {
    clearSettingsTimer();
    pendingLocalKeysRef.current.clear();
    if (!userId) {
      hydratedUserIdRef.current = null;
      setSettingsHydrated(false);
      lastSyncedPrefsJsonRef.current = '';
      return;
    }
    if (hydratedUserIdRef.current === userId) return;
    const u = userRef.current;
    if (!u || u.id !== userId) return;
    const merged = prefsFromSettings(u.settings, latestPrefsRef.current);
    applyPrefsToState(merged);
    lastSyncedPrefsJsonRef.current = serializePlayerPrefs(merged);
    hydratedUserIdRef.current = userId;
    setSettingsHydrated(true);
  }, [userId, applyPrefsToState, clearSettingsTimer]);

  // Debounced outbound push (only real user-initiated deltas after hydration).
  useEffect(() => {
    if (!userId || !settingsHydrated || hydratedUserIdRef.current !== userId) return;
    const prefs = latestPrefsRef.current;
    const currentJson = serializePlayerPrefs(prefs);
    if (currentJson === lastSyncedPrefsJsonRef.current) return;

    // Determine which top-level keys are locally dirty so remote syncs don't clobber them.
    try {
      const prev = JSON.parse(lastSyncedPrefsJsonRef.current) as Record<string, unknown>;
      const next = JSON.parse(currentJson) as Record<string, unknown>;
      pendingLocalKeysRef.current.clear();
      for (const k of SETTINGS_KEYS) {
        if (JSON.stringify(prev[k]) !== JSON.stringify(next[k])) pendingLocalKeysRef.current.add(k);
      }
    } catch {
      pendingLocalKeysRef.current = new Set<SettingKey>(SETTINGS_KEYS);
    }

    clearSettingsTimer();
    const accessAtSchedule = tokens.access;
    settingsTimerRef.current = window.setTimeout(() => {
      settingsTimerRef.current = undefined;
      if (hydratedUserIdRef.current !== userId || stateRef.current.userId !== userId) return;
      // Stop immediately if user logged out or session token changed since scheduling.
      if (!tokens.access || tokens.access !== accessAtSchedule) return;
      const latest = latestPrefsRef.current;
      const json = serializePlayerPrefs(latest);
      if (json === lastSyncedPrefsJsonRef.current) {
        pendingLocalKeysRef.current.clear();
        return;
      }
      lastSyncedPrefsJsonRef.current = json;
      pendingLocalKeysRef.current.clear();
      // Send only the patch keys; server shallow-merges settings.
      void updateSettings(prefsToPatch(latest)).catch(() => {
        // Settings sync is best-effort; local playback preferences remain applied.
      });
    }, SETTINGS_DEBOUNCE_MS);

    return clearSettingsTimer;
  }, [
    userId, settingsHydrated, volume, eq, quality, lyricsFontSize, crossfadeSeconds, replaygainMode,
    updateSettings, clearSettingsTimer,
  ]);

  // Apply external changes to user.settings (WS user.settings.updated / refreshUser),
  // skipping keys currently being edited locally, without echo-pushing them back.
  useEffect(() => {
    if (!user || !userId || !settingsHydrated || hydratedUserIdRef.current !== userId) return;
    if (user.id !== userId) return;
    const local = latestPrefsRef.current;
    const remoteMerged = prefsFromSettings(user.settings, local);
    let prevSynced: PlayerPrefs = { ...local };
    try {
      if (lastSyncedPrefsJsonRef.current) {
        prevSynced = { ...local, ...(JSON.parse(lastSyncedPrefsJsonRef.current) as Partial<PlayerPrefs>) };
      }
    } catch { /* keep local */ }

    // Track server-synced baseline excluding locally dirty keys, so pending local edits still get pushed.
    const syncedBaseline: PlayerPrefs = { ...remoteMerged };
    const localRec = local as unknown as Record<SettingKey, unknown>;
    const syncRec = syncedBaseline as unknown as Record<SettingKey, unknown>;
    const prevRec = prevSynced as unknown as Record<SettingKey, unknown>;
    for (const k of pendingLocalKeysRef.current) syncRec[k] = prevRec[k];
    lastSyncedPrefsJsonRef.current = serializePlayerPrefs(syncedBaseline);

    // Apply remote values to state without reverting locally edited (debounce-pending) keys.
    const toApply: PlayerPrefs = { ...remoteMerged };
    const applyRec = toApply as unknown as Record<SettingKey, unknown>;
    for (const k of pendingLocalKeysRef.current) applyRec[k] = localRec[k];
    if (serializePlayerPrefs(toApply) !== serializePlayerPrefs(local)) {
      applyPrefsToState(toApply);
    }
  }, [user, userId, settingsHydrated, applyPrefsToState]);

  // ---- Playback primitives --------------------------------------------------
  const safePlay = useCallback(() => {
    void engine.play().then(() => {
      stateRef.current.playing = true;
      setPlaying(true);
      setError(null);
    }).catch((err: unknown) => {
      const name = (err as Error | undefined)?.name;
      if (name === 'AbortError') return; // superseded by src change / pause
      stateRef.current.playing = false;
      setPlaying(false);
      setLoadingStream(false);
      if (name === 'NotAllowedError') {
        setError('Браузер заблокировал автовоспроизведение — нажмите «Воспроизвести»');
      }
      // Non-NotAllowedError play rejections (e.g. unsupported codec) are also surfaced
      // via the audio element 'error' event, which triggers transcode fallback.
    });
  }, [engine]);

  const nextRef = useRef<(auto?: boolean) => void>(() => undefined);
  const prevRef = useRef<() => void>(() => undefined);
  const handleStreamErrorRef = useRef<() => void>(() => undefined);

  // Pre-end crossfade scheduling + media events on BOTH decks (active deck filtered).
  useEffect(() => {
    const unsub = engine.subscribe((type, el) => {
      if (!engine.isActiveElement(el)) return;
      switch (type) {
        case 'timeupdate': {
          const t = el.currentTime || 0;
          currentTimeRef.current = t;
          setCurrentTime(t);
          const now = Date.now();
          if (now - lastTimePersistRef.current >= 5000) {
            lastTimePersistRef.current = now;
            try {
              const raw = window.localStorage.getItem(PLAYER_KEY);
              const existing = raw ? (JSON.parse(raw) as PersistedPlayer) : {};
              existing.currentTime = t;
              existing.trackId = stateRef.current.currentTrack?.id;
              window.localStorage.setItem(PLAYER_KEY, JSON.stringify(existing));
            } catch { /* ignore */ }
          }
          // Check pre-end crossfade trigger.
          const st = stateRef.current;
          if (st.crossfadeSeconds > 0 && (stateRef.current.playing || !el.paused) && !engine.isCrossfading()) {
            const dur = Number.isFinite(el.duration) && el.duration > 0 ? el.duration : st.duration || (st.currentTrack?.duration_ms ?? 0) / 1000;
            if (shouldCrossfade({
              crossfadeSeconds: st.crossfadeSeconds,
              auto: true,
              repeat: st.repeat,
              queueLength: st.queue.length,
              currentIndex: st.currentIndex,
              trackDuration: dur,
              currentTime: t,
            })) {
              nextRef.current(true);
            }
          }
          break;
        }
        case 'loadedmetadata':
        case 'durationchange':
          if (Number.isFinite(el.duration) && el.duration > 0) setDuration(el.duration);
          break;
        case 'play': {
          stateRef.current.playing = true;
          setPlaying(true);
          setError(null);
          // History policy: record exactly ONE play per play generation on first actual play.
          const gen = playGenRef.current;
          if (playRecordedGenRef.current !== gen) {
            playRecordedGenRef.current = gen;
            const track = stateRef.current.currentTrack;
            if (track) void api.recordPlay(track.id, 0, 'Web').catch(() => undefined);
          }
          break;
        }
        case 'pause':
          stateRef.current.playing = false;
          setPlaying(false);
          break;
        case 'ended': {
          const st = stateRef.current;
          if (st.repeat === 'one' && st.currentTrack) {
            playGenRef.current += 1;
            autoPlayRef.current = true;
            engine.seek(0);
            setCurrentTime(0);
            safePlay();
            return;
          }
          nextRef.current(true);
          break;
        }
        case 'error':
          if (!el.getAttribute('src')) break;
          handleStreamErrorRef.current();
          break;
        default:
          break;
      }
    });
    return unsub;
  }, [engine, safePlay]);

  const qualityParams = useCallback((q: StreamQuality): string => {
    if (q === 'original') return '';
    return `&transcode=${q}&br=192k`;
  }, []);

  const pruneTokenCache = useCallback(() => {
    const now = Date.now();
    const cache = tokenCacheRef.current;
    for (const [k, entry] of cache) {
      if (entry.exp <= now + 30_000) cache.delete(k);
    }
    while (cache.size > 200) {
      const oldest = cache.keys().next().value as string | undefined;
      if (!oldest) break;
      cache.delete(oldest);
    }
  }, []);

  const resolveStreamUrl = useCallback(async (track: Track): Promise<string> => {
    pruneTokenCache();
    const now = Date.now();
    let entry = tokenCacheRef.current.get(track.id);
    if (!entry || entry.exp <= now + 30_000) {
      const issued = await api.streamToken(track.id);
      const exp = Date.parse(issued.expires_at);
      entry = {
        url: `/api/v1/stream/${track.id}?token=${encodeURIComponent(issued.token)}`,
        exp: Number.isFinite(exp) ? exp : Date.now() + 8 * 60_000,
      };
      tokenCacheRef.current.set(track.id, entry);
      pruneTokenCache();
    }
    return entry.url + qualityParams(quality);
  }, [quality, qualityParams, pruneTokenCache]);

  const resolveStreamUrlRef = useRef(resolveStreamUrl);
  resolveStreamUrlRef.current = resolveStreamUrl;

  // Error recovery: 503 busy bounded retry, then single MP3 transcode fallback.
  const handleStreamError = useCallback(() => {
    const seq = loadSeqRef.current;
    if (errorHandlingLoadSeqRef.current === seq) return; // already handling this load's error
    errorHandlingLoadSeqRef.current = seq;
    const track = stateRef.current.currentTrack;
    if (!track) return;
    const pos = engine.audio.currentTime || currentTimeRef.current || 0;
    const wasActive = !engine.audio.paused || stateRef.current.playing || autoPlayRef.current;

    void (async () => {
      setLoadingStream(true);
      const currentUrl = engine.audio.getAttribute('src') || '';
      const probe = currentUrl ? await probeStream(currentUrl, { timeoutMs: 5000 }) : { status: 0 };
      if (seq !== loadSeqRef.current || stateRef.current.currentTrack?.id !== track.id) return;

      const isBusy = probe.status === 503 || probe.code === 'transcoding_busy' || probe.code === 'stream_limit_reached';
      if (isBusy && busyRetryCountRef.current < 1) {
        busyRetryCountRef.current += 1;
        const waitSec = clamp(probe.retryAfter ?? 3, 0.5, 15);
        setError('Сервер занят перекодированием или потоками — повторная попытка…');
        clearBusyTimer();
        busyRetryTimerRef.current = window.setTimeout(() => {
          busyRetryTimerRef.current = undefined;
          if (seq !== loadSeqRef.current || stateRef.current.currentTrack?.id !== track.id) return;
          void resolveStreamUrlRef.current(track).then((url) => {
            if (seq !== loadSeqRef.current) return;
            errorHandlingLoadSeqRef.current = -1; // allow handling error on retry itself if needed
            engine.load(url, { replayGainMultiplier: replayGainMultiplierForTrack(track, stateRef.current.replaygainMode) });
            if (pos > 0) {
              const onMeta = () => { try { engine.audio.currentTime = pos; } catch { /* ignore */ } };
              engine.audio.addEventListener('loadedmetadata', onMeta, { once: true });
              try { engine.audio.currentTime = pos; } catch { /* ignore */ }
            }
            setLoadingStream(false);
            if (wasActive) safePlay();
          }).catch(() => {
            if (seq === loadSeqRef.current) {
              setLoadingStream(false);
              setPlaying(false);
              setError('Не удалось воспроизвести трек');
            }
          });
        }, waitSec * 1000);
        setLoadingStream(false);
        return;
      }

      // If server returned 503 and busy retry was already used -> surface helpful busy message.
      if (isBusy) {
        setLoadingStream(false);
        setPlaying(false);
        stateRef.current.playing = false;
        setError('Сервер занят перекодированием или потоками. Повторите попытку чуть позже.');
        return;
      }

      // Original-format playback failed (e.g. unsupported FLAC/WMA codec): try MP3 transcode once.
      const hasTranscode = /[?&]transcode=/.test(currentUrl) || stateRef.current.quality !== 'original';
      if (!fallbackAttemptedRef.current && !hasTranscode) {
        fallbackAttemptedRef.current = true;
        try {
          // Fetch a fresh token + explicit MP3 transcode URL regardless of quality setting.
          const issued = await api.streamToken(track.id);
          if (seq !== loadSeqRef.current || stateRef.current.currentTrack?.id !== track.id) return;
          const base = `/api/v1/stream/${track.id}?token=${encodeURIComponent(issued.token)}`;
          const url = `${base}&transcode=mp3&br=192k`;
          errorHandlingLoadSeqRef.current = -1; // allow the fallback attempt's own error to surface
          engine.load(url, { replayGainMultiplier: replayGainMultiplierForTrack(track, stateRef.current.replaygainMode) });
          if (pos > 0) {
            const onMeta = () => { try { engine.audio.currentTime = pos; } catch { /* ignore */ } };
            engine.audio.addEventListener('loadedmetadata', onMeta, { once: true });
            try { engine.audio.currentTime = pos; } catch { /* ignore */ }
          }
          setLoadingStream(false);
          if (wasActive) safePlay();
          return;
        } catch {
          // fall through to permanent failure below
        }
      }

      if (seq !== loadSeqRef.current) return;
      setLoadingStream(false);
      setPlaying(false);
      stateRef.current.playing = false;
      setError('Не удалось воспроизвести трек');
    })();
  }, [engine, clearBusyTimer, safePlay]);
  handleStreamErrorRef.current = handleStreamError;

  // Reset per-load recovery flags helper.
  const resetRecoveryFlags = useCallback(() => {
    fallbackAttemptedRef.current = false;
    busyRetryCountRef.current = 0;
    errorHandlingLoadSeqRef.current = -1;
    clearBusyTimer();
  }, [clearBusyTimer]);

  // Load audio when current track or transcoding quality changes.
  useEffect(() => {
    if (!currentTrack) {
      loadedKeyRef.current = { trackId: null, quality };
      loadSeqRef.current += 1;
      resetRecoveryFlags();
      engine.clear();
      stateRef.current.playing = false;
      setPlaying(false);
      setLoadingStream(false);
      setCurrentTime(0);
      setDuration(0);
      return;
    }

    const loaded = loadedKeyRef.current;
    const isQualityChange = loaded.trackId === currentTrack.id && loaded.quality !== quality;
    if (loaded.trackId === currentTrack.id && loaded.quality === quality) return; // already loaded (incl. crossfade)

    const posBeforeQualityChange = engine.audio.currentTime || currentTimeRef.current || 0;
    const wasPlayingBeforeQualityChange = !engine.audio.paused || stateRef.current.playing;

    loadedKeyRef.current = { trackId: currentTrack.id, quality };
    const seq = ++loadSeqRef.current;
    resetRecoveryFlags();

    let startPos = 0;
    let shouldPlay = autoPlayRef.current;
    if (isQualityChange) {
      // Preserve position and playing state when changing quality mid-track.
      startPos = posBeforeQualityChange;
      shouldPlay = wasPlayingBeforeQualityChange || autoPlayRef.current;
    } else {
      playGenRef.current += 1; // new play session generation
      const resume = resumeRef.current;
      if (resume.pending && resume.trackId === currentTrack.id) {
        startPos = Math.max(0, resume.time);
        resume.pending = false; // consume at most once per page load
      } else if (resume.pending) {
        // Track changed away from saved track: never apply stale resume position later.
        resume.pending = false;
      }
    }

    setLoadingStream(true);
    setError(null);
    currentTimeRef.current = startPos;
    setCurrentTime(startPos);

    let onMeta: (() => void) | undefined;
    let targetEl: HTMLAudioElement | null = null;
    // Staleness is governed solely by seq === loadSeqRef.current (not per-invocation flags)
    // so React StrictMode's mount->cleanup->remount cycle never drops the initial load.
    void resolveStreamUrl(currentTrack)
      .then((url) => {
        if (!mountedRef.current || seq !== loadSeqRef.current) return;
        targetEl = engine.audio;
        engine.load(url, { replayGainMultiplier: replayGainMultiplierForTrack(currentTrack, stateRef.current.replaygainMode) });
        if (startPos > 0) {
          onMeta = () => {
            try { if (targetEl) targetEl.currentTime = startPos; } catch { /* metadata not ready */ }
          };
          targetEl.addEventListener('loadedmetadata', onMeta);
          try { targetEl.currentTime = startPos; } catch { /* ignore */ }
        }
        setLoadingStream(false);
        if (shouldPlay) safePlay();
      })
      .catch((err) => {
        if (!mountedRef.current || seq !== loadSeqRef.current) return;
        setLoadingStream(false);
        stateRef.current.playing = false;
        setPlaying(false);
        setError(err instanceof Error ? err.message : 'Поток недоступен');
      });

    return () => {
      if (onMeta && targetEl) targetEl.removeEventListener('loadedmetadata', onMeta);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [currentTrack?.id, quality, loadNonce, engine, resolveStreamUrl, resetRecoveryFlags, safePlay]);


  // Apply ReplayGain multiplier live when mode or current track changes.
  useEffect(() => {
    engine.setReplayGainMultiplier(replayGainMultiplierForTrack(currentTrack, replaygainMode));
  }, [engine, currentTrack, replaygainMode]);

  // User switch / logout: immediately stop audio and clear per-user sensitive state.
  const prevUserIdRef = useRef<string | null>(userId);
  useEffect(() => {
    if (prevUserIdRef.current === userId) return;
    prevUserIdRef.current = userId;

    clearSettingsTimer();
    clearBusyTimer();
    transitionSeqRef.current += 1;
    loadSeqRef.current += 1;
    tokenCacheRef.current.clear();
    autoPlayRef.current = false;
    resumeRef.current.pending = false;
    shuffleBagRef.current = [];
    shuffleHistoryRef.current = [];
    loadedKeyRef.current = { trackId: null, quality: stateRef.current.quality };

    engine.clear();
    stateRef.current = { ...stateRef.current, queue: [], currentIndex: 0, currentTrack: null, playing: false, currentTime: 0, duration: 0 };
    setQueue([]);
    setCurrentIndex(0);
    setPlaying(false);
    setCurrentTime(0);
    setDuration(0);
    setLyrics(null);
    setError(null);
    try { window.localStorage.removeItem(PLAYER_KEY); } catch { /* ignore */ }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [userId, engine, clearSettingsTimer, clearBusyTimer]);

  // Load lyrics for the current track.
  useEffect(() => {
    if (!currentTrack) {
      setLyrics(null);
      return;
    }
    let cancelled = false;
    setLyrics(null);
    void api
      .getLyrics(currentTrack.id)
      .then((res) => {
        if (cancelled) return;
        const lines = res.lines?.length
          ? res.lines
          : res.lyrics?.content
            ? formatLyricsLines(res.lyrics.content)
            : [];
        setLyrics({ lyrics: res.lyrics ?? null, lines });
      })
      .catch((err) => {
        if (!cancelled && !(err instanceof ApiError && err.status === 404)) setLyrics(null);
      });
    return () => {
      cancelled = true;
    };
  }, [currentTrack?.id]);

  // OS media keys / lock screen metadata.
  useEffect(() => {
    if (!('mediaSession' in navigator) || !currentTrack) return;
    try {
      navigator.mediaSession.metadata = new MediaMetadata({
        title: currentTrack.title,
        artist: currentTrack.artist,
        album: currentTrack.album,
        artwork: coverUrl(currentTrack.cover_path)
          ? [{ src: coverUrl(currentTrack.cover_path)!, sizes: '512x512', type: 'image/jpeg' }]
          : [],
      });
      navigator.mediaSession.setActionHandler('play', () => safePlay());
      navigator.mediaSession.setActionHandler('pause', () => engine.pause());
      navigator.mediaSession.setActionHandler('previoustrack', () => prevRef.current());
      navigator.mediaSession.setActionHandler('nexttrack', () => nextRef.current(false));
      navigator.mediaSession.setActionHandler('seekto', (details) => {
        if (typeof details.seekTime === 'number') engine.seek(details.seekTime);
      });
    } catch {
      // Media Session API unsupported in this browser
    }
  }, [currentTrack, engine, safePlay]);

  const goto = useCallback((index: number, autoPlay: boolean) => {
    const st = stateRef.current;
    if (index < 0 || index >= st.queue.length) return;
    resumeRef.current.pending = false;
    transitionSeqRef.current += 1;
    loadedKeyRef.current = { trackId: null, quality: st.quality };
    setLoadNonce((n) => n + 1);
    autoPlayRef.current = autoPlay;
    const nextTrack = st.queue[index] ?? null;
    stateRef.current = { ...st, currentTrack: nextTrack, currentIndex: index, currentTime: 0, duration: 0, playing: autoPlay || st.playing };
    setCurrentIndex(index);
    setCurrentTime(0);
    setDuration(0);
    setError(null);
    if (autoPlay) setPlaying(true);
  }, []);

  const playTracks = useCallback(
    (tracks: Track[], startIndex = 0) => {
      if (!tracks.length) return;
      shuffleBagRef.current = [];
      shuffleHistoryRef.current = [];
      resumeRef.current.pending = false;
      const idx = clamp(startIndex, 0, tracks.length - 1);
      // Make the new queue visible to `goto` before the next render.
      stateRef.current = { ...stateRef.current, queue: tracks, currentIndex: idx };
      setQueue(tracks);
      goto(idx, true);
    },
    [goto],
  );

  const playTrack = useCallback(
    (track: Track) => {
      const q = stateRef.current.queue;
      const idx = q.findIndex((t) => t.id === track.id);
      if (idx >= 0) goto(idx, true);
      else playTracks([track], 0);
    },
    [goto, playTracks],
  );

  const playAtIndex = useCallback((index: number) => {
    shuffleHistoryRef.current = [];
    goto(index, true);
  }, [goto]);

  const togglePlay = useCallback(() => {
    const st = stateRef.current;
    if (!st.currentTrack) return;
    engine.ensureGraph();
    if (engine.audio.paused || !st.playing) {
      autoPlayRef.current = true;
      safePlay();
    } else {
      autoPlayRef.current = false;
      engine.pause();
      stateRef.current.playing = false;
      setPlaying(false);
    }
  }, [engine, safePlay]);

  const next = useCallback(
    (auto = false) => {
      const st = stateRef.current;
      const len = st.queue.length;
      if (!len) return;
      resumeRef.current.pending = false;

      let idx: number;
      if (st.shuffle && len > 1) {
        shuffleHistoryRef.current.push(st.currentIndex);
        if (shuffleHistoryRef.current.length > 500) shuffleHistoryRef.current.shift();
        let bag = shuffleBagRef.current.filter((i) => i >= 0 && i < len && i !== st.currentIndex);
        if (!bag.length) bag = buildShuffleBag(len, st.currentIndex);
        idx = bag.pop()!;
        shuffleBagRef.current = bag;
      } else {
        idx = st.currentIndex + 1;
        if (idx >= len) {
          if (st.repeat === 'off' && auto) {
            engine.pause();
            stateRef.current.playing = false;
            setPlaying(false);
            return;
          }
          idx = 0;
        }
      }

      const nextTrack = st.queue[idx];
      const pos = engine.audio.currentTime || st.currentTime || 0;
      const dur = engine.audio.duration || st.duration || (st.currentTrack?.duration_ms ?? 0) / 1000;
      const doCrossfade = shouldCrossfade({
        crossfadeSeconds: st.crossfadeSeconds,
        auto,
        repeat: st.repeat,
        queueLength: len,
        currentIndex: st.currentIndex,
        trackDuration: dur,
        currentTime: pos,
        targetIndex: idx,
      });

      if (!doCrossfade || !nextTrack) {
        autoPlayRef.current = true;
        goto(idx, true);
        if (!engine.audio.paused || st.playing) stateRef.current.playing = true;
        return;
      }

      // Crossfade path: resolve incoming stream while current deck keeps playing.
      const trans = ++transitionSeqRef.current;
      autoPlayRef.current = true;
      setLoadingStream(true);
      void resolveStreamUrlRef.current(nextTrack)
        .then((url) => {
          if (trans !== transitionSeqRef.current) return;
          if (stateRef.current.queue[idx]?.id !== nextTrack.id) return;
          setLoadingStream(false);
          resetRecoveryFlags();
          loadedKeyRef.current = { trackId: nextTrack.id, quality: st.quality };
          playGenRef.current += 1; // incoming track is a new play generation
          currentTimeRef.current = 0;
          stateRef.current = { ...stateRef.current, currentTrack: nextTrack, currentIndex: idx, currentTime: 0, duration: 0 };
          setCurrentIndex(idx);
          setCurrentTime(0);
          setDuration(0);
          setError(null);
          const fadeSec = auto
            ? effectiveCrossfadeDuration(st.crossfadeSeconds, dur, pos)
            : Math.min(st.crossfadeSeconds, dur > 0.5 ? dur : st.crossfadeSeconds, CROSSFADE_MAX_SECONDS);
          return engine.crossfadeTo(url, fadeSec, {
            replayGainMultiplier: replayGainMultiplierForTrack(nextTrack, st.replaygainMode),
          }).then(() => {
            if (trans !== transitionSeqRef.current) return;
            stateRef.current.playing = true;
            setPlaying(true);
          });
        })
        .catch((err: unknown) => {
          if (trans !== transitionSeqRef.current) return;
          setLoadingStream(false);
          if ((err as Error | undefined)?.name === 'AbortError') return;
          const stillPlaying = !engine.audio.paused;
          stateRef.current.playing = stillPlaying;
          setPlaying(stillPlaying);
          if ((err as Error | undefined)?.name === 'NotAllowedError') {
            setError('Браузер заблокировал автовоспроизведение — нажмите «Воспроизвести»');
          } else {
            handleStreamErrorRef.current();
          }
        });
    },
    [engine, goto, resetRecoveryFlags],
  );
  nextRef.current = next;

  const prev = useCallback(() => {
    const st = stateRef.current;
    if (!st.queue.length) return;
    resumeRef.current.pending = false;
    transitionSeqRef.current += 1;
    const pos = engine.audio.currentTime || st.currentTime || 0;
    if (pos > 3) {
      engine.seek(0);
      currentTimeRef.current = 0;
      setCurrentTime(0);
      return;
    }
    let idx: number;
    if (st.shuffle && shuffleHistoryRef.current.length > 0) {
      idx = shuffleHistoryRef.current.pop()!;
      if (idx < 0 || idx >= st.queue.length) idx = Math.max(0, st.currentIndex - 1);
    } else {
      idx = st.currentIndex <= 0 ? Math.max(0, st.queue.length - 1) : st.currentIndex - 1;
    }
    goto(idx, true);
  }, [engine, goto]);

  prevRef.current = prev;

  const seek = useCallback(
    (seconds: number) => {
      const s = Math.max(0, seconds);
      engine.seek(s);
      currentTimeRef.current = s;
      setCurrentTime(s);
    },
    [engine],
  );

  const setVolume = useCallback((v: number) => setVolumeState(clamp(v, 0, 1)), []);
  const toggleMute = useCallback(() => setMuted((m) => !m), []);
  const toggleShuffle = useCallback(() => {
    shuffleBagRef.current = [];
    shuffleHistoryRef.current = [];
    setShuffle((s) => !s);
  }, []);
  const cycleRepeat = useCallback(
    () => setRepeat((r) => (r === 'off' ? 'all' : r === 'all' ? 'one' : 'off')),
    [],
  );
  const addToQueue = useCallback((tracks: Track[]) => {
    if (!tracks.length) return;
    setQueue((q) => {
      const nextQ = [...q, ...tracks];
      stateRef.current.queue = nextQ;
      return nextQ;
    });
  }, []);

  const removeFromQueue = useCallback(
    (index: number) => {
      const st = stateRef.current;
      const q = st.queue;
      if (index < 0 || index >= q.length) return;
      const nextQ = q.filter((_, i) => i !== index);
      shuffleBagRef.current = [];
      shuffleHistoryRef.current = [];
      if (!nextQ.length) {
        transitionSeqRef.current += 1;
        autoPlayRef.current = false;
        loadedKeyRef.current = { trackId: null, quality: st.quality };
        engine.clear();
        stateRef.current = { ...st, queue: [], currentIndex: 0, currentTrack: null, playing: false, currentTime: 0, duration: 0 };
        setQueue([]);
        setCurrentIndex(0);
        setPlaying(false);
        setCurrentTime(0);
        setDuration(0);
        return;
      }

      const cur = st.currentIndex;
      if (index < cur) {
        const nextIdx = cur - 1;
        stateRef.current = { ...st, queue: nextQ, currentIndex: nextIdx, currentTrack: nextQ[nextIdx] };
        setQueue(nextQ);
        setCurrentIndex(nextIdx);
        return;
      }
      if (index > cur) {
        stateRef.current = { ...st, queue: nextQ };
        setQueue(nextQ);
        return;
      }

      // Removing the currently playing row: play the track sliding into its slot (or last).
      const nextIdx = Math.min(cur, nextQ.length - 1);
      const wasPlaying = st.playing || !engine.audio.paused || autoPlayRef.current;
      autoPlayRef.current = wasPlaying;
      transitionSeqRef.current += 1;
      loadedKeyRef.current = { trackId: null, quality: st.quality };
      setLoadNonce((n) => n + 1);
      stateRef.current = { ...st, queue: nextQ, currentIndex: nextIdx, currentTrack: nextQ[nextIdx], playing: wasPlaying };
      setQueue(nextQ);
      setCurrentIndex(nextIdx);
      setCurrentTime(0);
      setDuration(0);
    },
    [engine],
  );

  const clearQueue = useCallback(() => {
    transitionSeqRef.current += 1;
    resumeRef.current.pending = false;
    autoPlayRef.current = false;
    shuffleBagRef.current = [];
    shuffleHistoryRef.current = [];
    loadedKeyRef.current = { trackId: null, quality: stateRef.current.quality };
    engine.clear();
    stateRef.current = {
      ...stateRef.current, queue: [], currentIndex: 0, currentTrack: null,
      playing: false, currentTime: 0, duration: 0,
    };
    setQueue([]);
    setCurrentIndex(0);
    setPlaying(false);
    setCurrentTime(0);
    setDuration(0);
  }, [engine]);

  const setQuality = useCallback((q: StreamQuality) => {
    // Token cache holds quality-independent stream token base URLs; keep it.
    setQualityState(q);
  }, []);
  const setEQ = useCallback((state: EQState) => setEQState(state), []);
  const setEQBand = useCallback(
    (index: number, value: number) =>
      setEQState((prev) => ({
        enabled: true,
        preset: 'Custom',
        bands: prev.bands.map((b, i) => (i === index ? clamp(value, -12, 12) : b)),
      })),
    [],
  );
  const toggleEQ = useCallback(() => setEQState((prev) => ({ ...prev, enabled: !prev.enabled })), []);
  const applyEQPreset = useCallback((name: string) => setEQState(presetEQ(name)), []);
  const setLyricsFontSize = useCallback((size: number) => setLyricsFontSizeState(clamp(size, 12, 36)), []);
  const setCrossfadeSeconds = useCallback((seconds: number) => setCrossfadeSecondsState(normalizeCrossfadeSeconds(seconds)), []);
  const setReplaygainMode = useCallback((mode: ReplayGainMode) => setReplaygainModeState(normalizeReplayGainMode(mode)), []);

  const saveLyrics = useCallback(async (trackId: string, content: string, format = 'lrc') => {
    await api.putLyrics(trackId, { format, content, source: 'manual' });
    const res = await api.getLyrics(trackId);
    const lines = res.lines?.length ? res.lines : formatLyricsLines(res.lyrics?.content ?? content);
    setLyrics({ lyrics: res.lyrics ?? null, lines });
  }, []);

  const activeLyricLine = useCallback(
    (lines?: LRCLine[]) => {
      const source = lines ?? lyrics?.lines ?? [];
      if (!source.length) return -1;
      const ms = currentTime * 1000;
      let idx = -1;
      for (let i = 0; i < source.length; i++) {
        if (source[i].time_ms <= ms) idx = i;
        else break;
      }
      return idx;
    },
    [lyrics?.lines, currentTime],
  );

  const value = useMemo<PlayerContextValue>(
    () => ({
      queue,
      currentTrack,
      currentIndex,
      playing,
      currentTime,
      duration,
      volume,
      muted,
      shuffle,
      repeat,
      quality,
      eq,
      fullscreen,
      lyricsFontSize,
      crossfadeSeconds,
      replaygainMode,
      favoriteIds,
      lyrics,
      loadingStream,
      error,
      playTracks,
      playTrack,
      togglePlay,
      next,
      prev,
      seek,
      setVolume,
      toggleMute,
      toggleShuffle,
      cycleRepeat,
      addToQueue,
      removeFromQueue,
      clearQueue,
      playAtIndex,
      setQuality,
      setEQ,
      setEQBand,
      toggleEQ,
      applyEQPreset,
      setFullscreen,
      setLyricsFontSize,
      setCrossfadeSeconds,
      setReplaygainMode,
      isFavorite,
      toggleFavorite,
      refreshFavorites,
      saveLyrics,
      activeLyricLine,
      clearError: () => setError(null),
    }),
    [
      queue, currentTrack, currentIndex, playing, currentTime, duration, volume, muted, shuffle, repeat,
      quality, eq, fullscreen, lyricsFontSize, crossfadeSeconds, replaygainMode, favoriteIds, lyrics,
      loadingStream, error, playTracks, playTrack, togglePlay, next, prev, seek, setVolume, toggleMute,
      toggleShuffle, cycleRepeat, addToQueue, removeFromQueue, clearQueue, playAtIndex, setQuality,
      setEQ, setEQBand, toggleEQ, applyEQPreset, setLyricsFontSize, setCrossfadeSeconds, setReplaygainMode,
      isFavorite, toggleFavorite, refreshFavorites, saveLyrics, activeLyricLine,
    ],
  );

  return <PlayerContext.Provider value={value}>{children}</PlayerContext.Provider>;
}

export function usePlayer(): PlayerContextValue {
  const ctx = useContext(PlayerContext);
  if (!ctx) throw new Error('usePlayer must be used inside PlayerProvider');
  return ctx;
}

export { defaultEQ };
