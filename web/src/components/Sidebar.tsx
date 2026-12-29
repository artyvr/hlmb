import { useEffect } from 'react';
import { NavLink, useLocation, useNavigate } from 'react-router-dom';
import { useAuth } from '../auth/AuthContext';
import { useTheme } from '../theme/ThemeContext';
import { initials } from '../utils/format';
import { Icon, LogoMark, type IconName } from './Icon';

const mainLinks: Array<{ to: string; label: string; icon: IconName; end?: boolean }> = [
  { to: '/', label: 'Главная', icon: 'home', end: true },
  { to: '/search', label: 'Поиск', icon: 'search' },
  { to: '/library', label: 'Медиатека', icon: 'library' },
  { to: '/downloads', label: 'Скачать клиенты', icon: 'download' },
];
const collectionLinks: Array<{ to: string; label: string; icon: IconName }> = [
  { to: '/playlists', label: 'Плейлисты', icon: 'listMusic' },
  { to: '/favorites', label: 'Избранное', icon: 'heart' },
  { to: '/history', label: 'История', icon: 'history' },
];

type SidebarProps = {
  mobileOpen: boolean;
  onClose: () => void;
};

export function Sidebar({ mobileOpen, onClose }: SidebarProps) {
  const { user, logout } = useAuth();
  const { isDark, toggleTheme } = useTheme();
  const navigate = useNavigate();
  const location = useLocation();

  useEffect(() => {
    onClose();
    // Close mobile drawer on route change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [location.pathname]);

  useEffect(() => {
    if (!mobileOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [mobileOpen, onClose]);

  return (
    <>
      {mobileOpen && <div className="mobile-nav-backdrop" onClick={onClose} aria-hidden />}
      <aside className={`sidebar ${mobileOpen ? 'mobile-open' : ''}`} aria-label="Основная навигация">
        <NavLink to="/" className="brand" onClick={onClose} aria-label="MusicBox — на главную">
          <LogoMark size={34} />
          <span>MusicBox</span>
        </NavLink>

        <nav className="nav-section" aria-label="Основные разделы">
          {mainLinks.map((l) => (
            <NavLink key={l.to} to={l.to} end={l.end} className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`} title={l.label}>
              <span className="nav-icon"><Icon name={l.icon} size={19} /></span>
              <span>{l.label}</span>
            </NavLink>
          ))}
        </nav>

        <div className="nav-label">Моя музыка</div>
        <nav className="nav-section" aria-label="Моя музыка">
          {collectionLinks.map((l) => (
            <NavLink key={l.to} to={l.to} className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`} title={l.label}>
              <span className="nav-icon"><Icon name={l.icon} size={19} /></span>
              <span>{l.label}</span>
            </NavLink>
          ))}
        </nav>

        {user?.role === 'admin' && (
          <nav className="nav-section" aria-label="Администрирование">
            <div className="nav-label">Администрирование</div>
            <NavLink to="/admin" className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`} title="Панель управления">
              <span className="nav-icon"><Icon name="shield" size={19} /></span>
              <span>Панель управления</span>
            </NavLink>
          </nav>
        )}

        <div className="sidebar-footer">
          <button className="btn ghost small" onClick={toggleTheme} aria-label="Переключить светлую и тёмную тему" title={isDark ? 'Светлая тема (Catppuccin Latte)' : 'Тёмная тема (Catppuccin Mocha)'}>
            <span className="nav-icon"><Icon name={isDark ? 'sun' : 'moon'} size={17} /></span>
            <span>{isDark ? 'Светлая тема' : 'Тёмная тема'}</span>
          </button>

          <NavLink to="/profile" className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`} title="Профиль и настройки" aria-label="Профиль и настройки">
            <span className="avatar">{initials(user?.display_name || user?.username || 'П')}</span>
            <span className="user-meta">{user?.display_name || user?.username}</span>
          </NavLink>

          <button className="btn ghost small" onClick={() => void logout().then(() => navigate('/login'))} title="Выйти из аккаунта" aria-label="Выйти из аккаунта">
            <span className="nav-icon"><Icon name="logOut" size={17} /></span>
            <span>Выйти</span>
          </button>
        </div>
      </aside>
    </>
  );
}
