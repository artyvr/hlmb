import { useParams } from 'react-router-dom';
import { api } from '../api/client';
import { Cover } from '../components/Cover';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';
import { shuffleItems } from '../utils/format';
import { useAsync } from '../utils/useAsync';

export function AlbumDetailPage() {
  const { id = '' } = useParams();
  const { data, loading, error } = useAsync(() => api.getAlbum(id), [id]);
  const player = usePlayer();
  if (loading) return <div className="center-state">Loading…</div>;
  if (error || !data) return <div className="content"><div className="error-banner">{error ?? 'Album not found'}</div></div>;
  const { album, tracks } = data;
  const favorited = player.isFavorite('album', album.id);

  return (
    <div className="content">
      <div className="detail-header">
        <Cover path={album.cover_path} alt={album.title} className="detail-cover" />
        <div>
          <div className="eyebrow">Album</div>
          <h1>{album.title}</h1>
          <div className="track-sub">
            {album.album_artist}{album.year ? ` · ${album.year}` : ''}{album.genre ? ` · ${album.genre}` : ''} · {album.track_count} tracks
          </div>
          <div className="row" style={{ marginTop: 16 }}>
            <button className="btn primary" disabled={!tracks.length} onClick={() => player.playTracks(tracks, 0)}>▶ Play</button>
            <button className="btn" disabled={!tracks.length} onClick={() =>
              player.playTracks(shuffleItems(tracks), 0)}>⤨ Shuffle</button>
            <button className={`btn ${favorited ? 'primary' : ''}`}
              aria-pressed={favorited} onClick={() => void player.toggleFavorite('album', album.id)}>{favorited ? '♥ Favorited' : '♡ Favorite'}</button>
            <button className="btn" onClick={() => player.addToQueue(tracks)}>＋ Queue</button>
          </div>
        </div>
      </div>
      <TrackList tracks={tracks} showAlbum={false} />
    </div>
  );
}
