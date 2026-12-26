import { useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { api } from '../api/client';
import { TrackList } from '../components/TrackList';
import { useAuth } from '../auth/AuthContext';
import { usePlayer } from '../player/PlayerContext';
import { relativeTime, shuffleItems } from '../utils/format';
import { useAsync } from '../utils/useAsync';
import { useEventRefresh } from '../ws/useEvents';

export function PlaylistDetailPage() {
  const { id = '' } = useParams();
  const navigate = useNavigate();
  const { user } = useAuth();
  const player = usePlayer();
  const { data, loading, error, reload } = useAsync(() => api.getPlaylist(id), [id]);
  const [notice, setNotice] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [editing, setEditing] = useState(false);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [importing, setImporting] = useState(false);
  const [m3u, setM3u] = useState('');

  useEventRefresh((event) => event.type === 'playlist.updated', reload, 400);

  if (loading && !data) return <div className="center-state">Loading…</div>;
  if (error || !data) return <div className="content"><div className="error-banner">{error ?? 'Playlist not found'}</div></div>;

  const { playlist, tracks } = data;
  const owner = user?.id === playlist.owner_id;

  const run = async (fn: () => Promise<void>, message?: string) => {
    setBusy(true);
    setNotice(null);
    setErrorMsg(null);
    try {
      await fn();
      if (message) setNotice(message);
      reload();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Operation failed');
    } finally {
      setBusy(false);
    }
  };

  const move = (index: number, delta: number) => {
    const target = index + delta;
    if (target < 0 || target >= tracks.length) return;
    const ids = tracks.map((t) => t.id);
    [ids[index], ids[target]] = [ids[target], ids[index]];
    void run(() => api.reorderPlaylist(id, ids), 'Playlist order saved');
  };

  const downloadExport = () => {
    void run(async () => {
      const { filename, content } = await api.exportPlaylist(id, playlist.name);
      const blob = new Blob([content], { type: 'audio/x-mpegurl;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      window.setTimeout(() => URL.revokeObjectURL(url), 2000);
    }, 'M3U8 playlist exported');
  };

  return (
    <div className="content">
      <div className="detail-header">
        <div className="detail-cover" style={{ display: 'grid', placeItems: 'center', fontSize: 64, color: 'var(--accent)' }}>▤</div>
        <div style={{ minWidth: 0 }}>
          <div className="eyebrow">Playlist · {playlist.is_public ? 'Public' : 'Private'}</div>
          <h1>{playlist.name}</h1>
          {playlist.description && <p className="track-sub" style={{ margin: '0 0 6px' }}>{playlist.description}</p>}
          <div className="track-sub">{tracks.length} tracks · updated {relativeTime(playlist.updated_at)}</div>
          <div className="row" style={{ marginTop: 16 }}>
            <button className="btn primary" disabled={!tracks.length} onClick={() => player.playTracks(tracks, 0)}>▶ Play</button>
            <button className="btn" disabled={!tracks.length} onClick={() => player.playTracks(shuffleItems(tracks), 0)}>⤨ Shuffle</button>
            <button className="btn" onClick={() => player.addToQueue(tracks)}>＋ Queue</button>
            {owner && (
              <>
                <button className="btn" onClick={() => { setName(playlist.name); setDescription(playlist.description); setEditing((v) => !v); }}>Edit</button>
                <button className="btn" disabled={busy} onClick={() => void run(
                  () => api.sharePlaylist(id, !playlist.share_token).then(() => undefined),
                  playlist.share_token ? 'Share link disabled' : 'Share link enabled',
                )}>{playlist.share_token ? 'Disable share' : 'Share'}</button>
                {playlist.share_token && (
                  <button className="btn" onClick={() => {
                    void navigator.clipboard?.writeText(`${window.location.origin}/playlists/${id}?share=${playlist.share_token}`).catch(() => undefined);
                    setNotice('Share link copied');
                  }}>Copy link</button>
                )}
                <button className="btn" onClick={() => setImporting((v) => !v)}>Import M3U</button>
                <button className="btn" onClick={downloadExport}>Export M3U8</button>
                <button className="btn danger" disabled={busy} onClick={() => {
                  if (window.confirm(`Delete playlist "${playlist.name}"?`)) {
                    void api.deletePlaylist(id).then(() => navigate('/playlists', { replace: true })).catch((err) => {
                      setErrorMsg(err instanceof Error ? err.message : 'Could not delete playlist');
                    });
                  }
                }}>Delete</button>
              </>
            )}
          </div>
        </div>
      </div>
      {notice && <div className="success-banner" role="status">{notice}</div>}
      {errorMsg && <div className="error-banner" role="alert">{errorMsg}</div>}

      {editing && owner && (
        <form className="card" style={{ marginBottom: 20, maxWidth: 520 }} onSubmit={(e) => {
          e.preventDefault();
          void run(() => api.updatePlaylist(id, { name: name.trim(), description }).then(() => undefined), 'Playlist updated').then(() => setEditing(false));
        }}>
          <div className="field">
            <label className="label" htmlFor="pl-name">Name</label>
            <input id="pl-name" className="input" required maxLength={200} value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="field">
            <label className="label" htmlFor="pl-desc">Description</label>
            <input id="pl-desc" className="input" maxLength={2000} value={description} onChange={(e) => setDescription(e.target.value)} />
          </div>
          <button className="btn primary" type="submit" disabled={busy}>Save</button>
        </form>
      )}

      {importing && owner && (
        <form className="card" style={{ marginBottom: 20, maxWidth: 620 }} onSubmit={(e) => {
          e.preventDefault();
          void run(async () => {
            const r = await api.importPlaylist(id, m3u);
            setNotice(`Imported ${r.added} track${r.added === 1 ? '' : 's'}`);
            setM3u('');
          });
          setImporting(false);
        }}>
          <div className="field">
            <label className="label" htmlFor="m3u-input">M3U/M3U8 content</label>
            <textarea id="m3u-input" className="textarea" rows={6} value={m3u} onChange={(e) => setM3u(e.target.value)}
              placeholder={'#EXTM3U\n/api/v1/tracks/<track-id>/stream'} />
          </div>
          <div className="row">
            <button className="btn primary" type="submit" disabled={busy || !m3u.trim()}>Import</button>
            <label className="btn small" style={{ cursor: 'pointer' }}>
              Load .m3u file
              <input type="file" accept=".m3u,.m3u8,audio/x-mpegurl,text/plain" style={{ display: 'none' }} aria-label="M3U file"
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  if (!file) return;
                  void file.text().then((txt) => setM3u(txt.slice(0, 900_000)));
                }} />
            </label>
          </div>
        </form>
      )}

      {owner && tracks.length > 1 && (
        <p className="track-sub">Use the ↑ / ↓ buttons to reorder tracks; changes save immediately.</p>
      )}
      <TrackList
        tracks={tracks}
        showAlbum
        onRemoved={owner ? (trackId) => void run(() => api.removePlaylistTrack(id, trackId), 'Track removed from playlist') : undefined}
        onMove={owner ? move : undefined}
      />
    </div>
  );
}
