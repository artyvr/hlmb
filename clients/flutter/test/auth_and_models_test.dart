import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:musicbox/config.dart';
import 'package:musicbox/core/api_client.dart';
import 'package:musicbox/core/models.dart';
import 'package:musicbox/core/token_storage.dart';
import 'package:musicbox/state/auth_controller.dart';

Map<String, dynamic> _userJson(String name,
        {String display = 'Admin', Map<String, dynamic>? settings}) =>
    {
      'id': 'u1',
      'username': name,
      'display_name': display,
      'role': 'admin',
      'is_active': true,
      if (settings != null) 'settings': settings,
    };

void main() {
  test('Track parses replaygain fields and roundtrips toJson/fromJson', () {
    final track = Track.fromJson({
      'id': 't1',
      'title': 'Song',
      'artist': 'Artist',
      'album': 'Album',
      'album_artist': 'Artist',
      'duration_ms': 61000,
      'genre': 'Rock',
      'replaygain_track_gain': -6.5,
      'replaygain_album_gain': -4.25,
    });
    expect(track.replaygainTrackGain, -6.5);
    expect(track.replaygainAlbumGain, -4.25);
    final round = Track.fromJson(track.toJson());
    expect(round.id, 't1');
    expect(round.genre, 'Rock');
    expect(round.replaygainTrackGain, -6.5);
    expect(round.replaygainAlbumGain, -4.25);
  });

  test(
      'parseLrc handles multiple tags and formats ms accurately; formatDuration handles hours',
      () {
    final lines = parseLrc(
        '[00:01.00]Hello\n[00:02.50][00:03.00]World\n[01:02.5]Fraction\nbad');
    expect(lines.map((l) => l.timeMs), [1000, 2500, 3000, 62500]);
    expect(formatDuration(3661000), '1:01:01');
    expect(formatDuration(5000), '0:05');
  });

  test(
      'AuthController.restore on 401 clears session; on 503/network keeps tokens for retry',
      () async {
    var mode = 'unauthorized';
    final client = MockClient((request) async {
      if (request.url.path == '/api/v1/users/me') {
        if (mode == 'ok') {
          return http.Response(
              jsonEncode(_userJson('admin', settings: {'volume': 0.5})), 200,
              headers: {'content-type': 'application/json'});
        }
        if (mode == 'unauthorized') {
          return http.Response(
              '{"error":{"code":"unauthorized","message":"invalid"}}', 401,
              headers: {'content-type': 'application/json'});
        }
        return http.Response(
            '{"error":{"code":"unavailable","message":"server down"}}', 503,
            headers: {'content-type': 'application/json'});
      }
      if (request.url.path == '/api/v1/auth/refresh') {
        // Refresh returns transient 503 in server-down mode, 401 in unauthorized mode.
        return http.Response(
          '{"error":{"code":"invalid_token","message":"bad"}}',
          mode == 'unauthorized' ? 401 : 503,
          headers: {'content-type': 'application/json'},
        );
      }
      return http.Response('{}', 200,
          headers: {'content-type': 'application/json'});
    });

    final tokens = TokenStorage(memoryOnly: true);
    final api = ApiClient(
      config: AppConfig(apiBase: 'http://example.test', deviceName: 'test'),
      httpClient: client,
      tokens: tokens,
    );
    await tokens.writePair('expired-access', 'refresh-token');
    final auth = AuthController(api);

    await auth.restore();
    expect(auth.status, AuthStatus.unauthenticated);
    expect(await tokens.readRefresh(), isNull,
        reason: '401 invalid session clears refresh token');

    // Now simulate server-down transient failure with cached tokens.
    await tokens.writePair('cached-access', 'cached-refresh');
    mode = 'down';
    await auth.restore();
    expect(auth.status, AuthStatus.unauthenticated);
    expect(auth.error, isNotNull);
    expect(await tokens.readRefresh(), 'cached-refresh',
        reason: 'Transient 503 keeps tokens cached');

    // Server recovers -> restore succeeds and user authenticated.
    mode = 'ok';
    await auth.restore();
    expect(auth.status, AuthStatus.authenticated);
    expect(auth.user?.username, 'admin');
  });
}
