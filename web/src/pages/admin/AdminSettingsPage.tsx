import { api } from '../../api/client';
import { useAsync } from '../../utils/useAsync';

const groups: Array<{ title: string; keys: string[] }> = [
  { title: 'Server', keys: ['http_addr', 'log_level', 'log_format', 'trusted_proxy', 'trusted_proxy_cidrs', 'cors_origins'] },
  { title: 'Authentication & security', keys: ['jwt_access_ttl', 'jwt_refresh_ttl', 'max_login_attempts', 'login_rate_window', 'auth_rate_limit_per_min', 'allow_registration', 'stream_token_ttl'] },
  { title: 'Database', keys: ['db_host', 'db_port', 'db_name', 'db_sslmode'] },
  { title: 'Library & media', keys: ['music_path', 'scan_interval', 'scan_workers', 'scan_batch_size', 'cache_dir', 'transcoding_enabled', 'transcode_max_concurrency', 'transcode_timeout', 'transcode_cache_max_mb', 'transcode_cache_max_age', 'max_concurrent_streams', 'ws_max_clients', 'history_retention_days'] },
];

const labels: Record<string, string> = {
  http_addr: 'HTTP address',
  log_level: 'Log level',
  log_format: 'Log format',
  trusted_proxy: 'Trusted proxy',
  cors_origins: 'CORS origins',
  jwt_access_ttl: 'Access token TTL',
  jwt_refresh_ttl: 'Refresh token TTL',
  max_login_attempts: 'Max login attempts',
  login_rate_window: 'Login rate window',
  allow_registration: 'Allow registration',
  stream_token_ttl: 'Stream token TTL',
  db_host: 'Database host',
  db_port: 'Database port',
  db_name: 'Database name',
  db_sslmode: 'Database SSL mode',
  music_path: 'Music path',
  scan_interval: 'Scan interval',
  cache_dir: 'Cache directory',
  transcoding_enabled: 'Transcoding enabled',
  trusted_proxy_cidrs: 'Trusted proxy CIDRs',
  auth_rate_limit_per_min: 'Auth rate limit / min',
  scan_workers: 'Scan workers',
  scan_batch_size: 'Scan batch size',
  transcode_max_concurrency: 'Max transcodes',
  transcode_timeout: 'Transcode timeout',
  transcode_cache_max_mb: 'Transcode cache limit (MiB)',
  transcode_cache_max_age: 'Transcode cache max age',
  max_concurrent_streams: 'Max concurrent streams',
  ws_max_clients: 'Max WebSocket clients',
  history_retention_days: 'History retention (days)',
};

function formatValue(value: unknown): string {
  if (value === null || value === undefined) return '—';
  if (typeof value === 'boolean') return value ? 'Yes' : 'No';
  if (Array.isArray(value)) return value.length ? value.join(', ') : 'None';
  return String(value);
}

export function AdminSettingsPage() {
  const settings = useAsync(() => api.adminSettings(), []);
  const data = settings.data;

  return (
    <div>
      {settings.error && <div className="error-banner">{settings.error}</div>}
      {settings.loading && !data && <div className="center-state">Loading settings…</div>}
      {data && (
        <>
          <div className="admin-panel">
            <p className="track-sub" style={{ marginBottom: 0 }}>
              These are the active runtime settings loaded from environment variables at server startup.
              Change them in <span className="mono">.env</span> / <span className="mono">docker-compose.yml</span> and restart the backend — secrets are never exposed here.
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
                  <button className="btn small" onClick={() => settings.reload()}>Refresh</button>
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
