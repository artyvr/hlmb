import { useEffect, useRef, useState } from 'react';
import { usePlayer } from '../player/PlayerContext';
import { Icon } from './Icon';

export function LyricsView() {
  const { currentTrack, lyrics, lyricsFontSize, setLyricsFontSize, activeLyricLine, seek, saveLyrics } = usePlayer();
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState('');
  const [status, setStatus] = useState<string | null>(null);
  const [saveError, setSaveError] = useState<string | null>(null);
  const activeRef = useRef<HTMLButtonElement | null>(null);
  const lines = lyrics?.lines ?? [];
  const active = activeLyricLine(lines);

  useEffect(() => {
    activeRef.current?.scrollIntoView({ block: 'center', behavior: 'smooth' });
  }, [active]);

  // Reset editor state only when switching tracks (preserves "saved" banner right after save).
  useEffect(() => {
    setEditing(false);
    setStatus(null);
    setSaveError(null);
  }, [currentTrack?.id]);

  useEffect(() => {
    if (!editing) setDraft(lyrics?.lyrics?.content ?? '');
  }, [lyrics?.lyrics?.content, editing]);

  if (!currentTrack) return <div className="empty-state">Включите трек, чтобы увидеть текст песни.</div>;

  const submit = async () => {
    setStatus(null);
    setSaveError(null);
    try {
      await saveLyrics(currentTrack.id, draft, 'lrc');
      setEditing(false);
      setStatus('Текст песни сохранён');
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : 'Не удалось сохранить текст песни');
    }
  };

  return (
    <div className="lyrics-box">
      <div className="row">
        <span className="pill">{lyrics?.lyrics?.format ? String(lyrics.lyrics.format).toUpperCase() : 'нет текста'}</span>
        {lyrics?.lyrics?.source && <span className="pill">{({ manual: 'вручную', file: 'из файла', embedded: 'из тегов' } as Record<string, string>)[String(lyrics.lyrics.source)] || 'текст'}</span>}
        <div style={{ flex: 1 }} />
        <button className="btn ghost small" style={{ width: 34 }} aria-label="Уменьшить размер текста" title="Уменьшить шрифт" onClick={() => setLyricsFontSize(lyricsFontSize - 2)}>A−</button>
        <span className="track-sub" style={{ minWidth: 32, textAlign: 'center' }}>{lyricsFontSize}px</span>
        <button className="btn ghost small" style={{ width: 34 }} aria-label="Увеличить размер текста" title="Увеличить шрифт" onClick={() => setLyricsFontSize(lyricsFontSize + 2)}>A+</button>
        <button className={`btn small ${editing ? '' : 'ghost'}`} onClick={() => setEditing((v) => !v)}>
          <Icon name="edit" size={14} /> {editing ? 'Отмена' : 'Изменить'}
        </button>
      </div>

      {status && <div className="success-banner" role="status">{status}</div>}
      {saveError && <div className="error-banner" role="alert">{saveError}</div>}

      {editing ? (
        <div className="field" style={{ flex: 1, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
          <label className="label" htmlFor="lyrics-editor">Текст песни LRC (например, [00:12.50]Строка)</label>
          <textarea id="lyrics-editor" className="textarea mono" style={{ flex: 1, minHeight: 200, resize: 'vertical' }}
            value={draft} onChange={(e) => setDraft(e.target.value)} />
          <div className="row" style={{ marginTop: 10 }}>
            <button className="btn primary small" onClick={() => void submit()}>Сохранить текст</button>
          </div>
        </div>
      ) : lines.length ? (
        <div className="lyrics-lines" aria-label="Синхронизированный текст песни">
          {lines.map((line, i) => (
            <button type="button" key={`${line.time_ms}-${i}`} ref={i === active ? activeRef : undefined}
              className={`lyric-line ${i === active ? 'active' : ''}`}
              style={{ fontSize: lyricsFontSize }}
              aria-current={i === active ? 'true' : undefined}
              aria-label={`Перейти к строке ${line.text || 'без текста'} на ${Math.floor(line.time_ms / 1000)} с`}
              onClick={() => seek(line.time_ms / 1000)}>
              {line.text || '···'}
            </button>
          ))}
        </div>
      ) : lyrics?.lyrics?.content ? (
        <pre style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', fontFamily: 'inherit', fontSize: lyricsFontSize, flex: 1, overflow: 'auto', margin: 0 }}>
          {lyrics.lyrics.content}
        </pre>
      ) : (
        <div className="empty-state">Для этого трека текста пока нет. Нажмите «Изменить», чтобы добавить текст в формате LRC.</div>
      )}
    </div>
  );
}
