import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:musicbox/core/capability.dart';
import 'package:musicbox/core/eq_controller.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('Capabilities truthfulness matrix', () {
    test(
        'Android: just_audio + audio_service background/lockscreen, native EQ platform support, no fake crossfade',
        () {
      final c = Capabilities.detect(platformOverride: 'android');
      expect(c.platform, 'android');
      expect(c.audioEngine, 'just_audio');
      expect(c.backgroundPlayback, isTrue);
      expect(c.lockScreenControls, isTrue);
      expect(c.nativeEq, isTrue);
      expect(c.appLevelCrossfade, isFalse);
      expect(c.gapless, isFalse);
    });

    test(
        'iOS: just_audio background + lockscreen via audio_service, EQ preferences-only, no crossfade',
        () {
      final c = Capabilities.detect(platformOverride: 'ios');
      expect(c.audioEngine, 'just_audio');
      expect(c.backgroundPlayback, isTrue);
      expect(c.lockScreenControls, isTrue);
      expect(c.nativeEq, isFalse);
      expect(c.appLevelCrossfade, isFalse);
      expect(c.gapless, isFalse);
    });

    test(
        'Linux: media_kit playback, background while window unfocused/open, MPRIS desktop controls, no native EQ/crossfade',
        () {
      final c = Capabilities.detect(platformOverride: 'linux');
      expect(c.audioEngine, 'media_kit');
      expect(c.backgroundPlayback, isTrue);
      expect(c.lockScreenControls, isTrue); // MPRIS wired on session D-Bus
      expect(c.nativeEq, isFalse);
      expect(c.appLevelCrossfade, isFalse);
      expect(c.backgroundPlaybackLabel, contains('app is open/unfocused'));
    });

    test(
        'Windows: media_kit playback, SMTC not wired -> lockScreenControls false, no EQ/crossfade',
        () {
      final c = Capabilities.detect(platformOverride: 'windows');
      expect(c.audioEngine, 'media_kit');
      expect(c.backgroundPlayback, isTrue);
      expect(c.lockScreenControls, isFalse);
      expect(c.nativeEq, isFalse);
      expect(c.appLevelCrossfade, isFalse);
    });

    test('Web: just_audio_web engine, conservative flags all false', () {
      final c = Capabilities.detect(platformOverride: 'web');
      expect(c.platform, 'web');
      expect(c.audioEngine, 'just_audio');
      expect(c.backgroundPlayback, isFalse);
      expect(c.lockScreenControls, isFalse);
      expect(c.nativeEq, isFalse);
      expect(c.appLevelCrossfade, isFalse);
    });
  });

  group('EqController runtime native availability & settings sync', () {
    const channelName = 'musicbox/eq-test-channel';
    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    late List<MethodCall> calls;
    late Object? Function(MethodCall call) handler;

    setUp(() {
      calls = <MethodCall>[];
      handler = (call) => call.method == 'attach' ? true : true;
      messenger.setMockMethodCallHandler(const MethodChannel(channelName),
          (call) async {
        calls.add(call);
        return handler(call);
      });
    });

    tearDown(() {
      messenger.setMockMethodCallHandler(
          const MethodChannel(channelName), null);
    });

    test(
        'nativeActive only becomes true after real attach to non-zero session returning available',
        () async {
      final eq = EqController(
        capabilities: Capabilities.detect(platformOverride: 'android'),
        channel: const MethodChannel(channelName),
      );
      addTearDown(eq.dispose);

      expect(eq.nativeActive, isFalse);
      expect(eq.enabled, isFalse);

      // Session 0 is NEVER attached (global mix).
      await eq.attachSession(0);
      expect(calls.where((c) => c.method == 'attach'), isEmpty);
      expect(eq.nativeActive, isFalse);

      await eq.setEnabled(true);
      expect(eq.preferenceEnabled, isTrue);
      expect(eq.enabled, isFalse,
          reason: 'DSP not active before session attach');
      expect(calls.where((c) => c.method == 'setEnabled'), isEmpty);

      // Attach to real session id 42 -> HAL reports available.
      handler = (call) => call.method == 'attach' ? true : true;
      await eq.attachSession(42);
      expect(calls.last.method, 'attach');
      expect((calls.last.arguments as Map)['audioSessionId'], 42);
      expect(eq.nativeActive, isTrue);
      expect(eq.enabled, isTrue,
          reason: 'preference true AND nativeActive true');

      await eq.setEnabled(false);
      expect(eq.enabled, isFalse);
      expect(calls.last.method, 'setEnabled');
      expect((calls.last.arguments as Map)['enabled'], isFalse);

      // setGains when nativeActive.
      await eq.setEnabled(true);
      calls.clear();
      await eq.setBand(2, 5);
      expect(calls.any((c) => c.method == 'setGains'), isTrue);
    });

    test(
        'HAL without Equalizer effect (attach returns false or throws) reports nativeActive false honestly',
        () async {
      final eq = EqController(
        capabilities: Capabilities.detect(platformOverride: 'android'),
        channel: const MethodChannel(channelName),
      );
      addTearDown(eq.dispose);

      handler = (call) => false; // HAL effect unavailable
      await eq.setEnabled(true);
      await eq.attachSession(55);
      expect(eq.preferenceEnabled, isTrue);
      expect(eq.nativeActive, isFalse);
      expect(eq.enabled, isFalse);

      calls.clear();
      await eq.setBand(
          0, 4); // must NOT send setGains when native DSP not active
      expect(calls.where((c) => c.method == 'setGains'), isEmpty);

      // PlatformException from attach also degrades cleanly without throwing.
      handler = (call) =>
          throw PlatformException(code: 'EQ_UNSUPPORTED', message: 'no effect');
      await eq.attachSession(56);
      expect(eq.nativeActive, isFalse);

      // MissingPluginException degrades cleanly.
      messenger.setMockMethodCallHandler(
          const MethodChannel(channelName), null);
      await eq.attachSession(57);
      expect(eq.nativeActive, isFalse);
    });

    test(
        'Non-Android platforms persist EQ preferences and sync shape, never touch native channel, and do not fire onUserChange on remote apply',
        () async {
      for (final platform in ['linux', 'windows', 'ios', 'web']) {
        final eq = EqController(
          capabilities: Capabilities.detect(platformOverride: platform),
          channel: const MethodChannel(channelName),
        );
        var userChanges = 0;
        eq.onUserChange = (_) => userChanges++;
        await eq.load();
        await eq.attachSession(
            99); // even if a session id is passed, nativeEq false skips native

        await eq.setEnabled(true);
        await eq.setBand(0, 20); // clamps to eqMaxGainDb (12)
        expect(eq.gains[0], eqMaxGainDb);
        await eq.setBand(1, -50); // clamps to eqMinGainDb (-12)
        expect(eq.gains[1], eqMinGainDb);
        await eq.applyPreset('Rock');

        expect(userChanges, 4);
        expect(eq.nativeActive, isFalse);
        expect(eq.enabled, isFalse);
        expect(calls, isEmpty, reason: 'No native channel calls on $platform');

        // Remote settings apply uses web shape {enabled, preset, bands} and does NOT fire onUserChange.
        final remote = <String, dynamic>{
          'enabled': false,
          'preset': 'Vocal',
          'bands': List<int>.filled(10, 2),
        };
        await eq.applySettings(remote);
        expect(userChanges, 4,
            reason: 'Remote apply never triggers user-change push callback');
        expect(eq.preset, 'Vocal');
        expect(eq.preferenceEnabled, isFalse);
        final map = eq.toSettingsMap();
        expect(map['bands'], List<int>.filled(10, 2));
        expect(map['preset'], 'Vocal');
        expect(map['enabled'], isFalse);
        eq.dispose();
      }
    });
  });
}
