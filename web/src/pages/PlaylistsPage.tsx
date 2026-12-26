import { useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { api } from '../api/client';
import { useAuth } from '../auth/AuthContext';
import { useEventRefresh } from '../ws/useEvents';
import { useAsync } from '../utils/useAsync';

export function PlaylistsPage() {
  const { user } = useAuth();
  const { data, loading, error, reload } = useAsync(() => api.listPlaylists(), [user?.id]);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [isPublic, setIsPublic] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  useEventRefresh((event) => event.type.startsWith('playlist.'), reload, 300);

  const create = async (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return;
    try {
      await api.createPlaylist({ name: name.trim(), description: description.trim(), is_public: isPublic });
      setName('');
      setDescription('');
      setIsPublic(false);
      setCreating(false);
      setNotice('Playlist created');
      reload();
    } catch (err) {
      setNotice(err instanceof Error ? err.message : 'Could not create playlist');
    }
  };

  const items = data?.items ?? [];
  return (
    <div className="content">
      <div className="section-header">
        <h1>Playlists</h1>
        <div className="spacer" />
        <button className="btn primary" onClick={() => setCreating((v) => !v)}>＋ New playlist</button>
      </div>
      {notice && <div className="success-banner" role="status">{notice}</div>}
      {error && <div className="error-banner" role="alert">{error}</div>}
      {creating && (
        <form className="card" style={{ marginBottom: 20, maxWidth: 500 }} onSubmit={(e) => void create(e)}>
          <div className="field">
            <label className="label" htmlFor="new-playlist-name">Name</label>
            <input id="new-playlist-name" className="input" required maxLength={200} value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="field">
            <label className="label" htmlFor="new-playlist-desc">Description</label>
            <input id="new-playlist-desc" className="input" maxLength={2000} value={description} onChange={(e) => setDescription(e.target.value)} />
          </div>
          <label className="row" style={{ marginBottom: 14 }}>
            <input type="checkbox" checked={isPublic} onChange={(e) => setIsPublic(e.target.checked)} />
            <span>Public (visible to other users)</span>
          </label>
          <button className="btn primary" type="submit">Create</button>
        </form>
      )}
      {loading && !data ? <div className="center-state">Loading…</div> : items.length ? (
        <div className="grid wide">
          {items.map((p) => (
            <div className="card" key={p.id}>
              <Link to={`/playlists/${p.id}`} className="card-title" style={{ fontSize: 17 }}>{p.name}</Link>
              <div className="card-sub">{p.description || 'No description'}</div>
              <div className="card-sub" style={{ marginTop: 8 }}>
                {p.track_count} tracks · {p.is_public ? 'Public' : 'Private'}{p.share_token ? ' · Shared' : ''}
              </div>
              <div className="row" style={{ marginTop: 12 }}>
                <Link className="btn small" to={`/playlists/${p.id}`}>Open</Link>
                {user?.id === p.owner_id && (
                  <button className="btn small danger" onClick={() => {
                    if (window.confirm(`Delete playlist "${p.name}"?`)) {
                      void api.deletePlaylist(p.id).then(reload);
                    }
                  }}>Delete</button>
                )}
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div className="empty-state">No playlists yet. Create one to collect your favorite tracks.</div>
      )}
    </div>
  );
}
