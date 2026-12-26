import { usePlayer } from '../player/PlayerContext';
import { formatDuration } from '../utils/format';
import { tracksCount } from '../utils/i18n';
import { Icon } from './Icon';

export function QueuePanel() {
  const { queue, currentIndex, playAtIndex, removeFromQueue, clearQueue } = usePlayer();
  if (!queue.length) return <div className="empty-state">Очередь пуста.</div>;
  return (
    <div style={{ minWidth: 0 }}>
      <div className="row" style={{ marginBottom: 12 }}>
        <span className="pill">{tracksCount(queue.length)}</span>
        <div style={{ flex: 1 }} />
        <button className="btn ghost small" onClick={clearQueue}>
          <Icon name="trash" size={14} /> Очистить очередь
        </button>
      </div>
      <div className="table-scroll">
        <table className="track-list">
          <colgroup>
            <col style={{ width: 44 }} />
            <col />
            <col style={{ width: 62 }} />
            <col style={{ width: 40 }} />
          </colgroup>
          <tbody>
            {queue.map((t, i) => (
              <tr key={`${t.id}-${i}`} className={i === currentIndex ? 'active' : undefined}>
                <td className="track-num">
                  <button className={`text-btn ${i === currentIndex ? 'active' : ''}`} aria-label={`Слушать ${t.title}`} onClick={() => playAtIndex(i)}>
                    {i === currentIndex ? <Icon name="play" size={15} /> : <span style={{ fontSize: 12 }}>{i + 1}</span>}
                  </button>
                </td>
                <td>
                  <div className="track-main">
                    <div className="track-main-text">
                      <div className="track-title" title={t.title}>{t.title}</div>
                      <div className="track-sub" title={t.artist}>{t.artist}</div>
                    </div>
                  </div>
                </td>
                <td className="dur">{formatDuration(t.duration_ms)}</td>
                <td>
                  <button className="text-btn danger" title="Убрать из очереди" aria-label={`Убрать из очереди: ${t.title}`} onClick={() => removeFromQueue(i)}>
                    <Icon name="close" size={15} />
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
