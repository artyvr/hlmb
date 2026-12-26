import { useState } from 'react';
import { api } from '../api/client';
import type { Favorite } from '../api/types';
import { useAuth } from '../auth/AuthContext';
import { CardGrid } from '../components/CardGrid';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';
import { useEventRefresh } from '../ws/useEvents';
import { useAsync } from '../utils/useAsync';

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
        <h1>Favorites</h1>
        <div className="spacer" />
        {tab === 'track' && tracks.length ? (
          <button className="btn primary" onClick={() => player.playTracks(tracks, 0)}>▶ Play all</button>
        ) : null}
      </div>
      <div className="tabs" role="tablist">
        {(['track', 'album', 'artist'] as const).map((t) => {
          const count = t === 'track' ? tracks.length : t === 'album' ? albums.length : artists.length;
          return (
            <button key={t} className={`tab ${tab === t ? 'active' : ''}`} role="tab" aria-selected={tab === t}
              onClick={() => setTab(t)}>
              {t[0].toUpperCase() + t.slice(1)}s{data ? ` (${count})` : ''}
            </button>
          );
        })}
      </div>
      {error && <div className="error-banner" role="alert">{error}</div>}
      {loading && !data ? <div className="center-state">Loading…</div> : data ? (
        tab === 'track' ? (
          tracks.length ? <TrackList tracks={tracks} /> : <div className="empty-state">No favorite tracks yet. Click ♡ on a track to add it here.</div>
        ) : tab === 'album' ? (
          albums.length ? (
            <CardGrid
              items={albums.map((a) => ({
                id: a.id, title: a.title, subtitle: a.album_artist, cover_path: a.cover_path,
                meta: `${a.track_count} tracks${a.year ? ` · ${a.year}` : ''}`,
              }))}
              to={(item) => `/albums/${item.id}`}
              onPlay={(item) => void api.getAlbum(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)}
              actions={(item) => (
                <button className="btn small ghost" aria-label={`Unfavorite album ${item.title}`}
                  onClick={() => void player.toggleFavorite('album', item.id)}>♥ Unfavorite</button>
              )}
            />
          ) : <div className="empty-state">No favorite albums yet.</div>
        ) : (
          artists.length ? (
            <CardGrid
              items={artists.map((a) => ({
                id: a.id, title: a.name, subtitle: `${a.album_count} albums · ${a.track_count} tracks`,
                cover_path: a.cover_path, round: true,
              }))}
              to={(item) => `/artists/${item.id}`}
              onPlay={(item) => void api.getArtist(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)}
              actions={(item) => (
                <button className="btn small ghost" aria-label={`Unfavorite artist ${item.title}`}
                  onClick={() => void player.toggleFavorite('artist', item.id)}>♥ Unfavorite</button>
              )}
            />
          ) : <div className="empty-state">No favorite artists yet.</div>
        )
      ) : null}
    </div>
  );
}
