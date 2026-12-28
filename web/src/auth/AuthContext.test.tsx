import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Navigate, Route, Routes } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { api, ApiError, tokens } from '../api/client';
import type { User } from '../api/types';
import { testUser } from '../test/fixtures';
import { publishRefresh } from '../ws/useEvents';
import { jsonResponse } from '../test/fixtures';
import { AuthProvider, useAuth } from './AuthContext';
import { RequireAuth } from './RequireAuth';
import { LoginPage } from '../pages/LoginPage';
import { ThemeProvider } from '../theme/ThemeContext';

function Profile() {
  const { user, logout, updateProfile, updateSettings } = useAuth();
  return (
    <div>
      <span data-testid="who">{user?.username ?? 'anonymous'}</span>
      <span data-testid="display">{user?.display_name}</span>
      <span data-testid="settings">{JSON.stringify(user?.settings ?? {})}</span>
      <button onClick={() => void logout()}>signout</button>
      <button onClick={() => void updateProfile({ display_name: 'Alice Updated' })}>rename</button>
      <button onClick={() => void updateSettings({ volume: 0.4 })}>patch-vol</button>
    </div>
  );
}

function App({ initialEntries = ['/profile'] }: { initialEntries?: string[] }) {
  return (
    <MemoryRouter initialEntries={initialEntries}>
      <AuthProvider>
        <ThemeProvider>
          <Routes>
            <Route path="/login" element={<LoginPage />} />
            <Route path="/profile" element={<RequireAuth><Profile /></RequireAuth>} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </ThemeProvider>
      </AuthProvider>
    </MemoryRouter>
  );
}

describe('authentication flow', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
    tokens.clear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('redirects unauthenticated users, logs in, updates profile and logs out', async () => {
    vi.stubGlobal('fetch', vi.fn().mockImplementation((url: string, init?: RequestInit) => {
      if (url === '/api/v1/auth/login') {
        expect(JSON.parse(String(init?.body))).toMatchObject({ username: 'alice', password: 'secret' });
        return Promise.resolve(jsonResponse({
          access_token: 'access-1', refresh_token: 'refresh-1', token_type: 'Bearer',
          expires_in: 900, session_id: 'sess-1', user: testUser,
        }));
      }
      if (url === '/api/v1/users/me' && init?.method === undefined) {
        return Promise.resolve(jsonResponse(testUser));
      }
      if (url === '/api/v1/users/me' && init?.method === 'PATCH') {
        return Promise.resolve(jsonResponse({ ...testUser, display_name: 'Alice Updated' }));
      }
      if (url === '/api/v1/auth/logout') {
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      return Promise.resolve(jsonResponse({ error: { code: 'not_found', message: 'unexpected' } }, 404));
    }));

    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole('heading', { name: 'С возвращением' });

    await user.type(screen.getByLabelText('Имя пользователя'), 'alice');
    await user.type(screen.getByLabelText('Пароль'), 'secret');
    await user.click(screen.getByRole('button', { name: 'Войти' }));

    await screen.findByTestId('who');
    expect(screen.getByTestId('who')).toHaveTextContent('alice');
    expect(tokens.access).toBe('access-1');

    await user.click(screen.getByText('rename'));
    await waitFor(() => expect(screen.getByTestId('display')).toHaveTextContent('Alice Updated'));

    await user.click(screen.getByText('signout'));
    await screen.findByRole('heading', { name: 'С возвращением' });
    expect(tokens.access).toBeNull();
    expect(tokens.refresh).toBeNull();
  });

  it('clears stored credentials when /users/me rejects with 401', async () => {
    tokens.access = 'stale';
    tokens.cachedUser = testUser;
    vi.spyOn(api, 'getMe').mockRejectedValue(new ApiError(401, 'unauthorized', 'invalid token'));

    render(<App />);
    await screen.findByRole('heading', { name: 'С возвращением' });
    await waitFor(() => expect(tokens.access).toBeNull());
    expect(tokens.cachedUser).toBeNull();
  });

  it('updateSettings sends ONLY the patch keys to server (server shallow-merges) and merges locally', async () => {
    tokens.access = 'tok';
    tokens.cachedUser = { ...testUser, settings: { theme: 'dark', quality: 'original', volume: 1 } };
    vi.spyOn(api, 'getMe').mockResolvedValue({ ...testUser, settings: { theme: 'dark', quality: 'original', volume: 1 } });
    const updateMe = vi.spyOn(api, 'updateMe').mockImplementation(async (patch) => ({
      ...testUser,
      settings: { theme: 'dark', quality: 'original', volume: 1, ...patch.settings },
    }));

    render(<App />);
    await screen.findByTestId('who');
    await waitFor(() => expect(screen.getByTestId('settings')).toHaveTextContent('"volume":1'));
    fireEvent.click(screen.getByText('patch-vol'));

    await waitFor(() => expect(updateMe).toHaveBeenCalledWith({ settings: { volume: 0.4 } }));
    await waitFor(() => {
      const s = JSON.parse(screen.getByTestId('settings').textContent!);
      expect(s).toMatchObject({ theme: 'dark', quality: 'original', volume: 0.4 });
    });
  });

  it('older slow PATCH response does not overwrite a newer settings change', async () => {
    tokens.access = 'tok';
    tokens.cachedUser = testUser;
    const u = { ...testUser };
    vi.spyOn(api, 'getMe').mockResolvedValue(u);
    let resolveFirst!: (v: User) => void;
    vi.spyOn(api, 'updateMe').mockImplementation((patch) => {
      if (patch.settings?.volume === 0.2) {
        return new Promise<User>((res) => { resolveFirst = res; });
      }
      return Promise.resolve({ ...u, settings: { volume: 0.8 } });
    });

    function RaceHarness() {
      const { user, updateSettings } = useAuth();
      return (
        <div>
          <span data-testid="vol">{String(user?.settings?.volume)}</span>
          <button onClick={() => void updateSettings({ volume: 0.2 })}>first</button>
          <button onClick={() => void updateSettings({ volume: 0.8 })}>second</button>
        </div>
      );
    }
    render(<AuthProvider><RaceHarness /></AuthProvider>);
    fireEvent.click(screen.getByText('first'));
    fireEvent.click(screen.getByText('second'));
    await waitFor(() => expect(screen.getByTestId('vol')).toHaveTextContent('0.8'));

    await act(async () => {
      resolveFirst({ ...u, settings: { volume: 0.2 } });
      await Promise.resolve();
    });
    expect(screen.getByTestId('vol')).toHaveTextContent('0.8'); // never regressed to stale 0.2
  });

  it('in-flight settings PATCH response arriving after logout never logs user back in', async () => {
    tokens.access = 'tok';
    tokens.cachedUser = testUser;
    vi.spyOn(api, 'getMe').mockResolvedValue(testUser);
    vi.spyOn(api, 'logout').mockResolvedValue(undefined);
    let resolvePatch!: (u: User) => void;
    vi.spyOn(api, 'updateMe').mockImplementation(() => new Promise<User>((r) => { resolvePatch = r; }));

    function Harness() {
      const { user, logout, updateSettings } = useAuth();
      return (
        <div>
          <span data-testid="who">{user?.username ?? 'anonymous'}</span>
          <button onClick={() => void updateSettings({ volume: 0.7 })}>change</button>
          <button onClick={() => void logout()}>logout</button>
        </div>
      );
    }
    render(<AuthProvider><Harness /></AuthProvider>);
    fireEvent.click(screen.getByText('change'));
    fireEvent.click(screen.getByText('logout'));
    await waitFor(() => expect(screen.getByTestId('who')).toHaveTextContent('anonymous'));
    expect(tokens.access).toBeNull();

    await act(async () => {
      resolvePatch({ ...testUser, settings: { volume: 0.7 } });
      await Promise.resolve();
    });
    expect(screen.getByTestId('who')).toHaveTextContent('anonymous');
    expect(tokens.access).toBeNull();
  });

  it('merges WS user.settings.updated events into user.settings', async () => {
    tokens.access = 'tok';
    tokens.cachedUser = { ...testUser, settings: { volume: 1 } };
    vi.spyOn(api, 'getMe').mockResolvedValue({ ...testUser, settings: { volume: 1 } });

    render(<App />);
    await waitFor(() => expect(screen.getByTestId('settings')).toHaveTextContent('"volume":1'));

    act(() => {
      publishRefresh({
        type: 'user.settings.updated',
        payload: { settings: { theme: 'light', volume: 0.25 } },
        ts: new Date().toISOString(),
      });
    });
    await waitFor(() => {
      const s = JSON.parse(screen.getByTestId('settings').textContent!);
      expect(s.theme).toBe('light');
      expect(s.volume).toBe(0.25);
    });
    expect(document.documentElement.dataset.theme).toBe('latte');
  });
});
