import '../capability.dart';
import 'audio_backend.dart';
import 'just_audio_backend.dart';
import 'media_kit_backend.dart';

/// Native platform factory:
/// - Android & iOS -> `just_audio` (ExoPlayer / AVPlayer + `audio_service`).
/// - Linux & Windows -> `media_kit` (libmpv desktop audio).
AudioBackend createAudioBackend(Capabilities capabilities) {
  if (capabilities.platform == 'linux' || capabilities.platform == 'windows') {
    return MediaKitAudioBackend();
  }
  return JustAudioBackend();
}
