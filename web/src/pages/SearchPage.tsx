import { useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { api } from '../api/client';
import type { SearchResult } from '../api/types';
import { CardGrid } from '../components/CardGrid';
import { Cover } from '../components/Cover';
import { Icon } from '../components/Icon';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';
import { tracksCount, albumsCount } from '../utils/i18n';

type Category = 'all' | 'tracks' | 'albums' | 'artists';
const MAX_QUERY_LEN = 200;

const TAB_LABELS: Record<Category, string> = {
  all: 'Все',
  tracks: 'Треки',
  albums: 'Альбомы',
  artists: 'Исполнители',
};

export function SearchPage() {
  const [params, setParams] = useSearchParams();
  const q = params.get('q') ?? '';
  const [input, setInput] = useState(q);
  const [debounced, setDebounced] = useState(q);
  const [category, setCategory] = useState<Category>('all');
  const [result, setResult] = useState<SearchResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const seqRef = useRef(0);
  const player = usePlayer();

  useEffect(() => setInput(q.slice(0, MAX_QUERY_LEN)), [q]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      const clean = input.trim().slice(0, MAX_QUERY_LEN);
      setDebounced(clean);
      if (clean !== q) {
        setParams(clean ? { q: clean } : {}, { replace: true });
      }
    }, 250);
    return () => window.clearTimeout(timer);
  }, [input, q, setParams]);

  useEffect(() => {
    if (!debounced) {
      seqRef.current += 1;
      setResult(null);
      setLoading(false);
      setError(null);
      return;
    }
    const seq = ++seqRef.current;
    const controller = new AbortController();
    setLoading(true);
    setError(null);
    void api.search(debounced, 30, controller.signal)
      .then((res) => {
        if (seq !== seqRef.current) return;
        setResult({
          tracks: res.tracks ?? [],
          albums: res.albums ?? [],
          artists: res.artists ?? [],
        });
      })
      .catch((err) => {
        if (seq !== seqRef.current) return;
        if ((err as Error | undefined)?.name === 'AbortError') return;
        setError(err instanceof Error ? err.message : 'Ошибка поиска');
      })
      .finally(() => {
        if (seq === seqRef.current) setLoading(false);
      });
    return () => controller.abort();
  }, [debounced]);

  const albumCards = (result?.albums ?? []).map((a) => ({
    id: a.id, title: a.title, subtitle: a.album_artist, cover_path: a.cover_path,
    meta: `${tracksCount(a.track_count)}${a.year ? ` · ${a.year}` : ''}`,
  }));
  const artistCards = (result?.artists ?? []).map((a) => ({
    id: a.id, title: a.name, subtitle: `${albumsCount(a.album_count)} · ${tracksCount(a.track_count)}`,
    cover_path: a.cover_path, round: true,
  }));

  return (
    <div className="content">
      <h1>Поиск</h1>
      <div className="row" style={{ maxWidth: 600, marginBottom: 14 }}>
        <input className="input" style={{ flex: '1 1 240px', maxWidth: 480 }} type="search" autoFocus maxLength={MAX_QUERY_LEN}
          placeholder="Поиск треков, альбомов, исполнителей…"
          aria-label="Поиск по медиатеке" value={input} onChange={(e) => setInput(e.target.value.slice(0, MAX_QUERY_LEN))} />
        {input && (
          <button className="btn ghost small" aria-label="Очистить поиск" onClick={() => { setInput(''); setDebounced(''); setParams({}, { replace: true }); }}>
            Очистить
          </button>
        )}
      </div>

      {error && <div className="error-banner" role="alert">{error}</div>}
      {loading && <div className="center-state">Поиск…</div>}
      {!debounced && !loading && <div className="empty-state">Введите запрос, чтобы найти музыку в вашей медиатеке.</div>}

      {result && !loading && (
        <>
          <div className="tabs" role="tablist" aria-label="Категории результатов поиска">
            {(['all', 'tracks', 'albums', 'artists'] as const).map((c) => (
              <button key={c} className={`tab ${category === c ? 'active' : ''}`} role="tab"
                aria-selected={category === c} onClick={() => setCategory(c)}>
                {TAB_LABELS[c]}
              </button>
            ))}
          </div>

          {(category === 'all' || category === 'tracks') && (
            <section className="section">
              <div className="section-header">
                <h2>Треки ({result.tracks.length})</h2>
                {category === 'all' && result.tracks.length > 0 && (
                  <button className="btn small primary" onClick={() => player.playTracks(result.tracks, 0)}>
                    <Icon name="play" size={14} /> Включить результаты
                  </button>
                )}
              </div>
              <TrackList tracks={result.tracks} showAlbum={false} showHeader={false} />
            </section>
          )}

          {(category === 'all' || category === 'albums') && (
            <section className="section">
              <div className="section-header"><h2>Альбомы ({result.albums.length})</h2></div>
              <CardGrid items={albumCards} emptyText="Альбомы не найдены." to={(item) => `/albums/${item.id}`}
                onPlay={(item) => void api.getAlbum(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)} />
            </section>
          )}

          {(category === 'all' || category === 'artists') && (
            <section className="section">
              <div className="section-header"><h2>Исполнители ({result.artists.length})</h2></div>
              <CardGrid items={artistCards} emptyText="Исполнители не найдены." to={(item) => `/artists/${item.id}`}
                onPlay={(item) => void api.getArtist(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)} />
            </section>
          )}

          {!result.tracks.length && !result.albums.length && !result.artists.length && (
            <div className="empty-state">По запросу «{debounced}» ничего не найдено.</div>
          )}
        </>
      )}

      {result?.tracks[0] && category === 'all' && !loading && (
        <div className="card" style={{ marginTop: 8, flexDirection: 'row', alignItems: 'center', gap: 14 }}>
          <Cover path={result.tracks[0].cover_path} alt={result.tracks[0].album} className="track-thumb" size="s" />
          <div style={{ minWidth: 0, flex: '1 1 200px' }}>
            <div className="label" style={{ marginBottom: 2 }}>Лучшее совпадение</div>
            <div className="track-title" title={`${result.tracks[0].title} — ${result.tracks[0].artist}`}>
              {result.tracks[0].title} — {result.tracks[0].artist}
            </div>
          </div>
          <button className="btn primary small" style={{ flex: 'none' }} aria-label={`Включить лучшее совпадение: ${result.tracks[0].title}`} onClick={() => player.playTrack(result.tracks[0])}>
            <Icon name="play" size={14} /> Слушать
          </button>
        </div>
      )}
    </div>
  );
}
