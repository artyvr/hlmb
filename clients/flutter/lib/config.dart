/// Runtime configuration supplied at build time with `--dart-define`.
///
/// Example:
///   flutter run --dart-define=MUSICBOX_API_BASE=http://192.168.1.10:8080
class AppConfig {
  AppConfig({required this.apiBase, required this.deviceName});

  /// Base URL of the MusicBox backend, without a trailing slash or `/api/v1`.
  String apiBase;
  final String deviceName;

  static final AppConfig defaults = AppConfig(
    apiBase: const String.fromEnvironment(
      'MUSICBOX_API_BASE',
      defaultValue: 'http://127.0.0.1:8080',
    ),
    deviceName: const String.fromEnvironment(
      'MUSICBOX_DEVICE_NAME',
      defaultValue: 'Flutter',
    ),
  );

  String get apiV1 => '${apiBase.replaceFirst(RegExp(r'/+$'), '')}/api/v1';
  String get wsUrl => '${apiV1.replaceFirst(RegExp(r'^http'), 'ws')}/ws';
  String coverUrl(String? coverPath) {
    if (coverPath == null || coverPath.isEmpty) return '';
    final name = coverPath.split('/').last;
    if (name.isEmpty) return '';
    return '$apiV1/covers/${Uri.encodeComponent(name)}';
  }
}
