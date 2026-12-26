import 'dart:async';

import 'package:media_kit/media_kit.dart' as mk;

import 'audio_backend.dart';

/// `media_kit` (libmpv) adapter for desktop Linux and Windows audio.
///
/// Never instantiate on Android/iOS (their native mpv libraries are intentionally
/// not bundled so mobile packages stay small and never pull desktop plugins).
/// `MediaKit.ensureInitialized()` runs lazily inside [init] — never at import time
/// and never in headless unit tests that inject a fake `AudioBackend`.
class MediaKitAudioBackend implements AudioBackend {
  MediaKitAudioBackend({
    mk.Player Function()? playerFactory,
    void Function()? ensureInitialized,
  })  : _playerFactory = playerFactory,
        _ensureInitializedOverride = ensureInitialized;

  static bool _mediaKitInitialized = false;

  final mk.Player Function()? _playerFactory;
  final void Function()? _ensureInitializedOverride;

  mk.Player? _player;
  bool _inited = false;
  bool _disposed = false;
  bool _completedEmitted = false;
  bool _playing = false;
  bool _buffering = false;
  Duration _position = Duration.zero;
  Duration? _duration;
  double _volume = 1.0;

  final List<StreamSubscription<dynamic>> _subs = [];
  final _playingCtrl = StreamController<bool>.broadcast();
  final _bufferingCtrl = StreamController<bool>.broadcast();
  final _positionCtrl = StreamController<Duration>.broadcast();
  final _durationCtrl = StreamController<Duration?>.broadcast();
  final _completedCtrl = StreamController<void>.broadcast();
  final _sessionCtrl = StreamController<int?>.broadcast();
  final _errorCtrl = StreamController<Object>.broadcast();

  @override
  String get engineName => 'media_kit';

  @override
  bool get playing => _playing;
  @override
  bool get buffering => _buffering;
  @override
  Duration get position => _position;
  @override
  Duration? get duration => _duration;
  @override
  double get volume => _volume;
  @override
  int? get audioSessionId => null;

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

  @override
  Future<void> init() async {
    if (_inited || _disposed) return;
    if (_ensureInitializedOverride != null) {
      _ensureInitializedOverride();
    } else if (!_mediaKitInitialized) {
      mk.MediaKit.ensureInitialized();
      _mediaKitInitialized = true;
    }
    _player = _playerFactory?.call() ??
        mk.Player(
          configuration: const mk.PlayerConfiguration(
            title: 'MusicBox',
            osc: false,
            vo: 'null',
          ),
        );
    _inited = true;
    final player = _player!;
    _subs.add(player.stream.playing.listen((v) {
      if (_disposed) return;
      _playing = v;
      _playingCtrl.add(v);
    }));
    _subs.add(player.stream.buffering.listen((v) {
      if (_disposed) return;
      _buffering = v;
      _bufferingCtrl.add(v);
    }));
    _subs.add(player.stream.position.listen((v) {
      if (_disposed) return;
      _position = v;
      _positionCtrl.add(v);
    }));
    _subs.add(player.stream.duration.listen((v) {
      if (_disposed) return;
      final d = v <= Duration.zero ? null : v;
      _duration = d;
      _durationCtrl.add(d);
    }));
    _subs.add(player.stream.volume.listen((v) {
      if (_disposed) return;
      _volume = (v / 100.0).clamp(0.0, 1.0);
    }));
    _subs.add(player.stream.completed.listen((done) {
      if (_disposed || !done) return;
      if (!_completedEmitted) {
        _completedEmitted = true;
        _completedCtrl.add(null);
      }
    }));
    _subs.add(player.stream.error.listen((msg) {
      if (_disposed || msg.isEmpty) return;
      if (!_errorCtrl.isClosed) _errorCtrl.add(StateError(msg));
    }));
  }

  @override
  Future<void> setSource(
    String url, {
    Duration? initialPosition,
    Map<String, String>? headers,
  }) async {
    final player = _player;
    if (player == null || _disposed) return;
    _completedEmitted = false;
    _position = initialPosition ?? Duration.zero;
    final wantResume =
        initialPosition != null && initialPosition > Duration.zero;
    await player.open(
      mk.Media(url, httpHeaders: headers),
      play: false,
    );
    if (_disposed) return;
    if (wantResume) {
      // libmpv needs the file header/demuxer loaded before seeking; wait briefly
      // for duration metadata (bounded) then seek to the saved position.
      try {
        await player.stream.duration
            .firstWhere((d) => d > Duration.zero)
            .timeout(const Duration(seconds: 4));
      } on TimeoutException {
        // Proceed with best-effort seek even if metadata was slow.
      }
      if (_disposed) return;
      try {
        await player.seek(initialPosition);
      } catch (_) {
        // Non-fatal: playback will start from beginning.
      }
    }
    _positionCtrl.add(_position);
  }

  @override
  Future<void> play() async {
    if (_disposed || _player == null) return;
    await _player!.play();
  }

  @override
  Future<void> pause() async {
    if (_disposed || _player == null) return;
    await _player!.pause();
    _playing = false;
    if (!_playingCtrl.isClosed) _playingCtrl.add(false);
  }

  @override
  Future<void> stop() async {
    if (_disposed || _player == null) return;
    await _player!.stop();
    _playing = false;
    _buffering = false;
    _position = Duration.zero;
    if (!_playingCtrl.isClosed) _playingCtrl.add(false);
    if (!_bufferingCtrl.isClosed) _bufferingCtrl.add(false);
    if (!_positionCtrl.isClosed) _positionCtrl.add(Duration.zero);
  }

  @override
  Future<void> seek(Duration position) async {
    if (_disposed || _player == null) return;
    _completedEmitted = false;
    await _player!.seek(position);
    _position = position;
    if (!_positionCtrl.isClosed) _positionCtrl.add(position);
  }

  @override
  Future<void> setVolume(double volume) async {
    _volume = volume.clamp(0.0, 1.0);
    if (!_disposed && _player != null) {
      // media_kit volume scale is 0..100.
      await _player!.setVolume(_volume * 100.0);
    }
  }

  @override
  Future<void> dispose() async {
    if (_disposed) return;
    _disposed = true;
    for (final sub in _subs) {
      await sub.cancel();
    }
    _subs.clear();
    await _playingCtrl.close();
    await _bufferingCtrl.close();
    await _positionCtrl.close();
    await _durationCtrl.close();
    await _completedCtrl.close();
    await _sessionCtrl.close();
    await _errorCtrl.close();
    final player = _player;
    _player = null;
    if (player != null) await player.dispose();
  }
}
