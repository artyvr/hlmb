import { useEffect, useState, type FormEvent } from 'react';
import { Navigate, useLocation, useNavigate } from 'react-router-dom';
import { ApiError } from '../api/client';
import { takeLoginNotice, useAuth } from '../auth/AuthContext';
import { Icon, LogoMark } from '../components/Icon';
import { useTheme } from '../theme/ThemeContext';

export function LoginPage() {
  const { user, loading, login, register } = useAuth();
  const { isDark, toggleTheme } = useTheme();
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
        setError('Регистрация на сервере отключена. Попросите администратора создать учётную запись.');
      } else {
        setError(err instanceof Error ? err.message : 'Не удалось войти');
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="login-page">
      <div className="login-card">
        <div className="row" style={{ justifyContent: 'space-between', flexWrap: 'nowrap' }}>
          <div className="brand" style={{ padding: 0, fontSize: 22 }}>
            <LogoMark size={38} />
            <span>MusicBox</span>
          </div>
          <button className="btn icon ghost" onClick={toggleTheme} aria-label="Переключить светлую и тёмную тему" title={isDark ? 'Светлая тема' : 'Тёмная тема'}>
            <Icon name={isDark ? 'sun' : 'moon'} size={19} />
          </button>
        </div>

        <h1 style={{ marginTop: 22 }}>{mode === 'login' ? 'С возвращением' : 'Создать аккаунт'}</h1>
        <p className="sub">Ваша музыка на своём сервере — везде, где вы есть.</p>

        {notice && <div className="success-banner" role="status">{notice}</div>}
        {error && <div className="error-banner" role="alert">{error}</div>}

        <form onSubmit={(e) => void submit(e)}>
          <div className="field">
            <label className="label" htmlFor="username">Имя пользователя</label>
            <input id="username" className="input" autoComplete="username" required value={username}
              onChange={(e) => setUsername(e.target.value)} />
          </div>
          {mode === 'register' && (
            <div className="field">
              <label className="label" htmlFor="displayName">Отображаемое имя</label>
              <input id="displayName" className="input" value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
            </div>
          )}
          <div className="field">
            <label className="label" htmlFor="password">Пароль</label>
            <input id="password" className="input" type="password" autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
              required value={password} onChange={(e) => setPassword(e.target.value)} />
          </div>
          <button className="btn primary" type="submit" disabled={busy} style={{ width: '100%', marginTop: 4 }}>
            {busy ? 'Подождите…' : mode === 'login' ? 'Войти' : 'Зарегистрироваться'}
          </button>
        </form>

        <div className="row" style={{ justifyContent: 'center', marginTop: 18, gap: 6 }}>
          <span className="track-sub" style={{ whiteSpace: 'normal' }}>{mode === 'login' ? 'Нет аккаунта?' : 'Уже есть аккаунт?'}</span>
          <button className="btn ghost small" style={{ color: 'var(--accent)' }} onClick={() => setMode(mode === 'login' ? 'register' : 'login')}>
            {mode === 'login' ? 'Регистрация' : 'Войти'}
          </button>
        </div>
      </div>
    </div>
  );
}
