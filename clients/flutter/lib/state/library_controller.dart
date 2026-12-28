import 'dart:async';
import 'dart:convert';
import 'dart:math';

import 'package:flutter/foundation.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

import '../core/api_client.dart';
import '../core/models.dart';
import 'player_controller.dart';

/// Catalog, playlists, favorites, history, search and live WebSocket refresh.
///
/// WebSocket lifecycle uses a monotonically increasing generation counter plus
/// explicit handshake (`channel.ready`) gating:
/// - `_wsConnected` becomes `true` ONLY after `channel.ready` succeeds.
/// - Overlapping `connectWs()` calls share an in-flight handshake and never tear
///   down an already healthy socket.
/// - Stale socket callbacks (`onDone`/`onError`) from an older generation are
///   ignored and can never clear `_wsConnected` or schedule reconnect timers on
///   a newer healthy connection.
/// - `disconnectWs()`/`dispose()` cancel timers and prevent all future reconnects.
class LibraryController extends ChangeNotifier {
  LibraryController(
    this._api,
    this._player, {
    Duration Function(int attempt)? reconnectDelay,
    this.refreshDebounce = const Duration(milliseconds: 500),
    this.eventDebounce = const Duration(milliseconds: 150),
    this.wsConnectTimeout = const Duration(seconds: 10),
    Random? random,
  })  : _reconnectDelay = reconnectDelay,
        _random = random ?? Random() {
    _subs.add(_api.onSessionEnded.listen((_) {
      if (_disposed) return;
      _onSessionEnded();
    }));
  }

  final ApiClient _api;
  final PlayerController _player;
  final Duration Function(int attempt)? _reconnectDelay;
  final Duration refreshDebounce;
  final Duration eventDebounce;
  final Duration wsConnectTimeout;
  final Random _random;

  List<Track> _tracks = [];
  List<Album> _albums = [];
  List<Artist> _artists = [];
  List<Playlist> _playlists = [];
  List<HistoryEntry> _history = [];
  Set<String> _favoriteTracks = {};
  Set<String> _favoriteAlbums = {};
  Set<String> _favoriteArtists = {};
  SearchResult _search =
      const SearchResult(tracks: [], albums: [], artists: []);
  bool _loading = false;
  bool _wsConnected = false;
  String? _error;

  WebSocketChannel? _channel;
  StreamSubscription<dynamic>? _wsSub;
  Timer? _reconnectTimer;
  Timer? _catalogRefreshTimer;
  Timer? _favoritesTimer;
  Timer? _playlistsTimer;
  Future<void>? _connectInFlight;

  bool _wantWsConnected = false;
  int _wsGeneration = 0;
  int _reconnectAttempt = 0;
  bool _wsAuthFailure = false;
  int _refreshGeneration = 0;
  bool _disposed = false;

  final _settingsEventsController =
      StreamController<Map<String, dynamic>>.broadcast();
  final _playlistUpdatesController = StreamController<String?>.broadcast();
  final List<StreamSubscription<dynamic>> _subs = [];

  List<Track> get tracks => List.unmodifiable(_tracks);
  List<Album> get albums => List.unmodifiable(_albums);
  List<Artist> get artists => List.unmodifiable(_artists);
  List<Playlist> get playlists => List.unmodifiable(_playlists);
  List<HistoryEntry> get history => List.unmodifiable(_history);
  Set<String> get favoriteTracks => Set.unmodifiable(_favoriteTracks);
  Set<String> get favoriteAlbums => Set.unmodifiable(_favoriteAlbums);
  Set<String> get favoriteArtists => Set.unmodifiable(_favoriteArtists);
  SearchResult get searchResult => _search;
  bool get loading => _loading;
  bool get wsConnected => _wsConnected;
  String? get error => _error;

  /// Emits `settings` maps from `user.settings.updated` WS events.
  Stream<Map<String, dynamic>> get settingsEvents =>
      _settingsEventsController.stream;

  /// Emits changed playlist IDs (or null) from `playlist.updated` events.
  Stream<String?> get playlistUpdates => _playlistUpdatesController.stream;

  Future<void> initSession() async {
    if (_disposed) return;
    await refresh();
  }

  void _onSessionEnded() {
    disconnectWs();
    _refreshGeneration++;
    _tracks = [];
    _albums = [];
    _artists = [];
    _playlists = [];
    _history = [];
    _favoriteTracks = {};
    _favoriteAlbums = {};
    _favoriteArtists = {};
    _search = const SearchResult(tracks: [], albums: [], artists: []);
    _loading = false;
    _error = null;
    _notify();
  }

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  Future<void> refresh({bool includeCatalog = true}) async {
    if (_disposed) return;
    final gen = ++_refreshGeneration;
    _loading = true;
    _error = null;
    _notify();
    try {
      final favsFuture = _api.favorites();
      final playlistsFuture = _api.playlists();
      final historyFuture = _api.history(limit: 50);
      Future<Page<Track>>? trackFuture;
      Future<Page<Album>>? albumFuture;
      Future<Page<Artist>>? artistFuture;
      if (includeCatalog) {
        trackFuture = _api.tracks(query: {'limit': '200'});
        albumFuture = _api.albums(query: {'limit': '200'});
        artistFuture = _api.artists(query: {'limit': '200'});
      }
      final favs = await favsFuture;
      final playlists = await playlistsFuture;
      final history = await historyFuture;
      Page<Track>? trackPage;
      Page<Album>? albumPage;
      Page<Artist>? artistPage;
      if (includeCatalog) {
        final catalog = await Future.wait<dynamic>(
            [trackFuture!, albumFuture!, artistFuture!]);
        trackPage = catalog[0] as Page<Track>;
        albumPage = catalog[1] as Page<Album>;
        artistPage = catalog[2] as Page<Artist>;
      }
      if (_disposed || gen != _refreshGeneration) return;
      _applyFavorites(favs);
      _playlists = playlists;
      _history = history;
      if (trackPage != null) _tracks = trackPage.items;
      if (albumPage != null) _albums = albumPage.items;
      if (artistPage != null) _artists = artistPage.items;
    } catch (e) {
      if (_disposed || gen != _refreshGeneration) return;
      _error = e is ApiError ? e.message : 'Не удалось загрузить медиатеку';
    } finally {
      if (!_disposed && gen == _refreshGeneration) {
        _loading = false;
        _notify();
      }
    }
  }

  void _applyFavorites(List<Favorite> items) {
    _favoriteTracks =
        items.where((f) => f.itemType == 'track').map((f) => f.itemId).toSet();
    _favoriteAlbums =
        items.where((f) => f.itemType == 'album').map((f) => f.itemId).toSet();
    _favoriteArtists =
        items.where((f) => f.itemType == 'artist').map((f) => f.itemId).toSet();
  }

  bool isFavorite(String type, String id) {
    switch (type) {
      case 'track':
        return _favoriteTracks.contains(id);
      case 'album':
        return _favoriteAlbums.contains(id);
      case 'artist':
        return _favoriteArtists.contains(id);
      default:
        return false;
    }
  }

  Future<void> toggleFavorite(String type, String id) async {
    final wasFavorite = isFavorite(type, id);
    if (wasFavorite) {
      await _api.removeFavorite(type, id);
    } else {
      await _api.addFavorite(type, id);
    }
    if (_disposed) return;
    _applyFavorites(await _api.favorites());
    if (!_disposed) _notify();
  }

  Future<void> search(String q) async {
    if (_disposed) return;
    if (q.trim().isEmpty) {
      _search = const SearchResult(tracks: [], albums: [], artists: []);
      _notify();
      return;
    }
    try {
      final result = await _api.search(q.trim());
      if (_disposed) return;
      _search = result;
      _error = null;
    } catch (e) {
      if (_disposed) return;
      _error = e is ApiError ? e.message : 'Не удалось выполнить поиск';
    }
    _notify();
  }

  Future<void> playTrackList(List<Track> tracks, int index) =>
      _player.playQueue(tracks, index);

  Future<void> playShuffled(List<Track> tracks) => _player.playShuffled(tracks);

  Future<Playlist> createPlaylist(String name,
      {String? description, bool isPublic = false}) async {
    final p = await _api.createPlaylist(name,
        description: description, isPublic: isPublic);
    if (_disposed) return p;
    _playlists = [..._playlists, p];
    _notify();
    return p;
  }

  Future<void> deletePlaylist(String id) async {
    await _api.deletePlaylist(id);
    if (_disposed) return;
    _playlists.removeWhere((p) => p.id == id);
    _notify();
  }

  Future<void> addToPlaylist(String playlistId, Track track) async {
    await _api.addPlaylistTrack(playlistId, track.id);
    if (!_disposed) _notify();
  }

  Future<void> clearHistory() async {
    await _api.clearHistory();
    if (_disposed) return;
    _history = [];
    _notify();
  }

  // ── WebSocket lifecycle ───────────────────────────────────────────────────

  bool _isWsGenCurrent(int gen) =>
      !_disposed && _wantWsConnected && gen == _wsGeneration;

  /// Connects to `/api/v1/ws?token=<access JWT>` and awaits the WebSocket
  /// handshake before reporting `wsConnected == true`.
  ///
  /// Idempotent: safe to call when already connected or connecting.
  Future<void> connectWs() async {
    if (_disposed) return;
    _wantWsConnected = true;
    if (_wsConnected && _channel != null) return;
    final inFlight = _connectInFlight;
    if (inFlight != null) return inFlight;

    late final Future<void> tracked;
    tracked = _connectOnce().whenComplete(() {
      if (identical(_connectInFlight, tracked)) _connectInFlight = null;
    });
    _connectInFlight = tracked;
    return tracked;
  }

  Future<void> _connectOnce() async {
    if (_disposed || !_wantWsConnected) return;
    _reconnectTimer?.cancel();
    _reconnectTimer = null;
    final gen = ++_wsGeneration;
    await _closeSocketOnly();
    if (!_isWsGenCurrent(gen)) return;

    if (_wsAuthFailure) {
      _wsAuthFailure = false;
      try {
        await _api.refresh();
      } on ApiError {
        // Transient refresh failure; still attempt with current token.
      }
      if (!_isWsGenCurrent(gen)) return;
    }

    final token = await _api.wsToken();
    if (!_isWsGenCurrent(gen)) return;
    if (token.isEmpty) {
      _scheduleReconnect();
      return;
    }

    final uri =
        Uri.parse('${_api.config.wsUrl}?token=${Uri.encodeComponent(token)}');
    WebSocketChannel? candidate;
    try {
      final channel = WebSocketChannel.connect(uri);
      candidate = channel;
      // Await real HTTP upgrade / WS handshake. 401/403/503 reject here and
      // NEVER mark wsConnected = true.
      await channel.ready.timeout(wsConnectTimeout);
    } catch (e) {
      if (candidate != null) {
        try {
          unawaited(candidate.sink.close());
        } catch (_) {}
      }
      if (!_isWsGenCurrent(gen)) return;
      final msg = e.toString();
      final authFailure = msg.contains('401') || msg.contains('403');
      _wsAuthFailure = authFailure;
      if (_wsConnected) {
        _wsConnected = false;
        _notify();
      }
      _scheduleReconnect();
      return;
    }

    if (!_isWsGenCurrent(gen)) {
      try {
        await candidate.sink.close();
      } catch (_) {}
      return;
    }

    final channel = candidate;
    _channel = channel;
    _wsConnected = true;
    _reconnectAttempt = 0;
    _wsAuthFailure = false;
    _notify();

    var terminalHandled = false;
    void handleClosed() {
      if (terminalHandled) return;
      terminalHandled = true;
      if (!_isWsGenCurrent(gen) || !identical(_channel, channel)) return;
      _wsSub = null;
      _channel = null;
      try {
        unawaited(channel.sink.close());
      } catch (_) {}
      _wsConnected = false;
      _notify();
      _scheduleReconnect();
    }

    _wsSub = channel.stream.listen(
      (frame) {
        if (!_isWsGenCurrent(gen) || !identical(_channel, channel)) return;
        try {
          final decoded = frame is String ? jsonDecode(frame) : frame;
          if (decoded is Map) {
            _onEvent(WsEvent.fromJson(Map<String, dynamic>.from(decoded)));
          }
        } catch (_) {
          // Ignore malformed frames.
        }
      },
      onDone: handleClosed,
      onError: (Object _) => handleClosed(),
      cancelOnError: true,
    );
  }

  Future<void> _closeSocketOnly() async {
    final sub = _wsSub;
    final channel = _channel;
    _wsSub = null;
    _channel = null;
    if (sub != null) await sub.cancel();
    if (channel != null) {
      try {
        await channel.sink.close();
      } catch (_) {}
    }
  }

  void _scheduleReconnect() {
    if (_disposed || !_wantWsConnected) return;
    _reconnectTimer?.cancel();
    final attempt = _reconnectAttempt;
    _reconnectAttempt++;
    final gen = _wsGeneration;
    Duration delay;
    if (_reconnectDelay != null) {
      delay = _reconnectDelay(attempt);
    } else {
      // Bounded exponential backoff: 2s, 4s, 8s, 16s, 30s (max), plus 0..25% jitter.
      final baseSeconds = (2 * (1 << min(attempt, 4))).clamp(2, 30);
      final jitterMs =
          (_random.nextDouble() * 0.25 * baseSeconds * 1000).round();
      delay = Duration(seconds: baseSeconds, milliseconds: jitterMs);
    }
    if (_reconnectDelay == null &&
        _wsAuthFailure &&
        delay < const Duration(seconds: 5)) {
      delay = const Duration(seconds: 5);
    }
    _reconnectTimer = Timer(delay, () {
      if (_disposed || !_wantWsConnected || gen != _wsGeneration) return;
      unawaited(connectWs());
    });
  }

  void disconnectWs() {
    _wantWsConnected = false;
    _wsGeneration++;
    _connectInFlight = null;
    _reconnectTimer?.cancel();
    _reconnectTimer = null;
    _reconnectAttempt = 0;
    _wsAuthFailure = false;
    final changed = _wsConnected;
    _wsConnected = false;
    unawaited(_closeSocketOnly());
    if (changed) _notify();
  }

  // ── Live events ───────────────────────────────────────────────────────────

  void _onEvent(WsEvent event) {
    if (_disposed) return;
    switch (event.type) {
      case 'favorites.updated':
        _favoritesTimer?.cancel();
        _favoritesTimer =
            Timer(eventDebounce, () => unawaited(_refreshFavoritesOnly()));
        break;
      case 'playlist.updated':
        final rawId = event.payload?['playlist_id'] ?? event.payload?['id'];
        final playlistId = rawId is String ? rawId : null;
        if (!_playlistUpdatesController.isClosed) {
          _playlistUpdatesController.add(playlistId);
        }
        _playlistsTimer?.cancel();
        _playlistsTimer =
            Timer(eventDebounce, () => unawaited(_refreshPlaylistsOnly()));
        break;
      case 'user.settings.updated':
        final raw = event.payload?['settings'];
        final settings = raw is Map
            ? Map<String, dynamic>.from(raw)
            : <String, dynamic>{...?event.payload};
        if (!_settingsEventsController.isClosed) {
          _settingsEventsController.add(Map<String, dynamic>.from(settings));
        }
        unawaited(_player.applyRemoteSettings(settings));
        break;
      case 'library.scan.started':
      case 'library.scan.completed':
      case 'library.scan.finished':
      case 'library.scan.failed':
      case 'library.root.updated':
      case 'library.track.added':
      case 'library.track.updated':
      case 'library.track.deleted':
        _catalogRefreshTimer?.cancel();
        _catalogRefreshTimer = Timer(refreshDebounce, () {
          if (_disposed) return;
          unawaited(refresh());
        });
        break;
      default:
        break;
    }
  }

  Future<void> _refreshFavoritesOnly() async {
    if (_disposed) return;
    try {
      final items = await _api.favorites();
      if (_disposed) return;
      _applyFavorites(items);
      _notify();
    } catch (_) {
      // best effort; next event or manual refresh retries
    }
  }

  Future<void> _refreshPlaylistsOnly() async {
    if (_disposed) return;
    try {
      final items = await _api.playlists();
      if (_disposed) return;
      _playlists = items;
      _notify();
    } catch (_) {
      // best effort
    }
  }

  @visibleForTesting
  void handleEventForTesting(WsEvent event) => _onEvent(event);

  @override
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    _wantWsConnected = false;
    _wsGeneration++;
    _refreshGeneration++;
    _reconnectTimer?.cancel();
    _catalogRefreshTimer?.cancel();
    _favoritesTimer?.cancel();
    _playlistsTimer?.cancel();
    unawaited(_wsSub?.cancel());
    try {
      unawaited(_channel?.sink.close());
    } catch (_) {}
    _channel = null;
    for (final s in _subs) {
      unawaited(s.cancel());
    }
    unawaited(_settingsEventsController.close());
    unawaited(_playlistUpdatesController.close());
    super.dispose();
  }
}
