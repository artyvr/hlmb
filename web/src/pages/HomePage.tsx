import { Link } from 'react-router-dom';
import { api } from '../api/client';
import type { Album, TopItem, Track } from '../api/types';
import { CardGrid } from '../components/CardGrid';
import { Icon } from '../components/Icon';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';
import { tracksCount, countPhrase } from '../utils/i18n';
import { shuffleItems } from '../utils/format';
import { useAsync } from '../utils/useAsync';
import { useEventRefresh } from '../ws/useEvents';

type HomeData = {
  recent: Track[];
  historyTracks: Track[];
  top: TopItem[];
  albums: Album[];
  artists: TopItem[];
};

async function loadHome(): Promise<HomeData> {
  const [recent, history, top, albums, artists] = await Promise.all([
    api.listTracks({ sort: 'added', limit: 10 }),
    api.history(20),
    api.topTracks('30d', 10),
    api.listAlbums({ limit: 12 }),
    api.topArtists('30d', 8),
  ]);
  const byId = new Map<string, Track>();
  for (const t of recent.items) byId.set(t.id, t);
  const wanted = [...new Set(history.items.map((h) => h.track_id).filter((id): id is string => Boolean(id)))].slice(0, 10);
  const missing = wanted.filter((id) => !byId.has(id)).slice(0, 8);
  const fetched = await Promise.all(missing.map((id) => api.getTrack(id).catch(() => null)));
  for (const t of fetched) if (t) byId.set(t.id, t);
  return {
    recent: recent.items,
    historyTracks: wanted.map((id) => byId.get(id)).filter((t): t is Track => Boolean(t)),
    top: top.items,
    albums: albums.items,
    artists: artists.items,
  };
}

export function HomePage() {
  const { data, loading, error, reload } = useAsync(loadHome, []);
  useEventRefresh(
    (e) => e.type === 'library.scan.completed' || e.type === 'library.scan.finished' || e.type.startsWith('library.track.'),
    reload,
    800,
  );
  const player = usePlayer();

  const playShuffled = async () => {
    try {
      const res = await api.listTracks({ limit: 200 });
      if (!res.items.length) return;
      player.playTracks(shuffleItems(res.items), 0);
    } catch {
      // ignore
    }
  };

  return (
    <div className="content">
      <div className="section-header">
        <h1>Главная</h1>
        <div className="spacer" />
        {data?.recent.length ? (
          <button className="btn primary" onClick={() => player.playTracks(data.recent, 0)}>
            <Icon name="play" size={16} /> Включить недавние
          </button>
        ) : null}
        <button className="btn" onClick={() => void playShuffled()}>
          <Icon name="shuffle" size={16} /> Перемешать всё
        </button>
      </div>

      {error && <div className="error-banner" role="alert">{error} <button className="btn small ghost" onClick={reload}>Повторить</button></div>}
      {loading && <div className="center-state">Загрузка медиатеки…</div>}

      {data && (
        <>
          {data.historyTracks.length > 0 && (
            <section className="section">
              <div className="section-header">
                <h2>Продолжить прослушивание</h2>
                <div className="spacer" />
                <Link to="/history" className="track-sub">История →</Link>
              </div>
              <CardGrid
                items={data.historyTracks.map((t) => ({
                  id: t.id, title: t.title, subtitle: t.artist, cover_path: t.cover_path,
                }))}
                to={(item) => {
                  const t = data.historyTracks.find((x) => x.id === item.id);
                  return t?.album_id ? `/albums/${t.album_id}` : '/library';
                }}
                onPlay={(item) => {
                  const t = data.historyTracks.find((x) => x.id === item.id);
                  if (t) player.playTrack(t);
                }}
              />
            </section>
          )}

          {data.recent.length > 0 && (
            <section className="section">
              <div className="section-header">
                <h2>Недавно добавленные</h2>
                <div className="spacer" />
                <Link to="/library" className="track-sub">Вся медиатека →</Link>
              </div>
              <TrackList tracks={data.recent} showAlbum />
            </section>
          )}

          {data.top.length > 0 && (
            <section className="section">
              <div className="section-header"><h2>Часто слушаемое · за 30 дней</h2></div>
              <TrackList
                tracks={data.top.map((item) => ({
                  id: item.id, title: item.title ?? '', artist: item.artist ?? '', album: '', album_artist: '',
                  genre: '', duration_ms: 0, codec: '', format: '', added_at: '',
                }))}
                showAlbum={false}
                showHeader={false}
              />
            </section>
          )}

          {data.albums.length > 0 && (
            <section className="section">
              <div className="section-header">
                <h2>Альбомы</h2>
                <div className="spacer" />
                <Link to="/library?tab=albums" className="track-sub">Все альбомы →</Link>
              </div>
              <CardGrid
                items={data.albums.map((a) => ({
                  id: a.id, title: a.title, subtitle: a.album_artist, cover_path: a.cover_path,
                  meta: `${tracksCount(a.track_count)}${a.year ? ` · ${a.year}` : ''}`,
                }))}
                to={(item) => `/albums/${item.id}`}
                onPlay={(item) => void api.getAlbum(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)}
              />
            </section>
          )}

          {data.artists.length > 0 && (
            <section className="section">
              <div className="section-header"><h2>Популярные исполнители</h2></div>
              <CardGrid
                items={data.artists.map((a) => ({
                  id: a.id, title: a.name ?? a.title ?? '', subtitle: countPhrase(a.plays, 'прослушивание', 'прослушивания', 'прослушиваний'),
                  round: true,
                }))}
                to={(item) => `/artists/${item.id}`}
                onPlay={(item) => void api.getArtist(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)}
              />
            </section>
          )}

          {!data.recent.length && !data.albums.length && (
            <div className="empty-state">
              Медиатека пока пуста. Попросите администратора добавить папку с музыкой и запустить сканирование в панели управления.
            </div>
          )}
        </>
      )}
    </div>
  );
}
