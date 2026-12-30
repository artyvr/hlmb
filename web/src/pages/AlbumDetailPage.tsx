import { useParams } from 'react-router-dom';
import { api } from '../api/client';
import { Cover } from '../components/Cover';
import { Icon } from '../components/Icon';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';
import { shuffleItems } from '../utils/format';
import { tracksCount } from '../utils/i18n';
import { useAsync } from '../utils/useAsync';

export function AlbumDetailPage() {
  const { id = '' } = useParams();
  const { data, loading, error } = useAsync(() => api.getAlbum(id), [id]);
  const player = usePlayer();
  if (loading) return <div className="center-state">Загрузка…</div>;
  if (error || !data) return <div className="content"><div className="error-banner">{error || 'Альбом не найден'}</div></div>;
  const { album, tracks } = data;
  const favorited = player.isFavorite('album', album.id);

  return (
    <div className="content">
      <div className="detail-header">
        <Cover path={album.cover_path} alt={album.title} className="detail-cover" size="m" />
        <div className="detail-info">
          <div className="eyebrow">Альбом</div>
          <h1>{album.title}</h1>
          <div className="track-sub" style={{ whiteSpace: 'normal' }}>
            {album.album_artist}{album.year ? ` · ${album.year}` : ''}{album.genre ? ` · ${album.genre}` : ''} · {tracksCount(album.track_count)}
          </div>
          <div className="row" style={{ marginTop: 18 }}>
            <button className="btn primary" disabled={!tracks.length} onClick={() => player.playTracks(tracks, 0)}>
              <Icon name="play" size={16} /> Слушать
            </button>
            <button className="btn" disabled={!tracks.length} onClick={() => player.playTracks(shuffleItems(tracks), 0)}>
              <Icon name="shuffle" size={16} /> Перемешать
            </button>
            <button className={`btn ${favorited ? 'primary' : ''}`} aria-pressed={favorited}
              onClick={() => void player.toggleFavorite('album', album.id)}>
              <Icon name={favorited ? 'heartFilled' : 'heart'} size={16} /> {favorited ? 'В избранном' : 'В избранное'}
            </button>
            <button className="btn" onClick={() => player.addToQueue(tracks)}>
              <Icon name="plus" size={16} /> В очередь
            </button>
          </div>
        </div>
      </div>
      <TrackList tracks={tracks} showAlbum={false} />
    </div>
  );
}
