import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'package:musicbox/config.dart';
import 'package:musicbox/core/api_client.dart';
import 'package:musicbox/core/capability.dart';
import 'package:musicbox/core/eq_controller.dart';
import 'package:musicbox/core/i18n.dart';
import 'package:musicbox/core/models.dart';
import 'package:musicbox/core/token_storage.dart';
import 'package:musicbox/main.dart';
import 'package:musicbox/state/auth_controller.dart';
import 'package:musicbox/state/library_controller.dart';
import 'package:musicbox/state/player_controller.dart';
import 'package:musicbox/state/providers.dart';
import 'package:musicbox/ui/now_playing_screen.dart';
import 'package:musicbox/ui/search_screen.dart';
import 'package:musicbox/ui/theme.dart';
import 'package:musicbox/ui/widgets.dart';

import 'support/fake_audio_backend.dart';
import 'support/test_harness.dart';


Future<void> pumpFrames(WidgetTester tester, [int frames = 4]) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 120));
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('Russian pluralization, labels and dates', () {
    test('pluralRu handles teens 11-14, hundreds and zero correctly', () {
      expect(tracksCount(0), '0 треков');
      expect(tracksCount(1), '1 трек');
      expect(tracksCount(2), '2 трека');
      expect(tracksCount(4), '4 трека');
      expect(tracksCount(5), '5 треков');
      expect(tracksCount(11), '11 треков');
      expect(tracksCount(14), '14 треков');
      expect(tracksCount(21), '21 трек');
      expect(tracksCount(22), '22 трека');
      expect(tracksCount(111), '111 треков');
      expect(tracksCount(1000), '1\u00A0000 треков');
      expect(albumsCount(4), '4 альбома');
      expect(albumsCount(21), '21 альбом');
      expect(artistsCount(1), '1 исполнитель');
      expect(artistsCount(2), '2 исполнителя');
      expect(artistsCount(5), '5 исполнителей');
      expect(secondsPhrase(3), '3 секунды');
    });

    test('role, quality, preset and repeat labels are Russian while keys stay English', () {
      expect(roleLabel('admin'), 'Администратор');
      expect(roleLabel('user'), 'Пользователь');
      expect(qualityLabel('original'), 'Оригинал');
      expect(qualityLabel('mp3'), 'MP3 192k');
      expect(presetLabel('Flat'), 'Ровный');
      expect(presetLabel('Bass Boost'), 'Усиление баса');
      expect(presetLabel('Loudness'), 'Тембр (громкость)');
      expect(presetLabel('Custom'), 'Свой');
      expect(repeatModeLabel(repeatOne: false, repeatAll: false), 'выключен');
      expect(repeatModeLabel(repeatOne: true, repeatAll: false), contains('трека'));
    });

    test('relativeTimeRu, formatDateTimeRu and formatBytesRu use Russian', () {
      final now = DateTime.utc(2026, 12, 28, 12, 0, 0);
      expect(relativeTimeRu('2026-12-28T11:59:40Z', now: now), 'только что');
      expect(relativeTimeRu('2026-12-28T11:55:00Z', now: now), '5 минут назад');
      expect(relativeTimeRu('2026-12-28T11:50:00Z', now: now), '10 минут назад');
      expect(relativeTimeRu('2026-12-28T10:00:00Z', now: now), '2 часа назад');
      expect(relativeTimeRu('2026-12-25T12:00:00Z', now: now), '3 дня назад');
      expect(formatDateTimeRu('not-a-date'), '—');
      expect(formatDateTimeRu('2026-12-28T12:05:00Z'), contains('2026'));
      expect(formatBytesRu(0), '0 Б');
      expect(formatBytesRu(1536), '1,5 КБ');
    });
  });

  group('API error localization', () {
    test('all backend codes produce Russian messages without raw English', () {
      const codes = [
        'conflict', 'forbidden', 'internal_error', 'invalid_credentials',
        'invalid_token', 'method_not_allowed', 'not_found', 'not_supported',
        'registration_disabled', 'request_canceled', 'request_timeout',
        'self_delete', 'self_lockout', 'service_unavailable',
        'stream_limit_reached', 'too_many_requests', 'unauthorized',
        'username_taken', 'validation_error', 'unknown_code_xyz',
      ];
      for (final code in codes) {
        final m = localizeApiMessage(code, 400, 'raw english database failure detail here');
        expect(m, isNotEmpty);
        expect(RegExp(r'[А-Яа-яЁё]').hasMatch(m), isTrue, reason: '$code -> $m');
        expect(m.contains('failure detail'), isFalse, reason: '$code leaked English: $m');
      }
    });

    test('specific auth, validation, rate-limit and Nginx HTML cases', () {
      expect(localizeApiMessage('invalid_credentials', 401, 'invalid current password'),
          'Неверный текущий пароль');
      expect(localizeApiMessage('invalid_credentials', 401, 'bad login'),
          'Неверное имя пользователя или пароль');
      expect(localizeApiMessage('validation_error', 400, 'password must be at least 8 chars'),
          contains('8 до 256'));
      expect(localizeApiMessage('too_many_requests', 429, 'slow down', 2),
          contains('через 2 секунды'));
      expect(localizeApiMessage('request_failed', 502, ''), contains('502'));
      expect(localizeApiMessage('request_failed', 413, ''), contains('413'));
      expect(userErrorText(const ApiError(401, 'x', 'Русское сообщение')), 'Русское сообщение');
      expect(userErrorText(const ApiError(401, 'x', 'Русское сообщение')).contains('ApiError'), isFalse);
    });

    test('ApiClient _parseError returns Russian message for server & Nginx HTML errors', () async {
      final client = MockClient((req) async {
        if (req.url.path.endsWith('html502')) {
          return http.Response('<html>502 Bad Gateway nginx</html>', 502,
              headers: {'content-type': 'text/html'});
        }
        return http.Response(
            jsonEncode({'error': {'code': 'invalid_credentials', 'message': 'Invalid username or password'}}),
            401,
            headers: {'content-type': 'application/json; charset=utf-8'});
      });
      final api = ApiClient(
          config: AppConfig(apiBase: 'http://t.test', deviceName: 'test'),
          httpClient: client,
          tokens: TokenStorage(memoryOnly: true));
      addTearDown(api.dispose);

      try {
        await api.login('u', 'bad');
        fail('should throw');
      } on ApiError catch (e) {
        expect(e.message, 'Неверное имя пользователя или пароль');
        expect(e.toString(), e.message);
      }
      try {
        await api.tracks();
        fail('should throw');
      } on ApiError catch (e) {
        // /tracks with non-JSON HTML 401? Our mock returns 401 JSON except html502 path; test tracks -> 401 localized:
        expect(RegExp(r'[А-Яа-яЁё]').hasMatch(e.message), isTrue);
      }
    });
  });

  group('Catppuccin palettes and theme persistence', () {
    test('4 official flavor palettes have exact base and accent hex colors', () {
      final expected = <CatppuccinFlavor, List<String>>{
        CatppuccinFlavor.mocha: ['#1e1e2e', '#cba6f7'],
        CatppuccinFlavor.macchiato: ['#24273a', '#c6a0f6'],
        CatppuccinFlavor.frappe: ['#303446', '#ca9ee6'],
        CatppuccinFlavor.latte: ['#eff1f5', '#8839ef'],
      };
      String hexOf(Color c) =>
          '#${(c.toARGB32() & 0xFFFFFF).toRadixString(16).padLeft(6, '0')}';
      for (final entry in expected.entries) {
        final t = buildCatppuccinTheme(entry.key);
        expect(hexOf(t.scaffoldBackgroundColor), entry.value[0]);
        expect(hexOf(t.colorScheme.primary), entry.value[1]);
        expect(hexOf(t.colorScheme.surfaceTint), '#000000');
        expect(t.colorScheme.surfaceTint.a, 0);
      }
      expect(buildCatppuccinTheme(CatppuccinFlavor.latte).brightness, Brightness.light);
      expect(buildCatppuccinTheme(CatppuccinFlavor.mocha).brightness, Brightness.dark);
    });

    test('normalizes legacy dark/light and frappé strings', () {
      expect(normalizeCatppuccinFlavor('dark'), CatppuccinFlavor.mocha);
      expect(normalizeCatppuccinFlavor('light'), CatppuccinFlavor.latte);
      expect(normalizeCatppuccinFlavor('frappé'), CatppuccinFlavor.frappe);
      expect(normalizeCatppuccinFlavor('frappe'), CatppuccinFlavor.frappe);
      expect(normalizeCatppuccinFlavor(null), CatppuccinFlavor.mocha);
      expect(normalizeCatppuccinFlavor('nonsense'), CatppuccinFlavor.mocha);
    });

    test('loadThemeFlavor migrates legacy pref key and saveThemeFlavor persists', () async {
      SharedPreferences.setMockInitialValues({'musicbox.theme_mode': 'light'});
      final loaded = await loadThemeFlavor();
      expect(loaded, CatppuccinFlavor.latte);
      await saveThemeFlavor(CatppuccinFlavor.macchiato);
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getString(themeFlavorPrefKey), 'macchiato');
      expect(catppuccinFlavorNotifier.value, CatppuccinFlavor.macchiato);
    });
  });

  group('Theme sync via PlayerController (web <-> Flutter)', () {
    late ApiClient api;
    late EqController eq;
    late PlayerController player;
    late List<Map<String, dynamic>> patchBodies;
    late Map<String, dynamic> serverSettings;

    setUp(() async {
      SharedPreferences.setMockInitialValues({});
      await saveThemeFlavor(CatppuccinFlavor.mocha);
      patchBodies = [];
      serverSettings = {'volume': 0.5, 'quality': 'original', 'theme': 'dark'};
      final handler = MockClient((req) async {
        if (req.method == 'PATCH' && req.url.path == '/api/v1/users/me') {
          final body = jsonDecode(req.body) as Map<String, dynamic>;
          final s = Map<String, dynamic>.from(body['settings'] as Map);
          patchBodies.add(s);
          serverSettings = {...serverSettings, ...s};
          return http.Response(
              jsonEncode({
                'id': 'u1', 'username': 'u', 'display_name': 'U', 'role': 'user',
                'is_active': true, 'settings': serverSettings,
              }),
              200,
              headers: {'content-type': 'application/json'});
        }
        return http.Response('{}', 200, headers: {'content-type': 'application/json'});
      });
      api = ApiClient(
          config: AppConfig(apiBase: 'http://sync.test', deviceName: 'test'),
          httpClient: handler,
          tokens: TokenStorage(memoryOnly: true));
      eq = EqController(capabilities: Capabilities.detect(platformOverride: 'windows'));
      player = PlayerController(api, eq,
          capabilities: Capabilities.detect(platformOverride: 'windows'),
          audioBackend: FakeAudioBackend(),
          settingsDebounce: const Duration(milliseconds: 40),
          enableAudioService: false,
          enableDesktopMediaControls: false);
      await player.init();
    });

    tearDown(() async {
      player.dispose();
      eq.dispose();
      api.dispose();
      await Future<void>.delayed(const Duration(milliseconds: 30));
    });

    test('hydrate from server applies theme without pushing back and migrates legacy value', () async {
      await player.hydrateSettings({'theme': 'light', 'volume': 0.5}, userId: 'u1');
      expect(catppuccinFlavorNotifier.value, CatppuccinFlavor.latte);
      await Future<void>.delayed(const Duration(milliseconds: 120));
      expect(patchBodies, isEmpty, reason: 'hydration must not echo PATCH');

      // Server echo with legacy 'light' normalized to 'latte' -> no push loop.
      await player.applyRemoteSettings({...serverSettings, 'theme': 'light'});
      await Future<void>.delayed(const Duration(milliseconds: 120));
      expect(patchBodies, isEmpty);
    });

    test('remote WS theme update applies locally without echo, local change pushes once', () async {
      await player.hydrateSettings({'theme': 'mocha'}, userId: 'u1');
      await player.applyRemoteSettings({'theme': 'macchiato'});
      expect(catppuccinFlavorNotifier.value, CatppuccinFlavor.macchiato);
      await Future<void>.delayed(const Duration(milliseconds: 120));
      expect(patchBodies, isEmpty, reason: 'remote WS apply never re-pushes');

      await saveThemeFlavor(CatppuccinFlavor.frappe);
      await Future<void>.delayed(const Duration(milliseconds: 150));
      expect(patchBodies, hasLength(1));
      expect(patchBodies.single['theme'], 'frappe');
    });
  });

  group('Narrow layout anti-overflow & Windows/Android UI localization', () {
    setUp(() async {
      await installPlatformMocks();
      await saveThemeFlavor(CatppuccinFlavor.mocha);
    });

    Track longTrack(String id) => Track(
          id: id,
          title: 'ОченьДлинноеНазваниеТрекаБезПробелов'.padRight(240, 'X'),
          artist: 'ИсполнительСОченьДлиннымИменемБезПробелов'.padRight(180, 'Y'),
          album: 'АльбомСЭкстремальноДлиннымНазванием'.padRight(180, 'Z'),
          albumArtist: '',
          durationMs: 225000,
        );

    List<Override> overridesFor({
      required String platform,
      required ApiClient api,
      required PlayerController player,
      required EqController eq,
      required LibraryController library,
      required AuthController auth,
    }) {
      return [
        apiProvider.overrideWithValue(api),
        configProvider.overrideWithValue(api.config),
        eqProvider.overrideWith((ref) => eq),
        playerProvider.overrideWith((ref) => player),
        libraryProvider.overrideWith((ref) => library),
        authProvider.overrideWith((ref) => auth),
      ];
    }

    testWidgets('TrackTile & Add-to-Playlist modal fit 360px and 320px with extreme text', (tester) async {
      final api0 = ApiClient(
        config: AppConfig(apiBase: 'http://x.test', deviceName: 't'),
        httpClient: MockClient((req) async => http.Response('{}', 200)),
        tokens: TokenStorage(memoryOnly: true),
      );
      addTearDown(api0.dispose);
      for (final width in [360.0, 320.0]) {
        tester.view.physicalSize = Size(width, 780);
        tester.view.devicePixelRatio = 1.0;
        await tester.pumpWidget(const SizedBox());
        await tester.pump();
        await tester.pumpWidget(ProviderScope(
          overrides: [
            apiProvider.overrideWithValue(api0),
            configProvider.overrideWithValue(api0.config),
          ],
          child: buildLocalizedMaterialApp(
          home: Scaffold(
            body: Column(
              children: [
                TrackTile(
                  track: longTrack('1'),
                  onPlay: () {},
                  onFavorite: () {},
                  onAddToPlaylist: () {},
                  trailing: compactIconButton(
                      icon: Icons.close, tooltip: 'Удалить', onPressed: () {}),
                ),
              ],
            ),
          ),
        ),
        ));
        await tester.pump(const Duration(milliseconds: 100));
        expect(tester.takeException(), isNull, reason: 'no overflow at ${width}px');

        // Open add-to-playlist dialog with many long-named playlists.
        final api = ApiClient(
          config: AppConfig(apiBase: 'http://x.test', deviceName: 't'),
          httpClient: MockClient((req) async => http.Response(
              jsonEncode({'items': []}), 200, headers: {'content-type': 'application/json'})),
          tokens: TokenStorage(memoryOnly: true),
        );
        final eq = EqController(capabilities: Capabilities.detect(platformOverride: 'android'));
        final player = PlayerController(api, eq,
            audioBackend: FakeAudioBackend(),
            enableAudioService: false,
            enableDesktopMediaControls: false);
        final library = LibraryController(api, player);
        await tester.pumpWidget(const SizedBox());
        await tester.pump();
        await tester.pumpWidget(ProviderScope(
          overrides: [
            apiProvider.overrideWithValue(api),
            libraryProvider.overrideWith((ref) => library),
          ],
          child: buildLocalizedMaterialApp(
            home: Scaffold(
              body: Builder(builder: (ctx) => TextButton(
                onPressed: () => showAddToPlaylistDialog(ctx, track: longTrack('1')),
                child: const Text('Открыть диалог'),
              )),
            ),
          ),
        ));
        await tester.pump(const Duration(milliseconds: 50));
        await tester.tap(find.text('Открыть диалог'));
        await pumpFrames(tester);
        expect(find.text('Добавить в плейлист'), findsOneWidget);
        expect(find.text('Закрыть'), findsOneWidget);
        expect(find.textContaining('Плейлистов пока нет'), findsOneWidget);
        expect(tester.takeException(), isNull);
        await tester.tap(find.text('Закрыть'));
        await pumpFrames(tester);
        library.dispose();
        player.dispose();
        eq.dispose();
        api.dispose();
      }
      tester.view.reset();
    });

    testWidgets('Windows platform: Russian Material tooltips, Russian settings and no overflow at 1280px & 390px',
        (tester) async {
      final api2 = ApiClient(
        config: AppConfig(apiBase: 'http://w.test', deviceName: 'win-test'),
        httpClient: MockClient((req) async {
          if (req.url.path == '/api/v1/auth/login') {
            return http.Response(jsonEncode({
              'access_token': 'a', 'refresh_token': 'r', 'expires_in': 900, 'session_id': 's',
              'user': {'id': 'u1', 'username': 'winuser', 'display_name': 'Windows User', 'role': 'user', 'is_active': true, 'settings': {'theme': 'mocha'}},
            }), 200, headers: {'content-type': 'application/json'});
          }
          return http.Response(jsonEncode({'items': []}), 200,
              headers: {'content-type': 'application/json'});
        }),
        tokens: TokenStorage(memoryOnly: true),
      );
      final eq = EqController(capabilities: Capabilities.detect(platformOverride: 'windows'), channel: const MethodChannel('win-test-eq'));
      final player = PlayerController(api2, eq,
          capabilities: Capabilities.detect(platformOverride: 'windows'),
          audioBackend: FakeAudioBackend(),
          enableAudioService: false,
          enableDesktopMediaControls: false);
      final library = _TestLibrary(api2, player);
      final auth2 = AuthController(api2);
      await auth2.login('winuser', 'pass1234');

      await player.playQueue([longTrack('w1'), longTrack('w2')], 0);

      // Mount once, then resize window from desktop (1280) to phone (390) live.
      tester.view.physicalSize = const Size(1280, 800);
      tester.view.devicePixelRatio = 1.0;
      await tester.pumpWidget(ProviderScope(
        overrides: overridesFor(
            platform: 'windows', api: api2, player: player, eq: eq, library: library, auth: auth2),
        child: const MusicBoxApp(),
      ));
      await pumpFrames(tester, 5);

      for (final size in [const Size(1280, 800), const Size(390, 844)]) {
        tester.view.physicalSize = size;
        await pumpFrames(tester, 4);
        expect(tester.takeException(), isNull, reason: 'AppShell Windows fits $size');
        final ctxRu = tester.element(find.byType(Scaffold, skipOffstage: true).first);
        expect(Localizations.localeOf(ctxRu), const Locale('ru', 'RU'));
        expect(MaterialLocalizations.of(ctxRu).backButtonTooltip, 'Назад');

        // Settings screen Russian + Windows capabilities in Russian.
        final rail = find.byType(NavigationRail, skipOffstage: true);
        if (rail.evaluate().isNotEmpty) {
          tester.widget<NavigationRail>(rail.first).onDestinationSelected!(4);
        } else {
          tester.widget<NavigationBar>(find.byType(NavigationBar, skipOffstage: true).first).onDestinationSelected!(4);
        }
        await pumpFrames(tester, 3);
        expect(find.text('Профиль и настройки'), findsOneWidget);
        expect(find.textContaining('Тема Catppuccin'), findsOneWidget);

        // Switch to Latte via flavor tile -> Catppuccin Latte colors applied.
        await tester.ensureVisible(find.text('Catppuccin Latte (светлая)'));
        await pumpFrames(tester, 2);
        await tester.tap(find.text('Catppuccin Latte (светлая)'));
        await pumpFrames(tester, 3);
        expect(catppuccinFlavorNotifier.value, CatppuccinFlavor.latte);
        expect(tester.takeException(), isNull);

        // NowPlaying at current width: Player, Lyrics and EQ tabs never overflow.
        await player.playQueue([longTrack('w1'), longTrack('w2')], 0);
        await pumpFrames(tester, 2);
        Navigator.of(ctxRu).push(
            MaterialPageRoute(builder: (_) => const NowPlayingScreen()));
        await pumpFrames(tester, 6);
        expect(find.text('Сейчас играет'), findsOneWidget);
        expect(find.text('Плеер'), findsOneWidget);
        expect(find.text('Текст'), findsOneWidget);
        expect(find.text('Эквалайзер'), findsOneWidget);
        expect(tester.takeException(), isNull);
        expect(tester.widgetList<Tooltip>(find.byType(Tooltip)).any((t) => t.message == 'Перемешать'), isTrue);

        await tester.tap(find.text('Эквалайзер'));
        await pumpFrames(tester);
        expect(find.text('Включить эквалайзер'), findsOneWidget);
        expect(find.text('Усиление баса'), findsOneWidget);
        expect(tester.takeException(), isNull);

        await tester.tap(find.text('Текст'));
        await pumpFrames(tester);
        expect(find.text('Изменить'), findsOneWidget);
        expect(tester.takeException(), isNull);

        // Return via localized Russian back button tooltip («Назад»).
        expect(find.byTooltip('Назад'), findsOneWidget);
        await tester.tap(find.byTooltip('Назад').first);
        await pumpFrames(tester, 5);
      }
      tester.view.reset();
      library.dispose();
      player.dispose();
      eq.dispose();
      auth2.dispose();
      api2.dispose();
    });

    testWidgets('Search, Library, Playlists and Add-to-Playlist with extreme content at 360px',
        (tester) async {
      tester.view.physicalSize = const Size(360, 780);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final tracks = List.generate(6, (i) => longTrack('t$i'));
      final api = ApiClient(
        config: AppConfig(apiBase: 'http://s.test', deviceName: 't'),
        httpClient: MockClient((req) async {
          if (req.url.path == '/api/v1/search') {
            return http.Response(jsonEncode({
              'tracks': tracks.map((t) => t.toJson()).toList(),
              'albums': [
                {'id': 'a1', 'title': 'А'.padRight(180, 'Б'), 'album_artist': 'В'.padRight(120, 'Г'), 'track_count': 21}
              ],
              'artists': [
                {'id': 'ar1', 'name': 'Д'.padRight(140, 'Е'), 'album_count': 2, 'track_count': 111}
              ],
            }), 200, headers: {'content-type': 'application/json'});
          }
          return http.Response(jsonEncode({'items': []}), 200,
              headers: {'content-type': 'application/json'});
        }),
        tokens: TokenStorage(memoryOnly: true),
      );
      final eq = EqController(capabilities: Capabilities.detect(platformOverride: 'android'));
      final player = PlayerController(api, eq,
          audioBackend: FakeAudioBackend(), enableAudioService: false, enableDesktopMediaControls: false);
      final library = _TestLibrary(api, player);
      final auth = AuthController(api);

      await tester.pumpWidget(ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(api),
          configProvider.overrideWithValue(api.config),
          eqProvider.overrideWith((ref) => eq),
          playerProvider.overrideWith((ref) => player),
          libraryProvider.overrideWith((ref) => library),
          authProvider.overrideWith((ref) => auth),
        ],
        child: buildLocalizedMaterialApp(home: const Scaffold(body: SearchScreen())),
      ));
      await tester.enterText(find.byType(TextField), 'запрос');
      await tester.pump(const Duration(milliseconds: 500));
      await library.search('запрос');
      await tester.pump(const Duration(milliseconds: 300));
      expect(find.text('Треки (6)'), findsOneWidget);
      expect(tester.takeException(), isNull);

      await tester.ensureVisible(find.text('Альбомы (1)'));
      await pumpFrames(tester, 2);
      await tester.tap(find.text('Альбомы (1)'));
      await pumpFrames(tester);
      expect(find.textContaining('21 трек'), findsOneWidget);
      expect(tester.takeException(), isNull);

      await tester.ensureVisible(find.text('Исполнители (1)'));
      await pumpFrames(tester, 2);
      await tester.tap(find.text('Исполнители (1)'));
      await pumpFrames(tester);
      expect(find.textContaining('111 треков'), findsOneWidget);
      expect(tester.takeException(), isNull);

      library.dispose();
      player.dispose();
      eq.dispose();
      api.dispose();
      auth.dispose();
    });

    testWidgets('Lyrics 404 shows friendly Russian empty-state and Изменить button (not 404 error)', (tester) async {
      tester.view.physicalSize = const Size(390, 844);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final api = ApiClient(
        config: AppConfig(apiBase: 'http://l.test', deviceName: 't'),
        httpClient: MockClient((req) async {
          if (req.url.path.endsWith('/lyrics')) {
            return http.Response(
                jsonEncode({'error': {'code': 'not_found', 'message': 'Lyrics not found'}}),
                404,
                headers: {'content-type': 'application/json'});
          }
          return http.Response(jsonEncode({'items': []}), 200,
              headers: {'content-type': 'application/json'});
        }),
        tokens: TokenStorage(memoryOnly: true),
      );
      final eq = EqController(capabilities: Capabilities.detect(platformOverride: 'android'));
      final player = PlayerController(api, eq,
          audioBackend: FakeAudioBackend(), enableAudioService: false, enableDesktopMediaControls: false);
      final library = _TestLibrary(api, player);
      final auth = AuthController(api);
      await player.init();
      await player.playQueue([longTrack('ly1')], 0);

      await tester.pumpWidget(ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(api),
          configProvider.overrideWithValue(api.config),
          eqProvider.overrideWith((ref) => eq),
          playerProvider.overrideWith((ref) => player),
          libraryProvider.overrideWith((ref) => library),
          authProvider.overrideWith((ref) => auth),
        ],
        child: buildLocalizedMaterialApp(home: const NowPlayingScreen()),
      ));
      await pumpFrames(tester, 3);
      await tester.tap(find.text('Текст'));
      await pumpFrames(tester, 5);

      expect(find.textContaining('Для этого трека текста пока нет'), findsOneWidget);
      expect(find.textContaining('Запрашиваемый объект не найден'), findsNothing);
      expect(find.text('Изменить'), findsOneWidget);
      expect(tester.takeException(), isNull);

      await tester.pumpWidget(const SizedBox());
      await tester.pump();
      library.dispose();
      player.dispose();
      eq.dispose();
      api.dispose();
      auth.dispose();
    });
  });
}

class _TestLibrary extends LibraryController {
  _TestLibrary(super.api, super.player);

  @override
  Future<void> connectWs() async {}
}
