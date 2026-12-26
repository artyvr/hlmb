import { usePlayer, type StreamQuality } from '../player/PlayerContext';
import { formatSeconds } from '../utils/format';
import { Cover } from './Cover';

export type FullscreenTab = 'now' | 'lyrics' | 'queue' | 'eq';

export function BottomPlayer({ onOpenFullscreen }: { onOpenFullscreen: (tab: FullscreenTab) => void }) {
  const p = usePlayer();
  const track = p.currentTrack;
  const favorited = track ? p.isFavorite('track', track.id) : false;
  const duration = p.duration || (track ? track.duration_ms / 1000 : 0);

  return (
    <footer className="bottom-player" aria-label="Player">
      {p.error && (
        <div className="error-banner" role="alert" style={{ position: 'fixed', bottom: 'var(--player-height)', left: 0, right: 0, borderRadius: 0, margin: 0, zIndex: 40 }}>
          <span>{p.error}</span>
          <button className="btn ghost small" onClick={p.clearError}>Dismiss</button>
        </div>
      )}
      <div className="bp-track">
        {track ? (
          <>
            <button type="button" className="bp-track-open" onClick={() => onOpenFullscreen('now')}
              aria-label={`Open fullscreen player: ${track.title}`} title="Open fullscreen player">
              <Cover path={track.cover_path} alt={track.album} className="bp-cover" />
              <div className="bp-track-meta" style={{ minWidth: 0, flex: 1, textAlign: 'left' }}>
                <div className="track-title" title={track.title}>{track.title}</div>
                <div className="track-sub">{track.artist}</div>
              </div>
            </button>
            <button className={`text-btn ${favorited ? 'active' : ''}`} aria-label="Toggle favorite"
              aria-pressed={favorited}
              onClick={() => void p.toggleFavorite('track', track.id)}>{favorited ? '♥' : '♡'}</button>
          </>
        ) : (
          <span className="track-sub">Nothing playing — pick a track to start</span>
        )}
      </div>

      <div className="bp-controls">
        <div className="bp-buttons">
          <button className={`text-btn ${p.shuffle ? 'active' : ''}`} title="Shuffle" aria-label="Shuffle" aria-pressed={p.shuffle} onClick={p.toggleShuffle}>⤨</button>
          <button className="btn icon ghost" aria-label="Previous track" onClick={p.prev} disabled={!track}>⏮</button>
          <button className="btn primary icon" aria-label={p.playing ? 'Pause' : 'Play'} onClick={p.togglePlay} disabled={!track}>
            {p.playing ? '❚❚' : '▶'}
          </button>
          <button className="btn icon ghost" aria-label="Next track" onClick={() => p.next()} disabled={!track}>⏭</button>
          <button className="text-btn" title={`Repeat: ${p.repeat}`} aria-label={`Repeat mode: ${p.repeat}`} onClick={p.cycleRepeat}>
            {p.repeat === 'one' ? '↻¹' : p.repeat === 'all' ? '↻' : '↻̸'}
          </button>
        </div>
        <div className="bp-progress">
          <span>{formatSeconds(p.currentTime)}</span>
          <input type="range" min={0} max={Math.max(1, Math.floor(duration))} step={1}
            value={Math.min(Math.floor(p.currentTime), Math.max(1, Math.floor(duration)))}
            aria-label="Seek" disabled={!track}
            onChange={(e) => p.seek(Number(e.target.value))} />
          <span>{formatSeconds(duration)}</span>
        </div>
      </div>

      <div className="bp-right">
        <select className="select small" style={{ width: 100, padding: '5px 6px', fontSize: 12 }}
          aria-label="Streaming quality" value={p.quality}
          onChange={(e) => p.setQuality(e.target.value as StreamQuality)}>
          <option value="original">Original</option>
          <option value="mp3">MP3 192k</option>
          <option value="aac">AAC 192k</option>
          <option value="opus">Opus 192k</option>
        </select>
        <button className={`text-btn ${p.eq.enabled ? 'active' : ''}`} title="Equalizer" aria-label="Equalizer"
          onClick={() => onOpenFullscreen('eq')}>≋</button>
        <button className="text-btn" title="Lyrics" aria-label="Lyrics" onClick={() => onOpenFullscreen('lyrics')}>≡</button>
        <button className="text-btn" title="Queue" aria-label="Queue" onClick={() => onOpenFullscreen('queue')}>☰</button>
        <button className="btn ghost small" aria-label="Toggle mute" aria-pressed={p.muted} onClick={p.toggleMute}>{p.muted ? '🔇' : '🔊'}</button>
        <input className="bp-volume" type="range" min={0} max={1} step={0.02} value={p.muted ? 0 : p.volume}
          aria-label="Volume" onChange={(e) => p.setVolume(Number(e.target.value))} />
        <button className="btn icon ghost" aria-label="Fullscreen player" onClick={() => onOpenFullscreen('now')}>⤢</button>
      </div>
    </footer>
  );
}
