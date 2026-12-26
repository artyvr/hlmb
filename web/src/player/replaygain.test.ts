import { describe, expect, it } from 'vitest';
import {
  clampReplayGainDb,
  normalizeReplayGainMode,
  REPLAYGAIN_MAX_MULT,
  REPLAYGAIN_MIN_MULT,
  replayGainDbToMultiplier,
  replayGainMultiplierForTrack,
  selectReplayGainDb,
} from './replaygain';

describe('ReplayGain math and selection', () => {
  it('converts amplitude dB to linear multiplier using 10^(dB/20)', () => {
    expect(replayGainDbToMultiplier(0)).toBeCloseTo(1, 10);
    expect(replayGainDbToMultiplier(6.020599913)).toBeCloseTo(2, 4);
    expect(replayGainDbToMultiplier(-6.020599913)).toBeCloseTo(0.5, 4);
    expect(replayGainDbToMultiplier(-3)).toBeCloseTo(10 ** (-3 / 20), 10);
  });

  it('clamps extreme dB values and multipliers to safe headroom bounds', () => {
    expect(clampReplayGainDb(-99)).toBe(-24);
    expect(clampReplayGainDb(99)).toBe(24);
    expect(clampReplayGainDb(Number.NaN)).toBe(0);
    expect(replayGainDbToMultiplier(-100)).toBe(REPLAYGAIN_MIN_MULT); // 0.1
    expect(replayGainDbToMultiplier(100)).toBe(REPLAYGAIN_MAX_MULT); // 4.0
    expect(replayGainDbToMultiplier(Number.NaN)).toBe(1);
  });

  it('normalizes replaygain mode strings safely', () => {
    expect(normalizeReplayGainMode('track')).toBe('track');
    expect(normalizeReplayGainMode('album')).toBe('album');
    expect(normalizeReplayGainMode('off')).toBe('off');
    expect(normalizeReplayGainMode('banana')).toBe('off');
    expect(normalizeReplayGainMode(undefined)).toBe('off');
  });

  it('selects track gain with album fallback in track mode', () => {
    const both = { replaygain_track_gain: -5.5, replaygain_album_gain: -7.25 };
    expect(selectReplayGainDb(both, 'track')).toBe(-5.5);
    expect(selectReplayGainDb(both, 'album')).toBe(-7.25);
    expect(selectReplayGainDb({ replaygain_track_gain: -4 }, 'track')).toBe(-4);
    expect(selectReplayGainDb({ replaygain_album_gain: -6 }, 'track')).toBe(-6);
    expect(selectReplayGainDb({ replaygain_track_gain: -4 }, 'album')).toBe(-4);
    expect(selectReplayGainDb(both, 'off')).toBeNull();
    expect(selectReplayGainDb({}, 'track')).toBeNull();
    expect(selectReplayGainDb(null, 'track')).toBeNull();
    expect(selectReplayGainDb({ replaygain_track_gain: Number.NaN }, 'track')).toBeNull();
  });

  it('computes multiplier for track respecting mode (default off = 1x)', () => {
    const t = { replaygain_track_gain: -6.020599913 };
    expect(replayGainMultiplierForTrack(t, 'off')).toBe(1);
    expect(replayGainMultiplierForTrack(t, 'track')).toBeCloseTo(0.5, 4);
    expect(replayGainMultiplierForTrack({}, 'album')).toBe(1);
  });
});
