export type Role = 'admin' | 'user';

export interface User {
  id: string;
  username: string;
  display_name: string;
  role: Role;
  is_active: boolean;
  settings: Record<string, unknown> | null;
  created_at: string;
  updated_at: string;
}

export interface Session {
  id: string;
  user_id: string;
  device_name: string;
  user_agent: string;
  ip: string;
  created_at: string;
  last_used_at: string;
  expires_at: string;
  revoked_at?: string;
}

export interface AuthResult {
  access_token: string;
  refresh_token: string;
  token_type: string;
  expires_in: number;
  session_id: string;
  user: User;
}

export interface Track {
  id: string;
  title: string;
  artist: string;
  album: string;
  album_artist: string;
  album_id?: string;
  year?: number;
  genre: string;
  duration_ms: number;
  codec: string;
  format: string;
  bitrate_kbps?: number;
  sample_rate_hz?: number;
  bit_depth?: number;
  channels?: number;
  cover_path?: string;
  added_at: string;
  track_number?: number | null;
  disc_number?: number | null;
  replaygain_track_gain?: number | null;
  replaygain_album_gain?: number | null;
}

/** Raw track row returned inside GET /playlists/{id} (uses track_id rather than id). */
export interface PlaylistTrackEntry {
  position?: number;
  track_id?: string;
  id?: string;
  title: string;
  artist: string;
  album: string;
  album_artist?: string;
  genre?: string;
  duration_ms: number;
  cover_path?: string;
  [key: string]: unknown;
}

export interface Album {
  id: string;
  title: string;
  album_artist: string;
  year?: number;
  genre: string;
  cover_path?: string;
  track_count: number;
}

export interface Artist {
  id: string;
  name: string;
  album_count: number;
  track_count: number;
  cover_path?: string;
}

export interface Page<T> {
  items: T[];
  next_cursor?: string;
}

export interface SearchResult {
  tracks: Track[];
  albums: Album[];
  artists: Artist[];
}

export interface Playlist {
  id: string;
  owner_id: string;
  name: string;
  description: string;
  cover_path?: string;
  is_public: boolean;
  share_token?: string | null;
  created_at: string;
  updated_at: string;
  track_count: number;
}

export type FavoriteType = 'track' | 'album' | 'artist';

export interface Favorite {
  item_type: FavoriteType;
  item_id: string;
  created_at: string;
}

export interface HistoryEntry {
  id: number;
  track_id?: string;
  title: string;
  artist: string;
  played_at: string;
  duration_played_ms: number;
  device: string;
}

export interface TopItem {
  id: string;
  title?: string;
  name?: string;
  artist?: string;
  plays: number;
}

export interface LyricsRecord {
  id: string;
  track_id: string;
  format: 'lrc' | 'elrc' | 'txt';
  content: string;
  source: 'embedded' | 'file' | 'manual';
  language: string;
  updated_at: string;
}

export interface LRCLine {
  time_ms: number;
  text: string;
}

export interface LyricsResponse {
  lyrics: LyricsRecord | null;
  lines: LRCLine[];
}

export interface StreamToken {
  token: string;
  expires_at: string;
  url: string;
}

export interface WSEvent {
  type: string;
  payload?: Record<string, unknown>;
  ts: string;
}

export interface LibraryRoot {
  id: string;
  path: string;
  label: string;
  is_enabled: boolean;
  last_scan_at?: string | null;
  created_at: string;
}

export interface ScanRun {
  id: string;
  root_id?: string | null;
  status: string;
  started_at: string;
  finished_at?: string | null;
  tracks_added: number;
  tracks_updated: number;
  tracks_removed: number;
  errors_count: number;
}

export interface ScanError {
  id: number;
  scan_run_id: string;
  path: string;
  error: string;
  created_at: string;
}

export interface LibraryStats {
  roots: number;
  tracks: number;
  albums: number;
  artists: number;
  missing: number;
  scan_runs: number;
}

export interface AdminDashboardStats {
  server: { started_at: string; uptime_sec: number };
  users: { total: number; active: number; admins: number };
  sessions: { active: number };
  library: LibraryStats;
  storage: { cache_bytes: number };
  realtime: { websocket_clients: number; active_streams: number };
}

export interface AdminTrackInfo {
  id: string;
  library_root_id: string;
  path: string;
  title: string;
  artist: string;
  album: string;
  album_artist: string;
  year?: number | null;
  genre: string;
  duration_ms: number;
  codec: string;
  format: string;
  track_number?: number | null;
  disc_number?: number | null;
  bitrate_kbps?: number | null;
  sample_rate_hz?: number | null;
  bit_depth?: number | null;
  channels?: number | null;
  cover_path?: string;
  scan_status: string;
  added_at: string;
  updated_at: string;
}

export interface AdminLogEntry {
  time: string;
  level: string;
  message: string;
  attrs?: Record<string, unknown>;
}

export interface ApiErrorBody {
  error: { code: string; message: string; details?: unknown };
}

export type ClientPlatformId = 'android' | 'windows' | 'linux';
export type DownloadSource = 'github' | 'local';

export interface ClientDownloadPlatformLinks {
  platform: ClientPlatformId;
  title: string;
  version_label: string;
  github_url: string;
  local_url: string;
  primary_source: DownloadSource;
  hint: string;
}

export interface ClientDownloadsConfig {
  github_releases_url: string;
  platforms: ClientDownloadPlatformLinks[];
  updated_at: string | null;
}

export interface ClientDownloadsUpdateRequest {
  github_releases_url: string;
  platforms: ClientDownloadPlatformLinks[];
}
