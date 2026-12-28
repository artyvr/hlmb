import { useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { api } from '../api/client';
import { useAuth } from '../auth/AuthContext';
import { Icon } from '../components/Icon';
import { useEventRefresh } from '../ws/useEvents';
import { useAsync } from '../utils/useAsync';
import { tracksCount } from '../utils/i18n';

export function PlaylistsPage() {
  const { user } = useAuth();
  const { data, loading, error, reload } = useAsync(() => api.listPlaylists(), [user?.id]);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [isPublic, setIsPublic] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [noticeErr, setNoticeErr] = useState(false);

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
      setNoticeErr(false);
      setNotice('Плейлист создан');
      reload();
    } catch (err) {
      setNoticeErr(true);
      setNotice(err instanceof Error ? err.message : 'Не удалось создать плейлист');
    }
  };

  const items = data?.items ?? [];
  return (
    <div className="content">
      <div className="section-header">
        <h1>Плейлисты</h1>
        <div className="spacer" />
        <button className="btn primary" onClick={() => setCreating((v) => !v)}>
          <Icon name="plus" size={16} /> Новый плейлист
        </button>
      </div>

      {notice && <div className={noticeErr ? 'error-banner' : 'success-banner'} role={noticeErr ? 'alert' : 'status'}>{notice}</div>}
      {error && <div className="error-banner" role="alert">{error}</div>}

      {creating && (
        <form className="card" style={{ marginBottom: 20, maxWidth: 520 }} onSubmit={(e) => void create(e)}>
          <div className="field">
            <label className="label" htmlFor="new-playlist-name">Название</label>
            <input id="new-playlist-name" className="input" required maxLength={200} value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="field">
            <label className="label" htmlFor="new-playlist-desc">Описание</label>
            <input id="new-playlist-desc" className="input" maxLength={2000} value={description} onChange={(e) => setDescription(e.target.value)} />
          </div>
          <label className="row" style={{ marginBottom: 14 }}>
            <input type="checkbox" checked={isPublic} onChange={(e) => setIsPublic(e.target.checked)} />
            <span>Публичный (виден другим пользователям)</span>
          </label>
          <div className="row">
            <button className="btn primary" type="submit">Создать плейлист</button>
            <button className="btn ghost" type="button" onClick={() => setCreating(false)}>Отмена</button>
          </div>
        </form>
      )}

      {loading && !data ? <div className="center-state">Загрузка…</div> : items.length ? (
        <div className="grid wide">
          {items.map((p) => (
            <div className="card" key={p.id} data-card="true">
              <Link to={`/playlists/${p.id}`} className="card-title" style={{ fontSize: 16 }} title={p.name}>{p.name}</Link>
              <div className="card-sub" title={p.description || undefined}>{p.description || 'Без описания'}</div>
              <div className="card-sub" style={{ marginTop: 6 }} title={p.is_public ? 'Публичный' : 'Приватный'}>
                {tracksCount(p.track_count)} · {p.is_public ? 'Публичный' : 'Приватный'}{p.share_token ? ' · Общий доступ' : ''}
              </div>
              <div className="card-actions" style={{ marginTop: 'auto' }}>
                <Link className="btn small" to={`/playlists/${p.id}`}>Открыть</Link>
                {user?.id === p.owner_id && (
                  <button className="btn small danger" onClick={() => {
                    if (window.confirm(`Удалить плейлист «${p.name}»?`)) {
                      void api.deletePlaylist(p.id).then(reload);
                    }
                  }}>
                    <Icon name="trash" size={13} /> Удалить
                  </button>
                )}
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div className="empty-state">Плейлистов пока нет. Создайте первый плейлист, чтобы собрать любимые треки.</div>
      )}
    </div>
  );
}
