import { useEffect, useState, type FormEvent } from 'react';
import { api } from '../../api/client';
import { useAuth } from '../../auth/AuthContext';
import type { User } from '../../api/types';
import { Icon } from '../../components/Icon';
import { formatDateTime } from '../../utils/format';
import { roleLabel } from '../../utils/i18n';
import { useAsync } from '../../utils/useAsync';

export function AdminUsersPage() {
  const { user: me, signOutLocal } = useAuth();
  const [cursor, setCursor] = useState('');
  const [cursorStack, setCursorStack] = useState<string[]>([]);
  const users = useAsync(() => api.adminListUsers(100, cursor), [cursor]);
  const sessions = useAsync(() => api.adminSessions(), []);

  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [role, setRole] = useState<'admin' | 'user'>('user');
  const [editing, setEditing] = useState<User | null>(null);
  const [editName, setEditName] = useState('');
  const [editRole, setEditRole] = useState<'admin' | 'user'>('user');
  const [resetFor, setResetFor] = useState<string | null>(null);
  const [resetPassword, setResetPassword] = useState('');
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!editing && !resetFor) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      setEditing(null);
      setResetFor(null);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [editing, resetFor]);

  const run = async (fn: () => Promise<unknown>, ok: string) => {
    setBusy(true); setError(null); setNotice(null);
    try {
      await fn();
      setNotice(ok);
      users.reload();
      sessions.reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Запрос не выполнен');
    } finally {
      setBusy(false);
    }
  };

  const create = (e: FormEvent) => {
    e.preventDefault();
    void run(async () => {
      await api.adminCreateUser({
        username: username.trim(),
        password,
        display_name: displayName.trim(),
        role,
      });
      setUsername(''); setPassword(''); setDisplayName(''); setRole('user');
    }, 'Пользователь создан');
  };

  const startEdit = (u: User) => {
    setEditing(u);
    setEditName(u.display_name);
    setEditRole(u.role);
    setError(null); setNotice(null);
  };

  const saveEdit = (e: FormEvent) => {
    e.preventDefault();
    if (!editing) return;
    const id = editing.id;
    void run(async () => {
      await api.adminUpdateUser(id, { display_name: editName.trim(), role: editRole });
      setEditing(null);
    }, 'Данные пользователя обновлены');
  };

  const toggleActive = (u: User) => {
    void run(() => api.adminUpdateUser(u.id, { is_active: !u.is_active }), 'Статус пользователя изменён');
  };

  const doReset = (e: FormEvent) => {
    e.preventDefault();
    if (!resetFor) return;
    const id = resetFor;
    setBusy(true); setError(null); setNotice(null);
    void (async () => {
      try {
        await api.adminResetPassword(id, resetPassword);
        setResetFor(null); setResetPassword('');
        if (me && id === me.id) {
          signOutLocal('Пароль сброшен. Войдите снова.');
          return;
        }
        setNotice('Пароль сброшен — все активные сессии этого пользователя завершены');
        users.reload();
        sessions.reload();
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Запрос не выполнен');
      } finally {
        setBusy(false);
      }
    })();
  };

  const doDelete = (id: string) => {
    void run(async () => {
      await api.adminDeleteUser(id);
      setConfirmDelete(null);
    }, 'Пользователь удалён');
  };

  const revoke = (id: string) => {
    void run(() => api.adminRevokeSession(id), 'Сессия завершена');
  };

  return (
    <div>
      {error && <div className="error-banner" role="alert">{error}</div>}
      {notice && <div className="success-banner" role="status">{notice}</div>}

      <div className="admin-panel">
        <h2>Создать пользователя</h2>
        <form onSubmit={create} className="admin-form-grid">
          <div className="field">
            <label className="label" htmlFor="new-username">Имя пользователя</label>
            <input id="new-username" className="input" value={username} onChange={(e) => setUsername(e.target.value)} required minLength={3} maxLength={64} />
          </div>
          <div className="field">
            <label className="label" htmlFor="new-password">Пароль</label>
            <input id="new-password" className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} required minLength={8} />
          </div>
          <div className="field">
            <label className="label" htmlFor="new-display">Отображаемое имя</label>
            <input id="new-display" className="input" value={displayName} onChange={(e) => setDisplayName(e.target.value)} maxLength={128} />
          </div>
          <div className="field">
            <label className="label" htmlFor="new-role">Роль</label>
            <select id="new-role" className="select" value={role} onChange={(e) => setRole(e.target.value as 'admin' | 'user')}>
              <option value="user">Пользователь</option>
              <option value="admin">Администратор</option>
            </select>
          </div>
          <div className="field">
            <button className="btn primary" type="submit" disabled={busy}>
              <Icon name="plus" size={14} /> Создать пользователя
            </button>
          </div>
        </form>
      </div>

      <div className="admin-panel">
        <div className="section-header">
          <h2>Пользователи</h2>
          <div className="spacer" />
          <button className="btn small" onClick={() => users.reload()}>Обновить</button>
        </div>
        {users.error && <div className="error-banner" role="alert">{users.error}</div>}
        {users.loading && !users.data && <div className="center-state">Загрузка пользователей…</div>}
        {users.data && (
          <>
            <div className="admin-table-wrap">
              <table className="admin-table">
                <thead>
                  <tr>
                    <th>Имя пользователя</th><th>Отображаемое имя</th><th>Роль</th><th>Статус</th><th>Создан</th><th className="actions">Действия</th>
                  </tr>
                </thead>
                <tbody>
                  {(users.data.items ?? []).map((u) => (
                    <tr key={u.id}>
                      <td className="mono">{u.username}{u.id === me?.id && <span className="pill" style={{ marginLeft: 6 }}>вы</span>}</td>
                      <td>{u.display_name || '—'}</td>
                      <td><span className={`badge ${u.role === 'admin' ? 'ok' : ''}`}>{roleLabel(u.role)}</span></td>
                      <td><span className={`badge ${u.is_active ? 'ok' : 'err'}`}>{u.is_active ? 'Активен' : 'Отключён'}</span></td>
                      <td style={{ whiteSpace: 'nowrap' }}>{formatDateTime(u.created_at)}</td>
                      <td>
                        <div className="actions">
                          <button className="btn small" disabled={busy} onClick={() => startEdit(u)}>Изменить</button>
                          {u.id !== me?.id && (
                            <button className="btn small" disabled={busy} onClick={() => toggleActive(u)}>
                              {u.is_active ? 'Отключить' : 'Включить'}
                            </button>
                          )}
                          <button className="btn small" disabled={busy} onClick={() => { setResetFor(u.id); setResetPassword(''); }}>Сброс пароля</button>
                          {u.id !== me?.id && (
                            confirmDelete === u.id
                              ? <button className="btn small danger" disabled={busy} onClick={() => doDelete(u.id)}>Подтвердить удаление</button>
                              : <button className="btn small danger" disabled={busy} onClick={() => setConfirmDelete(u.id)}>Удалить</button>
                          )}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="row" style={{ marginTop: 12 }}>
              <button className="btn small" disabled={cursorStack.length === 0} onClick={() => {
                const stack = [...cursorStack];
                const prev = stack.pop() ?? '';
                setCursorStack(stack);
                setCursor(prev);
              }}>Предыдущая страница</button>
              <button className="btn small" disabled={!users.data.next_cursor} onClick={() => {
                if (!users.data?.next_cursor) return;
                setCursorStack((s) => [...s, cursor]);
                setCursor(users.data.next_cursor!);
              }}>Следующая страница</button>
            </div>
          </>
        )}
      </div>

      {editing && (
        <div className="modal-backdrop" onClick={() => setEditing(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="Редактирование пользователя">
            <h2>Редактировать: {editing.username}</h2>
            <form onSubmit={saveEdit}>
              <div className="field">
                <label className="label" htmlFor="edit-display">Отображаемое имя</label>
                <input id="edit-display" className="input" value={editName} onChange={(e) => setEditName(e.target.value)} maxLength={128} />
              </div>
              <div className="field">
                <label className="label" htmlFor="edit-role">Роль</label>
                <select id="edit-role" className="select" value={editRole} onChange={(e) => setEditRole(e.target.value as 'admin' | 'user')} disabled={editing.id === me?.id}>
                  <option value="user">Пользователь</option>
                  <option value="admin">Администратор</option>
                </select>
              </div>
              <div className="row">
                <button className="btn primary" disabled={busy} type="submit">Сохранить</button>
                <button className="btn" type="button" onClick={() => setEditing(null)}>Отмена</button>
              </div>
            </form>
          </div>
        </div>
      )}

      {resetFor && (
        <div className="modal-backdrop" onClick={() => setResetFor(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="Сброс пароля">
            <h2>Сброс пароля</h2>
            <p className="track-sub">
              Задайте новый пароль для пользователя. Все активные сессии этого пользователя будут немедленно завершены (включая вашу текущую сессию, если сбрасываете пароль самому себе).
            </p>
            <form onSubmit={doReset}>
              <div className="field">
                <label className="label" htmlFor="reset-password">Новый пароль</label>
                <input id="reset-password" className="input" type="password" value={resetPassword} onChange={(e) => setResetPassword(e.target.value)} required minLength={8} maxLength={256} />
              </div>
              <div className="row">
                <button className="btn primary" disabled={busy} type="submit">Сбросить пароль</button>
                <button className="btn" type="button" onClick={() => setResetFor(null)}>Отмена</button>
              </div>
            </form>
          </div>
        </div>
      )}

      <div className="admin-panel">
        <div className="section-header">
          <h2>Активные сессии</h2>
          <div className="spacer" />
          <button className="btn small" onClick={() => sessions.reload()}>Обновить</button>
        </div>
        {sessions.error && <div className="error-banner" role="alert">{sessions.error}</div>}
        <div className="admin-table-wrap">
          <table className="admin-table">
            <thead>
              <tr><th>Пользователь</th><th>Устройство</th><th>IP</th><th>Создана</th><th>Истекает</th><th className="actions">Действия</th></tr>
            </thead>
            <tbody>
              {(sessions.data?.items ?? []).map((sess) => (
                <tr key={sess.id}>
                  <td>{sess.username || sess.user_id}</td>
                  <td>{sess.device_name}</td>
                  <td className="mono">{sess.ip}</td>
                  <td style={{ whiteSpace: 'nowrap' }}>{formatDateTime(sess.created_at)}</td>
                  <td style={{ whiteSpace: 'nowrap' }}>{formatDateTime(sess.expires_at)}</td>
                  <td className="actions">
                    <button className="btn small danger" disabled={busy} onClick={() => revoke(sess.id)}>Отозвать</button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}
