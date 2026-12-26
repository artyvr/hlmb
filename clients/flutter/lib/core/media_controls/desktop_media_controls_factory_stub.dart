import 'desktop_media_controls.dart';

/// Non-IO platforms (web) have no Linux MPRIS session bus.
DesktopMediaControls? createDesktopMediaControls(
        MediaControlCallbacks callbacks) =>
    null;
