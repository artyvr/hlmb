import { useEffect } from 'react';
import { NavLink, useLocation, useNavigate } from 'react-router-dom';
import { useAuth } from '../auth/AuthContext';
import { useTheme } from '../theme/ThemeContext';
import { initials } from '../utils/format';

const mainLinks = [
  { to: '/', label: 'Home', icon: '⌂', end: true },
  { to: '/search', label: 'Search', icon: '⌕' },
  { to: '/library', label: 'Library', icon: '♫' },
];
const collectionLinks = [
  { to: '/playlists', label: 'Playlists', icon: '▤' },
  { to: '/favorites', label: 'Favorites', icon: '♥' },
  { to: '/history', label: 'History', icon: '◷' },
];

type SidebarProps = {
  mobileOpen: boolean;
  onClose: () => void;
};

export function Sidebar({ mobileOpen, onClose }: SidebarProps) {
  const { user, logout } = useAuth();
  const { theme, toggleTheme } = useTheme();
  const navigate = useNavigate();
  const location = useLocation();

  useEffect(() => {
    onClose();
    // Close the mobile drawer when the route changes.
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
      <aside className={`sidebar ${mobileOpen ? 'mobile-open' : ''}`} aria-label="Main navigation">
      <div className="brand">
        <span className="brand-mark">M</span>
        <span>MusicBox</span>
      </div>
      <nav className="nav-section">
        {mainLinks.map((l) => (
          <NavLink key={l.to} to={l.to} end={l.end} className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
            <span className="nav-icon" aria-hidden>{l.icon}</span><span>{l.label}</span>
          </NavLink>
        ))}
      </nav>
      <div className="nav-label">Your music</div>
      <nav className="nav-section">
        {collectionLinks.map((l) => (
          <NavLink key={l.to} to={l.to} className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
            <span className="nav-icon" aria-hidden>{l.icon}</span><span>{l.label}</span>
          </NavLink>
        ))}
      </nav>
      {user?.role === 'admin' && (
        <nav className="nav-section">
          <div className="nav-label">Administration</div>
          <NavLink to="/admin" className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
            <span className="nav-icon" aria-hidden>⚙</span><span>Admin panel</span>
          </NavLink>
        </nav>
      )}
      <div className="sidebar-footer">
        <button className="btn ghost small" onClick={toggleTheme} aria-label="Toggle theme">
          <span className="nav-icon">{theme === 'dark' ? '☀' : '☾'}</span>
          <span>{theme === 'dark' ? 'Light theme' : 'Dark theme'}</span>
        </button>
        <NavLink to="/profile" className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
          <span className="avatar">{initials(user?.display_name || user?.username || 'U')}</span>
          <span className="user-meta">{user?.display_name || user?.username}</span>
        </NavLink>
        <button className="btn ghost small" onClick={() => void logout().then(() => navigate('/login'))}>
          <span className="nav-icon">↪</span><span>Sign out</span>
        </button>
      </div>
      </aside>
    </>
  );
}
