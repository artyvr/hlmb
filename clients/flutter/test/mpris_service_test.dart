import 'dart:io';

import 'package:dbus/dbus.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:musicbox/core/media_controls/desktop_media_controls.dart';
import 'package:musicbox/core/media_controls/mpris_service.dart';

/// Live MPRIS verification on the host's real D-Bus session bus (when present).
/// Uses a unique bus name per run so it never conflicts with an installed/running
/// MusicBox app and cleans up on teardown.
void main() {
  test(
      'MPRIS service exposes real org.mpris.MediaPlayer2 interfaces over session D-Bus and handles controls',
      () async {
    final busEnv = Platform.environment['DBUS_SESSION_BUS_ADDRESS'];
    final uid = (await Process.run('id', ['-u'])).stdout.toString().trim();
    final fallbackBus = File('/run/user/$uid/bus').existsSync();
    if ((busEnv == null || busEnv.isEmpty) && !fallbackBus) {
      markTestSkipped('No session D-Bus available on this host');
      return;
    }

    var played = 0;
    var paused = 0;
    var nexts = 0;
    Duration? seekedBy;

    final service = LinuxMprisService(
      busName: 'org.mpris.MediaPlayer2.musicbox_test_$pid',
      callbacks: MediaControlCallbacks(
        onPlay: () async => played++,
        onPause: () async => paused++,
        onPlayPause: () async {},
        onStop: () async {},
        onNext: () async => nexts++,
        onPrevious: () async {},
        onSeekAbsolute: (pos) async => seekedBy = pos,
        onSeekRelative: (off) async =>
            seekedBy = (seekedBy ?? Duration.zero) + off,
        onSetVolume: (v) async {},
        onSetShuffle: (s) async {},
        onSetLoopStatus: (s) async {},
      ),
    );
    addTearDown(service.dispose);

    final started = await service.start();
    expect(started, isTrue, reason: 'MPRIS bus name acquired on session bus');

    // Connect as an independent D-Bus client (like GNOME Shell / playerctl).
    final remote = DBusClient.session();
    addTearDown(remote.close);

    Future<DBusMethodSuccessResponse> call(String iface, String name,
        [List<DBusValue> values = const []]) {
      return remote.callMethod(
        destination: service.busName,
        path: DBusObjectPath('/org/mpris/MediaPlayer2'),
        interface: iface,
        name: name,
        values: values,
      );
    }

    const propsIface = 'org.freedesktop.DBus.Properties';
    const playerIface = 'org.mpris.MediaPlayer2.Player';

    var all =
        (await call(propsIface, 'GetAll', [const DBusString(playerIface)]))
            .returnValues[0]
            .asStringVariantDict();
    expect(all['PlaybackStatus']?.toNative(), 'Stopped');

    service.update(const MediaControlSnapshot(
      playing: true,
      position: Duration(seconds: 12),
      duration: Duration(seconds: 75),
      title: 'First Song',
      artist: 'ArtistA',
      album: 'AlbumA',
      trackId: 'track-1',
    ));
    await Future<void>.delayed(const Duration(milliseconds: 50));

    all = (await call(propsIface, 'GetAll', [const DBusString(playerIface)]))
        .returnValues[0]
        .asStringVariantDict();
    expect(all['PlaybackStatus']?.toNative(), 'Playing');
    final metaMap = Map<String, dynamic>.from(
        (all['Metadata'] as DBusDict).toNative() as Map);
    expect(metaMap['xesam:title'], 'First Song');
    expect(metaMap['mpris:length'], 75000000);

    // Method calls from desktop media controls.
    await call(playerIface, 'Play');
    await call(
        playerIface, 'Play'); // explicit handler is idempotent via controller
    await call(playerIface, 'Pause');
    await call(playerIface, 'Next');
    await call(
        playerIface, 'Seek', [const DBusInt64(5000000)]); // +5s in microseconds
    await call(playerIface, 'SetPosition', [
      DBusObjectPath('/org/mpris/MediaPlayer2/Track/track_1'),
      const DBusInt64(30000000),
    ]);
    await call(propsIface, 'Set', [
      const DBusString(playerIface),
      const DBusString('Shuffle'),
      DBusVariant(const DBusBoolean(true)),
    ]);

    expect(played, 2);
    expect(paused, 1);
    expect(nexts, 1);
    expect(seekedBy, const Duration(seconds: 30));

    // Introspection XML includes Player interface methods.
    final introspectXml =
        (await call('org.freedesktop.DBus.Introspectable', 'Introspect'))
            .returnValues[0]
            .asString();
    expect(introspectXml, contains('org.mpris.MediaPlayer2.Player'));
    expect(introspectXml, contains('PlaybackStatus'));

    // Dispose releases bus name and unregisters object cleanly.
    await service.dispose();
    final nameHasOwner = await remote.callMethod(
      destination: 'org.freedesktop.DBus',
      path: DBusObjectPath('/org/freedesktop/DBus'),
      interface: 'org.freedesktop.DBus',
      name: 'NameHasOwner',
      values: [DBusString(service.busName)],
      replySignature: DBusSignature('b'),
    );
    expect(nameHasOwner.returnValues[0].asBoolean(), isFalse);
  }, timeout: const Timeout(Duration(seconds: 25)));
}
