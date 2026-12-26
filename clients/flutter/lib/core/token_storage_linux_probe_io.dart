import 'dart:io';

import 'package:dbus/dbus.dart';

/// Non-interactive Secret Service availability check over session D-Bus:
/// 1. `DBUS_SESSION_BUS_ADDRESS` is set (else returns immediately without I/O).
/// 2. `org.freedesktop.secrets` has a bus name owner.
/// 3. `ReadAlias('default')` returns a valid collection object path.
/// 4. `org.freedesktop.Secret.Collection` `Locked` property is `false`.
/// Never requests Unlock (so no GUI prompt is ever triggered by the probe).
Future<bool> probeLinuxKeyring() async {
  final busAddr = Platform.environment['DBUS_SESSION_BUS_ADDRESS'];
  if (busAddr == null || busAddr.trim().isEmpty) return false;

  final client = DBusClient.session();
  try {
    final ownerRes = await client.callMethod(
      destination: 'org.freedesktop.DBus',
      path: DBusObjectPath('/org/freedesktop/DBus'),
      interface: 'org.freedesktop.DBus',
      name: 'NameHasOwner',
      values: const [DBusString('org.freedesktop.secrets')],
      replySignature: DBusSignature('b'),
    );
    if (ownerRes is DBusMethodErrorResponse ||
        ownerRes.returnValues.isEmpty ||
        !ownerRes.returnValues[0].asBoolean()) {
      return false;
    }

    final aliasRes = await client.callMethod(
      destination: 'org.freedesktop.secrets',
      path: DBusObjectPath('/org/freedesktop/secrets'),
      interface: 'org.freedesktop.Secret.Service',
      name: 'ReadAlias',
      values: const [DBusString('default')],
      replySignature: DBusSignature('o'),
    );
    if (aliasRes is DBusMethodErrorResponse || aliasRes.returnValues.isEmpty) {
      return false;
    }
    final pathVal = aliasRes.returnValues[0];
    final pathStr =
        pathVal is DBusObjectPath ? pathVal.value : pathVal.toString();
    if (pathStr.isEmpty || pathStr == '/') return false;

    final lockedRes = await client.callMethod(
      destination: 'org.freedesktop.secrets',
      path: DBusObjectPath(pathStr),
      interface: 'org.freedesktop.DBus.Properties',
      name: 'Get',
      values: const [
        DBusString('org.freedesktop.Secret.Collection'),
        DBusString('Locked'),
      ],
      replySignature: DBusSignature('v'),
    );
    if (lockedRes is DBusMethodErrorResponse ||
        lockedRes.returnValues.isEmpty) {
      return false;
    }
    final first = lockedRes.returnValues[0];
    final inner = first is DBusVariant ? first.value : first;
    return inner.asBoolean() == false;
  } finally {
    try {
      await client.close();
    } catch (_) {
      // Ignore close errors on probe cleanup.
    }
  }
}
