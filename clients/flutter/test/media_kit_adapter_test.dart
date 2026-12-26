import 'package:flutter_test/flutter_test.dart';
import 'package:media_kit/media_kit.dart' as mk;
import 'package:musicbox/core/audio/media_kit_backend.dart';

/// Fake `PlatformPlayer` (part of media_kit's public API) lets us unit-test the
/// MediaKit adapter mapping on Linux without `MediaKit.ensureInitialized()` or
/// loading libmpv or touching audio hardware.
class FakeMpvPlatformPlayer extends mk.PlatformPlayer {
  FakeMpvPlatformPlayer()
      : super(configuration: const mk.PlayerConfiguration(title: 'test'));

  final List<String> events = <String>[];
  String? lastOpenedUri;
  double lastVolume = 100;

  @override
  Future<void> open(mk.Playable playable, {bool play = true}) async {
    final list =
        playable is mk.Playlist ? playable.medias : [playable as mk.Media];
    lastOpenedUri = list.first.uri;
    events.add('open:${list.first.uri}:play=$play');
    completedController.add(false);
    playingController.add(false);
    positionController.add(Duration.zero);
  }

  @override
  Future<void> play() async {
    events.add('play');
    state = state.copyWith(playing: true);
    playingController.add(true);
  }

  @override
  Future<void> pause() async {
    events.add('pause');
    state = state.copyWith(playing: false);
    playingController.add(false);
  }

  @override
  Future<void> stop() async {
    events.add('stop');
    playingController.add(false);
  }

  @override
  Future<void> seek(Duration duration) async {
    events.add('seek:${duration.inMilliseconds}');
    completedController.add(false);
    positionController.add(duration);
  }

  void emitCompleted() => completedController.add(true);
  void emitVolume(double v) => volumeController.add(v);
  void emitDuration(Duration d) => durationController.add(d);

  @override
  Future<void> setVolume(double volume) async {
    lastVolume = volume;
    volumeController.add(volume);
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test(
      'MediaKitAudioBackend maps play/pause/seek/volume (0..100 scale)/completed streams and never calls MediaKit.ensureInitialized when overridden',
      () async {
    var initCalls = 0;
    final platformPlayer = FakeMpvPlatformPlayer();
    final player = mk.Player(platformPlayer: platformPlayer);
    final backend = MediaKitAudioBackend(
      playerFactory: () => player,
      ensureInitialized: () => initCalls++,
    );

    await backend.init();
    expect(initCalls, 1);
    expect(backend.engineName, 'media_kit');

    final completedEvents = <void>[];
    final sub = backend.completedStream.listen(completedEvents.add);

    await backend.setSource('http://example.test/stream/1?token=abc');
    expect(
        platformPlayer.lastOpenedUri, 'http://example.test/stream/1?token=abc');
    expect(platformPlayer.events.last,
        'open:http://example.test/stream/1?token=abc:play=false');

    await backend.play();
    expect(backend.playing, isTrue);
    expect(platformPlayer.events.last, 'play');

    await backend.setVolume(0.4);
    expect(platformPlayer.lastVolume, closeTo(40.0, 0.001),
        reason: 'media_kit uses 0..100 volume scale');
    expect(backend.volume, closeTo(0.4, 0.001));

    await backend.seek(const Duration(seconds: 12));
    expect(backend.position, const Duration(seconds: 12));

    // Emit completed true twice -> deduplicated until next source/seek.
    platformPlayer.emitCompleted();
    platformPlayer.emitCompleted();
    await Future<void>.delayed(const Duration(milliseconds: 20));
    expect(completedEvents, hasLength(1));

    // Seek resets completed dedupe so a new completion is delivered.
    await backend.seek(const Duration(seconds: 0));
    platformPlayer.emitCompleted();
    await Future<void>.delayed(const Duration(milliseconds: 20));
    expect(completedEvents, hasLength(2));

    await backend.pause();
    expect(backend.playing, isFalse);
    await backend.stop();
    expect(platformPlayer.events, contains('stop'));

    // Volume stream from mpv (0..100) updates linear volume (0..1).
    platformPlayer.emitVolume(25.0);
    await Future<void>.delayed(const Duration(milliseconds: 10));
    expect(backend.volume, closeTo(0.25, 0.001));

    await backend.dispose();
    expect(backend, isNotNull);
    await sub.cancel();
  });

  test(
      'MediaKitAudioBackend waits briefly for duration before resuming at non-zero initialPosition',
      () async {
    final platformPlayer = FakeMpvPlatformPlayer();
    final player = mk.Player(platformPlayer: platformPlayer);
    final backend = MediaKitAudioBackend(
      playerFactory: () => player,
      ensureInitialized: () {},
    );
    await backend.init();

    final future = backend.setSource('http://example.test/song.mp3',
        initialPosition: const Duration(seconds: 40));
    await Future<void>.delayed(const Duration(milliseconds: 20));
    // Duration metadata arrives -> seek to resume position should run.
    platformPlayer.emitDuration(const Duration(seconds: 90));
    await future;

    expect(platformPlayer.events, contains('seek:40000'));
    await backend.dispose();
  });
}
