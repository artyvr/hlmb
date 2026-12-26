/// Non-IO fallback (e.g. web): Secret Service D-Bus probing is unavailable.
Future<bool> probeLinuxKeyring() async => false;
