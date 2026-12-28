import { useEffect, useState } from 'react';
import { api } from '../../api/client';
import { Icon } from '../../components/Icon';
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
        <h2>Журналы сервера</h2>
        <div className="spacer" />
        <label className="row" style={{ gap: 6, fontSize: 12 }}>
          <input type="checkbox" checked={autoRefresh} onChange={(e) => setAutoRefresh(e.target.checked)} />
          Автообновление (10 с)
        </label>
        <select className="select" style={{ width: 'auto' }} value={limit} onChange={(e) => setLimit(Number(e.target.value))} aria-label="Лимит записей">
          <option value={50}>Последние 50</option>
          <option value={200}>Последние 200</option>
          <option value={500}>Последние 500</option>
          <option value={1000}>Последние 1000</option>
        </select>
        <select className="select" style={{ width: 'auto' }} value={level} onChange={(e) => setLevel(e.target.value as (typeof LEVELS)[number])} aria-label="Уровень журнала">
          {LEVELS.map((l) => <option key={l} value={l}>{l === 'ALL' ? 'Все' : l}</option>)}
        </select>
        <button className="btn small" onClick={() => logs.reload()}>
          <Icon name="refresh" size={13} /> Обновить
        </button>
      </div>

      {logs.error && <div className="error-banner" role="alert">{logs.error}</div>}
      {logs.loading && !logs.data && <div className="center-state">Загрузка журналов…</div>}
      <p className="track-sub">Последние записи из буфера памяти сервера, сначала новые. Полный поток журналов выводится в stdout контейнера. Служебные тексты журналов формируются сервером.</p>

      <div className="log-list">
        {entries.map((entry, i) => (
          <div className="log-row" key={`${entry.time}-${i}`}>
            <span className="track-sub">{formatDateTime(entry.time)}</span>
            <span className={`log-level ${entry.level}`}>{entry.level}</span>
            <div style={{ minWidth: 0 }}>
              <div className="log-msg">{entry.message}</div>
              {entry.attrs && Object.keys(entry.attrs).length > 0 && (
                <div className="log-attrs mono">{JSON.stringify(entry.attrs)}</div>
              )}
            </div>
          </div>
        ))}
      </div>
      {!logs.loading && entries.length === 0 && <div className="empty-state">Записи не найдены для выбранного фильтра.</div>}
    </div>
  );
}
