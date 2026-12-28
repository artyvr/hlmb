import { api } from '../api/client';
import { Icon } from '../components/Icon';
import { usePlayer } from '../player/PlayerContext';
import { formatDuration, relativeTime } from '../utils/format';
import { useAsync } from '../utils/useAsync';

export function HistoryPage() {
  const { data, loading, error, reload } = useAsync(() => api.history(100), []);
  const player = usePlayer();
  const items = data?.items ?? [];

  return (
    <div className="content">
      <div className="section-header">
        <h1>История прослушиваний</h1>
        <div className="spacer" />
        <button className="btn danger" disabled={!items.length} onClick={() => {
          if (window.confirm('Очистить историю прослушиваний?')) void api.clearHistory().then(reload);
        }}>
          <Icon name="trash" size={15} /> Очистить историю
        </button>
      </div>

      {error && <div className="error-banner" role="alert">{error}</div>}
      {loading ? <div className="center-state">Загрузка…</div> : items.length ? (
        <div className="table-scroll">
          <table className="track-list">
            <colgroup>
              <col style={{ width: 46 }} />
              <col />
              <col style={{ width: 155 }} />
              <col className="hide-mobile" style={{ width: 115 }} />
              <col className="hide-mobile" style={{ width: 120 }} />
            </colgroup>
            <thead>
              <tr>
                <th className="track-num">#</th>
                <th>Трек</th>
                <th>Когда</th>
                <th className="hide-mobile">Время звучания</th>
                <th className="hide-mobile">Устройство</th>
              </tr>
            </thead>
            <tbody>
              {items.map((h) => (
                <tr key={h.id}>
                  <td className="track-num">
                    <button className="text-btn" aria-label={`Слушать ${h.title}`} title={`Включить: ${h.title}`} disabled={!h.track_id}
                      onClick={() => h.track_id && void api.getTrack(h.track_id).then(player.playTrack).catch(() => undefined)}>
                      <Icon name="play" size={15} />
                    </button>
                  </td>
                  <td>
                    <div className="track-main">
                      <div className="track-main-text">
                        <div className="track-title" title={h.title}>{h.title}</div>
                        <div className="track-sub" title={h.artist}>{h.artist}</div>
                      </div>
                    </div>
                  </td>
                  <td><span className="track-cell-ellipsis track-sub" title={h.played_at}>{relativeTime(h.played_at)}</span></td>
                  <td className="hide-mobile"><span className="track-cell-ellipsis track-sub">{formatDuration(h.duration_played_ms)}</span></td>
                  <td className="hide-mobile"><span className="track-cell-ellipsis track-sub" title={h.device || undefined}>{h.device || '—'}</span></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <div className="empty-state">Прослушиваний пока не было.</div>
      )}
    </div>
  );
}
