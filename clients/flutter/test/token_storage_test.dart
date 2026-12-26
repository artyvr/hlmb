import 'package:flutter/services.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:musicbox/core/token_storage.dart';

class _SpySecureStorage extends FlutterSecureStorage {
  int readCalls = 0;
  int writeCalls = 0;
  int deleteAllCalls = 0;
  bool throwOnRead = false;
  final Map<String, String> store = {};

  @override
  Future<String?> read({
    required String key,
    IOSOptions? iOptions,
    AndroidOptions? aOptions,
    LinuxOptions? lOptions,
    WebOptions? webOptions,
    MacOsOptions? mOptions,
    WindowsOptions? wOptions,
  }) async {
    readCalls++;
    if (throwOnRead) {
      throw PlatformException(
          code: 'Libsecret error', message: 'keyring failed');
    }
    return store[key];
  }

  @override
  Future<void> write({
    required String key,
    required String? value,
    IOSOptions? iOptions,
    AndroidOptions? aOptions,
    LinuxOptions? lOptions,
    WebOptions? webOptions,
    MacOsOptions? mOptions,
    WindowsOptions? wOptions,
  }) async {
    writeCalls++;
    if (value != null) store[key] = value;
  }

  @override
  Future<void> deleteAll({
    IOSOptions? iOptions,
    AndroidOptions? aOptions,
    LinuxOptions? lOptions,
    WebOptions? webOptions,
    MacOsOptions? mOptions,
    WindowsOptions? wOptions,
  }) async {
    deleteAllCalls++;
    store.clear();
  }
}

void main() {
  test(
      'Linux with unavailable keyring probe NEVER calls native plugin and uses memory',
      () async {
    final spy = _SpySecureStorage();
    final tokens = TokenStorage(
      secure: spy,
      isLinuxForTesting: true,
      keyringProbe: () async => false,
    );

    await tokens.writePair('acc-1', 'ref-1');
    expect(await tokens.readAccess(), 'acc-1');
    expect(await tokens.readRefresh(), 'ref-1');
    await tokens.clear();
    expect(await tokens.readAccess(), isNull);

    expect(spy.readCalls, 0);
    expect(spy.writeCalls, 0);
    expect(spy.deleteAllCalls, 0);
  });

  test('Linux with hanging/unreachable keyring probe times out and uses memory',
      () async {
    final spy = _SpySecureStorage();
    final tokens = TokenStorage(
      secure: spy,
      isLinuxForTesting: true,
      keyringProbe: () async {
        await Future<void>.delayed(const Duration(seconds: 10));
        return true;
      },
      keyringProbeTimeout: const Duration(milliseconds: 60),
    );

    final sw = Stopwatch()..start();
    await tokens.writeAccess('acc-fast');
    final readBack = await tokens.readAccess();
    expect(readBack, 'acc-fast');
    expect(sw.elapsedMilliseconds, lessThan(1500));
    expect(spy.writeCalls, 0);
    expect(spy.readCalls, 0);
  });

  test('Linux with unlocked Secret Service uses secure storage when healthy',
      () async {
    final spy = _SpySecureStorage();
    spy.store['musicbox.access_token'] = 'existing-access';
    final tokens = TokenStorage(
      secure: spy,
      isLinuxForTesting: true,
      keyringProbe: () async => true,
    );

    expect(await tokens.readAccess(), 'existing-access');
    await tokens.writeRefresh('new-refresh');
    expect(spy.store['musicbox.refresh_token'], 'new-refresh');
    expect(spy.readCalls, 1);
    expect(spy.writeCalls, 1);
  });

  test(
      'Linux plugin error disables native keyring for rest of session (no repeated native calls)',
      () async {
    final spy = _SpySecureStorage()..throwOnRead = true;
    final tokens = TokenStorage(
      secure: spy,
      isLinuxForTesting: true,
      keyringProbe: () async => true,
    );

    await tokens.writeAccess('local-acc'); // goes to both memory and plugin
    final r1 = await tokens.readAccess(); // plugin throws -> memory
    expect(r1, 'local-acc');
    final r2 =
        await tokens.readAccess(); // must stay in memory, no new plugin call
    expect(r2, 'local-acc');
    await tokens.writeRefresh('local-ref');
    await tokens.clear();

    expect(spy.readCalls, 1,
        reason: 'Failed keyring plugin must not be retried after error');
    expect(spy.deleteAllCalls, 0,
        reason: 'deleteAll must also skip broken keyring');
    expect(await tokens.readAccess(), isNull);
  });

  test(
      'Non-Linux platforms skip Linux D-Bus probe and use secure storage directly',
      () async {
    final spy = _SpySecureStorage();
    var probeCalls = 0;
    final tokens = TokenStorage(
      secure: spy,
      isLinuxForTesting: false,
      keyringProbe: () async {
        probeCalls++;
        return false;
      },
    );

    await tokens.writePair('a', 'b');
    expect(await tokens.readAccess(), 'a');
    expect(probeCalls, 0);
    expect(spy.writeCalls, 2);
  });
}
