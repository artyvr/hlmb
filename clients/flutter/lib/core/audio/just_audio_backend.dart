import 'dart:async';

import 'package:just_audio/just_audio.dart';
import 'package:flutter/services.dart';

import 'audio_backend.dart';

/// `just_audio` adapter used on Android, iOS, and web.
class JustAudioBackend implements AudioBackend {
  JustAudioBackend({AudioPlayer? player}) : _player = player ?? AudioPlayer();

  final AudioPlayer _player;

  AudioPlayer get rawPlayer => _player;

  bool _inited = false;
  bool _disposed = false;
  bool _completedEmitted = false;
  Future<void>? _disposeFuture;
  final Set<Future<void>> _inFlight = <Future<void>>{};
  bool _playing = false;
  bool _buffering = false;
  Duration _position = Duration.zero;
  Duration? _duration;
  double _volume = 1.0;
  int? _audioSessionId;

  final List<StreamSubscription<dynamic>> _subs = [];
  final _playingCtrl = StreamController<bool>.broadcast();
  final _bufferingCtrl = StreamController<bool>.broadcast();
  final _positionCtrl = StreamController<Duration>.broadcast();
  final _durationCtrl = StreamController<Duration?>.broadcast();
  final _completedCtrl = StreamController<void>.broadcast();
  final _sessionCtrl = StreamController<int?>.broadcast();
  final _errorCtrl = StreamController<Object>.broadcast();

  @override
  String get engineName => 'just_audio';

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
  int? get audioSessionId => _audioSessionId;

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
    _inited = true;
    _volume = _player.volume;
    _subs.add(_player.playerStateStream.listen((state) {
      if (_disposed) return;
      final buffering = state.processingState == ProcessingState.loading ||
          state.processingState == ProcessingState.buffering;
      _playing =
          state.playing && state.processingState != ProcessingState.completed;
      _buffering = buffering;
      _playingCtrl.add(_playing);
      _bufferingCtrl.add(_buffering);
      if (state.processingState == ProcessingState.completed) {
        if (!_completedEmitted) {
          _completedEmitted = true;
          _completedCtrl.add(null);
        }
      } else if (state.processingState == ProcessingState.ready) {
        _completedEmitted = false;
      }
    }, onError: _onError));
    _subs.add(_player.positionStream.listen((pos) {
      if (_disposed) return;
      _position = pos;
      _positionCtrl.add(pos);
    }, onError: _onError));
    _subs.add(_player.durationStream.listen((dur) {
      if (_disposed) return;
      _duration = dur;
      _durationCtrl.add(dur);
    }, onError: _onError));
    _subs.add(_player.androidAudioSessionIdStream.listen((id) {
      if (_disposed) return;
      if (id == _audioSessionId) return;
      _audioSessionId = id;
      _sessionCtrl.add(id);
    }, onError: _onError));
    // just_audio surfaces async playback failures on playbackEventStream errors.
    _subs.add(_player.playbackEventStream.listen(
      (_) {},
      onError: _onError,
    ));
  }

  void _onError(Object error, [StackTrace? _]) {
    if (_disposed || _errorCtrl.isClosed) return;
    _errorCtrl.add(error);
  }

  /// Tracks native player futures so [dispose] can drain them before calling
  /// `AudioPlayer.dispose()`. Disposing `just_audio`'s AudioPlayer while an
  /// internal `setPlatform()` switch (triggered by `stop()`/`setUrl`) is still
  /// awaiting `disposePlayer` hits an upstream self-completing Future bug
  /// (`if (_disposed) return _platform;` inside `_platform = setPlatform()`).
  void _track(Future<void> future) {
    _inFlight.add(future);
    future.then(
      (_) => _inFlight.remove(future),
      onError: (Object _, StackTrace __) => _inFlight.remove(future),
    );
  }

  @override
  Future<void> setSource(
    String url, {
    Duration? initialPosition,
    Map<String, String>? headers,
  }) {
    if (_disposed) return Future<void>.value();
    final future =
        _setSourceImpl(url, initialPosition: initialPosition, headers: headers);
    _track(future);
    return future;
  }

  Future<void> _setSourceImpl(
    String url, {
    Duration? initialPosition,
    Map<String, String>? headers,
  }) async {
    try {
      final dur = await _player.setUrl(url,
          initialPosition: initialPosition, headers: headers);
      if (_disposed) return;
      _completedEmitted = false;
      _position = initialPosition ?? Duration.zero;
      if (dur != null) {
        _duration = dur;
        if (!_durationCtrl.isClosed) _durationCtrl.add(dur);
      }
      if (!_positionCtrl.isClosed) _positionCtrl.add(_position);
    } on PlayerInterruptedException {
      if (_disposed) return;
      rethrow;
    } on PlatformException catch (e) {
      if (_disposed || e.code == 'abort') return;
      rethrow;
    }
  }

  @override
  Future<void> play() {
    if (_disposed || _player.playing) return Future<void>.value();
    final future = _player.play().catchError((Object e) {
      if (_disposed || e is PlayerInterruptedException) return;
      throw e;
    });
    _track(future);
    return future;
  }

  @override
  Future<void> pause() {
    if (_disposed) return Future<void>.value();
    _playing = false;
    if (!_playingCtrl.isClosed) _playingCtrl.add(false);
    final future = _player.pause().catchError((Object e) {
      if (_disposed) return;
      throw e;
    });
    _track(future);
    return future;
  }

  @override
  Future<void> stop() {
    if (_disposed) return Future<void>.value();
    _playing = false;
    _buffering = false;
    _position = Duration.zero;
    if (!_playingCtrl.isClosed) _playingCtrl.add(false);
    if (!_bufferingCtrl.isClosed) _bufferingCtrl.add(false);
    if (!_positionCtrl.isClosed) _positionCtrl.add(Duration.zero);
    final future = _player.stop().catchError((Object e) {
      if (_disposed || e is PlayerInterruptedException) return;
      if (e is PlatformException && e.code == 'abort') return;
      throw e;
    });
    _track(future);
    return future;
  }

  @override
  Future<void> seek(Duration position) async {
    if (_disposed) return;
    _completedEmitted = false;
    await _player.seek(position);
    _position = position;
    if (!_positionCtrl.isClosed) _positionCtrl.add(position);
  }

  @override
  Future<void> setVolume(double volume) async {
    final v = volume.clamp(0.0, 1.0);
    _volume = v;
    if (!_disposed) await _player.setVolume(v);
  }

  @override
  Future<void> dispose() {
    final existing = _disposeFuture;
    if (existing != null) return existing;
    _disposed = true;
    final future = _disposeImpl();
    _disposeFuture = future;
    return future;
  }

  Future<void> _disposeImpl() async {
    // Drain native operations already started (especially stop() -> _setPlatformActive(false))
    // before setting just_audio's internal _disposed flag via AudioPlayer.dispose().
    final pending = _inFlight.toList(growable: false);
    if (pending.isNotEmpty) {
      try {
        await Future.wait<void>(
          pending.map((f) =>
              f.then<void>((_) {}, onError: (Object _, StackTrace __) {})),
        ).timeout(const Duration(seconds: 3), onTimeout: () => <void>[]);
      } catch (_) {}
    }
    // Let any just_audio microtasks following platform-channel replies settle.
    await Future<void>.delayed(Duration.zero);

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
    try {
      await _player.dispose();
    } catch (_) {
      // Never surface teardown races as uncaught async errors.
    }
  }
}
