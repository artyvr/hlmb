import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { Playlist, Track } from '../api/types';
import { usePlayer } from '../player/PlayerContext';
import { formatDuration } from '../utils/format';
import { tracksCount } from '../utils/i18n';
import { Cover } from './Cover';
import { Icon } from './Icon';

export function TrackList({
  tracks,
  showAlbum = true,
  showHeader = true,
  onRemoved,
  onMove,
}: {
  tracks: Track[];
  showAlbum?: boolean;
  showHeader?: boolean;
  onRemoved?: (trackId: string) => void;
  onMove?: (index: number, delta: number) => void;
}) {
  const player = usePlayer();
  const [playlistFor, setPlaylistFor] = useState<Track | null>(null);
  const [playlists, setPlaylists] = useState<Playlist[]>([]);
  const [loadingLists, setLoadingLists] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [noticeKind, setNoticeKind] = useState<'ok' | 'err'>('ok');

  useEffect(() => {
    if (!playlistFor) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setPlaylistFor(null);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [playlistFor]);

  const openPlaylistDialog = async (t: Track) => {
    setPlaylistFor(t);
    setNotice(null);
    setLoadingLists(true);
    try {
      const res = await api.listPlaylists();
      setPlaylists(res.items ?? []);
    } catch (err) {
      setPlaylists([]);
      setNoticeKind('err');
      setNotice(err instanceof Error ? err.message : 'Не удалось загрузить плейлисты');
    } finally {
      setLoadingLists(false);
    }
  };

  const addToPlaylist = async (playlistId: string, trackId: string) => {
    try {
      await api.addPlaylistTrack(playlistId, trackId);
      setNoticeKind('ok');
      setNotice('Добавлено в плейлист');
      setPlaylistFor(null);
    } catch (err) {
      setNoticeKind('err');
      setNotice(err instanceof Error ? err.message : 'Не удалось добавить трек');
    }
  };

  const tableClass = [
    'track-list',
    onMove ? 'cols-move' : '',
    onRemoved && !onMove ? 'cols-remove-only' : '',
    onMove && onRemoved ? 'cols-remove' : '',
  ].filter(Boolean).join(' ');

  return (
    <div style={{ minWidth: 0, maxWidth: '100%' }}>
      {notice && (
        <div className={noticeKind === 'ok' ? 'success-banner' : 'error-banner'} role={noticeKind === 'ok' ? 'status' : 'alert'}>
          {notice}
        </div>
      )}
      {!tracks.length ? (
        <div className="empty-state">Треков пока нет.</div>
      ) : (
        <div className="table-scroll">
          <table className={tableClass}>
            <colgroup>
              <col style={{ width: 46 }} />
              <col />
              {showAlbum && <col className="hide-mobile" style={{ width: '22%' }} />}
              <col className="hide-mobile" style={{ width: 105 }} />
              <col style={{ width: 64 }} />
              <col className="track-actions-col" />
            </colgroup>
            {showHeader && (
              <thead>
                <tr>
                  <th className="track-num">#</th>
                  <th>Название</th>
                  {showAlbum && <th className="hide-mobile">Альбом</th>}
                  <th className="hide-mobile">Жанр</th>
                  <th className="dur">Время</th>
                  <th style={{ textAlign: 'right' }}><span className="sr-only">Действия</span></th>
                </tr>
              </thead>
            )}
            <tbody>
              {tracks.map((t, i) => {
                const active = player.currentTrack?.id === t.id;
                const favorited = player.isFavorite('track', t.id);
                return (
                  <tr key={t.id} className={active ? 'active' : undefined}>
                    <td className="track-num">
                      <button
                        className={`text-btn ${active && player.playing ? 'active' : ''}`}
                        aria-label={`Слушать ${t.title}`}
                        title={`Включить: ${t.title}`}
                        onClick={() => player.playTracks(tracks, i)}
                      >
                        <Icon name={active && player.playing ? 'pause' : 'play'} size={16} />
                      </button>
                    </td>
                    <td>
                      <div className="track-main">
                        <Cover path={t.cover_path} alt={t.album || t.title} className="track-thumb" size="s" />
                        <div className="track-main-text">
                          <div className="track-title" title={t.title}>{t.title}</div>
                          <div className="track-sub" title={t.artist}>{t.artist}</div>
                        </div>
                      </div>
                    </td>
                    {showAlbum && (
                      <td className="hide-mobile">
                        <span className="track-cell-ellipsis track-sub" title={t.album || undefined}>{t.album || '—'}</span>
                      </td>
                    )}
                    <td className="hide-mobile">
                      <span className="track-cell-ellipsis track-sub" title={t.genre || undefined}>{t.genre || '—'}</span>
                    </td>
                    <td className="dur">{t.duration_ms > 0 ? formatDuration(t.duration_ms) : '—'}</td>
                    <td>
                      <div className="track-actions">
                        <button
                          className={`text-btn ${favorited ? 'active' : ''}`}
                          aria-label={favorited ? `Убрать из избранного: ${t.title}` : `В избранное: ${t.title}`}
                          title={favorited ? 'Убрать из избранного' : 'Добавить в избранное'}
                          aria-pressed={favorited}
                          onClick={() => void player.toggleFavorite('track', t.id)}
                        >
                          <Icon name={favorited ? 'heartFilled' : 'heart'} size={16} />
                        </button>
                        <button className="text-btn hide-mobile" title="Добавить в очередь" aria-label={`В очередь: ${t.title}`}
                          onClick={() => player.addToQueue([t])}>
                          <Icon name="plus" size={16} />
                        </button>
                        <button className="text-btn hide-mobile" title="Добавить в плейлист" aria-label={`В плейлист: ${t.title}`}
                          onClick={() => void openPlaylistDialog(t)}>
                          <Icon name="listMusic" size={16} />
                        </button>
                        {onMove && (
                          <>
                            <button className="text-btn" title="Переместить выше" aria-label={`Переместить выше: ${t.title}`}
                              disabled={i === 0} onClick={() => onMove(i, -1)}>
                              <Icon name="arrowUp" size={16} />
                            </button>
                            <button className="text-btn" title="Переместить ниже" aria-label={`Переместить ниже: ${t.title}`}
                              disabled={i === tracks.length - 1} onClick={() => onMove(i, 1)}>
                              <Icon name="arrowDown" size={16} />
                            </button>
                          </>
                        )}
                        {onRemoved && (
                          <button className="text-btn danger" title="Удалить из плейлиста" aria-label={`Удалить ${t.title}`}
                            onClick={() => onRemoved(t.id)}>
                            <Icon name="close" size={15} />
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      {playlistFor && (
        <div className="modal-backdrop" onClick={() => setPlaylistFor(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="Добавить в плейлист">
            <div className="section-header" style={{ marginBottom: 8 }}>
              <h2 style={{ fontSize: 18 }}>Добавить в плейлист</h2>
              <div className="spacer" />
              <button className="btn icon ghost" aria-label="Закрыть окно" title="Закрыть" onClick={() => setPlaylistFor(null)}>
                <Icon name="close" size={17} />
              </button>
            </div>
            <div className="track-sub" style={{ whiteSpace: 'normal', marginBottom: 12 }} title={playlistFor.title}>{playlistFor.title}</div>
            {loadingLists ? (
              <div className="center-state" style={{ minHeight: 80 }}>Загрузка плейлистов…</div>
            ) : playlists.length === 0 ? (
              <div className="empty-state" style={{ padding: 22 }}>Плейлистов пока нет. Создайте плейлист в разделе «Плейлисты».</div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 6, marginBottom: 14 }}>
                {playlists.map((p) => (
                  <button key={p.id} className="btn ghost" style={{ justifyContent: 'space-between', textAlign: 'left', minWidth: 0 }}
                    onClick={() => void addToPlaylist(p.id, playlistFor.id)}>
                    <span className="track-cell-ellipsis">{p.name}</span>
                    <span className="pill">{tracksCount(p.track_count)}</span>
                  </button>
                ))}
              </div>
            )}
            <div className="row" style={{ justifyContent: 'flex-end' }}>
              <button className="btn" onClick={() => setPlaylistFor(null)}>Закрыть</button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
