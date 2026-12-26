import { useState } from 'react';
import { api } from '../api/client';
import type { Favorite } from '../api/types';
import { useAuth } from '../auth/AuthContext';
import { CardGrid } from '../components/CardGrid';
import { Icon } from '../components/Icon';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';
import { tracksCount } from '../utils/i18n';
import { useAsync } from '../utils/useAsync';
import { useEventRefresh } from '../ws/useEvents';

type Tab = 'track' | 'album' | 'artist';

/** Bounded-concurrency mapper so hundreds of favorites don't fire 100+ parallel requests. */
async function resolve<T>(ids: string[], fetch: (id: string) => Promise<T>, limit = 6): Promise<T[]> {
  const queue = ids.slice(0, 300);
  const out: T[] = [];
  let cursor = 0;
  const worker = async () => {
    while (cursor < queue.length) {
      const id = queue[cursor++];
      try {
        out.push(await fetch(id));
      } catch {
        // Skip deleted/unavailable items.
      }
    }
  };
  const workers = Array.from({ length: Math.min(limit, queue.length) }, () => worker());
  await Promise.all(workers);
  return out;
}

async function loadFavorites() {
  const fav = await api.listFavorites();
  const items: Favorite[] = fav.items ?? [];
  const trackIds = items.filter((f) => f.item_type === 'track').map((f) => f.item_id);
  const albumIds = items.filter((f) => f.item_type === 'album').map((f) => f.item_id);
  const artistIds = items.filter((f) => f.item_type === 'artist').map((f) => f.item_id);
  const [tracks, albums, artists] = await Promise.all([
    resolve(trackIds, api.getTrack),
    resolve(albumIds, api.getAlbum).then((rows) => rows.map((r) => r.album)),
    resolve(artistIds, api.getArtist).then((rows) => rows.map((r) => r.artist)),
  ]);
  return { favorites: items, tracks, albums, artists };
}

const FAV_TABS: Array<{ key: Tab; label: string }> = [
  { key: 'track', label: 'Треки' },
  { key: 'album', label: 'Альбомы' },
  { key: 'artist', label: 'Исполнители' },
];

export function FavoritesPage() {
  const [tab, setTab] = useState<Tab>('track');
  const { user } = useAuth();
  const { data, loading, error, reload } = useAsync(loadFavorites, [user?.id]);
  const player = usePlayer();

  useEventRefresh((event) => event.type === 'favorites.updated', reload, 350);

  const tracks = data?.tracks ?? [];
  const albums = data?.albums ?? [];
  const artists = data?.artists ?? [];

  return (
    <div className="content">
      <div className="section-header">
        <h1>Избранное</h1>
        <div className="spacer" />
        {tab === 'track' && tracks.length ? (
          <button className="btn primary" onClick={() => player.playTracks(tracks, 0)}>
            <Icon name="play" size={16} /> Включить все
          </button>
        ) : null}
      </div>

      <div className="tabs" role="tablist" aria-label="Типы избранного">
        {FAV_TABS.map((t) => {
          const count = t.key === 'track' ? tracks.length : t.key === 'album' ? albums.length : artists.length;
          return (
            <button key={t.key} className={`tab ${tab === t.key ? 'active' : ''}`} role="tab" aria-selected={tab === t.key}
              onClick={() => setTab(t.key)}>
              {t.label}{data ? ` (${count})` : ''}
            </button>
          );
        })}
      </div>

      {error && <div className="error-banner" role="alert">{error}</div>}
      {loading && !data ? <div className="center-state">Загрузка…</div> : data ? (
        tab === 'track' ? (
          tracks.length ? <TrackList tracks={tracks} /> : <div className="empty-state">В избранном пока нет треков — нажмите на сердечко у трека, чтобы добавить его сюда.</div>
        ) : tab === 'album' ? (
          albums.length ? (
            <CardGrid
              items={albums.map((a) => ({
                id: a.id, title: a.title, subtitle: a.album_artist, cover_path: a.cover_path,
                meta: tracksCount(a.track_count),
              }))}
              to={(item) => `/albums/${item.id}`}
              onPlay={(item) => void api.getAlbum(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)}
              actions={(item) => (
                <button className="btn small ghost" aria-label={`Убрать альбом из избранного: ${item.title}`}
                  onClick={() => void player.toggleFavorite('album', item.id)}>
                  <Icon name="heartFilled" size={14} /> Убрать из избранного
                </button>
              )}
            />
          ) : <div className="empty-state">В избранном пока нет альбомов.</div>
        ) : (
          artists.length ? (
            <CardGrid
              items={artists.map((a) => ({
                id: a.id, title: a.name, subtitle: tracksCount(a.track_count),
                cover_path: a.cover_path, round: true,
              }))}
              to={(item) => `/artists/${item.id}`}
              onPlay={(item) => void api.getArtist(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)}
              actions={(item) => (
                <button className="btn small ghost" aria-label={`Убрать исполнителя из избранного: ${item.title}`}
                  onClick={() => void player.toggleFavorite('artist', item.id)}>
                  <Icon name="heartFilled" size={14} /> Убрать из избранного
                </button>
              )}
            />
          ) : <div className="empty-state">В избранном пока нет исполнителей.</div>
        )
      ) : null}
    </div>
  );
}
