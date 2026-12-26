import { useEffect, useState, type FormEvent } from 'react';
import { api } from '../../api/client';
import { useAuth } from '../../auth/AuthContext';
import type { User } from '../../api/types';
import { formatDateTime } from '../../utils/format';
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
      setError(err instanceof Error ? err.message : 'Request failed');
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
    }, 'User created');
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
    }, 'User updated');
  };

  const toggleActive = (u: User) => {
    void run(() => api.adminUpdateUser(u.id, { is_active: !u.is_active }), 'User status updated');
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
          // Resetting your own password revokes your own session too.
          signOutLocal('Password reset. Please sign in again.');
          return;
        }
        setNotice('Password reset — existing sessions for this user were revoked');
        users.reload();
        sessions.reload();
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Request failed');
      } finally {
        setBusy(false);
      }
    })();
  };

  const doDelete = (id: string) => {
    void run(async () => {
      await api.adminDeleteUser(id);
      setConfirmDelete(null);
    }, 'User deleted');
  };

  const revoke = (id: string) => {
    void run(() => api.adminRevokeSession(id), 'Session revoked');
  };

  return (
    <div>
      {error && <div className="error-banner" role="alert">{error}</div>}
      {notice && <div className="success-banner" role="status">{notice}</div>}

      <div className="admin-panel">
        <h2>Create user</h2>
        <form onSubmit={create} className="admin-form-grid">
          <div className="field">
            <label className="label" htmlFor="new-username">Username</label>
            <input id="new-username" className="input" value={username} onChange={(e) => setUsername(e.target.value)} required minLength={3} maxLength={64} />
          </div>
          <div className="field">
            <label className="label" htmlFor="new-password">Password</label>
            <input id="new-password" className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} required minLength={8} />
          </div>
          <div className="field">
            <label className="label" htmlFor="new-display">Display name</label>
            <input id="new-display" className="input" value={displayName} onChange={(e) => setDisplayName(e.target.value)} maxLength={128} />
          </div>
          <div className="field">
            <label className="label" htmlFor="new-role">Role</label>
            <select id="new-role" className="select" value={role} onChange={(e) => setRole(e.target.value as 'admin' | 'user')}>
              <option value="user">user</option>
              <option value="admin">admin</option>
            </select>
          </div>
          <div className="field">
            <button className="btn primary" type="submit" disabled={busy}>Create user</button>
          </div>
        </form>
      </div>

      <div className="admin-panel">
        <div className="section-header">
          <h2>Users</h2>
          <div className="spacer" />
          <button className="btn small" onClick={() => users.reload()}>Refresh</button>
        </div>
        {users.error && <div className="error-banner" role="alert">{users.error}</div>}
        {users.loading && !users.data && <div className="center-state">Loading users…</div>}
        {users.data && (
          <>
            <div className="admin-table-wrap">
              <table className="admin-table">
                <thead>
                  <tr>
                    <th>Username</th><th>Display name</th><th>Role</th><th>Status</th><th>Created</th><th className="actions">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {(users.data.items ?? []).map((u) => (
                    <tr key={u.id}>
                      <td className="mono">{u.username}{u.id === me?.id && <span className="pill" style={{ marginLeft: 6 }}>you</span>}</td>
                      <td>{u.display_name || '—'}</td>
                      <td><span className={`badge ${u.role === 'admin' ? 'ok' : ''}`}>{u.role}</span></td>
                      <td><span className={`badge ${u.is_active ? 'ok' : 'err'}`}>{u.is_active ? 'active' : 'disabled'}</span></td>
                      <td>{formatDateTime(u.created_at)}</td>
                      <td>
                        <div className="actions">
                          <button className="btn small" disabled={busy} onClick={() => startEdit(u)}>Edit</button>
                          {u.id !== me?.id && (
                            <button className="btn small" disabled={busy} onClick={() => toggleActive(u)}>
                              {u.is_active ? 'Disable' : 'Enable'}
                            </button>
                          )}
                          <button className="btn small" disabled={busy} onClick={() => { setResetFor(u.id); setResetPassword(''); }}>Reset password</button>
                          {u.id !== me?.id && (
                            confirmDelete === u.id
                              ? <button className="btn small danger" disabled={busy} onClick={() => doDelete(u.id)}>Confirm delete</button>
                              : <button className="btn small danger" disabled={busy} onClick={() => setConfirmDelete(u.id)}>Delete</button>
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
              }}>Previous</button>
              <button className="btn small" disabled={!users.data.next_cursor} onClick={() => {
                if (!users.data?.next_cursor) return;
                setCursorStack((s) => [...s, cursor]);
                setCursor(users.data.next_cursor!);
              }}>Next</button>
            </div>
          </>
        )}
      </div>

      {editing && (
        <div className="modal-backdrop" onClick={() => setEditing(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="Edit user">
            <h2>Edit {editing.username}</h2>
            <form onSubmit={saveEdit}>
              <div className="field">
                <label className="label" htmlFor="edit-display">Display name</label>
                <input id="edit-display" className="input" value={editName} onChange={(e) => setEditName(e.target.value)} maxLength={128} />
              </div>
              <div className="field">
                <label className="label" htmlFor="edit-role">Role</label>
                <select id="edit-role" className="select" value={editRole} onChange={(e) => setEditRole(e.target.value as 'admin' | 'user')} disabled={editing.id === me?.id}>
                  <option value="user">user</option>
                  <option value="admin">admin</option>
                </select>
              </div>
              <div className="row">
                <button className="btn primary" disabled={busy} type="submit">Save</button>
                <button className="btn" type="button" onClick={() => setEditing(null)}>Cancel</button>
              </div>
            </form>
          </div>
        </div>
      )}

      {resetFor && (
        <div className="modal-backdrop" onClick={() => setResetFor(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="Reset password">
            <h2>Reset password</h2>
            <p className="track-sub">
              Set a new password for this user. All active sessions for this user (including yours if resetting your own account) will be signed out immediately.
            </p>
            <form onSubmit={doReset}>
              <div className="field">
                <label className="label" htmlFor="reset-password">New password</label>
                <input id="reset-password" className="input" type="password" value={resetPassword} onChange={(e) => setResetPassword(e.target.value)} required minLength={8} maxLength={256} />
              </div>
              <div className="row">
                <button className="btn primary" disabled={busy} type="submit">Reset password</button>
                <button className="btn" type="button" onClick={() => setResetFor(null)}>Cancel</button>
              </div>
            </form>
          </div>
        </div>
      )}

      <div className="admin-panel">
        <div className="section-header">
          <h2>Active sessions</h2>
          <div className="spacer" />
          <button className="btn small" onClick={() => sessions.reload()}>Refresh</button>
        </div>
        {sessions.error && <div className="error-banner">{sessions.error}</div>}
        <div className="admin-table-wrap">
          <table className="admin-table">
            <thead>
              <tr><th>User</th><th>Device</th><th>IP</th><th>Created</th><th>Expires</th><th className="actions">Actions</th></tr>
            </thead>
            <tbody>
              {(sessions.data?.items ?? []).map((sess) => (
                <tr key={sess.id}>
                  <td>{sess.username || sess.user_id}</td>
                  <td>{sess.device_name}</td>
                  <td className="mono">{sess.ip}</td>
                  <td>{formatDateTime(sess.created_at)}</td>
                  <td>{formatDateTime(sess.expires_at)}</td>
                  <td className="actions">
                    <button className="btn small danger" disabled={busy} onClick={() => revoke(sess.id)}>Revoke</button>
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
