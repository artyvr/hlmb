import { usePlayer, type StreamQuality } from '../player/PlayerContext';
import { formatSeconds } from '../utils/format';
import { qualityLabel, repeatLabel } from '../utils/i18n';
import { Cover } from './Cover';
import { Icon } from './Icon';

export type FullscreenTab = 'now' | 'lyrics' | 'queue' | 'eq';

export function BottomPlayer({ onOpenFullscreen }: { onOpenFullscreen: (tab: FullscreenTab) => void }) {
  const p = usePlayer();
  const track = p.currentTrack;
  const favorited = track ? p.isFavorite('track', track.id) : false;
  const duration = p.duration || (track ? track.duration_ms / 1000 : 0);

  return (
    <footer className="bottom-player" aria-label="Плеер">
      {p.error && (
        <div className="error-banner" role="alert" style={{ position: 'fixed', bottom: 'var(--player-height)', left: 0, right: 0, borderRadius: 0, margin: 0, zIndex: 40 }}>
          <span>{p.error}</span>
          <button className="btn ghost small" onClick={p.clearError}>Скрыть</button>
        </div>
      )}

      <div className="bp-track">
        {track ? (
          <>
            <button type="button" className="bp-track-open" onClick={() => onOpenFullscreen('now')}
              aria-label={`Открыть полноэкранный плеер: ${track.title}`} title="Открыть полноэкранный плеер">
              <Cover path={track.cover_path} alt={track.album} className="bp-cover" size="s" />
              <div style={{ minWidth: 0, flex: 1, textAlign: 'left' }}>
                <div className="track-title" title={track.title}>{track.title}</div>
                <div className="track-sub" title={track.artist}>{track.artist}</div>
              </div>
            </button>
            <button className={`text-btn ${favorited ? 'active' : ''}`}
              aria-label={favorited ? 'Убрать из избранного' : 'Добавить в избранное'}
              title={favorited ? 'Убрать из избранного' : 'Добавить в избранное'}
              aria-pressed={favorited}
              onClick={() => void p.toggleFavorite('track', track.id)}>
              <Icon name={favorited ? 'heartFilled' : 'heart'} size={17} />
            </button>
          </>
        ) : (
          <span className="track-sub" style={{ paddingLeft: 4 }}>Выберите трек, чтобы начать прослушивание</span>
        )}
      </div>

      <div className="bp-controls">
        <div className="bp-buttons">
          <button className={`text-btn ${p.shuffle ? 'active' : ''}`} title="Перемешать" aria-label="Перемешать" aria-pressed={p.shuffle} onClick={p.toggleShuffle}>
            <Icon name="shuffle" size={17} />
          </button>
          <button className="btn icon ghost" aria-label="Предыдущий трек" title="Предыдущий трек" onClick={p.prev} disabled={!track}>
            <Icon name="skipBack" size={18} />
          </button>
          <button className="btn primary icon" style={{ borderRadius: '50%', width: 40, height: 40 }} aria-label={p.playing ? 'Пауза' : 'Воспроизвести'} title={p.playing ? 'Пауза' : 'Воспроизвести'} onClick={p.togglePlay} disabled={!track}>
            <Icon name={p.playing ? 'pause' : 'play'} size={19} />
          </button>
          <button className="btn icon ghost" aria-label="Следующий трек" title="Следующий трек" onClick={() => p.next()} disabled={!track}>
            <Icon name="skipForward" size={18} />
          </button>
          <button className={`text-btn ${p.repeat !== 'off' ? 'active' : ''}`} title={`Повтор: ${repeatLabel(p.repeat)}`} aria-label={`Режим повтора: ${repeatLabel(p.repeat)}`} onClick={p.cycleRepeat}>
            <Icon name={p.repeat === 'one' ? 'repeatOne' : 'repeat'} size={17} />
          </button>
        </div>

        <div className="bp-progress">
          <span>{formatSeconds(p.currentTime)}</span>
          <input type="range" min={0} max={Math.max(1, Math.floor(duration))} step={1}
            value={Math.min(Math.floor(p.currentTime), Math.max(1, Math.floor(duration)))}
            aria-label="Перемотка" disabled={!track}
            onChange={(e) => p.seek(Number(e.target.value))} />
          <span>{formatSeconds(duration)}</span>
        </div>
      </div>

      <div className="bp-right">
        <select className="select small" style={{ width: 108, padding: '5px 8px', fontSize: 12 }}
          aria-label="Качество потока" title="Качество потока" value={p.quality}
          onChange={(e) => p.setQuality(e.target.value as StreamQuality)}>
          {(['original', 'mp3', 'aac', 'opus'] as const).map((q) => (
            <option key={q} value={q}>{qualityLabel(q)}</option>
          ))}
        </select>
        <button className={`text-btn ${p.eq.enabled ? 'active' : ''}`} title="Эквалайзер" aria-label="Открыть эквалайзер"
          onClick={() => onOpenFullscreen('eq')}>
          <Icon name="waveform" size={18} />
        </button>
        <button className="text-btn" title="Текст песни" aria-label="Открыть текст песни" onClick={() => onOpenFullscreen('lyrics')}>
          <Icon name="fileText" size={17} />
        </button>
        <button className="text-btn" title="Очередь" aria-label="Открыть очередь" onClick={() => onOpenFullscreen('queue')}>
          <Icon name="queue" size={18} />
        </button>
        <button className="btn ghost small" style={{ padding: 5, width: 30, height: 30 }} aria-label="Переключить звук" title={p.muted ? 'Включить звук' : 'Выключить звук'} aria-pressed={p.muted} onClick={p.toggleMute}>
          <Icon name={p.muted ? 'volumeX' : p.volume < 0.4 ? 'volumeLow' : 'volume'} size={18} />
        </button>
        <input className="bp-volume" type="range" min={0} max={1} step={0.02} value={p.muted ? 0 : p.volume}
          aria-label="Громкость" title="Громкость" onChange={(e) => p.setVolume(Number(e.target.value))} />
        <button className="btn icon ghost" style={{ width: 32, height: 32 }} aria-label="На весь экран" title="На весь экран" onClick={() => onOpenFullscreen('now')}>
          <Icon name="maximize" size={16} />
        </button>
      </div>
    </footer>
  );
}
