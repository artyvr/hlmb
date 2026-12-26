import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from '../api/client';
import { AuthProvider } from '../auth/AuthContext';
import { PlayerProvider } from '../player/PlayerContext';
import { testTracks } from '../test/fixtures';
import { SearchPage } from './SearchPage';

function renderSearch() {
  return render(
    <MemoryRouter initialEntries={['/search']}>
      <AuthProvider>
        <PlayerProvider>
          <SearchPage />
        </PlayerProvider>
      </AuthProvider>
    </MemoryRouter>,
  );
}

describe('search UI', () => {
  beforeEach(() => {
    window.localStorage.clear();
    vi.restoreAllMocks();
    vi.spyOn(api, 'listFavorites').mockResolvedValue({ items: [] });
    vi.spyOn(api, 'search').mockResolvedValue({
      tracks: testTracks,
      albums: [{
        id: 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb',
        title: 'Album One', album_artist: 'Band A', genre: 'Rock', track_count: 1,
      }],
      artists: [{ id: 'eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee', name: 'Band A', album_count: 1, track_count: 2 }],
    });
  });

  it('queries the catalog and filters results by category', async () => {
    const user = userEvent.setup();
    renderSearch();

    await user.type(screen.getByLabelText('Поиск по медиатеке'), 'Band');
    await waitFor(() => expect(api.search).toHaveBeenCalledWith('Band', 30, expect.anything()));
    await screen.findByText('Треки (2)');
    expect(screen.getByText('First Song')).toBeInTheDocument();
    expect(screen.getAllByRole('link', { name: 'Album One' }).length).toBeGreaterThan(0);
    expect(screen.getAllByRole('link', { name: 'Band A' }).length).toBeGreaterThan(0);

    await user.click(screen.getByRole('tab', { name: 'Альбомы' }));
    expect(screen.queryByText('Треки (2)')).not.toBeInTheDocument();
    expect(screen.getAllByRole('link', { name: 'Album One' }).length).toBeGreaterThan(0);

    await user.click(screen.getByRole('tab', { name: 'Исполнители' }));
    expect(screen.getAllByRole('link', { name: 'Band A' }).length).toBeGreaterThan(0);
    expect(screen.queryAllByRole('link', { name: 'Album One' })).toHaveLength(0);

    // Clear button resets query and results.
    await user.click(screen.getByRole('button', { name: 'Очистить поиск' }));
    expect((screen.getByLabelText('Поиск по медиатеке') as HTMLInputElement).value).toBe('');
    expect(screen.getByText('Введите запрос, чтобы найти музыку в вашей медиатеке.')).toBeInTheDocument();
  });

  it('prevents slow earlier responses from overwriting newer search results (race protection)', async () => {
    let resolveSlow!: (v: unknown) => void;
    vi.mocked(api.search).mockImplementation((q: string) => {
      if (q === 'SlowQuery') {
        return new Promise((resolve) => { resolveSlow = resolve as (v: unknown) => void; });
      }
      return Promise.resolve({
        tracks: [{ ...testTracks[0], title: 'Fresh Fast Result' }],
        albums: [], artists: [],
      });
    });

    renderSearch();
    const input = screen.getByLabelText('Поиск по медиатеке');

    fireEvent.change(input, { target: { value: 'SlowQuery' } });
    await waitFor(() => expect(api.search).toHaveBeenCalledWith('SlowQuery', 30, expect.anything()));

    fireEvent.change(input, { target: { value: 'FastQuery' } });
    await screen.findByText('Fresh Fast Result');
    await screen.findByText('Треки (1)');

    // Now let the earlier slow response arrive late.
    await act(async () => {
      resolveSlow({ tracks: [{ ...testTracks[1], title: 'Stale Slow Result' }], albums: [], artists: [] });
      await Promise.resolve();
    });
    expect(screen.getByText('Fresh Fast Result')).toBeInTheDocument();
    expect(screen.queryByText('Stale Slow Result')).not.toBeInTheDocument();
  });

  it('trims whitespace before querying and enforces max 200 characters', async () => {
    renderSearch();
    const input = screen.getByLabelText('Поиск по медиатеке') as HTMLInputElement;
    expect(input.maxLength).toBe(200);

    fireEvent.change(input, { target: { value: '   Solar Flare   ' } });
    await waitFor(() => expect(api.search).toHaveBeenCalledWith('Solar Flare', 30, expect.anything()));
  });
});
