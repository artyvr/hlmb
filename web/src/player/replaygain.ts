export type ReplayGainMode = 'off' | 'track' | 'album';

export const REPLAYGAIN_MIN_DB = -24;
export const REPLAYGAIN_MAX_DB = 24;
export const REPLAYGAIN_MIN_MULT = 0.1;
export const REPLAYGAIN_MAX_MULT = 4.0;

export interface ReplayGainTrackInfo {
  replaygain_track_gain?: number | null;
  replaygain_album_gain?: number | null;
}

export function normalizeReplayGainMode(value: unknown): ReplayGainMode {
  return value === 'track' || value === 'album' || value === 'off' ? value : 'off';
}

export function clampReplayGainDb(db: number): number {
  if (!Number.isFinite(db)) return 0;
  return Math.max(REPLAYGAIN_MIN_DB, Math.min(REPLAYGAIN_MAX_DB, db));
}

/**
 * Converts an amplitude gain in dB to a linear GainNode multiplier (10^(dB/20);
 * dB/20 is the amplitude ratio law — dB/10 is power ratio). Clamped to safe bounds
 * so extreme metadata tags cannot mute or blow out audio (DynamicsCompressor safety
 * limiter after master gain catches residual EQ/RG peaks).
 */
export function replayGainDbToMultiplier(db: number): number {
  const mult = 10 ** (clampReplayGainDb(db) / 20);
  return Math.max(REPLAYGAIN_MIN_MULT, Math.min(REPLAYGAIN_MAX_MULT, mult));
}

export function selectReplayGainDb(track: ReplayGainTrackInfo | null | undefined, mode: ReplayGainMode): number | null {
  if (!track || mode === 'off') return null;
  const tg = typeof track.replaygain_track_gain === 'number' && Number.isFinite(track.replaygain_track_gain)
    ? track.replaygain_track_gain
    : null;
  const ag = typeof track.replaygain_album_gain === 'number' && Number.isFinite(track.replaygain_album_gain)
    ? track.replaygain_album_gain
    : null;
  const chosen = mode === 'album' ? (ag ?? tg) : (tg ?? ag);
  return chosen === null ? null : clampReplayGainDb(chosen);
}

export function replayGainMultiplierForTrack(track: ReplayGainTrackInfo | null | undefined, mode: ReplayGainMode): number {
  const db = selectReplayGainDb(track, mode);
  return db === null ? 1 : replayGainDbToMultiplier(db);
}
