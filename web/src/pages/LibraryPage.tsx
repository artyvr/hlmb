import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import { api } from '../api/client';
import type { Album, Artist, Track } from '../api/types';
import { CardGrid, type CardItem } from '../components/CardGrid';
import { Icon } from '../components/Icon';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';
import { shuffleItems } from '../utils/format';
import { tracksCount, albumsCount } from '../utils/i18n';
import { useEventRefresh } from '../ws/useEvents';

type Tab = 'tracks' | 'albums' | 'artists' | 'genres';

const TABS: Array<{ key: Tab; label: string; filter: string; placeholder: string }> = [
  { key: 'tracks', label: 'Треки', filter: 'Фильтр треков', placeholder: 'Фильтр по названию, исполнителю, альбому…' },
  { key: 'albums', label: 'Альбомы', filter: 'Фильтр альбомов', placeholder: 'Название альбома или исполнитель…' },
  { key: 'artists', label: 'Исполнители', filter: 'Фильтр исполнителей', placeholder: 'Имя исполнителя…' },
  { key: 'genres', label: 'Жанры', filter: 'Фильтр жанров', placeholder: '' },
];

export function LibraryPage() {
  const [params, setParams] = useSearchParams();
  const tab = (['tracks', 'albums', 'artists', 'genres'].includes(params.get('tab') ?? '')
    ? params.get('tab') : 'tracks') as Tab;
  const tabInfo = TABS.find((t) => t.key === tab)!;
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
      setError(err instanceof Error ? err.message : 'Не удалось загрузить медиатеку');
    } finally {
      if (seq === seqRef.current) setLoading(false);
    }
  }, [tab, debounced, sort, order, genre]);

  useEffect(() => { void load(); }, [load]);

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
        if (seq === seqRef.current) { setTracks((prev) => [...prev, ...(res.items ?? [])]); setCursor(res.next_cursor ?? ''); }
      } else if (tab === 'albums') {
        const res = await api.listAlbums({ q: debounced || undefined, limit: 50, cursor });
        if (seq === seqRef.current) { setAlbums((prev) => [...prev, ...(res.items ?? [])]); setCursor(res.next_cursor ?? ''); }
      } else {
        const res = await api.listArtists({ q: debounced || undefined, limit: 50, cursor });
        if (seq === seqRef.current) { setArtists((prev) => [...prev, ...(res.items ?? [])]); setCursor(res.next_cursor ?? ''); }
      }
    } catch (err) {
      if (seq === seqRef.current) setError(err instanceof Error ? err.message : 'Не удалось загрузить следующие записи');
    } finally {
      if (seq === seqRef.current) setLoadingMore(false);
    }
  };

  const onSearch = (e: FormEvent) => e.preventDefault();

  const cards: CardItem[] = tab === 'albums'
    ? albums.map((a) => ({
        id: a.id, title: a.title, subtitle: a.album_artist, cover_path: a.cover_path,
        meta: `${tracksCount(a.track_count)}${a.year ? ` · ${a.year}` : ''}`,
      }))
    : artists.map((a) => ({
        id: a.id, title: a.name, subtitle: `${albumsCount(a.album_count)} · ${tracksCount(a.track_count)}`,
        cover_path: a.cover_path, round: true,
      }));

  return (
    <div className="content">
      <div className="section-header">
        <h1>Медиатека</h1>
        <div className="spacer" />
        {tab === 'tracks' && tracks.length > 0 && (
          <>
            <button className="btn primary" onClick={() => player.playTracks(tracks, 0)}>
              <Icon name="play" size={16} /> Включить все
            </button>
            <button className="btn" onClick={() => player.playTracks(shuffleItems(tracks), 0)}>
              <Icon name="shuffle" size={16} /> Перемешать
            </button>
          </>
        )}
      </div>

      <div className="tabs" role="tablist" aria-label="Разделы медиатеки">
        {TABS.map((t) => (
          <button key={t.key} role="tab" aria-selected={tab === t.key}
            className={`tab ${tab === t.key ? 'active' : ''}`} onClick={() => setTab(t.key)}>
            {t.label}
          </button>
        ))}
      </div>

      {tab !== 'genres' && (
        <form className="row" onSubmit={onSearch} style={{ marginBottom: 18 }}>
          <input className="input" type="search" maxLength={200} placeholder={tabInfo.placeholder} aria-label={tabInfo.filter}
            value={query} onChange={(e) => setQuery(e.target.value)} />
          {tab === 'tracks' && (
            <>
              <select className="select" style={{ width: 185 }} aria-label="Сортировка треков" value={sort}
                onChange={(e) => {
                  const next = e.target.value;
                  setSort(next);
                  setOrder(next === 'title' ? 'asc' : 'desc');
                }}>
                <option value="added">По дате добавления</option>
                <option value="title">По названию</option>
                <option value="year">По году</option>
              </select>
              <select className="select" style={{ width: 155 }} aria-label="Порядок сортировки" value={order}
                onChange={(e) => setOrder(e.target.value as 'asc' | 'desc')}>
                <option value="desc">По убыванию</option>
                <option value="asc">По возрастанию</option>
              </select>
              <select className="select" style={{ width: 165 }} aria-label="Фильтр по жанру" value={genre}
                onChange={(e) => setGenre(e.target.value)}>
                <option value="">Все жанры</option>
                {genres.map((g) => <option key={g} value={g}>{g}</option>)}
              </select>
            </>
          )}
        </form>
      )}

      {error && <div className="error-banner" role="alert">{error}</div>}
      {loading ? <div className="center-state">Загрузка…</div> : (
        <>
          {tab === 'tracks' && <TrackList tracks={tracks} />}
          {tab === 'genres' && (
            genres.length ? (
              <div className="row">
                {genres.map((g) => (
                  <button key={g} className="btn" onClick={() => { setGenre(g); setTab('tracks'); }}>{g}</button>
                ))}
              </div>
            ) : <div className="empty-state">Жанры пока не проиндексированы.</div>
          )}
          {(tab === 'albums' || tab === 'artists') && (
            <CardGrid items={cards} emptyText={tab === 'albums' ? 'Альбомы не найдены.' : 'Исполнители не найдены.'}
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
                {loadingMore ? 'Загрузка…' : `Загрузить ещё`}
              </button>
            </div>
          )}
          {!loading && tab === 'tracks' && !tracks.length && <div className="empty-state">Треки не найдены. Измените фильтр или запустите сканирование библиотеки.</div>}
        </>
      )}
    </div>
  );
}
