import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { useAuth } from '../auth/AuthContext';

export type Theme = 'mocha' | 'macchiato' | 'frappe' | 'latte';

export const THEME_OPTIONS: Array<{ value: Theme; label: string; dark: boolean; accent: string; base: string }> = [
  { value: 'mocha', label: 'Catppuccin Mocha (тёмная)', dark: true, accent: '#cba6f7', base: '#1e1e2e' },
  { value: 'macchiato', label: 'Catppuccin Macchiato', dark: true, accent: '#c6a0f6', base: '#24273a' },
  { value: 'frappe', label: 'Catppuccin Frappé', dark: true, accent: '#ca9ee6', base: '#303446' },
  { value: 'latte', label: 'Catppuccin Latte (светлая)', dark: false, accent: '#8839ef', base: '#eff1f5' },
];

export const THEME_PALETTE_PREVIEW: Record<Theme, string[]> = {
  mocha: ['#1e1e2e', '#313244', '#585b70', '#cba6f7', '#89b4fa', '#a6e3a1', '#f38ba8', '#fab387'],
  macchiato: ['#24273a', '#363a4f', '#5b6078', '#c6a0f6', '#8aadf4', '#a6da95', '#ed8796', '#f5a97f'],
  frappe: ['#303446', '#414559', '#626880', '#ca9ee6', '#8caaee', '#a6d189', '#e78284', '#ef9f76'],
  latte: ['#eff1f5', '#ccd0da', '#bcc0cc', '#8839ef', '#1e66f5', '#40a02b', '#d20f39', '#fe640b'],
};

const THEME_KEY = 'musicbox.theme';

export function normalizeTheme(raw: unknown): Theme | null {
  if (raw === 'dark') return 'mocha';
  if (raw === 'light') return 'latte';
  if (raw === 'mocha' || raw === 'macchiato' || raw === 'frappe' || raw === 'latte') return raw;
  return null;
}

export function isDarkTheme(theme: Theme): boolean {
  return theme !== 'latte';
}

interface ThemeContextValue {
  theme: Theme;
  isDark: boolean;
  setTheme: (theme: Theme) => void;
  toggleTheme: () => void;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

function initialTheme(): Theme {
  try {
    const stored = window.localStorage.getItem(THEME_KEY);
    const normalized = normalizeTheme(stored);
    if (normalized) return normalized;
  } catch {
    // ignore
  }
  return 'mocha';
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const { user, updateSettings } = useAuth();
  const [theme, setThemeState] = useState<Theme>(initialTheme);

  useEffect(() => {
    const fromUser = normalizeTheme(user?.settings?.theme);
    if (fromUser) setThemeState(fromUser);
  }, [user?.id, user?.settings?.theme]);

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    document.documentElement.style.colorScheme = isDarkTheme(theme) ? 'dark' : 'light';
    const meta = document.querySelector('meta[name="theme-color"]');
    const base = THEME_OPTIONS.find((o) => o.value === theme)?.base ?? '#1e1e2e';
    meta?.setAttribute('content', base);
    try {
      window.localStorage.setItem(THEME_KEY, theme);
    } catch {
      // ignore
    }
  }, [theme]);

  const setTheme = useCallback(
    (next: Theme) => {
      setThemeState(next);
      if (user) void updateSettings({ theme: next }).catch(() => undefined);
    },
    [user, updateSettings],
  );

  const toggleTheme = useCallback(() => {
    const next: Theme = isDarkTheme(theme) ? 'latte' : 'mocha';
    setTheme(next);
  }, [theme, setTheme]);

  const value = useMemo(
    () => ({ theme, isDark: isDarkTheme(theme), setTheme, toggleTheme }),
    [theme, setTheme, toggleTheme],
  );
  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

export function useTheme(): ThemeContextValue {
  const ctx = useContext(ThemeContext);
  if (!ctx) throw new Error('useTheme must be used inside ThemeProvider');
  return ctx;
}
