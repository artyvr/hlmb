import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import { api } from '../api/client';
import type { Album, Artist, Track } from '../api/types';
import { CardGrid, type CardItem } from '../components/CardGrid';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';
import { shuffleItems } from '../utils/format';
import { useEventRefresh } from '../ws/useEvents';

type Tab = 'tracks' | 'albums' | 'artists' | 'genres';

export function LibraryPage() {
  const [params, setParams] = useSearchParams();
  const tab = (['tracks', 'albums', 'artists', 'genres'].includes(params.get('tab') ?? '')
    ? params.get('tab') : 'tracks') as Tab;
  const setTab = (t: Tab) => setParams(t === 'tracks' ? {} : { tab: t });

  const [query, setQuery] = useState('');
  const [debounced, setDebounced] = useState('');
  const [sort, setSort] = useState('added');
  const [order, setOrder] = useState<'asc' | 'desc'>('desc');
  const [genre, setGenre] = useState('');
  const [tracks, setTracks] = useState<Track[]>([]);
  const [albums, setAlbums] = useState<Album[]>([]);
  const [artists, setArtists] = useState<Artist[]>([]);
  const [genres, setGenres] = useState<string[]>([]);
  const [cursor, setCursor] = useState('');
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const seqRef = useRef(0);
  const player = usePlayer();

  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(query.trim().slice(0, 200)), 250);
    return () => window.clearTimeout(timer);
  }, [query]);

  const load = useCallback(async () => {
    const seq = ++seqRef.current;
    setLoading(true);
    setError(null);
    try {
      if (tab === 'genres') {
        const res = await api.genres();
        if (seq !== seqRef.current) return;
        setGenres(res.items ?? []);
        return;
      }
      if (tab === 'tracks') {
        const res = await api.listTracks({ q: debounced || undefined, sort, order, genre: genre || undefined, limit: 50 });
        if (seq !== seqRef.current) return;
        setTracks(res.items ?? []);
        setCursor(res.next_cursor ?? '');
      } else if (tab === 'albums') {
        const res = await api.listAlbums({ q: debounced || undefined, limit: 50 });
        if (seq !== seqRef.current) return;
        setAlbums(res.items ?? []);
        setCursor(res.next_cursor ?? '');
      } else {
        const res = await api.listArtists({ q: debounced || undefined, limit: 50 });
        if (seq !== seqRef.current) return;
        setArtists(res.items ?? []);
        setCursor(res.next_cursor ?? '');
      }
    } catch (err) {
      if (seq !== seqRef.current) return;
      if ((err as Error | undefined)?.name === 'AbortError') return;
      setError(err instanceof Error ? err.message : 'Failed to load library');
    } finally {
      if (seq === seqRef.current) setLoading(false);
    }
  }, [tab, debounced, sort, order, genre]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    void api.genres().then((res) => setGenres(res.items ?? [])).catch(() => undefined);
  }, []);

  useEventRefresh(
    (e) => e.type === 'library.scan.completed' || e.type === 'library.scan.finished' || e.type === 'library.root.updated',
    load,
    800,
  );

  const loadMore = async () => {
    if (!cursor || loadingMore) return;
    const seq = seqRef.current;
    setLoadingMore(true);
    try {
      if (tab === 'tracks') {
        const res = await api.listTracks({ q: debounced || undefined, sort, order, genre: genre || undefined, limit: 50, cursor });
        if (seq === seqRef.current) {
          setTracks((prev) => [...prev, ...(res.items ?? [])]);
          setCursor(res.next_cursor ?? '');
        }
      } else if (tab === 'albums') {
        const res = await api.listAlbums({ q: debounced || undefined, limit: 50, cursor });
        if (seq === seqRef.current) {
          setAlbums((prev) => [...prev, ...(res.items ?? [])]);
          setCursor(res.next_cursor ?? '');
        }
      } else {
        const res = await api.listArtists({ q: debounced || undefined, limit: 50, cursor });
        if (seq === seqRef.current) {
          setArtists((prev) => [...prev, ...(res.items ?? [])]);
          setCursor(res.next_cursor ?? '');
        }
      }
    } catch (err) {
      if (seq === seqRef.current) setError(err instanceof Error ? err.message : 'Failed to load more');
    } finally {
      if (seq === seqRef.current) setLoadingMore(false);
    }
  };

  const onSearch = (e: FormEvent) => e.preventDefault();

  const cards: CardItem[] = tab === 'albums'
    ? albums.map((a) => ({
        id: a.id, title: a.title, subtitle: a.album_artist, cover_path: a.cover_path,
        meta: `${a.track_count} tracks${a.year ? ` · ${a.year}` : ''}`,
      }))
    : artists.map((a) => ({
        id: a.id, title: a.name, subtitle: `${a.album_count} albums · ${a.track_count} tracks`,
        cover_path: a.cover_path, round: true,
      }));

  return (
    <div className="content">
      <div className="section-header">
        <h1>Library</h1>
        <div className="spacer" />
        {tab === 'tracks' && tracks.length > 0 && (
          <>
            <button className="btn primary" onClick={() => player.playTracks(tracks, 0)}>▶ Play all</button>
            <button className="btn" onClick={() => player.playTracks(shuffleItems(tracks), 0)}>⤨ Shuffle</button>
          </>
        )}
      </div>
      <div className="tabs" role="tablist">
        {(['tracks', 'albums', 'artists', 'genres'] as const).map((t) => (
          <button key={t} role="tab" aria-selected={tab === t}
            className={`tab ${tab === t ? 'active' : ''}`} onClick={() => setTab(t)}>
            {t[0].toUpperCase() + t.slice(1)}
          </button>
        ))}
      </div>
      {tab !== 'genres' && (
        <form className="row" onSubmit={onSearch} style={{ marginBottom: 18 }}>
          <input className="input" type="search" maxLength={200} placeholder={`Filter ${tab}…`} aria-label={`Filter ${tab}`}
            value={query} onChange={(e) => setQuery(e.target.value)} />
          {tab === 'tracks' && (
            <>
              <select className="select" style={{ width: 140 }} aria-label="Sort tracks" value={sort}
                onChange={(e) => {
                  const next = e.target.value;
                  setSort(next);
                  setOrder(next === 'title' ? 'asc' : 'desc');
                }}>
                <option value="added">Recently added</option>
                <option value="title">Title</option>
                <option value="year">Year</option>
              </select>
              <select className="select" style={{ width: 130 }} aria-label="Sort order" value={order}
                onChange={(e) => setOrder(e.target.value as 'asc' | 'desc')}>
                <option value="desc">Descending</option>
                <option value="asc">Ascending</option>
              </select>
              <select className="select" style={{ width: 160 }} aria-label="Filter genre" value={genre}
                onChange={(e) => setGenre(e.target.value)}>
                <option value="">All genres</option>
                {genres.map((g) => <option key={g} value={g}>{g}</option>)}
              </select>
            </>
          )}
        </form>
      )}
      {error && <div className="error-banner" role="alert">{error}</div>}
      {loading ? <div className="center-state">Loading…</div> : (
        <>
          {tab === 'tracks' && <TrackList tracks={tracks} />}
          {tab === 'genres' && (
            genres.length ? (
              <div className="row">
                {genres.map((g) => (
                  <button key={g} className="btn" onClick={() => { setGenre(g); setTab('tracks'); }}>{g}</button>
                ))}
              </div>
            ) : <div className="empty-state">No genres indexed yet.</div>
          )}
          {(tab === 'albums' || tab === 'artists') && (
            <CardGrid
              items={cards}
              to={(item) => tab === 'albums' ? `/albums/${item.id}` : `/artists/${item.id}`}
              onPlay={(item) => {
                const call = tab === 'albums' ? api.getAlbum(item.id) : api.getArtist(item.id);
                void call.then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined);
              }}
            />
          )}
          {cursor && (
            <div style={{ textAlign: 'center', marginTop: 22 }}>
              <button className="btn" disabled={loadingMore} onClick={() => void loadMore()}>
                {loadingMore ? 'Loading…' : 'Load more'}
              </button>
            </div>
          )}
          {!loading && tab === 'tracks' && !tracks.length && <div className="empty-state">No tracks found.</div>}
        </>
      )}
    </div>
  );
}
