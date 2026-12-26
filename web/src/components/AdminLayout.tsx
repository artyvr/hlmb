import { NavLink, Outlet } from 'react-router-dom';

const links = [
  { to: '/admin', label: 'Dashboard', end: true },
  { to: '/admin/users', label: 'Users' },
  { to: '/admin/library', label: 'Library' },
  { to: '/admin/logs', label: 'Logs' },
  { to: '/admin/settings', label: 'Settings' },
];

export function AdminLayout() {
  return (
    <div className="content">
      <div className="section-header">
        <div>
          <div className="eyebrow" style={{ color: 'var(--accent)', fontSize: 12, fontWeight: 700, textTransform: 'uppercase', letterSpacing: '0.08em' }}>Administration</div>
          <h1 style={{ marginBottom: 0 }}>Control panel</h1>
        </div>
      </div>
      <div className="tabs admin-tabs" role="tablist" aria-label="Admin sections">
        {links.map((l) => (
          <NavLink key={l.to} to={l.to} end={l.end} role="tab"
            className={({ isActive }) => `tab ${isActive ? 'active' : ''}`}>
            {l.label}
          </NavLink>
        ))}
      </div>
      <Outlet />
    </div>
  );
}
