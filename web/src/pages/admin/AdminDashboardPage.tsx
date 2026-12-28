import { Link } from 'react-router-dom';
import { api } from '../../api/client';
import { Icon } from '../../components/Icon';
import { useAsync } from '../../utils/useAsync';
import { formatBytes, formatDateTime, formatSeconds, relativeTime } from '../../utils/format';
import { albumsCount, artistsCount, countPhrase, scanStatusLabel, tracksCount } from '../../utils/i18n';
import { useEventRefresh } from '../../ws/useEvents';

export function AdminDashboardPage() {
  const stats = useAsync(() => api.adminStats(), []);
  const scan = useAsync(() => api.adminScanStatus(), []);

  useEventRefresh(
    (event) => event.type.startsWith('library.scan.') || event.type.startsWith('library.root.'),
    () => { stats.reload(); scan.reload(); },
    400,
  );

  const s = stats.data;

  return (
    <div>
      {stats.error && <div className="error-banner" role="alert">{stats.error}</div>}
      {stats.loading && !s && <div className="center-state">Загрузка сводки…</div>}
      {s && (
        <>
          <div className="stat-grid">
            <div className="stat-card">
              <div className="stat-label">Пользователи</div>
              <div className="stat-value">{s.users.total.toLocaleString('ru-RU')}</div>
              <div className="stat-sub">активных: {s.users.active} · админ.: {s.users.admins}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">Медиатека</div>
              <div className="stat-value">{s.library.tracks.toLocaleString('ru-RU')}</div>
              <div className="stat-sub">{albumsCount(s.library.albums)} · {artistsCount(s.library.artists)}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">Корни библиотеки</div>
              <div className="stat-value">{s.library.roots.toLocaleString('ru-RU')}</div>
              <div className="stat-sub">отсутствует файлов: {s.library.missing}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">Активные сессии</div>
              <div className="stat-value">{s.sessions.active.toLocaleString('ru-RU')}</div>
              <div className="stat-sub">подключений WS: {s.realtime.websocket_clients}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">Активные потоки</div>
              <div className="stat-value">{s.realtime.active_streams.toLocaleString('ru-RU')}</div>
              <div className="stat-sub">{countPhrase(s.realtime.active_streams, 'активный ответ', 'активных ответа', 'активных ответов')}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">Кэш транскода</div>
              <div className="stat-value">{formatBytes(s.storage.cache_bytes)}</div>
              <div className="stat-sub">{countPhrase(s.library.scan_runs, 'сканирование', 'сканирования', 'сканирований')}</div>
            </div>
          </div>

          <div className="admin-panel">
            <div className="section-header">
              <h2>Состояние сервера</h2>
              <div className="spacer" />
              <button className="btn small" onClick={() => { stats.reload(); scan.reload(); }}>
                <Icon name="refresh" size={14} /> Обновить
              </button>
            </div>
            <div className="settings-grid">
              <div className="settings-row"><span className="settings-key">Время работы</span><span className="settings-val">{formatSeconds(s.server.uptime_sec)}</span></div>
              <div className="settings-row"><span className="settings-key">Запущен</span><span className="settings-val">{formatDateTime(s.server.started_at)}</span></div>
              <div className="settings-row"><span className="settings-key">Сканирование</span>
                <span className="settings-val"><span className={`badge ${scan.data?.running ? 'warn' : 'ok'}`}>{scan.data?.running ? 'Выполняется' : 'Готов к работе'}</span></span>
              </div>
              <div className="settings-row"><span className="settings-key">Последний скан</span><span className="settings-val">{scan.data?.last_run ? relativeTime(scan.data.last_run.started_at) : 'Ещё не выполнялся'}</span></div>
            </div>
            {scan.data?.last_run && (
              <p className="track-sub" style={{ marginTop: 12 }}>
                Итог последнего скана: {scanStatusLabel(scan.data.last_run.status)} · добавлено {tracksCount(scan.data.last_run.tracks_added)} · обновлено: {scan.data.last_run.tracks_updated} · удалено: {scan.data.last_run.tracks_removed} · ошибок: {scan.data.last_run.errors_count}
              </p>
            )}
            <div className="row" style={{ marginTop: 16 }}>
              <Link className="btn primary" to="/admin/library">
                <Icon name="folder" size={15} /> Библиотека и сканирование
              </Link>
              <Link className="btn" to="/admin/users">
                <Icon name="users" size={15} /> Управление пользователями
              </Link>
              <Link className="btn" to="/admin/logs">
                <Icon name="fileText" size={15} /> Открыть журналы
              </Link>
            </div>
          </div>
        </>
      )}
    </div>
  );
}
