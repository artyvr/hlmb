import 'package:flutter_test/flutter_test.dart';
import 'package:musicbox/core/models.dart';

void main() {
  test('Track.fromJson parses fields', () {
    final track = Track.fromJson({
      'id': 't1',
      'title': 'Song',
      'artist': 'Artist',
      'album': 'Album',
      'album_artist': 'Artist',
      'duration_ms': 123000,
      'codec': 'mp3',
      'format': 'mp3',
      'year': 2024,
      'cover_path': '/cache/covers/a.jpg',
    });
    expect(track.id, 't1');
    expect(track.title, 'Song');
    expect(track.durationMs, 123000);
    expect(track.year, 2024);
    expect(track.subtitle(), contains('Artist'));
  });

  test('AuthResult.fromJson parses nested user', () {
    final result = AuthResult.fromJson({
      'access_token': 'a',
      'refresh_token': 'r',
      'expires_in': 900,
      'session_id': 's1',
      'user': {
        'id': 'u1',
        'username': 'admin',
        'display_name': 'Admin',
        'role': 'admin',
        'is_active': true,
      }
    });
    expect(result.accessToken, 'a');
    expect(result.user.isAdmin, true);
    expect(result.user.label, 'Admin');
  });

  test('parseLrc parses timestamps', () {
    final lines = parseLrc('[00:01.00]Hello\n[00:02.50][00:03.00]World\nbad');
    expect(lines.length, 3);
    expect(lines[0].timeMs, 1000);
    expect(lines[0].text, 'Hello');
    expect(lines[1].text, 'World');
    expect(lines[2].timeMs, 3000);
  });

  test('formatDuration formats mm:ss and hh:mm:ss', () {
    expect(formatDuration(0), '0:00');
    expect(formatDuration(61000), '1:01');
    expect(formatDuration(3661000), '1:01:01');
  });
}
