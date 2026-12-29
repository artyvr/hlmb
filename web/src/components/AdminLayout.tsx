import { NavLink, Outlet } from 'react-router-dom';
import { Icon, type IconName } from './Icon';

const links: Array<{ to: string; label: string; icon: IconName; end?: boolean }> = [
  { to: '/admin', label: 'Обзор', icon: 'activity', end: true },
  { to: '/admin/users', label: 'Пользователи', icon: 'users' },
  { to: '/admin/library', label: 'Библиотека', icon: 'folder' },
  { to: '/admin/downloads', label: 'Клиенты и ссылки', icon: 'download' },
  { to: '/admin/logs', label: 'Журналы', icon: 'fileText' },
  { to: '/admin/settings', label: 'Настройки', icon: 'sliders' },
];

export function AdminLayout() {
  return (
    <div className="content">
      <div className="section-header">
        <div style={{ minWidth: 0 }}>
          <div style={{ color: 'var(--accent)', fontSize: 11.5, fontWeight: 700, textTransform: 'uppercase', letterSpacing: '0.08em', marginBottom: 4 }}>Администрирование</div>
          <h1 style={{ marginBottom: 0 }}>Панель управления</h1>
        </div>
      </div>
      <div className="tabs admin-tabs" role="tablist" aria-label="Разделы администрирования">
        {links.map((l) => (
          <NavLink key={l.to} to={l.to} end={l.end} role="tab"
            className={({ isActive }) => `tab ${isActive ? 'active' : ''}`}>
            <Icon name={l.icon} size={15} />
            <span>{l.label}</span>
          </NavLink>
        ))}
      </div>
      <Outlet />
    </div>
  );
}
