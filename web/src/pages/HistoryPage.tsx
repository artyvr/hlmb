import { api } from '../api/client';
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
        <h1>History</h1>
        <div className="spacer" />
        <button className="btn danger" disabled={!items.length} onClick={() => {
          if (window.confirm('Clear your play history?')) void api.clearHistory().then(reload);
        }}>Clear history</button>
      </div>
      {error && <div className="error-banner" role="alert">{error}</div>}
      {loading ? <div className="center-state">Loading…</div> : items.length ? (
        <div className="table-scroll">
        <table className="track-list">
          <thead>
            <tr><th style={{ width: 44 }} /><th>Track</th><th>Played</th><th className="hide-mobile">Listened</th><th className="hide-mobile">Device</th></tr>
          </thead>
          <tbody>
            {items.map((h) => (
              <tr key={h.id}>
                <td className="track-num">
                  <button className="text-btn" aria-label={`Play ${h.title}`} disabled={!h.track_id}
                    onClick={() => h.track_id && void api.getTrack(h.track_id).then(player.playTrack).catch(() => undefined)}>▶</button>
                </td>
                <td>
                  <div className="track-title">{h.title}</div>
                  <div className="track-sub">{h.artist}</div>
                </td>
                <td className="track-sub">{relativeTime(h.played_at)}</td>
                <td className="hide-mobile track-sub">{formatDuration(h.duration_played_ms)}</td>
                <td className="hide-mobile track-sub">{h.device || '—'}</td>
              </tr>
            ))}
          </tbody>
        </table>
        </div>
      ) : (
        <div className="empty-state">No plays recorded yet.</div>
      )}
    </div>
  );
}
