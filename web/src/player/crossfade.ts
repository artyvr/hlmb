export const CROSSFADE_MAX_SECONDS = 12;

export interface CrossfadeDecisionInput {
  crossfadeSeconds: number;
  /** true for automatic end-of-track transition; false for manual next. */
  auto: boolean;
  repeat: 'off' | 'all' | 'one';
  queueLength: number;
  currentIndex: number;
  trackDuration: number;
  currentTime: number;
  targetIndex?: number;
}

export function normalizeCrossfadeSeconds(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return 0;
  return Math.max(0, Math.min(CROSSFADE_MAX_SECONDS, Math.round(value)));
}

/**
 * Pure crossfade decision policy:
 * - Never crossfades when disabled (0s), queue has <2 tracks, or repeat-one is active.
 * - Auto advance only crossfades in the final crossfadeSeconds window of a track long
 *   enough to support it, and never to a nonexistent track (repeat-off last track).
 * - Manual next() crossfades immediately to the target track when enabled.
 */
export function shouldCrossfade(input: CrossfadeDecisionInput): boolean {
  const cf = normalizeCrossfadeSeconds(input.crossfadeSeconds);
  if (cf <= 0 || input.queueLength <= 1 || input.repeat === 'one') return false;
  const target = input.targetIndex ?? (input.currentIndex + 1) % input.queueLength;
  if (target < 0 || target >= input.queueLength || target === input.currentIndex) return false;
  if (input.auto && input.repeat === 'off' && target <= input.currentIndex) return false;
  if (!input.auto) return true;
  if (!Number.isFinite(input.trackDuration) || input.trackDuration <= cf + 0.5) return false;
  const remaining = input.trackDuration - input.currentTime;
  return remaining <= cf && remaining > 0.1;
}

/** Effective fade length for an auto crossfade near track end. */
export function effectiveCrossfadeDuration(seconds: number, trackDuration: number, currentTime: number): number {
  const remaining = Number.isFinite(trackDuration) && trackDuration > 0 ? trackDuration - currentTime : seconds;
  return Math.max(0.2, Math.min(seconds, remaining > 0 ? remaining : seconds));
}

/** Linear amplitude fade envelopes matching Web Audio linearRampToValueAtTime. */
export function crossfadeEnvelopeGains(progress: number): { out: number; in: number } {
  const t = Math.max(0, Math.min(1, Number.isFinite(progress) ? progress : 0));
  return { out: 1 - t, in: t };
}
