export const EQ_FREQUENCIES = [32, 64, 125, 250, 500, 1000, 2000, 4000, 8000, 16000] as const;
export const EQ_MIN = -12;
export const EQ_MAX = 12;

export interface EQState {
  enabled: boolean;
  preset: string;
  bands: number[];
}

export interface EQPresets {
  [name: string]: number[];
}

export const EQ_PRESETS: EQPresets = {
  Flat: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
  'Bass Boost': [7, 6, 4, 2, 0, 0, 0, 0, 1, 2],
  'Treble Boost': [-1, -1, 0, 0, 0, 1, 3, 5, 6, 7],
  Vocal: [-2, -1, 0, 2, 4, 4, 2, 0, -1, -2],
  Rock: [5, 4, 2, -1, -2, 1, 3, 5, 5, 4],
  Electronic: [6, 5, 2, 0, -2, 1, 0, 2, 5, 6],
  Classical: [3, 2, 1, 0, -1, -1, 0, 2, 3, 4],
  Acoustic: [4, 3, 2, 1, 1, 2, 3, 3, 2, 1],
};

const EQ_KEY = 'musicbox.eq';

export function defaultEQ(): EQState {
  return { enabled: false, preset: 'Flat', bands: [...EQ_PRESETS.Flat] };
}

export function normalizeEQ(input: unknown): EQState {
  if (!input || typeof input !== 'object') return defaultEQ();
  const obj = input as Partial<EQState>;
  const bands = Array.isArray(obj.bands) && obj.bands.length === EQ_FREQUENCIES.length
    ? obj.bands.map((v) => Math.max(EQ_MIN, Math.min(EQ_MAX, Number(v) || 0)))
    : [...EQ_PRESETS.Flat];
  return {
    enabled: Boolean(obj.enabled),
    preset: typeof obj.preset === 'string' ? obj.preset : 'Custom',
    bands,
  };
}

export function loadEQ(): EQState {
  try {
    const raw = window.localStorage.getItem(EQ_KEY);
    return raw ? normalizeEQ(JSON.parse(raw)) : defaultEQ();
  } catch {
    return defaultEQ();
  }
}

export function saveEQ(state: EQState): void {
  try {
    window.localStorage.setItem(EQ_KEY, JSON.stringify(state));
  } catch {
    // storage unavailable
  }
}

export function presetEQ(name: string): EQState {
  const bands = EQ_PRESETS[name];
  if (!bands) return defaultEQ();
  return { enabled: true, preset: name, bands: [...bands] };
}
