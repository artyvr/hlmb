import { useParams } from 'react-router-dom';
import { api } from '../api/client';
import { CardGrid } from '../components/CardGrid';
import { Cover } from '../components/Cover';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';
import { shuffleItems } from '../utils/format';
import { useAsync } from '../utils/useAsync';

export function ArtistDetailPage() {
  const { id = '' } = useParams();
  const { data, loading, error } = useAsync(() => api.getArtist(id), [id]);
  const player = usePlayer();
  if (loading) return <div className="center-state">Loading…</div>;
  if (error || !data) return <div className="content"><div className="error-banner">{error ?? 'Artist not found'}</div></div>;
  const { artist, albums, tracks } = data;
  const favorited = player.isFavorite('artist', artist.id);

  return (
    <div className="content">
      <div className="detail-header">
        <Cover path={artist.cover_path} alt={artist.name} className="detail-cover round" />
        <div>
          <div className="eyebrow">Artist</div>
          <h1>{artist.name}</h1>
          <div className="track-sub">{artist.album_count} albums · {artist.track_count} tracks</div>
          <div className="row" style={{ marginTop: 16 }}>
            <button className="btn primary" disabled={!tracks.length} onClick={() => player.playTracks(tracks, 0)}>▶ Play</button>
            <button className="btn" disabled={!tracks.length} onClick={() =>
              player.playTracks(shuffleItems(tracks), 0)}>⤨ Shuffle</button>
            <button className={`btn ${favorited ? 'primary' : ''}`}
              aria-pressed={favorited} onClick={() => void player.toggleFavorite('artist', artist.id)}>{favorited ? '♥ Favorited' : '♡ Favorite'}</button>
          </div>
        </div>
      </div>
      {albums.length > 0 && (
        <section className="section">
          <h2>Albums</h2>
          <CardGrid
            items={albums.map((a) => ({
              id: a.id, title: a.title, subtitle: `${a.track_count} tracks${a.year ? ` · ${a.year}` : ''}`,
              cover_path: a.cover_path,
            }))}
            to={(item) => `/albums/${item.id}`}
            onPlay={(item) => void api.getAlbum(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)}
          />
        </section>
      )}
      <section className="section">
        <h2>All tracks</h2>
        <TrackList tracks={tracks} />
      </section>
    </div>
  );
}
