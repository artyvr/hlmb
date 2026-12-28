import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';
import 'home_screen.dart';
import 'library_screen.dart';
import 'player_bar.dart';
import 'playlists_screen.dart';
import 'search_screen.dart';
import 'settings_screen.dart';
import 'widgets.dart';

class AppShell extends ConsumerStatefulWidget {
  const AppShell({super.key});

  @override
  ConsumerState<AppShell> createState() => _AppShellState();
}

class _AppShellState extends ConsumerState<AppShell> {
  int _index = 0;

  @override
  void initState() {
    super.initState();
    Future.microtask(() {
      final library = ref.read(libraryProvider);
      library.refresh().catchError((_) {});
      library.connectWs().catchError((_) {});
    });
  }

  @override
  Widget build(BuildContext context) {
    final library = ref.watch(libraryProvider);
    final pages = const [
      HomeScreen(),
      SearchScreen(),
      LibraryScreen(),
      PlaylistsScreen(),
      SettingsScreen(),
    ];
    final destinations = const [
      NavigationDestination(
          icon: Icon(Icons.home_outlined),
          selectedIcon: Icon(Icons.home_rounded),
          label: 'Главная'),
      NavigationDestination(
          icon: Icon(Icons.search_rounded),
          selectedIcon: Icon(Icons.search_rounded),
          label: 'Поиск'),
      NavigationDestination(
          icon: Icon(Icons.library_music_outlined),
          selectedIcon: Icon(Icons.library_music_rounded),
          label: 'Медиатека'),
      NavigationDestination(
          icon: Icon(Icons.queue_music_outlined),
          selectedIcon: Icon(Icons.queue_music_rounded),
          label: 'Плейлисты'),
      NavigationDestination(
          icon: Icon(Icons.settings_outlined),
          selectedIcon: Icon(Icons.settings_rounded),
          label: 'Настройки'),
    ];

    return LayoutBuilder(builder: (context, constraints) {
      final wide = constraints.maxWidth >= 920;
      final content = Column(
        children: [
          if (library.loading) const LinearProgressIndicator(minHeight: 2),
          Expanded(child: pages[_index]),
          const PlayerBar(),
        ],
      );
      if (wide) {
        return Scaffold(
          body: Row(
            children: [
              NavigationRail(
                selectedIndex: _index,
                onDestinationSelected: (i) => setState(() => _index = i),
                labelType: NavigationRailLabelType.all,
                leading: const Padding(
                  padding: EdgeInsets.symmetric(vertical: 14),
                  child: MusicBoxLogo(size: 38),
                ),
                destinations: const [
                  NavigationRailDestination(
                      icon: Icon(Icons.home_outlined),
                      selectedIcon: Icon(Icons.home_rounded),
                      label: Text('Главная')),
                  NavigationRailDestination(
                      icon: Icon(Icons.search_rounded),
                      label: Text('Поиск')),
                  NavigationRailDestination(
                      icon: Icon(Icons.library_music_outlined),
                      selectedIcon: Icon(Icons.library_music_rounded),
                      label: Text('Медиатека')),
                  NavigationRailDestination(
                      icon: Icon(Icons.queue_music_outlined),
                      selectedIcon: Icon(Icons.queue_music_rounded),
                      label: Text('Плейлисты')),
                  NavigationRailDestination(
                      icon: Icon(Icons.settings_outlined),
                      selectedIcon: Icon(Icons.settings_rounded),
                      label: Text('Настройки')),
                ],
              ),
              VerticalDivider(width: 1, color: Theme.of(context).dividerColor),
              Expanded(child: content),
            ],
          ),
        );
      }
      return Scaffold(
        body: SafeArea(child: content),
        bottomNavigationBar: NavigationBar(
          selectedIndex: _index,
          onDestinationSelected: (i) => setState(() => _index = i),
          labelBehavior: NavigationDestinationLabelBehavior.alwaysShow,
          destinations: destinations,
        ),
      );
    });
  }
}
