import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'core/models.dart';
import 'state/auth_controller.dart';
import 'state/providers.dart';
import 'ui/album_detail_screen.dart';
import 'ui/app_shell.dart';
import 'ui/artist_detail_screen.dart';
import 'ui/login_screen.dart';
import 'ui/now_playing_screen.dart';
import 'ui/playlist_detail_screen.dart';
import 'ui/theme.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  await loadThemeMode();
  final savedUrl = await loadSavedServerUrl();

  runApp(ProviderScope(
    overrides: [
      serverUrlProvider.overrideWith((ref) => savedUrl),
    ],
    child: const MusicBoxApp(),
  ));
}

class MusicBoxApp extends ConsumerStatefulWidget {
  const MusicBoxApp({super.key});

  @override
  ConsumerState<MusicBoxApp> createState() => _MusicBoxAppState();
}

class _MusicBoxAppState extends ConsumerState<MusicBoxApp> {
  @override
  Widget build(BuildContext context) {
    final auth = ref.watch(authProvider);
    return ValueListenableBuilder<ThemeMode>(
      valueListenable: themeModeNotifier,
      builder: (context, mode, _) {
        return MaterialApp(
          title: 'MusicBox',
          debugShowCheckedModeBanner: false,
          theme: buildTheme(Brightness.light),
          darkTheme: buildTheme(Brightness.dark),
          themeMode: mode,
          onGenerateRoute: (settings) {
            switch (settings.name) {
              case '/now-playing':
                return MaterialPageRoute(
                    builder: (_) => const NowPlayingScreen());
              case '/album':
                final album = settings.arguments;
                if (album is Album) {
                  return MaterialPageRoute(
                      builder: (_) => AlbumDetailScreen(albumId: album.id));
                }
                return null;
              case '/artist':
                final artist = settings.arguments;
                if (artist is Artist) {
                  return MaterialPageRoute(
                      builder: (_) => ArtistDetailScreen(artistId: artist.id));
                }
                return null;
              case '/playlist':
                final playlist = settings.arguments;
                if (playlist is Playlist) {
                  return MaterialPageRoute(
                      builder: (_) =>
                          PlaylistDetailScreen(playlistId: playlist.id));
                }
                return null;
              default:
                return null;
            }
          },
          home: switch (auth.status) {
            AuthStatus.initializing => const Scaffold(
                body: Center(child: CircularProgressIndicator()),
              ),
            AuthStatus.authenticated => const AppShell(),
            AuthStatus.unauthenticated => const LoginScreen(),
          },
        );
      },
    );
  }
}
