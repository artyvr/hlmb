import 'dart:io';
import 'dart:math' as math;
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:musicbox/core/audio/media_kit_backend.dart';

/// Builds a self-contained PCM WAV file (16-bit mono) of a quiet sine tone so the
/// smoke test never depends on hardcoded paths outside the repository.
File _writeSineWav(Directory dir,
    {double seconds = 45, int sampleRate = 22050}) {
  final numSamples = (seconds * sampleRate).round();
  final dataBytes = numSamples * 2;
  final bytes = ByteData(44 + dataBytes);
  void writeAscii(int offset, String s) {
    for (var i = 0; i < s.length; i++) {
      bytes.setUint8(offset + i, s.codeUnitAt(i));
    }
  }

  writeAscii(0, 'RIFF');
  bytes.setUint32(4, 36 + dataBytes, Endian.little);
  writeAscii(8, 'WAVE');
  writeAscii(12, 'fmt ');
  bytes.setUint32(16, 16, Endian.little);
  bytes.setUint16(20, 1, Endian.little); // PCM
  bytes.setUint16(22, 1, Endian.little); // mono
  bytes.setUint32(24, sampleRate, Endian.little);
  bytes.setUint32(28, sampleRate * 2, Endian.little);
  bytes.setUint16(32, 2, Endian.little);
  bytes.setUint16(34, 16, Endian.little);
  writeAscii(36, 'data');
  bytes.setUint32(40, dataBytes, Endian.little);

  for (var i = 0; i < numSamples; i++) {
    // Amplitude 0.15 full-scale — low-level sine so speakers are never loud.
    final sample =
        (math.sin(2 * math.pi * 440 * i / sampleRate) * 32767 * 0.15).round();
    bytes.setInt16(44 + i * 2, sample, Endian.little);
  }
  final file = File('${dir.path}/smoke-tone.wav');
  file.writeAsBytesSync(bytes.buffer.asUint8List(), flush: true);
  return file;
}

/// Real desktop libmpv playback smoke (opt-in only so default headless unit tests
/// never initialize mpv or audio hardware).
///
/// Run explicitly on a Linux host with libmpv installed (self-generates a 45s WAV
/// unless MUSICBOX_MPV_URL points to a custom audio source >= 35s long):
///   MUSICBOX_MPV_SMOKE=1 flutter test test/media_kit_real_audio_smoke_test.dart
void main() {
  test(
      'media_kit libmpv engine decodes, advances position, seeks and pauses real audio',
      () async {
    final env = Platform.environment;
    if (env['MUSICBOX_MPV_SMOKE'] != '1') {
      markTestSkipped(
          'Set MUSICBOX_MPV_SMOKE=1 to run real libmpv audio hardware smoke');
      return;
    }

    String? tempDirPath;
    final customUrl = env['MUSICBOX_MPV_URL'];
    final String url;
    if (customUrl != null && customUrl.isNotEmpty) {
      url = customUrl;
    } else {
      final dir = Directory.systemTemp.createTempSync('musicbox-mpv-smoke-');
      tempDirPath = dir.path;
      url = Uri.file(_writeSineWav(dir).path).toString();
    }
    addTearDown(() {
      if (tempDirPath != null) {
        try {
          Directory(tempDirPath).deleteSync(recursive: true);
        } catch (_) {}
      }
    });

    final backend = MediaKitAudioBackend();
    addTearDown(backend.dispose);
    await backend.init();
    await backend
        .setVolume(0.0); // decode at zero volume so test is silent on speakers

    await backend.setSource(url);
    await backend.play();
    await Future<void>.delayed(const Duration(milliseconds: 1800));

    expect(backend.playing, isTrue,
        reason: 'libmpv should be actively playing decoded audio');
    expect(backend.position.inMilliseconds, greaterThan(300),
        reason: 'Position must advance under real audio playback');

    await backend.seek(const Duration(seconds: 20));
    await Future<void>.delayed(const Duration(milliseconds: 600));
    expect(backend.position.inSeconds, closeTo(20, 3),
        reason: 'Seek to 20s in generated 45s track works');

    await backend.pause();
    await Future<void>.delayed(const Duration(milliseconds: 200));
    expect(backend.playing, isFalse);
  }, timeout: const Timeout(Duration(seconds: 45)));
}
