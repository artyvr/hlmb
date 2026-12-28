import 'dart:async';
import 'dart:convert';
import 'dart:math';

import 'package:audio_service/audio_service.dart';
import 'package:flutter/foundation.dart';
import 'package:just_audio/just_audio.dart' show AudioPlayer, LoopMode;

import '../config.dart';
import '../core/api_client.dart';
import '../core/audio/audio_backend.dart';
import '../core/audio/audio_backend_factory.dart';
import '../core/audio/just_audio_backend.dart';
import '../core/capability.dart';
import '../core/eq_controller.dart';
import '../ui/theme.dart';
import '../core/media_controls/desktop_media_controls.dart';
import '../core/media_controls/desktop_media_controls_factory.dart';
import '../core/models.dart';

/// Queue, shuffle/repeat, seek, original-first streaming with one-time transcode
/// fallback, play history, server-synced settings, background/notification
/// controls (`audio_service` on Android/iOS) and MPRIS desktop controls (Linux).
///
/// Playback is driven through a narrow [AudioBackend] interface so unit and
/// widget tests can run completely headless with an in-memory fake player.
class PlayerController extends ChangeNotifier {
  PlayerController(
    this._api,
    this._eq, {
    Capabilities? capabilities,
    AudioBackend? audioBackend,
    AudioPlayer? player,
    Random? random,
    this.settingsDebounce = const Duration(milliseconds: 500),
    bool? enableAudioService,
    bool? enableDesktopMediaControls,
    DesktopMediaControls? desktopControls,
    Future<AudioHandler> Function(AudioHandler Function())?
        audioServiceInitializer,
  })  : capabilities = capabilities ?? Capabilities.detect(),
        _backend = audioBackend ??
            (player != null
                ? JustAudioBackend(player: player)
                : createAudioBackend(capabilities ?? Capabilities.detect())),
        _random = random ?? Random(),
        _desktopControls = desktopControls,
        _enableAudioService = enableAudioService ??
            ((capabilities?.platform ?? Capabilities.detect().platform) ==
                        'android' ||
                    (capabilities?.platform ??
                            Capabilities.detect().platform) ==
                        'ios') &&
                audioBackend == null &&
                player == null,
        _enableDesktopMediaControls = enableDesktopMediaControls ??
            (capabilities?.platform ?? Capabilities.detect().platform) ==
                    'linux' &&
                audioBackend == null &&
                !kIsWeb,
        _audioServiceInitializer = audioServiceInitializer;

  AppConfig get config => _api.config;
  final ApiClient _api;
  final EqController _eq;
  final Capabilities capabilities;
  final AudioBackend _backend;
  final Random _random;
  final Duration settingsDebounce;
  final bool _enableAudioService;
  final bool _enableDesktopMediaControls;
  final Future<AudioHandler> Function(AudioHandler Function())?
      _audioServiceInitializer;

  DesktopMediaControls? _desktopControls;
  bool _desktopControlsStarted = false;
  AudioHandler? _handler;

  List<Track> _queue = [];
  int _index = -1;

  // App-level shuffle order over `_queue` indices. `_queue` always keeps its
  // original deterministic order; `_shuffleOrder` is a permutation of indices.
  bool _shuffleEnabled = false;
  List<int> _shuffleOrder = [];
  int _shufflePos = 0;

  LoopMode _loopMode = LoopMode.off;

  bool _playing = false;
  bool _buffering = false;
  bool _endedAtQueueEnd = false;
  Duration _position = Duration.zero;
  Duration? _duration;
  double _volume = 1.0;
  String? _transcode;
  String? _bitrate;
  bool _usingFallback = false;
  String? _error;

  int _playRequestId = 0;
  int _loadedRequestId = 0;
  int _completionHandledForRequest = -1;
  int _fallbackAttemptedForRequest = -1;
  Future<void> _loadChain = Future<void>.value();
  _LoadToken? _activeLoadToken;

  bool _inited = false;
  bool _disposed = false;
  int? _lastEqSessionId;

  // Settings sync state: outbound pushes are gated until server settings have
  // been hydrated for the current user so local defaults never clobber server.
  bool _settingsHydrated = false;
  String? _hydratedUserId;
  bool _applyingSettings = false;
  bool _settingsPushInFlight = false;
  bool _settingsPushDirty = false;
  Timer? _settingsPushTimer;
  String? _lastSentSettingsSignature;
  String? _lastAppliedSettingsSignature;

  final List<StreamSubscription<dynamic>> _subs = [];

  List<Track> get queue => List.unmodifiable(_queue);
  int get index => _index;
  Track? get current =>
      _index >= 0 && _index < _queue.length ? _queue[_index] : null;
  bool get playing => _playing;
  bool get buffering => _buffering;
  Duration get position => _position;
  Duration? get duration =>
      _duration ??
      (current != null && current!.durationMs > 0
          ? Duration(milliseconds: current!.durationMs)
          : null);
  double get volume => _volume;
  String? get transcode => _transcode;
  String? get bitrate => _bitrate;
  String? get error => _error;
  LoopMode get loopMode => _loopMode;
  bool get shuffleEnabled => _shuffleEnabled;
  bool get repeatAll => _loopMode == LoopMode.all;
  bool get repeatOne => _loopMode == LoopMode.one;
  AudioBackend get backend => _backend;

  /// Returns the underlying `AudioPlayer` only when `just_audio` is the engine.
  AudioPlayer? get rawPlayer =>
      _backend is JustAudioBackend ? _backend.rawPlayer : null;

  AudioHandler? get audioHandler => _handler;

  /// Whether an OS-level media control integration is actually active.
  bool get mediaControlsActive {
    if (capabilities.platform == 'android' || capabilities.platform == 'ios') {
      return _handler != null;
    }
    return _desktopControlsStarted;
  }

  /// Runtime EQ availability reported by the native EQ session attach.
  bool get nativeEqActive => _eq.nativeActive;
  bool get usingFallbackTranscode => _usingFallback;

  bool get settingsHydrated => _settingsHydrated;

  Future<void> init() async {
    catppuccinFlavorNotifier.addListener(_onThemeFlavorChanged);
    if (_inited || _disposed) return;
    _inited = true;

    try {
      await _backend.init();
    } catch (e) {
      _error = 'Аудиодвижок недоступен: ${_sanitizeError(e)}';
      _notify();
      return;
    }
    if (_disposed) return;

    _subs.add(_backend.playingStream.listen((playing) {
      if (_disposed) return;
      _playing = playing;
      if (playing) _endedAtQueueEnd = false;
      _publishMediaState();
      _notify();
    }));
    _subs.add(_backend.bufferingStream.listen((buffering) {
      if (_disposed) return;
      _buffering = buffering;
      _publishMediaState();
      _notify();
    }));
    _subs.add(_backend.positionStream.listen((pos) {
      if (_disposed) return;
      _position = pos;
      _notify();
    }));
    _subs.add(_backend.durationStream.listen((dur) {
      if (_disposed || dur == null) return;
      _duration = dur;
      _notify();
    }));
    _subs.add(_backend.completedStream.listen((_) {
      if (_disposed) return;
      _onNaturalCompletion();
    }));
    _subs.add(_backend.errorStream.listen((err) {
      if (_disposed) return;
      _onBackendError(err);
    }));
    _subs.add(_backend.audioSessionIdStream.listen((id) {
      if (_disposed || id == null || id <= 0) return;
      if (id != _lastEqSessionId) {
        _lastEqSessionId = id;
        unawaited(_attachEq(requestId: _playRequestId));
      }
    }));
    _eq.onUserChange = (_) => _scheduleSettingsPush();

    // Stop playback and clear private state immediately if tokens are cleared
    // (explicit logout, server switch, or refresh token rejected by server).
    _subs.add(_api.onSessionEnded.listen((_) {
      if (_disposed) return;
      unawaited(resetForSessionEnd());
    }));

    if (_enableAudioService &&
        (capabilities.platform == 'android' ||
            capabilities.platform == 'ios')) {
      try {
        MusicBoxAudioHandler builder() => MusicBoxAudioHandler(this);
        _handler = await (_audioServiceInitializer != null
                ? _audioServiceInitializer(builder)
                : AudioService.init(
                    builder: builder,
                    config: const AudioServiceConfig(
                      androidNotificationChannelId:
                          'com.musicbox.channel.audio',
                      androidNotificationChannelName: 'Воспроизведение MusicBox',
                      androidNotificationOngoing: true,
                      androidStopForegroundOnPause: true,
                    ),
                  ))
            .timeout(const Duration(seconds: 10));
      } catch (_) {
        _handler = null;
      }
    }

    if (_enableDesktopMediaControls && capabilities.platform == 'linux') {
      final controls =
          _desktopControls ?? createDesktopMediaControls(_mediaCallbacks());
      if (controls != null) {
        _desktopControls ??= controls;
        try {
          _desktopControlsStarted = await controls.start();
        } catch (_) {
          _desktopControlsStarted = false;
        }
      }
    }

    _publishMediaState();
    _notify();
  }

  MediaControlCallbacks _mediaCallbacks() => MediaControlCallbacks(
        onPlay: play,
        onPause: pause,
        onPlayPause: togglePlayPause,
        onStop: stop,
        onNext: next,
        onPrevious: previous,
        onSeekAbsolute: (pos) => seek(pos),
        onSeekRelative: (offset) => seek(_position + offset),
        onSetVolume: setVolume,
        onSetShuffle: setShuffle,
        onSetLoopStatus: (status) {
          final mode = switch (status) {
            'Track' => LoopMode.one,
            'Playlist' => LoopMode.all,
            _ => LoopMode.off,
          };
          return setRepeatMode(mode);
        },
      );

  bool _isCurrentRequest(int requestId) =>
      !_disposed && requestId == _playRequestId && current != null;

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  // ── Queue & playback entry points ─────────────────────────────────────────

  Future<void> playQueue(List<Track> tracks, int startIndex,
      {bool? shuffle}) async {
    if (tracks.isEmpty || _disposed) return;
    _queue = List<Track>.of(tracks);
    _index = startIndex.clamp(0, tracks.length - 1);
    _error = null;
    _endedAtQueueEnd = false;
    _usingFallback = false;
    if (shuffle != null) {
      _shuffleEnabled = shuffle;
    }
    if (_shuffleEnabled) {
      _buildShuffleOrder(anchor: _index);
    } else {
      _shuffleOrder = [];
      _shufflePos = 0;
    }
    _publishMediaState();
    _notify();
    await _loadCurrent();
  }

  Future<void> playTrack(Track track) => playQueue([track], 0);

  /// Plays a shuffled traversal of [tracks] starting at a random track, leaving
  /// app-level shuffle enabled (`shuffleEnabled == true`).
  Future<void> playShuffled(List<Track> tracks) async {
    if (tracks.isEmpty || _disposed) return;
    final startIndex = tracks.length > 1 ? _random.nextInt(tracks.length) : 0;
    await playQueue(tracks, startIndex, shuffle: true);
  }

  /// Plays the track already in [queue] at [index] without resetting shuffle order.
  Future<void> playAt(int index) async {
    if (index < 0 || index >= _queue.length || _disposed) return;
    _index = index;
    _endedAtQueueEnd = false;
    if (_shuffleEnabled) {
      final pos = _shuffleOrder.indexOf(index);
      if (pos >= 0) _shufflePos = pos;
    }
    _publishMediaState();
    _notify();
    await _loadCurrent();
  }

  Future<void> addToQueue(Track track) async {
    final wasEmpty = _queue.isEmpty;
    _queue.add(track);
    if (_shuffleEnabled && !wasEmpty) {
      // Insert the new track into the remaining shuffle order after current pos.
      final insertAt = _shufflePos +
          1 +
          (_random.nextInt(_shuffleOrder.length - _shufflePos));
      _shuffleOrder.insert(
          insertAt.clamp(0, _shuffleOrder.length), _queue.length - 1);
    }
    _publishMediaState();
    _notify();
  }

  // ── Loading & race-safe engine orchestration ──────────────────────────────

  Future<void> _loadCurrent({Duration? initialPosition}) {
    if (_disposed) return Future<void>.value();
    final token = _LoadToken(++_playRequestId);
    _completionHandledForRequest = -1;
    _buffering = true;
    _error = null;
    _position = initialPosition ?? Duration.zero;
    final track = current;
    if (track != null && track.durationMs > 0) {
      _duration = Duration(milliseconds: track.durationMs);
    }
    _publishMediaState();
    _notify();

    final completer = Completer<void>();
    _loadChain = _loadChain.catchError((_) {}).then((_) async {
      _activeLoadToken = token;
      try {
        await _performLoad(token,
            useFallbackTranscode: false, initialPosition: initialPosition);
      } catch (_) {
        // Never let an engine exception break the serialization chain.
      } finally {
        if (identical(_activeLoadToken, token)) _activeLoadToken = null;
        if (!completer.isCompleted) completer.complete();
      }
    });
    return completer.future;
  }

  bool _loadTokenActive(_LoadToken token) =>
      !token.cancelled && _isCurrentRequest(token.id);

  Future<void> _performLoad(
    _LoadToken token, {
    required bool useFallbackTranscode,
    Duration? initialPosition,
  }) async {
    final requestId = token.id;
    final track = current;
    if (track == null || !_loadTokenActive(token)) return;

    final effectiveTranscode = useFallbackTranscode ? 'mp3' : _transcode;
    final effectiveBitrate = useFallbackTranscode
        ? '192k'
        : (_transcode == 'flac'
            ? null
            : (_bitrate ?? (_transcode != null ? '192k' : null)));

    var startAt = initialPosition ?? Duration.zero;
    if (startAt < Duration.zero) startAt = Duration.zero;

    try {
      final url = await _api.streamUrl(
        track.id,
        transcode: effectiveTranscode,
        bitrate: effectiveBitrate,
      );
      if (!_loadTokenActive(token)) return;
      await _backend.setSource(url, initialPosition: startAt);
      if (!_loadTokenActive(token)) {
        // Cancelled (pause() or superseded) while setSource was in flight.
        // Silence the late source before leaving the serialized chain; newer
        // loads run strictly after us and are therefore unaffected.
        try {
          await _backend.pause();
        } catch (_) {}
        if (!_disposed && _playRequestId == requestId && current != null) {
          // Same track is still selected and merely paused: remember its loaded
          // source so a subsequent play() resumes it directly without reload.
          _loadedRequestId = requestId;
          _completionHandledForRequest = -1;
          _buffering = false;
          _playing = false;
          _publishMediaState();
          _notify();
        }
        return;
      }
      _loadedRequestId = requestId;
      _completionHandledForRequest = -1;
      await _backend.play();
      if (!_loadTokenActive(token)) {
        // A newer request superseded us or pause() was pressed while play() was
        // starting: silence this source and NEVER overwrite _position/_playing.
        await _backend.pause();
        if (!_disposed && _playRequestId == requestId && current != null) {
          _buffering = false;
          _playing = false;
          _publishMediaState();
          _notify();
        }
        return;
      }
      _playing = true;
      _buffering = false;
      _usingFallback = useFallbackTranscode || effectiveTranscode != null;
      _error = null;
      _endedAtQueueEnd = false;
      _position = startAt;
      unawaited(_api.recordPlay(track.id).catchError((_) {}));
      _publishMediaState();
      _notify();
      // Do not block the serialized load chain on audio-session EQ attach
      // retries; session-id stream also triggers attach independently.
      unawaited(_attachEq(requestId: requestId));
      return;
    } catch (e) {
      if (!_loadTokenActive(token)) return;
      // Original-first fallback: try one on-demand MP3 transcode when the
      // original stream fails to load/play.
      if (!useFallbackTranscode && effectiveTranscode == null) {
        _fallbackAttemptedForRequest = requestId;
        await _performLoad(token,
            useFallbackTranscode: true, initialPosition: initialPosition);
        return;
      }
      _error = 'Не удалось воспроизвести ${track.displayTitle()} (${_sanitizeError(e)})';
      _playing = false;
      _buffering = false;
      _publishMediaState();
      _notify();
    }
  }

  Future<void> _attachEq({required int requestId, int? sessionId}) async {
    if (!capabilities.nativeEq || _disposed) return;
    var sid = sessionId ?? _backend.audioSessionId;
    for (var attempt = 0; attempt < 5 && (sid == null || sid <= 0); attempt++) {
      if (requestId != _playRequestId || _disposed) return;
      await Future<void>.delayed(const Duration(milliseconds: 150));
      if (requestId != _playRequestId || _disposed) return;
      sid = _backend.audioSessionId;
    }
    if (sid == null || sid <= 0) return;
    if (requestId != _playRequestId || _disposed) return;
    _lastEqSessionId = sid;
    await _eq.attachSession(sid);
  }

  static String _sanitizeError(Object error) {
    final raw = error
        .toString()
        .replaceAll(RegExp(r'token=[^&\s]+'), 'token=***')
        .replaceAll(RegExp(r'Bearer\s+\S+'), 'Bearer ***');
    return raw.length > 140 ? '${raw.substring(0, 140)}…' : raw;
  }

  // ── Transport ─────────────────────────────────────────────────────────────

  /// Explicit, idempotent play: pressing Play while already playing keeps playing.
  Future<void> play() async {
    if (_disposed || current == null) return;
    if (_activeLoadToken != null) {
      // A load is still executing in the serialized chain. Queue a resume behind
      // it (new request token invalidates the old load) preserving live position
      // instead of issuing a concurrent backend.play() that the old task's
      // cancellation cleanup would immediately pause.
      await _loadCurrent(initialPosition: _position);
      return;
    }
    if (_backend.playing && !_endedAtQueueEnd) {
      _playing = true;
      _publishMediaState();
      _notify();
      return;
    }
    if (_endedAtQueueEnd ||
        _loadedRequestId != _playRequestId ||
        _loadedRequestId == 0) {
      _endedAtQueueEnd = false;
      await _loadCurrent();
      return;
    }
    try {
      await _backend.play();
      if (_disposed) return;
      _playing = true;
      _error = null;
      _publishMediaState();
      _notify();
    } catch (_) {
      await _loadCurrent();
    }
  }

  /// Explicit, idempotent pause.
  Future<void> pause() async {
    if (_disposed) return;
    // Cancel any in-flight load token immediately so its late async completion
    // cannot reset _position back to startAt or set _playing back to true.
    _activeLoadToken?.cancelled = true;
    _playing = false;
    _buffering = false;
    _publishMediaState();
    _notify();
    await _backend.pause();
    if (_disposed) return;
    _playing = false;
    _publishMediaState();
    _notify();
  }

  Future<void> togglePlayPause() async {
    if (current == null || _disposed) return;
    if (_playing && !_endedAtQueueEnd) {
      await pause();
    } else {
      await play();
    }
  }

  Future<void> stop() async {
    if (_disposed) return;
    _playRequestId++;
    _loadedRequestId = 0;
    await _backend.stop();
    if (_disposed) return;
    _playing = false;
    _buffering = false;
    _position = Duration.zero;
    _publishMediaState();
    _notify();
  }

  /// Stops audio, clears queue and per-session settings state on logout/server
  /// switch. Called automatically via `ApiClient.onSessionEnded`.
  Future<void> resetForSessionEnd() async {
    if (_disposed) return;
    _settingsPushTimer?.cancel();
    _settingsPushTimer = null;
    _settingsHydrated = false;
    _hydratedUserId = null;
    _settingsPushDirty = false;
    _lastSentSettingsSignature = null;
    _lastAppliedSettingsSignature = null;

    _playRequestId++;
    _loadedRequestId = 0;
    _queue = [];
    _index = -1;
    _shuffleOrder = [];
    _shufflePos = 0;
    _shuffleEnabled = false;
    _loopMode = LoopMode.off;
    _playing = false;
    _buffering = false;
    _endedAtQueueEnd = false;
    _position = Duration.zero;
    _duration = null;
    _transcode = null;
    _bitrate = null;
    _usingFallback = false;
    _error = null;
    try {
      await _backend.stop();
    } catch (_) {}
    try {
      await _eq.detachSession();
    } catch (_) {}
    _publishMediaState();
    _notify();
  }

  void _buildShuffleOrder({required int anchor}) {
    final rest = <int>[
      for (var i = 0; i < _queue.length; i++)
        if (i != anchor) i,
    ];
    rest.shuffle(_random);
    _shuffleOrder = [anchor, ...rest];
    _shufflePos = 0;
  }

  Future<void> next() async {
    if (_queue.isEmpty || current == null || _disposed) return;
    final target = _computeNextTarget();
    if (target == null) {
      await _stopAtEndOfQueue();
      return;
    }
    await _applyIndexTarget(target);
  }

  /// Computes `(index, shufflePos)` for advancing one track, or null to stop.
  (int, int)? _computeNextTarget() {
    if (_shuffleEnabled) {
      if (_shufflePos + 1 < _shuffleOrder.length) {
        final nextPos = _shufflePos + 1;
        return (_shuffleOrder[nextPos], nextPos);
      }
      if (_loopMode == LoopMode.all) {
        final order = [for (var i = 0; i < _queue.length; i++) i]
          ..shuffle(_random);
        if (order.length > 1 && order.first == _index) {
          final tmp = order[0];
          order[0] = order[1];
          order[1] = tmp;
        }
        _shuffleOrder = order;
        return (order[0], 0);
      }
      return null;
    }
    if (_index + 1 < _queue.length) return (_index + 1, 0);
    if (_loopMode == LoopMode.all) return (0, 0);
    return null;
  }

  Future<void> _applyIndexTarget((int, int) target) async {
    _index = target.$1;
    _shufflePos = target.$2;
    _endedAtQueueEnd = false;
    _publishMediaState();
    _notify();
    await _loadCurrent();
  }

  Future<void> previous() async {
    if (_queue.isEmpty || current == null || _disposed) return;
    if (_position > const Duration(seconds: 3)) {
      await seek(Duration.zero);
      return;
    }
    int target;
    var nextShufflePos = _shufflePos;
    if (_shuffleEnabled) {
      if (_shufflePos > 0) {
        nextShufflePos = _shufflePos - 1;
        target = _shuffleOrder[nextShufflePos];
      } else if (_loopMode == LoopMode.all && _shuffleOrder.isNotEmpty) {
        nextShufflePos = _shuffleOrder.length - 1;
        target = _shuffleOrder[nextShufflePos];
      } else {
        target = _index;
      }
    } else {
      if (_index > 0) {
        target = _index - 1;
      } else if (_loopMode == LoopMode.all) {
        target = _queue.length - 1;
      } else {
        target = 0;
      }
    }
    _index = target;
    _shufflePos = nextShufflePos;
    _endedAtQueueEnd = false;
    _publishMediaState();
    _notify();
    await _loadCurrent();
  }

  void _onNaturalCompletion() {
    if (_disposed || current == null) return;
    final completedRequest = _loadedRequestId;
    // Ignore completions from a previous source while a newer track is loading,
    // and ignore duplicate completion signals for the same loaded source.
    if (completedRequest == 0 || completedRequest != _playRequestId) return;
    if (_completionHandledForRequest == completedRequest) return;
    _completionHandledForRequest = completedRequest;

    if (_loopMode == LoopMode.one) {
      // Repeat-one: replay the same track from position zero (single advance).
      unawaited(_loadCurrent(initialPosition: Duration.zero));
      return;
    }
    unawaited(_advanceAfterCompletion());
  }

  Future<void> _advanceAfterCompletion() async {
    if (_disposed || current == null) return;
    // Repeat-one was already handled by _onNaturalCompletion.
    final target = _computeNextTarget();
    if (target == null) {
      await _stopAtEndOfQueue();
      return;
    }
    await _applyIndexTarget(target);
  }

  Future<void> _stopAtEndOfQueue() async {
    _playRequestId++;
    _loadedRequestId = 0;
    await _backend.pause();
    if (_disposed) return;
    _playing = false;
    _buffering = false;
    _endedAtQueueEnd = true;
    _publishMediaState();
    _notify();
  }

  Future<void> seek(Duration position) async {
    if (current == null || _disposed) return;
    var target = position < Duration.zero ? Duration.zero : position;
    final dur = duration;
    if (dur != null && dur > Duration.zero && target > dur) target = dur;
    await _backend.seek(target);
    if (_disposed) return;
    _position = target;
    _endedAtQueueEnd = false;
    if (_desktopControlsStarted) _desktopControls?.notifySeek(target);
    _notify();
  }

  // ── Shuffle, repeat, volume, quality ──────────────────────────────────────

  Future<void> setShuffle(bool enabled) async {
    if (_shuffleEnabled == enabled || _disposed) return;
    _shuffleEnabled = enabled;
    if (enabled) {
      final anchor = current == null ? 0 : _index;
      if (_queue.isNotEmpty) _buildShuffleOrder(anchor: anchor);
    } else {
      _shuffleOrder = [];
      _shufflePos = 0;
    }
    _publishMediaState();
    _notify();
  }

  Future<void> setRepeatMode(LoopMode mode) async {
    _loopMode = mode;
    _publishMediaState();
    _notify();
  }

  Future<void> cycleRepeat() => setRepeatMode(
        switch (_loopMode) {
          LoopMode.off => LoopMode.all,
          LoopMode.all => LoopMode.one,
          LoopMode.one => LoopMode.off,
        },
      );

  Future<void> setVolume(double value) async {
    _volume = value.clamp(0.0, 1.0);
    await _backend.setVolume(_volume);
    _notify();
    _scheduleSettingsPush();
  }

  /// Sets transcode format (`null` or `'original'` for original file, or
  /// `'mp3'|'aac'|'opus'|'flac'`) and optional bitrate (`'128k'`..`'320k'`).
  /// Preserves the current playback position across the stream reload.
  Future<void> setTranscode(String? format, {String? bitrate}) async {
    final normalized = (format == null || format == 'original') ? null : format;
    final changed =
        _transcode != normalized || (bitrate != null && bitrate != _bitrate);
    _transcode = normalized;
    if (bitrate != null && bitrate.isNotEmpty) {
      _bitrate = bitrate;
    } else if (normalized != null && normalized != 'flac' && _bitrate == null) {
      _bitrate = '192k';
    }
    _usingFallback = false;
    _error = null;
    _publishMediaState();
    _notify();
    _scheduleSettingsPush();
    if (current != null && changed) {
      await _loadCurrent(initialPosition: _position);
    }
  }

  void _onBackendError(Object error) {
    if (_disposed || current == null || _loadedRequestId == 0) return;
    if (_loadedRequestId != _playRequestId) return; // stale source error
    if (_transcode == null &&
        !_usingFallback &&
        _fallbackAttemptedForRequest != _playRequestId) {
      final requestId = _playRequestId;
      final token = _LoadToken(requestId);
      _fallbackAttemptedForRequest = requestId;
      final savedPosition = _position;
      // Chain onto _loadChain so async stream errors also respect load order
      // and pause()/newer loads can cancel it via its token.
      _loadChain = _loadChain.catchError((_) {}).then((_) async {
        _activeLoadToken = token;
        try {
          if (!_loadTokenActive(token)) return;
          await _performLoad(token,
              useFallbackTranscode: true, initialPosition: savedPosition);
        } finally {
          if (identical(_activeLoadToken, token)) _activeLoadToken = null;
        }
      });
      return;
    }
    _error = 'Ошибка воспроизведения: ${_sanitizeError(error)}';
    _playing = false;
    _buffering = false;
    _publishMediaState();
    _notify();
  }

  // ── Server settings sync (hydrate once, debounced push, echo-safe) ─────────

  /// Hydrates player/EQ preferences from the authenticated user's `settings`
  /// JSON exactly once per `(userId, server session)`. Does not push back.
  Future<void> hydrateSettings(Map<String, dynamic>? serverSettings,
      {String? userId}) async {
    if (_disposed) return;
    if (_settingsHydrated && _hydratedUserId == userId) return;
    _settingsPushTimer?.cancel();
    _settingsPushTimer = null;
    _settingsPushDirty = false;
    _hydratedUserId = userId;
    _applyingSettings = true;
    try {
      await _applySettingsLocal(serverSettings ?? const {});
    } finally {
      _applyingSettings = false;
    }
    if (_disposed) return;
    _settingsHydrated = true;
    _lastAppliedSettingsSignature = _signatureOfLocalPayload();
    _lastSentSettingsSignature = null;
    _notify();
  }

  /// Applies `user.settings.updated` WS payloads without re-pushing an echo.
  Future<void> applyRemoteSettings(Map<String, dynamic> mergedSettings) async {
    if (_disposed) return;
    final incomingSig = _signatureForIncoming(mergedSettings);
    if (incomingSig == _signatureOfLocalPayload() ||
        incomingSig == _lastAppliedSettingsSignature) {
      return; // Already applied locally; never re-apply or re-push identical state.
    }
    if ((_settingsPushInFlight || _settingsPushDirty) &&
        incomingSig == _lastSentSettingsSignature) {
      return; // In-flight echo of our own PATCH; local state already pushed.
    }
    if (!_settingsHydrated) {
      await hydrateSettings(mergedSettings, userId: _hydratedUserId);
      return;
    }
    _applyingSettings = true;
    try {
      await _applySettingsLocal(mergedSettings);
    } finally {
      _applyingSettings = false;
    }
    // Note: echo prevention is primarily structural (remote applies never call
    // user setters / onUserChange, so they can never schedule an outbound push).
    // Update last-applied signature to the state actually applied locally.
    _lastAppliedSettingsSignature = _signatureOfLocalPayload();
  }

  Future<void> _applySettingsLocal(Map<String, dynamic> s) async {
    var reloadQuality = false;
    final oldTranscode = _transcode;
    final oldBitrate = _bitrate;

    if (s['volume'] is num) {
      final v = (s['volume'] as num).toDouble().clamp(0.0, 1.0);
      _volume = v;
      await _backend.setVolume(v);
    }

    String? mappedTranscode;
    String? mappedBitrate;
    var hasQuality = false;
    if (s['quality'] is String) {
      hasQuality = true;
      final q = s['quality'] as String;
      switch (q) {
        case 'original':
          mappedTranscode = null;
        case 'mp3':
        case 'aac':
        case 'opus':
        case 'flac':
          mappedTranscode = q;
        case 'high':
          mappedTranscode = 'mp3';
          mappedBitrate = '320k';
        case 'medium':
          mappedTranscode = 'mp3';
          mappedBitrate = '192k';
        case 'low':
          mappedTranscode = 'mp3';
          mappedBitrate = '128k';
        default:
          hasQuality = false;
      }
    } else if (s['transcode'] is String) {
      final t = s['transcode'] as String;
      hasQuality = true;
      mappedTranscode = t == 'original' ? null : t;
    } else if (s.containsKey('transcode') && s['transcode'] == null) {
      hasQuality = true;
      mappedTranscode = null;
    }
    if (s['bitrate'] is String && s['bitrate'] != '') {
      mappedBitrate = s['bitrate'] as String;
    }
    if (hasQuality) {
      _transcode = mappedTranscode;
      if (mappedTranscode == null) {
        // Keep remembered bitrate locally for later transcode switches.
      } else {
        // Explicit bitrate wins; else preset bitrate (high/medium/low); else web's
        // default transcode bitrate of 192k for plain mp3/aac/opus format names.
        _bitrate = mappedBitrate ??
            (mappedTranscode == 'flac'
                ? null
                : (s['bitrate'] is String && (s['bitrate'] as String).isNotEmpty
                    ? s['bitrate'] as String
                    : '192k'));
      }
      if (_transcode != oldTranscode ||
          (_transcode != null && _bitrate != oldBitrate)) {
        reloadQuality = true;
      }
    }

    if (s['eq'] is Map) {
      await _eq.applySettings(s['eq']);
    }

    if (s['theme'] is String) {
      await applyThemeFlavorFromServer(s['theme']);
    }

    if (reloadQuality && current != null) {
      await _loadCurrent(initialPosition: _position);
    } else {
      _notify();
    }
  }

  Map<String, dynamic> _outboundSettingsPayload() {
    final payload = <String, dynamic>{
      'theme': catppuccinFlavorNotifier.value.storageKey,
      'volume': double.parse(_volume.toStringAsFixed(3)),
      'quality': _transcode ?? 'original',
      'eq': _eq.toSettingsMap(),
    };
    if (_transcode != null && _transcode != 'flac') {
      payload['bitrate'] = _bitrate ?? '192k';
    }
    return payload;
  }

  String _signatureOfLocalPayload() =>
      _canonicalJson(_outboundSettingsPayload());

  String _signatureForIncoming(Map<String, dynamic> incoming) {
    final normalized = _normalizeManagedSettings(incoming);
    final local = _outboundSettingsPayload();
    final merged = <String, dynamic>{...local, ...normalized};
    if (normalized['eq'] is Map) {
      merged['eq'] = <String, dynamic>{
        ...(local['eq'] as Map).map((k, v) => MapEntry(k.toString(), v)),
        ...(normalized['eq'] as Map).map((k, v) => MapEntry(k.toString(), v)),
      };
    }
    if (merged['quality'] == 'original' || merged['quality'] == 'flac') {
      merged.remove('bitrate');
    }
    return _canonicalJson(merged);
  }

  static Map<String, dynamic> _normalizeManagedSettings(
      Map<String, dynamic> raw) {
    final out = <String, dynamic>{};
    if (raw['volume'] is num) {
      out['volume'] =
          double.parse(((raw['volume'] as num).toDouble()).toStringAsFixed(3));
    }
    String? q;
    String? br;
    var hasQ = false;
    if (raw['quality'] is String) {
      final s = raw['quality'] as String;
      switch (s) {
        case 'original':
          q = 'original';
          hasQ = true;
        case 'mp3':
        case 'aac':
        case 'opus':
        case 'flac':
          q = s;
          hasQ = true;
        case 'high':
          q = 'mp3';
          br = '320k';
          hasQ = true;
        case 'medium':
          q = 'mp3';
          br = '192k';
          hasQ = true;
        case 'low':
          q = 'mp3';
          br = '128k';
          hasQ = true;
      }
    } else if (raw['transcode'] is String) {
      final t = raw['transcode'] as String;
      q = t == 'original' ? 'original' : t;
      hasQ = true;
    } else if (raw.containsKey('transcode') && raw['transcode'] == null) {
      q = 'original';
      hasQ = true;
    }
    if (hasQ) {
      out['quality'] = q;
      if (q != 'original' && q != 'flac') {
        out['bitrate'] =
            (raw['bitrate'] is String && (raw['bitrate'] as String).isNotEmpty)
                ? raw['bitrate']
                : (br ?? '192k');
      }
    }
    if (raw['eq'] is Map) {
      final eq = Map<String, dynamic>.from(raw['eq'] as Map);
      final rawBands = eq['bands'] is List
          ? eq['bands'] as List
          : (eq['gains'] is List ? eq['gains'] as List : null);
      List<int>? bands;
      if (rawBands != null && rawBands.length == eqFrequenciesHz.length) {
        bands = rawBands
            .map((v) => (v is num ? v.round() : (int.tryParse('$v') ?? 0))
                .clamp(eqMinGainDb, eqMaxGainDb))
            .toList();
      }
      final normEq = <String, dynamic>{};
      if (eq.containsKey('enabled')) normEq['enabled'] = eq['enabled'] == true;
      if (eq['preset'] is String && (eq['preset'] as String).isNotEmpty) {
        normEq['preset'] = eq['preset'] as String;
      } else if (bands != null) {
        normEq['preset'] = _presetNameForBands(bands);
      }
      if (bands != null) normEq['bands'] = bands;
      out['eq'] = normEq;
    }
    if (raw['theme'] is String) {
      out['theme'] = normalizeCatppuccinFlavor(raw['theme']).storageKey;
    }
    return out;
  }

  static String _presetNameForBands(List<int> bands) {
    for (final e in eqPresets.entries) {
      var same = true;
      for (var i = 0; i < bands.length; i++) {
        if (e.value[i] != bands[i]) {
          same = false;
          break;
        }
      }
      if (same) return e.key;
    }
    return 'Custom';
  }

  static String _canonicalJson(Object? value) {
    Object? sort(Object? v) {
      if (v is Map) {
        final keys = v.keys.map((k) => k.toString()).toList()..sort();
        return {for (final k in keys) k: sort(v[k])};
      }
      if (v is List) return v.map(sort).toList();
      return v;
    }

    return jsonEncode(sort(value));
  }

  void _onThemeFlavorChanged() {
    _scheduleSettingsPush();
  }

  void _scheduleSettingsPush() {
    if (_disposed || !_settingsHydrated || _applyingSettings) return;
    _settingsPushDirty = true;
    _settingsPushTimer?.cancel();
    _settingsPushTimer = Timer(settingsDebounce, () {
      unawaited(flushSettings());
    });
  }

  /// Immediately flushes any debounced settings push (used on demand and tests).
  Future<void> flushSettings() async {
    if (_disposed || !_settingsHydrated || _applyingSettings) return;
    _settingsPushTimer?.cancel();
    _settingsPushTimer = null;
    if (_settingsPushInFlight) {
      _settingsPushDirty = true;
      return;
    }
    if (!_settingsPushDirty) return;
    _settingsPushInFlight = true;
    try {
      while (_settingsPushDirty &&
          !_disposed &&
          _settingsHydrated &&
          !_applyingSettings) {
        _settingsPushDirty = false;
        final payload = _outboundSettingsPayload();
        final sig = _canonicalJson(payload);
        if (sig == _lastSentSettingsSignature) continue;
        _lastSentSettingsSignature = sig;
        try {
          await _api.updateMe(settings: payload);
        } on ApiError {
          // Transient push failure: preferences remain applied locally and
          // next user change will retry.
          _lastSentSettingsSignature = null;
          break;
        }
      }
    } finally {
      _settingsPushInFlight = false;
    }
  }

  // ── OS media state publication ────────────────────────────────────────────

  void _publishMediaState() {
    if (_disposed) return;
    final track = current;
    final handler = _handler;
    if (handler is MusicBoxAudioHandler) {
      handler.setMediaItem(track == null
          ? null
          : MediaItem(
              id: track.id,
              title: track.displayTitle(),
              artist: track.artist,
              album: track.album,
              duration: track.durationMs > 0
                  ? Duration(milliseconds: track.durationMs)
                  : duration,
              artUri: track.coverPath != null && track.coverPath!.isNotEmpty
                  ? Uri.tryParse(config.coverUrl(track.coverPath))
                  : null,
            ));
      handler.setQueueItems(_queue
          .map((t) => MediaItem(
                id: t.id,
                title: t.displayTitle(),
                artist: t.artist,
                duration: t.durationMs > 0
                    ? Duration(milliseconds: t.durationMs)
                    : null,
                artUri: t.coverPath != null && t.coverPath!.isNotEmpty
                    ? Uri.tryParse(config.coverUrl(t.coverPath))
                    : null,
              ))
          .toList());
      handler.setPlayback(PlaybackState(
        controls: [
          MediaControl.skipToPrevious,
          if (_playing) MediaControl.pause else MediaControl.play,
          MediaControl.stop,
          MediaControl.skipToNext,
        ],
        systemActions: const {
          MediaAction.seek,
          MediaAction.seekForward,
          MediaAction.seekBackward,
        },
        androidCompactActionIndices: const [0, 1, 3],
        processingState: track == null
            ? AudioProcessingState.idle
            : (_buffering
                ? AudioProcessingState.buffering
                : AudioProcessingState.ready),
        playing: _playing,
        updatePosition: _position,
        bufferedPosition: _position,
        speed: 1.0,
        queueIndex: _index >= 0 ? _index : null,
      ));
    }

    final controls = _desktopControls;
    if (controls != null && _desktopControlsStarted) {
      controls.update(MediaControlSnapshot(
        playing: _playing,
        position: _position,
        duration: duration,
        volume: _volume,
        title: track?.displayTitle(),
        artist: track?.artist,
        album: track?.album,
        artUrl: track?.coverPath != null && track!.coverPath!.isNotEmpty
            ? config.coverUrl(track.coverPath)
            : null,
        trackId: track?.id,
        loopStatus: repeatOne ? 'Track' : (repeatAll ? 'Playlist' : 'None'),
        shuffle: _shuffleEnabled,
      ));
    }
  }

  /// Test seam: attaches a `MusicBoxAudioHandler` without platform channels.
  @visibleForTesting
  void attachHandlerForTesting(AudioHandler handler) {
    _handler = handler;
    _publishMediaState();
  }

  @override
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    _playRequestId++;
    _settingsPushTimer?.cancel();
    catppuccinFlavorNotifier.removeListener(_onThemeFlavorChanged);
    for (final sub in _subs) {
      unawaited(sub.cancel());
    }
    _subs.clear();
    unawaited(_eq.detachSession().catchError((_) {}));
    final controls = _desktopControls;
    if (controls != null) unawaited(controls.dispose().catchError((_) {}));
    unawaited(_backend.dispose().catchError((_) {}));
    super.dispose();
  }
}

/// `audio_service` bridge: explicit `play()` and `pause()` bindings (never
/// `togglePlayPause`, which paused playback when lockscreen Play was pressed).
class MusicBoxAudioHandler extends BaseAudioHandler
    with QueueHandler, SeekHandler {
  MusicBoxAudioHandler(this._controller);

  final PlayerController _controller;

  void setMediaItem(MediaItem? item) => mediaItem.add(item);
  void setQueueItems(List<MediaItem> items) => queue.add(items);
  void setPlayback(PlaybackState state) => playbackState.add(state);

  @override
  Future<void> play() => _controller.play();

  @override
  Future<void> pause() => _controller.pause();

  @override
  Future<void> stop() => _controller.stop();

  @override
  Future<void> skipToNext() => _controller.next();

  @override
  Future<void> skipToPrevious() => _controller.previous();

  @override
  Future<void> seek(Duration position) => _controller.seek(position);

  @override
  Future<void> playFromMediaId(String mediaId,
      [Map<String, dynamic>? extras]) async {
    final i = _controller.queue.indexWhere((t) => t.id == mediaId);
    if (i >= 0) await _controller.playAt(i);
  }

  @override
  Future<void> customAction(String name, [Map<String, dynamic>? extras]) async {
    switch (name) {
      case 'toggle_shuffle':
        await _controller.setShuffle(!_controller.shuffleEnabled);
      case 'cycle_repeat':
        await _controller.cycleRepeat();
    }
  }
}

class _LoadToken {
  _LoadToken(this.id);

  final int id;
  bool cancelled = false;
}
