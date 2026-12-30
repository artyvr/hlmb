import { api } from '../../api/client';
import { Icon } from '../../components/Icon';
import { useAsync } from '../../utils/useAsync';

const groups: Array<{ title: string; keys: string[] }> = [
  { title: 'Сервер', keys: ['http_addr', 'log_level', 'log_format', 'trusted_proxy', 'trusted_proxy_cidrs', 'cors_origins'] },
  { title: 'Аутентификация и безопасность', keys: ['jwt_access_ttl', 'jwt_refresh_ttl', 'max_login_attempts', 'login_rate_window', 'auth_rate_limit_per_min', 'allow_registration', 'stream_token_ttl'] },
  { title: 'База данных', keys: ['db_host', 'db_port', 'db_name', 'db_sslmode'] },
  { title: 'Медиатека и аудио', keys: ['music_path', 'cache_dir', 'downloads_dir', 'scan_interval', 'scan_workers', 'scan_batch_size', 'transcoding_enabled', 'transcode_max_concurrency', 'transcode_timeout', 'transcode_cache_max_mb', 'transcode_cache_max_age', 'max_concurrent_streams', 'ws_max_clients', 'history_retention_days', 'scan_runs_retention_days', 'scan_file_events_enabled', 'scan_event_debounce', 'scan_file_timeout'] },
];

const labels: Record<string, string> = {
  http_addr: 'HTTP-адрес',
  log_level: 'Уровень журнала',
  log_format: 'Формат журнала',
  trusted_proxy: 'Доверие прокси',
  cors_origins: 'Разрешённые источники CORS',
  jwt_access_ttl: 'Срок жизни access-токена',
  jwt_refresh_ttl: 'Срок жизни refresh-токена',
  max_login_attempts: 'Максимум попыток входа',
  login_rate_window: 'Окно блокировки входа',
  allow_registration: 'Разрешена регистрация',
  stream_token_ttl: 'Срок жизни токена потока',
  db_host: 'Хост базы данных',
  db_port: 'Порт базы данных',
  db_name: 'Имя базы данных',
  db_sslmode: 'Режим SSL базы данных',
  music_path: 'Путь к музыке',
  scan_interval: 'Интервал сканирования',
  cache_dir: 'Папка кэша',
  downloads_dir: 'Папка локальных пакетов клиентов',
  transcoding_enabled: 'Транскодирование включено',
  trusted_proxy_cidrs: 'Доверенные сети прокси (CIDR)',
  auth_rate_limit_per_min: 'Лимит auth-запросов в минуту',
  scan_workers: 'Потоков сканирования',
  scan_batch_size: 'Размер пакета записи',
  transcode_max_concurrency: 'Одновременных транскодов',
  transcode_timeout: 'Таймаут транскодирования',
  transcode_cache_max_mb: 'Лимит кэша транскода (МиБ)',
  transcode_cache_max_age: 'Срок жизни файла в кэше транскода',
  max_concurrent_streams: 'Максимум одновременных потоков',
  ws_max_clients: 'Максимум клиентов WebSocket',
  history_retention_days: 'Хранение истории (дней)',
  scan_runs_retention_days: 'Хранение журнала сканов (дней)',
  scan_file_events_enabled: 'События файловой системы',
  scan_event_debounce: 'Задержка пакета событий файлов',
  scan_file_timeout: 'Таймаут чтения одного файла',
};

function formatValue(value: unknown): string {
  if (value === null || value === undefined) return '—';
  if (typeof value === 'boolean') return value ? 'Да' : 'Нет';
  if (Array.isArray(value)) return value.length ? value.join(', ') : 'не задано';
  return String(value);
}

export function AdminSettingsPage() {
  const settings = useAsync(() => api.adminSettings(), []);
  const data = settings.data;

  return (
    <div>
      {settings.error && <div className="error-banner" role="alert">{settings.error}</div>}
      {settings.loading && !data && <div className="center-state">Загрузка настроек…</div>}
      {data && (
        <>
          <div className="admin-panel">
            <p className="track-sub">
              Ниже показаны действующие параметры, считанные из переменных окружения при запуске сервера. Изменяйте их в <span className="mono">.env</span> или <span className="mono">docker-compose.yml</span> и перезапускайте сервер. Секретные ключи здесь никогда не отображаются.
            </p>
          </div>
          {groups.map((g) => {
            const keys = g.keys.filter((k) => k in data);
            if (keys.length === 0) return null;
            return (
              <div className="admin-panel" key={g.title}>
                <div className="section-header">
                  <h2>{g.title}</h2>
                  <div className="spacer" />
                  <button className="btn small" onClick={() => settings.reload()}>
                    <Icon name="refresh" size={13} /> Обновить
                  </button>
                </div>
                <div className="settings-grid">
                  {keys.map((k) => (
                    <div className="settings-row" key={k}>
                      <span className="settings-key">{labels[k] ?? k}</span>
                      <span className="settings-val mono">{formatValue(data[k])}</span>
                    </div>
                  ))}
                </div>
              </div>
            );
          })}
        </>
      )}
    </div>
  );
}
