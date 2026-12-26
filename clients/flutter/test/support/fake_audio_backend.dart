import 'dart:async';

import 'package:musicbox/core/audio/audio_backend.dart';

/// In-memory fake audio engine for unit and widget tests. Pure Dart — never
/// initializes mpv, ExoPlayer, AVPlayer or any platform channel.
class FakeAudioBackend implements AudioBackend {
  bool disposed = false;
  bool _playing = false;
  bool _buffering = false;
  Duration _position = Duration.zero;
  Duration? _duration = const Duration(seconds: 60);
  double _volume = 1.0;
  int? _audioSessionId;

  int playCount = 0;
  int pauseCount = 0;
  int stopCount = 0;
  int disposeCount = 0;
  final List<String> loadedUrls = <String>[];
  final List<Duration?> initialPositions = <Duration?>[];
  final List<Duration> seeks = <Duration>[];
  final List<String> callLog = <String>[];

  /// When true, `setSource` throws for non-transcoded (original) URLs.
  bool failOriginalSources = false;

  /// When true, every `setSource` throws.
  bool failAllSources = false;

  /// When true, `play()` throws.
  bool failPlay = false;

  /// Optional gate awaited inside `play()` before starting playback.
  Future<void> Function()? beforePlayCompletes;

  /// Optional delay applied before completing `setSource` for URLs matching [slowSourceMatcher].
  Duration setSourceDelay = Duration.zero;
  bool Function(String url)? slowSourcePredicate;

  /// Optional external gate awaited inside `setSource` before finishing.
  Future<void> Function(String url)? beforeSetSourceCompletes;

  Duration defaultDuration = const Duration(seconds: 60);

  final _playingCtrl = StreamController<bool>.broadcast();
  final _bufferingCtrl = StreamController<bool>.broadcast();
  final _positionCtrl = StreamController<Duration>.broadcast();
  final _durationCtrl = StreamController<Duration?>.broadcast();
  final _completedCtrl = StreamController<void>.broadcast();
  final _sessionCtrl = StreamController<int?>.broadcast();
  final _errorCtrl = StreamController<Object>.broadcast();

  @override
  String get engineName => 'fake';

  @override
  bool get playing => _playing;
  @override
  bool get buffering => _buffering;
  void emitBuffering(bool value) {
    _buffering = value;
    if (!_bufferingCtrl.isClosed) _bufferingCtrl.add(value);
  }

  @override
  Duration get position => _position;
  @override
  Duration? get duration => _duration;
  @override
  double get volume => _volume;
  @override
  int? get audioSessionId => _audioSessionId;
  set audioSessionId(int? value) => _audioSessionId = value;

  @override
  Stream<bool> get playingStream => _playingCtrl.stream;
  @override
  Stream<bool> get bufferingStream => _bufferingCtrl.stream;
  @override
  Stream<Duration> get positionStream => _positionCtrl.stream;
  @override
  Stream<Duration?> get durationStream => _durationCtrl.stream;
  @override
  Stream<void> get completedStream => _completedCtrl.stream;
  @override
  Stream<int?> get audioSessionIdStream => _sessionCtrl.stream;
  @override
  Stream<Object> get errorStream => _errorCtrl.stream;

  int initCount = 0;

  @override
  Future<void> init() async {
    initCount++;
  }

  @override
  Future<void> setSource(
    String url, {
    Duration? initialPosition,
    Map<String, String>? headers,
  }) async {
    if (disposed) return;
    callLog.add('setSource:$url');
    if (beforeSetSourceCompletes != null) {
      await beforeSetSourceCompletes!(url);
    }
    if (disposed) return;
    if (setSourceDelay > Duration.zero &&
        (slowSourcePredicate?.call(url) ?? true)) {
      await Future<void>.delayed(setSourceDelay);
    }
    if (failAllSources) throw StateError('simulated source failure');
    if (failOriginalSources && !url.contains('transcode=')) {
      throw StateError('simulated original stream failure');
    }
    loadedUrls.add(url);
    initialPositions.add(initialPosition);
    _position = initialPosition ?? Duration.zero;
    _duration = defaultDuration;
    if (!_positionCtrl.isClosed) _positionCtrl.add(_position);
    if (!_durationCtrl.isClosed) _durationCtrl.add(_duration);
  }

  @override
  Future<void> play() async {
    if (disposed) return;
    if (beforePlayCompletes != null) await beforePlayCompletes!();
    if (disposed) return;
    playCount++;
    callLog.add('play');
    if (failPlay) throw StateError('simulated play failure');
    _playing = true;
    if (!_playingCtrl.isClosed) _playingCtrl.add(true);
  }

  @override
  Future<void> pause() async {
    if (disposed) return;
    pauseCount++;
    callLog.add('pause');
    _playing = false;
    if (!_playingCtrl.isClosed) _playingCtrl.add(false);
  }

  @override
  Future<void> stop() async {
    if (disposed) return;
    stopCount++;
    callLog.add('stop');
    _playing = false;
    _position = Duration.zero;
    if (!_playingCtrl.isClosed) _playingCtrl.add(false);
    if (!_positionCtrl.isClosed) _positionCtrl.add(Duration.zero);
  }

  @override
  Future<void> seek(Duration position) async {
    if (disposed) return;
    seeks.add(position);
    callLog.add('seek:${position.inMilliseconds}');
    _position = position;
    if (!_positionCtrl.isClosed) _positionCtrl.add(position);
  }

  @override
  Future<void> setVolume(double volume) async {
    _volume = volume.clamp(0.0, 1.0);
    callLog.add('volume:$_volume');
  }

  void emitPosition(Duration position) {
    _position = position;
    if (!_positionCtrl.isClosed) _positionCtrl.add(position);
  }

  void emitDuration(Duration? duration) {
    _duration = duration;
    if (!_durationCtrl.isClosed) _durationCtrl.add(duration);
  }

  /// Simulates natural track end (just_audio / libmpv LoopMode-off behavior).
  void emitCompleted() {
    _playing = false;
    if (!_playingCtrl.isClosed) _playingCtrl.add(false);
    if (!_completedCtrl.isClosed) _completedCtrl.add(null);
  }

  void emitAudioSessionId(int? id) {
    _audioSessionId = id;
    if (!_sessionCtrl.isClosed) _sessionCtrl.add(id);
  }

  void emitError(Object error) {
    if (!_errorCtrl.isClosed) _errorCtrl.add(error);
  }

  String? get lastLoadedUrl => loadedUrls.isEmpty ? null : loadedUrls.last;

  @override
  Future<void> dispose() async {
    if (disposed) return;
    disposed = true;
    disposeCount++;
    await _playingCtrl.close();
    await _bufferingCtrl.close();
    await _positionCtrl.close();
    await _durationCtrl.close();
    await _completedCtrl.close();
    await _sessionCtrl.close();
    await _errorCtrl.close();
  }
}
