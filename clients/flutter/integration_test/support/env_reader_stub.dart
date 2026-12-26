/// Web fallback: `Platform.environment` and `HttpOverrides` do not exist on web.
String? readEnv(String key) => null;

void clearHttpOverrides() {}
