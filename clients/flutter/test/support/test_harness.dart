import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// 1x1 transparent PNG served for network images in widget tests.
final List<int> kOnePxPng = base64Decode(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==',
);

HttpServer? _imageServer;
bool _imageServerStarted = false;

/// Installs mock platform channels for `flutter_secure_storage`, `path_provider`
/// and `shared_preferences`, and routes all HTTP image requests through a local
/// loopback server returning a 1x1 PNG so headless widget tests never touch the
/// external network or fail `Image.network`.
Future<void> installPlatformMocks({bool sharedPreferencesReset = true}) async {
  TestWidgetsFlutterBinding.ensureInitialized();
  if (sharedPreferencesReset) {
    SharedPreferences.setMockInitialValues(<String, Object>{});
  }
  final messenger =
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;

  final secureStore = <String, String>{};
  messenger.setMockMethodCallHandler(
    const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
    (call) async {
      final args = call.arguments is Map
          ? Map<String, dynamic>.from(call.arguments as Map)
          : <String, dynamic>{};
      switch (call.method) {
        case 'read':
          return secureStore[args['key'] as String?];
        case 'write':
          final key = args['key'] as String?;
          if (key != null) secureStore[key] = args['value'] as String? ?? '';
          return null;
        case 'delete':
          final key = args['key'] as String?;
          if (key != null) secureStore.remove(key);
          return null;
        case 'deleteAll':
          secureStore.clear();
          return null;
        case 'containsKey':
          return secureStore.containsKey(args['key'] as String?);
        case 'readAll':
          return Map<String, String>.from(secureStore);
        default:
          return null;
      }
    },
  );

  final tempDir = Directory.systemTemp.createTempSync('musicbox_flutter_test');
  messenger.setMockMethodCallHandler(
    const MethodChannel('plugins.flutter.io/path_provider'),
    (call) async => tempDir.path,
  );

  if (!_imageServerStarted) {
    _imageServer ??= await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final server = _imageServer!;
    server.listen((req) async {
      try {
        if (req.uri.path.startsWith('/json')) {
          req.response.headers.contentType = ContentType.json;
          req.response.write('{}');
        } else {
          req.response.headers.contentType = ContentType('image', 'png');
          req.response.add(kOnePxPng);
        }
        await req.response.close();
      } catch (_) {}
    });
    _imageServerStarted = true;
  }
  // Fresh secureStore closure above is isolated per test invocation; image proxy is shared.
  HttpOverrides.global = LoopbackProxyHttpOverrides(_imageServer!.port);
}

class LoopbackProxyHttpOverrides extends HttpOverrides {
  LoopbackProxyHttpOverrides(this.proxyPort);

  final int proxyPort;

  @override
  HttpClient createHttpClient(SecurityContext? context) {
    final client = super.createHttpClient(context);
    client.findProxy = (uri) => 'PROXY 127.0.0.1:$proxyPort';
    return client;
  }
}

/// Returns stored secure-storage map reset for a fresh test.
void resetSharedPreferencesMocks([Map<String, Object> values = const {}]) {
  SharedPreferences.setMockInitialValues(values);
}
