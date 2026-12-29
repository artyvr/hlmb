import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Navigate, Route, Routes } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { api, tokens } from '../../api/client';
import type { User } from '../../api/types';
import { AuthProvider } from '../../auth/AuthContext';
import { RequireAdmin } from '../../auth/RequireAdmin';
import { AdminLayout } from '../../components/AdminLayout';
import { testUser } from '../../test/fixtures';
import { AdminDashboardPage } from './AdminDashboardPage';
import { AdminDownloadsPage } from './AdminDownloadsPage';
import { AdminLibraryPage } from './AdminLibraryPage';
import { AdminLogsPage } from './AdminLogsPage';
import { AdminSettingsPage } from './AdminSettingsPage';
import { AdminUsersPage } from './AdminUsersPage';

const adminUser: User = { ...testUser, username: 'admin', display_name: 'Admin', role: 'admin' };
const otherUser: User = {
  ...testUser,
  id: '22222222-2222-4222-8222-222222222222',
  username: 'alice',
};

const stats = {
  server: { started_at: '2026-01-01T00:00:00Z', uptime_sec: 3661 },
  users: { total: 2, active: 2, admins: 1 },
  sessions: { active: 3 },
  library: { roots: 1, tracks: 1234, albums: 42, artists: 12, missing: 1, scan_runs: 4 },
  storage: { cache_bytes: 2 * 1024 * 1024 },
  realtime: { websocket_clients: 1, active_streams: 2 },
};

function renderAdmin(initial = '/admin', me: User = adminUser) {
  tokens.access = 'test-access-token';
  tokens.cachedUser = me;
  vi.spyOn(api, 'getMe').mockResolvedValue(me);
  return render(
    <MemoryRouter initialEntries={[initial]}>
      <AuthProvider>
        <Routes>
          <Route path="/" element={<div>Home screen</div>} />
          <Route path="/admin" element={<RequireAdmin><AdminLayout /></RequireAdmin>}>
            <Route index element={<AdminDashboardPage />} />
            <Route path="users" element={<AdminUsersPage />} />
            <Route path="library" element={<AdminLibraryPage />} />
            <Route path="downloads" element={<AdminDownloadsPage />} />
            <Route path="logs" element={<AdminLogsPage />} />
            <Route path="settings" element={<AdminSettingsPage />} />
          </Route>
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </AuthProvider>
    </MemoryRouter>,
  );
}

describe('admin panel', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    vi.spyOn(api, 'adminStats').mockResolvedValue(stats);
    vi.spyOn(api, 'adminScanStatus').mockResolvedValue({
      running: false,
      last_run: {
        id: 'run-1', status: 'completed', started_at: '2026-01-02T00:00:00Z',
        tracks_added: 12, tracks_updated: 3, tracks_removed: 0, errors_count: 1,
      },
    });
    vi.spyOn(api, 'adminListUsers').mockResolvedValue({
      items: [adminUser, otherUser],
    });
    vi.spyOn(api, 'adminSessions').mockResolvedValue({ items: [] });
    vi.spyOn(api, 'adminRoots').mockResolvedValue({ items: [] });
    vi.spyOn(api, 'adminLibraryStats').mockResolvedValue(stats.library);
    vi.spyOn(api, 'adminScanRuns').mockResolvedValue({ items: [] });
    vi.spyOn(api, 'adminLibraryTracks').mockResolvedValue({ items: [] });
    vi.spyOn(api, 'adminLogs').mockResolvedValue({ items: [] });
    vi.spyOn(api, 'adminSettings').mockResolvedValue({ http_addr: ':8080', log_level: 'info' });
  });

  it('blocks non-admin users from admin routes', async () => {
    renderAdmin('/admin', testUser);
    expect(await screen.findByText('Home screen')).toBeInTheDocument();
    expect(screen.queryByText('Панель управления')).not.toBeInTheDocument();
    expect(api.adminStats).not.toHaveBeenCalled();
  });

  it('shows server, user, library, storage and stream stats', async () => {
    renderAdmin('/admin');
    expect(await screen.findByText('Панель управления')).toBeInTheDocument();
    expect(await screen.findByText('Активные потоки')).toBeInTheDocument();
    expect(screen.getByText(/1\s*234/)).toBeInTheDocument();
    expect(screen.getByText('2.0 МБ')).toBeInTheDocument();
    expect(screen.getByText('3')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Библиотека и сканирование' })).toHaveAttribute('href', '/admin/library');
  });

  it('creates users, toggles status and revokes sessions', async () => {
    const user = userEvent.setup();
    vi.spyOn(api, 'adminCreateUser').mockResolvedValue(otherUser);
    vi.spyOn(api, 'adminUpdateUser').mockResolvedValue({ ...otherUser, is_active: false });
    vi.spyOn(api, 'adminSessions').mockResolvedValue({
      items: [{
        id: 'sess-1', user_id: otherUser.id, username: 'alice',
        device_name: 'Web', user_agent: 'Mozilla', ip: '127.0.0.1',
        created_at: '2026-01-01T00:00:00Z', last_used_at: '2026-01-01T00:00:00Z',
        expires_at: '2026-01-02T00:00:00Z',
      }],
    });
    vi.spyOn(api, 'adminRevokeSession').mockResolvedValue();

    renderAdmin('/admin/users');
    await screen.findByText('Панель управления');
    await user.type(screen.getByLabelText('Имя пользователя'), 'bob');
    await user.type(screen.getByLabelText('Пароль'), 'long-password');
    await user.click(screen.getByRole('button', { name: 'Создать пользователя' }));
    await waitFor(() => expect(api.adminCreateUser).toHaveBeenCalledWith({
      username: 'bob', password: 'long-password', display_name: '', role: 'user',
    }));

    const row = within(screen.getAllByRole('table')[0]).getByRole('row', { name: /alice/ });
    await user.click(within(row).getByRole('button', { name: 'Отключить' }));
    await waitFor(() => expect(api.adminUpdateUser).toHaveBeenCalledWith(otherUser.id, { is_active: false }));

    await user.click(screen.getByRole('button', { name: 'Отозвать' }));
    await waitFor(() => expect(api.adminRevokeSession).toHaveBeenCalledWith('sess-1'));
  });

  it('adds a library root, triggers a scan and shows scan errors', async () => {
    const user = userEvent.setup();
    vi.spyOn(api, 'adminCreateRoot').mockResolvedValue({
      id: 'root-1', path: '/media/music', label: 'Main', is_enabled: true,
      created_at: '2026-01-01T00:00:00Z',
    });
    vi.spyOn(api, 'adminTriggerScan').mockResolvedValue({
      status: 'completed',
      summary: {
        run: {
          id: 'run-2', status: 'completed', started_at: '2026-01-02T00:00:00Z',
          tracks_added: 5, tracks_updated: 0, tracks_removed: 0, errors_count: 1,
        },
      },
    });
    vi.spyOn(api, 'adminScanErrors').mockResolvedValue({
      items: [{ id: 1, scan_run_id: 'run-2', path: '/media/music/bad.mp3', error: 'corrupt header', created_at: '2026-01-02T00:00:00Z' }],
    });
    vi.spyOn(api, 'adminScanRuns').mockResolvedValue({
      items: [{
        id: 'run-2', status: 'completed', started_at: '2026-01-02T00:00:00Z',
        tracks_added: 5, tracks_updated: 0, tracks_removed: 0, errors_count: 1,
      }],
    });

    renderAdmin('/admin/library');
    await screen.findByText('Корни библиотеки');
    await user.type(screen.getByLabelText('Полный путь к папке'), '/media/music');
    await user.click(screen.getByRole('button', { name: 'Добавить корень' }));
    await waitFor(() => expect(api.adminCreateRoot).toHaveBeenCalledWith({ path: '/media/music', label: '' }));

    await user.click(screen.getByRole('button', { name: 'Сканировать все' }));
    await waitFor(() => expect(api.adminTriggerScan).toHaveBeenCalledWith(undefined));

    await user.click(screen.getByRole('button', { name: 'Смотреть ошибки' }));
    expect(await screen.findByText('/media/music/bad.mp3')).toBeInTheDocument();
    expect(screen.getByText('corrupt header')).toBeInTheDocument();
  });

  it('displays real logs and system settings', async () => {
    vi.spyOn(api, 'adminLogs').mockResolvedValue({
      items: [{ time: '2026-01-02T00:00:00Z', level: 'INFO', message: 'library scan triggered' }],
    });
    renderAdmin('/admin/logs');
    expect(await screen.findByText('library scan triggered')).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: 'Уровень журнала' })).toBeInTheDocument();
  });

  it('displays active runtime settings without secrets', async () => {
    renderAdmin('/admin/settings');
    expect(await screen.findByText(':8080')).toBeInTheDocument();
    expect(screen.getByText('info')).toBeInTheDocument();
    expect(screen.queryByText(/jwt_secret/i)).not.toBeInTheDocument();
  });

  it('overrides and resets track metadata via modal with Escape support', async () => {
    const trackInfo = {
      id: 'track-admin-1', library_root_id: 'r1', path: '/music/a.mp3',
      title: 'Original Title', artist: 'Orig Artist', album: 'Orig Album', album_artist: 'Orig Artist',
      year: 2020, genre: 'Rock', duration_ms: 10000, codec: 'mp3', format: 'mp3', scan_status: 'active',
      added_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z',
    };
    vi.spyOn(api, 'adminLibraryTracks').mockResolvedValue({ items: [trackInfo] });
    vi.spyOn(api, 'adminOverrideMetadata').mockResolvedValue({ ...trackInfo, title: 'Overridden Title' });
    vi.spyOn(api, 'adminResetMetadata').mockResolvedValue(undefined);

    renderAdmin('/admin/library');
    const btn = await screen.findByRole('button', { name: 'Метаданные: Original Title' });
    await userEvent.setup().click(btn);

    const dialog = await screen.findByRole('dialog', { name: 'Метаданные трека' });
    expect(dialog).toHaveAttribute('aria-modal', 'true');
    const titleInput = within(dialog).getByLabelText('Название');
    fireEvent.change(titleInput, { target: { value: 'Overridden Title' } });
    fireEvent.change(within(dialog).getByLabelText('Жанр'), { target: { value: 'Ambient' } });
    await userEvent.setup().click(within(dialog).getByRole('button', { name: 'Сохранить' }));

    await waitFor(() => expect(api.adminOverrideMetadata).toHaveBeenCalledWith('track-admin-1', expect.objectContaining({
      title: 'Overridden Title', genre: 'Ambient',
    })));

    await userEvent.setup().click(await screen.findByRole('button', { name: 'Сбросить метаданные: Original Title' }));
    await waitFor(() => expect(api.adminResetMetadata).toHaveBeenCalledWith('track-admin-1'));
  });

  it('scan errors dialog closes on Escape and scan errors API uses real run ids', async () => {
    vi.spyOn(api, 'adminScanRuns').mockResolvedValue({
      items: [{
        id: 'run-x', status: 'completed', started_at: '2026-01-02T00:00:00Z',
        tracks_added: 1, tracks_updated: 0, tracks_removed: 0, errors_count: 1,
      }],
    });
    vi.spyOn(api, 'adminScanErrors').mockResolvedValue({
      items: [{ id: 9, scan_run_id: 'run-x', path: '/music/broken.mp3', error: 'bad header', created_at: '2026-01-02T00:00:00Z' }],
    });
    renderAdmin('/admin/library');
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Смотреть ошибки' }));
    const dialog = await screen.findByRole('dialog', { name: 'Ошибки сканирования' });
    expect(dialog).toHaveAttribute('aria-modal', 'true');
    expect(await screen.findByText('/music/broken.mp3')).toBeInTheDocument();

    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Ошибки сканирования' })).not.toBeInTheDocument());
  });
});
