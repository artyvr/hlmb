import { useEffect, useState } from 'react';
import { api } from '../../api/client';
import { formatDateTime } from '../../utils/format';
import { useAsync } from '../../utils/useAsync';

const LEVELS = ['ALL', 'INFO', 'WARN', 'ERROR', 'DEBUG'] as const;

export function AdminLogsPage() {
  const [limit, setLimit] = useState(200);
  const [level, setLevel] = useState<(typeof LEVELS)[number]>('ALL');
  const [autoRefresh, setAutoRefresh] = useState(false);
  const logs = useAsync(() => api.adminLogs(limit), [limit]);

  useEffect(() => {
    if (!autoRefresh) return;
    const timer = window.setInterval(() => logs.reload(), 10000);
    return () => window.clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoRefresh]);

  const entries = (logs.data?.items ?? []).filter((e) => level === 'ALL' || e.level === level);

  return (
    <div className="admin-panel">
      <div className="section-header">
        <h2>Server logs</h2>
        <div className="spacer" />
        <label className="row" style={{ gap: 6, fontSize: 12 }}>
          <input type="checkbox" checked={autoRefresh} onChange={(e) => setAutoRefresh(e.target.checked)} />
          Auto-refresh (10s)
        </label>
        <select className="select" style={{ width: 'auto' }} value={limit} onChange={(e) => setLimit(Number(e.target.value))} aria-label="Log limit">
          <option value={50}>Last 50</option>
          <option value={200}>Last 200</option>
          <option value={500}>Last 500</option>
          <option value={1000}>Last 1000</option>
        </select>
        <select className="select" style={{ width: 'auto' }} value={level} onChange={(e) => setLevel(e.target.value as (typeof LEVELS)[number])} aria-label="Log level">
          {LEVELS.map((l) => <option key={l} value={l}>{l}</option>)}
        </select>
        <button className="btn small" onClick={() => logs.reload()}>Refresh</button>
      </div>
      {logs.error && <div className="error-banner">{logs.error}</div>}
      {logs.loading && !logs.data && <div className="center-state">Loading logs…</div>}
      <p className="track-sub">Most recent in-memory log entries, newest first. Full logs are written to stdout (and the logs volume in Docker Compose).</p>
      <div className="log-list">
        {entries.map((entry, i) => (
          <div className="log-row" key={`${entry.time}-${i}`}>
            <span className="track-sub">{formatDateTime(entry.time)}</span>
            <span className={`log-level ${entry.level}`}>{entry.level}</span>
            <div>
              <div className="log-msg">{entry.message}</div>
              {entry.attrs && Object.keys(entry.attrs).length > 0 && (
                <div className="log-attrs mono">{JSON.stringify(entry.attrs)}</div>
              )}
            </div>
          </div>
        ))}
      </div>
      {!logs.loading && entries.length === 0 && <div className="empty-state">No log entries match the selected filter.</div>}
    </div>
  );
}
