import { useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { api } from '../api/client';
import { useAuth } from '../auth/AuthContext';
import { EQPanel } from '../components/EQPanel';
import { CROSSFADE_MAX_SECONDS } from '../player/crossfade';
import { usePlayer, type StreamQuality } from '../player/PlayerContext';
import type { ReplayGainMode } from '../player/replaygain';
import { useTheme } from '../theme/ThemeContext';
import { relativeTime } from '../utils/format';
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
      setNotice('Profile saved');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not update profile');
    }
  };

  const savePassword = async (e: FormEvent) => {
    e.preventDefault();
    setNotice(null); setError(null);
    try {
      // On success the server revokes every session including this one; changePassword()
      // clears local credentials and redirects through RequireAuth to /login with notice.
      await changePassword(currentPassword, newPassword);
      setCurrentPassword('');
      setNewPassword('');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not change password');
    }
  };

  return (
    <div className="content" style={{ maxWidth: 880 }}>
      <div className="section-header">
        <h1>Profile &amp; settings</h1>
        <div className="spacer" />
        <button className="btn danger" onClick={() => void logout().then(() => navigate('/login'))}>Sign out</button>
      </div>
      {notice && <div className="success-banner" role="status">{notice}</div>}
      {error && <div className="error-banner" role="alert">{error}</div>}

      <section className="section card">
        <h2>Account</h2>
        <div className="track-sub" style={{ marginBottom: 14 }}>Username: <strong>{user?.username}</strong> · Role: {user?.role}</div>
        <form onSubmit={(e) => void saveProfile(e)}>
          <div className="field" style={{ maxWidth: 360 }}>
            <label className="label" htmlFor="display-name">Display name</label>
            <input id="display-name" className="input" required maxLength={128} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          </div>
          <button className="btn primary" type="submit">Save profile</button>
        </form>
      </section>

      <section className="section card">
        <h2>Appearance &amp; playback</h2>
        <div className="field" style={{ maxWidth: 360 }}>
          <label className="label" htmlFor="theme-select">Theme</label>
          <select id="theme-select" className="select" value={theme} onChange={(e) => setTheme(e.target.value as 'dark' | 'light')}>
            <option value="dark">Dark</option>
            <option value="light">Light</option>
          </select>
        </div>
        <div className="field" style={{ maxWidth: 360 }}>
          <label className="label" htmlFor="quality-select">Streaming quality</label>
          <select id="quality-select" className="select" value={player.quality}
            onChange={(e) => player.setQuality(e.target.value as StreamQuality)}>
            <option value="original">Original (no transcoding)</option>
            <option value="mp3">MP3 192 kbps</option>
            <option value="aac">AAC 192 kbps</option>
            <option value="opus">Opus 192 kbps</option>
          </select>
        </div>
        <div className="field" style={{ maxWidth: 360 }}>
          <label className="label" htmlFor="crossfade-select">Crossfade duration</label>
          <select
            id="crossfade-select"
            className="select"
            value={player.crossfadeSeconds}
            onChange={(e) => player.setCrossfadeSeconds(Number(e.target.value))}
          >
            {Array.from({ length: CROSSFADE_MAX_SECONDS + 1 }, (_, i) => i).map((n) => (
              <option key={n} value={n}>{n === 0 ? 'Off (0s)' : `${n} second${n === 1 ? '' : 's'}`}</option>
            ))}
          </select>
          <p className="track-sub" style={{ margin: '6px 0 0' }}>
            Smoothly overlaps consecutive tracks (and manual Next) using dual audio decks. Not used in repeat-one mode.
          </p>
        </div>
        <div className="field" style={{ maxWidth: 360 }}>
          <label className="label" htmlFor="replaygain-select">ReplayGain loudness normalization</label>
          <select
            id="replaygain-select"
            className="select"
            value={player.replaygainMode}
            onChange={(e) => player.setReplaygainMode(e.target.value as ReplayGainMode)}
          >
            <option value="off">Off (original loudness)</option>
            <option value="track">Track gain (album fallback)</option>
            <option value="album">Album gain (track fallback)</option>
          </select>
          <p className="track-sub" style={{ margin: '6px 0 0' }}>
            Applies embedded ReplayGain dB metadata as a safe gain multiplier with peak limiting when Web Audio is available.
          </p>
        </div>
        <div className="field" style={{ maxWidth: 360 }}>
          <label className="label" htmlFor="lyrics-size">Lyrics font size: {player.lyricsFontSize}px</label>
          <input id="lyrics-size" type="range" min={12} max={36} value={player.lyricsFontSize}
            onChange={(e) => player.setLyricsFontSize(Number(e.target.value))} />
        </div>
        <div className="row">
          <button className="btn" onClick={onOpenEQ}>Open 10-band equalizer</button>
          <span className="track-sub">EQ: {player.eq.enabled ? `on (${player.eq.preset})` : 'off'} · Volume: {Math.round(player.volume * 100)}%</span>
        </div>
      </section>

      <section className="section card">
        <h2>Equalizer</h2>
        <EQPanel />
      </section>

      <section className="section card">
        <h2>Change password</h2>
        <p className="track-sub">Changing your password signs out all active sessions on every device.</p>
        <form onSubmit={(e) => void savePassword(e)} style={{ maxWidth: 360 }}>
          <div className="field">
            <label className="label" htmlFor="cur-pass">Current password</label>
            <input id="cur-pass" className="input" type="password" required autoComplete="current-password"
              value={currentPassword} onChange={(e) => setCurrentPassword(e.target.value)} />
          </div>
          <div className="field">
            <label className="label" htmlFor="new-pass">New password (min 8 characters)</label>
            <input id="new-pass" className="input" type="password" required minLength={8} maxLength={256} autoComplete="new-password"
              value={newPassword} onChange={(e) => setNewPassword(e.target.value)} />
          </div>
          <button className="btn primary" type="submit">Change password</button>
        </form>
      </section>

      <section className="section card">
        <h2>Active sessions</h2>
        {sessions.loading ? <div className="track-sub">Loading…</div> : (
          <div className="table-scroll">
            <table className="track-list">
              <thead><tr><th>Device</th><th className="hide-mobile">IP</th><th>Last used</th><th><span className="sr-only">Actions</span></th></tr></thead>
              <tbody>
                {(sessions.data?.items ?? []).map((s) => (
                  <tr key={s.id}>
                    <td>{s.device_name}</td>
                    <td className="hide-mobile track-sub">{s.ip}</td>
                    <td className="track-sub">{relativeTime(s.last_used_at)}</td>
                    <td style={{ textAlign: 'right' }}>
                      <button className="btn small danger" onClick={() =>
                        void api.revokeMySession(s.id).then(sessions.reload)}>Revoke</button>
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
