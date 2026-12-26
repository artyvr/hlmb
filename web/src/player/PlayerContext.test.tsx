import { useRef } from 'react';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as clientMod from '../api/client';
import { api, tokens } from '../api/client';
import type { User } from '../api/types';
import { AuthProvider, useAuth } from '../auth/AuthContext';
import { testTracks, testUser } from '../test/fixtures';
import { publishRefresh } from '../ws/useEvents';
import { AudioEngine } from './audioEngine';
import { EQ_PRESETS, presetEQ } from './eq';
import { PlayerProvider, usePlayer } from './PlayerContext';

const track1 = testTracks[0];
const track2 = testTracks[1];
const track3 = { ...track1, id: 'ffffffff-ffff-4fff-8fff-ffffffffffff', title: 'Third Song' };

let createdAudios: HTMLAudioElement[] = [];

function captureAudioElements() {
  const RealAudio = window.Audio;
  createdAudios = [];
  vi.stubGlobal('Audio', class extends RealAudio {
    constructor() {
      super();
      createdAudios.push(this);
    }
  });
}

function activeAudioEl(): HTMLAudioElement {
  const withSrc = createdAudios.filter((a) => a.getAttribute('src'));
  if (withSrc.length === 0) throw new Error('No audio element has a src');
  return withSrc[withSrc.length - 1];
}

function audioWithTrack(trackId: string): HTMLAudioElement | undefined {
  return createdAudios.find((a) => (a.getAttribute('src') ?? '').includes(trackId));
}

function Harness() {
  const p = usePlayer();
  const auth = useAuth();
  const counter = useRef(0);
  return (
    <div>
      <div data-testid="user">{auth.user?.username ?? 'anon'}</div>
      <div data-testid="current">{p.currentTrack?.title ?? 'none'}</div>
      <div data-testid="playing">{String(p.playing)}</div>
      <div data-testid="index">{p.currentIndex}</div>
      <div data-testid="queue">{p.queue.length}</div>
      <div data-testid="time">{p.currentTime}</div>
      <div data-testid="volume">{p.volume}</div>
      <div data-testid="muted">{String(p.muted)}</div>
      <div data-testid="shuffle">{String(p.shuffle)}</div>
      <div data-testid="repeat">{p.repeat}</div>
      <div data-testid="quality">{p.quality}</div>
      <div data-testid="cf">{p.crossfadeSeconds}</div>
      <div data-testid="rg">{p.replaygainMode}</div>
      <div data-testid="lyricsSize">{p.lyricsFontSize}</div>
      <div data-testid="eq">{p.eq.enabled ? p.eq.preset : 'off'}:{p.eq.bands.join(',')}</div>
      <div data-testid="active-lyric">{p.activeLyricLine()}</div>
      <div data-testid="error">{p.error ?? ''}</div>
      <div data-testid="favTrack">{String(p.isFavorite('track', track1.id))}</div>
      <div data-testid="favSharedAlbum">{String(p.isFavorite('album', 'shared-1'))}</div>
      <div data-testid="favSharedTrack">{String(p.isFavorite('track', 'shared-1'))}</div>

      <button onClick={() => p.playTracks(testTracks, 0)}>play</button>
      <button onClick={() => p.playTracks([track1], 0)}>playSingle</button>
      <button onClick={() => p.playTracks([track1, track2, track3], 0)}>play3</button>
      <button onClick={() => p.playTrack(track3)}>playTrack3</button>
      <button onClick={() => p.next()}>next</button>
      <button onClick={() => p.prev()}>prev</button>
      <button onClick={() => p.togglePlay()}>togglePlay</button>
      <button onClick={() => p.seek(42)}>seek</button>
      <button onClick={() => p.seek(50)}>seek50</button>
      <button onClick={() => p.setVolume(0.35)}>volume</button>
      <button onClick={() => p.toggleMute()}>mute</button>
      <button onClick={() => p.toggleShuffle()}>shuffle</button>
      <button onClick={() => p.cycleRepeat()}>repeat</button>
      <button onClick={() => p.setQuality('aac')}>quality</button>
      <button onClick={() => p.setQuality('mp3')}>qualityMp3</button>
      <button onClick={() => p.addToQueue([track1])}>addToQueue</button>
      <button onClick={() => p.removeFromQueue(0)}>removeFirst</button>
      <button onClick={() => p.removeFromQueue(p.currentIndex)}>removeCurrent</button>
      <button onClick={() => p.applyEQPreset('Bass Boost')}>bass</button>
      <button onClick={() => p.setEQBand(0, 11)}>band0</button>
      <button onClick={() => { counter.current += 1; p.setEQBand(0, counter.current % 12); }}>bumpBand</button>
      <button onClick={() => p.toggleEQ()}>toggleEQ</button>
      <button onClick={() => p.clearQueue()}>clearQueue</button>
      <button onClick={() => p.setCrossfadeSeconds(3)}>cf3</button>
      <button onClick={() => p.setCrossfadeSeconds(0)}>cf0</button>
      <button onClick={() => p.setReplaygainMode('track')}>rgTrack</button>
      <button onClick={() => void p.toggleFavorite('track', track1.id)}>favTrackBtn</button>
      <button onClick={() => void p.toggleFavorite('album', 'shared-1')}>favAlbumBtn</button>
      <button onClick={() => void auth.logout()}>logout</button>
      <button onClick={() => void auth.login('bob', 'password-b')}>loginBob</button>
      <button onClick={() => void auth.updateSettings({ volume: 0.61 })}>authPatchVol</button>
    </div>
  );
}

function renderPlayer() {
  return render(
    <AuthProvider>
      <PlayerProvider>
        <Harness />
      </PlayerProvider>
    </AuthProvider>,
  );
}

function authAs(u: User = testUser) {
  tokens.access = `jwt-${u.id}`;
  tokens.refresh = `refresh-${u.id}`;
  tokens.cachedUser = u;
  vi.spyOn(api, 'getMe').mockResolvedValue(u);
  const updateMe = vi.spyOn(api, 'updateMe').mockImplementation(async (patch) => ({
    ...u,
    settings: { ...(u.settings ?? {}), ...(patch.settings ?? {}) },
  }));
  return { updateMe };
}

const flush = async (ms = 0) => {
  await act(async () => {
    if (ms > 0) await vi.advanceTimersByTimeAsync(ms);
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
  });
};

describe('PlayerContext', () => {
  beforeEach(() => {
    window.localStorage.clear();
    tokens.clear();
    vi.restoreAllMocks();
    vi.useRealTimers();
    captureAudioElements();
    vi.spyOn(api, 'listFavorites').mockResolvedValue({ items: [] });
    vi.spyOn(api, 'streamToken').mockImplementation(async (id: string) => ({
      token: `tok-${id.slice(0, 4)}-${Math.random().toString(36).slice(2, 8)}`,
      expires_at: new Date(Date.now() + 600_000).toISOString(),
      url: '',
    }));
    vi.spyOn(api, 'getLyrics').mockResolvedValue({
      lyrics: null,
      lines: [
        { time_ms: 0, text: 'Line one' },
        { time_ms: 30000, text: 'Line two' },
      ],
    });
    vi.spyOn(api, 'recordPlay').mockResolvedValue(undefined);
    vi.spyOn(api, 'logout').mockResolvedValue(undefined);
    vi.spyOn(api, 'addFavorite').mockResolvedValue(undefined);
    vi.spyOn(api, 'removeFavorite').mockResolvedValue(undefined);
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('plays a queue, advances, seeks and stops at the end with repeat off', async () => {
    const user = userEvent.setup();
    renderPlayer();
    await user.click(screen.getByText('play'));
    expect(screen.getByTestId('current')).toHaveTextContent('First Song');
    expect(screen.getByTestId('playing')).toHaveTextContent('true');
    await waitFor(() => expect(api.streamToken).toHaveBeenCalledWith(track1.id));

    await user.click(screen.getByText('next'));
    expect(screen.getByTestId('current')).toHaveTextContent('Second Song');
    expect(screen.getByTestId('index')).toHaveTextContent('1');

    await user.click(screen.getByText('seek'));
    expect(screen.getByTestId('time')).toHaveTextContent('42');
    expect(screen.getByTestId('active-lyric')).toHaveTextContent('1');

    // First press restarts the track once past 3s; second press goes back.
    await user.click(screen.getByText('prev'));
    expect(screen.getByTestId('current')).toHaveTextContent('Second Song');
    expect(screen.getByTestId('time')).toHaveTextContent('0');
    await user.click(screen.getByText('prev'));
    expect(screen.getByTestId('current')).toHaveTextContent('First Song');
    await user.click(screen.getByText('clearQueue'));
    expect(screen.getByTestId('current')).toHaveTextContent('none');
  });

  it('re-clicking play on the already-current paused track really unpauses audio element (not just UI state)', async () => {
    const user = userEvent.setup();
    renderPlayer();
    await user.click(screen.getByText('play'));
    await waitFor(() => expect(activeAudioEl().paused).toBe(false));

    await user.click(screen.getByText('togglePlay'));
    expect(screen.getByTestId('playing')).toHaveTextContent('false');
    expect(activeAudioEl().paused).toBe(true);

    // Same track ID & same queue index 0: previously only UI playing flipped to true
    // while HTMLAudioElement stayed paused because load effect deps did not fire.
    await user.click(screen.getByText('play'));
    await waitFor(() => {
      expect(screen.getByTestId('playing')).toHaveTextContent('true');
      expect(activeAudioEl().paused).toBe(false);
    });
  });

  it('manual next() on a single-track queue with repeat=all restarts real playback', async () => {
    const user = userEvent.setup();
    renderPlayer();
    await user.click(screen.getByText('playSingle'));
    await waitFor(() => expect(activeAudioEl().paused).toBe(false));
    await user.click(screen.getByText('repeat')); // off -> all
    expect(screen.getByTestId('repeat')).toHaveTextContent('all');

    await user.click(screen.getByText('next'));
    await waitFor(() => {
      expect(screen.getByTestId('current')).toHaveTextContent('First Song');
      expect(screen.getByTestId('playing')).toHaveTextContent('true');
      expect(activeAudioEl().paused).toBe(false);
    });
  });

  it('toggles playback, volume, mute, shuffle, repeat, quality and queue edits', async () => {
    const user = userEvent.setup();
    renderPlayer();
    await user.click(screen.getByText('play'));
    await user.click(screen.getByText('togglePlay'));
    expect(screen.getByTestId('playing')).toHaveTextContent('false');
    await user.click(screen.getByText('togglePlay'));
    expect(screen.getByTestId('playing')).toHaveTextContent('true');

    await user.click(screen.getByText('volume'));
    expect(screen.getByTestId('volume')).toHaveTextContent('0.35');
    await user.click(screen.getByText('mute'));
    expect(screen.getByTestId('muted')).toHaveTextContent('true');

    await user.click(screen.getByText('shuffle'));
    expect(screen.getByTestId('shuffle')).toHaveTextContent('true');
    await user.click(screen.getByText('repeat'));
    expect(screen.getByTestId('repeat')).toHaveTextContent('all');
    await user.click(screen.getByText('repeat'));
    expect(screen.getByTestId('repeat')).toHaveTextContent('one');
    await user.click(screen.getByText('repeat'));
    expect(screen.getByTestId('repeat')).toHaveTextContent('off');

    await user.click(screen.getByText('quality'));
    expect(screen.getByTestId('quality')).toHaveTextContent('aac');
    // Token cache is quality-independent: stream token reused across quality switch.
    await waitFor(() => expect(audioWithTrack(track1.id)?.getAttribute('src')).toContain('transcode=aac'));
    expect(api.streamToken).toHaveBeenCalledTimes(1);

    await user.click(screen.getByText('addToQueue'));
    expect(screen.getByTestId('queue')).toHaveTextContent('3');
    await user.click(screen.getByText('removeFirst'));
    expect(screen.getByTestId('queue')).toHaveTextContent('2');
  });

  it('applies EQ presets, adjusts bands and persists to localStorage', async () => {
    const user = userEvent.setup();
    renderPlayer();
    await user.click(screen.getByText('bass'));
    expect(screen.getByTestId('eq')).toHaveTextContent(`Bass Boost:${EQ_PRESETS['Bass Boost'].join(',')}`);
    await user.click(screen.getByText('band0'));
    expect(screen.getByTestId('eq')).toHaveTextContent('Custom:11');
    await user.click(screen.getByText('toggleEQ'));
    expect(screen.getByTestId('eq')).toHaveTextContent('off:');
    expect(JSON.parse(window.localStorage.getItem('musicbox.eq') ?? '{}').enabled).toBe(false);
  });

  // ---- Settings sync tests ---------------------------------------------------

  it('hydrates server settings without pushing stale pre-hydration localStorage defaults back', async () => {
    window.localStorage.setItem('musicbox.player', JSON.stringify({ volume: 0.99, quality: 'aac' }));
    window.localStorage.setItem('musicbox.eq', JSON.stringify({ enabled: true, preset: 'Flat', bands: Array(10).fill(0) }));
    const u: User = {
      ...testUser,
      settings: {
        volume: 0.25, quality: 'mp3', eq: presetEQ('Rock'),
        lyrics_font_size: 26, crossfade_seconds: 4, replaygain_mode: 'track',
      },
    };
    const { updateMe } = authAs(u);
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    renderPlayer();

    expect(screen.getByTestId('volume')).toHaveTextContent('0.25');
    expect(screen.getByTestId('quality')).toHaveTextContent('mp3');
    expect(screen.getByTestId('cf')).toHaveTextContent('4');
    expect(screen.getByTestId('rg')).toHaveTextContent('track');
    expect(screen.getByTestId('lyricsSize')).toHaveTextContent('26');
    expect(screen.getByTestId('eq')).toHaveTextContent(`Rock:${EQ_PRESETS.Rock.join(',')}`);

    await flush(5000);
    expect(updateMe).not.toHaveBeenCalled();
  });

  it('does not push localStorage junk to a brand-new account with empty settings {}', async () => {
    window.localStorage.setItem('musicbox.player', JSON.stringify({ volume: 0.42, quality: 'mp3' }));
    const { updateMe } = authAs({ ...testUser, settings: {} });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    renderPlayer();
    expect(screen.getByTestId('volume')).toHaveTextContent('0.42');
    await flush(3000);
    expect(updateMe).not.toHaveBeenCalled();
  });

  it('debounces EQ slider floods into one PATCH and sends latest values', async () => {
    const { updateMe } = authAs({ ...testUser, settings: {} });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    renderPlayer();

    const btn = screen.getByText('bumpBand');
    for (let i = 0; i < 20; i++) {
      fireEvent.click(btn);
      await flush(15); // each click 15ms apart (< 450ms debounce window)
    }

    expect(updateMe).not.toHaveBeenCalled(); // nothing pushed mid-drag
    await flush(600); // debounce window elapses after last change
    expect(updateMe).toHaveBeenCalledTimes(1);
    const body = updateMe.mock.calls[0][0];
    const lastBand = 20 % 12;
    expect((body.settings?.eq as { preset: string; bands: number[] }).bands[0]).toBe(lastBand);
  });

  it('applies cross-device WS user.settings.updated without echo loops and preserves local keys', async () => {
    const { updateMe } = authAs({
      ...testUser,
      settings: { volume: 0.8, eq: presetEQ('Jazz' in EQ_PRESETS ? 'Jazz' : 'Vocal'), quality: 'original' },
    });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    renderPlayer();
    await flush(600);
    expect(updateMe).not.toHaveBeenCalled();
    const eqBefore = screen.getByTestId('eq').textContent;

    act(() => {
      publishRefresh({
        type: 'user.settings.updated',
        payload: { settings: { volume: 0.33, crossfade_seconds: 6, theme: 'light' } },
        ts: new Date().toISOString(),
      });
    });
    await flush(10);

    expect(screen.getByTestId('volume')).toHaveTextContent('0.33');
    expect(screen.getByTestId('cf')).toHaveTextContent('6');
    expect(screen.getByTestId('eq').textContent).toBe(eqBefore); // unrelated local EQ preserved
    await flush(3000);
    expect(updateMe).not.toHaveBeenCalled(); // no echo PATCH back to server
  });

  it('remote WS settings update during pending local edit does not clobber local slider or swallow push', async () => {
    const { updateMe } = authAs({ ...testUser, settings: { volume: 0.5, crossfade_seconds: 0 } });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    renderPlayer();
    await flush(50);

    // Local user drags volume to 0.35 -> debounce starts.
    fireEvent.click(screen.getByText('volume'));
    await flush(100);

    // Another device pushes crossfade_seconds=5 and an older volume=0.2 during debounce window.
    act(() => {
      publishRefresh({
        type: 'user.settings.updated',
        payload: { settings: { volume: 0.2, crossfade_seconds: 5 } },
        ts: new Date().toISOString(),
      });
    });
    await flush(100);

    expect(screen.getByTestId('cf')).toHaveTextContent('5'); // non-dirty remote key applied
    expect(screen.getByTestId('volume')).toHaveTextContent('0.35'); // local pending volume preserved

    await flush(600); // let debounce fire
    expect(updateMe).toHaveBeenCalled();
    const sentVolume = updateMe.mock.calls[updateMe.mock.calls.length - 1][0].settings?.volume;
    expect(sentVolume).toBe(0.35);
  });

  it('cancels pending settings debounce on logout (never writes user A prefs to user B)', async () => {
    const { updateMe } = authAs({ ...testUser, settings: { volume: 0.5 } });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    renderPlayer();
    await flush(50);

    fireEvent.click(screen.getByText('volume')); // change to 0.35 -> pending
    await flush(100);
    fireEvent.click(screen.getByText('logout'));
    await flush(2000);

    expect(screen.getByTestId('user')).toHaveTextContent('anon');
    expect(updateMe).not.toHaveBeenCalled();
  });

  // ---- Session / queue isolation & resume ------------------------------------

  it('stops audio and clears queue, stream tokens, cached favorites on logout; isolates user B', async () => {
    const userA: User = { ...testUser, id: 'user-a-id', username: 'alice' };
    const userB: User = { ...testUser, id: 'user-b-id', username: 'bob' };
    window.localStorage.setItem('musicbox.favorites', JSON.stringify([track1.id])); // legacy cross-user cache

    authAs(userA);
    vi.mocked(api.listFavorites).mockResolvedValueOnce({
      items: [{ item_type: 'track', item_id: track1.id, created_at: '2026-01-01T00:00:00Z' }],
    });
    renderPlayer();
    await waitFor(() => expect(screen.getByTestId('favTrack')).toHaveTextContent('true'));
    expect(window.localStorage.getItem('musicbox.favorites')).toBeNull();

    fireEvent.click(screen.getByText('play'));
    await waitFor(() => expect(screen.getByTestId('playing')).toHaveTextContent('true'));
    expect(screen.getByTestId('queue')).toHaveTextContent('2');
    const aAudio = activeAudioEl();
    expect(aAudio.paused).toBe(false);

    fireEvent.click(screen.getByText('logout'));
    await waitFor(() => expect(screen.getByTestId('user')).toHaveTextContent('anon'));

    expect(screen.getByTestId('playing')).toHaveTextContent('false');
    expect(screen.getByTestId('queue')).toHaveTextContent('0');
    expect(screen.getByTestId('current')).toHaveTextContent('none');
    expect(screen.getByTestId('favTrack')).toHaveTextContent('false');
    expect(aAudio.paused).toBe(true);
    expect(aAudio.getAttribute('src')).toBeNull();
    for (const el of createdAudios) {
      expect(el.getAttribute('src')).toBeNull();
    }

    // Now user B logs in on same browser and plays a track -> fresh token requested (token cache cleared).
    vi.mocked(api.listFavorites).mockResolvedValue({ items: [{ item_type: 'album', item_id: 'shared-1', created_at: '' }] });
    const user = userEvent.setup();
    // Simulate login via AuthContext by re-rendering with fresh AuthProvider? Use tokens + reload simulation:
    // simpler: directly exercise login through authAs + remount for user B session.
    cleanup();
    authAs(userB);
    vi.mocked(api.streamToken).mockResolvedValue({
      token: 'token-for-user-B', expires_at: new Date(Date.now() + 600_000).toISOString(), url: '',
    });
    renderPlayer();
    await waitFor(() => expect(screen.getByTestId('user')).toHaveTextContent('bob'));
    // Queue was cleared on logout and never shared to user B via localStorage.
    expect(screen.getByTestId('queue')).toHaveTextContent('0');
    await user.click(screen.getByText('play'));
    await waitFor(() => expect(audioWithTrack(track1.id)).toBeDefined());
    expect(audioWithTrack(track1.id)!.getAttribute('src')).toContain('token-for-user-B');
    expect(screen.getByTestId('favSharedAlbum')).toHaveTextContent('true');
  });

  it('user A -> user B live switch (no unmount) stops audio, clears queue/tokens and isolates favorites', async () => {
    const userA: User = { ...testUser, id: 'live-a-id', username: 'alice' };
    const userB: User = { ...testUser, id: 'live-b-id', username: 'bob' };
    authAs(userA);
    vi.mocked(api.listFavorites)
      .mockResolvedValueOnce({ items: [{ item_type: 'track', item_id: track1.id, created_at: '' }] })
      .mockResolvedValue({ items: [] });
    vi.spyOn(api, 'login').mockResolvedValueOnce({
      access_token: 'jwt-for-B', refresh_token: 'refresh-for-B', token_type: 'Bearer',
      expires_in: 900, session_id: 'sess-b', user: userB,
    } as Awaited<ReturnType<typeof api.login>>);
    renderPlayer();
    await waitFor(() => expect(screen.getByTestId('favTrack')).toHaveTextContent('true'));
    fireEvent.click(screen.getByText('play'));
    await waitFor(() => expect(screen.getByTestId('playing')).toHaveTextContent('true'));
    const oldAudio = activeAudioEl();
    const oldUrl = oldAudio.getAttribute('src');

    // Switch directly from user A to user B via login (no intermediate null user).
    fireEvent.click(screen.getByText('loginBob'));
    await waitFor(() => expect(screen.getByTestId('user')).toHaveTextContent('bob'));

    expect(screen.getByTestId('queue')).toHaveTextContent('0');
    expect(screen.getByTestId('playing')).toHaveTextContent('false');
    expect(oldAudio.paused).toBe(true);
    expect(oldAudio.getAttribute('src')).toBeNull();
    await waitFor(() => expect(screen.getByTestId('favTrack')).toHaveTextContent('false'));

    // Token cache from user A not reused: playing under B issues a fresh stream token.
    fireEvent.click(screen.getByText('play'));
    await waitFor(() => expect(audioWithTrack(track1.id)?.getAttribute('src')).toContain('tok-'));
    const newUrl = audioWithTrack(track1.id)!.getAttribute('src')!;
    expect(newUrl).not.toBe(oldUrl);
  });

  it('cancels an in-flight crossfade cleanly when user manually plays a different track', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    renderPlayer();
    fireEvent.click(screen.getByText('cf3'));
    fireEvent.click(screen.getByText('play'));
    await flush(50);
    // Start manual crossfade next (to track 2).
    fireEvent.click(screen.getByText('next'));
    await flush(50);
    expect(screen.getByTestId('current')).toHaveTextContent('Second Song');
    // Mid-fade user clicks track 3 manually.
    fireEvent.click(screen.getByText('playTrack3'));
    await flush(4000);
    expect(screen.getByTestId('current')).toHaveTextContent('Third Song');
    expect(createdAudios.filter((a) => a.getAttribute('src'))).toHaveLength(1);
    expect(createdAudios.filter((a) => !a.paused)).toHaveLength(1);
  });

  it('applies persisted resume position only once and only to the saved track on initial restore', async () => {
    window.localStorage.setItem('musicbox.player', JSON.stringify({
      queue: testTracks, index: 0, trackId: track1.id, currentTime: 57.5,
    }));
    renderPlayer();

    // Initial restore seeks saved track to 57.5 once.
    await waitFor(() => expect(audioWithTrack(track1.id)?.currentTime).toBeCloseTo(57.5, 1));
    expect(screen.getByTestId('playing')).toHaveTextContent('false'); // no unexpected autoplay on reload

    // Manual track click / next must NEVER seek to the old saved position.
    fireEvent.click(screen.getByText('next'));
    await waitFor(() => expect(screen.getByTestId('current')).toHaveTextContent('Second Song'));
    await waitFor(() => expect(audioWithTrack(track2.id)).toBeDefined());
    expect(audioWithTrack(track2.id)!.currentTime).toBe(0);

    // Going back to track 1 manually also starts at 0, not 57.5.
    fireEvent.click(screen.getByText('prev'));
    await waitFor(() => expect(screen.getByTestId('current')).toHaveTextContent('First Song'));
    const backTo1 = activeAudioEl();
    expect(backTo1.currentTime).toBe(0);
  });

  // ---- History recording & playback lifecycle --------------------------------

  it('records history exactly ONCE per play session across end, pause/resume, seek, quality change, and manual next/prev', async () => {
    renderPlayer();
    fireEvent.click(screen.getByText('play'));
    await waitFor(() => expect(api.recordPlay).toHaveBeenCalledTimes(1));
    expect(api.recordPlay).toHaveBeenCalledWith(track1.id, 0, 'Web');

    // Pause/resume, seek and quality change must NOT create duplicate history records.
    fireEvent.click(screen.getByText('togglePlay'));
    fireEvent.click(screen.getByText('togglePlay'));
    fireEvent.click(screen.getByText('seek'));
    fireEvent.click(screen.getByText('quality'));
    await waitFor(() => expect(audioWithTrack(track1.id)?.getAttribute('src')).toContain('transcode=aac'));
    expect(api.recordPlay).toHaveBeenCalledTimes(1);

    // Play to end -> advances to track 2 and records track 2 ONCE (track 1 still 1 total).
    act(() => { activeAudioEl().dispatchEvent(new Event('ended')); });
    await waitFor(() => expect(screen.getByTestId('current')).toHaveTextContent('Second Song'));
    await waitFor(() => expect(api.recordPlay).toHaveBeenCalledTimes(2));
    const t1Calls = vi.mocked(api.recordPlay).mock.calls.filter(([id]) => id === track1.id);
    const t2Calls = vi.mocked(api.recordPlay).mock.calls.filter(([id]) => id === track2.id);
    expect(t1Calls).toHaveLength(1);
    expect(t2Calls).toHaveLength(1);

    // Last track ending with repeat off stops playback and does not record again.
    act(() => { activeAudioEl().dispatchEvent(new Event('ended')); });
    await waitFor(() => expect(screen.getByTestId('playing')).toHaveTextContent('false'));
    expect(api.recordPlay).toHaveBeenCalledTimes(2);
  });

  it('preserves playback position and playing state on quality change mid-track', async () => {
    renderPlayer();
    fireEvent.click(screen.getByText('play'));
    await waitFor(() => expect(screen.getByTestId('playing')).toHaveTextContent('true'));
    const el = activeAudioEl();
    act(() => {
      el.currentTime = 44.25;
      el.dispatchEvent(new Event('timeupdate'));
    });
    expect(screen.getByTestId('time')).toHaveTextContent('44.25');

    fireEvent.click(screen.getByText('quality'));
    await waitFor(() => expect(el.getAttribute('src')).toContain('transcode=aac'));
    expect(el.currentTime).toBeCloseTo(44.25, 2);
    expect(screen.getByTestId('playing')).toHaveTextContent('true');
    expect(api.recordPlay).toHaveBeenCalledTimes(1); // same play generation
  });

  it('falls back ONCE to MP3 transcode on original codec audio error, then surfaces error if fallback fails', async () => {
    const probeSpy = vi.spyOn(clientMod, 'probeStream').mockResolvedValue({ status: 200 });
    const loadSpy = vi.spyOn(AudioEngine.prototype, 'load');
    renderPlayer();
    fireEvent.click(screen.getByText('play'));
    await waitFor(() => expect(audioWithTrack(track1.id)).toBeDefined());

    act(() => { activeAudioEl().dispatchEvent(new Event('error')); });
    await waitFor(() => expect(loadSpy.mock.calls.some(([url]) => url.includes('transcode=mp3&br=192k'))).toBe(true));
    expect(probeSpy).toHaveBeenCalled();
    // Should NOT show permanent failure banner while MP3 fallback is loading/playing.
    expect(screen.getByTestId('error')).toHaveTextContent('');

    // Fallback also fails -> error shown, and no endless fallback loop.
    loadSpy.mockClear();
    act(() => { activeAudioEl().dispatchEvent(new Event('error')); });
    await waitFor(() => expect(screen.getByTestId('error')).toHaveTextContent('Не удалось воспроизвести трек'));
    expect(loadSpy).not.toHaveBeenCalled();
    expect(screen.getByTestId('playing')).toHaveTextContent('false');
  });

  it('retries once after Retry-After on 503 transcoding_busy and bounds retries', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    const probeSpy = vi.spyOn(clientMod, 'probeStream').mockResolvedValue({
      status: 503, code: 'transcoding_busy', retryAfter: 2,
    });
    const loadSpy = vi.spyOn(AudioEngine.prototype, 'load');
    renderPlayer();
    fireEvent.click(screen.getByText('play'));
    await flush(50);
    expect(loadSpy).toHaveBeenCalledTimes(1);

    act(() => { activeAudioEl().dispatchEvent(new Event('error')); });
    await flush(20);
    expect(screen.getByTestId('error').textContent).toMatch(/занят/i);
    expect(loadSpy).toHaveBeenCalledTimes(1); // not yet retried before Retry-After

    await flush(2100); // Retry-After: 2s elapsed -> automatic retry
    expect(loadSpy).toHaveBeenCalledTimes(2);
    expect(loadSpy.mock.calls[1][0]).not.toContain('transcode='); // retries original URL
    expect(screen.getByTestId('error')).toHaveTextContent(''); // cleared once playback resumes

    // Second 503 -> no infinite retry loop, helpful bounded message shown.
    act(() => { activeAudioEl().dispatchEvent(new Event('error')); });
    await flush(20);
    await flush(5000);
    expect(loadSpy).toHaveBeenCalledTimes(2);
    expect(screen.getByTestId('error').textContent).toMatch(/занят/i);
    expect(probeSpy).toHaveBeenCalledTimes(2);
  });

  // ---- Shuffle, queue remove & crossfade -------------------------------------

  it('shuffle next never immediately repeats current track, draws a non-repeating bag and prev uses history', async () => {
    renderPlayer();
    fireEvent.click(screen.getByText('shuffle'));
    fireEvent.click(screen.getByText('play3'));
    await waitFor(() => expect(screen.getByTestId('current')).toHaveTextContent('First Song'));

    const seen = ['First Song'];
    fireEvent.click(screen.getByText('next'));
    const afterFirstNext = screen.getByTestId('current').textContent!;
    seen.push(afterFirstNext);
    fireEvent.click(screen.getByText('next'));
    seen.push(screen.getByTestId('current').textContent!);

    expect(new Set(seen).size).toBe(3); // 3 distinct tracks visited before bag refills

    // prev returns to the actual previously played shuffled track.
    fireEvent.click(screen.getByText('prev'));
    expect(screen.getByTestId('current')).toHaveTextContent(afterFirstNext);
  });

  it('keeps queue and currentIndex consistent when removing tracks before/after/current', async () => {
    renderPlayer();
    fireEvent.click(screen.getByText('play3'));
    await waitFor(() => expect(screen.getByTestId('current')).toHaveTextContent('First Song'));

    // Move to index 1 (Second Song).
    fireEvent.click(screen.getByText('next'));
    await waitFor(() => expect(screen.getByTestId('current')).toHaveTextContent('Second Song'));

    // Remove before current (index 0): currentIndex shifts 1 -> 0, active track unchanged, NO reload.
    const srcBefore = activeAudioEl().getAttribute('src');
    fireEvent.click(screen.getByText('removeFirst'));
    expect(screen.getByTestId('queue')).toHaveTextContent('2');
    expect(screen.getByTestId('index')).toHaveTextContent('0');
    expect(screen.getByTestId('current')).toHaveTextContent('Second Song');
    expect(activeAudioEl().getAttribute('src')).toBe(srcBefore);

    // Remove current (index 0 of [t2, t3]) -> Third Song slides into slot 0 and loads.
    fireEvent.click(screen.getByText('removeCurrent'));
    await waitFor(() => expect(screen.getByTestId('current')).toHaveTextContent('Third Song'));
    expect(screen.getByTestId('queue')).toHaveTextContent('1');

    // Remove last remaining current -> queue empty & paused.
    fireEvent.click(screen.getByText('removeCurrent'));
    expect(screen.getByTestId('queue')).toHaveTextContent('0');
    expect(screen.getByTestId('current')).toHaveTextContent('none');
  });

  it('crossfades automatically near track end and on manual next, switching UI track at start and releasing old deck', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    const cfSpy = vi.spyOn(AudioEngine.prototype, 'crossfadeTo');
    renderPlayer();
    fireEvent.click(screen.getByText('cf3'));
    fireEvent.click(screen.getByText('play'));
    await flush(50);

    const firstEl = audioWithTrack(track1.id)!;
    Object.defineProperty(firstEl, 'duration', { configurable: true, get: () => 14, set: () => undefined });
    act(() => {
      firstEl.currentTime = 11.5; // 2.5s remaining < 3s crossfade window
      firstEl.dispatchEvent(new Event('loadedmetadata'));
      firstEl.dispatchEvent(new Event('timeupdate'));
    });
    await flush(50);

    // Incoming track is now UI active track and crossfade is running on second deck.
    expect(screen.getByTestId('current')).toHaveTextContent('Second Song');
    expect(screen.getByTestId('index')).toHaveTextContent('1');
    expect(cfSpy).toHaveBeenCalledTimes(1);
    expect(createdAudios.filter((a) => a.getAttribute('src'))).toHaveLength(2);

    // After fade finishes old deck's src is cleared (no stream leak) and only incoming plays.
    await flush(3600);
    expect(createdAudios.filter((a) => a.getAttribute('src'))).toHaveLength(1);
    expect(createdAudios.filter((a) => !a.paused)).toHaveLength(1);
    // Incoming play recorded once; old track recorded once.
    expect(vi.mocked(api.recordPlay).mock.calls.filter(([id]) => id === track1.id)).toHaveLength(1);
    expect(vi.mocked(api.recordPlay).mock.calls.filter(([id]) => id === track2.id)).toHaveLength(1);

    // Manual next on last track (queue [t1,t2] repeat off manual next wraps to 0 -> crossfade manual).
    fireEvent.click(screen.getByText('next'));
    await flush(50);
    expect(cfSpy).toHaveBeenCalledTimes(2);
    expect(screen.getByTestId('current')).toHaveTextContent('First Song');
  });

  it('never crossfades in repeat-one, for 1-track queue, or at end of queue with repeat off', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    const cfSpy = vi.spyOn(AudioEngine.prototype, 'crossfadeTo');
    renderPlayer();
    fireEvent.click(screen.getByText('cf3'));

    // repeat-one -> ended replays same track, no crossfade.
    fireEvent.click(screen.getByText('repeat')); // off -> all
    fireEvent.click(screen.getByText('repeat')); // all -> one
    fireEvent.click(screen.getByText('play'));
    await flush(50);
    act(() => { activeAudioEl().dispatchEvent(new Event('ended')); });
    await flush(50);
    expect(screen.getByTestId('current')).toHaveTextContent('First Song');
    expect(screen.getByTestId('playing')).toHaveTextContent('true');
    expect(cfSpy).not.toHaveBeenCalled();

    // repeat off at last track -> ends cleanly without crossfade to nonexistent/next track.
    fireEvent.click(screen.getByText('repeat')); // one -> off
    fireEvent.click(screen.getByText('next')); // go to track 2 (last) — manual next with cf3 crossfades to last!
    await flush(3600);
    expect(screen.getByTestId('current')).toHaveTextContent('Second Song');
    cfSpy.mockClear();

    const lastEl = activeAudioEl();
    Object.defineProperty(lastEl, 'duration', { configurable: true, get: () => 14, set: () => undefined });
    act(() => {
      lastEl.currentTime = 12;
      lastEl.dispatchEvent(new Event('timeupdate'));
    });
    await flush(50);
    expect(cfSpy).not.toHaveBeenCalled(); // no crossfade at last track with repeat off
    act(() => { lastEl.dispatchEvent(new Event('ended')); });
    await flush(50);
    expect(screen.getByTestId('playing')).toHaveTextContent('false');
    expect(screen.getByTestId('current')).toHaveTextContent('Second Song');

    // 1-track queue manual next never crossfades.
    fireEvent.click(screen.getByText('clearQueue'));
    fireEvent.click(screen.getByText('cf3'));
    // playTrack3 plays single-track queue [track3]
    fireEvent.click(screen.getByText('playTrack3'));
    await flush(50);
    fireEvent.click(screen.getByText('next'));
    await flush(50);
    expect(cfSpy).not.toHaveBeenCalled();
  });

  // ---- Favorites ------------------------------------------------------------

  it('tracks favorites per item type (album vs track IDs never collide)', async () => {
    authAs(testUser);
    vi.mocked(api.listFavorites).mockResolvedValue({
      items: [{ item_type: 'album', item_id: 'shared-1', created_at: '2026-01-01T00:00:00Z' }],
    });
    renderPlayer();
    await waitFor(() => expect(screen.getByTestId('favSharedAlbum')).toHaveTextContent('true'));
    expect(screen.getByTestId('favSharedTrack')).toHaveTextContent('false'); // type-aware!

    fireEvent.click(screen.getByText('favAlbumBtn')); // unfavorite album
    await waitFor(() => expect(screen.getByTestId('favSharedAlbum')).toHaveTextContent('false'));
    expect(api.removeFavorite).toHaveBeenCalledWith('album', 'shared-1');
    expect(screen.getByTestId('favSharedTrack')).toHaveTextContent('false');
  });

  it('handles rapid double-toggle using functional latest state (no stale closure)', async () => {
    authAs(testUser);
    let resolveAdd!: () => void;
    vi.mocked(api.addFavorite).mockImplementationOnce(() => new Promise<void>((r) => { resolveAdd = r; }));
    renderPlayer();
    await waitFor(() => expect(screen.getByTestId('user')).toHaveTextContent('alice'));

    // Two rapid toggles before first request finishes -> add then remove; net state unfavorited.
    fireEvent.click(screen.getByText('favTrackBtn'));
    expect(screen.getByTestId('favTrack')).toHaveTextContent('true');
    fireEvent.click(screen.getByText('favTrackBtn'));
    expect(screen.getByTestId('favTrack')).toHaveTextContent('false');
    resolveAdd();
    await waitFor(() => expect(api.removeFavorite).toHaveBeenCalledWith('track', track1.id));
    expect(screen.getByTestId('favTrack')).toHaveTextContent('false');
  });

  it('rolls back ONLY the failed favorite toggle without clobbering concurrent successful toggles', async () => {
    authAs(testUser);
    let rejectAlbum!: (e: Error) => void;
    vi.mocked(api.addFavorite).mockImplementation((type) => {
      if (type === 'album') return new Promise<void>((_r, rej) => { rejectAlbum = rej; });
      return Promise.resolve();
    });
    renderPlayer();
    await waitFor(() => expect(screen.getByTestId('user')).toHaveTextContent('alice'));

    fireEvent.click(screen.getByText('favAlbumBtn')); // album 'shared-1' -> optimistic true, pending
    fireEvent.click(screen.getByText('favTrackBtn')); // track -> optimistic true, resolves immediately
    await waitFor(() => expect(screen.getByTestId('favTrack')).toHaveTextContent('true'));

    await act(async () => {
      rejectAlbum(new Error('server rejected favorite'));
      await Promise.resolve();
    });

    // Failed album toggle rolled back, concurrent track toggle preserved, error surfaced.
    expect(screen.getByTestId('favSharedAlbum')).toHaveTextContent('false');
    expect(screen.getByTestId('favTrack')).toHaveTextContent('true');
    expect(screen.getByTestId('error')).toHaveTextContent('server rejected favorite');
  });

  it('refreshes favorites on WS favorites.updated events (debounced)', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    authAs(testUser);
    vi.mocked(api.listFavorites)
      .mockResolvedValueOnce({ items: [] })
      .mockResolvedValue({
        items: [{ item_type: 'track', item_id: track1.id, created_at: '' }],
      });
    renderPlayer();
    await flush(50);
    expect(screen.getByTestId('favTrack')).toHaveTextContent('false');

    act(() => {
      publishRefresh({ type: 'favorites.updated', payload: { user_id: testUser.id }, ts: '' });
    });
    await flush(400);
    expect(screen.getByTestId('favTrack')).toHaveTextContent('true');
  });
});
