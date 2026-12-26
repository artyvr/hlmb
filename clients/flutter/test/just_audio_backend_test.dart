import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:just_audio/just_audio.dart';
import 'package:musicbox/core/audio/just_audio_backend.dart';

class _SlowStopAudioPlayer extends AudioPlayer {
  _SlowStopAudioPlayer(this.stopGate);

  final Future<void> stopGate;
  bool stopCalled = false;
  bool nativeDisposedCalled = false;
  bool stopFinishedBeforeDispose = false;

  @override
  Stream<PlayerState> get playerStateStream =>
      const Stream<PlayerState>.empty();

  @override
  Stream<Duration> get positionStream => const Stream<Duration>.empty();

  @override
  Stream<Duration?> get durationStream => const Stream<Duration?>.empty();

  @override
  Stream<int?> get androidAudioSessionIdStream => const Stream<int?>.empty();

  @override
  Stream<PlaybackEvent> get playbackEventStream =>
      const Stream<PlaybackEvent>.empty();

  @override
  Future<void> stop() async {
    stopCalled = true;
    await stopGate;
    stopFinishedBeforeDispose = !nativeDisposedCalled;
  }

  @override
  Future<void> dispose() async {
    nativeDisposedCalled = true;
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('dispose waits for in-flight native stop() to settle first', () async {
    final stopCompleter = Completer<void>();
    final raw = _SlowStopAudioPlayer(stopCompleter.future);
    final backend = JustAudioBackend(player: raw);
    await backend.init();

    // Fire stop() like resetForSessionEnd does (not awaited by caller).
    final stopFuture = backend.stop();
    expect(backend.playing, isFalse);
    expect(raw.stopCalled, isTrue);

    // Immediately dispose backend (like ProviderScope teardown after logout).
    var disposeDone = false;
    final disposeFuture = backend.dispose().then((_) => disposeDone = true);

    // Give dispose a chance to run microtasks before native stop finishes.
    await Future<void>.delayed(const Duration(milliseconds: 30));
    expect(disposeDone, isFalse,
        reason: 'AudioPlayer.dispose must not run while stop() is in flight');
    expect(raw.nativeDisposedCalled, isFalse);

    stopCompleter.complete();
    await stopFuture;
    await disposeFuture;
    expect(disposeDone, isTrue);
    expect(raw.stopFinishedBeforeDispose, isTrue);
    expect(raw.nativeDisposedCalled, isTrue);
  });
}
