import { useEffect, useRef, useState } from 'react';
import { usePlayer } from '../player/PlayerContext';
import { formatSeconds } from '../utils/format';
import { repeatLabel } from '../utils/i18n';
import { Cover } from './Cover';
import { EQPanel } from './EQPanel';
import { LyricsView } from './LyricsView';
import { QueuePanel } from './QueuePanel';
import { Icon } from './Icon';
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

  return (
    <div className="fullscreen" role="dialog" aria-modal="true" aria-label="Полноэкранный плеер">
      <div className="fs-header">
        <div className="tabs" role="tablist" aria-label="Вкладки полноэкранного плеера" style={{ margin: 0, border: 'none' }}>
          {(['now', 'lyrics', 'queue', 'eq'] as const).map((t) => (
            <button key={t} role="tab" aria-selected={localTab === t} className={`tab ${localTab === t ? 'active' : ''}`} onClick={() => setLocalTab(t)}>
              {{ now: 'Сейчас играет', lyrics: 'Текст', queue: 'Очередь', eq: 'Эквалайзер' }[t]}
            </button>
          ))}
        </div>
        <button className="btn icon ghost" aria-label="Закрыть полноэкранный плеер" title="Закрыть (Esc)" onClick={onClose}>
          <Icon name="close" size={19} />
        </button>
      </div>

      <div className="fs-body">
        <div style={{ minWidth: 0 }}>
          {track && (
            <>
              <Cover path={track.cover_path} alt={track.album || track.title} className="fs-cover" size="l" />
              <div className="fs-info">
                <div className="track-title" style={{ fontSize: 23 }} title={track.title}>{track.title}</div>
                <div className="track-sub" style={{ fontSize: 15, marginTop: 4 }} title={track.artist}>{track.artist}</div>
                <div className="track-sub" title={track.album}>{track.album}{track.year ? ` · ${track.year}` : ''}</div>
                {p.loadingStream && <div className="pill" style={{ marginTop: 8 }}>Загрузка потока…</div>}
              </div>

              <div className="bp-progress" style={{ marginBottom: 16 }}>
                <span>{formatSeconds(p.currentTime)}</span>
                <input type="range" min={0} max={Math.max(1, Math.floor(duration))} step={1}
                  value={Math.min(Math.floor(p.currentTime), Math.max(1, Math.floor(duration)))}
                  aria-label="Перемотка" onChange={(e) => p.seek(Number(e.target.value))} />
                <span>{formatSeconds(duration)}</span>
              </div>

              <div className="bp-buttons" style={{ gap: 16 }}>
                <button className={`text-btn ${p.shuffle ? 'active' : ''}`} aria-label="Перемешать" aria-pressed={p.shuffle} title="Перемешать" onClick={p.toggleShuffle}>
                  <Icon name="shuffle" size={19} />
                </button>
                <button className="btn icon ghost" aria-label="Предыдущий трек" title="Предыдущий" onClick={p.prev}>
                  <Icon name="skipBack" size={20} />
                </button>
                <button className="btn primary" style={{ width: 60, height: 60, borderRadius: '50%' }}
                  aria-label={p.playing ? 'Пауза' : 'Воспроизвести'} title={p.playing ? 'Пауза' : 'Воспроизвести'} onClick={p.togglePlay}>
                  <Icon name={p.playing ? 'pause' : 'play'} size={24} />
                </button>
                <button className="btn icon ghost" aria-label="Следующий трек" title="Следующий" onClick={() => p.next()}>
                  <Icon name="skipForward" size={20} />
                </button>
                <button className={`text-btn ${p.repeat !== 'off' ? 'active' : ''}`} aria-label={`Режим повтора: ${repeatLabel(p.repeat)}`} title={`Повтор: ${repeatLabel(p.repeat)}`} onClick={p.cycleRepeat}>
                  <Icon name={p.repeat === 'one' ? 'repeatOne' : 'repeat'} size={19} />
                </button>
              </div>

              <div className="row" style={{ justifyContent: 'center', marginTop: 18 }}>
                <button className={`btn small ${localTab === 'lyrics' ? 'primary' : ''}`} onClick={() => setLocalTab('lyrics')}>Текст</button>
                <button className={`btn small ${localTab === 'eq' ? 'primary' : ''}`} onClick={() => setLocalTab('eq')}>Эквалайзер</button>
                <button className={`btn small ${localTab === 'queue' ? 'primary' : ''}`} onClick={() => setLocalTab('queue')}>Очередь</button>
              </div>
            </>
          )}
        </div>

        <div className="fs-panel">
          {localTab === 'now' && (
            <div style={{ minWidth: 0 }}>
              <h3 style={{ marginBottom: 12 }}>Далее в очереди</h3>
              <QueuePanel />
            </div>
          )}
          {localTab === 'lyrics' && <LyricsView />}
          {localTab === 'queue' && <QueuePanel />}
          {localTab === 'eq' && <EQPanel />}
        </div>
      </div>

      <div className="track-sub" style={{ textAlign: 'right', marginTop: 10 }}>
        {localTab === 'now' ? 'Пробел — играть/пауза · ← / → — перемотка на 5 с · Esc — закрыть' : 'Esc — закрыть'}
      </div>
    </div>
  );
}
