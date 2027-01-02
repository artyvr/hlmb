import '../config.dart';

abstract final class Json {
  static Map<String, dynamic> asMap(dynamic value) {
    if (value is Map<String, dynamic>) return value;
    if (value is Map) return Map<String, dynamic>.from(value);
    return <String, dynamic>{};
  }

  static List<Map<String, dynamic>> asList(dynamic value) => value is List
      ? value.whereType<Map>().map((m) => Map<String, dynamic>.from(m)).toList()
      : <Map<String, dynamic>>[];

  static String str(Map<String, dynamic> m, String key,
      [String fallback = '']) {
    final v = m[key];
    return v is String ? v : fallback;
  }

  static int integer(Map<String, dynamic> m, String key, [int fallback = 0]) {
    final v = m[key];
    if (v is int) return v;
    if (v is num) return v.toInt();
    if (v is String) return int.tryParse(v) ?? fallback;
    return fallback;
  }

  static bool boolVal(Map<String, dynamic> m, String key,
      [bool fallback = false]) {
    final v = m[key];
    return v is bool ? v : fallback;
  }

  static int? nullableInteger(Map<String, dynamic> m, String key) {
    final v = m[key];
    if (v == null) return null;
    if (v is int) return v;
    if (v is num) return v.toInt();
    return null;
  }

  static double? nullableDouble(Map<String, dynamic> m, String key) {
    final v = m[key];
    if (v == null) return null;
    if (v is num) return v.toDouble();
    if (v is String) return double.tryParse(v);
    return null;
  }

  static String? nullableStr(Map<String, dynamic> m, String key) {
    final v = m[key];
    return v is String ? v : null;
  }
}

class User {
  const User({
    required this.id,
    required this.username,
    required this.displayName,
    required this.role,
    required this.isActive,
    this.settings,
    this.createdAt,
    this.updatedAt,
  });

  factory User.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return User(
      id: Json.str(m, 'id'),
      username: Json.str(m, 'username'),
      displayName: Json.str(m, 'display_name'),
      role: Json.str(m, 'role', 'user'),
      isActive: Json.boolVal(m, 'is_active', true),
      settings: m['settings'] is Map
          ? Map<String, dynamic>.from(m['settings'] as Map)
          : null,
      createdAt: Json.nullableStr(m, 'created_at'),
      updatedAt: Json.nullableStr(m, 'updated_at'),
    );
  }

  final String id;
  final String username;
  final String displayName;
  final String role;
  final bool isActive;
  final Map<String, dynamic>? settings;
  final String? createdAt;
  final String? updatedAt;

  bool get isAdmin => role == 'admin';
  String get label => displayName.isEmpty ? username : displayName;
}

class AuthResult {
  const AuthResult({
    required this.accessToken,
    required this.refreshToken,
    required this.expiresIn,
    required this.sessionId,
    required this.user,
  });

  factory AuthResult.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return AuthResult(
      accessToken: Json.str(m, 'access_token'),
      refreshToken: Json.str(m, 'refresh_token'),
      expiresIn: Json.integer(m, 'expires_in'),
      sessionId: Json.str(m, 'session_id'),
      user: User.fromJson(m['user']),
    );
  }

  final String accessToken;
  final String refreshToken;
  final int expiresIn;
  final String sessionId;
  final User user;
}

class Track {
  const Track({
    required this.id,
    required this.title,
    required this.artist,
    required this.album,
    required this.albumArtist,
    this.albumId,
    this.year,
    this.genre = '',
    this.durationMs = 0,
    this.codec = '',
    this.format = '',
    this.bitrateKbps,
    this.coverPath,
    this.addedAt,
    this.replaygainTrackGain,
    this.replaygainAlbumGain,
  });

  factory Track.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return Track(
      id: Json.str(m, 'id', Json.str(m, 'track_id')),
      title: Json.str(m, 'title', 'Без названия'),
      artist: Json.str(m, 'artist', 'Неизвестный исполнитель'),
      album: Json.str(m, 'album'),
      albumArtist: Json.str(m, 'album_artist'),
      albumId: Json.nullableStr(m, 'album_id'),
      year: Json.nullableInteger(m, 'year'),
      genre: Json.str(m, 'genre'),
      durationMs: Json.integer(m, 'duration_ms'),
      codec: Json.str(m, 'codec'),
      format: Json.str(m, 'format'),
      bitrateKbps: Json.nullableInteger(m, 'bitrate_kbps'),
      coverPath: Json.nullableStr(m, 'cover_path'),
      addedAt: Json.nullableStr(m, 'added_at'),
      replaygainTrackGain: Json.nullableDouble(m, 'replaygain_track_gain'),
      replaygainAlbumGain: Json.nullableDouble(m, 'replaygain_album_gain'),
    );
  }

  final String id;
  final String title;
  final String artist;
  final String album;
  final String albumArtist;
  final String? albumId;
  final int? year;
  final String genre;
  final int durationMs;
  final String codec;
  final String format;
  final int? bitrateKbps;
  final String? coverPath;
  final String? addedAt;
  final double? replaygainTrackGain;
  final double? replaygainAlbumGain;

  Map<String, dynamic> toJson() => {
        'id': id,
        'title': title,
        'artist': artist,
        'album': album,
        'album_artist': albumArtist,
        if (albumId != null) 'album_id': albumId,
        if (year != null) 'year': year,
        'genre': genre,
        'duration_ms': durationMs,
        'codec': codec,
        'format': format,
        if (bitrateKbps != null) 'bitrate_kbps': bitrateKbps,
        if (coverPath != null) 'cover_path': coverPath,
        if (addedAt != null) 'added_at': addedAt,
        if (replaygainTrackGain != null)
          'replaygain_track_gain': replaygainTrackGain,
        if (replaygainAlbumGain != null)
          'replaygain_album_gain': replaygainAlbumGain,
      };

  String subtitle() => [artist, album, year?.toString()]
      .where((s) => s != null && s.isNotEmpty)
      .join(' · ');
  String displayTitle() => title.isEmpty ? 'Без названия' : title;
}

class Album {
  const Album({
    required this.id,
    required this.title,
    required this.albumArtist,
    this.year,
    this.genre = '',
    this.coverPath,
    this.trackCount = 0,
  });

  factory Album.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return Album(
      id: Json.str(m, 'id'),
      title: Json.str(m, 'title', 'Без названия'),
      albumArtist: Json.str(m, 'album_artist'),
      year: Json.nullableInteger(m, 'year'),
      genre: Json.str(m, 'genre'),
      coverPath: Json.nullableStr(m, 'cover_path'),
      trackCount: Json.integer(m, 'track_count'),
    );
  }

  final String id;
  final String title;
  final String albumArtist;
  final int? year;
  final String genre;
  final String? coverPath;
  final int trackCount;
}

class Artist {
  const Artist({
    required this.id,
    required this.name,
    this.albumCount = 0,
    this.trackCount = 0,
    this.coverPath,
  });

  factory Artist.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return Artist(
      id: Json.str(m, 'id'),
      name: Json.str(m, 'name', 'Неизвестный исполнитель'),
      albumCount: Json.integer(m, 'album_count'),
      trackCount: Json.integer(m, 'track_count'),
      coverPath: Json.nullableStr(m, 'cover_path'),
    );
  }

  final String id;
  final String name;
  final int albumCount;
  final int trackCount;
  final String? coverPath;
}

class Page<T> {
  const Page({required this.items, this.nextCursor});

  final List<T> items;
  final String? nextCursor;
}

class SearchResult {
  const SearchResult(
      {required this.tracks, required this.albums, required this.artists});

  factory SearchResult.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return SearchResult(
      tracks: Json.asList(m['tracks']).map(Track.fromJson).toList(),
      albums: Json.asList(m['albums']).map(Album.fromJson).toList(),
      artists: Json.asList(m['artists']).map(Artist.fromJson).toList(),
    );
  }

  final List<Track> tracks;
  final List<Album> albums;
  final List<Artist> artists;
}

class Playlist {
  const Playlist({
    required this.id,
    required this.ownerId,
    required this.name,
    this.description = '',
    this.coverPath,
    this.isPublic = false,
    this.shareToken,
    this.trackCount = 0,
  });

  factory Playlist.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return Playlist(
      id: Json.str(m, 'id'),
      ownerId: Json.str(m, 'owner_id'),
      name: Json.str(m, 'name'),
      description: Json.str(m, 'description'),
      coverPath: Json.nullableStr(m, 'cover_path'),
      isPublic: Json.boolVal(m, 'is_public'),
      shareToken: Json.nullableStr(m, 'share_token'),
      trackCount: Json.integer(m, 'track_count'),
    );
  }

  final String id;
  final String ownerId;
  final String name;
  final String description;
  final String? coverPath;
  final bool isPublic;
  final String? shareToken;
  final int trackCount;
}

class Favorite {
  const Favorite(
      {required this.itemType, required this.itemId, this.createdAt});

  factory Favorite.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return Favorite(
      itemType: Json.str(m, 'item_type'),
      itemId: Json.str(m, 'item_id'),
      createdAt: Json.nullableStr(m, 'created_at'),
    );
  }

  final String itemType;
  final String itemId;
  final String? createdAt;
}

class HistoryEntry {
  const HistoryEntry({
    required this.id,
    this.trackId,
    required this.title,
    required this.artist,
    required this.playedAt,
    this.durationPlayedMs = 0,
    this.device = '',
  });

  factory HistoryEntry.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return HistoryEntry(
      id: Json.integer(m, 'id'),
      trackId: Json.nullableStr(m, 'track_id'),
      title: Json.str(m, 'title'),
      artist: Json.str(m, 'artist'),
      playedAt: Json.str(m, 'played_at'),
      durationPlayedMs: Json.integer(m, 'duration_played_ms'),
      device: Json.str(m, 'device'),
    );
  }

  final int id;
  final String? trackId;
  final String title;
  final String artist;
  final String playedAt;
  final int durationPlayedMs;
  final String device;
}

class LrcLine {
  const LrcLine({required this.timeMs, required this.text});
  final int timeMs;
  final String text;
}

class LyricsResponse {
  const LyricsResponse(
      {this.content, this.format, this.source, this.lines = const []});

  factory LyricsResponse.fromJson(dynamic value) {
    final m = Json.asMap(value);
    final lyrics = Json.asMap(m['lyrics']);
    final lines = Json.asList(m['lines'])
        .map((line) => LrcLine(
              timeMs: Json.integer(line, 'time_ms'),
              text: Json.str(line, 'text'),
            ))
        .toList();
    return LyricsResponse(
      content: lyrics.isEmpty
          ? Json.nullableStr(m, 'content')
          : Json.nullableStr(lyrics, 'content'),
      format: lyrics.isEmpty ? null : Json.nullableStr(lyrics, 'format'),
      source: lyrics.isEmpty ? null : Json.nullableStr(lyrics, 'source'),
      lines: lines,
    );
  }

  final String? content;
  final String? format;
  final String? source;
  final List<LrcLine> lines;
}

class StreamToken {
  const StreamToken(
      {required this.token,
      required this.expiresAt,
      required this.url,
      this.expiresIn});

  factory StreamToken.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return StreamToken(
      token: Json.str(m, 'token'),
      expiresAt: Json.str(m, 'expires_at'),
      url: Json.str(m, 'url'),
      expiresIn:
          m['expires_in'] is num ? (m['expires_in'] as num).toInt() : null,
    );
  }

  final String token;
  final String expiresAt;
  final String url;
  final int? expiresIn;

  DateTime? get expiresAtDate {
    final parsed = DateTime.tryParse(expiresAt);
    if (parsed != null) return parsed.toUtc();
    return null;
  }
}

class WsEvent {
  const WsEvent({required this.type, this.payload, this.ts = ''});

  factory WsEvent.fromJson(dynamic value) {
    final m = Json.asMap(value);
    return WsEvent(
      type: Json.str(m, 'type'),
      payload: m['payload'] is Map
          ? Map<String, dynamic>.from(m['payload'] as Map)
          : null,
      ts: Json.str(m, 'ts'),
    );
  }

  final String type;
  final Map<String, dynamic>? payload;
  final String ts;
}

/// Parses standard LRC timestamps (including multiple stamps per line).
List<LrcLine> parseLrc(String content) {
  final stamp = RegExp(r'\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]');
  final lines = <LrcLine>[];
  for (final raw in content.split(RegExp(r'\r?\n'))) {
    final matches = stamp.allMatches(raw).toList();
    if (matches.isEmpty) continue;
    final text = raw.replaceAll(stamp, '').trim();
    for (final m in matches) {
      final fraction = m.group(3) == null
          ? 0
          : int.parse(('${m.group(3)!}000').substring(0, 3));
      final ms = (int.parse(m.group(1)!) * 60 + int.parse(m.group(2)!)) * 1000 +
          fraction;
      lines.add(LrcLine(timeMs: ms, text: text));
    }
  }
  lines.sort((a, b) => a.timeMs.compareTo(b.timeMs));
  return lines;
}

String formatDuration(int ms) {
  if (ms <= 0) return '0:00';
  final total = ms ~/ 1000;
  final hours = total ~/ 3600;
  final minutes = (total % 3600) ~/ 60;
  final seconds = total % 60;
  final mm = minutes.toString().padLeft(hours > 0 ? 2 : 1, '0');
  final ss = seconds.toString().padLeft(2, '0');
  if (hours > 0) {
    return '$hours:$mm:$ss';
  }
  return '$minutes:$ss';
}

String coverUrl(AppConfig config, String? coverPath, {String? size}) =>
    config.coverUrl(coverPath, size: size);
