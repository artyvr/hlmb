import 'dart:async';
import 'dart:convert';
import 'dart:math';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:just_audio/just_audio.dart' show LoopMode;
import 'package:musicbox/config.dart';
import 'package:musicbox/core/api_client.dart';
import 'package:musicbox/core/capability.dart';
import 'package:musicbox/core/eq_controller.dart';
import 'package:musicbox/core/models.dart';
import 'package:musicbox/core/token_storage.dart';
import 'package:musicbox/state/library_controller.dart';
import 'package:musicbox/state/player_controller.dart';

import 'support/fake_audio_backend.dart';
import 'support/test_harness.dart';

class PlayerHarness {
  PlayerHarness({
    String platform = 'linux',
    int randomSeed = 7,
    Duration settingsDebounce = const Duration(milliseconds: 60),
    MethodChannel? eqChannel,
  }) : caps = Capabilities.detect(platformOverride: platform) {
    api = ApiClient(
      config: AppConfig(apiBase: 'http://mock.local', deviceName: 'test'),
      tokens: TokenStorage(memoryOnly: true),
      httpClient: MockClient((req) async {
        if (req.url.path.endsWith('/stream-token')) {
          tokenMintCount++;
          final id = req.url.path.split('/')[4];
          return http.Response(
            jsonEncode({
              'token': 'st-$id-$tokenMintCount',
              'expires_at': DateTime.now()
                  .toUtc()
                  .add(const Duration(minutes: 10))
                  .toIso8601String(),
              'url': '/api/v1/stream/$id',
            }),
            200,
            headers: {'content-type': 'application/json'},
          );
        }
        if (req.method == 'PATCH' && req.url.path == '/api/v1/users/me') {
          patchCount++;
          final body = jsonDecode(req.body) as Map<String, dynamic>;
          final settings = body['settings'] as Map<String, dynamic>? ?? {};
          patchBodies.add(Map<String, dynamic>.from(settings));
          serverSettings = {...serverSettings, ...settings};
          return http.Response(
            jsonEncode({
              'id': 'u1',
              'username': 'admin',
              'display_name': 'Admin',
              'role': 'admin',
              'is_active': true,
              'settings': serverSettings,
            }),
            200,
            headers: {'content-type': 'application/json'},
          );
        }
        return http.Response('{}', 200,
            headers: {'content-type': 'application/json'});
      }),
    );
    eq = EqController(
      capabilities: caps,
      channel: eqChannel ??
          MethodChannel(
              'musicbox/equalizer-$platform-${identityHashCode(this)}'),
    );
    backend = FakeAudioBackend();
    player = PlayerController(
      api,
      eq,
      capabilities: caps,
      audioBackend: backend,
      random: Random(randomSeed),
      settingsDebounce: settingsDebounce,
      enableAudioService: false,
      enableDesktopMediaControls: false,
    );
  }

  final Capabilities caps;
  late final ApiClient api;
  late final EqController eq;
  late final FakeAudioBackend backend;
  late final PlayerController player;

  int tokenMintCount = 0;
  int patchCount = 0;
  final List<Map<String, dynamic>> patchBodies = <Map<String, dynamic>>[];
  Map<String, dynamic> serverSettings = <String, dynamic>{};

  Future<void> dispose() async {
    player.dispose();
    eq.dispose();
    api.dispose();
    await backend.dispose();
  }
}

Track _track(String id, {int ms = 60000}) => Track(
    id: id,
    title: 'Title $id',
    artist: 'Artist',
    album: 'Album',
    albumArtist: 'Artist',
    durationMs: ms,
    genre: 'Rock');

List<Track> _tracks(int n) => [for (var i = 0; i < n; i++) _track('t$i')];

Future<void> _settle([int ms = 30]) =>
    Future<void>.delayed(Duration(milliseconds: ms));

void main() {
  setUpAll(() {
    TestWidgetsFlutterBinding.ensureInitialized();
    resetSharedPreferencesMocks();
  });

  test('playQueue, playAt, idempotent play/pause and togglePlayPause',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    final tracks = _tracks(3);

    await h.player.playQueue(tracks, 0);
    expect(h.player.queue, hasLength(3));
    expect(h.player.index, 0);
    expect(h.player.current?.id, 't0');
    expect(h.player.playing, isTrue);
    expect(
        Uri.parse(h.backend.lastLoadedUrl!)
            .queryParameters
            .containsKey('transcode'),
        isFalse);
    expect(h.backend.pauseCount, 0);

    // Idempotent play must NOT pause.
    await h.player.play();
    expect(h.player.playing, isTrue);
    expect(h.backend.pauseCount, 0);

    await h.player.pause();
    expect(h.player.playing, isFalse);
    await h.player.pause();
    expect(h.player.playing, isFalse);

    await h.player.togglePlayPause();
    expect(h.player.playing, isTrue);
    await h.player.togglePlayPause();
    expect(h.player.playing, isFalse);

    await h.player.playAt(2);
    expect(h.player.index, 2);
    expect(h.player.current?.id, 't2');
    expect(h.player.queue, hasLength(3));
    expect(h.backend.lastLoadedUrl, contains('t2'));
    expect(h.player.playing, isTrue);
  });

  test(
      'MusicBoxAudioHandler play/pause are explicit and never toggle incorrectly',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    final handler = MusicBoxAudioHandler(h.player);
    h.player.attachHandlerForTesting(handler);

    await h.player.playQueue(_tracks(3), 0);
    final pausesBefore = h.backend.pauseCount;
    // Lockscreen play pressed while already playing: must remain playing!
    await handler.play();
    await handler.play();
    expect(h.player.playing, isTrue);
    expect(h.backend.pauseCount, pausesBefore);

    await handler.pause();
    expect(h.player.playing, isFalse);
    await handler.play();
    expect(h.player.playing, isTrue);

    await handler.skipToNext();
    expect(h.player.index, 1);
    await handler.seek(const Duration(seconds: 10));
    expect(h.player.position, const Duration(seconds: 10));
    await handler.skipToPrevious(); // >3s position -> seeks to zero first
    expect(h.player.position, Duration.zero);
    await handler.skipToPrevious(); // now <3s -> previous track
    expect(h.player.index, 0);
    await handler.playFromMediaId('t2');
    expect(h.player.index, 2);
    expect(h.player.queue, hasLength(3));

    await handler.customAction('toggle_shuffle');
    expect(h.player.shuffleEnabled, isTrue);
    await handler.customAction('cycle_repeat');
    expect(h.player.loopMode, LoopMode.all);
    await handler.stop();
    expect(h.player.playing, isFalse);
  });

  test(
      'shuffle traversal is seeded/non-sequential, visits every track once per cycle, disable restores order',
      () async {
    final h = PlayerHarness(randomSeed: 12345);
    addTearDown(h.dispose);
    await h.player.init();
    final tracks = _tracks(8);

    await h.player.playQueue(tracks, 0, shuffle: true);
    expect(h.player.shuffleEnabled, isTrue);
    expect(h.player.index, 0);

    final order = <String>[h.player.current!.id];
    for (var i = 0; i < tracks.length - 1; i++) {
      await h.player.next();
      order.add(h.player.current!.id);
    }
    expect(order.toSet(), tracks.map((t) => t.id).toSet(),
        reason: 'All tracks visited before repeat');
    expect(order, isNot(tracks.map((t) => t.id).toList()),
        reason: 'Order must not be sequential');

    // Deterministic with same seed.
    final h2 = PlayerHarness(randomSeed: 12345);
    addTearDown(h2.dispose);
    await h2.player.init();
    await h2.player.playQueue(_tracks(8), 0, shuffle: true);
    final order2 = <String>[h2.player.current!.id];
    for (var i = 0; i < 7; i++) {
      await h2.player.next();
      order2.add(h2.player.current!.id);
    }
    expect(order2, order);

    // Disable shuffle restores deterministic original queue order & current position, without reload.
    final currentBeforeDisable = h.player.current!.id;
    final indexBeforeDisable = h.player.index;
    final loadedBeforeDisable = h.backend.loadedUrls.length;
    await h.player.setShuffle(false);
    expect(h.player.shuffleEnabled, isFalse);
    expect(h.player.queue.map((t) => t.id), tracks.map((t) => t.id).toList());
    expect(h.player.index, indexBeforeDisable);
    expect(h.player.current?.id, currentBeforeDisable);
    expect(h.backend.loadedUrls.length, loadedBeforeDisable,
        reason: 'Toggling shuffle never restarts track');
    final expectedNextOriginal = tracks[indexBeforeDisable + 1].id;
    await h.player.next();
    expect(h.player.current?.id, expectedNextOriginal);

    // Fresh shuffle cycle from anchor visits all tracks once; wrap with repeatAll
    // starts a new permutation whose first track differs from last track of prior cycle.
    await h.player.setShuffle(true);
    await h.player.setRepeatMode(LoopMode.all);
    final freshCycle = <String>[h.player.current!.id];
    for (var i = 0; i < tracks.length - 1; i++) {
      await h.player.next();
      freshCycle.add(h.player.current!.id);
    }
    expect(freshCycle.toSet(), tracks.map((t) => t.id).toSet());
    final lastOfCycle = h.player.current!.id;
    await h.player.next(); // wraps into new shuffled permutation
    expect(h.player.current!.id, isNot(lastOfCycle),
        reason: 'Wrap-around does not immediately repeat last track');
    expect(tracks.map((t) => t.id), contains(h.player.current!.id));
  });

  test(
      'playShuffled leaves shuffleEnabled true and is consistent between library & player',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    final library = LibraryController(h.api, h.player);
    addTearDown(library.dispose);
    final tracks = _tracks(6);

    await library.playShuffled(tracks);
    expect(h.player.shuffleEnabled, isTrue);
    expect(h.player.queue.map((t) => t.id), tracks.map((t) => t.id).toList());
    expect(h.player.current, isNotNull);

    await library.playShuffled(tracks);
    expect(h.player.shuffleEnabled, isTrue);
  });

  test(
      'repeat-off advance on track end exactly once, double completion ignored, stops at end without loop',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    await h.player.playQueue(_tracks(3), 0);

    // Two duplicate completion signals for same loaded track in one tick -> advances ONCE.
    h.backend.emitCompleted();
    h.backend.emitCompleted();
    await _settle(50);
    expect(h.player.index, 1,
        reason: 'Double completed events must not double-skip');
    expect(h.player.playing, isTrue);

    // Advance to last track and finish under repeat-off.
    await h.player.next();
    expect(h.player.index, 2);
    h.backend.emitCompleted();
    await _settle(50);
    expect(h.player.index, 2);
    expect(h.player.playing, isFalse);
    final loadedAtEnd = h.backend.loadedUrls.length;

    // Extra completion signals at stopped end must NOT restart loop.
    h.backend.emitCompleted();
    h.backend.emitCompleted();
    await _settle(50);
    expect(h.player.playing, isFalse);
    expect(h.backend.loadedUrls.length, loadedAtEnd);
    expect(h.player.index, 2);
  });

  test(
      'late completion from previous track during new track load does not double-advance',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    final gate = Completer<void>();
    var gateArmed = false;
    h.backend.beforeSetSourceCompletes = (url) async {
      if (!gateArmed && url.contains('t1')) {
        gateArmed = true;
        await gate.future;
      }
    };

    await h.player.playQueue(_tracks(3), 0);
    final nextFuture =
        h.player.next(); // begins loading t1, blocks in setSource
    await _settle(20);
    expect(gateArmed, isTrue);
    // Late completion event from t1 arrives AFTER manual next() incremented request id.
    h.backend.emitCompleted();
    gate.complete();
    await nextFuture;
    await _settle(50);
    expect(h.player.index, 1,
        reason: 'Stale completion while loading next track must be ignored');
    expect(h.player.current?.id, 't1');
  });

  test(
      'repeat-all wraps end to start; repeat-one repeats current on completion and manual next still advances',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    await h.player.playQueue(_tracks(3), 1);

    await h.player.setRepeatMode(LoopMode.all);
    await h.player.next();
    expect(h.player.index, 2);
    await h.player.next();
    expect(h.player.index, 0, reason: 'Repeat-all wraps end -> 0');
    h.backend.emitCompleted();
    await _settle(40);
    expect(h.player.index, 1,
        reason: 'Completion also advances under repeat-all');

    await h.player.setRepeatMode(LoopMode.one);
    final posLoadsBefore = h.backend.loadedUrls.length;
    h.backend.emitCompleted();
    await _settle(50);
    expect(h.player.index, 1, reason: 'Repeat-one keeps same track index');
    expect(h.backend.loadedUrls.length, posLoadsBefore + 1,
        reason: 'Repeat-one reloads current track once');
    expect(h.backend.lastLoadedUrl, contains('t1'));
    expect(h.player.playing, isTrue);

    await h.player.next(); // manual skip overrides repeat-one
    expect(h.player.index, 2);

    await h.player.cycleRepeat(); // one -> off
    expect(h.player.loopMode, LoopMode.off);
    await h.player.cycleRepeat();
    expect(h.player.loopMode, LoopMode.all);
    await h.player.cycleRepeat();
    expect(h.player.loopMode, LoopMode.one);
  });

  test(
      'rapid taps only play final track (serialized & generation-guarded loads)',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    final tracks = _tracks(5);

    final firstGate = Completer<void>();
    var firstBlocked = false;
    h.backend.beforeSetSourceCompletes = (url) async {
      if (!firstBlocked && url.contains('t0')) {
        firstBlocked = true;
        await firstGate.future;
      }
    };

    final f1 = h.player.playQueue(tracks, 0);
    await _settle(15);
    expect(firstBlocked, isTrue);

    final futures = <Future<void>>[
      f1,
      h.player.playAt(1),
      h.player.playAt(2),
      h.player.playAt(3),
      h.player.playAt(4),
    ];
    firstGate.complete();
    await Future.wait(futures);
    await _settle(50);

    expect(h.player.current?.id, 't4');
    expect(h.player.index, 4);
    expect(h.player.playing, isTrue);
    expect(h.backend.lastLoadedUrl, contains('t4'));
    expect(h.backend.playCount, 1,
        reason:
            'Superseded queued loads must be skipped before touching native player');
  });

  test(
      'setTranscode preserves current playback position across reload and original has no transcode params',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    await h.player.playQueue(_tracks(1), 0);
    h.backend.emitPosition(const Duration(seconds: 23));
    await _settle(10);
    expect(h.player.position.inSeconds, 23);

    await h.player.setTranscode('mp3', bitrate: '192k');
    final uri = Uri.parse(h.backend.lastLoadedUrl!);
    expect(uri.queryParameters['transcode'], 'mp3');
    expect(uri.queryParameters['br'], '192k');
    expect(h.backend.initialPositions.last, const Duration(seconds: 23));
    expect(h.player.position.inSeconds, 23);

    await h.player.setTranscode(null);
    final origUri = Uri.parse(h.backend.lastLoadedUrl!);
    expect(origUri.queryParameters.containsKey('transcode'), isFalse);
    expect(origUri.queryParameters.containsKey('br'), isFalse);
  });

  test(
      'original stream failure falls back to MP3 transcode once and reports usingFallbackTranscode honestly',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    h.backend.failOriginalSources = true;

    await h.player.playQueue([_track('t1')], 0);
    expect(h.player.playing, isTrue);
    expect(h.player.usingFallbackTranscode, isTrue);
    expect(h.player.error, isNull);
    final uri = Uri.parse(h.backend.lastLoadedUrl!);
    expect(uri.queryParameters['transcode'], 'mp3');
    expect(uri.queryParameters['br'], '192k');

    // Stream URL token minted once per track thanks to token cache (reuse across fallback retry too).
    expect(h.tokenMintCount, 1);
  });

  test(
      'async playback error on original triggers one transcode fallback without looping; errors sanitized of tokens',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    await h.player.playQueue([_track('t1')], 0);
    expect(h.player.playing, isTrue);

    // Next source load (fallback) fails? First test errorStream fallback success:
    h.backend.emitError(StateError('stream socket closed'));
    await _settle(50);
    expect(h.player.usingFallbackTranscode, isTrue,
        reason: 'Async original error also falls back to transcode');
    expect(Uri.parse(h.backend.lastLoadedUrl!).queryParameters['transcode'],
        'mp3');

    // Both fail -> sanitized error without raw HMAC token.
    final h2 = PlayerHarness();
    addTearDown(h2.dispose);
    await h2.player.init();
    h2.backend.failAllSources = true;
    await h2.player.playQueue([_track('tBad')], 0);
    expect(h2.player.playing, isFalse);
    expect(h2.player.error, isNotNull);
    expect(h2.player.error, isNot(contains('st-tBad')),
        reason: 'Stream token must never leak into error text');
  });

  test(
      'settings hydration once per user without clobbering server, debounced push, no echo loop, quality mapping',
      () async {
    final h = PlayerHarness(settingsDebounce: const Duration(milliseconds: 60));
    addTearDown(h.dispose);
    await h.player.init();
    await h.player.playQueue([_track('t1')], 0);

    // Local edits BEFORE hydration must never push to server (avoids clobbering server settings).
    await h.player.setVolume(0.77);
    await h.player.setTranscode('aac', bitrate: '128k');
    await h.eq.applyPreset('Bass Boost');
    await _settle(150);
    expect(h.patchCount, 0,
        reason: 'Outbound settings push is gated until hydration completes');

    // Hydrate from server settings.
    final serverEq = {
      'enabled': true,
      'preset': 'Rock',
      'bands': eqPresets['Rock']
    };
    await h.player.hydrateSettings({
      'volume': 0.4,
      'quality': 'high',
      'eq': serverEq,
      'lyrics_font_size': 18,
    }, userId: 'u1');
    expect(h.player.settingsHydrated, isTrue);
    expect(h.player.volume, closeTo(0.4, 0.001));
    expect(h.player.transcode, 'mp3');
    expect(h.player.bitrate, '320k', reason: 'high maps to mp3 320k');
    expect(h.eq.preferenceEnabled, isTrue);
    expect(h.eq.preset, 'Rock');
    expect(h.eq.gains, eqPresets['Rock']);

    await _settle(150);
    expect(h.patchCount, 0, reason: 'Hydration itself must not push back');

    // Second hydrate for same user does not overwrite newer local values.
    await h.player.hydrateSettings({'volume': 0.99}, userId: 'u1');
    expect(h.player.volume, closeTo(0.4, 0.001));

    // Rapid local changes -> ONE debounced PATCH containing merged keys only.
    await h.player.setVolume(0.5);
    await h.eq.setBand(0, 3);
    await h.player.setVolume(0.6);
    await _settle(180);
    expect(h.patchCount, 1,
        reason: 'Slider drags coalesce into one debounced PATCH');
    final sent = h.patchBodies.single;
    expect(sent['volume'], 0.6);
    expect(sent['quality'], 'mp3');
    expect(sent['bitrate'], '320k');
    expect(sent.containsKey('lyrics_font_size'), isFalse);
    final sentEq = sent['eq'] as Map<String, dynamic>;
    expect(sentEq.containsKey('bands'), isTrue);
    expect(sentEq.containsKey('enabled'), isTrue);

    // Server WS echo of our PATCH + unrelated server keys -> NO re-push and no state churn.
    final echo = {...h.serverSettings, 'lyrics_font_size': 18};
    await h.player.applyRemoteSettings(echo);
    await h.player.applyRemoteSettings(echo);
    await _settle(150);
    expect(h.patchCount, 1,
        reason: 'WS echo must not trigger an outbound settings loop');

    // Remote change from web device -> applied locally without pushing back.
    await h.player.applyRemoteSettings({'quality': 'low'});
    expect(h.player.transcode, 'mp3');
    expect(h.player.bitrate, '128k');
    await _settle(150);
    expect(h.patchCount, 1);

    // Quality mapping table.
    final cases = <String, List<String?>>{
      'original': [null, null],
      'medium': ['mp3', '192k'],
      'high': ['mp3', '320k'],
      'mp3': ['mp3', '192k'],
      'aac': ['aac', '192k'],
      'opus': ['opus', '192k'],
    };
    for (final entry in cases.entries) {
      await h.player.applyRemoteSettings({'quality': entry.key});
      expect(h.player.transcode, entry.value[0],
          reason: 'quality=${entry.key}');
      if (entry.value[0] != null) {
        expect(h.player.bitrate, entry.value[1],
            reason: 'bitrate for quality=${entry.key}');
      } else if (h.player.current != null) {
        final uri = Uri.parse(h.backend.lastLoadedUrl!);
        expect(uri.queryParameters.containsKey('br'), isFalse);
      }
    }
    await _settle(120);
    expect(h.patchCount, 1, reason: 'Remote quality mapping never re-pushes');

    // User switch via reset -> can hydrate new user's settings.
    await h.player.resetForSessionEnd();
    expect(h.player.settingsHydrated, isFalse);
    await h.player
        .hydrateSettings({'volume': 0.15, 'quality': 'original'}, userId: 'u2');
    expect(h.player.volume, closeTo(0.15, 0.001));
    expect(h.player.transcode, isNull);
  });

  test('logout stops playback, clears queue and invalidates stream token cache',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    await h.player.hydrateSettings({'volume': 0.5}, userId: 'u1');
    await h.player.playQueue(_tracks(3), 0);
    expect(h.player.playing, isTrue);
    expect(h.tokenMintCount, 1);

    await h.api.logout();
    await _settle(30);

    expect(h.player.playing, isFalse);
    expect(h.player.queue, isEmpty);
    expect(h.player.current, isNull);
    expect(h.player.settingsHydrated, isFalse);
    expect(h.player.transcode, isNull);
    expect(h.backend.stopCount, greaterThanOrEqualTo(1));
    expect(await h.api.tokens.readAccess(), isNull);
  });

  test(
      'native EQ attaches on Android audio session stream, re-attaches on session change, never session 0',
      () async {
    final eqChannel = MethodChannel('musicbox/eq-player-test');
    final attaches = <Map<String, dynamic>>[];
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(eqChannel, (call) async {
      if (call.method == 'attach') {
        final m = Map<String, dynamic>.from(call.arguments as Map);
        attaches.add(m);
        return true;
      }
      return true;
    });
    addTearDown(() async {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(eqChannel, null);
    });

    final h = PlayerHarness(platform: 'android', eqChannel: eqChannel);
    addTearDown(h.dispose);
    await h.player.init();
    await h.player.playQueue([_track('t1')], 0);
    // No session yet -> attachEq retry loop gives up cleanly; emit session id explicitly.
    h.backend.audioSessionId = 0;
    h.backend.emitAudioSessionId(0);
    await _settle(30);
    expect(attaches.where((a) => a['audioSessionId'] == 0), isEmpty);

    h.backend.emitAudioSessionId(101);
    await _settle(50);
    expect(attaches.last['audioSessionId'], 101);
    expect(h.eq.nativeActive, isTrue);

    h.backend.emitAudioSessionId(202);
    await _settle(50);
    expect(attaches.last['audioSessionId'], 202);
  });

  test(
      'pause during in-flight backend.play() is not clobbered by late load completion (position & playing preserved)',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    final gate = Completer<void>();
    h.backend.beforePlayCompletes = () => gate.future;

    final startFuture = h.player.playQueue(_tracks(2), 0);
    await _settle(40);
    expect(h.backend.loadedUrls.length, 1);
    expect(h.player.playing, isFalse,
        reason: 'play() future still blocked on gate in fake engine');

    // Simulate native ExoPlayer already advancing while just_audio play() awaits ack.
    h.backend.emitPosition(const Duration(seconds: 7));
    await _settle(20);
    expect(h.player.position, const Duration(seconds: 7));

    await h.player.pause();
    expect(h.player.playing, isFalse);
    expect(h.player.position, const Duration(seconds: 7));

    // Now the stale play() future finally resolves.
    h.backend.beforePlayCompletes = null;
    gate.complete();
    await startFuture;
    await _settle(60);

    expect(h.player.playing, isFalse,
        reason: 'Late completion of cancelled load must not restart playing');
    expect(h.player.position, const Duration(seconds: 7),
        reason:
            'Late load completion must not overwrite position with startAt');

    // Resuming afterwards must play directly without reloading from 0.
    await h.player.play();
    await _settle(20);
    expect(h.player.playing, isTrue);
    expect(h.backend.loadedUrls.length, 1,
        reason:
            'Resume of already-loaded paused track should not reload source');
  });

  test(
      'pause during in-flight setSource prevents late backend.play() and resumes cleanly',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    final gate = Completer<void>();
    h.backend.beforeSetSourceCompletes = (_) => gate.future;

    final startFuture = h.player.playQueue(_tracks(2), 0);
    await _settle(40);
    expect(h.backend.loadedUrls, isEmpty,
        reason: 'setSource still waiting on gate');

    await h.player.pause();
    expect(h.player.playing, isFalse);

    gate.complete();
    h.backend.beforeSetSourceCompletes = null;
    await startFuture;
    await _settle(50);

    expect(h.player.playing, isFalse);
    expect(h.backend.playCount, 0,
        reason:
            'Load cancelled during setSource must never call backend.play()');

    // Explicit play resumes the loaded source directly.
    await h.player.play();
    await _settle(30);
    expect(h.player.playing, isTrue);
    expect(h.backend.playCount, 1);
    expect(h.backend.loadedUrls.length, 1);
  });

  test(
      'play() during a pause-cancelled in-flight load queues resume with preserved position and ends playing',
      () async {
    final h = PlayerHarness();
    addTearDown(h.dispose);
    await h.player.init();
    final gate = Completer<void>();
    h.backend.beforePlayCompletes = () => gate.future;

    final firstLoad = h.player.playQueue(_tracks(2), 0);
    await _settle(40);
    h.backend.emitPosition(const Duration(seconds: 6));
    await _settle(20);
    expect(h.player.position, const Duration(seconds: 6));

    await h.player.pause();
    expect(h.player.position, const Duration(seconds: 6));

    // Press play while the cancelled load is still blocked in backend.play().
    final resumeFuture = h.player.play();
    await _settle(30);

    h.backend.beforePlayCompletes = null;
    gate.complete();
    await Future.wait([firstLoad, resumeFuture]);
    await _settle(60);

    expect(h.player.playing, isTrue,
        reason: 'Final outcome after late load cleanup must be playing');
    expect(h.backend.initialPositions.last, const Duration(seconds: 6),
        reason: 'Queued resume must preserve the position at pause time');
    expect(h.backend.callLog.lastIndexOf('play'),
        greaterThan(h.backend.callLog.lastIndexOf('pause')),
        reason: 'Stale load cleanup pause must not run after resumed playback');
  });
}
