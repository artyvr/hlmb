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

const Locale kRussianLocale = Locale('ru', 'RU');

/// Wraps a screen with the same Russian Material localizations and Catppuccin
/// theme used by the root app (handy for embedding/tests).
Widget buildLocalizedMaterialApp({
  required Widget home,
  CatppuccinFlavor flavor = CatppuccinFlavor.mocha,
}) {
  return MaterialApp(
    debugShowCheckedModeBanner: false,
    locale: kRussianLocale,
    supportedLocales: const [kRussianLocale],
    localizationsDelegates: GlobalMaterialLocalizations.delegates,
    localeResolutionCallback: (_, __) => kRussianLocale,
    theme: buildCatppuccinTheme(flavor),
    themeMode: flavor.isDark ? ThemeMode.dark : ThemeMode.light,
    darkTheme: buildCatppuccinTheme(flavor),
    home: home,
  );
}

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  await loadThemeFlavor();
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
    return ValueListenableBuilder<CatppuccinFlavor>(
      valueListenable: catppuccinFlavorNotifier,
      builder: (context, flavor, _) {
        final theme = buildCatppuccinTheme(flavor);
        return MaterialApp(
          title: 'MusicBox',
          debugShowCheckedModeBanner: false,
          locale: kRussianLocale,
          supportedLocales: const [kRussianLocale],
          localizationsDelegates: GlobalMaterialLocalizations.delegates,
          localeResolutionCallback: (_, __) => kRussianLocale,
          theme: theme,
          themeMode: flavor.isDark ? ThemeMode.dark : ThemeMode.light,
          darkTheme: theme,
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
            AuthStatus.initializing => Scaffold(
                body: Center(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      const CircularProgressIndicator(),
                      const SizedBox(height: 16),
                      Text('Загрузка…',
                          style: TextStyle(color: theme.colorScheme.outline)),
                    ],
                  ),
                ),
              ),
            AuthStatus.authenticated => const AppShell(),
            AuthStatus.unauthenticated => const LoginScreen(),
          },
        );
      },
    );
  }
}
