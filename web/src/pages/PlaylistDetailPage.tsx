import { useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { api } from '../api/client';
import { Icon } from '../components/Icon';
import { TrackList } from '../components/TrackList';
import { useAuth } from '../auth/AuthContext';
import { usePlayer } from '../player/PlayerContext';
import { relativeTime, shuffleItems } from '../utils/format';
import { tracksCount } from '../utils/i18n';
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

  if (loading && !data) return <div className="center-state">Загрузка…</div>;
  if (error || !data) return <div className="content"><div className="error-banner">{error || 'Плейлист не найден'}</div></div>;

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
      setErrorMsg(err instanceof Error ? err.message : 'Операция не выполнена');
    } finally {
      setBusy(false);
    }
  };

  const move = (index: number, delta: number) => {
    const target = index + delta;
    if (target < 0 || target >= tracks.length) return;
    const ids = tracks.map((t) => t.id);
    [ids[index], ids[target]] = [ids[target], ids[index]];
    void run(() => api.reorderPlaylist(id, ids), 'Порядок треков сохранён');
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
    }, 'Плейлист M3U8 экспортирован');
  };

  return (
    <div className="content">
      <div className="detail-header">
        <div className="detail-cover" style={{ display: 'grid', placeItems: 'center', color: 'var(--accent)', background: 'color-mix(in srgb, var(--accent) 12%, var(--bg-elevated))' }}>
          <Icon name="listMusic" size={64} strokeWidth={1.5} />
        </div>
        <div className="detail-info">
          <div className="eyebrow">Плейлист · {playlist.is_public ? 'Публичный' : 'Приватный'}</div>
          <h1>{playlist.name}</h1>
          {playlist.description && <p className="track-sub" style={{ margin: '0 0 8px' }}>{playlist.description}</p>}
          <div className="track-sub" style={{ whiteSpace: 'normal' }}>{tracksCount(tracks.length)} · обновлён {relativeTime(playlist.updated_at)}</div>

          <div className="row" style={{ marginTop: 18 }}>
            <button className="btn primary" disabled={!tracks.length} onClick={() => player.playTracks(tracks, 0)}>
              <Icon name="play" size={15} /> Слушать
            </button>
            <button className="btn" disabled={!tracks.length} onClick={() => player.playTracks(shuffleItems(tracks), 0)}>
              <Icon name="shuffle" size={15} /> Перемешать
            </button>
            <button className="btn" onClick={() => player.addToQueue(tracks)}>
              <Icon name="plus" size={15} /> В очередь
            </button>
            {owner && (
              <>
                <button className="btn" onClick={() => { setName(playlist.name); setDescription(playlist.description); setEditing((v) => !v); }}>
                  <Icon name="edit" size={15} /> Изменить
                </button>
                <button className="btn" disabled={busy} onClick={() => void run(
                  () => api.sharePlaylist(id, !playlist.share_token).then(() => undefined),
                  playlist.share_token ? 'Доступ по ссылке закрыт' : 'Доступ по ссылке открыт',
                )}>{playlist.share_token ? 'Закрыть доступ' : 'Поделиться'}</button>

                {playlist.share_token && (
                  <button className="btn" onClick={() => {
                    void navigator.clipboard?.writeText(`${window.location.origin}/playlists/${id}?share=${playlist.share_token}`).catch(() => undefined);
                    setNotice('Ссылка скопирована');
                  }}>
                    <Icon name="copy" size={14} /> Копировать ссылку
                  </button>
                )}

                <button className="btn" onClick={() => setImporting((v) => !v)}>
                  <Icon name="upload" size={14} /> Импорт M3U
                </button>
                <button className="btn" onClick={downloadExport}>
                  <Icon name="download" size={14} /> Экспорт M3U8
                </button>

                <button className="btn danger" disabled={busy} onClick={() => {
                  if (window.confirm(`Удалить плейлист «${playlist.name}»?`)) {
                    void api.deletePlaylist(id).then(() => navigate('/playlists', { replace: true })).catch((err) => {
                      setErrorMsg(err instanceof Error ? err.message : 'Не удалось удалить плейлист');
                    });
                  }
                }}>
                  <Icon name="trash" size={14} /> Удалить
                </button>
              </>
            )}
          </div>
        </div>
      </div>

      {notice && <div className="success-banner" role="status">{notice}</div>}
      {errorMsg && <div className="error-banner" role="alert">{errorMsg}</div>}

      {editing && owner && (
        <form className="card" style={{ marginBottom: 20, maxWidth: 540 }} onSubmit={(e) => {
          e.preventDefault();
          void run(() => api.updatePlaylist(id, { name: name.trim(), description }).then(() => undefined), 'Плейлист обновлён').then(() => setEditing(false));
        }}>
          <div className="field">
            <label className="label" htmlFor="pl-name">Название</label>
            <input id="pl-name" className="input" required maxLength={200} value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="field">
            <label className="label" htmlFor="pl-desc">Описание</label>
            <input id="pl-desc" className="input" maxLength={2000} value={description} onChange={(e) => setDescription(e.target.value)} />
          </div>
          <div className="row">
            <button className="btn primary" type="submit" disabled={busy}>Сохранить</button>
            <button className="btn" type="button" onClick={() => setEditing(false)}>Отмена</button>
          </div>
        </form>
      )}

      {importing && owner && (
        <form className="card" style={{ marginBottom: 20, maxWidth: 640 }} onSubmit={(e) => {
          e.preventDefault();
          void run(async () => {
            const r = await api.importPlaylist(id, m3u);
            setNotice(`Импортировано треков: ${r.added}`);
            setM3u('');
          });
          setImporting(false);
        }}>
          <div className="field">
            <label className="label" htmlFor="m3u-input">Содержимое M3U/M3U8</label>
            <textarea id="m3u-input" className="textarea mono" rows={6} value={m3u} onChange={(e) => setM3u(e.target.value)}
              placeholder={'#EXTM3U\n/api/v1/tracks/<id>/stream'} />
          </div>
          <div className="row">
            <button className="btn primary" type="submit" disabled={busy || !m3u.trim()}>Импортировать</button>
            <label className="btn" style={{ cursor: 'pointer' }}>
              Выбрать .m3u файл
              <input type="file" accept=".m3u,.m3u8,audio/x-mpegurl,text/plain" style={{ display: 'none' }} aria-label="Файл M3U"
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
        <p className="track-sub">Порядок треков меняется стрелками в строке трека и сохраняется сразу.</p>
      )}

      <TrackList
        tracks={tracks}
        showAlbum
        onRemoved={owner ? (trackId) => void run(() => api.removePlaylistTrack(id, trackId), 'Трек удалён из плейлиста') : undefined}
        onMove={owner ? move : undefined}
      />
    </div>
  );
}
