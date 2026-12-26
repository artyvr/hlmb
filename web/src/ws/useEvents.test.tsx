import { act, render, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api, tokens } from '../api/client';
import { computeBackoffDelayMs, subscribeRefresh, useEvents, useEventRefresh } from './useEvents';

class FakeWebSocket {
  static instances: FakeWebSocket[] = [];
  static OPEN = 1;
  readonly url: string;
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;
  closed = false;

  constructor(url: string) {
    this.url = url;
    FakeWebSocket.instances.push(this);
    queueMicrotask(() => {
      if (this.closed) return;
      this.readyState = 1;
      this.onopen?.();
    });
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    this.readyState = 3;
    this.onclose?.();
  }

  serverClose() {
    if (this.closed) return;
    this.closed = true;
    this.readyState = 3;
    this.onclose?.();
  }

  emit(type: string, payload?: Record<string, unknown>) {
    this.onmessage?.({ data: JSON.stringify({ type, payload, ts: '2026-01-01T00:00:00Z' }) });
  }

  raw(data: string) {
    this.onmessage?.({ data });
  }
}

function Hook({ enabled }: { enabled: boolean }) {
  useEvents(enabled);
  return null;
}

describe('WebSocket events', () => {
  beforeEach(() => {
    window.localStorage.clear();
    FakeWebSocket.instances = [];
    vi.stubGlobal('WebSocket', FakeWebSocket);
    vi.restoreAllMocks();
    tokens.access = 'jwt-access';
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('connects with token query param and publishes events', async () => {
    const handler = vi.fn();
    const unsub = subscribeRefresh(handler);
    render(<Hook enabled />);
    await waitFor(() => expect(FakeWebSocket.instances).toHaveLength(1));
    expect(FakeWebSocket.instances[0].url).toContain('/api/v1/ws?token=jwt-access');

    act(() => FakeWebSocket.instances[0].emit('playlist.updated'));
    expect(handler).toHaveBeenCalledWith(expect.objectContaining({ type: 'playlist.updated' }));
    unsub();
  });

  it('reconnects on token refresh and token change', async () => {
    render(<Hook enabled />);
    await waitFor(() => expect(FakeWebSocket.instances).toHaveLength(1));
    act(() => { tokens.access = 'jwt-refreshed'; });
    await waitFor(() => expect(FakeWebSocket.instances).toHaveLength(2));
    expect(FakeWebSocket.instances[1].url).toContain('token=jwt-refreshed');
    expect(FakeWebSocket.instances[0].closed).toBe(true);
  });

  it('does not connect when disabled and closes existing socket when disabled', async () => {
    const { rerender } = render(<Hook enabled={false} />);
    expect(FakeWebSocket.instances).toHaveLength(0);
    rerender(<Hook enabled />);
    await waitFor(() => expect(FakeWebSocket.instances).toHaveLength(1));
    rerender(<Hook enabled={false} />);
    expect(FakeWebSocket.instances[0].closed).toBe(true);
    act(() => { tokens.access = 'new-token'; });
    expect(FakeWebSocket.instances).toHaveLength(1);
  });

  it('ignores malformed JSON / invalid frames without breaking the socket', async () => {
    const handler = vi.fn();
    const unsub = subscribeRefresh(handler);
    render(<Hook enabled />);
    await waitFor(() => expect(FakeWebSocket.instances).toHaveLength(1));
    const ws = FakeWebSocket.instances[0];
    act(() => {
      ws.raw('{broken json');
      ws.raw('null');
      ws.raw('123');
      ws.raw('{}');
      ws.raw('{"type":123}');
    });
    expect(handler).not.toHaveBeenCalled();
    act(() => ws.emit('favorites.updated'));
    expect(handler).toHaveBeenCalledTimes(1);
    // user.settings.updated frame delivered with settings payload.
    act(() => ws.emit('user.settings.updated', { settings: { volume: 0.3 } }));
    expect(handler).toHaveBeenCalledTimes(2);
    expect(handler).toHaveBeenLastCalledWith(expect.objectContaining({
      type: 'user.settings.updated',
      payload: { settings: { volume: 0.3 } },
    }));
    unsub();
  });

  it('dedupes library.scan.completed and legacy library.scan.finished burst', async () => {
    const handler = vi.fn();
    const unsub = subscribeRefresh(handler);
    render(<Hook enabled />);
    await waitFor(() => expect(FakeWebSocket.instances).toHaveLength(1));
    act(() => {
      FakeWebSocket.instances[0].emit('library.scan.completed');
      FakeWebSocket.instances[0].emit('library.scan.finished');
    });
    expect(handler).toHaveBeenCalledTimes(1);
    expect(handler).toHaveBeenCalledWith(expect.objectContaining({ type: 'library.scan.completed' }));
    unsub();
  });

  it('uses capped exponential backoff with jitter', () => {
    for (let attempt = 1; attempt <= 20; attempt++) {
      for (const r of [0, 0.5, 1]) {
        const d = computeBackoffDelayMs(attempt, () => r);
        expect(d).toBeGreaterThanOrEqual(800);
        expect(d).toBeLessThanOrEqual(30_000);
      }
    }
    expect(computeBackoffDelayMs(1, () => 0.5)).toBe(1000);
    expect(computeBackoffDelayMs(3, () => 0.5)).toBe(4000);
  });

  it('stops reconnecting after logout (token cleared) and verifies session before reconnect', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    const getMe = vi.spyOn(api, 'getMe').mockResolvedValue({
      id: 'u1', username: 'alice', display_name: 'Alice', role: 'user', is_active: true,
      settings: {}, created_at: '', updated_at: '',
    });
    render(<Hook enabled />);
    await vi.waitFor(() => expect(FakeWebSocket.instances).toHaveLength(1));

    // Server closes connection unexpectedly -> schedules reconnect after ~1s.
    act(() => FakeWebSocket.instances[0].serverClose());
    await act(async () => { await vi.advanceTimersByTimeAsync(1300); });
    expect(getMe).toHaveBeenCalled();
    expect(FakeWebSocket.instances.length).toBeGreaterThanOrEqual(2);

    // Logout clears tokens -> no further reconnects after close.
    const current = FakeWebSocket.instances[FakeWebSocket.instances.length - 1];
    const countBeforeLogout = FakeWebSocket.instances.length;
    act(() => { tokens.clear(); });
    act(() => { current.serverClose(); });
    await act(async () => { await vi.advanceTimersByTimeAsync(120_000); });
    expect(FakeWebSocket.instances.length).toBe(countBeforeLogout);

    // Re-login via token setter reconnects immediately.
    act(() => { tokens.access = 'new-jwt'; });
    expect(FakeWebSocket.instances.length).toBe(countBeforeLogout + 1);
  });

  it('useEventRefresh subscribes once per mount, debounces bursts, and cleans up on unmount', () => {
    const addSpy = vi.spyOn(window, 'addEventListener');
    const removeSpy = vi.spyOn(window, 'removeEventListener');
    const handler = vi.fn();

    function Comp({ tick }: { tick: number }) {
      const [, setV] = useState(0);
      void tick;
      useEventRefresh((e) => e.type === 'favorites.updated', () => {
        handler();
        setV((v) => v + 1);
      }, 100);
      return <span>{tick}</span>;
    }

    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    const { rerender, unmount } = render(<Comp tick={1} />);
    rerender(<Comp tick={2} />);
    rerender(<Comp tick={3} />);
    const added = addSpy.mock.calls.filter(([type]) => type === 'musicbox:event').length;
    expect(added).toBe(1); // no listener leak across renders!

    act(() => {
      window.dispatchEvent(new CustomEvent('musicbox:event', { detail: { type: 'favorites.updated', ts: '' } }));
      window.dispatchEvent(new CustomEvent('musicbox:event', { detail: { type: 'favorites.updated', ts: '' } }));
      window.dispatchEvent(new CustomEvent('musicbox:event', { detail: { type: 'playlist.updated', ts: '' } }));
    });
    expect(handler).not.toHaveBeenCalled();
    act(() => { vi.advanceTimersByTime(120); });
    expect(handler).toHaveBeenCalledTimes(1); // debounced to one refresh

    unmount();
    expect(removeSpy.mock.calls.some(([type]) => type === 'musicbox:event')).toBe(true);
    act(() => {
      window.dispatchEvent(new CustomEvent('musicbox:event', { detail: { type: 'favorites.updated', ts: '' } }));
      vi.advanceTimersByTime(500);
    });
    expect(handler).toHaveBeenCalledTimes(1);
  });
});
