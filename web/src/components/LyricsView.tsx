import { useEffect, useRef, useState } from 'react';
import { usePlayer } from '../player/PlayerContext';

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

  // Reset editor/session notice only when switching tracks — NOT when saving lyrics
  // updates lyrics.lyrics.content (which would immediately wipe the success banner).
  useEffect(() => {
    setEditing(false);
    setStatus(null);
    setSaveError(null);
  }, [currentTrack?.id]);

  // Keep draft aligned with saved/remote lyrics only while user is not editing.
  useEffect(() => {
    if (!editing) setDraft(lyrics?.lyrics?.content ?? '');
  }, [lyrics?.lyrics?.content, editing]);

  if (!currentTrack) return <div className="empty-state">Play a track to see lyrics.</div>;

  const submit = async () => {
    setStatus(null);
    setSaveError(null);
    try {
      await saveLyrics(currentTrack.id, draft, 'lrc');
      setEditing(false);
      setStatus('Lyrics saved');
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : 'Could not save lyrics');
    }
  };

  return (
    <div className="lyrics-box">
      <div className="row">
        <span className="pill">{lyrics?.lyrics?.format ?? 'no lyrics'}</span>
        <span className="pill">{lyrics?.lyrics?.source ?? ''}</span>
        <div style={{ flex: 1 }} />
        <button className="btn ghost small" aria-label="Decrease lyrics font size" onClick={() => setLyricsFontSize(lyricsFontSize - 2)}>A−</button>
        <span className="track-sub">{lyricsFontSize}px</span>
        <button className="btn ghost small" aria-label="Increase lyrics font size" onClick={() => setLyricsFontSize(lyricsFontSize + 2)}>A+</button>
        <button className="btn ghost small" onClick={() => setEditing((v) => !v)}>{editing ? 'Cancel' : 'Edit'}</button>
      </div>
      {status && <div className="success-banner" role="status">{status}</div>}
      {saveError && <div className="error-banner" role="alert">{saveError}</div>}
      {editing ? (
        <div className="field" style={{ flex: 1, display: 'flex', flexDirection: 'column' }}>
          <label className="label" htmlFor="lyrics-editor">LRC lyrics (e.g. [00:12.50]Line)</label>
          <textarea id="lyrics-editor" className="textarea" style={{ flex: 1, minHeight: 220 }}
            value={draft} onChange={(e) => setDraft(e.target.value)} />
          <div className="row" style={{ marginTop: 10 }}>
            <button className="btn primary small" onClick={() => void submit()}>Save lyrics</button>
          </div>
        </div>
      ) : lines.length ? (
        <div className="lyrics-lines" aria-label="Synchronized lyrics">
          {lines.map((line, i) => (
            <button type="button" key={`${line.time_ms}-${i}`} ref={i === active ? activeRef : undefined}
              className={`lyric-line ${i === active ? 'active' : ''}`}
              style={{ fontSize: lyricsFontSize }}
              aria-current={i === active ? 'true' : undefined}
              aria-label={`Seek to ${line.text || 'line'} (${Math.floor(line.time_ms / 1000)}s)`}
              onClick={() => seek(line.time_ms / 1000)}>
              {line.text || '♪'}
            </button>
          ))}
        </div>
      ) : lyrics?.lyrics?.content ? (
        <pre style={{ whiteSpace: 'pre-wrap', fontSize: lyricsFontSize, flex: 1, overflow: 'auto' }}>
          {lyrics.lyrics.content}
        </pre>
      ) : (
        <div className="empty-state">No lyrics for this track yet. Click Edit to add LRC lyrics.</div>
      )}
    </div>
  );
}
