import { useEffect, useState, type FormEvent } from 'react';
import { Navigate, useLocation, useNavigate } from 'react-router-dom';
import { ApiError } from '../api/client';
import { takeLoginNotice, useAuth } from '../auth/AuthContext';
import { useTheme } from '../theme/ThemeContext';

export function LoginPage() {
  const { user, loading, login, register } = useAuth();
  const { theme, toggleTheme } = useTheme();
  const navigate = useNavigate();
  const location = useLocation();
  const from = (location.state as { from?: string } | null)?.from ?? '/';

  const [mode, setMode] = useState<'login' | 'register'>('login');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(() => takeLoginNotice());
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setError(null);
  }, [mode]);

  if (!loading && user) return <Navigate to={from} replace />;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      if (mode === 'login') await login(username, password);
      else await register(username, password, displayName || username);
      navigate(from, { replace: true });
    } catch (err) {
      if (err instanceof ApiError && err.code === 'registration_disabled') {
        setMode('login');
        setError('Public registration is disabled. Ask an administrator for an account.');
      } else {
        setError(err instanceof Error ? err.message : 'Authentication failed');
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="login-page">
      <div className="login-card">
        <div className="row" style={{ justifyContent: 'space-between' }}>
          <div className="brand" style={{ padding: 0 }}>
            <span className="brand-mark">M</span><span>MusicBox</span>
          </div>
          <button className="btn ghost small" onClick={toggleTheme} aria-label="Toggle theme">
            {theme === 'dark' ? '☀' : '☾'}
          </button>
        </div>
        <h1 style={{ marginTop: 20 }}>{mode === 'login' ? 'Welcome back' : 'Create account'}</h1>
        <p className="sub">Your self-hosted music, everywhere.</p>
        {notice && <div className="success-banner" role="status">{notice}</div>}
        {error && <div className="error-banner" role="alert">{error}</div>}
        <form onSubmit={(e) => void submit(e)}>
          <div className="field">
            <label className="label" htmlFor="username">Username</label>
            <input id="username" className="input" autoComplete="username" required value={username}
              onChange={(e) => setUsername(e.target.value)} />
          </div>
          {mode === 'register' && (
            <div className="field">
              <label className="label" htmlFor="displayName">Display name</label>
              <input id="displayName" className="input" value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
            </div>
          )}
          <div className="field">
            <label className="label" htmlFor="password">Password</label>
            <input id="password" className="input" type="password" autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
              required value={password} onChange={(e) => setPassword(e.target.value)} />
          </div>
          <button className="btn primary" type="submit" disabled={busy} style={{ width: '100%' }}>
            {busy ? 'Please wait…' : mode === 'login' ? 'Sign in' : 'Sign up'}
          </button>
        </form>
        <div className="row" style={{ justifyContent: 'center', marginTop: 18 }}>
          <span className="track-sub">{mode === 'login' ? 'Need an account?' : 'Already have an account?'}</span>
          <button className="btn ghost small" onClick={() => setMode(mode === 'login' ? 'register' : 'login')}>
            {mode === 'login' ? 'Register' : 'Sign in'}
          </button>
        </div>
      </div>
    </div>
  );
}
