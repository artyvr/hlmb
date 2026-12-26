import { usePlayer } from '../player/PlayerContext';
import { formatDuration } from '../utils/format';

export function QueuePanel() {
  const { queue, currentIndex, playAtIndex, removeFromQueue, clearQueue } = usePlayer();
  if (!queue.length) return <div className="empty-state">Queue is empty.</div>;
  return (
    <div>
      <div className="row" style={{ marginBottom: 12 }}>
        <span className="pill">{queue.length} tracks</span>
        <div style={{ flex: 1 }} />
        <button className="btn ghost small" onClick={clearQueue}>Clear queue</button>
      </div>
      <div className="table-scroll">
        <table className="track-list">
          <tbody>
            {queue.map((t, i) => (
              <tr key={`${t.id}-${i}`} className={i === currentIndex ? 'active' : undefined}>
                <td className="track-num">
                  <button className="text-btn" aria-label={`Play ${t.title}`} onClick={() => playAtIndex(i)}>
                    {i === currentIndex ? '▶' : i + 1}
                  </button>
                </td>
                <td>
                  <div className="track-title">{t.title}</div>
                  <div className="track-sub">{t.artist}</div>
                </td>
                <td className="dur">{formatDuration(t.duration_ms)}</td>
                <td style={{ width: 40 }}>
                  <button className="text-btn danger" aria-label={`Remove ${t.title} from queue`} onClick={() => removeFromQueue(i)}>✕</button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
