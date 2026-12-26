/// Narrow cross-platform audio playback abstraction.
///
/// `PlayerController` owns queue, shuffle order, repeat modes, history, lyrics
/// position and EQ orchestration on top of this interface, while engine-specific
/// details (`just_audio` on Android/iOS/web, `media_kit` on Linux/Windows) stay
/// inside adapters. Unit/widget tests inject an in-memory fake implementation
/// and never touch native mpv, ExoPlayer, AVPlayer, or platform channels.
abstract class AudioBackend {
  /// Human-readable engine identifier: `just_audio` or `media_kit`.
  String get engineName;

  bool get playing;
  bool get buffering;
  Duration get position;
  Duration? get duration;

  /// Linear volume in the range 0.0..1.0.
  double get volume;

  /// Android audio session id for native effects (null/0 when unavailable).
  int? get audioSessionId;

  Stream<bool> get playingStream;
  Stream<bool> get bufferingStream;
  Stream<Duration> get positionStream;
  Stream<Duration?> get durationStream;

  /// Emits once when the current source reaches natural end-of-track.
  Stream<void> get completedStream;

  /// Emits when the platform audio session id changes (e.g. Android player start).
  Stream<int?> get audioSessionIdStream;

  /// Emits asynchronous playback errors that occur after `setSource`/`play`.
  Stream<Object> get errorStream;

  Future<void> init();

  /// Loads [url] as the single active source, resetting position unless
  /// [initialPosition] is given. Does not auto-play; caller calls `play()`.
  Future<void> setSource(
    String url, {
    Duration? initialPosition,
    Map<String, String>? headers,
  });

  /// Idempotent play: starts playback if not already playing. Completes once the
  /// play command has been issued (not when the track ends).
  Future<void> play();

  Future<void> pause();
  Future<void> stop();
  Future<void> seek(Duration position);
  Future<void> setVolume(double volume);
  Future<void> dispose();
}
