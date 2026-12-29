import { useState } from 'react';
import { BrowserRouter, Link, Navigate, Route, Routes } from 'react-router-dom';
import { AuthProvider, useAuth } from './auth/AuthContext';
import { RequireAdmin } from './auth/RequireAdmin';
import { RequireAuth } from './auth/RequireAuth';
import { AdminLayout } from './components/AdminLayout';
import { BottomPlayer, type FullscreenTab } from './components/BottomPlayer';
import { FullscreenPlayer } from './components/FullscreenPlayer';
import { Icon } from './components/Icon';
import { Sidebar } from './components/Sidebar';
import { PlayerProvider } from './player/PlayerContext';
import { AlbumDetailPage } from './pages/AlbumDetailPage';
import { ArtistDetailPage } from './pages/ArtistDetailPage';
import { DownloadsPage } from './pages/DownloadsPage';
import { FavoritesPage } from './pages/FavoritesPage';
import { HistoryPage } from './pages/HistoryPage';
import { HomePage } from './pages/HomePage';
import { LibraryPage } from './pages/LibraryPage';
import { LoginPage } from './pages/LoginPage';
import { PlaylistDetailPage } from './pages/PlaylistDetailPage';
import { PlaylistsPage } from './pages/PlaylistsPage';
import { ProfileSettingsPage } from './pages/ProfileSettingsPage';
import { SearchPage } from './pages/SearchPage';
import { AdminDashboardPage } from './pages/admin/AdminDashboardPage';
import { AdminDownloadsPage } from './pages/admin/AdminDownloadsPage';
import { AdminLibraryPage } from './pages/admin/AdminLibraryPage';
import { AdminLogsPage } from './pages/admin/AdminLogsPage';
import { AdminSettingsPage } from './pages/admin/AdminSettingsPage';
import { AdminUsersPage } from './pages/admin/AdminUsersPage';
import { ThemeProvider } from './theme/ThemeContext';
import { useEvents } from './ws/useEvents';

function Shell() {
  const { user, loading } = useAuth();
  const [fullscreen, setFullscreen] = useState(false);
  const [fullscreenTab, setFullscreenTab] = useState<FullscreenTab>('now');
  const [mobileNavOpen, setMobileNavOpen] = useState(false);

  useEvents(Boolean(user?.id));

  const openFullscreen = (tab: FullscreenTab) => {
    setFullscreenTab(tab);
    setFullscreen(true);
  };

  if (loading) return <div className="center-state">Загрузка…</div>;

  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="*" element={
        <RequireAuth>
          <div className="app-shell">
            <Sidebar mobileOpen={mobileNavOpen} onClose={() => setMobileNavOpen(false)} />
            <div className="main-area">
              <header className="topbar">
                <button
                  className="btn ghost small mobile-menu-btn"
                  onClick={() => setMobileNavOpen((v) => !v)}
                  aria-label="Переключить меню"
                  title="Меню"
                  aria-expanded={mobileNavOpen}
                >
                  <Icon name="menu" size={20} />
                </button>
                <Link to="/search" className="topbar-search" aria-label="Перейти к поиску">
                  <Icon name="search" size={16} />
                  <span>Поиск по медиатеке…</span>
                </Link>
                <div className="spacer" />
                <Link to="/profile" className="pill topbar-user" title="Профиль и настройки">{user?.display_name || user?.username}</Link>
              </header>
              <Routes>
                <Route path="/" element={<HomePage />} />
                <Route path="/search" element={<SearchPage />} />
                <Route path="/library" element={<LibraryPage />} />
                <Route path="/albums/:id" element={<AlbumDetailPage />} />
                <Route path="/artists/:id" element={<ArtistDetailPage />} />
                <Route path="/playlists" element={<PlaylistsPage />} />
                <Route path="/playlists/:id" element={<PlaylistDetailPage />} />
                <Route path="/favorites" element={<FavoritesPage />} />
                <Route path="/history" element={<HistoryPage />} />
                <Route path="/profile" element={<ProfileSettingsPage onOpenEQ={() => openFullscreen('eq')} />} />
                <Route path="/downloads" element={<DownloadsPage />} />
                <Route path="/admin" element={<RequireAdmin><AdminLayout /></RequireAdmin>}>
                  <Route index element={<AdminDashboardPage />} />
                  <Route path="users" element={<AdminUsersPage />} />
                  <Route path="library" element={<AdminLibraryPage />} />
                  <Route path="downloads" element={<AdminDownloadsPage />} />
                  <Route path="logs" element={<AdminLogsPage />} />
                  <Route path="settings" element={<AdminSettingsPage />} />
                </Route>
                <Route path="*" element={<Navigate to="/" replace />} />
              </Routes>
            </div>
            <BottomPlayer onOpenFullscreen={openFullscreen} />
            {fullscreen && (
              <FullscreenPlayer tab={fullscreenTab} onClose={() => setFullscreen(false)} />
            )}
          </div>
        </RequireAuth>
      } />
    </Routes>
  );
}

export default function App() {
  return (
    <BrowserRouter>
      <AuthProvider>
        <ThemeProvider>
          <PlayerProvider>
            <Shell />
          </PlayerProvider>
        </ThemeProvider>
      </AuthProvider>
    </BrowserRouter>
  );
}
