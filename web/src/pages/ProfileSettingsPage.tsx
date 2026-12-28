import { useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { api } from '../api/client';
import { useAuth } from '../auth/AuthContext';
import { EQPanel } from '../components/EQPanel';
import { Icon } from '../components/Icon';
import { CROSSFADE_MAX_SECONDS } from '../player/crossfade';
import { usePlayer, type StreamQuality } from '../player/PlayerContext';
import type { ReplayGainMode } from '../player/replaygain';
import { THEME_OPTIONS, THEME_PALETTE_PREVIEW, useTheme, type Theme } from '../theme/ThemeContext';
import { relativeTime } from '../utils/format';
import { presetLabel, roleLabel, secondsPhrase } from '../utils/i18n';
import { useAsync } from '../utils/useAsync';

export function ProfileSettingsPage({ onOpenEQ }: { onOpenEQ: () => void }) {
  const { user, logout, updateProfile, changePassword } = useAuth();
  const { theme, setTheme } = useTheme();
  const player = usePlayer();
  const navigate = useNavigate();
  const sessions = useAsync(() => api.mySessions(), [user?.id]);

  const [displayName, setDisplayName] = useState(user?.display_name ?? '');
  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const saveProfile = async (e: FormEvent) => {
    e.preventDefault();
    setNotice(null); setError(null);
    try {
      await updateProfile({ display_name: displayName.trim() || displayName });
      setNotice('Профиль сохранён');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Не удалось сохранить профиль');
    }
  };

  const savePassword = async (e: FormEvent) => {
    e.preventDefault();
    setNotice(null); setError(null);
    try {
      await changePassword(currentPassword, newPassword);
      setCurrentPassword('');
      setNewPassword('');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Не удалось сменить пароль');
    }
  };

  return (
    <div className="content" style={{ maxWidth: 900 }}>
      <div className="section-header">
        <h1>Профиль и настройки</h1>
        <div className="spacer" />
        <button className="btn danger" onClick={() => void logout().then(() => navigate('/login'))}>
          <Icon name="logOut" size={15} /> Выйти из аккаунта
        </button>
      </div>

      {notice && <div className="success-banner" role="status">{notice}</div>}
      {error && <div className="error-banner" role="alert">{error}</div>}

      <section className="section card">
        <h2>Аккаунт</h2>
        <div className="track-sub" style={{ whiteSpace: 'normal', marginBottom: 14 }}>
          Имя пользователя: <strong>{user?.username}</strong> · Роль: {roleLabel(user?.role)}
        </div>
        <form onSubmit={(e) => void saveProfile(e)}>
          <div className="field" style={{ maxWidth: 380 }}>
            <label className="label" htmlFor="display-name">Отображаемое имя</label>
            <input id="display-name" className="input" required maxLength={128} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          </div>
          <button className="btn primary" type="submit">Сохранить профиль</button>
        </form>
      </section>

      <section className="section card">
        <h2>Оформление и воспроизведение</h2>

        <div className="field" style={{ maxWidth: 400 }}>
          <label className="label" htmlFor="theme-select">Тема Catppuccin</label>
          <select id="theme-select" className="select" value={theme} onChange={(e) => setTheme(e.target.value as Theme)}>
            {THEME_OPTIONS.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
          </select>
          <div className="theme-swatches" aria-label="Палитра выбранной темы">
            {THEME_PALETTE_PREVIEW[theme].map((hex) => (
              <span key={hex} className="theme-swatch" style={{ background: hex }} title={hex} />
            ))}
          </div>
        </div>

        <div className="field" style={{ maxWidth: 380 }}>
          <label className="label" htmlFor="quality-select">Качество потока</label>
          <select id="quality-select" className="select" value={player.quality}
            onChange={(e) => player.setQuality(e.target.value as StreamQuality)}>
            <option value="original">Оригинал (без перекодирования)</option>
            <option value="mp3">MP3 192 кбит/с</option>
            <option value="aac">AAC 192 кбит/с</option>
            <option value="opus">Opus 192 кбит/с</option>
          </select>
        </div>

        <div className="field" style={{ maxWidth: 380 }}>
          <label className="label" htmlFor="crossfade-select">Длительность кроссфейда</label>
          <select id="crossfade-select" className="select" value={player.crossfadeSeconds}
            onChange={(e) => player.setCrossfadeSeconds(Number(e.target.value))}>
            {Array.from({ length: CROSSFADE_MAX_SECONDS + 1 }, (_, i) => i).map((n) => (
              <option key={n} value={n}>{n === 0 ? 'Выкл. (0 с)' : secondsPhrase(n)}</option>
            ))}
          </select>
          <p className="track-sub">Плавно накладывает следующий трек на текущий при переключении песен и ручном переходе «Следующий». Не применяется в режиме повтора одного трека.</p>
        </div>

        <div className="field" style={{ maxWidth: 380 }}>
          <label className="label" htmlFor="replaygain-select">Нормализация громкости ReplayGain</label>
          <select id="replaygain-select" className="select" value={player.replaygainMode}
            onChange={(e) => player.setReplaygainMode(e.target.value as ReplayGainMode)}>
            <option value="off">Выкл. (исходная громкость)</option>
            <option value="track">По треку (иначе по альбому)</option>
            <option value="album">По альбому (иначе по треку)</option>
          </select>
          <p className="track-sub">Использует встроенные в теги значения ReplayGain для выравнивания громкости с защитой от пиков, если доступен Web Audio.</p>
        </div>

        <div className="field" style={{ maxWidth: 380 }}>
          <label className="label" htmlFor="lyrics-size">Размер шрифта текста песни: {player.lyricsFontSize}px</label>
          <input id="lyrics-size" type="range" min={12} max={36} value={player.lyricsFontSize}
            onChange={(e) => player.setLyricsFontSize(Number(e.target.value))} />
        </div>

        <div className="row">
          <button className="btn" onClick={onOpenEQ}>
            <Icon name="waveform" size={16} /> Открыть эквалайзер (10 полос)
          </button>
          <span className="track-sub">Эквалайзер: {player.eq.enabled ? `вкл. (${presetLabel(player.eq.preset)})` : 'выкл.'} · Громкость: {Math.round(player.volume * 100)}%</span>
        </div>
      </section>

      <section className="section card">
        <h2>Эквалайзер</h2>
        <EQPanel />
      </section>

      <section className="section card">
        <h2>Смена пароля</h2>
        <p className="track-sub">При смене пароля все активные сессии на всех устройствах будут завершены.</p>
        <form onSubmit={(e) => void savePassword(e)} style={{ maxWidth: 380 }}>
          <div className="field">
            <label className="label" htmlFor="cur-pass">Текущий пароль</label>
            <input id="cur-pass" className="input" type="password" required autoComplete="current-password"
              value={currentPassword} onChange={(e) => setCurrentPassword(e.target.value)} />
          </div>
          <div className="field">
            <label className="label" htmlFor="new-pass">Новый пароль (минимум 8 символов)</label>
            <input id="new-pass" className="input" type="password" required minLength={8} maxLength={256} autoComplete="new-password"
              value={newPassword} onChange={(e) => setNewPassword(e.target.value)} />
          </div>
          <button className="btn primary" type="submit">Сменить пароль</button>
        </form>
      </section>

      <section className="section card">
        <h2>Активные сессии</h2>
        {sessions.loading ? <div className="track-sub">Загрузка…</div> : (
          <div className="table-scroll">
            <table className="track-list">
              <colgroup>
                <col />
                <col className="hide-mobile" style={{ width: 120 }} />
                <col style={{ width: 150 }} />
                <col style={{ width: 112 }} />
              </colgroup>
              <thead>
                <tr>
                  <th>Устройство</th>
                  <th className="hide-mobile">IP-адрес</th>
                  <th>Последняя активность</th>
                  <th><span className="sr-only">Действия</span></th>
                </tr>
              </thead>
              <tbody>
                {(sessions.data?.items ?? []).map((s) => (
                  <tr key={s.id}>
                    <td><span className="track-cell-ellipsis" title={s.device_name}>{s.device_name}</span></td>
                    <td className="hide-mobile"><span className="track-cell-ellipsis track-sub" title={s.ip}>{s.ip}</span></td>
                    <td><span className="track-cell-ellipsis track-sub">{relativeTime(s.last_used_at)}</span></td>
                    <td style={{ textAlign: 'right' }}>
                      <button className="btn small danger" onClick={() => void api.revokeMySession(s.id).then(sessions.reload)}>Завершить</button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
