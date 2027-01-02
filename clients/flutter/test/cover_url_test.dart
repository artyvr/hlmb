import 'package:flutter_test/flutter_test.dart';
import 'package:musicbox/config.dart';

void main() {
  test('coverUrl requests cached thumbnail sizes and sanitizes paths', () {
    final cfg = AppConfig(apiBase: 'http://127.0.0.1:8090/', deviceName: 'test');
    const name = 'abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789.jpg';
    expect(cfg.coverUrl('/cache/covers/$name'), 'http://127.0.0.1:8090/api/v1/covers/$name');
    expect(cfg.coverUrl(name, size: 's'), 'http://127.0.0.1:8090/api/v1/covers/$name?size=s');
    expect(cfg.coverUrl(name, size: 'm'), 'http://127.0.0.1:8090/api/v1/covers/$name?size=m');
    expect(cfg.coverUrl(name, size: 'l'), 'http://127.0.0.1:8090/api/v1/covers/$name?size=l');
    expect(cfg.coverUrl(name, size: 'invalid'), 'http://127.0.0.1:8090/api/v1/covers/$name');
    expect(cfg.coverUrl(null), '');
    expect(cfg.coverUrl(''), '');
  });

  test('coverSizeFor picks the smallest bucket covering displayed pixels', () {
    expect(AppConfig.coverSizeFor(48, 1), 's');
    expect(AppConfig.coverSizeFor(112, 2), 's');
    expect(AppConfig.coverSizeFor(170, 2), 'm');
    expect(AppConfig.coverSizeFor(240, 2), 'm');
    expect(AppConfig.coverSizeFor(380, 2), 'l');
  });
}
