import 'dart:io' show Platform;

import 'desktop_media_controls.dart';
import 'mpris_service.dart';

DesktopMediaControls? createDesktopMediaControls(
    MediaControlCallbacks callbacks) {
  if (Platform.isLinux) {
    return LinuxMprisService(callbacks: callbacks);
  }
  return null;
}
