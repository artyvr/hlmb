import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { api, tokens } from '../api/client';
import type { Album, Artist } from '../api/types';
import { AuthProvider } from '../auth/AuthContext';
import { PlayerProvider } from '../player/PlayerContext';
import { testTracks, testUser } from '../test/fixtures';
import { FavoritesPage } from './FavoritesPage';

const album: Album = {
  id: 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb',
  title: 'Album One', album_artist: 'Band A', genre: 'Rock', track_count: 1,
};
const artist: Artist = {
  id: 'eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee', name: 'Band A', album_count: 1, track_count: 1,
};

describe('FavoritesPage', () => {
  beforeEach(() => {
    window.localStorage.clear();
    tokens.clear();
    vi.restoreAllMocks();
    tokens.access = 'tok-fav';
    tokens.cachedUser = testUser;
    vi.spyOn(api, 'getMe').mockResolvedValue(testUser);
    vi.spyOn(api, 'listFavorites').mockResolvedValue({
      items: [
        { item_type: 'track', item_id: testTracks[0].id, created_at: '' },
        { item_type: 'album', item_id: album.id, created_at: '' },
        { item_type: 'artist', item_id: artist.id, created_at: '' },
      ],
    });
    vi.spyOn(api, 'getTrack').mockImplementation(async (id) => testTracks.find((t) => t.id === id) ?? testTracks[0]);
    vi.spyOn(api, 'getAlbum').mockResolvedValue({ album, tracks: testTracks });
    vi.spyOn(api, 'getArtist').mockResolvedValue({ artist, albums: [album], tracks: testTracks });
    vi.spyOn(api, 'removeFavorite').mockResolvedValue(undefined);
  });

  it('resolves details for all three tabs and unfavorites per type without losing other tabs', async () => {
    const addListenerSpy = vi.spyOn(window, 'addEventListener');
    const { rerender } = render(
      <MemoryRouter initialEntries={['/favorites']}>
        <AuthProvider>
          <PlayerProvider>
            <FavoritesPage />
          </PlayerProvider>
        </AuthProvider>
      </MemoryRouter>,
    );

    await screen.findByText('Треки (1)');
    expect(screen.getByText('First Song')).toBeInTheDocument();

    const listenersAfterMount = addListenerSpy.mock.calls.filter(([t]) => t === 'musicbox:event').length;
    for (let i = 0; i < 5; i++) {
      rerender(
        <MemoryRouter initialEntries={['/favorites']}>
          <AuthProvider>
            <PlayerProvider>
              <FavoritesPage />
            </PlayerProvider>
          </AuthProvider>
        </MemoryRouter>,
      );
    }
    // Re-renders must NOT accumulate render-body WS subscriptions.
    expect(addListenerSpy.mock.calls.filter(([t]) => t === 'musicbox:event').length).toBe(listenersAfterMount);

    fireEvent.click(screen.getByRole('tab', { name: /Альбомы/ }));
    expect(screen.getAllByRole('link', { name: 'Album One' }).length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole('button', { name: 'Убрать альбом из избранного: Album One' }));
    await waitFor(() => expect(api.removeFavorite).toHaveBeenCalledWith('album', album.id));

    fireEvent.click(screen.getByRole('tab', { name: /Исполнители/ }));
    expect(screen.getAllByRole('link', { name: 'Band A' }).length).toBeGreaterThan(0);
  });
});
