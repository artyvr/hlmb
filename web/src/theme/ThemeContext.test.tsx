import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { api, tokens } from '../api/client';
import { AuthProvider } from '../auth/AuthContext';
import { testUser } from '../test/fixtures';
import { ThemeProvider, useTheme } from './ThemeContext';

function ThemeProbe() {
  const { theme, isDark, toggleTheme, setTheme } = useTheme();
  return (
    <div>
      <span data-testid="theme">{theme}</span>
      <span data-testid="dark">{String(isDark)}</span>
      <button onClick={toggleTheme}>toggle</button>
      <button onClick={() => setTheme('macchiato')}>macchiato</button>
      <button onClick={() => setTheme('frappe')}>frappe</button>
    </div>
  );
}

function renderWithTheme() {
  return render(
    <AuthProvider>
      <ThemeProvider>
        <ThemeProbe />
      </ThemeProvider>
    </AuthProvider>,
  );
}

describe('Catppuccin ThemeContext', () => {
  beforeEach(() => {
    window.localStorage.clear();
    tokens.clear();
    vi.restoreAllMocks();
    vi.spyOn(api, 'getMe').mockRejectedValue(new Error('not logged in'));
    vi.spyOn(api, 'updateMe').mockImplementation(async (patch) => ({
      ...testUser,
      settings: { ...(testUser.settings ?? {}), ...(patch.settings ?? {}) },
    }));
    document.documentElement.dataset.theme = 'mocha';
  });

  it('defaults to Catppuccin Mocha, toggles to Latte and back', async () => {
    renderWithTheme();
    await screen.findByTestId('theme');
    expect(screen.getByTestId('theme').textContent).toBe('mocha');
    expect(screen.getByTestId('dark').textContent).toBe('true');
    expect(document.documentElement.dataset.theme).toBe('mocha');
    expect(document.documentElement.lang || document.documentElement.dataset.theme).toBeTruthy();

    fireEvent.click(screen.getByText('toggle'));
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe('latte'));
    expect(screen.getByTestId('dark').textContent).toBe('false');
    expect(document.documentElement.style.colorScheme).toBe('light');

    fireEvent.click(screen.getByText('toggle'));
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe('mocha'));
  });

  it('supports Frappé and Macchiato flavors and applies user settings flavors', async () => {
    tokens.access = 'jwt';
    tokens.cachedUser = { ...testUser, settings: { theme: 'macchiato' } };
    vi.spyOn(api, 'getMe').mockResolvedValue({ ...testUser, settings: { theme: 'macchiato' } });
    renderWithTheme();
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe('macchiato'));

    fireEvent.click(screen.getByText('frappe'));
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe('frappe'));
  });

  it('migrates legacy dark/light stored theme names to Catppuccin flavors', async () => {
    window.localStorage.setItem('musicbox.theme', 'dark');
    renderWithTheme();
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe('mocha'));
  });
});
