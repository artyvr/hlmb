import '../capability.dart';
import 'audio_backend.dart';
import 'just_audio_backend.dart';

/// Web fallback: `just_audio` uses `just_audio_web` in the browser.
/// Never imports `dart:io` or `media_kit` native libraries.
AudioBackend createAudioBackend(Capabilities capabilities) =>
    JustAudioBackend();
