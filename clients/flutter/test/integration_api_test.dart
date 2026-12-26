import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:musicbox/config.dart';
import 'package:musicbox/core/api_client.dart';
import 'package:musicbox/core/eq_controller.dart';
import 'package:musicbox/core/models.dart';
import 'package:musicbox/core/token_storage.dart';
import 'package:musicbox/state/library_controller.dart';
import 'package:musicbox/state/player_controller.dart';

import 'support/fake_audio_backend.dart';

/// In-memory token storage per client instance so multi-session tests never share
/// OS keyring slots or depend on libsecret availability in CI runners.
class _MemTokens extends TokenStorage {
  final Map<String, String> _m = {};

  @override
  Future<String?> readAccess() async => _m['access'];

  @override
  Future<String?> readRefresh() async => _m['refresh'];

  @override
  Future<void> writeAccess(String value) async => _m['access'] = value;

  @override
  Future<void> writeRefresh(String value) async => _m['refresh'] = value;

  @override
  Future<void> writePair(String access, String refresh) async {
    _m['access'] = access;
    _m['refresh'] = refresh;
  }

  @override
  Future<void> clear() async => _m.clear();
}

/// Live end-to-end client smoke against a real MusicBox backend.
///
/// Run with:
///   MUSICBOX_SMOKE_BASE=http://127.0.0.1:18120 \
///   MUSICBOX_SMOKE_USER=admin MUSICBOX_SMOKE_PASSWORD='...' \
///     flutter test test/integration_api_test.dart
///
/// Skips automatically when MUSICBOX_SMOKE_BASE is not set.
void main() {
  final base = Platform.environment['MUSICBOX_SMOKE_BASE'];
  final username = Platform.environment['MUSICBOX_SMOKE_USER'] ?? 'admin';
  final password = Platform.environment['MUSICBOX_SMOKE_PASSWORD'] ??
      'CorrectHorseBatteryStaple1!';

  test(
    'live backend: auth, refresh, catalog/genres, Range/Bearer/transcode streams, '
    'token revocation, playlists, favorites, settings sync, lyrics, WS',
    () async {
      if (base == null || base.isEmpty) {
        markTestSkipped(
            'Set MUSICBOX_SMOKE_BASE to run live backend smoke test');
        return;
      }
      TestWidgetsFlutterBinding.ensureInitialized();
      HttpOverrides.global = null;

      final config =
          AppConfig(apiBase: base, deviceName: 'flutter-integration-test');
      final api = ApiClient(config: config, tokens: _MemTokens());
      addTearDown(api.dispose);

      final auth = await api.login(username, password);
      expect(auth.accessToken, isNotEmpty);
      expect(auth.refreshToken, isNotEmpty);
      final origMe = await api.me();
      expect(origMe.username, username);

      final trackPage = await api.tracks(query: {'limit': '100'});
      expect(trackPage.items, isNotEmpty,
          reason: 'Scan a library root before running smoke test');
      final track = trackPage.items.first;
      expect((await api.track(track.id)).id, track.id);

      final albums = await api.albums(query: {'limit': '20'});
      expect(albums.items, isNotEmpty);
      final artists = await api.artists(query: {'limit': '20'});
      expect(artists.items, isNotEmpty);
      final queryWord = track.title
          .split(RegExp(r'\s+'))
          .firstWhere((w) => w.length >= 2, orElse: () => track.title);
      final search = await api.search(queryWord);
      expect(search.tracks.map((t) => t.id), contains(track.id),
          reason: 'Search for "$queryWord" should find track ${track.title}');
      final albumData = await api.album(albums.items.first.id);
      expect(Json.asList(albumData['tracks']), isNotEmpty);
      final artistData = await api.artist(artists.items.first.id);
      expect(artistData.containsKey('tracks'), isTrue);

      final genres = await api.genres();
      expect(genres, isA<List<String>>());
      expect(genres, isNotEmpty, reason: 'Scanned fixture tracks have genres');
      expect(genres.every((g) => g.isNotEmpty), isTrue,
          reason: 'genres() must parse JSON string items, got $genres');
      Track? withGenre;
      for (final t in trackPage.items) {
        if (t.genre.trim().isNotEmpty) {
          withGenre = t;
          break;
        }
      }
      if (withGenre != null) {
        expect(genres, contains(withGenre.genre),
            reason: 'Track genre ${withGenre.genre} must appear in /genres');
      }

      // 1. Original-first signed stream URL + exact Range bytes.
      final streamToken = await api.streamToken(track.id);
      expect(streamToken.token, isNotEmpty);
      final streamUrl = await api.streamUrl(track.id);
      final rangeRes = await http.get(
        Uri.parse(streamUrl),
        headers: {'Range': 'bytes=0-1023'},
      );
      expect(rangeRes.statusCode, 206,
          reason:
              'Range request on audio file should return 206, got ${rangeRes.statusCode}: ${rangeRes.body}');
      expect(rangeRes.bodyBytes.length, 1024);
      expect(rangeRes.headers['content-type'], startsWith('audio/'));

      // 2. Bearer-authenticated stream works WITHOUT query token too (both routes).
      for (final p in ['/stream/${track.id}', '/tracks/${track.id}/stream']) {
        final bearerRes = await http.get(
          Uri.parse('${config.apiV1}$p'),
          headers: {
            'Authorization': 'Bearer ${auth.accessToken}',
            'Range': 'bytes=0-127',
          },
        );
        expect(bearerRes.statusCode, 206,
            reason:
                'Bearer stream $p failed: ${bearerRes.statusCode} ${bearerRes.body}');
        expect(bearerRes.bodyBytes.length, 128);
      }

      // 3. On-demand MP3 transcode works over signed URL.
      final tcUrl =
          await api.streamUrl(track.id, transcode: 'mp3', bitrate: '128k');
      final tcRes = await http.get(Uri.parse(tcUrl));
      expect(tcRes.statusCode, 200, reason: 'transcode failed: ${tcRes.body}');
      expect(tcRes.headers['content-type'], contains('audio/mpeg'));
      expect(tcRes.bodyBytes.length, greaterThan(500));

      // 4. Session logout revokes stream tokens issued in that session.
      final thirdApi = ApiClient(config: config, tokens: _MemTokens());
      addTearDown(thirdApi.dispose);
      await thirdApi.login(username, password);
      final thirdUrl = await thirdApi.streamUrl(track.id);
      final preLo =
          await http.get(Uri.parse(thirdUrl), headers: {'Range': 'bytes=0-31'});
      expect(preLo.statusCode, 206);
      await thirdApi.logout();
      final postLo = await http.get(Uri.parse(thirdUrl));
      expect(postLo.statusCode, 401,
          reason:
              'Stream token must stop working after issuing session logout');

      // 5. Transparent 401 -> single-flight refresh -> retry.
      await api.tokens.writePair('expired.invalid.access', auth.refreshToken);
      final refreshedPage = await api.tracks(query: {'limit': '5'});
      expect(refreshedPage.items, isNotEmpty);
      final newAccess = await api.tokens.readAccess();
      expect(newAccess, isNotNull);
      expect(newAccess, isNot('expired.invalid.access'));

      // 6. Favorites.
      await api.addFavorite('track', track.id);
      expect(
          (await api.favorites())
              .any((f) => f.itemType == 'track' && f.itemId == track.id),
          isTrue);
      await api.removeFavorite('track', track.id);
      expect(
          (await api.favorites())
              .any((f) => f.itemType == 'track' && f.itemId == track.id),
          isFalse);

      // 7. Playlists.
      final playlist = await api.createPlaylist(
          'Flutter smoke ${DateTime.now().microsecondsSinceEpoch}',
          isPublic: false);
      try {
        await api.addPlaylistTrack(playlist.id, track.id);
        final detail = await api.playlist(playlist.id);
        expect(
            Json.asList(detail['tracks'])
                .map((m) => Json.str(m, 'track_id', Json.str(m, 'id'))),
            contains(track.id));
        await api.removePlaylistTrack(playlist.id, track.id);
        expect(
            Json.asList((await api.playlist(playlist.id))['tracks']), isEmpty);
        expect(
            await api.importPlaylist(playlist.id, '#EXTM3U\n${track.id}\n'), 1);
        final curAccess = await api.tokens.readAccess();
        final exported = await http.get(
            Uri.parse(api.exportPlaylistUrl(playlist.id)),
            headers: {'Authorization': 'Bearer $curAccess'});
        expect(exported.statusCode, 200);
        expect(exported.body, contains('#EXTM3U'));
        expect(exported.body, contains(track.id));
      } finally {
        await api.deletePlaylist(playlist.id);
      }

      // 8. History, profile & settings sync with restoration.
      await api.recordPlay(track.id, durationPlayedMs: 1000);
      expect((await api.history(limit: 10)).any((h) => h.trackId == track.id),
          isTrue);
      expect((await api.mySessions()), isNotEmpty);
      final origVol = origMe.settings?['volume'];
      try {
        final updated = await api.updateMe(displayName: 'Flutter Smoke');
        expect(updated.displayName, 'Flutter Smoke');
        await api.updateMe(settings: {'volume': 0.42});
        final meAfter = await api.me();
        expect(meAfter.settings?['volume'], closeTo(0.42, 1e-6));
      } finally {
        await api.updateMe(displayName: origMe.displayName);
        await api
            .updateMe(settings: {'volume': origVol is num ? origVol : 1.0});
      }

      // 9. Lyrics: save LRC and read parsed lines; restore prior content if present.
      String? prevLyrics;
      try {
        prevLyrics = (await api.lyrics(track.id)).content;
      } catch (_) {
        prevLyrics = null;
      }
      const lrc =
          '[00:00.00]First line\n[00:02.00]Second line\n[00:04.00]Third line\n';
      await api.saveLyrics(track.id, lrc);
      final lyrics = await api.lyrics(track.id);
      expect(lyrics.lines.map((l) => l.text),
          containsAll(['First line', 'Second line', 'Third line']));
      expect(lyrics.lines[1].timeMs, 2000);
      if (prevLyrics != null && prevLyrics.isNotEmpty) {
        await api.saveLyrics(track.id, prevLyrics,
            format: (await api.lyrics(track.id)).format ?? 'lrc');
      }

      // 10. LibraryController + real WebSocket handshake & live event delivery.
      final player = PlayerController(
        api,
        EqController(),
        audioBackend: FakeAudioBackend(),
        enableAudioService: false,
        enableDesktopMediaControls: false,
      );
      addTearDown(player.dispose);
      final library = LibraryController(api, player);
      addTearDown(library.dispose);
      await library.refresh();
      expect(library.tracks.map((t) => t.id), contains(track.id));
      await library.search(queryWord);
      expect(library.searchResult.tracks.map((t) => t.id), contains(track.id));

      await library.connectWs();
      expect(library.wsConnected, isTrue,
          reason: 'WS must only report connected after handshake ready');

      final secondApi = ApiClient(config: config, tokens: _MemTokens());
      addTearDown(secondApi.dispose);
      await secondApi.login(username, password);
      expect(library.favoriteTracks.contains(track.id), isFalse);
      await secondApi.addFavorite('track', track.id);
      final deadline = DateTime.now().add(const Duration(seconds: 6));
      while (!library.favoriteTracks.contains(track.id) &&
          DateTime.now().isBefore(deadline)) {
        await Future<void>.delayed(const Duration(milliseconds: 100));
      }
      expect(library.favoriteTracks.contains(track.id), isTrue,
          reason: 'Second session favorite event must reach first via WS');
      await secondApi.removeFavorite('track', track.id);
      library.disconnectWs();
    },
    timeout: const Timeout(Duration(minutes: 2)),
  );
}
