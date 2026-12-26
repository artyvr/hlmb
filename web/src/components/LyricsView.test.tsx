import { useState } from 'react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { LyricsView } from './LyricsView';
import type { LyricsResponse, Track } from '../api/types';

const holder = vi.hoisted(() => ({ player: null as unknown as Record<string, unknown> }));

vi.mock('../player/PlayerContext', () => ({
  usePlayer: () => holder.player,
}));

const track: Track = {
  id: 't1', title: 'Solar Flare', artist: 'A', album: 'B', album_artist: 'A',
  genre: 'Rock', duration_ms: 75000, codec: 'mp3', format: 'mp3', added_at: new Date().toISOString(),
} as Track;

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn();
});

afterEach(() => cleanup());

function Harness({ saveImpl }: { saveImpl: (content: string) => Promise<void> }) {
  const [lyrics, setLyrics] = useState<LyricsResponse>({
    lyrics: { id: 'l1', track_id: 't1', format: 'lrc', content: '[00:00.00]Old line', source: 'manual', language: '', updated_at: '' },
    lines: [{ time_ms: 0, text: 'Old line' }],
  });
  holder.player = {
    currentTrack: track,
    lyrics,
    lyricsFontSize: 18,
    setLyricsFontSize: vi.fn(),
    activeLyricLine: () => 0,
    seek: vi.fn(),
    saveLyrics: async (_id: string, content: string) => {
      await saveImpl(content);
      setLyrics({
        lyrics: { id: 'l1', track_id: 't1', format: 'lrc', content, source: 'manual', language: '', updated_at: '' },
        lines: content.split('\n').map((_, i) => ({ time_ms: i * 1000, text: content.split('\n')[i].replace(/^\[[^\]]+\]/, '') })),
      });
    },
  };
  return <LyricsView />;
}

describe('LyricsView save flow', () => {
  it('keeps Lyrics saved status after lyrics state updates and does not wipe draft mid-edit', async () => {
    const saveImpl = vi.fn(async () => undefined);
    render(<Harness saveImpl={saveImpl} />);
    fireEvent.click(screen.getByRole('button', { name: 'Изменить' }));
    const editor = screen.getByLabelText(/Текст песни LRC/) as HTMLTextAreaElement;
    fireEvent.change(editor, { target: { value: '[00:00.00]Brand new line' } });
    expect(editor.value).toBe('[00:00.00]Brand new line');
    fireEvent.click(screen.getByRole('button', { name: 'Сохранить текст' }));
    await screen.findByText('Текст песни сохранён');
    expect(saveImpl).toHaveBeenCalledWith('[00:00.00]Brand new line');
    await screen.findByText('Brand new line');
    // Effect that syncs draft after content change must NOT clear status.
    await waitFor(() => expect(screen.getByText('Текст песни сохранён')).toBeTruthy());
    expect(screen.getByRole('status').textContent).toBe('Текст песни сохранён');
  });

  it('renders save failures in an error alert instead of a success banner', async () => {
    render(<Harness saveImpl={async () => { throw new Error('content is required'); }} />);
    fireEvent.click(screen.getByRole('button', { name: 'Изменить' }));
    fireEvent.click(screen.getByRole('button', { name: 'Сохранить текст' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('content is required');
    expect(screen.queryByText('Текст песни сохранён')).toBeNull();
  });
});
