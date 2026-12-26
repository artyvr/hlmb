import 'dart:async';

import 'package:dbus/dbus.dart';

import 'desktop_media_controls.dart';

/// Real Linux MPRIS (`org.mpris.MediaPlayer2`) service over the session D-Bus.
///
/// Exposes standard MPRIS interfaces (`org.mpris.MediaPlayer2`,
/// `org.mpris.MediaPlayer2.Player` plus automatic Properties/Introspectable
/// handling from `package:dbus`) so GNOME/KDE media applets, `playerctl`, and
/// desktop keyboard media keys can control playback and display metadata.
class LinuxMprisService implements DesktopMediaControls {
  LinuxMprisService({
    required this.callbacks,
    this.busName = 'org.mpris.MediaPlayer2.musicbox',
  });

  final MediaControlCallbacks callbacks;
  final String busName;

  DBusClient? _client;
  _MprisObject? _object;
  bool _started = false;
  bool _disposed = false;

  MediaControlSnapshot _snapshot = const MediaControlSnapshot(
    playing: false,
    position: Duration.zero,
  );

  @override
  Future<bool> start() async {
    if (_started) return true;
    if (_disposed) return false;
    final client = DBusClient.session();
    final object = _MprisObject(
      onSetVolume: (v) async {
        final cb = callbacks.onSetVolume;
        if (cb != null) await cb(v);
      },
      onSetShuffle: (s) async {
        final cb = callbacks.onSetShuffle;
        if (cb != null) await cb(s);
      },
      onSetLoopStatus: (s) async {
        final cb = callbacks.onSetLoopStatus;
        if (cb != null) await cb(s);
      },
      onCommand: (cmd, arg) async {
        switch (cmd) {
          case 'Play':
            await callbacks.onPlay();
          case 'Pause':
            await callbacks.onPause();
          case 'PlayPause':
            await callbacks.onPlayPause();
          case 'Stop':
            await callbacks.onStop();
          case 'Next':
            await callbacks.onNext();
          case 'Previous':
            await callbacks.onPrevious();
          case 'Seek':
            if (arg is Duration) await callbacks.onSeekRelative(arg);
          case 'SetPosition':
            if (arg is Duration) await callbacks.onSeekAbsolute(arg);
        }
      },
    );
    try {
      await client.registerObject(object).timeout(const Duration(seconds: 5));
      final reply =
          await client.requestName(busName).timeout(const Duration(seconds: 5));
      if (reply != DBusRequestNameReply.primaryOwner &&
          reply != DBusRequestNameReply.alreadyOwner) {
        await client.close();
        return false;
      }
      _client = client;
      _object = object;
      _started = true;
      _pushSnapshot(force: true);
      return true;
    } catch (_) {
      try {
        await client.close();
      } catch (_) {}
      return false;
    }
  }

  @override
  void update(MediaControlSnapshot snapshot) {
    _snapshot = snapshot;
    _pushSnapshot();
  }

  @override
  void notifySeek(Duration position) {
    final object = _object;
    if (object == null || !_started || _disposed) return;
    unawaited(
      object.emitSignal('org.mpris.MediaPlayer2.Player', 'Seeked', [
        DBusInt64(position.inMicroseconds),
      ]).catchError((_) {}),
    );
  }

  void _pushSnapshot({bool force = false}) {
    final object = _object;
    if (object == null || !_started || _disposed) return;
    final prev = object.snapshot;
    object.snapshot = _snapshot;
    final changed = <String, DBusValue>{};
    if (force || prev.playbackStatus != _snapshot.playbackStatus) {
      changed['PlaybackStatus'] = DBusString(_snapshot.playbackStatus);
    }
    if (force ||
        prev.title != _snapshot.title ||
        prev.artist != _snapshot.artist ||
        prev.album != _snapshot.album ||
        prev.artUrl != _snapshot.artUrl ||
        prev.trackId != _snapshot.trackId ||
        prev.duration != _snapshot.duration) {
      changed['Metadata'] = _metadataDict(_snapshot);
    }
    if (force || prev.volume != _snapshot.volume) {
      changed['Volume'] = DBusDouble(_snapshot.volume.clamp(0.0, 1.0));
    }
    if (force || prev.shuffle != _snapshot.shuffle) {
      changed['Shuffle'] = DBusBoolean(_snapshot.shuffle);
    }
    if (force || prev.loopStatus != _snapshot.loopStatus) {
      changed['LoopStatus'] = DBusString(_snapshot.loopStatus);
    }
    if (changed.isEmpty) return;
    unawaited(
      object
          .emitPropertiesChanged('org.mpris.MediaPlayer2.Player',
              changedProperties: changed)
          .catchError((_) {}),
    );
  }

  static DBusDict _metadataDict(MediaControlSnapshot s) {
    final map = <String, DBusValue>{
      'mpris:trackid': DBusObjectPath(_trackObjectPath(s.trackId)),
      'xesam:title': DBusString(s.title ?? ''),
    };
    if (s.artist != null && s.artist!.isNotEmpty) {
      map['xesam:artist'] =
          DBusArray(DBusSignature('s'), [DBusString(s.artist!)]);
    }
    if (s.album != null && s.album!.isNotEmpty) {
      map['xesam:album'] = DBusString(s.album!);
    }
    if (s.duration != null && s.duration! > Duration.zero) {
      map['mpris:length'] = DBusInt64(s.duration!.inMicroseconds);
    }
    if (s.artUrl != null && s.artUrl!.isNotEmpty) {
      map['mpris:artUrl'] = DBusString(s.artUrl!);
    }
    return DBusDict.stringVariant(map);
  }

  static String _trackObjectPath(String? id) {
    final safe = (id ?? 'none').replaceAll(RegExp(r'[^A-Za-z0-9_]'), '_');
    return '/org/mpris/MediaPlayer2/Track/$safe';
  }

  @override
  Future<void> dispose() async {
    if (_disposed) return;
    _disposed = true;
    final client = _client;
    final object = _object;
    _client = null;
    _object = null;
    _started = false;
    if (client != null && object != null) {
      try {
        await client.unregisterObject(object);
      } catch (_) {}
      try {
        await client.close();
      } catch (_) {}
    }
  }
}

class _MprisObject extends DBusObject {
  _MprisObject({
    required this.onCommand,
    required this.onSetVolume,
    required this.onSetShuffle,
    required this.onSetLoopStatus,
  }) : super(const DBusObjectPath.unchecked('/org/mpris/MediaPlayer2'));

  static const _rootInterface = 'org.mpris.MediaPlayer2';
  static const _playerInterface = 'org.mpris.MediaPlayer2.Player';

  final Future<void> Function(String command, Object? arg) onCommand;
  final Future<void> Function(double volume) onSetVolume;
  final Future<void> Function(bool shuffle) onSetShuffle;
  final Future<void> Function(String loopStatus) onSetLoopStatus;

  MediaControlSnapshot snapshot = const MediaControlSnapshot(
    playing: false,
    position: Duration.zero,
  );

  DBusValue _rootProperty(String name) {
    switch (name) {
      case 'CanQuit':
        return const DBusBoolean(false);
      case 'CanRaise':
        return const DBusBoolean(false);
      case 'HasTrackList':
        return const DBusBoolean(false);
      case 'Fullscreen':
        return const DBusBoolean(false);
      case 'CanSetFullscreen':
        return const DBusBoolean(false);
      case 'Identity':
        return const DBusString('MusicBox');
      case 'DesktopEntry':
        return const DBusString('com.musicbox.musicbox');
      case 'SupportedUriSchemes':
        return DBusArray.string(const ['http', 'https']);
      case 'SupportedMimeTypes':
        return DBusArray.string(const [
          'audio/mpeg',
          'audio/mp4',
          'audio/aac',
          'audio/ogg',
          'audio/flac',
          'audio/wav'
        ]);
      default:
        throw StateError('Unknown MPRIS root property: $name');
    }
  }

  DBusValue _playerProperty(String name) {
    switch (name) {
      case 'PlaybackStatus':
        return DBusString(snapshot.playbackStatus);
      case 'LoopStatus':
        return DBusString(snapshot.loopStatus);
      case 'Rate':
        return const DBusDouble(1.0);
      case 'Shuffle':
        return DBusBoolean(snapshot.shuffle);
      case 'Volume':
        return DBusDouble(snapshot.volume.clamp(0.0, 1.0));
      case 'Metadata':
        return LinuxMprisService._metadataDict(snapshot);
      case 'Position':
        return DBusInt64(snapshot.position.inMicroseconds);
      case 'MinimumRate':
        return const DBusDouble(1.0);
      case 'MaximumRate':
        return const DBusDouble(1.0);
      case 'CanGoNext':
        return const DBusBoolean(true);
      case 'CanGoPrevious':
        return const DBusBoolean(true);
      case 'CanPlay':
        return const DBusBoolean(true);
      case 'CanPause':
        return const DBusBoolean(true);
      case 'CanSeek':
        return const DBusBoolean(true);
      case 'CanControl':
        return const DBusBoolean(true);
      case 'CanSetVolume':
        return const DBusBoolean(true);
      default:
        throw StateError('Unknown MPRIS player property: $name');
    }
  }

  @override
  Future<DBusMethodResponse> getProperty(String interface, String name) async {
    try {
      if (interface == _rootInterface) {
        return DBusGetPropertyResponse(_rootProperty(name));
      }
      if (interface == _playerInterface) {
        return DBusGetPropertyResponse(_playerProperty(name));
      }
    } on StateError {
      return DBusMethodErrorResponse.unknownProperty();
    }
    return DBusMethodErrorResponse.unknownInterface();
  }

  @override
  Future<DBusMethodResponse> getAllProperties(String interface) async {
    if (interface == _rootInterface) {
      return DBusGetAllPropertiesResponse({
        for (final name in const [
          'CanQuit',
          'CanRaise',
          'HasTrackList',
          'Fullscreen',
          'CanSetFullscreen',
          'Identity',
          'DesktopEntry',
          'SupportedUriSchemes',
          'SupportedMimeTypes',
        ])
          name: _rootProperty(name),
      });
    }
    if (interface == _playerInterface) {
      return DBusGetAllPropertiesResponse({
        for (final name in const [
          'PlaybackStatus',
          'LoopStatus',
          'Rate',
          'Shuffle',
          'Volume',
          'Metadata',
          'Position',
          'MinimumRate',
          'MaximumRate',
          'CanGoNext',
          'CanGoPrevious',
          'CanPlay',
          'CanPause',
          'CanSeek',
          'CanControl',
          'CanSetVolume',
        ])
          name: _playerProperty(name),
      });
    }
    return DBusGetAllPropertiesResponse({});
  }

  @override
  Future<DBusMethodResponse> setProperty(
      String interface, String name, DBusValue value) async {
    if (interface == _playerInterface) {
      if (name == 'Volume' && value is DBusDouble) {
        await onSetVolume(value.value);
        return DBusMethodSuccessResponse();
      }
      if (name == 'Shuffle' && value is DBusBoolean) {
        await onSetShuffle(value.value);
        return DBusMethodSuccessResponse();
      }
      if (name == 'LoopStatus' && value is DBusString) {
        await onSetLoopStatus(value.value);
        return DBusMethodSuccessResponse();
      }
      if (name == 'Rate' && value is DBusDouble) {
        // Rate changes are not supported; keep 1.0 and report unchanged.
        return DBusMethodSuccessResponse();
      }
    }
    return DBusMethodErrorResponse.unknownProperty();
  }

  @override
  Future<DBusMethodResponse> handleMethodCall(DBusMethodCall methodCall) async {
    if (methodCall.interface == _rootInterface) {
      if (methodCall.name == 'Raise' || methodCall.name == 'Quit') {
        return DBusMethodSuccessResponse();
      }
      return DBusMethodErrorResponse.unknownMethod();
    }
    if (methodCall.interface == _playerInterface) {
      switch (methodCall.name) {
        case 'Play':
        case 'Pause':
        case 'PlayPause':
        case 'Stop':
        case 'Next':
        case 'Previous':
          await onCommand(methodCall.name, null);
          return DBusMethodSuccessResponse();
        case 'Seek':
          if (methodCall.values.length == 1 &&
              methodCall.values[0] is DBusInt64) {
            final us = (methodCall.values[0] as DBusInt64).value;
            await onCommand('Seek', Duration(microseconds: us));
            return DBusMethodSuccessResponse();
          }
          return DBusMethodErrorResponse.invalidArgs();
        case 'SetPosition':
          if (methodCall.values.length == 2 &&
              methodCall.values[1] is DBusInt64) {
            final us = (methodCall.values[1] as DBusInt64).value;
            await onCommand('SetPosition', Duration(microseconds: us));
            return DBusMethodSuccessResponse();
          }
          return DBusMethodErrorResponse.invalidArgs();
      }
      return DBusMethodErrorResponse.unknownMethod();
    }
    return DBusMethodErrorResponse.unknownInterface();
  }

  @override
  List<DBusIntrospectInterface> introspect() {
    const read = DBusPropertyAccess.read;
    const rw = DBusPropertyAccess.readwrite;
    DBusIntrospectArgument inArg(DBusSignature s, [String? name]) =>
        DBusIntrospectArgument(s, DBusArgumentDirection.in_, name: name);
    return [
      DBusIntrospectInterface(
        _rootInterface,
        methods: [
          DBusIntrospectMethod('Raise'),
          DBusIntrospectMethod('Quit'),
        ],
        properties: [
          DBusIntrospectProperty('CanQuit', DBusSignature('b'), access: read),
          DBusIntrospectProperty('CanRaise', DBusSignature('b'), access: read),
          DBusIntrospectProperty('HasTrackList', DBusSignature('b'),
              access: read),
          DBusIntrospectProperty('Identity', DBusSignature('s'), access: read),
          DBusIntrospectProperty('DesktopEntry', DBusSignature('s'),
              access: read),
          DBusIntrospectProperty('SupportedUriSchemes', DBusSignature('as'),
              access: read),
          DBusIntrospectProperty('SupportedMimeTypes', DBusSignature('as'),
              access: read),
        ],
      ),
      DBusIntrospectInterface(
        _playerInterface,
        methods: [
          DBusIntrospectMethod('Next'),
          DBusIntrospectMethod('Previous'),
          DBusIntrospectMethod('Pause'),
          DBusIntrospectMethod('Play'),
          DBusIntrospectMethod('PlayPause'),
          DBusIntrospectMethod('Stop'),
          DBusIntrospectMethod('Seek',
              args: [inArg(DBusSignature('x'), 'Offset')]),
          DBusIntrospectMethod('SetPosition', args: [
            inArg(DBusSignature('o'), 'TrackId'),
            inArg(DBusSignature('x'), 'Position'),
          ]),
        ],
        signals: [
          DBusIntrospectSignal('Seeked', args: [
            DBusIntrospectArgument(
                DBusSignature('x'), DBusArgumentDirection.out,
                name: 'Position'),
          ]),
        ],
        properties: [
          DBusIntrospectProperty('PlaybackStatus', DBusSignature('s'),
              access: read),
          DBusIntrospectProperty('LoopStatus', DBusSignature('s'), access: rw),
          DBusIntrospectProperty('Rate', DBusSignature('d'), access: rw),
          DBusIntrospectProperty('Shuffle', DBusSignature('b'), access: rw),
          DBusIntrospectProperty('Volume', DBusSignature('d'), access: rw),
          DBusIntrospectProperty('Metadata', DBusSignature('a{sv}'),
              access: read),
          DBusIntrospectProperty('Position', DBusSignature('x'), access: read),
          DBusIntrospectProperty('MinimumRate', DBusSignature('d'),
              access: read),
          DBusIntrospectProperty('MaximumRate', DBusSignature('d'),
              access: read),
          DBusIntrospectProperty('CanGoNext', DBusSignature('b'), access: read),
          DBusIntrospectProperty('CanGoPrevious', DBusSignature('b'),
              access: read),
          DBusIntrospectProperty('CanPlay', DBusSignature('b'), access: read),
          DBusIntrospectProperty('CanPause', DBusSignature('b'), access: read),
          DBusIntrospectProperty('CanSeek', DBusSignature('b'), access: read),
          DBusIntrospectProperty('CanControl', DBusSignature('b'),
              access: read),
        ],
      ),
    ];
  }
}
