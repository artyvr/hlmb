import 'dart:io';

String? readEnv(String key) => Platform.environment[key];

void clearHttpOverrides() {
  HttpOverrides.global = null;
}
