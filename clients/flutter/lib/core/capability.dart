import 'dart:io' show Platform;

import 'package:flutter/foundation.dart' show kIsWeb;

/// Truthful per-platform capability matrix.
///
/// Definitions:
/// - [backgroundPlayback]: playback continues without the app window focused.
///   On Android/iOS this is OS-managed background audio via `audio_service`.
///   On Linux/Windows audio keeps playing while the window is unfocused or
///   minimized, but **stops when the app process exits** (no tray daemon).
/// - [lockScreenControls]: platform media controls (Android/iOS lockscreen &
///   notification via `audio_service`, Linux desktop media controls via MPRIS).
///   Runtime activation is also tracked (`PlayerController.mediaControlsActive`).
/// - [nativeEq]: platform supports native audio-effect EQ (Android
///   `android.media.audiofx.Equalizer`). Whether DSP is *actually attached* to the
///   current audio session is reported separately at runtime by
///   `EqController.nativeActive` / `EqController.effectiveEnabled`.
/// - [gapless]: `false` because queue tracks are opened one-by-one at app level
///   (a brief transition gap is possible between tracks).
/// - [appLevelCrossfade]: `false` — crossfade DSP is not implemented.
class Capabilities {
  const Capabilities({
    required this.platform,
    required this.backgroundPlayback,
    required this.lockScreenControls,
    required this.nativeEq,
    required this.gapless,
    required this.appLevelCrossfade,
    this.audioEngine = 'just_audio',
  });

  final String platform;
  final bool backgroundPlayback;
  final bool lockScreenControls;
  final bool nativeEq;
  final bool gapless;
  final bool appLevelCrossfade;

  /// Playback engine backing this platform: `just_audio` or `media_kit`.
  final String audioEngine;

  static Capabilities detect({String? platformOverride}) {
    final os = platformOverride ??
        (kIsWeb
            ? 'web'
            : Platform.isAndroid
                ? 'android'
                : Platform.isIOS
                    ? 'ios'
                    : Platform.isWindows
                        ? 'windows'
                        : Platform.isLinux
                            ? 'linux'
                            : Platform.operatingSystem);
    return capabilitiesForPlatform(os);
  }

  static Capabilities capabilitiesForPlatform(String os) {
    switch (os) {
      case 'android':
        return const Capabilities(
          platform: 'android',
          backgroundPlayback: true,
          lockScreenControls: true,
          nativeEq: true,
          gapless: false,
          appLevelCrossfade: false,
          audioEngine: 'just_audio',
        );
      case 'ios':
        return const Capabilities(
          platform: 'ios',
          backgroundPlayback: true,
          lockScreenControls: true,
          nativeEq: false,
          gapless: false,
          appLevelCrossfade: false,
          audioEngine: 'just_audio',
        );
      case 'windows':
        return const Capabilities(
          platform: 'windows',
          backgroundPlayback: true,
          lockScreenControls: false,
          nativeEq: false,
          gapless: false,
          appLevelCrossfade: false,
          audioEngine: 'media_kit',
        );
      case 'linux':
        return const Capabilities(
          platform: 'linux',
          backgroundPlayback: true,
          lockScreenControls: true,
          nativeEq: false,
          gapless: false,
          appLevelCrossfade: false,
          audioEngine: 'media_kit',
        );
      default:
        return const Capabilities(
          platform: 'web',
          backgroundPlayback: false,
          lockScreenControls: false,
          nativeEq: false,
          gapless: false,
          appLevelCrossfade: false,
          audioEngine: 'just_audio',
        );
    }
  }

  String get label {
    switch (platform) {
      case 'android':
        return 'Android';
      case 'ios':
        return 'iOS';
      case 'windows':
        return 'Windows';
      case 'linux':
        return 'Linux';
      case 'web':
        return 'Web';
      default:
        return platform;
    }
  }

  String get backgroundPlaybackLabel {
    if (!backgroundPlayback) return 'Недоступно';
    if (platform == 'android' || platform == 'ios') {
      return 'Поддерживается (фоновое аудио audio_service)';
    }
    return 'Играет, пока приложение открыто или свёрнуто (останавливается при выходе)';
  }
}
