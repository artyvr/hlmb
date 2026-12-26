import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api, ApiError, tokens } from '../api/client';
import { AuthProvider } from '../auth/AuthContext';
import { RequireAuth } from '../auth/RequireAuth';
import { PlayerProvider } from '../player/PlayerContext';
import { ThemeProvider } from '../theme/ThemeContext';
import { testUser } from '../test/fixtures';
import { LoginPage } from './LoginPage';
import { ProfileSettingsPage } from './ProfileSettingsPage';

function renderProfile() {
  return render(
    <MemoryRouter initialEntries={['/profile']}>
      <AuthProvider>
        <ThemeProvider>
          <PlayerProvider>
            <Routes>
              <Route path="/login" element={<LoginPage />} />
              <Route path="/profile" element={<RequireAuth><ProfileSettingsPage onOpenEQ={() => undefined} /></RequireAuth>} />
            </Routes>
          </PlayerProvider>
        </ThemeProvider>
      </AuthProvider>
    </MemoryRouter>,
  );
}

describe('ProfileSettingsPage', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
    tokens.clear();
    vi.restoreAllMocks();
    tokens.access = 'profile-access';
    tokens.refresh = 'profile-refresh';
    tokens.cachedUser = { ...testUser, settings: {} };
    vi.spyOn(api, 'getMe').mockResolvedValue({ ...testUser, settings: {} });
    vi.spyOn(api, 'listFavorites').mockResolvedValue({ items: [] });
    vi.spyOn(api, 'mySessions').mockResolvedValue({ items: [] });
    vi.spyOn(api, 'updateMe').mockImplementation(async (patch) => ({
      ...testUser,
      settings: { ...(patch.settings ?? {}) },
    }));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('exposes crossfade and ReplayGain settings and syncs them to account settings', async () => {
    const updateMe = vi.mocked(api.updateMe);
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    renderProfile();
    await act(async () => { await vi.advanceTimersByTimeAsync(20); });

    const cf = screen.getByLabelText('Crossfade duration') as HTMLSelectElement;
    const rg = screen.getByLabelText('ReplayGain loudness normalization') as HTMLSelectElement;
    expect(cf.value).toBe('0');
    expect(rg.value).toBe('off');

    fireEvent.change(cf, { target: { value: '4' } });
    fireEvent.change(rg, { target: { value: 'track' } });
    expect((screen.getByLabelText('Crossfade duration') as HTMLSelectElement).value).toBe('4');
    expect((screen.getByLabelText('ReplayGain loudness normalization') as HTMLSelectElement).value).toBe('track');

    await act(async () => { await vi.advanceTimersByTimeAsync(600); });
    const bodies = updateMe.mock.calls.map((c) => c[0].settings ?? {});
    const mergedSent = Object.assign({}, ...bodies);
    expect(mergedSent.crossfade_seconds).toBe(4);
    expect(mergedSent.replaygain_mode).toBe('track');
  });

  it('changing password revokes session locally, redirects to /login with notice', async () => {
    const changePw = vi.spyOn(api, 'changePassword').mockResolvedValue(undefined);
    renderProfile();
    await screen.findByRole('heading', { name: 'Change password' });

    fireEvent.change(screen.getByLabelText('Current password'), { target: { value: 'OldPassword123!' } });
    fireEvent.change(screen.getByLabelText(/New password/), { target: { value: 'NewPassword456!' } });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Change password' }));

    expect(changePw).toHaveBeenCalledWith('OldPassword123!', 'NewPassword456!');
    await screen.findByRole('heading', { name: 'Welcome back' });
    expect(screen.getByRole('status')).toHaveTextContent('Password changed. Please sign in again.');
    expect(tokens.access).toBeNull();
    expect(tokens.refresh).toBeNull();
  });

  it('wrong current password shows error and keeps user signed in', async () => {
    vi.spyOn(api, 'changePassword').mockRejectedValue(new ApiError(401, 'invalid_credentials', 'invalid username or password'));
    renderProfile();
    await screen.findByRole('heading', { name: 'Change password' });

    fireEvent.change(screen.getByLabelText('Current password'), { target: { value: 'WrongPassword!' } });
    fireEvent.change(screen.getByLabelText(/New password/), { target: { value: 'NewPassword456!' } });
    fireEvent.click(screen.getByRole('button', { name: 'Change password' }));

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(/invalid/i));
    expect(tokens.access).toBe('profile-access'); // session NOT cleared
    expect(screen.getByRole('heading', { name: 'Change password' })).toBeInTheDocument();
  });
});
