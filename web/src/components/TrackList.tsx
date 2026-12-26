import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { Playlist, Track } from '../api/types';
import { usePlayer } from '../player/PlayerContext';
import { formatDuration } from '../utils/format';
import { Cover } from './Cover';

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
  const [menuFor, setMenuFor] = useState<string | null>(null);
  const [playlists, setPlaylists] = useState<Playlist[]>([]);
  const [notice, setNotice] = useState<string | null>(null);

  useEffect(() => {
    if (!menuFor) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setMenuFor(null);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [menuFor]);

  const openMenu = async (trackId: string) => {
    if (menuFor === trackId) {
      setMenuFor(null);
      return;
    }
    setMenuFor(trackId);
    setNotice(null);
    try {
      const res = await api.listPlaylists();
      setPlaylists(res.items ?? []);
    } catch {
      setNotice('Could not load playlists');
    }
  };

  const addToPlaylist = async (playlistId: string, trackId: string) => {
    try {
      await api.addPlaylistTrack(playlistId, trackId);
      setNotice('Added to playlist');
      setMenuFor(null);
    } catch (err) {
      setNotice(err instanceof Error ? err.message : 'Failed to add track');
    }
  };

  return (
    <div>
      {notice && <div className="success-banner" role="status">{notice}</div>}
      {!tracks.length ? (
        <div className="empty-state">No tracks yet.</div>
      ) : (
        <div className="table-scroll">
          <table className="track-list">
            {showHeader && (
              <thead>
                <tr>
                  <th className="track-num">#</th>
                  <th>Title</th>
                  {showAlbum && <th className="hide-mobile">Album</th>}
                  <th className="hide-mobile">Genre</th>
                  <th className="dur">Time</th>
                  <th style={{ width: 150 }}><span className="sr-only">Actions</span></th>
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
                        className="text-btn"
                        aria-label={`Play ${t.title}`}
                        onClick={() => player.playTracks(tracks, i)}
                      >
                        {active && player.playing ? '❚❚' : '▶'}
                      </button>
                    </td>
                    <td>
                      <div className="track-main">
                        <Cover path={t.cover_path} alt={t.album} className="track-thumb" />
                        <div style={{ minWidth: 0 }}>
                          <div className="track-title" title={t.title}>{t.title}</div>
                          <div className="track-sub">{t.artist}</div>
                        </div>
                      </div>
                    </td>
                    {showAlbum && <td className="hide-mobile track-sub">{t.album}</td>}
                    <td className="hide-mobile track-sub">{t.genre || '—'}</td>
                    <td className="dur">{formatDuration(t.duration_ms)}</td>
                    <td>
                      <div className="track-actions">
                        <button
                          className={`text-btn ${favorited ? 'active' : ''}`}
                          aria-label={favorited ? `Remove ${t.title} from favorites` : `Favorite ${t.title}`}
                          title="Favorite"
                          aria-pressed={favorited}
                          onClick={() => void player.toggleFavorite('track', t.id)}
                        >
                          {favorited ? '♥' : '♡'}
                        </button>
                        <button className="text-btn hide-mobile" title="Add to queue" aria-label={`Queue ${t.title}`}
                          onClick={() => player.addToQueue([t])}>＋</button>
                        <button className="text-btn hide-mobile" title="Add to playlist" aria-label={`Add ${t.title} to playlist`}
                          aria-expanded={menuFor === t.id}
                          onClick={() => void openMenu(t.id)}>▤</button>
                        {onMove && (
                          <>
                            <button className="text-btn" title="Move up" aria-label={`Move ${t.title} up`}
                              disabled={i === 0} onClick={() => onMove(i, -1)}>↑</button>
                            <button className="text-btn" title="Move down" aria-label={`Move ${t.title} down`}
                              disabled={i === tracks.length - 1} onClick={() => onMove(i, 1)}>↓</button>
                          </>
                        )}
                        {onRemoved && (
                          <button className="text-btn danger" title="Remove" aria-label={`Remove ${t.title}`}
                            onClick={() => onRemoved(t.id)}>✕</button>
                        )}
                        {menuFor === t.id && (
                          <div className="modal" role="dialog" aria-modal="true" aria-label="Add to playlist"
                            style={{ position: 'absolute', marginTop: 34, padding: 12, width: 220, zIndex: 50 }}>
                            <div className="label">Add to playlist</div>
                            {playlists.length === 0 ? <div className="track-sub">No playlists yet</div> : (
                              playlists.map((p) => (
                                <button key={p.id} className="btn ghost small" style={{ width: '100%', justifyContent: 'flex-start' }}
                                  onClick={() => void addToPlaylist(p.id, t.id)}>{p.name}</button>
                              ))
                            )}
                            <button className="btn ghost small" onClick={() => setMenuFor(null)}>Close</button>
                          </div>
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
    </div>
  );
}
