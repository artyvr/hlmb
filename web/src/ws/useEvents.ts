import { useEffect, useRef } from 'react';
import { api, tokens } from '../api/client';
import type { WSEvent } from '../api/types';

export const EVENT_REFRESH = 'musicbox:event';

export function publishRefresh(event: WSEvent): void {
  window.dispatchEvent(new CustomEvent<WSEvent>(EVENT_REFRESH, { detail: event }));
}

export function subscribeRefresh(handler: (event: WSEvent) => void): () => void {
  const listener = (e: Event) => {
    const detail = (e as CustomEvent<WSEvent>).detail;
    if (detail && typeof detail.type === 'string') handler(detail);
  };
  window.addEventListener(EVENT_REFRESH, listener);
  return () => window.removeEventListener(EVENT_REFRESH, listener);
}

/**
 * Subscribes to realtime WS events safely (inside useEffect, with cleanup) and
 * debounces matching bursts so duplicate scan aliases / rapid events trigger one refresh.
 */
export function useEventRefresh(
  predicate: (event: WSEvent) => boolean,
  handler: () => void,
  debounceMs = 250,
): void {
  const predRef = useRef(predicate);
  predRef.current = predicate;
  const handlerRef = useRef(handler);
  handlerRef.current = handler;

  useEffect(() => {
    let timer: number | undefined;
    const unsub = subscribeRefresh((event) => {
      if (!predRef.current(event)) return;
      if (timer !== undefined) window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        timer = undefined;
        handlerRef.current();
      }, debounceMs);
    });
    return () => {
      unsub();
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [debounceMs]);
}

export function computeBackoffDelayMs(attempt: number, random = Math.random): number {
  const base = Math.min(30_000, 1000 * 2 ** Math.max(0, Math.min(attempt - 1, 5)));
  const jitter = 0.8 + random() * 0.4;
  return Math.min(30_000, Math.round(base * jitter));
}

/** Maintains an authenticated WebSocket connection with exponential backoff + jitter. */
export function useEvents(enabled: boolean): void {
  useEffect(() => {
    if (!enabled) return;
    let closed = false;
    let socket: WebSocket | null = null;
    let timer: number | undefined;
    let attempt = 0;
    let generation = 0;
    let lastScanCompleteAt = 0;
    let lastSeenToken: string | null = tokens.access;

    const clearTimer = () => {
      if (timer !== undefined) {
        window.clearTimeout(timer);
        timer = undefined;
      }
    };

    const openSocket = (token: string) => {
      if (closed || !enabled) return;
      clearTimer();
      const gen = ++generation;
      try { socket?.close(); } catch { /* ignore */ }
      socket = null;
      if (!token) return;

      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const url = `${proto}//${window.location.host}/api/v1/ws?token=${encodeURIComponent(token)}`;
      let ws: WebSocket;
      try {
        ws = new WebSocket(url);
      } catch {
        scheduleReconnect();
        return;
      }
      socket = ws;
      ws.onopen = () => {
        if (closed || gen !== generation) return;
        attempt = 0;
      };
      ws.onmessage = (msg) => {
        if (closed || gen !== generation) return;
        try {
          const raw = typeof msg.data === 'string' ? msg.data : String(msg.data);
          const event = JSON.parse(raw) as WSEvent | null;
          if (!event || typeof event !== 'object' || typeof event.type !== 'string' || !event.type) return;
          if (event.type === 'library.scan.completed' || event.type === 'library.scan.finished') {
            const now = Date.now();
            if (now - lastScanCompleteAt < 2000) return;
            lastScanCompleteAt = now;
          }
          publishRefresh(event);
        } catch {
          // Ignore malformed frames without breaking the socket.
        }
      };
      ws.onclose = () => {
        if (closed || gen !== generation) return;
        scheduleReconnect();
      };
      ws.onerror = () => {
        if (closed || gen !== generation) return;
        try { ws.close(); } catch { /* ignore */ }
      };
    };

    const scheduleReconnect = () => {
      if (closed) return;
      clearTimer();
      if (!tokens.access) {
        // Logged out / token cleared: stop reconnecting; token events wake us on next login.
        return;
      }
      attempt += 1;
      const delay = computeBackoffDelayMs(attempt);
      timer = window.setTimeout(() => {
        timer = undefined;
        if (closed || !tokens.access) return;
        void ensureSessionThenConnect();
      }, delay);
    };

    const ensureSessionThenConnect = async () => {
      if (closed || !tokens.access) return;
      // Verify/refresh the JWT (api client refreshes on 401) so we don't reconnect in a loop with an expired token.
      try {
        await api.getMe();
      } catch {
        // Offline or transient failure: fall through to normal reconnect backoff using current tokens.
      }
      if (closed || !tokens.access) return;
      openSocket(tokens.access);
    };

    const connectInitial = () => {
      const token = tokens.access;
      lastSeenToken = token;
      if (!token) return;
      openSocket(token);
    };

    const onTokens = () => {
      if (closed) return;
      const nextToken = tokens.access;
      if (nextToken === lastSeenToken && socket && socket.readyState === WebSocket.OPEN) return;
      lastSeenToken = nextToken;
      clearTimer();
      attempt = 0;
      const gen = ++generation;
      try { socket?.close(); } catch { /* ignore */ }
      socket = null;
      void gen;
      if (nextToken) openSocket(nextToken);
    };

    const onStorage = (e: StorageEvent) => {
      if (e.key === 'musicbox.access_token' || e.key === null) onTokens();
    };

    connectInitial();
    window.addEventListener('musicbox:tokens', onTokens);
    window.addEventListener('storage', onStorage);
    return () => {
      closed = true;
      generation += 1;
      clearTimer();
      window.removeEventListener('musicbox:tokens', onTokens);
      window.removeEventListener('storage', onStorage);
      try { socket?.close(); } catch { /* ignore */ }
      socket = null;
    };
  }, [enabled]);
}
