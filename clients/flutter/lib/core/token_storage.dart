import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import 'token_storage_linux_probe.dart'
    if (dart.library.io) 'token_storage_linux_probe_io.dart' as linux_probe;

/// Secure token persistence with an in-memory fallback for platforms/CI
/// environments where a system keyring is unavailable.
///
/// Linux safety note: `flutter_secure_storage_linux` (`libsecret`) throws C++
/// `const char*` inside `SecretStorage::warmupKeyring()` when no Secret Service
/// keyring is running or the default keyring is locked. That native exception
/// unwinds through Flutter's GTK method-channel frames and aborts the whole
/// process (`std::terminate`) BEFORE Dart `try/catch` can run. Therefore on
/// Linux we first perform a pure-Dart, non-interactive D-Bus check that a
/// Secret Service owner exists and the `default` collection is already unlocked
/// (bounded timeout; never triggers an unlock prompt) before touching the native
/// plugin. If unavailable, or after any plugin error, we stay in memory only for
/// the remainder of this app run — never written to plaintext files.
///
/// `encryptedSharedPreferences` on Android requires API 23+ (minSdk is 24).
class TokenStorage {
  TokenStorage({
    FlutterSecureStorage? secure,
    bool memoryOnly = false,
    @visibleForTesting bool? isLinuxForTesting,
    @visibleForTesting Future<bool> Function()? keyringProbe,
    @visibleForTesting
    Duration keyringProbeTimeout = const Duration(milliseconds: 1500),
  })  : _secure = secure ??
            const FlutterSecureStorage(
              aOptions: AndroidOptions(encryptedSharedPreferences: true),
              iOptions: IOSOptions(
                  accessibility:
                      KeychainAccessibility.first_unlock_this_device),
            ),
        _memoryOnly = memoryOnly,
        _isLinuxOverride = isLinuxForTesting,
        _injectedProbe = keyringProbe,
        _probeTimeout = keyringProbeTimeout;

  static const _accessKey = 'musicbox.access_token';
  static const _refreshKey = 'musicbox.refresh_token';

  final FlutterSecureStorage _secure;
  final bool _memoryOnly;
  final bool? _isLinuxOverride;
  final Future<bool> Function()? _injectedProbe;
  final Duration _probeTimeout;
  final Map<String, String> _memory = {};

  bool _linuxProbeDone = false;
  bool _linuxKeyringSafe = false;
  Future<void>? _linuxProbeInFlight;
  bool _keyringBroken = false;

  bool get _isLinuxTarget =>
      !kIsWeb &&
      (_isLinuxOverride ?? (defaultTargetPlatform == TargetPlatform.linux));

  Future<String?> readAccess() => _read(_accessKey);
  Future<String?> readRefresh() => _read(_refreshKey);
  Future<void> writeAccess(String value) => _write(_accessKey, value);
  Future<void> writeRefresh(String value) => _write(_refreshKey, value);

  Future<void> writePair(String access, String refresh) async {
    await writeAccess(access);
    await writeRefresh(refresh);
  }

  Future<void> clear() async {
    _memory.clear();
    if (!await _canUsePluginKeyring()) return;
    try {
      await _secure.deleteAll();
    } catch (_) {
      _onPluginError();
    }
  }

  Future<String?> _read(String key) async {
    if (await _canUsePluginKeyring()) {
      try {
        final value = await _secure.read(key: key);
        if (value != null) return value;
      } catch (_) {
        _onPluginError();
      }
    }
    return _memory[key];
  }

  Future<void> _write(String key, String value) async {
    _memory[key] = value;
    if (!await _canUsePluginKeyring()) return;
    try {
      await _secure.write(key: key, value: value);
    } catch (_) {
      _onPluginError();
    }
  }

  void _onPluginError() {
    // Once the keyring plugin fails (locked/unlocked race or service vanished),
    // do not invoke native secret calls again this run — memory fallback is safe.
    _keyringBroken = true;
    _linuxKeyringSafe = false;
  }

  Future<bool> _canUsePluginKeyring() async {
    if (_memoryOnly || _keyringBroken) return false;
    if (!_isLinuxTarget) return true;
    if (!_linuxProbeDone) {
      _linuxProbeInFlight ??= _probeLinuxKeyringSafely();
      await _linuxProbeInFlight;
    }
    return _linuxKeyringSafe && !_keyringBroken;
  }

  Future<void> _probeLinuxKeyringSafely() async {
    try {
      final probe = _injectedProbe ?? linux_probe.probeLinuxKeyring;
      final ok = await probe().timeout(_probeTimeout);
      _linuxKeyringSafe = ok;
    } catch (_) {
      _linuxKeyringSafe = false;
    } finally {
      _linuxProbeDone = true;
    }
  }
}
