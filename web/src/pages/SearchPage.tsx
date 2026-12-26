import { useEffect, useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { api } from '../api/client';
import type { SearchResult } from '../api/types';
import { CardGrid } from '../components/CardGrid';
import { Cover } from '../components/Cover';
import { TrackList } from '../components/TrackList';
import { usePlayer } from '../player/PlayerContext';

type Category = 'all' | 'tracks' | 'albums' | 'artists';
const MAX_QUERY_LEN = 200;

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
        setError(err instanceof Error ? err.message : 'Search failed');
      })
      .finally(() => {
        if (seq === seqRef.current) setLoading(false);
      });
    return () => controller.abort();
  }, [debounced]);

  const albumCards = (result?.albums ?? []).map((a) => ({
    id: a.id, title: a.title, subtitle: a.album_artist, cover_path: a.cover_path,
    meta: `${a.track_count} tracks${a.year ? ` · ${a.year}` : ''}`,
  }));
  const artistCards = (result?.artists ?? []).map((a) => ({
    id: a.id, title: a.name, subtitle: `${a.album_count} albums · ${a.track_count} tracks`,
    cover_path: a.cover_path, round: true,
  }));

  return (
    <div className="content">
      <h1>Search</h1>
      <div className="row" style={{ maxWidth: 580, marginBottom: 14 }}>
        <input className="input" style={{ maxWidth: 460 }} type="search" autoFocus maxLength={MAX_QUERY_LEN}
          placeholder="Search tracks, albums, artists…"
          aria-label="Search library" value={input} onChange={(e) => setInput(e.target.value.slice(0, MAX_QUERY_LEN))} />
        {input && (
          <button className="btn ghost small" aria-label="Clear search" onClick={() => { setInput(''); setDebounced(''); setParams({}, { replace: true }); }}>
            Clear
          </button>
        )}
      </div>
      {error && <div className="error-banner" role="alert">{error}</div>}
      {loading && <div className="center-state">Searching…</div>}
      {!debounced && !loading && <div className="empty-state">Type to search your library.</div>}
      {result && !loading && (
        <>
          <div className="tabs" role="tablist">
            {(['all', 'tracks', 'albums', 'artists'] as const).map((c) => (
              <button key={c} className={`tab ${category === c ? 'active' : ''}`} role="tab"
                aria-selected={category === c} onClick={() => setCategory(c)}>
                {c[0].toUpperCase() + c.slice(1)}
              </button>
            ))}
          </div>
          {(category === 'all' || category === 'tracks') && (
            <section className="section">
              <div className="section-header">
                <h2>Tracks ({result.tracks.length})</h2>
                {category === 'all' && result.tracks.length > 0 && (
                  <button className="btn small primary" onClick={() => player.playTracks(result.tracks, 0)}>▶ Play results</button>
                )}
              </div>
              <TrackList tracks={result.tracks} showAlbum={false} showHeader={false} />
            </section>
          )}
          {(category === 'all' || category === 'albums') && (
            <section className="section">
              <div className="section-header"><h2>Albums ({result.albums.length})</h2></div>
              <CardGrid
                items={albumCards}
                to={(item) => `/albums/${item.id}`}
                onPlay={(item) => void api.getAlbum(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)}
              />
            </section>
          )}
          {(category === 'all' || category === 'artists') && (
            <section className="section">
              <div className="section-header"><h2>Artists ({result.artists.length})</h2></div>
              <CardGrid
                items={artistCards}
                to={(item) => `/artists/${item.id}`}
                onPlay={(item) => void api.getArtist(item.id).then((r) => player.playTracks(r.tracks, 0)).catch(() => undefined)}
              />
            </section>
          )}
          {!result.tracks.length && !result.albums.length && !result.artists.length && (
            <div className="empty-state">No results for “{debounced}”.</div>
          )}
        </>
      )}
      {result?.tracks[0] && category === 'all' && !loading && (
        <div className="card" style={{ marginTop: 8, display: 'flex', alignItems: 'center', gap: 14, flexWrap: 'wrap' }}>
          <Cover path={result.tracks[0].cover_path} alt={result.tracks[0].album} className="track-thumb" />
          <div style={{ minWidth: 0 }}>
            <div className="label">Top match</div>
            <Link to={result.tracks[0].album_id ? `/albums/${result.tracks[0].album_id}` : '/library'}>
              {result.tracks[0].title} — {result.tracks[0].artist}
            </Link>
          </div>
          <div style={{ flex: 1 }} />
          <button className="btn primary small" onClick={() => player.playTrack(result.tracks[0])}>▶ Play</button>
        </div>
      )}
    </div>
  );
}
