import { beforeEach, describe, expect, it } from 'vitest';
import { defaultEQ, EQ_FREQUENCIES, EQ_PRESETS, loadEQ, normalizeEQ, presetEQ, saveEQ } from './eq';

describe('equalizer', () => {
  beforeEach(() => window.localStorage.clear());

  it('has 10 bands and valid presets', () => {
    expect(EQ_FREQUENCIES).toHaveLength(10);
    for (const bands of Object.values(EQ_PRESETS)) expect(bands).toHaveLength(10);
  });

  it('normalizes corrupt or out-of-range settings safely', () => {
    expect(normalizeEQ(null)).toEqual(defaultEQ());
    expect(normalizeEQ({ enabled: true, preset: 'Bass Boost', bands: [99, -99] })).toEqual({
      enabled: true,
      preset: 'Bass Boost',
      bands: [...EQ_PRESETS.Flat],
    });
    const fixed = normalizeEQ({ enabled: true, bands: [20, -20, 1, 2, 3, 4, 5, 6, 7, 8] });
    expect(fixed.bands).toEqual([12, -12, 1, 2, 3, 4, 5, 6, 7, 8]);
  });

  it('creates independent copies of presets', () => {
    const bass = presetEQ('Bass Boost');
    expect(bass.enabled).toBe(true);
    expect(bass.preset).toBe('Bass Boost');
    bass.bands[0] = 0;
    expect(EQ_PRESETS['Bass Boost'][0]).toBe(7);
    expect(presetEQ('Unknown')).toEqual(defaultEQ());
  });

  it('persists EQ state in localStorage', () => {
    const rock = presetEQ('Rock');
    saveEQ(rock);
    expect(loadEQ()).toEqual(rock);
  });
});
