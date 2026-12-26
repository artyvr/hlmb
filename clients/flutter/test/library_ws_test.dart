import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:musicbox/config.dart';
import 'package:musicbox/core/api_client.dart';
import 'package:musicbox/core/capability.dart';
import 'package:musicbox/core/eq_controller.dart';
import 'package:musicbox/core/token_storage.dart';
import 'package:musicbox/state/library_controller.dart';
import 'package:musicbox/state/player_controller.dart';

import 'support/fake_audio_backend.dart';

class LocalServerHarness {
  LocalServerHarness._(this.server, this.api);

  final HttpServer server;
  final ApiClient api;
  final List<WebSocket> sockets = <WebSocket>[];
  int wsUpgradeAttempts = 0;
  int wsAcceptedConnections = 0;
  int tracksGetCount = 0;
  int patchCount = 0;
  int favoritesGetCount = 0;

  List<Map<String, dynamic>> favorites = <Map<String, dynamic>>[];
  List<Map<String, dynamic>> playlists = <Map<String, dynamic>>[
    {
      'id': 'pl1',
      'owner_id': 'u1',
      'name': 'Mix',
      'is_public': false,
      'track_count': 0
    },
  ];
  int? rejectUpgradeStatus; // e.g. 401
  Future<void> Function(HttpRequest request)? beforeUpgrade;

  static Future<LocalServerHarness> start() async {
    HttpOverrides.global = null;
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final api = ApiClient(
      config: AppConfig(
          apiBase: 'http://127.0.0.1:${server.port}', deviceName: 'ws-test'),
      tokens: TokenStorage(memoryOnly: true),
      timeout: const Duration(seconds: 5),
    );
    final h = LocalServerHarness._(server, api);
    server.listen(h._handleRequest, onError: (_) {});
    await api.tokens.writePair('valid-ws-access-token', 'valid-refresh');
    return h;
  }

  Future<void> _handleRequest(HttpRequest req) async {
    final path = req.uri.path;
    if (path == '/api/v1/ws') {
      wsUpgradeAttempts++;
      if (rejectUpgradeStatus != null) {
        req.response.statusCode = rejectUpgradeStatus!;
        req.response.write('{"error":{"code":"unauthorized"}}');
        await req.response.close();
        return;
      }
      if (beforeUpgrade != null) {
        await beforeUpgrade!(req);
      }
      try {
        final ws = await WebSocketTransformer.upgrade(req);
        wsAcceptedConnections++;
        sockets.add(ws);
        ws.listen((_) {}, onDone: () {
          sockets.remove(ws);
        }, onError: (_) {
          sockets.remove(ws);
        });
      } catch (_) {
        // Client disconnected or upgrade failed.
      }
      return;
    }

    if (req.method == 'PATCH' && path == '/api/v1/users/me') {
      patchCount++;
      req.response.statusCode = 200;
      req.response.write(
          '{"id":"u1","username":"admin","display_name":"Admin","role":"user","is_active":true,"settings":{}}');
      await req.response.close();
      return;
    }

    Map<String, dynamic> body;
    switch (path) {
      case '/api/v1/favorites':
        favoritesGetCount++;
        body = {'items': favorites};
      case '/api/v1/playlists':
        body = {'items': playlists};
      case '/api/v1/history':
      case '/api/v1/albums':
      case '/api/v1/artists':
        body = {'items': const []};
      case '/api/v1/tracks':
        tracksGetCount++;
        body = {
          'items': [
            {
              'id': 't1',
              'title': 'First Song',
              'artist': 'ArtistA',
              'album': 'AlbumA',
              'duration_ms': 75000
            },
          ],
          'next_cursor': null,
        };
      default:
        body = {'items': const [], 'next_cursor': null};
    }
    req.response.headers.contentType = ContentType.json;
    req.response.write(jsonEncode(body));
    await req.response.close();
  }

  void broadcast(Map<String, dynamic> event) {
    final frame = jsonEncode(event);
    for (final ws in List<WebSocket>.from(sockets)) {
      ws.add(frame);
    }
  }

  Future<void> closeAllServerSockets() async {
    for (final ws in List<WebSocket>.from(sockets)) {
      try {
        await ws.close();
      } catch (_) {}
    }
    sockets.clear();
  }

  Future<void> dispose() async {
    await closeAllServerSockets();
    await server.close(force: true);
    api.dispose();
  }
}

Future<void> _waitFor(bool Function() condition,
    {Duration timeout = const Duration(seconds: 4)}) async {
  final deadline = DateTime.now().add(timeout);
  while (!condition() && DateTime.now().isBefore(deadline)) {
    await Future<void>.delayed(const Duration(milliseconds: 20));
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  HttpOverrides.global = null;

  Future<(LibraryController, FakeAudioBackend, PlayerController)> makeLibrary(
    LocalServerHarness h, {
    Duration Function(int attempt)? reconnectDelay,
  }) async {
    final backend = FakeAudioBackend();
    final eq = EqController(
        capabilities: Capabilities.detect(platformOverride: 'linux'));
    final player = PlayerController(
      h.api,
      eq,
      capabilities: Capabilities.detect(platformOverride: 'linux'),
      audioBackend: backend,
      enableAudioService: false,
      enableDesktopMediaControls: false,
    );
    await player.init();
    final library = LibraryController(
      h.api,
      player,
      reconnectDelay: reconnectDelay ?? (_) => const Duration(milliseconds: 80),
      refreshDebounce: const Duration(milliseconds: 80),
      eventDebounce: const Duration(milliseconds: 40),
    );
    return (library, backend, player);
  }

  test(
      'connectWs awaits handshake, is idempotent and shares in-flight connect (only ONE socket created)',
      () async {
    final h = await LocalServerHarness.start();
    addTearDown(h.dispose);
    final (library, backend, player) = await makeLibrary(h);
    addTearDown(library.dispose);
    addTearDown(player.dispose);
    addTearDown(backend.dispose);

    // Launch 6 overlapping connectWs calls concurrently.
    await Future.wait(List.generate(6, (_) => library.connectWs()));
    expect(library.wsConnected, isTrue);
    expect(h.wsUpgradeAttempts, 1);
    expect(h.wsAcceptedConnections, 1);

    // Calling connectWs again while already connected is a no-op.
    await library.connectWs();
    expect(library.wsConnected, isTrue);
    expect(h.wsUpgradeAttempts, 1);
    expect(h.sockets.length, 1);
  });

  test('HTTP 401/403 rejection on WS upgrade never sets wsConnected = true',
      () async {
    for (final status in [401, 403, 503]) {
      final h = await LocalServerHarness.start();
      h.rejectUpgradeStatus = status;
      final (library, backend, player) = await makeLibrary(h);
      try {
        await library.connectWs();
        expect(library.wsConnected, isFalse,
            reason:
                'Handshake rejected with $status must not report connected');
        await Future<void>.delayed(const Duration(milliseconds: 30));
        expect(library.wsConnected, isFalse);
      } finally {
        library.dispose();
        player.dispose();
        await backend.dispose();
        await h.dispose();
      }
    }
  });

  test(
      'socket drop reconnects with backoff, and disconnectWs cancels reconnect timer permanently',
      () async {
    final h = await LocalServerHarness.start();
    addTearDown(h.dispose);
    final (library, backend, player) = await makeLibrary(h);
    addTearDown(library.dispose);
    addTearDown(player.dispose);
    addTearDown(backend.dispose);

    await library.connectWs();
    expect(library.wsConnected, isTrue);
    final attemptsBeforeDrop = h.wsUpgradeAttempts;

    // Server closes the active socket -> client should notice, mark disconnected, reconnect.
    await h.closeAllServerSockets();
    await _waitFor(() => h.wsAcceptedConnections > 1 && library.wsConnected,
        timeout: const Duration(seconds: 3));
    expect(library.wsConnected, isTrue);
    expect(h.wsUpgradeAttempts, greaterThan(attemptsBeforeDrop));

    library.disconnectWs();
    expect(library.wsConnected, isFalse);
    await Future<void>.delayed(const Duration(milliseconds: 250));
    final attemptsAfterDisconnect = h.wsUpgradeAttempts;
    await Future<void>.delayed(const Duration(milliseconds: 250));
    expect(h.wsUpgradeAttempts, attemptsAfterDisconnect,
        reason: 'No ghost reconnect timer after disconnectWs');
  });

  test(
      'stale socket close/done callbacks do not clear or tear down a newer healthy connection',
      () async {
    final h = await LocalServerHarness.start();
    addTearDown(h.dispose);
    final (library, backend, player) = await makeLibrary(h);
    addTearDown(library.dispose);
    addTearDown(player.dispose);
    addTearDown(backend.dispose);

    await library.connectWs();
    expect(library.wsConnected, isTrue);

    // Disconnect old socket and reconnect with slight handshake delay so old socket's
    // onDone/onError races with the new connection establishment.
    final upgradeGate = Completer<void>();
    h.beforeUpgrade = (req) => upgradeGate.future;

    final secondConnect =
        library.connectWs(); // already connected -> no-op per idempotency!
    library
        .disconnectWs(); // closes old socket (old onDone will fire asynchronously)

    // Start a fresh connection (generation 3). The old socket's onDone belongs to old gen.
    final thirdConnect = library.connectWs();
    await Future<void>.delayed(const Duration(milliseconds: 30));
    upgradeGate.complete();
    await Future.wait([secondConnect, thirdConnect]);
    await _waitFor(() => library.wsConnected);

    expect(library.wsConnected, isTrue);
    final attempts = h.wsUpgradeAttempts;
    // Wait longer than reconnect delay: old socket callbacks must NOT have scheduled a bogus timer.
    await Future<void>.delayed(const Duration(milliseconds: 300));
    expect(library.wsConnected, isTrue);
    expect(h.wsUpgradeAttempts, attempts,
        reason: 'No stale reconnect timer tears down healthy socket');
  });

  test(
      'disconnectWs DURING slow handshake prevents wsConnected=true and prevents reconnect',
      () async {
    final h = await LocalServerHarness.start();
    addTearDown(h.dispose);
    final (library, backend, player) = await makeLibrary(h);
    addTearDown(library.dispose);
    addTearDown(player.dispose);
    addTearDown(backend.dispose);

    final upgradeGate = Completer<void>();
    h.beforeUpgrade = (req) => upgradeGate.future;

    final connectFuture = library.connectWs();
    await _waitFor(() => h.wsUpgradeAttempts == 1);
    library.disconnectWs();
    upgradeGate.complete();
    await connectFuture;
    await Future<void>.delayed(const Duration(milliseconds: 200));

    expect(library.wsConnected, isFalse);
    expect(h.wsUpgradeAttempts, 1);
  });

  test(
      'dispose during scheduled reconnect cancels timer and never notifies after dispose',
      () async {
    final h = await LocalServerHarness.start();
    addTearDown(h.dispose);
    final (library, backend, player) = await makeLibrary(h);
    addTearDown(player.dispose);
    addTearDown(backend.dispose);

    await library.connectWs();
    expect(library.wsConnected, isTrue);
    await h.closeAllServerSockets();
    await _waitFor(() => !library.wsConnected);
    final attemptsBeforeDispose = h.wsUpgradeAttempts;

    library.dispose();
    await Future<void>.delayed(const Duration(milliseconds: 300));
    expect(h.wsUpgradeAttempts, attemptsBeforeDispose,
        reason: 'Disposed controller must not reconnect');
  });

  test(
      'real WS event favorites.updated refreshes favorites from HTTP; playlist.updated & settings events handled',
      () async {
    final h = await LocalServerHarness.start();
    addTearDown(h.dispose);
    final (library, backend, player) = await makeLibrary(h);
    addTearDown(library.dispose);
    addTearDown(player.dispose);
    addTearDown(backend.dispose);

    await library.refresh();
    expect(library.favoriteTracks, isEmpty);
    await library.connectWs();
    expect(library.wsConnected, isTrue);

    final settingsEvents = <Map<String, dynamic>>[];
    final playlistEvents = <String?>[];
    final sub1 = library.settingsEvents.listen(settingsEvents.add);
    final sub2 = library.playlistUpdates.listen(playlistEvents.add);
    addTearDown(sub1.cancel);
    addTearDown(sub2.cancel);

    await player.hydrateSettings({'volume': 0.9}, userId: 'u1');

    // Simulate a second session favoriting t1 on server + server emitting targeted WS event.
    h.favorites = [
      {
        'item_type': 'track',
        'item_id': 't1',
        'created_at': '2026-01-01T00:00:00Z'
      },
    ];
    h.broadcast({
      'type': 'favorites.updated',
      'payload': {'user_id': 'u1'}
    });
    await _waitFor(() => library.favoriteTracks.contains('t1'));
    expect(library.favoriteTracks, contains('t1'));
    expect(h.favoritesGetCount, greaterThan(1));

    // playlist.updated triggers playlist refresh + playlistUpdates emission.
    h.playlists = [
      {
        'id': 'pl1',
        'owner_id': 'u1',
        'name': 'Updated Mix',
        'is_public': false,
        'track_count': 1
      },
    ];
    h.broadcast({
      'type': 'playlist.updated',
      'payload': {'playlist_id': 'pl1'}
    });
    await _waitFor(() =>
        library.playlists.isNotEmpty &&
        library.playlists.first.name == 'Updated Mix');
    await _waitFor(() => playlistEvents.isNotEmpty);
    expect(playlistEvents, contains('pl1'));

    // user.settings.updated applies to PlayerController without echoing a PATCH.
    h.broadcast({
      'type': 'user.settings.updated',
      'payload': {
        'settings': {'volume': 0.22, 'quality': 'medium'},
      },
    });
    await _waitFor(() =>
        (player.volume - 0.22).abs() < 0.001 && player.transcode == 'mp3');
    expect(player.volume, closeTo(0.22, 0.001));
    expect(player.bitrate, '192k');
    await Future<void>.delayed(const Duration(milliseconds: 200));
    expect(h.patchCount, 0,
        reason: 'Incoming WS settings never trigger outbound PATCH echo');
    expect(settingsEvents, isNotEmpty);
    expect(settingsEvents.last['volume'], 0.22);
  });

  test(
      'burst of 30 library scan/track events is debounced into a single catalog refresh',
      () async {
    final h = await LocalServerHarness.start();
    addTearDown(h.dispose);
    final (library, backend, player) = await makeLibrary(h);
    addTearDown(library.dispose);
    addTearDown(player.dispose);
    addTearDown(backend.dispose);

    await library.refresh();
    await library.connectWs();
    final baselineTracksCalls = h.tracksGetCount;

    const types = [
      'library.scan.started',
      'library.scan.completed',
      'library.scan.finished',
      'library.root.updated',
      'library.track.added',
      'library.track.updated',
      'library.track.deleted',
    ];
    for (var i = 0; i < 30; i++) {
      h.broadcast(
          {'type': types[i % types.length], 'payload': <String, dynamic>{}});
    }
    // Immediately after broadcast no refresh storm should have happened.
    expect(h.tracksGetCount - baselineTracksCalls, lessThanOrEqualTo(1));

    await _waitFor(() => h.tracksGetCount > baselineTracksCalls);
    await Future<void>.delayed(const Duration(milliseconds: 350));
    expect(h.tracksGetCount - baselineTracksCalls, 1,
        reason: 'Burst of 30 events coalesces into exactly 1 refresh');
    expect(library.tracks, isNotEmpty);
  });

  test(
      'api.onSessionEnded disconnects WS automatically and clears private library state',
      () async {
    final h = await LocalServerHarness.start();
    addTearDown(h.dispose);
    final (library, backend, player) = await makeLibrary(h);
    addTearDown(library.dispose);
    addTearDown(player.dispose);
    addTearDown(backend.dispose);

    await library.refresh();
    await library.connectWs();
    expect(library.wsConnected, isTrue);
    expect(library.tracks, isNotEmpty);

    await h.api.clearSession(); // e.g. logout or token invalidation
    expect(library.wsConnected, isFalse);
    expect(library.tracks, isEmpty);
    await Future<void>.delayed(const Duration(milliseconds: 250));
    expect(library.wsConnected, isFalse);
  });
}
