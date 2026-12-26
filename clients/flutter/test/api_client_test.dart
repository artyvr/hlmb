import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:musicbox/config.dart';
import 'package:musicbox/core/api_client.dart';
import 'package:musicbox/core/token_storage.dart';

Map<String, String> get _jsonHeaders => {'content-type': 'application/json'};

Map<String, dynamic> _authJson(String access, String refresh,
        {String userId = 'u1', String username = 'admin'}) =>
    {
      'access_token': access,
      'refresh_token': refresh,
      'expires_in': 900,
      'session_id': 's-$userId',
      'user': {
        'id': userId,
        'username': username,
        'display_name': username,
        'role': 'user',
        'is_active': true,
      },
    };

String _jwtWithExp(int expSeconds) {
  String part(Map<String, dynamic> m) =>
      base64Url.encode(utf8.encode(jsonEncode(m))).replaceAll('=', '');
  return '${part({'alg': 'HS256', 'typ': 'JWT'})}.${part({
        'sub': 'u1',
        'exp': expSeconds
      })}.sig';
}

void main() {
  ApiClient buildApi(MockClient client,
      {Duration timeout = const Duration(seconds: 2),
      DateTime Function()? clock}) {
    return ApiClient(
      config: AppConfig(apiBase: 'http://example.test', deviceName: 'test'),
      httpClient: client,
      tokens: TokenStorage(memoryOnly: true),
      timeout: timeout,
      clock: clock,
    );
  }

  test('login stores tokens and returns user', () async {
    final client = MockClient((request) async {
      expect(request.url.path, '/api/v1/auth/login');
      final body = jsonDecode(request.body) as Map<String, dynamic>;
      expect(body['username'], 'admin');
      return http.Response(
        jsonEncode(_authJson('access-1', 'refresh-1', username: 'admin')
          ..['user'] = {
            'id': 'u1',
            'username': 'admin',
            'display_name': 'Admin',
            'role': 'admin',
            'is_active': true
          }),
        200,
        headers: _jsonHeaders,
      );
    });

    final api = buildApi(client);
    final result = await api.login('admin', 'secret');
    expect(result.user.username, 'admin');
    expect(result.user.isAdmin, true);
    expect(await api.tokens.readAccess(), 'access-1');
    expect(await api.tokens.readRefresh(), 'refresh-1');
  });

  test('genres parses JSON string array and tolerates {name:...} maps',
      () async {
    var mode = 0;
    final client = MockClient((request) async {
      expect(request.url.path, '/api/v1/genres');
      if (mode == 0) {
        return http.Response(
            jsonEncode({
              'items': ['Rock', 'Jazz']
            }),
            200,
            headers: _jsonHeaders);
      } else if (mode == 1) {
        return http.Response(
          jsonEncode({
            'items': [
              'Rock',
              {'name': 'Classical'},
              '',
              123,
              null
            ]
          }),
          200,
          headers: _jsonHeaders,
        );
      }
      return http.Response(jsonEncode({'items': []}), 200,
          headers: _jsonHeaders);
    });
    final api = buildApi(client);
    expect(await api.genres(), ['Rock', 'Jazz']);
    mode = 1;
    expect(await api.genres(), ['Rock', 'Classical']);
    mode = 2;
    expect(await api.genres(), isEmpty);
  });

  test('request refreshes on 401 and retries', () async {
    var calls = 0;
    final client = MockClient((request) async {
      calls++;
      if (request.url.path == '/api/v1/tracks') {
        if (calls == 1) {
          expect(request.headers['Authorization'], 'Bearer old-access');
          return http.Response(
              '{"error":{"code":"unauthorized","message":"expired"}}', 401);
        }
        expect(request.headers['Authorization'], 'Bearer access-2');
        return http.Response(
            jsonEncode({'items': [], 'next_cursor': null}), 200,
            headers: _jsonHeaders);
      }
      if (request.url.path == '/api/v1/auth/refresh') {
        return http.Response(
            jsonEncode(_authJson('access-2', 'refresh-2')), 200,
            headers: _jsonHeaders);
      }
      return http.Response('not found', 404);
    });

    final api = buildApi(client);
    await api.tokens.writePair('old-access', 'old-refresh');
    final page = await api.tracks();
    expect(page.items, isEmpty);
    expect(await api.tokens.readAccess(), 'access-2');
    expect(calls, 3);
  });

  test('10 concurrent 401 responses trigger exactly ONE /auth/refresh call',
      () async {
    var refreshCalls = 0;
    var trackCalls = 0;
    final client = MockClient((request) async {
      if (request.url.path == '/api/v1/auth/refresh') {
        refreshCalls++;
        await Future<void>.delayed(const Duration(milliseconds: 30));
        return http.Response(
            jsonEncode(_authJson('new-access', 'new-refresh')), 200,
            headers: _jsonHeaders);
      }
      if (request.url.path == '/api/v1/tracks') {
        trackCalls++;
        final auth = request.headers['Authorization'];
        if (auth == 'Bearer new-access') {
          await Future<void>.delayed(const Duration(milliseconds: 10));
          return http.Response(
              jsonEncode({
                'items': [
                  {'id': 't1', 'title': 'A', 'artist': 'B'}
                ],
                'next_cursor': null
              }),
              200,
              headers: _jsonHeaders);
        }
        await Future<void>.delayed(const Duration(milliseconds: 10));
        return http.Response(
            '{"error":{"code":"unauthorized","message":"expired"}}', 401,
            headers: _jsonHeaders);
      }
      return http.Response('not found', 404);
    });

    final api = buildApi(client);
    await api.tokens.writePair('expired-access', 'valid-refresh');

    final pages = await Future.wait(List.generate(10, (_) => api.tracks()));
    for (final p in pages) {
      expect(p.items.single.id, 't1');
    }
    expect(refreshCalls, 1,
        reason: 'Single-flight refresh must coalesce concurrent 401s');
    expect(trackCalls, 20); // 10 initial 401s + 10 retried successes
    expect(await api.tokens.readAccess(), 'new-access');
    expect(await api.tokens.readRefresh(), 'new-refresh');
  });

  for (final status in [429, 500, 503]) {
    test(
        'refresh returning $status (transient) NEVER wipes tokens or logs user out',
        () async {
      var sessionEnded = 0;
      final client = MockClient((request) async {
        if (request.url.path == '/api/v1/auth/refresh') {
          return http.Response(
              '{"error":{"code":"too_many_requests","message":"slow down"}}',
              status,
              headers: _jsonHeaders);
        }
        return http.Response(
            '{"error":{"code":"unauthorized","message":"expired"}}', 401,
            headers: _jsonHeaders);
      });
      final api = buildApi(client);
      await api.tokens.writePair('existing-access', 'existing-refresh');
      api.onSessionEnded.listen((_) => sessionEnded++);

      await expectLater(
        api.tracks(),
        throwsA(isA<ApiError>().having((e) => e.status, 'status', isNot(401))),
      );
      expect(await api.tokens.readAccess(), 'existing-access');
      expect(await api.tokens.readRefresh(), 'existing-refresh');
      expect(sessionEnded, 0);
      // Direct refresh() also preserves tokens on 5xx/429.
      await expectLater(api.refresh(), throwsA(isA<ApiError>()));
      expect(await api.tokens.readRefresh(), 'existing-refresh');
    });
  }

  test(
      'refresh returning 401 clears invalid tokens and notifies session end once',
      () async {
    var refreshCalls = 0;
    var sessionEnded = 0;
    final client = MockClient((request) async {
      if (request.url.path == '/api/v1/auth/refresh') {
        refreshCalls++;
        return http.Response(
            '{"error":{"code":"invalid_token","message":"revoked"}}', 401,
            headers: _jsonHeaders);
      }
      return http.Response(
          '{"error":{"code":"unauthorized","message":"expired"}}', 401,
          headers: _jsonHeaders);
    });
    final api = buildApi(client);
    await api.tokens.writePair('bad-access', 'revoked-refresh');
    api.onSessionEnded.listen((_) => sessionEnded++);

    await expectLater(api.tracks(),
        throwsA(isA<ApiError>().having((e) => e.status, 'status', 401)));
    expect(await api.tokens.readAccess(), isNull);
    expect(await api.tokens.readRefresh(), isNull);
    expect(sessionEnded, 1);
    // Subsequent request has no refresh token -> no extra refresh calls.
    await expectLater(api.tracks(), throwsA(isA<ApiError>()));
    expect(refreshCalls, 1);
  });

  test(
      'failed login/register and unauthenticated 401 NEVER wipe existing tokens',
      () async {
    final client = MockClient((request) async {
      if (request.url.path == '/api/v1/auth/login') {
        return http.Response(
            '{"error":{"code":"invalid_credentials","message":"bad password"}}',
            401,
            headers: _jsonHeaders);
      }
      if (request.url.path == '/api/v1/auth/register') {
        return http.Response(
            '{"error":{"code":"conflict","message":"exists"}}', 409,
            headers: _jsonHeaders);
      }
      return http.Response(
          '{"error":{"code":"unauthorized","message":"nope"}}', 401,
          headers: _jsonHeaders);
    });
    final api = buildApi(client);
    await api.tokens.writePair('keep-access', 'keep-refresh');

    await expectLater(api.login('admin', 'wrong'),
        throwsA(isA<ApiError>().having((e) => e.status, 'status', 401)));
    expect(await api.tokens.readAccess(), 'keep-access');
    expect(await api.tokens.readRefresh(), 'keep-refresh');

    await expectLater(
        api.register('x_user', 'pass1234', 'X'), throwsA(isA<ApiError>()));
    expect(await api.tokens.readAccess(), 'keep-access');

    await expectLater(
        api.request<void>('POST', '/auth/login',
            auth: false, body: {'username': 'a'}),
        throwsA(isA<ApiError>()));
    expect(await api.tokens.readAccess(), 'keep-access');
  });

  test('M3U raw import retry after 401 reuses exact rawBody and content-type',
      () async {
    final bodies = <String>[];
    final contentTypes = <String?>[];
    final client = MockClient((request) async {
      if (request.url.path == '/api/v1/auth/refresh') {
        return http.Response(jsonEncode(_authJson('a2', 'r2')), 200,
            headers: _jsonHeaders);
      }
      if (request.url.path == '/api/v1/playlists/p1/import') {
        bodies.add(request.body);
        contentTypes.add(
            request.headers['Content-Type'] ?? request.headers['content-type']);
        if (bodies.length == 1) {
          return http.Response(
              '{"error":{"code":"unauthorized","message":"expired"}}', 401,
              headers: _jsonHeaders);
        }
        return http.Response(jsonEncode({'added': 2, 'skipped': 0}), 200,
            headers: _jsonHeaders);
      }
      return http.Response('not found', 404);
    });
    final api = buildApi(client);
    await api.tokens.writePair('a1', 'r1');
    const m3u = '#EXTM3U\n#EXTINF:123,First Song\n/track/1\n/track/2\n';
    final added = await api.importPlaylist('p1', m3u);
    expect(added, 2);
    expect(bodies, hasLength(2));
    expect(bodies[0], m3u);
    expect(bodies[1], m3u);
    expect(contentTypes.every((c) => c != null && c.startsWith('text/plain')),
        isTrue);
  });

  test(
      'HTTP timeout is mapped to friendly timeout ApiError without hanging or clearing tokens',
      () async {
    final client = MockClient((request) async {
      await Future<void>.delayed(const Duration(milliseconds: 300));
      return http.Response('{"items":[]}', 200, headers: _jsonHeaders);
    });
    final api = buildApi(client, timeout: const Duration(milliseconds: 50));
    await api.tokens.writePair('a', 'r');
    await expectLater(
      api.tracks(),
      throwsA(isA<ApiError>()
          .having((e) => e.code, 'code', 'timeout')
          .having((e) => e.status, 'status', 0)),
    );
    expect(await api.tokens.readAccess(), 'a');
  });

  test('network ClientException maps to network_error ApiError', () async {
    final client = MockClient((request) async {
      throw http.ClientException('Connection refused');
    });
    final api = buildApi(client);
    await expectLater(
      api.tracks(),
      throwsA(isA<ApiError>().having((e) => e.code, 'code', 'network_error')),
    );
  });

  test(
      'streamUrl caches HMAC token until safety margin, varies params, and clears on server/user switch',
      () async {
    var now = DateTime.utc(2026, 1, 1, 12);
    var tokenCalls = 0;
    final client = MockClient((request) async {
      if (request.url.path.endsWith('/stream-token')) {
        tokenCalls++;
        return http.Response(
          jsonEncode({
            'token': 'tok-$tokenCalls',
            'expires_at':
                now.add(const Duration(minutes: 10)).toIso8601String(),
            'url': '/api/v1/stream/t1?token=tok-$tokenCalls',
          }),
          200,
          headers: _jsonHeaders,
        );
      }
      return http.Response('{}', 200, headers: _jsonHeaders);
    });
    final api = buildApi(client, clock: () => now);
    await api.tokens.writePair('a', 'r');

    final u1 = await api.streamUrl('t1');
    final u2 = await api.streamUrl('t1');
    expect(u1, u2);
    expect(tokenCalls, 1);
    final uri1 = Uri.parse(u1);
    expect(uri1.queryParameters['token'], 'tok-1');
    expect(uri1.queryParameters.containsKey('transcode'), isFalse);

    final u3 = await api.streamUrl('t1', transcode: 'mp3', bitrate: '128k');
    final uri3 = Uri.parse(u3);
    expect(tokenCalls, 1,
        reason: 'Token is track+session bound; reuse across bitrate params');
    expect(uri3.queryParameters['token'], 'tok-1');
    expect(uri3.queryParameters['transcode'], 'mp3');
    expect(uri3.queryParameters['br'], '128k');

    // Different track -> different token.
    final otherTrackUrl = await api.streamUrl('t2');
    expect(tokenCalls, 2);
    expect(Uri.parse(otherTrackUrl).queryParameters['token'], isNot('tok-1'));

    // Advance close to expiry (past 30s safety margin) -> refreshes token.
    now = now.add(const Duration(minutes: 9, seconds: 45));
    await api.streamUrl('t1');
    expect(tokenCalls, greaterThan(2));

    // Server switch clears token cache and token storage.
    final countBeforeSwitch = tokenCalls;
    await api.switchServer('http://192.168.1.50:9000/');
    expect(api.config.apiBase, 'http://192.168.1.50:9000');
    expect(await api.tokens.readAccess(), isNull);
    await api.tokens.writePair('new-server-access', 'new-server-refresh');
    final uServer = await api.streamUrl('t1');
    expect(Uri.parse(uServer).toString(),
        startsWith('http://192.168.1.50:9000/api/v1/stream/t1'));
    expect(tokenCalls, countBeforeSwitch + 1);
  });

  test(
      'stale in-flight refresh cannot overwrite tokens from a newer login or server switch',
      () async {
    final refreshCompleter = Completer<void>();
    final refreshStarted = Completer<void>();
    final client = MockClient((request) async {
      if (request.url.path == '/api/v1/auth/refresh') {
        if (!refreshStarted.isCompleted) refreshStarted.complete();
        await refreshCompleter.future;
        return http.Response(
            jsonEncode(
                _authJson('stale-refreshed-access', 'stale-refreshed-refresh')),
            200,
            headers: _jsonHeaders);
      }
      if (request.url.path == '/api/v1/auth/login') {
        return http.Response(
            jsonEncode(_authJson('bob-access', 'bob-refresh',
                userId: 'u2', username: 'bob')),
            200,
            headers: _jsonHeaders);
      }
      return http.Response(
          '{"error":{"code":"unauthorized","message":"expired"}}', 401,
          headers: _jsonHeaders);
    });
    final api = buildApi(client);
    await api.tokens.writePair('old-access', 'old-refresh');

    // Start a request that will hit 401 -> refresh (held by completer).
    final pendingTracks = expectLater(api.tracks(), throwsA(isA<ApiError>()));
    await refreshStarted.future;

    // User logs in as someone else while refresh is still in flight.
    await api.login('bob', 'bobpass');
    refreshCompleter.complete();
    await pendingTracks;

    expect(await api.tokens.readAccess(), 'bob-access');
    expect(await api.tokens.readRefresh(), 'bob-refresh');

    // Also switchServer while refresh is held.
    final refreshCompleter2 = Completer<void>();
    final refreshStarted2 = Completer<void>();
    final client2 = MockClient((request) async {
      if (request.url.path == '/api/v1/auth/refresh') {
        if (!refreshStarted2.isCompleted) refreshStarted2.complete();
        await refreshCompleter2.future;
        return http.Response(jsonEncode(_authJson('stale2', 'stale2r')), 200,
            headers: _jsonHeaders);
      }
      return http.Response(
          '{"error":{"code":"unauthorized","message":"expired"}}', 401,
          headers: _jsonHeaders);
    });
    final api2 = buildApi(client2);
    await api2.tokens.writePair('a', 'r');
    final pending2 =
        api2.tracks().catchError((_) => throw StateError('expected failure'));
    await refreshStarted2.future;
    await api2.switchServer('http://other-host:8080');
    refreshCompleter2.complete();
    await expectLater(pending2, throwsA(anything));
    expect(await api2.tokens.readAccess(), isNull);
  });

  test(
      'wsToken proactively refreshes expired JWT via exp claim, leaves fresh/opaque tokens alone',
      () async {
    var refreshCalls = 0;
    final nowSec = DateTime.now().millisecondsSinceEpoch ~/ 1000;
    final client = MockClient((request) async {
      if (request.url.path == '/api/v1/auth/refresh') {
        refreshCalls++;
        return http.Response(
            jsonEncode(_authJson('fresh-ws-access', 'r2')), 200,
            headers: _jsonHeaders);
      }
      return http.Response('{}', 200, headers: _jsonHeaders);
    });
    final api = buildApi(client);

    final expiredJwt = _jwtWithExp(nowSec - 10);
    await api.tokens.writePair(expiredJwt, 'valid-rt');
    expect(await api.wsToken(), 'fresh-ws-access');
    expect(refreshCalls, 1);

    final freshJwt = _jwtWithExp(nowSec + 3600);
    await api.tokens.writePair(freshJwt, 'valid-rt');
    expect(await api.wsToken(), freshJwt);
    expect(refreshCalls, 1);

    await api.tokens.writePair('opaque-token', 'valid-rt');
    expect(await api.wsToken(), 'opaque-token');
    expect(refreshCalls, 1);
  });

// Regression: wrong current password returns 401 AFTER a successful refresh retry;
// session tokens from the successful refresh must NOT be wiped.
  test(
      'wrong current password on change-password keeps refreshed session tokens',
      () async {
    final client = MockClient((request) async {
      if (request.url.path == '/api/v1/auth/refresh') {
        return http.Response(
            jsonEncode(_authJson('fresh-access', 'fresh-refresh')), 200,
            headers: _jsonHeaders);
      }
      if (request.url.path == '/api/v1/auth/change-password') {
        return http.Response(
            '{"error":{"code":"invalid_credentials","message":"invalid username or password"}}',
            401,
            headers: _jsonHeaders);
      }
      return http.Response('{}', 200, headers: _jsonHeaders);
    });
    final api = buildApi(client);
    await api.tokens.writePair('expired-access', 'good-refresh');

    await expectLater(
      api.changePassword('wrong-current', 'NewPassword123!'),
      throwsA(isA<ApiError>().having((e) => e.status, 'status', 401)),
    );
    expect(await api.tokens.readAccess(), 'fresh-access');
    expect(await api.tokens.readRefresh(), 'fresh-refresh');
  });
}
