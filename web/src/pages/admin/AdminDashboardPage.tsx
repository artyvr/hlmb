import { Link } from 'react-router-dom';
import { api } from '../../api/client';
import { useAsync } from '../../utils/useAsync';
import { formatBytes, formatDateTime, formatSeconds, relativeTime } from '../../utils/format';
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
      {stats.error && <div className="error-banner">{stats.error}</div>}
      {stats.loading && !s && <div className="center-state">Loading dashboard…</div>}
      {s && (
        <>
          <div className="stat-grid">
            <div className="stat-card">
              <div className="stat-label">Users</div>
              <div className="stat-value">{s.users.total}</div>
              <div className="stat-sub">{s.users.active} active · {s.users.admins} admin(s)</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">Library</div>
              <div className="stat-value">{s.library.tracks.toLocaleString('en-US')}</div>
              <div className="stat-sub">{s.library.albums} albums · {s.library.artists} artists</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">Library roots</div>
              <div className="stat-value">{s.library.roots}</div>
              <div className="stat-sub">{s.library.missing} missing tracks</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">Active sessions</div>
              <div className="stat-value">{s.sessions.active}</div>
              <div className="stat-sub">{s.realtime.websocket_clients} {s.realtime.websocket_clients === 1 ? 'live connection' : 'live connections'}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">Active streams</div>
              <div className="stat-value">{s.realtime.active_streams}</div>
              <div className="stat-sub">in-flight audio responses</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">Transcode cache</div>
              <div className="stat-value">{formatBytes(s.storage.cache_bytes)}</div>
              <div className="stat-sub">{s.library.scan_runs} scan runs recorded</div>
            </div>
          </div>

          <div className="admin-panel">
            <div className="section-header">
              <h2>Server status</h2>
              <div className="spacer" />
              <button className="btn small" onClick={() => { stats.reload(); scan.reload(); }}>Refresh</button>
            </div>
            <div className="settings-grid">
              <div className="settings-row"><span className="settings-key">Uptime</span><span className="settings-val">{formatSeconds(s.server.uptime_sec)}</span></div>
              <div className="settings-row"><span className="settings-key">Started at</span><span className="settings-val">{formatDateTime(s.server.started_at)}</span></div>
              <div className="settings-row"><span className="settings-key">Scan running</span>
                <span className="settings-val"><span className={`badge ${scan.data?.running ? 'warn' : 'ok'}`}>{scan.data?.running ? 'Running' : 'Idle'}</span></span>
              </div>
              <div className="settings-row"><span className="settings-key">Last scan</span><span className="settings-val">{scan.data?.last_run ? relativeTime(scan.data.last_run.started_at) : 'Never'}</span></div>
            </div>
            {scan.data?.last_run && (
              <p className="track-sub" style={{ marginTop: 12 }}>
                Last run: {scan.data.last_run.status} · +{scan.data.last_run.tracks_added} added ·
                {' '}{scan.data.last_run.tracks_updated} updated · {scan.data.last_run.tracks_removed} removed ·
                {' '}{scan.data.last_run.errors_count} errors
              </p>
            )}
            <div className="row" style={{ marginTop: 16 }}>
              <Link className="btn primary" to="/admin/library">Manage library &amp; scans</Link>
              <Link className="btn" to="/admin/users">Manage users</Link>
              <Link className="btn" to="/admin/logs">View logs</Link>
            </div>
          </div>
        </>
      )}
    </div>
  );
}
