import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { api, ApiError, tokens } from '../api/client';
import type { AuthResult, User } from '../api/types';
import { subscribeRefresh } from '../ws/useEvents';

export const AUTH_NOTICE_KEY = 'musicbox.auth_notice';

export interface AuthContextValue {
  user: User | null;
  loading: boolean;
  login: (username: string, password: string) => Promise<void>;
  register: (username: string, password: string, displayName: string) => Promise<void>;
  logout: () => Promise<void>;
  /** Clears local session state immediately without a server round-trip. */
  signOutLocal: (message?: string) => void;
  refreshUser: () => Promise<void>;
  updateProfile: (patch: { display_name?: string; settings?: Record<string, unknown> }) => Promise<User>;
  updateSettings: (patch: Record<string, unknown>) => Promise<User>;
  changePassword: (currentPassword: string, newPassword: string) => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function setLoginNotice(message: string): void {
  try {
    window.sessionStorage.setItem(AUTH_NOTICE_KEY, message);
  } catch {
    // sessionStorage unavailable
  }
}

export function takeLoginNotice(): string | null {
  try {
    const msg = window.sessionStorage.getItem(AUTH_NOTICE_KEY);
    if (msg) window.sessionStorage.removeItem(AUTH_NOTICE_KEY);
    return msg;
  } catch {
    return null;
  }
}

function applyAuth(result: AuthResult): User {
  tokens.access = result.access_token;
  tokens.refresh = result.refresh_token;
  tokens.cachedUser = result.user;
  return result.user;
}

function shallowEqual(a: Record<string, unknown>, b: Record<string, unknown>): boolean {
  const ka = Object.keys(a);
  const kb = Object.keys(b);
  if (ka.length !== kb.length) return false;
  return ka.every((k) => a[k] === b[k]);
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(() => tokens.cachedUser);
  const userRef = useRef<User | null>(user);
  const [loading, setLoading] = useState(true);
  // Tracks local setting-key edits by monotonically increasing sequence so older
  // in-flight PATCH responses never overwrite newer local changes.
  const dirtyKeysRef = useRef(new Map<string, number>());
  const settingsSeqRef = useRef(0);

  const setCurrentUser = useCallback((next: User | null) => {
    if (next?.id !== userRef.current?.id) {
      dirtyKeysRef.current.clear();
    }
    userRef.current = next;
    setUser(next);
    tokens.cachedUser = next;
  }, []);

  const signOutLocal = useCallback((message?: string) => {
    dirtyKeysRef.current.clear();
    if (message) setLoginNotice(message);
    tokens.clear();
    setCurrentUser(null);
  }, [setCurrentUser]);

  const refreshUser = useCallback(async () => {
    if (!tokens.access) {
      setCurrentUser(null);
      tokens.clear();
      return;
    }
    try {
      const me = await api.getMe();
      // Preserve any in-flight local settings edits made while /users/me was loading.
      const current = userRef.current;
      if (current?.id === me.id && dirtyKeysRef.current.size > 0) {
        const merged = { ...(me.settings ?? {}) };
        for (const key of dirtyKeysRef.current.keys()) {
          if (current.settings && key in current.settings) merged[key] = current.settings[key];
        }
        setCurrentUser({ ...me, settings: merged });
      } else {
        setCurrentUser(me);
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        tokens.clear();
        setCurrentUser(null);
      }
    }
  }, [setCurrentUser]);

  useEffect(() => {
    let active = true;
    void (async () => {
      await refreshUser();
      if (active) setLoading(false);
    })();
    return () => {
      active = false;
    };
  }, [refreshUser]);

  // Apply cross-device settings pushed over WebSocket (user.settings.updated) and
  // cross-tab sign-out / login changes from localStorage.
  useEffect(() => {
    const unsub = subscribeRefresh((event) => {
      if (event.type !== 'user.settings.updated') return;
      const current = userRef.current;
      const incoming = event.payload?.settings;
      if (!current || !incoming || typeof incoming !== 'object' || Array.isArray(incoming)) return;
      const merged = { ...(current.settings ?? {}), ...(incoming as Record<string, unknown>) };
      // Don't let WS echoes overwrite locally edited keys that haven't been acknowledged yet,
      // except values matching what we just sent locally (identical -> shallowEqual returns true).
      if (shallowEqual((current.settings ?? {}) as Record<string, unknown>, merged)) return;
      setCurrentUser({ ...current, settings: merged });
    });

    const onStorage = (e: StorageEvent) => {
      if (e.key && e.key !== 'musicbox.access_token' && e.key !== 'musicbox.user' && e.key !== null) return;
      if (!tokens.access) {
        if (userRef.current) {
          dirtyKeysRef.current.clear();
          setCurrentUser(null);
        }
        return;
      }
      const cached = tokens.cachedUser;
      if (cached && cached.id !== userRef.current?.id) {
        setCurrentUser(cached);
      }
    };
    window.addEventListener('storage', onStorage);
    return () => {
      unsub();
      window.removeEventListener('storage', onStorage);
    };
  }, [setCurrentUser]);

  const login = useCallback(async (username: string, password: string) => {
    const result = await api.login(username, password, 'MusicBox Web');
    dirtyKeysRef.current.clear();
    setCurrentUser(applyAuth(result));
  }, [setCurrentUser]);

  const register = useCallback(async (username: string, password: string, displayName: string) => {
    const result = await api.register(username, password, displayName, 'MusicBox Web');
    dirtyKeysRef.current.clear();
    setCurrentUser(applyAuth(result));
  }, [setCurrentUser]);

  const logout = useCallback(async () => {
    try {
      if (tokens.access) await api.logout();
    } catch {
      // Clear local credentials even if the server session is already gone.
    }
    signOutLocal();
  }, [signOutLocal]);

  const updateProfile = useCallback(async (patch: { display_name?: string; settings?: Record<string, unknown> }) => {
    const targetUserId = userRef.current?.id ?? null;
    const seq = ++settingsSeqRef.current;
    const patchKeys = patch.settings ? Object.keys(patch.settings) : [];
    for (const k of patchKeys) dirtyKeysRef.current.set(k, seq);

    // Optimistically merge locally so player/theme UI stays responsive.
    const before = userRef.current;
    if (before && patch.settings) {
      setCurrentUser({ ...before, settings: { ...(before.settings ?? {}), ...patch.settings } });
    }

    const updated = await api.updateMe(patch);

    // If the user logged out or switched accounts while this PATCH was in flight,
    // never resurrect/replace the current session with the stale response user.
    if (!targetUserId || !userRef.current || userRef.current.id !== targetUserId) {
      return updated;
    }

    // Merge server response with any settings modified after this request started.
    // dirtyKeysRef stores the latest local edit seq per key (bounded by number of settings
    // keys, cleared on user change/logout) so overlapping PATCH responses never race.
    const current = userRef.current;
    let settings = updated.settings ?? {};
    if (current && current.id === updated.id) {
      const preserved: Record<string, unknown> = {};
      for (const [key, keySeq] of dirtyKeysRef.current.entries()) {
        if (keySeq > seq && current.settings && key in current.settings) {
          preserved[key] = current.settings[key];
        }
      }
      settings = { ...settings, ...preserved };
    }
    const next: User = { ...updated, settings };
    setCurrentUser(next);
    return next;
  }, [setCurrentUser]);

  const updateSettings = useCallback(
    async (patch: Record<string, unknown>) => {
      // Server shallow-merges top-level settings keys: send ONLY the patch so keys
      // updated concurrently on another device are not clobbered.
      return updateProfile({ settings: patch });
    },
    [updateProfile],
  );

  const changePassword = useCallback(async (currentPassword: string, newPassword: string) => {
    await api.changePassword(currentPassword, newPassword);
    // Backend revokes ALL sessions (including this one) on password change.
    signOutLocal('Password changed. Please sign in again.');
  }, [signOutLocal]);

  const value = useMemo<AuthContextValue>(
    () => ({
      user,
      loading,
      login,
      register,
      logout,
      signOutLocal,
      refreshUser,
      updateProfile,
      updateSettings,
      changePassword,
    }),
    [user, loading, login, register, logout, signOutLocal, refreshUser, updateProfile, updateSettings, changePassword],
  );
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used inside AuthProvider');
  return ctx;
}
