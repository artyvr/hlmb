import { useEffect, useRef, useState } from 'react';
import { usePlayer } from '../player/PlayerContext';
import { formatSeconds } from '../utils/format';
import { Cover } from './Cover';
import { EQPanel } from './EQPanel';
import { LyricsView } from './LyricsView';
import { QueuePanel } from './QueuePanel';
import type { FullscreenTab } from './BottomPlayer';

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  const tag = target.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT';
}

export function FullscreenPlayer({
  tab,
  onClose,
}: {
  tab: FullscreenTab;
  onClose: () => void;
}) {
  const p = usePlayer();
  const [localTab, setLocalTab] = useState<FullscreenTab>(tab);
  const togglePlayRef = useRef(p.togglePlay);
  togglePlayRef.current = p.togglePlay;
  const seekRef = useRef(p.seek);
  seekRef.current = p.seek;
  const timeRef = useRef(p.currentTime);
  timeRef.current = p.currentTime;

  useEffect(() => setLocalTab(tab), [tab]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        onClose();
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const target = e.target;
      if (e.code === 'Space') {
        // Never hijack Space from form fields, buttons, links, or contenteditable.
        if (isEditableTarget(target)) return;
        if (target instanceof HTMLElement && (target.tagName === 'BUTTON' || target.tagName === 'A')) return;
        e.preventDefault();
        togglePlayRef.current();
        return;
      }
      if (isEditableTarget(target)) return;
      if (e.key === 'ArrowRight') {
        e.preventDefault();
        seekRef.current(timeRef.current + 5);
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault();
        seekRef.current(Math.max(0, timeRef.current - 5));
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  const track = p.currentTrack;
  const duration = p.duration || (track ? track.duration_ms / 1000 : 0);
  const active = localTab === 'now' || localTab === 'lyrics' ? 'now' : localTab;

  return (
    <div className="fullscreen" role="dialog" aria-modal="true" aria-label="Fullscreen player">
      <div className="fs-header">
        <div className="tabs" role="tablist" aria-label="Fullscreen player tabs" style={{ margin: 0, border: 'none' }}>
          {(['now', 'lyrics', 'queue', 'eq'] as const).map((t) => (
            <button key={t} role="tab" aria-selected={localTab === t} className={`tab ${localTab === t ? 'active' : ''}`} onClick={() => setLocalTab(t)}>
              {{ now: 'Now Playing', lyrics: 'Lyrics', queue: 'Queue', eq: 'Equalizer' }[t]}
            </button>
          ))}
        </div>
        <button className="btn icon ghost" aria-label="Close fullscreen player" onClick={onClose}>✕</button>
      </div>

      <div className="fs-body">
        <div style={{ minWidth: 0 }}>
          {track && (
            <>
              <Cover path={track.cover_path} alt={track.album} className="fs-cover" />
              <div className="fs-info">
                <div className="track-title" style={{ fontSize: 22 }}>{track.title}</div>
                <div className="track-sub" style={{ fontSize: 15 }}>{track.artist}</div>
                <div className="track-sub">{track.album}{track.year ? ` · ${track.year}` : ''}</div>
                {p.loadingStream && <div className="pill" style={{ marginTop: 8 }}>Loading stream…</div>}
              </div>
              <div className="bp-progress" style={{ marginBottom: 16 }}>
                <span>{formatSeconds(p.currentTime)}</span>
                <input type="range" min={0} max={Math.max(1, Math.floor(duration))} step={1}
                  value={Math.min(Math.floor(p.currentTime), Math.max(1, Math.floor(duration)))}
                  aria-label="Seek" onChange={(e) => p.seek(Number(e.target.value))} />
                <span>{formatSeconds(duration)}</span>
              </div>
              <div className="bp-buttons" style={{ justifyContent: 'center', gap: 16 }}>
                <button className={`text-btn ${p.shuffle ? 'active' : ''}`} aria-label="Shuffle" aria-pressed={p.shuffle} onClick={p.toggleShuffle}>⤨</button>
                <button className="btn icon ghost" aria-label="Previous" onClick={p.prev}>⏮</button>
                <button className="btn primary" style={{ width: 58, height: 58, borderRadius: '50%' }}
                  aria-label={p.playing ? 'Pause' : 'Play'} onClick={p.togglePlay}>
                  {p.playing ? '❚❚' : '▶'}
                </button>
                <button className="btn icon ghost" aria-label="Next" onClick={() => p.next()}>⏭</button>
                <button className={`text-btn ${p.repeat !== 'off' ? 'active' : ''}`} aria-label={`Repeat mode: ${p.repeat}`} onClick={p.cycleRepeat}>↻</button>
              </div>
              <div className="row" style={{ justifyContent: 'center', marginTop: 18 }}>
                <button className={`btn small ${localTab === 'lyrics' ? 'primary' : ''}`} onClick={() => setLocalTab('lyrics')}>Lyrics</button>
                <button className={`btn small ${localTab === 'eq' ? 'primary' : ''}`} onClick={() => setLocalTab('eq')}>Equalizer</button>
                <button className={`btn small ${localTab === 'queue' ? 'primary' : ''}`} onClick={() => setLocalTab('queue')}>Queue ({p.queue.length})</button>
              </div>
            </>
          )}
        </div>
        <div className="fs-panel">
          {localTab === 'now' && (
            <div>
              <h3>Up next</h3>
              <QueuePanel />
            </div>
          )}
          {localTab === 'lyrics' && <LyricsView />}
          {localTab === 'queue' && <QueuePanel />}
          {localTab === 'eq' && <EQPanel />}
        </div>
      </div>
      <div className="track-sub" style={{ textAlign: 'right' }}>
        {active === 'now' ? 'Space: play/pause · ←/→: seek 5s · Esc: close' : 'Esc: close'}
      </div>
    </div>
  );
}
