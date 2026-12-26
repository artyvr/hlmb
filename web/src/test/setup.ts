import '@testing-library/jest-dom/vitest';
import { beforeEach, vi } from 'vitest';

// Node 22+ exposes an experimental global localStorage getter that can shadow
// jsdom's implementation with `undefined` when no --localstorage-file is given.
const memory = new Map<string, string>();
const storage: Storage = {
  get length() { return memory.size; },
  key: (i) => [...memory.keys()][i] ?? null,
  getItem: (key) => memory.get(key) ?? null,
  setItem: (key, value) => { memory.set(key, String(value)); },
  removeItem: (key) => { memory.delete(key); },
  clear: () => { memory.clear(); },
};
Object.defineProperty(window, 'localStorage', { configurable: true, value: storage });
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: storage });

// Per-element media element state machine for jsdom (supports dual-deck engines).
interface MediaState { paused: boolean; currentTime: number; volume: number; muted: boolean; duration: number }
const mediaStates = new WeakMap<HTMLMediaElement, MediaState>();
function stateOf(el: HTMLMediaElement): MediaState {
  let st = mediaStates.get(el);
  if (!st) {
    st = { paused: true, currentTime: 0, volume: 1, muted: false, duration: 180 };
    mediaStates.set(el, st);
  }
  return st;
}

Object.defineProperty(HTMLMediaElement.prototype, 'paused', {
  configurable: true,
  get(this: HTMLMediaElement) { return stateOf(this).paused; },
});
Object.defineProperty(HTMLMediaElement.prototype, 'currentTime', {
  configurable: true,
  get(this: HTMLMediaElement) { return stateOf(this).currentTime; },
  set(this: HTMLMediaElement, v: number) {
    stateOf(this).currentTime = Math.max(0, Number(v) || 0);
  },
});
Object.defineProperty(HTMLMediaElement.prototype, 'volume', {
  configurable: true,
  get(this: HTMLMediaElement) { return stateOf(this).volume; },
  set(this: HTMLMediaElement, v: number) {
    stateOf(this).volume = Math.max(0, Math.min(1, Number(v) || 0));
  },
});
Object.defineProperty(HTMLMediaElement.prototype, 'muted', {
  configurable: true,
  get(this: HTMLMediaElement) { return stateOf(this).muted; },
  set(this: HTMLMediaElement, v: boolean) { stateOf(this).muted = Boolean(v); },
});
Object.defineProperty(HTMLMediaElement.prototype, 'duration', {
  configurable: true,
  get(this: HTMLMediaElement) { return stateOf(this).duration; },
  set(this: HTMLMediaElement, v: number) { stateOf(this).duration = v; },
});
Object.defineProperty(HTMLMediaElement.prototype, 'load', {
  configurable: true,
  value: function (this: HTMLMediaElement) {
    stateOf(this).currentTime = 0;
  },
});
Object.defineProperty(HTMLMediaElement.prototype, 'pause', {
  configurable: true,
  value: function (this: HTMLMediaElement) {
    const st = stateOf(this);
    if (!st.paused) {
      st.paused = true;
      this.dispatchEvent(new Event('pause'));
    }
  },
});
Object.defineProperty(HTMLMediaElement.prototype, 'play', {
  configurable: true,
  value: function (this: HTMLMediaElement) {
    const st = stateOf(this);
    st.paused = false;
    this.dispatchEvent(new Event('play'));
    return Promise.resolve();
  },
});

beforeEach(() => {
  memory.clear();
});

if (!window.matchMedia) {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  });
}

if (!Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = vi.fn();
}
