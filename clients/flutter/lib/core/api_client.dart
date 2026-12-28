import 'dart:async';
import 'dart:convert';

import 'package:http/http.dart' as http;

import '../config.dart';
import 'i18n.dart';
import 'models.dart';
import 'token_storage.dart';

class ApiError implements Exception {
  const ApiError(this.status, this.code, this.message);

  final int status;
  final String code;
  final String message;

  bool get isTransient => status == 0 || status == 429 || status >= 500;

  @override
  String toString() => message;
}

class _CachedStreamToken {
  const _CachedStreamToken(
      {required this.token, required this.issuedAt, required this.expiresAt});

  final String token;
  final DateTime issuedAt;
  final DateTime expiresAt;

  bool isFresh(DateTime now) {
    final ttl = expiresAt.difference(issuedAt);
    final margin = ttl <= Duration.zero
        ? Duration.zero
        : (ttl ~/ 4) < const Duration(seconds: 30)
            ? (ttl ~/ 4)
            : const Duration(seconds: 30);
    return now.isBefore(expiresAt.subtract(margin));
  }
}

/// REST client for `/api/v1` with single-flight refresh-token rotation on 401.
///
/// Token lifecycle rules:
/// - Only authenticated requests (`auth: true`) participate in token refresh.
/// - Failed `login`/`register` (`auth: false`) never clear stored tokens.
/// - Stored tokens are cleared ONLY on explicit `logout`/`switchServer`/
///   `clearSession`, or when `/auth/refresh` rejects the refresh token with
///   401/403 (and the stored refresh token is still the one that failed).
/// - Transient refresh failures (network error, timeout, 429, 5xx) NEVER clear
///   tokens and are surfaced as non-401 [ApiError]s so callers do not log out.
class ApiClient {
  ApiClient({
    required this.config,
    http.Client? httpClient,
    TokenStorage? tokens,
    this.timeout = const Duration(seconds: 20),
    DateTime Function()? clock,
  })  : _client = httpClient ?? http.Client(),
        tokens = tokens ?? TokenStorage(),
        _clock = clock ?? (() => DateTime.now());

  final AppConfig config;
  final http.Client _client;
  final TokenStorage tokens;
  final Duration timeout;
  final DateTime Function() _clock;

  Future<AuthResult?>? _refreshInFlight;
  int _sessionEpoch = 0;
  bool _disposed = false;
  final Map<String, _CachedStreamToken> _streamTokenCache = {};
  final StreamController<void> _sessionEndedController =
      StreamController<void>.broadcast(sync: true);

  String get apiV1 => config.apiV1;

  /// Monotonically increasing epoch identifying the active login/session/server.
  /// Incremented on server switch, login, logout, and session invalidation.
  int get sessionEpoch => _sessionEpoch;

  /// Emits when the active session ends (logout, server switch, refresh token
  /// rejected by server) so playback and WebSocket controllers can tear down.
  Stream<void> get onSessionEnded => _sessionEndedController.stream;

  /// Switch the active server at runtime (LAN/offline friendly).
  /// Invalidates old tokens, stream-token cache, and in-flight refreshes.
  Future<void> switchServer(String base) async {
    final trimmed = base.trim().replaceFirst(RegExp(r'/+$'), '');
    _sessionEpoch++;
    _streamTokenCache.clear();
    _refreshInFlight = null;
    config.apiBase = trimmed.isEmpty ? AppConfig.defaults.apiBase : trimmed;
    await tokens.clear();
    _emitSessionEnded();
  }

  Future<Map<String, String>> _headers({
    bool auth = true,
    String? contentType,
    String? overrideAccess,
  }) async {
    final headers = <String, String>{};
    if (auth) {
      final access = overrideAccess ?? await tokens.readAccess();
      if (access != null && access.isNotEmpty) {
        headers['Authorization'] = 'Bearer $access';
      }
    }
    if (contentType != null) headers['Content-Type'] = contentType;
    return headers;
  }

  Future<http.Response> _rawSend(
    String method,
    Uri uri,
    Map<String, String> headers,
    String payload,
  ) async {
    final req = http.Request(method, uri)..headers.addAll(headers);
    if (payload.isNotEmpty || (method != 'GET' && method != 'HEAD')) {
      req.bodyBytes = utf8.encode(payload);
    }
    try {
      final streamed = await _client.send(req).timeout(timeout);
      return await http.Response.fromStream(streamed).timeout(timeout);
    } on TimeoutException {
      throw const ApiError(0, 'timeout',
          'Превышено время ожидания ответа. Проверьте адрес сервера и сетевое соединение.');
    } on http.ClientException {
      throw ApiError(0, 'network_error', localizeApiMessage('network_error', 0));
    }
  }

  Future<http.Response> _send(
    String method,
    String path, {
    Object? body,
    String? rawBody,
    String? contentType,
    bool auth = true,
  }) async {
    final contentTypeHeader =
        contentType ?? (body != null ? 'application/json' : null);
    // Snapshot both payload and token so retries are byte-identical and token
    // comparisons detect concurrent logins/logouts safely.
    final payload = rawBody ?? (body != null ? jsonEncode(body) : '');
    final uri = Uri.parse('$apiV1$path');
    final initialAccess = auth ? await tokens.readAccess() : null;
    final headers = await _headers(
        auth: auth,
        contentType: contentTypeHeader,
        overrideAccess: initialAccess);
    var response = await _rawSend(method, uri, headers, payload);

    if (response.statusCode == 401 && auth) {
      final rt = await tokens.readRefresh();
      if (rt != null && rt.isNotEmpty) {
        AuthResult? refreshed;
        try {
          refreshed = await refresh();
        } on ApiError catch (e) {
          // Transient refresh failure must never be mistaken for invalid session:
          // do not surface 401 and do not clear tokens.
          final status = (e.status == 401 || e.status == 403)
              ? 401
              : (e.status <= 0 || e.status == 429 || e.status >= 500)
                  ? (e.status == 429 ? 429 : 503)
                  : e.status;
          throw ApiError(status, e.code, e.message);
        }
        if (refreshed != null) {
          final retryAccess = await tokens.readAccess();
          final retryHeaders = await _headers(
            auth: true,
            contentType: contentTypeHeader,
            overrideAccess: retryAccess,
          );
          response = await _rawSend(method, uri, retryHeaders, payload);
          // Note: refresh just succeeded, proving the session IS still active on the server.
          // A 401 on this retry therefore reflects endpoint-specific rejection (e.g. wrong
          // current password on /auth/change-password), NOT a dead session — never wipe tokens
          // here. Genuine session revocation is detected when /auth/refresh itself fails 401
          // (which clears tokens inside _doRefresh) or when there is no refresh token.
        }
      } else if (initialAccess != null &&
          await tokens.readAccess() == initialAccess) {
        // Invalid access token and no refresh token available: session is dead.
        await _invalidateSession();
      }
    }
    return response;
  }

  Future<T> request<T>(
    String method,
    String path, {
    Object? body,
    String? rawBody,
    String? contentType,
    bool auth = true,
    T Function(dynamic)? decode,
  }) async {
    final res = await _send(
      method,
      path,
      body: body,
      rawBody: rawBody,
      contentType: contentType,
      auth: auth,
    );
    if (res.statusCode >= 200 && res.statusCode < 300) {
      if (res.statusCode == 204 || res.bodyBytes.isEmpty || decode == null) {
        return null as T;
      }
      final data = jsonDecode(utf8.decode(res.bodyBytes, allowMalformed: true));
      return decode(data);
    }
    final error = _parseError(res);
    throw ApiError(res.statusCode, error.$1, error.$2);
  }

  (String, String) _parseError(http.Response res) {
    var code = 'request_failed';
    var rawMessage = '';
    try {
      final decoded = jsonDecode(utf8.decode(res.bodyBytes, allowMalformed: true));
      if (decoded is Map && decoded['error'] is Map) {
        final error = Map<String, dynamic>.from(decoded['error'] as Map);
        code = Json.str(error, 'code', code);
        rawMessage = Json.str(error, 'message', '');
      } else if (decoded is Map && decoded['message'] is String) {
        rawMessage = decoded['message'] as String;
      }
    } catch (_) {
      // non-JSON error body (e.g. Nginx HTML 413/502 page)
    }
    final retryAfter = double.tryParse(res.headers['retry-after'] ?? '');
    return (code, localizeApiMessage(code, res.statusCode, rawMessage, retryAfter));
  }

  Future<void> _invalidateSession() async {
    _sessionEpoch++;
    _streamTokenCache.clear();
    await tokens.clear();
    _emitSessionEnded();
  }

  void _emitSessionEnded() {
    if (!_disposed && !_sessionEndedController.isClosed) {
      _sessionEndedController.add(null);
    }
  }

  /// Explicitly drop local session tokens without calling `/auth/logout`.
  Future<void> clearSession() => _invalidateSession();

  /// Single-flight token refresh. Concurrent callers share one HTTP request.
  ///
  /// Returns `null` when the session is definitively invalid (401/403 from
  /// refresh — stored tokens are cleared in that case) or when there is no
  /// refresh token. Throws [ApiError] on transient failures (network/timeout/
  /// 429/5xx) without clearing tokens.
  Future<AuthResult?> refresh() {
    final existing = _refreshInFlight;
    if (existing != null) return existing;
    late final Future<AuthResult?> tracked;
    tracked = _doRefresh().whenComplete(() {
      if (identical(_refreshInFlight, tracked)) _refreshInFlight = null;
    });
    _refreshInFlight = tracked;
    return tracked;
  }

  Future<AuthResult?> _doRefresh() async {
    final rt = await tokens.readRefresh();
    if (rt == null || rt.isEmpty) return null;
    final epoch = _sessionEpoch;
    final base = config.apiBase;

    http.Response res;
    try {
      res = await _client
          .post(
            Uri.parse('$apiV1/auth/refresh'),
            headers: {'Content-Type': 'application/json'},
            body: jsonEncode({'refresh_token': rt}),
          )
          .timeout(timeout);
    } on TimeoutException {
      throw const ApiError(503, 'refresh_timeout', 'Время ожидания обновления сессии истекло. Повторите попытку');
    } on http.ClientException {
      throw ApiError(503, 'network_error', localizeApiMessage('network_error', 503));
    }

    if (res.statusCode == 200) {
      final result = AuthResult.fromJson(jsonDecode(res.body));
      // Another login / server switch / newer session must never be overwritten
      // by a stale refresh completing late.
      if (epoch != _sessionEpoch ||
          config.apiBase != base ||
          await tokens.readRefresh() != rt) {
        return null;
      }
      if (epoch != _sessionEpoch) return null;
      await tokens.writePair(result.accessToken, result.refreshToken);
      return result;
    }

    if (res.statusCode == 401 || res.statusCode == 403) {
      if (epoch == _sessionEpoch && await tokens.readRefresh() == rt) {
        await _invalidateSession();
      }
      return null;
    }

    final (code, message) = _parseError(res);
    throw ApiError(res.statusCode, code, message);
  }

  // ── Auth ──────────────────────────────────────────────────────────────────
  Future<AuthResult> login(String username, String password) async {
    final result = await request<AuthResult>(
      'POST',
      '/auth/login',
      auth: false,
      body: {
        'username': username,
        'password': password,
        'device_name': config.deviceName,
      },
      decode: AuthResult.fromJson,
    );
    await _storeNewSession(result);
    return result;
  }

  Future<AuthResult> register(
      String username, String password, String displayName) async {
    final result = await request<AuthResult>(
      'POST',
      '/auth/register',
      auth: false,
      body: {
        'username': username,
        'password': password,
        'display_name': displayName,
        'device_name': config.deviceName,
      },
      decode: AuthResult.fromJson,
    );
    await _storeNewSession(result);
    return result;
  }

  Future<void> _storeNewSession(AuthResult result) async {
    _sessionEpoch++;
    _streamTokenCache.clear();
    _refreshInFlight = null;
    await tokens.writePair(result.accessToken, result.refreshToken);
  }

  Future<void> logout() async {
    try {
      if (await tokens.readAccess() != null) {
        await request<void>('POST', '/auth/logout');
      }
    } catch (_) {
      // Server may be unreachable or session already invalid; always clear locally.
    } finally {
      await _invalidateSession();
    }
  }

  Future<void> changePassword(String current, String next) =>
      request<void>('POST', '/auth/change-password', body: {
        'current_password': current,
        'new_password': next,
      });

  // ── Me & sessions ─────────────────────────────────────────────────────────
  Future<User> me() => request<User>('GET', '/users/me', decode: User.fromJson);

  Future<User> updateMe(
          {String? displayName, Map<String, dynamic>? settings}) =>
      request<User>('PATCH', '/users/me',
          body: {
            if (displayName != null) 'display_name': displayName,
            if (settings != null) 'settings': settings,
          },
          decode: User.fromJson);

  Future<List<Map<String, dynamic>>> mySessions() async {
    final data =
        await request<dynamic>('GET', '/users/me/sessions', decode: (v) => v);
    return Json.asList(Json.asMap(data)['items']);
  }

  Future<void> revokeMySession(String id) =>
      request<void>('DELETE', '/users/me/sessions/$id');

  // ── Catalog ───────────────────────────────────────────────────────────────
  Future<Page<Track>> tracks({Map<String, String> query = const {}}) async {
    final data =
        await request<dynamic>('GET', '/tracks${_qs(query)}', decode: (v) => v);
    final m = Json.asMap(data);
    return Page(
      items: Json.asList(m['items']).map(Track.fromJson).toList(),
      nextCursor: Json.nullableStr(m, 'next_cursor'),
    );
  }

  Future<Track> track(String id) =>
      request<Track>('GET', '/tracks/$id', decode: Track.fromJson);

  Future<Page<Album>> albums({Map<String, String> query = const {}}) async {
    final data =
        await request<dynamic>('GET', '/albums${_qs(query)}', decode: (v) => v);
    final m = Json.asMap(data);
    return Page(
      items: Json.asList(m['items']).map(Album.fromJson).toList(),
      nextCursor: Json.nullableStr(m, 'next_cursor'),
    );
  }

  Future<Map<String, dynamic>> album(String id) async {
    final data = await request<dynamic>('GET', '/albums/$id', decode: (v) => v);
    return Json.asMap(data);
  }

  Future<Page<Artist>> artists({Map<String, String> query = const {}}) async {
    final data = await request<dynamic>('GET', '/artists${_qs(query)}',
        decode: (v) => v);
    final m = Json.asMap(data);
    return Page(
      items: Json.asList(m['items']).map(Artist.fromJson).toList(),
      nextCursor: Json.nullableStr(m, 'next_cursor'),
    );
  }

  Future<Map<String, dynamic>> artist(String id) async {
    final data =
        await request<dynamic>('GET', '/artists/$id', decode: (v) => v);
    return Json.asMap(data);
  }

  /// `/genres` returns `{"items": ["Rock", ...]}` (strings per contract), while
  /// tolerating `{name: "..."}` maps defensively.
  Future<List<String>> genres() async {
    final data = await request<dynamic>('GET', '/genres', decode: (v) => v);
    final raw = Json.asMap(data)['items'];
    if (raw is! List) return const [];
    final result = <String>[];
    for (final item in raw) {
      if (item is String && item.isNotEmpty) {
        result.add(item);
      } else if (item is Map) {
        final name = Json.str(Map<String, dynamic>.from(item), 'name');
        if (name.isNotEmpty) result.add(name);
      }
    }
    return result;
  }

  Future<SearchResult> search(String q, {int limit = 20}) =>
      request<SearchResult>(
        'GET',
        '/search${_qs({'q': q, 'limit': '$limit'})}',
        decode: SearchResult.fromJson,
      );

  // ── Streaming & lyrics ────────────────────────────────────────────────────
  Future<StreamToken> streamToken(String trackId) => request<StreamToken>(
        'POST',
        '/tracks/$trackId/stream-token',
        decode: StreamToken.fromJson,
      );

  /// Drops a cached HMAC stream token for [trackId] (e.g. after a stream 401/403).
  void invalidateStreamToken(String trackId) {
    _streamTokenCache.remove('$_sessionEpoch|$trackId');
  }

  /// Original-first stream URL with a short-lived HMAC token (no headers needed).
  ///
  /// HMAC tokens are bound to track + user + issuing session. Tokens are cached
  /// per session-epoch and track until 30s (or 25% of TTL, whichever is smaller)
  /// before expiry, avoiding `POST /stream-token` churn on retries/quality flips.
  Future<String> streamUrl(
    String trackId, {
    String? transcode,
    String? bitrate,
    String? quality,
  }) async {
    final token = await _cachedStreamToken(trackId);
    final params = <String, String>{'token': token};
    if (quality != null && quality.isNotEmpty && quality != 'original') {
      params['quality'] = quality;
    }
    if (transcode != null && transcode.isNotEmpty && transcode != 'original') {
      params['transcode'] = transcode;
      if (bitrate != null && bitrate.isNotEmpty) {
        params['br'] = bitrate;
      }
    }
    return '$apiV1/stream/${Uri.encodeComponent(trackId)}?${Uri(queryParameters: params).query}';
  }

  Future<String> _cachedStreamToken(String trackId) async {
    final epoch = _sessionEpoch;
    final key = '$epoch|$trackId';
    final now = _clock().toUtc();
    final cached = _streamTokenCache[key];
    if (cached != null && cached.isFresh(now)) {
      return cached.token;
    }
    final issued = await streamToken(trackId);
    final nowAfter = _clock().toUtc();
    var expiresAt = issued.expiresAtDate;
    expiresAt ??= nowAfter.add(Duration(seconds: issued.expiresIn ?? 600));
    if (expiresAt.isAfter(nowAfter) && epoch == _sessionEpoch) {
      _streamTokenCache[key] = _CachedStreamToken(
        token: issued.token,
        issuedAt: nowAfter,
        expiresAt: expiresAt,
      );
    }
    return issued.token;
  }

  Future<LyricsResponse> lyrics(String trackId) =>
      request<LyricsResponse>('GET', '/tracks/$trackId/lyrics',
          decode: LyricsResponse.fromJson);

  Future<void> saveLyrics(String trackId, String content,
          {String format = 'lrc'}) =>
      request<void>('PUT', '/tracks/$trackId/lyrics', body: {
        'content': content,
        'format': format,
        'source': 'manual',
      });

  // ── Playlists ─────────────────────────────────────────────────────────────
  Future<List<Playlist>> playlists() async {
    final data = await request<dynamic>('GET', '/playlists', decode: (v) => v);
    return Json.asList(Json.asMap(data)['items'])
        .map(Playlist.fromJson)
        .toList();
  }

  Future<Playlist> createPlaylist(String name,
          {String? description, bool isPublic = false}) =>
      request<Playlist>('POST', '/playlists',
          body: {
            'name': name,
            if (description != null) 'description': description,
            'is_public': isPublic,
          },
          decode: Playlist.fromJson);

  Future<Map<String, dynamic>> playlist(String id) async {
    final data =
        await request<dynamic>('GET', '/playlists/$id', decode: (v) => v);
    return Json.asMap(data);
  }

  Future<Playlist> updatePlaylist(String id,
          {String? name, String? description, bool? isPublic}) =>
      request<Playlist>('PATCH', '/playlists/$id',
          body: {
            if (name != null) 'name': name,
            if (description != null) 'description': description,
            if (isPublic != null) 'is_public': isPublic,
          },
          decode: Playlist.fromJson);

  Future<void> deletePlaylist(String id) =>
      request<void>('DELETE', '/playlists/$id');
  Future<void> addPlaylistTrack(String id, String trackId) =>
      request<void>('POST', '/playlists/$id/tracks',
          body: {'track_id': trackId});
  Future<void> removePlaylistTrack(String id, String trackId) =>
      request<void>('DELETE', '/playlists/$id/tracks/$trackId');
  Future<void> reorderPlaylist(String id, List<String> trackIds) =>
      request<void>('PUT', '/playlists/$id/reorder',
          body: {'track_ids': trackIds});
  Future<Map<String, dynamic>> sharePlaylist(String id, bool enable) async {
    final data = await request<dynamic>(
      'POST',
      '/playlists/$id/share',
      body: {'enable': enable},
      decode: (v) => v,
    );
    return Json.asMap(data);
  }

  Future<int> importPlaylist(String id, String m3u) async {
    final data = await request<dynamic>(
      'POST',
      '/playlists/$id/import',
      rawBody: m3u,
      contentType: 'text/plain',
      decode: (v) => v,
    );
    return Json.integer(Json.asMap(data), 'added');
  }

  String exportPlaylistUrl(String id) => '$apiV1/playlists/$id/export';

  // ── Favorites, history, stats ─────────────────────────────────────────────
  Future<List<Favorite>> favorites({String? type}) async {
    final data = await request<dynamic>(
        'GET', '/favorites${_qs({'type': type})}',
        decode: (v) => v);
    return Json.asList(Json.asMap(data)['items'])
        .map(Favorite.fromJson)
        .toList();
  }

  Future<void> addFavorite(String itemType, String itemId) =>
      request<void>('POST', '/favorites',
          body: {'item_type': itemType, 'item_id': itemId});

  Future<void> removeFavorite(String type, String id) =>
      request<void>('DELETE', '/favorites/$type/$id');

  Future<List<HistoryEntry>> history({int limit = 50}) async {
    final data = await request<dynamic>(
        'GET', '/history${_qs({'limit': '$limit'})}',
        decode: (v) => v);
    return Json.asList(Json.asMap(data)['items'])
        .map(HistoryEntry.fromJson)
        .toList();
  }

  Future<void> clearHistory() => request<void>('DELETE', '/history');

  Future<void> recordPlay(String trackId, {int durationPlayedMs = 0}) =>
      request<void>('POST', '/history/played', body: {
        'track_id': trackId,
        'duration_played_ms': durationPlayedMs,
        'device': config.deviceName,
      });

  Future<List<Map<String, dynamic>>> topItems(String kind,
      {String period = 'all', int limit = 20}) async {
    final data = await request<dynamic>(
      'GET',
      '/stats/top-$kind${_qs({'period': period, 'limit': '$limit'})}',
      decode: (v) => v,
    );
    return Json.asList(Json.asMap(data)['items']);
  }

  // ── Live events ───────────────────────────────────────────────────────────
  Future<WsEvent> wsEventFromFrame(String frame) async =>
      WsEvent.fromJson(jsonDecode(frame));

  /// Returns a non-expired access token suitable for WebSocket `?token=`.
  /// If the JWT `exp` claim is expired or within 45s of expiry, refreshes first.
  Future<String> wsToken() async {
    final access = await tokens.readAccess();
    if (access == null || access.isEmpty) return '';
    final exp = _jwtExpSeconds(access);
    if (exp != null) {
      final nowSec = _clock().millisecondsSinceEpoch ~/ 1000;
      if (nowSec >= exp - 45) {
        try {
          final refreshed = await refresh();
          if (refreshed != null) return refreshed.accessToken;
        } on ApiError {
          // Fall through to current token; handshake failure triggers backoff.
        }
      }
    }
    return (await tokens.readAccess()) ?? '';
  }

  static int? _jwtExpSeconds(String token) {
    final parts = token.split('.');
    if (parts.length != 3) return null;
    try {
      final normalized = base64Url.normalize(parts[1]);
      final decoded = jsonDecode(utf8.decode(base64Url.decode(normalized)));
      if (decoded is Map && decoded['exp'] is num) {
        return (decoded['exp'] as num).toInt();
      }
    } catch (_) {
      // opaque non-JWT token
    }
    return null;
  }

  static String _qs(Map<String, String?> params) {
    final entries =
        params.entries.where((e) => e.value != null && e.value!.isNotEmpty);
    if (entries.isEmpty) return '';
    return '?${Uri(queryParameters: {
          for (final e in entries) e.key: e.value
        }).query}';
  }

  void dispose() {
    _disposed = true;
    _streamTokenCache.clear();
    if (!_sessionEndedController.isClosed) {
      unawaited(_sessionEndedController.close());
    }
    _client.close();
  }
}

/// Clean user-facing error text for any caught exception (no `ApiError(...)` prefix).
String userErrorText(Object? error,
    [String fallback = 'Не удалось выполнить запрос']) {
  if (error is ApiError) return error.message;
  if (error == null) return fallback;
  final s = error.toString();
  if (s.isEmpty || s.contains('Exception')) return fallback;
  return s;
}
