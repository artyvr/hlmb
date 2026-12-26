import 'dart:async';
import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:musicbox/config.dart';
import 'package:musicbox/core/api_client.dart';
import 'package:musicbox/core/capability.dart';
import 'package:musicbox/core/eq_controller.dart';
import 'package:musicbox/core/token_storage.dart';
import 'package:musicbox/main.dart';
import 'package:musicbox/state/auth_controller.dart';
import 'package:musicbox/state/library_controller.dart';
import 'package:musicbox/state/player_controller.dart';
import 'package:musicbox/state/providers.dart';
import 'package:musicbox/ui/player_bar.dart';
import 'package:musicbox/ui/now_playing_screen.dart';

import 'support/fake_audio_backend.dart';
import 'support/test_harness.dart';

class _NoSocketLibraryController extends LibraryController {
  _NoSocketLibraryController(super.api, super.player);

  @override
  Future<void> connectWs() async {
    // Widget smoke tests intentionally avoid real WebSocket sockets; real WS
    // handshake/event behavior is covered in library_ws_test.dart and live smoke.
  }
}

class WidgetHarness {
  WidgetHarness({this.platform = 'linux'}) {
    caps = Capabilities.detect(platformOverride: platform);
    api = ApiClient(
      config:
          AppConfig(apiBase: 'http://widget.test', deviceName: 'widget-test'),
      tokens: tokens,
      httpClient: MockClient(_handleHttp),
    );
    eq = EqController(
        capabilities: caps,
        channel: const MethodChannel('musicbox/eq-widget-test'));
    backend = FakeAudioBackend();
    player = PlayerController(
      api,
      eq,
      capabilities: caps,
      audioBackend: backend,
      settingsDebounce: const Duration(milliseconds: 80),
      enableAudioService: false,
      enableDesktopMediaControls: false,
    );
    library = _NoSocketLibraryController(api, player);
    auth = AuthController(api);
    auth.onAuthenticated = (user) {
      unawaited(player.hydrateSettings(user.settings, userId: user.id));
    };
  }

  final String platform;
  late final Capabilities caps;
  late final ApiClient api;
  late final EqController eq;
  late final FakeAudioBackend backend;
  late final PlayerController player;
  late final LibraryController library;
  late final AuthController auth;
  final TokenStorage tokens = TokenStorage(memoryOnly: true);

  int loginAttempts = 0;
  int mePatchCount = 0;
  Map<String, dynamic> userSettings = <String, dynamic>{'volume': 0.8};

  late final List<Map<String, dynamic>> tracksJson = [
    {
      'id': 't1',
      'title': 'First Song',
      'artist': 'ArtistA',
      'album': 'AlbumA',
      'album_artist': 'ArtistA',
      'album_id': 'al1',
      'duration_ms': 75000,
      'genre': 'Rock',
    },
    {
      'id': 't2',
      'title': 'Second Song',
      'artist': 'ArtistA',
      'album': 'AlbumA',
      'album_artist': 'ArtistA',
      'album_id': 'al1',
      'duration_ms': 30000,
      'genre': 'Rock',
    },
    {
      'id': 't3',
      'title': 'Third Song',
      'artist': 'ArtistA',
      'album': 'AlbumA',
      'album_artist': 'ArtistA',
      'album_id': 'al1',
      'duration_ms': 30000,
      'genre': 'Rock',
    },
  ];

  List<Map<String, dynamic>> favorites = <Map<String, dynamic>>[];
  List<Map<String, dynamic>> playlists = <Map<String, dynamic>>[
    {
      'id': 'pl1',
      'owner_id': 'u1',
      'name': 'Road Trip',
      'description': 'Long drives',
      'is_public': false,
      'track_count': 1,
    },
  ];
  String displayName = 'Administrator';

  Future<http.Response> _handleHttp(http.Request request) async {
    final method = request.method;
    final path = request.url.path;
    final bodyStr = request.body;

    Map<String, dynamic> json() => bodyStr.isEmpty
        ? <String, dynamic>{}
        : jsonDecode(bodyStr) as Map<String, dynamic>;
    final Map<String, String> headers = const {
      'content-type': 'application/json'
    };

    Map<String, dynamic> userPayload() => {
          'id': 'u1',
          'username': 'admin',
          'display_name': displayName,
          'role': 'admin',
          'is_active': true,
          'settings': userSettings,
        };

    if (path == '/api/v1/auth/login' && method == 'POST') {
      loginAttempts++;
      final b = json();
      if (b['password'] != 'CorrectPassword1!') {
        return http.Response(
          jsonEncode({
            'error': {
              'code': 'invalid_credentials',
              'message': 'Invalid username or password'
            },
          }),
          401,
          headers: headers,
        );
      }
      return http.Response(
        jsonEncode({
          'access_token': 'acc-token-1',
          'refresh_token': 'ref-token-1',
          'expires_in': 900,
          'session_id': 's1',
          'user': userPayload(),
        }),
        200,
        headers: headers,
      );
    }
    if (path == '/api/v1/auth/logout') {
      return http.Response('{}', 200, headers: headers);
    }
    if (path == '/api/v1/users/me') {
      if (method == 'PATCH') {
        mePatchCount++;
        final b = json();
        if (b['display_name'] is String) {
          displayName = b['display_name'] as String;
        }
        if (b['settings'] is Map) {
          userSettings = {
            ...userSettings,
            ...(b['settings'] as Map).cast<String, dynamic>()
          };
        }
      }
      return http.Response(jsonEncode(userPayload()), 200, headers: headers);
    }
    if (path == '/api/v1/users/me/sessions') {
      return http.Response(
        jsonEncode({
          'items': [
            {
              'id': 's1',
              'device_name': 'Flutter Widget Test',
              'ip': '127.0.0.1',
              'last_used_at': '2026-01-01T00:00:00Z'
            },
          ],
        }),
        200,
        headers: headers,
      );
    }
    if (path == '/api/v1/favorites' && method == 'GET') {
      return http.Response(jsonEncode({'items': favorites}), 200,
          headers: headers);
    }
    if (path == '/api/v1/favorites' && method == 'POST') {
      final b = json();
      final t = b['item_type'] as String;
      final id = b['item_id'] as String;
      favorites.removeWhere((f) => f['item_type'] == t && f['item_id'] == id);
      favorites.add({'item_type': t, 'item_id': id});
      return http.Response('{}', 200, headers: headers);
    }
    if (path.startsWith('/api/v1/favorites/') && method == 'DELETE') {
      final parts = path.split('/');
      final type = parts[4];
      final id = parts[5];
      favorites
          .removeWhere((f) => f['item_type'] == type && f['item_id'] == id);
      return http.Response('{}', 200, headers: headers);
    }
    if (path == '/api/v1/playlists' && method == 'GET') {
      return http.Response(jsonEncode({'items': playlists}), 200,
          headers: headers);
    }
    if (path == '/api/v1/playlists' && method == 'POST') {
      final b = json();
      final p = {
        'id': 'pl-${playlists.length + 1}',
        'owner_id': 'u1',
        'name': b['name'],
        'description': b['description'] ?? '',
        'is_public': b['is_public'] ?? false,
        'track_count': 0,
      };
      playlists.add(p);
      return http.Response(jsonEncode(p), 200, headers: headers);
    }
    if (path == '/api/v1/playlists/pl1' && method == 'GET') {
      return http.Response(
        jsonEncode({
          'playlist': playlists.first,
          'tracks': [tracksJson.first]
        }),
        200,
        headers: headers,
      );
    }
    if (path == '/api/v1/tracks' && method == 'GET') {
      return http.Response(
          jsonEncode({'items': tracksJson, 'next_cursor': null}), 200,
          headers: headers);
    }
    if (path.startsWith('/api/v1/tracks/') && path.endsWith('/lyrics')) {
      return http.Response(
        jsonEncode({
          'lyrics': {
            'content':
                '[00:00.00]First line\n[00:02.00]Second line\n[00:04.00]Third line\n',
            'format': 'lrc',
            'source': 'manual',
          },
          'lines': [
            {'time_ms': 0, 'text': 'First line'},
            {'time_ms': 2000, 'text': 'Second line'},
            {'time_ms': 4000, 'text': 'Third line'},
          ],
        }),
        200,
        headers: headers,
      );
    }
    if (path.startsWith('/api/v1/tracks/') && path.endsWith('/stream-token')) {
      return http.Response(
        jsonEncode({
          'token': 'stream-tok-abc',
          'expires_at': DateTime.now()
              .toUtc()
              .add(const Duration(minutes: 10))
              .toIso8601String(),
          'url': '/api/v1/stream/t1',
        }),
        200,
        headers: headers,
      );
    }
    if (path.startsWith('/api/v1/tracks/') && method == 'GET') {
      final id = path.split('/').last;
      final found = tracksJson.firstWhere((t) => t['id'] == id,
          orElse: () => tracksJson.first);
      return http.Response(jsonEncode(found), 200, headers: headers);
    }
    if (path == '/api/v1/albums') {
      return http.Response(
        jsonEncode({
          'items': [
            {
              'id': 'al1',
              'title': 'AlbumA',
              'album_artist': 'ArtistA',
              'track_count': 3,
              'genre': 'Rock'
            },
          ],
          'next_cursor': null,
        }),
        200,
        headers: headers,
      );
    }
    if (path == '/api/v1/albums/al1') {
      return http.Response(
        jsonEncode({
          'album': {
            'id': 'al1',
            'title': 'AlbumA',
            'album_artist': 'ArtistA',
            'track_count': 3,
            'genre': 'Rock'
          },
          'tracks': tracksJson,
        }),
        200,
        headers: headers,
      );
    }
    if (path == '/api/v1/artists') {
      return http.Response(
        jsonEncode({
          'items': [
            {
              'id': 'ar1',
              'name': 'ArtistA',
              'album_count': 1,
              'track_count': 3
            },
          ],
          'next_cursor': null,
        }),
        200,
        headers: headers,
      );
    }
    if (path == '/api/v1/artists/ar1') {
      return http.Response(
        jsonEncode({
          'artist': {
            'id': 'ar1',
            'name': 'ArtistA',
            'album_count': 1,
            'track_count': 3
          },
          'albums': [
            {
              'id': 'al1',
              'title': 'AlbumA',
              'album_artist': 'ArtistA',
              'track_count': 3
            },
          ],
          'tracks': tracksJson,
        }),
        200,
        headers: headers,
      );
    }
    if (path == '/api/v1/history' && method == 'GET') {
      return http.Response(
        jsonEncode({
          'items': [
            {
              'id': 1,
              'track_id': 't1',
              'title': 'First Song',
              'artist': 'ArtistA',
              'played_at': '2026-01-01T00:00:00Z',
              'duration_played_ms': 1000,
              'device': 'test',
            },
          ],
        }),
        200,
        headers: headers,
      );
    }
    if (path == '/api/v1/history') {
      return http.Response('{}', 200, headers: headers);
    }
    if (path == '/api/v1/history/played') {
      return http.Response('{}', 200, headers: headers);
    }
    if (path == '/api/v1/search') {
      final q = request.url.queryParameters['q'] ?? '';
      final matches =
          tracksJson.where((t) => (t['title'] as String).contains(q)).toList();
      return http.Response(
        jsonEncode({
          'tracks': matches,
          'albums': [
            {
              'id': 'al1',
              'title': 'AlbumA',
              'album_artist': 'ArtistA',
              'track_count': 3
            },
          ],
          'artists': [
            {
              'id': 'ar1',
              'name': 'ArtistA',
              'album_count': 1,
              'track_count': 3
            },
          ],
        }),
        200,
        headers: headers,
      );
    }
    if (path == '/api/v1/genres') {
      return http.Response(
          jsonEncode({
            'items': ['Rock']
          }),
          200,
          headers: headers);
    }
    return http.Response('{}', 200, headers: headers);
  }

  Future<void> initPlayer() async {
    await player.init();
  }

  List<Override> overrides() => [
        apiProvider.overrideWithValue(api),
        configProvider.overrideWithValue(api.config),
        eqProvider.overrideWith((ref) => eq),
        playerProvider.overrideWith((ref) => player),
        libraryProvider.overrideWith((ref) => library),
        authProvider.overrideWith((ref) => auth),
      ];

  Future<void> dispose(WidgetTester tester) async {
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(milliseconds: 50));
    library.dispose();
    player.dispose();
    eq.dispose();
    auth.dispose();
    api.dispose();
    await backend.dispose();
  }
}

Future<void> _pumpUntil(
  WidgetTester tester,
  bool Function() condition, {
  Duration timeout = const Duration(seconds: 8),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (!condition() && DateTime.now().isBefore(deadline)) {
    await tester.pump(const Duration(milliseconds: 100));
  }
  if (!condition()) {
    final texts = tester
        .widgetList<Text>(find.byType(Text))
        .map((w) => w.data)
        .whereType<String>()
        .take(40)
        .toList();
    fail(
        'Timed out after $timeout waiting for UI condition; visible texts: $texts');
  }
}

Finder _labelField(String label) => find.widgetWithText(TextField, label);

Future<void> _tapNav(WidgetTester tester, String label) async {
  const order = ['Home', 'Search', 'Library', 'Playlists', 'Settings'];
  final idx = order.indexOf(label);
  final rail = find.byType(NavigationRail, skipOffstage: true);
  final bar = find.byType(NavigationBar, skipOffstage: true);
  if (rail.evaluate().isNotEmpty && idx >= 0) {
    tester.widget<NavigationRail>(rail.first).onDestinationSelected!(idx);
  } else if (bar.evaluate().isNotEmpty && idx >= 0) {
    tester.widget<NavigationBar>(bar.first).onDestinationSelected!(idx);
  } else {
    await tester.tap(find.text(label, skipOffstage: true).first);
  }
  await tester.pump(const Duration(milliseconds: 450));
}

Future<void> _scrollToVisible(WidgetTester tester, Finder target) async {
  // Anchor to the exact Settings ListView containing the Current password field
  // and read a FRESH ScrollPosition on every step (rebuilds may replace position).
  await _pumpUntil(
      tester, () => _labelField('Current password').evaluate().isNotEmpty);
  final sv = find
      .descendant(
          of: find
              .ancestor(
                  of: _labelField('Current password'),
                  matching: find.byType(ListView, skipOffstage: true))
              .first,
          matching: find.byType(Scrollable))
      .first;
  final scrollState = tester.state<ScrollableState>(sv);

  ScrollPosition freshPos() => scrollState.position;

  freshPos().jumpTo(0);
  await tester.pump(const Duration(milliseconds: 50));
  for (int step = 0; step < 80; step++) {
    if (target.evaluate().isNotEmpty) {
      await tester.ensureVisible(target.first);
      await tester.pump(const Duration(milliseconds: 120));
      return;
    }
    final p = freshPos();
    if (p.pixels >= p.maxScrollExtent - 0.5) break;
    p.jumpTo((p.pixels + 150).clamp(0.0, p.maxScrollExtent));
    await tester.pump(const Duration(milliseconds: 60));
  }
  if (target.evaluate().isNotEmpty) {
    await tester.ensureVisible(target.first);
    await tester.pump(const Duration(milliseconds: 120));
    return;
  }
  final texts = tester
      .widgetList<Text>(find.byType(Text))
      .map((w) => w.data)
      .whereType<String>()
      .toList();
  fail('Target not found in Settings ListView; Text widgets: $texts');
}

void main() {
  setUpAll(() async {
    await installPlatformMocks();
  });

  setUp(() async {
    // Re-install mocks before EVERY test so secure storage map (created per call)
    // is isolated between tests — previous tests that leave tokens must not cause
    // subsequent tests to auto-restore into an authenticated AppShell.
    await installPlatformMocks();
  });

  testWidgets(
      'Login screen: validation blocks empty form; failed login shows error and never wipes existing tokens',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(() async {
      await tester.binding.setSurfaceSize(null);
      tester.view.reset();
    });

    final h = WidgetHarness();
    addTearDown(() => h.dispose(tester));
    await h.initPlayer();
    await h.auth.restore(); // no tokens -> unauthenticated
    // Simulate an existing session token stored on device while user is on login screen.
    await h.api.tokens
        .writePair('existing-access-token', 'existing-refresh-token');

    await tester.pumpWidget(
        ProviderScope(overrides: h.overrides(), child: const MusicBoxApp()));
    await _pumpUntil(tester, () => find.text('Sign in').evaluate().isNotEmpty);
    expect(find.text('MusicBox'), findsWidgets);

    // Toggle server URL field and test URL validation.
    await tester.tap(find.textContaining('Server: '));
    await tester.pump(const Duration(milliseconds: 200));
    expect(find.byType(EditableText), findsNWidgets(3));

    await tester.enterText(find.byType(EditableText).at(2), 'ftp://bad-url');
    await tester.tap(find.text('Sign in'));
    await tester.pump(const Duration(milliseconds: 200));
    expect(find.text('Enter http://host:port'), findsOneWidget);
    expect(find.text('Enter your username'), findsOneWidget);
    expect(h.loginAttempts, 0);

    // Enter credentials with wrong password.
    await tester.enterText(
        find.byType(EditableText).at(2), 'http://widget.test');
    await tester.enterText(find.byType(EditableText).at(0), 'admin');
    await tester.enterText(find.byType(EditableText).at(1), 'wrongpass');
    await tester.tap(find.text('Sign in'));
    await _pumpUntil(tester, () => h.auth.error != null);

    expect(find.text('Invalid username or password'), findsOneWidget);
    expect(find.text('Sign in'), findsOneWidget,
        reason: 'Remains on LoginScreen after failed login');
    expect(await h.api.tokens.readAccess(), 'existing-access-token',
        reason: 'Failed login must NOT wipe stored tokens');
    expect(tester.takeException(), isNull);
  });

  testWidgets(
      'Wide desktop journey: login -> home -> play -> now playing/lyrics/EQ -> library/search/playlists/settings -> logout',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final h = WidgetHarness(platform: 'linux');
    addTearDown(() => h.dispose(tester));
    await h.initPlayer();
    await h.auth.restore();

    await tester.pumpWidget(
        ProviderScope(overrides: h.overrides(), child: const MusicBoxApp()));
    await _pumpUntil(tester, () => find.text('Sign in').evaluate().isNotEmpty);

    await tester.enterText(_labelField('Username'), 'admin');
    await tester.enterText(_labelField('Password'), 'CorrectPassword1!');
    await tester.tap(find.text('Sign in'));
    await _pumpUntil(
        tester,
        () =>
            find.text('Play recent').evaluate().isNotEmpty &&
            find.text('First Song').evaluate().isNotEmpty);

    expect(find.textContaining('Welcome back,'), findsOneWidget);
    expect(find.byType(NavigationRail), findsOneWidget);
    expect(find.byType(NavigationBar), findsNothing);
    expect(find.text('Recently added'), findsOneWidget);
    expect(find.text('First Song'), findsWidgets);
    expect(tester.takeException(), isNull);

    // Tap first track -> starts playback and shows PlayerBar.
    await tester.tap(find.text('First Song').first);
    await _pumpUntil(
        tester,
        () =>
            h.player.current != null &&
            h.player.playing &&
            find.byType(PlayerBar).evaluate().isNotEmpty);
    expect(h.player.current?.title, 'First Song');
    expect(h.player.playing, isTrue);
    expect(find.byType(PlayerBar), findsOneWidget);

    // Open Now Playing via PlayerBar.
    await tester.tap(find.byType(PlayerBar));
    await _pumpUntil(
        tester, () => find.text('Now playing').evaluate().isNotEmpty);
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.textContaining('Queue ('), findsOneWidget);

    // Tap queue item at index 2 -> playAt keeps queue intact.
    final thirdInQueue = find.text('Third Song', skipOffstage: false).last;
    await tester.ensureVisible(thirdInQueue);
    await tester.pump(const Duration(milliseconds: 400));
    await tester.tap(thirdInQueue);
    await _pumpUntil(tester, () => h.player.current?.title == 'Third Song');
    expect(h.player.index, 2);
    expect(h.player.queue, hasLength(3));

    // Shuffle toggle in Now Playing changes real app-level shuffle state.
    expect(h.player.shuffleEnabled, isFalse);
    await tester.tap(find.byIcon(Icons.shuffle).first);
    await tester.pump(const Duration(milliseconds: 200));
    expect(h.player.shuffleEnabled, isTrue);
    await tester.tap(find.byIcon(Icons.shuffle).first); // restore off
    await tester.pump(const Duration(milliseconds: 200));

    // Lyrics tab.
    await tester.tap(find.text('Lyrics'));
    await tester.pump(const Duration(milliseconds: 500));
    await _pumpUntil(
        tester, () => find.text('First line').evaluate().isNotEmpty);
    expect(find.text('Second line'), findsOneWidget);
    expect(tester.takeException(), isNull);

    // EQ tab on Linux -> native DSP honestly disabled.
    await tester.tap(find.text('EQ'));
    await tester.pump(const Duration(milliseconds: 500));
    await _pumpUntil(
        tester, () => find.text('Enable equalizer').evaluate().isNotEmpty);
    expect(tester.takeException(), isNull);
    final switchWidget =
        tester.widget<SwitchListTile>(find.byType(SwitchListTile).first);
    expect(switchWidget.onChanged, isNull,
        reason: 'Native EQ toggle disabled when nativeEq unsupported');

    // Back to AppShell.
    await tester.pageBack();
    await tester.pump(const Duration(milliseconds: 400));
    expect(find.text('Recently added'), findsOneWidget);

    // Search section.
    await _tapNav(tester, 'Search');
    final searchField = find.byType(EditableText).first;
    await tester.enterText(searchField, 'Second');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await _pumpUntil(
        tester, () => find.text('Second Song').evaluate().isNotEmpty);
    expect(find.textContaining('Tracks ('), findsOneWidget);

    // Library section + tabs.
    await _tapNav(tester, 'Library');
    await _pumpUntil(
        tester, () => find.text('First Song').evaluate().isNotEmpty);
    await tester.tap(find.text('Albums').first);
    await tester.pump(const Duration(milliseconds: 500));
    await _pumpUntil(tester, () => find.text('AlbumA').evaluate().isNotEmpty);
    await tester.tap(find.text('Artists').first);
    await tester.pump(const Duration(milliseconds: 500));
    await _pumpUntil(tester, () => find.text('ArtistA').evaluate().isNotEmpty);
    await tester.tap(find.text('History').first);
    await tester.pump(const Duration(milliseconds: 500));
    await _pumpUntil(
        tester, () => find.text('First Song').evaluate().isNotEmpty);
    expect(tester.takeException(), isNull);

    // Playlists + detail.
    await _tapNav(tester, 'Playlists');
    await _pumpUntil(
        tester, () => find.text('Road Trip').evaluate().isNotEmpty);
    await tester.tap(find.text('Road Trip'));
    await _pumpUntil(
        tester, () => find.text('Long drives').evaluate().isNotEmpty);
    expect(find.text('First Song'), findsWidgets);
    await tester.pageBack();
    await tester.pump(const Duration(milliseconds: 350));

    // Settings screen: truthful capability matrix, update profile, sign out stops playback.
    await _tapNav(tester, 'Settings');
    await _scrollToVisible(tester, find.text('Crossfade'));
    await _pumpUntil(
        tester, () => find.text('Not available').evaluate().isNotEmpty);
    expect(find.text('Not available'), findsWidgets);
    expect(tester.takeException(), isNull);

    // Update profile display name.
    final displayField = _labelField('Display name');
    await _scrollToVisible(tester, displayField);
    await tester.enterText(displayField, 'Renamed Admin');
    await _scrollToVisible(tester, find.text('Save profile'));
    await tester.tap(find.text('Save profile').last);
    await _pumpUntil(tester, () => h.displayName == 'Renamed Admin');
    expect(h.mePatchCount, greaterThanOrEqualTo(1));

    // Sign out -> stops playback, clears queue, disconnects and returns to LoginScreen.
    await _scrollToVisible(tester, find.text('Sign out'));
    await tester.tap(find.text('Sign out').last);
    await _pumpUntil(tester, () => find.text('Sign in').evaluate().isNotEmpty);
    expect(h.player.playing, isFalse);
    expect(h.player.queue, isEmpty);
    expect(h.player.current, isNull);
    expect(await h.api.tokens.readAccess(), isNull);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
      'Narrow phone layout (360x780) uses NavigationBar, all tabs and Now Playing render without overflow',
      (tester) async {
    tester.view.physicalSize = const Size(360, 780);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final h = WidgetHarness(platform: 'android');
    addTearDown(() => h.dispose(tester));
    // Mock EQ channel for Android switch enabled.
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(
            const MethodChannel('musicbox/eq-widget-test'), (call) async {
      if (call.method == 'attach') {
        return false; // HAL lacks EQ -> nativeActive false honestly
      }
      return true;
    });
    addTearDown(() async {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(
              const MethodChannel('musicbox/eq-widget-test'), null);
    });

    await h.initPlayer();
    await h.auth.login('admin', 'CorrectPassword1!');

    await tester.pumpWidget(
        ProviderScope(overrides: h.overrides(), child: const MusicBoxApp()));
    await _pumpUntil(
        tester, () => find.text('Play recent').evaluate().isNotEmpty);

    expect(find.byType(NavigationBar), findsOneWidget);
    expect(find.byType(NavigationRail), findsNothing);
    expect(tester.takeException(), isNull);

    for (final label in [
      'Search',
      'Library',
      'Playlists',
      'Settings',
      'Home'
    ]) {
      await _tapNav(tester, label);
      await tester.pump(const Duration(milliseconds: 200));
      expect(tester.takeException(), isNull,
          reason: 'No layout exception on narrow tab $label');
    }

    // Play and open Now Playing including EQ sliders at 360px width.
    await tester.tap(find.text('First Song').first);
    await _pumpUntil(tester,
        () => h.player.playing && find.byType(PlayerBar).evaluate().isNotEmpty);
    await tester.tap(find.byType(PlayerBar));
    await _pumpUntil(
        tester, () => find.text('Now playing').evaluate().isNotEmpty);
    await tester.pump(const Duration(milliseconds: 300));
    expect(tester.takeException(), isNull,
        reason: 'Now Playing player tab fits phone width');

    await tester.tap(find.text('EQ'));
    await tester.pump(const Duration(milliseconds: 500));
    await _pumpUntil(
        tester, () => find.text('Enable equalizer').evaluate().isNotEmpty);
    await tester.pump(const Duration(milliseconds: 300));
    expect(tester.takeException(), isNull,
        reason: 'EQ tab sliders fit 360px phone width');
  });

  testWidgets(
      'Android native EQ switch enables real DSP state in Now Playing when attach confirms true',
      (tester) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final h = WidgetHarness(platform: 'android');
    addTearDown(() => h.dispose(tester));
    final channelCalls = <String>[];
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(
            const MethodChannel('musicbox/eq-widget-test'), (call) async {
      channelCalls.add(call.method);
      if (call.method == 'attach') {
        final session = (call.arguments as Map)['audioSessionId'];
        return session != null && session > 0;
      }
      return true;
    });
    addTearDown(() async {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(
              const MethodChannel('musicbox/eq-widget-test'), null);
    });

    await h.initPlayer();
    h.backend.audioSessionId = 4242;
    await h.auth.login('admin', 'CorrectPassword1!');
    await h.player.hydrateSettings({'volume': 0.5}, userId: 'u1');
    await h.library.refresh();
    await h.player.playQueue(h.library.tracks, 0);
    h.backend.emitAudioSessionId(4242);
    await _waitForReal(() => h.eq.nativeActive);

    expect(h.eq.nativeActive, isTrue,
        reason:
            'EQ attached with real session and confirmed true from channel');

    await tester.pumpWidget(ProviderScope(
      overrides: h.overrides(),
      child: const MaterialApp(home: NowPlayingScreen()),
    ));
    await _pumpUntil(tester, () => find.text('EQ').evaluate().isNotEmpty);
    await tester.tap(find.text('EQ').first);
    await tester.pump(const Duration(milliseconds: 600));
    await _pumpUntil(
        tester, () => find.text('Enable equalizer').evaluate().isNotEmpty);
    await tester.pump(const Duration(milliseconds: 300));
    expect(tester.takeException(), isNull);

    final sw = find.byType(SwitchListTile).first;
    expect(tester.widget<SwitchListTile>(sw).onChanged, isNotNull);
    await tester.tap(find.text('Enable equalizer'));
    await _pumpUntil(tester, () => h.eq.enabled);
    expect(h.eq.enabled, isTrue,
        reason: 'Switch toggles real DSP enabled state when nativeActive');
    expect(channelCalls, contains('setEnabled'));
  });
  testWidgets(
      'Password change revokes local session, stops playback and returns to LoginScreen',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final h = WidgetHarness(platform: 'linux');
    addTearDown(() => h.dispose(tester));
    await h.initPlayer();
    await h.auth.login('admin', 'CorrectPassword1!');

    await tester.pumpWidget(
        ProviderScope(overrides: h.overrides(), child: const MusicBoxApp()));
    await _pumpUntil(
        tester, () => find.text('First Song').evaluate().isNotEmpty);

    await tester.tap(find.text('First Song').first);
    await _pumpUntil(tester, () => h.player.playing);

    await _tapNav(tester, 'Settings');
    await _pumpUntil(
        tester, () => _labelField('Current password').evaluate().isNotEmpty);
    await _scrollToVisible(tester, _labelField('Current password'));
    await tester.enterText(
        _labelField('Current password'), 'CorrectPassword1!');
    await _scrollToVisible(tester, _labelField('New password'));
    await tester.enterText(_labelField('New password'), 'NewPassword123!');

    await _scrollToVisible(tester, find.text('Change password'));
    await tester.tap(find.text('Change password').last);

    await _pumpUntil(
        tester,
        () =>
            h.auth.status == AuthStatus.unauthenticated &&
            find.text('Sign in').evaluate().isNotEmpty);
    expect(h.player.playing, isFalse);
    expect(h.player.queue, isEmpty);
    expect(await h.api.tokens.readAccess(), isNull);
    expect(find.textContaining('Password changed.'), findsWidgets);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
      'External session end (e.g. refresh 401) updates UI auth state and stops playback',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final h = WidgetHarness(platform: 'linux');
    addTearDown(() => h.dispose(tester));
    await h.initPlayer();
    await h.auth.login('admin', 'CorrectPassword1!');

    await tester.pumpWidget(
        ProviderScope(overrides: h.overrides(), child: const MusicBoxApp()));
    await _pumpUntil(
        tester, () => find.text('Play recent').evaluate().isNotEmpty);
    expect(h.auth.isAuthenticated, isTrue);

    await h.api.clearSession();
    await _pumpUntil(
        tester,
        () =>
            h.auth.status == AuthStatus.unauthenticated &&
            find.text('Sign in').evaluate().isNotEmpty);
    expect(h.auth.user, isNull);
    expect(tester.takeException(), isNull);
  });
}

Future<void> _waitForReal(bool Function() cond) async {
  final end = DateTime.now().add(const Duration(seconds: 3));
  while (!cond() && DateTime.now().isBefore(end)) {
    await Future<void>.delayed(const Duration(milliseconds: 20));
  }
}
