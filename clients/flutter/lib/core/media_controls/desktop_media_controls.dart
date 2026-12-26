/// Snapshot of playback state pushed to OS/desktop media controls.
class MediaControlSnapshot {
  const MediaControlSnapshot({
    required this.playing,
    required this.position,
    this.duration,
    this.volume = 1.0,
    this.title,
    this.artist,
    this.album,
    this.artUrl,
    this.trackId,
    this.loopStatus = 'None',
    this.shuffle = false,
  });

  final bool playing;
  final Duration position;
  final Duration? duration;
  final double volume;
  final String? title;
  final String? artist;
  final String? album;
  final String? artUrl;
  final String? trackId;
  final String loopStatus;
  final bool shuffle;

  String get playbackStatus =>
      title == null ? 'Stopped' : (playing ? 'Playing' : 'Paused');
}

/// OS-level desktop media controls abstraction (MPRIS on Linux).
abstract interface class DesktopMediaControls {
  /// Starts the integration and returns whether it is active.
  Future<bool> start();

  void update(MediaControlSnapshot snapshot);

  /// Emits a position jump notification (MPRIS `Seeked` signal).
  void notifySeek(Duration position);

  Future<void> dispose();
}

/// Callbacks invoked by OS media controls (keyboard media keys / desktop applet).
class MediaControlCallbacks {
  const MediaControlCallbacks({
    required this.onPlay,
    required this.onPause,
    required this.onPlayPause,
    required this.onStop,
    required this.onNext,
    required this.onPrevious,
    required this.onSeekAbsolute,
    required this.onSeekRelative,
    this.onSetVolume,
    this.onSetShuffle,
    this.onSetLoopStatus,
  });

  final Future<void> Function() onPlay;
  final Future<void> Function() onPause;
  final Future<void> Function() onPlayPause;
  final Future<void> Function() onStop;
  final Future<void> Function() onNext;
  final Future<void> Function() onPrevious;
  final Future<void> Function(Duration position) onSeekAbsolute;
  final Future<void> Function(Duration offset) onSeekRelative;
  final Future<void> Function(double volume)? onSetVolume;
  final Future<void> Function(bool enabled)? onSetShuffle;
  final Future<void> Function(String loopStatus)? onSetLoopStatus;
}
