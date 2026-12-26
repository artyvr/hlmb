import { crossfadeEnvelopeGains } from './crossfade';
import { defaultEQ, EQ_FREQUENCIES, type EQState } from './eq';

type AudioContextCtor = typeof AudioContext;

export type EngineEventType =
  | 'timeupdate'
  | 'loadedmetadata'
  | 'durationchange'
  | 'play'
  | 'pause'
  | 'ended'
  | 'error'
  | 'emptied';

export type EngineListener = (type: EngineEventType, el: HTMLAudioElement) => void;

interface Deck {
  el: HTMLAudioElement;
  source: MediaElementAudioSourceNode | null;
  deckGain: GainNode | null;
  rgGain: GainNode | null;
  /** Envelope factor 0..1 used when Web Audio gain nodes are unavailable. */
  envelope: number;
  rgMultiplier: number;
}

interface CrossfadeState {
  id: number;
  outDeck: Deck;
  inDeck: Deck;
  durationSec: number;
  started: boolean;
  cancelled: boolean;
  startOutGain: number;
  timer?: number;
  interval?: number;
}

const clamp01 = (v: number) => Math.max(0, Math.min(1, v));

function setGainValue(gain: GainNode, value: number, ctx: AudioContext | null): void {
  try {
    if (ctx) {
      gain.gain.cancelScheduledValues(ctx.currentTime);
      gain.gain.setValueAtTime(value, ctx.currentTime);
    } else {
      gain.gain.value = value;
    }
  } catch {
    gain.gain.value = value;
  }
}

/**
 * Dual-deck HTML5 audio engine with Web Audio graph:
 *   each deck: <audio> -> MediaElementSource -> deckGain (crossfade envelope) -> rgGain (ReplayGain)
 *   shared:    rgGainA & rgGainB -> 10 peaking BiquadFilters -> masterGain (user volume)
 *              -> DynamicsCompressor limiter (if available) -> destination
 *
 * When Web Audio is unavailable (or before first gesture), crossfade falls back to
 * animating each element's `.volume` scaled by user volume, and ReplayGain cannot be
 * applied (falls back to 1x gain multiplier). `engine.audio` always references the
 * active deck (the incoming track from the moment a crossfade starts).
 */
export class AudioEngine {
  private decks: [Deck, Deck];
  private activeIdx = 0;
  private ctx: AudioContext | null = null;
  private filters: BiquadFilterNode[] = [];
  private gain: GainNode | null = null;
  private volume = 1;
  private muted = false;
  private eq: EQState = defaultEQ();
  private crossfade: CrossfadeState | null = null;
  private cfSeq = 0;
  private seekCleanups = new Map<HTMLAudioElement, () => void>();
  private listeners = new Set<EngineListener>();
  private nativeCleanup: Array<() => void> = [];

  constructor() {
    const makeDeck = (): Deck => {
      const el = new Audio();
      el.preload = 'auto';
      return { el, source: null, deckGain: null, rgGain: null, envelope: 1, rgMultiplier: 1 };
    };
    this.decks = [makeDeck(), makeDeck()];

    const types: EngineEventType[] = [
      'timeupdate', 'loadedmetadata', 'durationchange', 'play', 'pause', 'ended', 'error', 'emptied',
    ];
    for (const deck of this.decks) {
      for (const type of types) {
        const handler = () => this.emit(type, deck.el);
        deck.el.addEventListener(type, handler);
        this.nativeCleanup.push(() => deck.el.removeEventListener(type, handler));
      }
    }
  }

  /** The active HTMLAudioElement (incoming deck during a crossfade). */
  get audio(): HTMLAudioElement {
    return this.decks[this.activeIdx].el;
  }

  get inactiveAudio(): HTMLAudioElement {
    return this.decks[1 - this.activeIdx].el;
  }

  get elements(): HTMLAudioElement[] {
    return this.decks.map((d) => d.el);
  }

  isActiveElement(el: HTMLAudioElement): boolean {
    return el === this.audio;
  }

  isCrossfading(): boolean {
    return this.crossfade !== null && !this.crossfade.cancelled;
  }

  hasWebAudioGraph(): boolean {
    return Boolean(this.ctx && this.gain);
  }

  subscribe(listener: EngineListener): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  private emit(type: EngineEventType, el: HTMLAudioElement): void {
    for (const l of [...this.listeners]) {
      try {
        l(type, el);
      } catch {
        // Never let one listener break media event dispatch.
      }
    }
  }

  /** Must be called from a user gesture on first use (autoplay policy). */
  ensureGraph(): void {
    if (this.ctx && this.ctx.state === 'closed') {
      // Context was closed externally; recreate cleanly.
      this.ctx = null;
      this.gain = null;
      this.filters = [];
      for (const d of this.decks) {
        d.source = null;
        d.deckGain = null;
        d.rgGain = null;
      }
    }
    if (this.ctx) {
      if (this.ctx.state === 'suspended') void this.ctx.resume().catch(() => undefined);
      return;
    }
    const ctor: AudioContextCtor | undefined =
      typeof window !== 'undefined'
        ? (window.AudioContext ?? (window as unknown as { webkitAudioContext?: AudioContextCtor }).webkitAudioContext)
        : undefined;
    if (!ctor) return;
    this.setupGraph(ctor);
  }

  private setupGraph(ctor: AudioContextCtor): void {
    let ctx: AudioContext | null = null;
    try {
      ctx = new ctor();
      const filters = EQ_FREQUENCIES.map((freq) => {
        const f = ctx!.createBiquadFilter();
        f.type = 'peaking';
        f.frequency.value = freq;
        f.Q.value = 1.0;
        return f;
      });
      const masterGain = ctx.createGain();

      const deckGains: GainNode[] = [];
      const rgGains: GainNode[] = [];
      const sources: MediaElementAudioSourceNode[] = [];
      for (const deck of this.decks) {
        const source = ctx.createMediaElementSource(deck.el);
        const dg = ctx.createGain();
        const rg = ctx.createGain();
        source.connect(dg);
        dg.connect(rg);
        sources.push(source);
        deckGains.push(dg);
        rgGains.push(rg);
      }

      for (const rg of rgGains) rg.connect(filters[0]);
      for (let i = 0; i < filters.length - 1; i++) filters[i].connect(filters[i + 1]);

      let compressor: DynamicsCompressorNode | null = null;
      if (typeof ctx.createDynamicsCompressor === 'function') {
        try {
          compressor = ctx.createDynamicsCompressor();
          compressor.threshold.value = -2;
          compressor.knee.value = 0;
          compressor.ratio.value = 20;
          compressor.attack.value = 0.003;
          compressor.release.value = 0.25;
        } catch {
          compressor = null;
        }
      }

      filters[filters.length - 1].connect(masterGain);
      if (compressor) {
        masterGain.connect(compressor);
        compressor.connect(ctx.destination);
      } else {
        masterGain.connect(ctx.destination);
      }

      this.ctx = ctx;
      this.filters = filters;
      this.gain = masterGain;
      this.decks.forEach((deck, i) => {
        deck.source = sources[i];
        deck.deckGain = deckGains[i];
        deck.rgGain = rgGains[i];
        setGainValue(deck.rgGain, deck.rgMultiplier, ctx);
      });
      if (ctx.state === 'suspended') void ctx.resume().catch(() => undefined);
      this.applyEQ();
      this.applyVolume();
    } catch {
      if (ctx) {
        try { void ctx.close(); } catch { /* ignore */ }
      }
      this.ctx = null;
      this.filters = [];
      this.gain = null;
      for (const d of this.decks) {
        d.source = null;
        d.deckGain = null;
        d.rgGain = null;
      }
      this.applyVolume();
    }
  }

  private applyEQ(): void {
    for (let i = 0; i < this.filters.length; i++) {
      this.filters[i].gain.value = this.eq.enabled ? this.eq.bands[i] ?? 0 : 0;
    }
  }

  private applyVolume(): void {
    const master = this.muted ? 0 : this.volume;
    if (this.gain) {
      this.gain.gain.value = master;
      for (const d of this.decks) {
        // Element volume stays at 1 when routed through Web Audio gain nodes.
        d.el.volume = 1;
      }
    } else {
      for (const d of this.decks) {
        d.el.volume = clamp01(master * d.envelope);
      }
    }
  }

  setEQ(eq: EQState): void {
    this.eq = eq;
    this.applyEQ();
  }

  setVolume(volume: number): void {
    this.volume = Math.max(0, Math.min(1, volume));
    if (this.volume > 0) this.muted = false;
    this.applyVolume();
  }

  setMuted(muted: boolean): void {
    this.muted = muted;
    this.applyVolume();
  }

  getVolume(): number {
    return this.volume;
  }

  isMuted(): boolean {
    return this.muted;
  }

  /** Set ReplayGain linear multiplier for the currently active deck. */
  setReplayGainMultiplier(mult: number): void {
    const safe = Number.isFinite(mult) && mult > 0 ? Math.max(0.1, Math.min(4, mult)) : 1;
    const active = this.decks[this.activeIdx];
    active.rgMultiplier = safe;
    if (active.rgGain) setGainValue(active.rgGain, safe, this.ctx);
  }

  getReplayGainMultiplier(): number {
    return this.decks[this.activeIdx].rgMultiplier;
  }

  private clearSeekListener(el: HTMLAudioElement): void {
    this.seekCleanups.get(el)?.();
    this.seekCleanups.delete(el);
  }

  private seekElement(el: HTMLAudioElement, seconds: number): void {
    this.clearSeekListener(el);
    if (!Number.isFinite(seconds) || seconds < 0) seconds = 0;
    const apply = () => {
      try { el.currentTime = seconds; } catch { /* metadata not ready */ }
    };
    apply();
    // If metadata is already available, currentTime assignment took effect directly.
    // Attaching a future `loadedmetadata` listener here would never fire for this
    // seek and would instead hijack the NEXT track loaded into the same element.
    if (el.readyState >= 1) return;
    const onMeta = () => {
      el.removeEventListener('loadedmetadata', onMeta);
      this.seekCleanups.delete(el);
      if (Math.abs((el.currentTime || 0) - seconds) > 0.35) apply();
    };
    el.addEventListener('loadedmetadata', onMeta);
    this.seekCleanups.set(el, () => el.removeEventListener('loadedmetadata', onMeta));
  }

  private retireDeck(deck: Deck): void {
    const idx = this.decks.indexOf(deck);
    if (idx >= 0) this.clearSeekListener(deck.el);
    try { deck.el.pause(); } catch { /* ignore */ }
    deck.el.removeAttribute('src');
    try { deck.el.load(); } catch { /* ignore */ }
    deck.envelope = 1;
    if (deck.deckGain) setGainValue(deck.deckGain, 1, this.ctx);
    deck.el.volume = this.gain ? 1 : clamp01(this.muted ? 0 : this.volume);
  }

  private clearCrossfadeHandles(state: CrossfadeState): void {
    if (state.timer !== undefined) {
      window.clearTimeout(state.timer);
      state.timer = undefined;
    }
    if (state.interval !== undefined) {
      window.clearInterval(state.interval);
      state.interval = undefined;
    }
  }

  /**
   * Cancel any running crossfade immediately:
   * - stops & unloads the outgoing (retired) deck so no stream leaks;
   * - restores active (incoming) deck gain envelope to full 1x;
   * - keeps the active deck at its current playback position (caller decides pause/seek/load next).
   */
  cancelCrossfade(): void {
    const state = this.crossfade;
    if (!state) return;
    state.cancelled = true;
    this.crossfade = null;
    this.clearCrossfadeHandles(state);
    state.inDeck.envelope = 1;
    if (state.inDeck.deckGain) setGainValue(state.inDeck.deckGain, 1, this.ctx);
    this.applyVolume();
    this.retireDeck(state.outDeck);
  }

  private finishCrossfade(id: number): void {
    const state = this.crossfade;
    if (!state || state.id !== id || state.cancelled) return;
    this.crossfade = null;
    this.clearCrossfadeHandles(state);
    state.inDeck.envelope = 1;
    if (state.inDeck.deckGain) setGainValue(state.inDeck.deckGain, 1, this.ctx);
    this.retireDeck(state.outDeck);
    this.applyVolume();
  }

  /** Stop playback and unload audio from both decks without assigning an empty src URL. */
  clear(): void {
    this.cancelCrossfade();
    for (const d of this.decks) this.retireDeck(d);
  }

  /**
   * Normal (non-crossfade) load into the active deck. Retires the other deck and cancels
   * any in-flight crossfade so only one stream is active afterwards.
   */
  load(src: string, opts?: { replayGainMultiplier?: number }): void {
    this.cancelCrossfade();
    const active = this.decks[this.activeIdx];
    const other = this.decks[1 - this.activeIdx];
    // Loading a new source supersedes any pending pre-metadata seek on this deck.
    this.clearSeekListener(active.el);
    if (other.el.getAttribute('src')) this.retireDeck(other);
    active.envelope = 1;
    if (active.deckGain) setGainValue(active.deckGain, 1, this.ctx);
    const rg = opts?.replayGainMultiplier && Number.isFinite(opts.replayGainMultiplier)
      ? Math.max(0.1, Math.min(4, opts.replayGainMultiplier))
      : 1;
    active.rgMultiplier = rg;
    if (active.rgGain) setGainValue(active.rgGain, rg, this.ctx);
    this.applyVolume();
    active.el.src = src;
    active.el.load();
  }

  /**
   * Starts playback of `src` on the inactive deck and crossfades to it over `seconds`.
   * Ownership switches to the incoming deck immediately (so `audio`, position, and UI
   * track identity refer to the new track throughout the fade). On completion the old
   * deck is paused, its `src` removed, and its gain reset.
   */
  async crossfadeTo(
    src: string,
    seconds: number,
    opts?: { startTime?: number; replayGainMultiplier?: number },
  ): Promise<void> {
    const dur = Math.max(0.1, Number.isFinite(seconds) ? seconds : 1);
    this.ensureGraph();
    if (this.ctx && this.ctx.state === 'suspended') void this.ctx.resume().catch(() => undefined);

    // Cancel any existing fade; current active deck becomes the new outgoing deck.
    if (this.crossfade) {
      this.cancelCrossfade();
    }

    const outDeck = this.decks[this.activeIdx];
    const inIdx = 1 - this.activeIdx;
    const inDeck = this.decks[inIdx];
    this.retireDeck(inDeck);

    const startOutGain = outDeck.envelope;
    outDeck.envelope = startOutGain;
    inDeck.envelope = 0;
    const rg = opts?.replayGainMultiplier && Number.isFinite(opts.replayGainMultiplier)
      ? Math.max(0.1, Math.min(4, opts.replayGainMultiplier))
      : 1;
    inDeck.rgMultiplier = rg;
    if (inDeck.rgGain) setGainValue(inDeck.rgGain, rg, this.ctx);

    // Prepare incoming deck at zero envelope before starting playback.
    if (inDeck.deckGain) setGainValue(inDeck.deckGain, 0, this.ctx);
    else inDeck.el.volume = 0;

    inDeck.el.src = src;
    inDeck.el.load();
    const startTime = Math.max(0, opts?.startTime ?? 0);
    if (startTime > 0) this.seekElement(inDeck.el, startTime);

    // Switch active ownership now; UI active track = incoming deck.
    this.activeIdx = inIdx;

    const state: CrossfadeState = {
      id: ++this.cfSeq,
      outDeck,
      inDeck,
      durationSec: dur,
      started: false,
      cancelled: false,
      startOutGain,
    };
    this.crossfade = state;

    try {
      await inDeck.el.play();
    } catch (err) {
      if (this.crossfade === state && !state.cancelled) {
        // Roll back to the still-playing outgoing deck if start failed.
        this.crossfade = null;
        state.cancelled = true;
        this.activeIdx = this.decks.indexOf(outDeck);
        outDeck.envelope = 1;
        if (outDeck.deckGain) setGainValue(outDeck.deckGain, 1, this.ctx);
        this.applyVolume();
        this.retireDeck(inDeck);
      }
      throw err;
    }

    if (this.crossfade !== state || state.cancelled) return;
    state.started = true;

    const ctx = this.ctx;
    if (ctx && outDeck.deckGain && inDeck.deckGain) {
      const now = ctx.currentTime;
      try {
        outDeck.deckGain.gain.cancelScheduledValues(now);
        outDeck.deckGain.gain.setValueAtTime(startOutGain, now);
        outDeck.deckGain.gain.linearRampToValueAtTime(0, now + dur);
        inDeck.deckGain.gain.cancelScheduledValues(now);
        inDeck.deckGain.gain.setValueAtTime(0, now);
        inDeck.deckGain.gain.linearRampToValueAtTime(1, now + dur);
      } catch {
        // Fall through to timer-envelope fallback below if ramp scheduling fails.
        this.startFallbackEnvelope(state);
        return;
      }
      // Also track progress on envelopes so chaining a new fade mid-ramp starts smoothly.
      const rampStart = Date.now();
      state.interval = window.setInterval(() => {
        const p = Math.min(1, (Date.now() - rampStart) / (dur * 1000));
        const g = crossfadeEnvelopeGains(p);
        outDeck.envelope = startOutGain * g.out;
        inDeck.envelope = g.in;
      }, 100);
      state.timer = window.setTimeout(() => this.finishCrossfade(state.id), dur * 1000 + 80);
    } else {
      this.startFallbackEnvelope(state);
    }
  }

  private startFallbackEnvelope(state: CrossfadeState): void {
    const { outDeck, inDeck, durationSec: dur } = state;
    const startedAt = Date.now();
    const step = () => {
      if (this.crossfade !== state || state.cancelled) return;
      const progress = Math.min(1, (Date.now() - startedAt) / (dur * 1000));
      const { out, in: incoming } = crossfadeEnvelopeGains(progress);
      outDeck.envelope = state.startOutGain * out;
      inDeck.envelope = incoming;
      this.applyVolume();
      if (progress >= 1) this.finishCrossfade(state.id);
    };
    step();
    state.interval = window.setInterval(step, 40);
    // Backup timer in case interval throttled; finishCrossfade is idempotent.
    state.timer = window.setTimeout(() => {
      if (this.crossfade === state && !state.cancelled) {
        state.inDeck.envelope = 1;
        state.outDeck.envelope = 0;
        this.finishCrossfade(state.id);
      }
    }, dur * 1000 + 120);
  }

  play(): Promise<void> {
    this.ensureGraph();
    if (this.ctx?.state === 'suspended') void this.ctx.resume().catch(() => undefined);
    return this.audio.play();
  }

  pause(): void {
    this.cancelCrossfade();
    for (const d of this.decks) {
      try { d.el.pause(); } catch { /* ignore */ }
    }
  }

  seek(seconds: number): void {
    this.cancelCrossfade();
    this.seekElement(this.audio, seconds);
  }

  destroy(): void {
    this.cancelCrossfade();
    this.listeners.clear();
    for (const fn of this.nativeCleanup) fn();
    this.nativeCleanup = [];
    for (const [, cleanup] of this.seekCleanups) cleanup();
    this.seekCleanups.clear();
    for (const d of this.decks) this.retireDeck(d);
    if (this.ctx && this.ctx.state !== 'closed') {
      try { void this.ctx.close(); } catch { /* ignore */ }
    }
    this.ctx = null;
    this.filters = [];
    this.gain = null;
  }
}
