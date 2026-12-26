import type { Track, User } from '../api/types';

export const testUser: User = {
  id: '11111111-1111-4111-8111-111111111111',
  username: 'alice',
  display_name: 'Alice',
  role: 'user',
  is_active: true,
  settings: {},
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

export const testTracks: Track[] = [
  {
    id: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',
    title: 'First Song',
    artist: 'Band A',
    album: 'Album One',
    album_id: 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb',
    album_artist: 'Band A',
    genre: 'Rock',
    duration_ms: 180000,
    codec: 'flac',
    format: 'FLAC',
    added_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'cccccccc-cccc-4ccc-8ccc-cccccccccccc',
    title: 'Second Song',
    artist: 'Band B',
    album: 'Album Two',
    album_id: 'dddddddd-dddd-4ddd-8ddd-dddddddddddd',
    album_artist: 'Band B',
    genre: 'Jazz',
    duration_ms: 240000,
    codec: 'mp3',
    format: 'MP3',
    added_at: '2026-01-02T00:00:00Z',
  },
];

export function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}
