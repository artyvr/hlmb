import { describe, expect, it } from 'vitest';
import {
  crossfadeEnvelopeGains,
  effectiveCrossfadeDuration,
  normalizeCrossfadeSeconds,
  shouldCrossfade,
} from './crossfade';

describe('crossfade pure helpers', () => {
  it('normalizes crossfade duration into 0..12 integer seconds', () => {
    expect(normalizeCrossfadeSeconds(0)).toBe(0);
    expect(normalizeCrossfadeSeconds(3.4)).toBe(3);
    expect(normalizeCrossfadeSeconds(-5)).toBe(0);
    expect(normalizeCrossfadeSeconds(99)).toBe(12);
    expect(normalizeCrossfadeSeconds(Number.NaN)).toBe(0);
    expect(normalizeCrossfadeSeconds('3')).toBe(0);
  });

  it('never crossfades when off, single-track queue, repeat-one, or repeat-off last track auto-advance', () => {
    const base = {
      crossfadeSeconds: 3,
      auto: true,
      repeat: 'off' as const,
      queueLength: 3,
      currentIndex: 0,
      trackDuration: 14,
      currentTime: 12,
    };
    expect(shouldCrossfade({ ...base, crossfadeSeconds: 0 })).toBe(false);
    expect(shouldCrossfade({ ...base, queueLength: 1, currentIndex: 0 })).toBe(false);
    expect(shouldCrossfade({ ...base, queueLength: 0 })).toBe(false);
    expect(shouldCrossfade({ ...base, repeat: 'one' })).toBe(false);
    expect(shouldCrossfade({ ...base, currentIndex: 2 })).toBe(false); // last track, repeat off
  });

  it('crossfades auto advance only inside the pre-end window on long enough tracks', () => {
    const base = {
      crossfadeSeconds: 3,
      auto: true,
      repeat: 'off' as const,
      queueLength: 3,
      currentIndex: 0,
      trackDuration: 14,
      currentTime: 5,
    };
    expect(shouldCrossfade(base)).toBe(false);
    expect(shouldCrossfade({ ...base, currentTime: 11.2 })).toBe(true);
    expect(shouldCrossfade({ ...base, currentTime: 14 })).toBe(false);
    expect(shouldCrossfade({ ...base, currentTime: 11.5, trackDuration: 3 })).toBe(false); // too short for fade
  });

  it('allows manual next crossfade and repeat-all wrap crossfade', () => {
    expect(shouldCrossfade({
      crossfadeSeconds: 3, auto: false, repeat: 'off', queueLength: 2,
      currentIndex: 0, trackDuration: 14, currentTime: 2, targetIndex: 1,
    })).toBe(true);
    expect(shouldCrossfade({
      crossfadeSeconds: 3, auto: true, repeat: 'all', queueLength: 2,
      currentIndex: 1, trackDuration: 14, currentTime: 12, targetIndex: 0,
    })).toBe(true);
  });

  it('computes effective fade duration and linear envelope gains', () => {
    expect(effectiveCrossfadeDuration(5, 14, 12)).toBe(2);
    expect(effectiveCrossfadeDuration(5, 14, 2)).toBe(5);
    expect(crossfadeEnvelopeGains(0)).toEqual({ out: 1, in: 0 });
    expect(crossfadeEnvelopeGains(0.25)).toEqual({ out: 0.75, in: 0.25 });
    expect(crossfadeEnvelopeGains(1)).toEqual({ out: 0, in: 1 });
    expect(crossfadeEnvelopeGains(2)).toEqual({ out: 0, in: 1 });
    expect(crossfadeEnvelopeGains(-1)).toEqual({ out: 1, in: 0 });
  });
});
