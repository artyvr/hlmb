import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AudioEngine } from './audioEngine';
import { presetEQ } from './eq';

interface MockParam {
  value: number;
  cancelScheduledValues: ReturnType<typeof vi.fn>;
  setValueAtTime: ReturnType<typeof vi.fn>;
  linearRampToValueAtTime: ReturnType<typeof vi.fn>;
}

function makeParam(initial = 1): MockParam {
  const p: MockParam = {
    value: initial,
    cancelScheduledValues: vi.fn(),
    setValueAtTime: vi.fn((v: number) => { p.value = v; }),
    linearRampToValueAtTime: vi.fn(),
  };
  return p;
}

class FakeAudioContext {
  static instances: FakeAudioContext[] = [];
  currentTime = 50;
  state = 'running';
  destination = { connect: vi.fn() };
  gains: Array<{ gain: MockParam; connect: ReturnType<typeof vi.fn> }> = [];
  filters: Array<{ gain: MockParam; frequency: { value: number }; Q: { value: number }; type: string; connect: ReturnType<typeof vi.fn> }> = [];
  sources: Array<{ el: HTMLMediaElement; connect: ReturnType<typeof vi.fn> }> = [];
  compressors: Array<Record<string, { value: number } | ReturnType<typeof vi.fn>>> = [];
  resume = vi.fn(() => Promise.resolve());
  close = vi.fn(() => { this.state = 'closed'; return Promise.resolve(); });

  constructor() {
    FakeAudioContext.instances.push(this);
  }

  createGain() {
    const g = { gain: makeParam(1), connect: vi.fn() };
    this.gains.push(g);
    return g;
  }

  createBiquadFilter() {
    const f = { type: 'peaking', frequency: { value: 0 }, Q: { value: 0 }, gain: makeParam(0), connect: vi.fn() };
    this.filters.push(f);
    return f;
  }

  createMediaElementSource(el: HTMLMediaElement) {
    const s = { el, connect: vi.fn() };
    this.sources.push(s);
    return s;
  }

  createDynamicsCompressor() {
    const c = {
      threshold: { value: 0 }, knee: { value: 0 }, ratio: { value: 0 },
      attack: { value: 0 }, release: { value: 0 }, connect: vi.fn(),
    };
    this.compressors.push(c as never);
    return c;
  }
}

function installFakeAudioContext(): void {
  FakeAudioContext.instances = [];
  vi.stubGlobal('AudioContext', FakeAudioContext);
  (window as unknown as { AudioContext?: unknown }).AudioContext = FakeAudioContext;
}

function removeAudioContext(): void {
  delete (window as unknown as { AudioContext?: unknown }).AudioContext;
  vi.stubGlobal('AudioContext', undefined);
}

describe('AudioEngine', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    removeAudioContext();
  });

  describe('with Web Audio graph', () => {
    beforeEach(() => installFakeAudioContext());

    it('builds dual-deck graph (deckGain -> rgGain -> EQ -> masterGain -> compressor -> destination)', () => {
      const engine = new AudioEngine();
      engine.ensureGraph();
      expect(FakeAudioContext.instances).toHaveLength(1);
      const ctx = FakeAudioContext.instances[0];
      // gains: 0 master, 1 deckA gain, 2 deckA rg, 3 deckB gain, 4 deckB rg
      expect(ctx.gains).toHaveLength(5);
      expect(ctx.filters).toHaveLength(10);
      expect(ctx.sources).toHaveLength(2);
      expect(engine.elements).toHaveLength(2);
      expect(engine.audio).toBe(ctx.sources[0].el);
      expect(engine.inactiveAudio).toBe(ctx.sources[1].el);
      expect(ctx.sources[0].connect).toHaveBeenCalledWith(ctx.gains[1]);
      expect(ctx.gains[1].connect).toHaveBeenCalledWith(ctx.gains[2]);
      expect(ctx.gains[2].connect).toHaveBeenCalledWith(ctx.filters[0]);
      expect(ctx.gains[4].connect).toHaveBeenCalledWith(ctx.filters[0]);
      expect(ctx.compressors).toHaveLength(1);
      expect(ctx.gains[0].connect).toHaveBeenCalledWith(ctx.compressors[0]);

      engine.setEQ(presetEQ('Bass Boost'));
      expect(ctx.filters[0].gain.value).toBe(7);
      engine.destroy();
    });

    it('applies volume on master gain and keeps element volumes at 1; mute silences master gain', () => {
      const engine = new AudioEngine();
      engine.setVolume(0.4);
      engine.ensureGraph();
      const ctx = FakeAudioContext.instances[0];
      expect(ctx.gains[0].gain.value).toBeCloseTo(0.4);
      expect(engine.audio.volume).toBe(1);
      engine.setMuted(true);
      expect(ctx.gains[0].gain.value).toBe(0);
      engine.setVolume(0.9);
      expect(engine.isMuted()).toBe(false); // raising volume un-mutes
      expect(ctx.gains[0].gain.value).toBeCloseTo(0.9);
      engine.destroy();
    });

    it('sets ReplayGain multiplier on the active deck rgGain with clamping', () => {
      const engine = new AudioEngine();
      engine.ensureGraph();
      const ctx = FakeAudioContext.instances[0];
      engine.setReplayGainMultiplier(2);
      expect(ctx.gains[2].gain.value).toBe(2); // deck A rgGain
      expect(engine.getReplayGainMultiplier()).toBe(2);
      engine.setReplayGainMultiplier(50);
      expect(engine.getReplayGainMultiplier()).toBe(4);
      engine.setReplayGainMultiplier(0.001);
      expect(engine.getReplayGainMultiplier()).toBe(0.1);
      engine.destroy();
    });

    it('crossfadeTo switches active deck immediately, schedules gain ramps, and retires old deck', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
      const engine = new AudioEngine();
      engine.ensureGraph();
      const ctx = FakeAudioContext.instances[0];
      engine.load('http://localhost/a.mp3', { replayGainMultiplier: 0.5 });
      await engine.play();
      const deckA = ctx.sources[0].el;
      const deckB = ctx.sources[1].el;
      expect(deckA.paused).toBe(false);

      const events: string[] = [];
      engine.subscribe((type, el) => {
        if (type === 'play') events.push(`${type}:${el === engine.audio ? 'active' : 'stale'}`);
      });

      await engine.crossfadeTo('http://localhost/b.mp3', 3, { replayGainMultiplier: 0.25 });
      expect(engine.audio).toBe(deckB); // ownership switched to incoming deck
      expect(engine.isCrossfading()).toBe(true);
      expect(deckB.paused).toBe(false);
      expect(deckA.paused).toBe(false); // still fading out underneath
      expect(ctx.gains[4].gain.value).toBe(0.25); // deck B rgGain set to incoming track RG

      // Outgoing deckGain ramps 1 -> 0 over 3s; incoming deckGain ramps 0 -> 1.
      expect(ctx.gains[1].gain.linearRampToValueAtTime).toHaveBeenCalledWith(0, ctx.currentTime + 3);
      expect(ctx.gains[3].gain.linearRampToValueAtTime).toHaveBeenCalledWith(1, ctx.currentTime + 3);

      // Advance to end of crossfade -> old deck stopped & unloaded so stream doesn't leak.
      await vi.advanceTimersByTimeAsync(3200);
      expect(engine.isCrossfading()).toBe(false);
      expect(deckA.paused).toBe(true);
      expect(deckA.getAttribute('src')).toBeNull();
      expect(ctx.gains[1].gain.value).toBe(1); // retired deck gain reset to 1 for future reuse
      expect(deckB.paused).toBe(false); // new track keeps playing
      expect(events.some((e) => e === 'play:active')).toBe(true);
      engine.destroy();
    });

    it('pause() during crossfade cancels fade and pauses both decks', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
      const engine = new AudioEngine();
      engine.ensureGraph();
      engine.load('a.mp3');
      await engine.play();
      const deckA = engine.audio;
      await engine.crossfadeTo('b.mp3', 5);
      expect(engine.isCrossfading()).toBe(true);
      engine.pause();
      expect(engine.isCrossfading()).toBe(false);
      expect(engine.audio.paused).toBe(true);
      expect(deckA.paused).toBe(true);
      expect(deckA.getAttribute('src')).toBeNull();
      engine.destroy();
    });

    it('seek() during crossfade cancels fade, keeps active deck at full gain and seeks it', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
      const engine = new AudioEngine();
      engine.ensureGraph();
      const ctx = FakeAudioContext.instances[0];
      engine.load('a.mp3');
      await engine.play();
      const deckA = engine.audio;
      await engine.crossfadeTo('b.mp3', 5);
      const activeDeckGain = ctx.gains[3];
      engine.seek(21);
      expect(engine.isCrossfading()).toBe(false);
      expect(engine.audio.currentTime).toBe(21);
      expect(deckA.getAttribute('src')).toBeNull();
      // Active deck gain reset immediately to 1 (not stuck mid-ramp).
      expect(activeDeckGain.gain.value).toBe(1);
      engine.destroy();
    });

    it('rapid consecutive crossfades cancel previous fade and leak no streams', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
      const engine = new AudioEngine();
      engine.ensureGraph();
      engine.load('a.mp3');
      await engine.play();
      const firstCross = engine.crossfadeTo('b.mp3', 5);
      await vi.advanceTimersByTimeAsync(500); // halfway-ish through first fade
      const secondCross = engine.crossfadeTo('c.mp3', 2);
      await Promise.all([firstCross, secondCross]);
      expect(engine.audio.src).toContain('c.mp3');
      await vi.advanceTimersByTimeAsync(2300);
      expect(engine.isCrossfading()).toBe(false);
      const playingDecks = engine.elements.filter((el) => !el.paused);
      const withSrc = engine.elements.filter((el) => el.getAttribute('src'));
      expect(playingDecks).toHaveLength(1);
      expect(withSrc).toHaveLength(1);
      expect(withSrc[0].src).toContain('c.mp3');
      engine.destroy();
    });

    it('rolls back cleanly when browser autoplay rejects crossfade play()', async () => {
      const engine = new AudioEngine();
      engine.ensureGraph();
      engine.load('a.mp3');
      await engine.play();
      const deckA = engine.audio;
      const deckB = engine.inactiveAudio;
      const origPlay = deckB.play;
      vi.spyOn(deckB, 'play').mockImplementationOnce(() => Promise.reject(new DOMException('Blocked', 'NotAllowedError')));
      void origPlay;

      await expect(engine.crossfadeTo('b.mp3', 3)).rejects.toMatchObject({ name: 'NotAllowedError' });
      expect(engine.isCrossfading()).toBe(false);
      expect(engine.audio).toBe(deckA); // rolled back to outgoing deck
      expect(deckA.paused).toBe(false); // original keeps playing
      expect(deckB.getAttribute('src')).toBeNull();
      engine.destroy();
    });
  });

  describe('fallback without Web Audio', () => {
    beforeEach(() => removeAudioContext());

    it('sets element volume directly when graph unavailable', () => {
      const engine = new AudioEngine();
      engine.setVolume(0.6);
      engine.ensureGraph();
      expect(engine.audio.volume).toBeCloseTo(0.6);
      engine.setMuted(true);
      expect(engine.audio.volume).toBe(0);
      engine.destroy();
    });

    it('crossfades using audio.volume envelopes and releases old stream at end', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
      const engine = new AudioEngine();
      engine.setVolume(0.8);
      engine.load('a.mp3');
      await engine.play();
      const deckA = engine.audio;

      await engine.crossfadeTo('b.mp3', 2);
      expect(engine.isCrossfading()).toBe(true);
      expect(deckA.volume).toBeCloseTo(0.8);

      await vi.advanceTimersByTimeAsync(1000); // 50% through 2s fade
      expect(engine.audio.volume).toBeCloseTo(0.4, 1);
      expect(deckA.volume).toBeCloseTo(0.4, 1);

      await vi.advanceTimersByTimeAsync(1200); // past end
      expect(engine.isCrossfading()).toBe(false);
      expect(deckA.paused).toBe(true);
      expect(deckA.getAttribute('src')).toBeNull();
      expect(engine.audio.volume).toBeCloseTo(0.8);
      engine.destroy();
    });
  });

  it('seek before metadata does not hijack the next track loaded into the same element', () => {
    installFakeAudioContext();
    const engine = new AudioEngine();
    // Engine audio element has readyState 0 in jsdom by default -> registers listener.
    expect(engine.audio.readyState).toBe(0);
    engine.seek(62);
    expect(engine.audio.currentTime).toBe(62);

    // Load a new track into the SAME active deck and fire its metadata event.
    engine.load('http://localhost/next-track.mp3');
    engine.audio.dispatchEvent(new Event('loadedmetadata'));
    // Must remain at 0 (start of new track), not jump back to stale seek 62s.
    expect(engine.audio.currentTime).toBe(0);
    engine.destroy();
  });

  it('seek when metadata is already ready attaches no future loadedmetadata override', () => {
    installFakeAudioContext();
    const engine = new AudioEngine();
    Object.defineProperty(engine.audio, 'readyState', { value: 4, configurable: true });
    engine.seek(21);
    expect(engine.audio.currentTime).toBe(21);
    // Even if loadedmetadata fired later (e.g. stream reload), position must not be forced.
    engine.audio.currentTime = 5;
    engine.audio.dispatchEvent(new Event('loadedmetadata'));
    expect(engine.audio.currentTime).toBe(5);
    engine.destroy();
  });
});
