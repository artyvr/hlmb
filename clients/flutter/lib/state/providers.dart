import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../config.dart';
import '../core/api_client.dart';
import '../core/eq_controller.dart';
import '../core/token_storage.dart';
import 'auth_controller.dart';
import 'library_controller.dart';
import 'player_controller.dart';

const String serverUrlPrefKey = 'musicbox.server_url';

/// Server base URL can be changed in the login screen (LAN/offline friendly)
/// or baked in at build time with `--dart-define=MUSICBOX_API_BASE=...`.
final serverUrlProvider =
    StateProvider<String>((ref) => AppConfig.defaults.apiBase);

final configProvider = Provider<AppConfig>((ref) {
  // Read once: switching servers mutates ApiClient.config.apiBase in place via
  // AuthController.switchServer() so long-lived controllers are never torn down.
  final base = ref.read(serverUrlProvider);
  return AppConfig(
    apiBase: base.isEmpty ? AppConfig.defaults.apiBase : base,
    deviceName: AppConfig.defaults.deviceName,
  );
});

Future<String> loadSavedServerUrl() async {
  final prefs = await SharedPreferences.getInstance();
  return prefs.getString(serverUrlPrefKey) ?? AppConfig.defaults.apiBase;
}

Future<void> saveServerUrl(String url) async {
  final prefs = await SharedPreferences.getInstance();
  await prefs.setString(serverUrlPrefKey, url);
}

final tokenStorageProvider = Provider<TokenStorage>((ref) => TokenStorage());

final apiProvider = Provider<ApiClient>((ref) {
  final api = ApiClient(
    config: ref.watch(configProvider),
    tokens: ref.watch(tokenStorageProvider),
  );
  ref.onDispose(api.dispose);
  return api;
});

final eqProvider = ChangeNotifierProvider<EqController>((ref) {
  final eq = EqController();
  ref.onDispose(eq.dispose);
  unawaited(eq.load());
  return eq;
});

final playerProvider = ChangeNotifierProvider<PlayerController>((ref) {
  final controller = PlayerController(
    ref.watch(apiProvider),
    // Read once: EQ notifications must not invalidate/dispose the playback controller.
    ref.read(eqProvider),
  );
  unawaited(controller.init());
  ref.onDispose(controller.dispose);
  return controller;
});

final libraryProvider = ChangeNotifierProvider<LibraryController>((ref) {
  final controller = LibraryController(
    ref.watch(apiProvider),
    // Read once: player state notifications must not dispose the library controller.
    ref.read(playerProvider),
  );
  ref.onDispose(controller.dispose);
  return controller;
});

final authProvider = ChangeNotifierProvider<AuthController>((ref) {
  final controller = AuthController(ref.watch(apiProvider));
  controller.onAuthenticated = (user) {
    // Hydrate user settings once per user without pushing local defaults.
    // AppShell is the single owner of library.refresh() + connectWs().
    unawaited(ref
        .read(playerProvider)
        .hydrateSettings(user.settings, userId: user.id));
  };
  ref.onDispose(controller.dispose);
  Future.microtask(controller.restore);
  return controller;
});
