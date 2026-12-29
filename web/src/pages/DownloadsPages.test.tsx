import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from '../api/client';
import type { ClientDownloadsConfig, User } from '../api/types';
import { AuthProvider } from '../auth/AuthContext';
import { DEFAULT_DOWNLOADS_CONFIG } from '../utils/downloadLinks';
import { testUser } from '../test/fixtures';
import { DownloadsPage } from './DownloadsPage';
import { AdminDownloadsPage } from './admin/AdminDownloadsPage';

const savedConfig: ClientDownloadsConfig = {
  ...DEFAULT_DOWNLOADS_CONFIG,
  platforms: DEFAULT_DOWNLOADS_CONFIG.platforms.map((p) => ({ ...p })),
  updated_at: '2026-12-29T10:00:00Z',
};

const customConfig: ClientDownloadsConfig = {
  github_releases_url: 'https://github.com/example/musicbox-fork/releases',
  updated_at: '2026-12-29T11:00:00Z',
  platforms: [
    {
      platform: 'android',
      title: 'Android APK',
      version_label: '2.1.0',
      github_url: 'https://github.com/example/musicbox-fork/releases/download/v2.1.0/app.apk',
      local_url: 'http://192.168.50.20:8080/clients/musicbox-android.apk',
      primary_source: 'local',
      hint: 'Локальная сборка для семьи',
    },
    {
      platform: 'windows',
      title: 'Windows',
      version_label: '2.1.0',
      github_url: 'https://github.com/example/musicbox-fork/releases/download/v2.1.0/musicbox.zip',
      local_url: '/api/v1/client-downloads/files/musicbox-win.zip',
      primary_source: 'github',
      hint: 'ZIP для Windows',
    },
    {
      platform: 'linux',
      title: 'Linux',
      version_label: '2.1.0',
      github_url: '',
      local_url: '/api/v1/client-downloads/files/musicbox_linux.deb',
      primary_source: 'local',
      hint: 'Только локальный пакет',
    },
  ],
};

function renderWithAuth(ui: React.ReactElement, user: User = testUser) {
  vi.spyOn(api, 'getMe').mockResolvedValue(user);
  localStorage.setItem('musicbox.user', JSON.stringify(user));
  localStorage.setItem('musicbox.access_token', 'test-token');
  return render(
    <MemoryRouter initialEntries={['/downloads']}>
      <AuthProvider>{ui}</AuthProvider>
    </MemoryRouter>,
  );
}

describe('client download links pages', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    localStorage.clear();
  });

  it('shows GitHub and local download links for Android, Windows and Linux', async () => {
    vi.spyOn(api, 'clientDownloads').mockResolvedValue(customConfig);
    renderWithAuth(<DownloadsPage />, testUser);

    expect(await screen.findByRole('heading', { name: 'Скачать клиенты' })).toBeInTheDocument();
    expect(screen.getByText('Локальная сборка для семьи')).toBeInTheDocument();

    const androidGh = screen.getByRole('link', { name: 'Скачать Android APK с GitHub' });
    expect(androidGh).toHaveAttribute('href', customConfig.platforms[0].github_url);
    expect(androidGh).toHaveAttribute('target', '_blank');

    const androidLocal = screen.getByRole('link', { name: 'Скачать Android APK локально' });
    expect(androidLocal).toHaveAttribute('href', 'http://192.168.50.20:8080/clients/musicbox-android.apk');

    const winLocal = screen.getByRole('link', { name: 'Скачать Windows локально' });
    expect(winLocal).toHaveAttribute('href', '/api/v1/client-downloads/files/musicbox-win.zip');
    expect(winLocal).toHaveAttribute('download');

    // Linux has only local link configured -> GitHub button omitted, local button present.
    expect(screen.queryByRole('link', { name: 'Скачать Linux с GitHub' })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Скачать Linux локально' })).toHaveAttribute('href', '/api/v1/client-downloads/files/musicbox_linux.deb');

    // Regular user does not get admin edit shortcut; admin does (checked below).
    expect(screen.queryByRole('link', { name: /Редактировать ссылки/ })).not.toBeInTheDocument();
  });

  it('shows edit shortcut for admin users', async () => {
    vi.spyOn(api, 'clientDownloads').mockResolvedValue(customConfig);
    renderWithAuth(<DownloadsPage />, { ...testUser, role: 'admin' });
    expect(await screen.findByRole('link', { name: /Редактировать ссылки/ })).toHaveAttribute('href', '/admin/downloads');
  });

  it('edits and saves client download links in admin panel', async () => {
    vi.spyOn(api, 'clientDownloads').mockResolvedValue(savedConfig);
    const updateSpy = vi.spyOn(api, 'adminUpdateClientDownloads').mockImplementation(async (body) => ({
      ...body,
      updated_at: '2026-12-29T12:00:00Z',
    }));

    renderWithAuth(<AdminDownloadsPage />, { ...testUser, role: 'admin' });

    const ghInput = (await screen.findAllByLabelText('Ссылка на скачивание с GitHub'))[0] as HTMLInputElement;
    expect(ghInput.value).toContain('musicbox-1.1.0-android-universal.apk');

    fireEvent.change(ghInput, { target: { value: 'https://github.com/artyvr/hlmb/releases/download/v1.0.1/new.apk' } });
    const locInput = screen.getAllByLabelText('Локальная ссылка (сервер или LAN)')[0] as HTMLInputElement;
    fireEvent.change(locInput, { target: { value: '/api/v1/client-downloads/files/new.apk' } });
    const sourceSelect = screen.getAllByLabelText('Источник по умолчанию')[0] as HTMLSelectElement;
    fireEvent.change(sourceSelect, { target: { value: 'local' } });

    fireEvent.click(screen.getByRole('button', { name: /Сохранить ссылки/ }));

    await waitFor(() => expect(updateSpy).toHaveBeenCalledTimes(1));
    const body = updateSpy.mock.calls[0][0];
    expect(body.platforms[0].github_url).toBe('https://github.com/artyvr/hlmb/releases/download/v1.0.1/new.apk');
    expect(body.platforms[0].local_url).toBe('/api/v1/client-downloads/files/new.apk');
    expect(body.platforms[0].primary_source).toBe('local');
    expect(await screen.findByText('Ссылки на скачивание клиентов сохранены')).toBeInTheDocument();
  });

  it('blocks invalid URLs locally and restores defaults via reset button', async () => {
    vi.spyOn(api, 'clientDownloads').mockResolvedValue(customConfig);
    const updateSpy = vi.spyOn(api, 'adminUpdateClientDownloads').mockResolvedValue(customConfig);

    renderWithAuth(<AdminDownloadsPage />, { ...testUser, role: 'admin' });
    const locInput = (await screen.findAllByLabelText('Локальная ссылка (сервер или LAN)'))[0] as HTMLInputElement;

    fireEvent.change(locInput, { target: { value: '//evil.example.com/pkg.apk' } });
    fireEvent.click(screen.getByRole('button', { name: /Сохранить ссылки/ }));

    expect(await screen.findByRole('alert')).toHaveTextContent(/Локальная ссылка/);
    expect(updateSpy).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: /Вернуть стандартные ссылки/ }));
    expect(locInput.value).toBe(DEFAULT_DOWNLOADS_CONFIG.platforms[0].local_url);

    fireEvent.click(screen.getByRole('button', { name: /Сохранить ссылки/ }));
    await waitFor(() => expect(updateSpy).toHaveBeenCalledTimes(1));
  });
});
