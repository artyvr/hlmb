import { useParams } from 'react-router-dom';
import { api } from '../api/client';
import { CardGrid } from '../components/CardGrid';
import { Cover } from '../components/Cover';
import { Icon } from '../components/Icon';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';
import { shuffleItems } from '../utils/format';
import { albumsCount, tracksCount } from '../utils/i18n';
import { useAsync } from '../utils/useAsync';

export function ArtistDetailPage() {
  const { id = '' } = useParams();
  const { data, loading, error } = useAsync(() => api.getArtist(id), [id]);
  const player = usePlayer();
  if (loading) return <div className="center-state">Загрузка…</div>;
  if (error || !data) return <div className="content"><div className="error-banner">{error || 'Исполнитель не найден'}</div></div>;
  const { artist, albums, tracks } = data;
  const favorited = player.isFavorite('artist', artist.id);

  return (
    <div className="content">
      <div className="detail-header">
        <Cover path={artist.cover_path} alt={artist.name} className="detail-cover round" size="m" />
        <div className="detail-info">
          <div className="eyebrow">Исполнитель</div>
          <h1>{artist.name}</h1>
          <div className="track-sub">{albumsCount(artist.album_count)} · {tracksCount(artist.track_count)}</div>
          <div className="row" style={{ marginTop: 18 }}>
            <button className="btn primary" disabled={!tracks.length} onClick={() => player.playTracks(tracks, 0)}>
              <Icon name="play" size={16} /> Слушать
            </button>
            <button className="btn" disabled={!tracks.length} onClick={() => player.playTracks(shuffleItems(tracks), 0)}>
              <Icon name="shuffle" size={16} /> Перемешать
            </button>
            <button className={`btn ${favorited ? 'primary' : ''}`} aria-pressed={favorited}
              onClick={() => void player.toggleFavorite('artist', artist.id)}>
              <Icon name={favorited ? 'heartFilled' : 'heart'} size={16} /> {favorited ? 'В избранном' : 'В избранное'}
            </button>
          </div>
        </div>
      </div>

      {albums.length > 0 && (
        <section className="section">
          <h2>Альбомы</h2>
          <CardGrid
            items={albums.map((a) => ({
              id: a.id, title: a.title, subtitle: tracksCount(a.track_count), cover_path: a.cover_path,
            }))}
            to={(item) => `/albums/${item.id}`}
            onPlay={(item) => void api.getAlbum(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)}
          />
        </section>
      )}

      <section className="section">
        <h2>Все треки</h2>
        <TrackList tracks={tracks} />
      </section>
    </div>
  );
}
