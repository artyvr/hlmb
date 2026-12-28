import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/api_client.dart';
import '../core/i18n.dart';
import '../state/library_controller.dart';
import '../state/player_controller.dart';
import '../state/providers.dart';
import 'widgets.dart';

class LibraryScreen extends ConsumerStatefulWidget {
  const LibraryScreen({super.key});

  @override
  ConsumerState<LibraryScreen> createState() => _LibraryScreenState();
}

class _LibraryScreenState extends ConsumerState<LibraryScreen>
    with SingleTickerProviderStateMixin {
  late final TabController _tabs = TabController(length: 5, vsync: this);

  @override
  void dispose() {
    _tabs.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final library = ref.watch(libraryProvider);
    final player = ref.watch(playerProvider);
    return Column(
      children: [
        TabBar(
          controller: _tabs,
          isScrollable: true,
          tabs: const [
            Tab(text: 'Треки'),
            Tab(text: 'Альбомы'),
            Tab(text: 'Исполнители'),
            Tab(text: 'Избранное'),
            Tab(text: 'История'),
          ],
        ),
        Expanded(
          child: TabBarView(
            controller: _tabs,
            children: [
              _TracksTab(library: library, player: player),
              _AlbumsTab(library: library),
              _ArtistsTab(library: library),
              _FavoritesTab(library: library, player: player),
              _HistoryTab(library: library),
            ],
          ),
        ),
      ],
    );
  }
}

class _TracksTab extends StatelessWidget {
  const _TracksTab({required this.library, required this.player});

  final LibraryController library;
  final PlayerController player;

  @override
  Widget build(BuildContext context) {
    final tracks = library.tracks;
    if (tracks.isEmpty) return const EmptyState('В медиатеке пока нет треков');
    return ListView.builder(
      itemCount: tracks.length,
      itemBuilder: (_, i) {
        final track = tracks[i];
        return TrackTile(
          track: track,
          onPlay: () => library.playTrackList(tracks, i),
          onFavorite: () => library.toggleFavorite('track', track.id),
          isFavorite: library.favoriteTracks.contains(track.id),
          onAddToPlaylist: () => showAddToPlaylistDialog(context, track: track),
          isCurrent: player.current?.id == track.id,
          isPlaying: player.playing,
        );
      },
    );
  }
}

class _AlbumsTab extends StatelessWidget {
  const _AlbumsTab({required this.library});

  final LibraryController library;

  @override
  Widget build(BuildContext context) {
    if (library.albums.isEmpty) {
      return const EmptyState('В медиатеке пока нет альбомов');
    }
    return ListView.separated(
      itemCount: library.albums.length,
      separatorBuilder: (_, __) => Divider(height: 1, color: Theme.of(context).dividerColor),
      itemBuilder: (_, i) {
        final album = library.albums[i];
        return ListTile(
          leading: CoverArt(coverPath: album.coverPath, size: 52),
          title: Text(album.title,
              maxLines: 1, overflow: TextOverflow.ellipsis),
          subtitle: Text(
              '${album.albumArtist}${album.year == null ? '' : ' · ${album.year}'} · ${tracksCount(album.trackCount)}',
              maxLines: 1,
              overflow: TextOverflow.ellipsis),
          onTap: () =>
              Navigator.of(context).pushNamed('/album', arguments: album),
        );
      },
    );
  }
}

class _ArtistsTab extends StatelessWidget {
  const _ArtistsTab({required this.library});

  final LibraryController library;

  @override
  Widget build(BuildContext context) {
    if (library.artists.isEmpty) {
      return const EmptyState('В медиатеке пока нет исполнителей');
    }
    return ListView.separated(
      itemCount: library.artists.length,
      separatorBuilder: (_, __) => Divider(height: 1, color: Theme.of(context).dividerColor),
      itemBuilder: (_, i) {
        final artist = library.artists[i];
        return ListTile(
          leading: CoverArt(coverPath: artist.coverPath, size: 52, radius: 26),
          title: Text(artist.name,
              maxLines: 1, overflow: TextOverflow.ellipsis),
          subtitle: Text(
              '${albumsCount(artist.albumCount)} · ${tracksCount(artist.trackCount)}',
              maxLines: 1,
              overflow: TextOverflow.ellipsis),
          onTap: () =>
              Navigator.of(context).pushNamed('/artist', arguments: artist),
        );
      },
    );
  }
}

class _FavoritesTab extends StatelessWidget {
  const _FavoritesTab({required this.library, required this.player});

  final LibraryController library;
  final PlayerController player;

  @override
  Widget build(BuildContext context) {
    final tracks = library.tracks
        .where((t) => library.favoriteTracks.contains(t.id))
        .toList();
    if (tracks.isEmpty) {
      return const EmptyState('В избранном пока нет треков — нажмите на сердечко у трека',
          icon: Icons.favorite_border_rounded);
    }
    return ListView.builder(
      itemCount: tracks.length,
      itemBuilder: (_, i) => TrackTile(
        track: tracks[i],
        onPlay: () => library.playTrackList(tracks, i),
        onFavorite: () => library.toggleFavorite('track', tracks[i].id),
        isFavorite: true,
        isCurrent: player.current?.id == tracks[i].id,
        isPlaying: player.playing,
      ),
    );
  }
}

class _HistoryTab extends ConsumerWidget {
  const _HistoryTab({required this.library});

  final LibraryController library;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (library.history.isEmpty) {
      return const EmptyState('Прослушиваний пока не было', icon: Icons.history_rounded);
    }
    return Column(
      children: [
        Align(
          alignment: Alignment.centerRight,
          child: TextButton.icon(
            onPressed: () async {
              final ok = await showDialog<bool>(
                context: context,
                builder: (ctx) => AlertDialog(
                  title: const Text('Очистить историю?'),
                  content: const Text(
                      'История прослушиваний будет удалена безвозвратно.'),
                  actions: [
                    TextButton(
                        onPressed: () => Navigator.of(ctx).pop(false),
                        child: const Text('Отмена')),
                    FilledButton(
                        onPressed: () => Navigator.of(ctx).pop(true),
                        child: const Text('Очистить')),
                  ],
                ),
              );
              if (ok != true || !context.mounted) return;
              try {
                await library.clearHistory();
                if (context.mounted) {
                  ScaffoldMessenger.of(context).showSnackBar(
                      const SnackBar(content: Text('История очищена')));
                }
              } catch (e) {
                if (context.mounted) {
                  ScaffoldMessenger.of(context).showSnackBar(SnackBar(
                      content: Text(userErrorText(e, 'Не удалось очистить историю'))));
                }
              }
            },
            icon: const Icon(Icons.delete_outline_rounded, size: 18),
            label: const Text('Очистить историю'),
          ),
        ),
        Expanded(
          child: ListView.separated(
            itemCount: library.history.length,
            separatorBuilder: (_, __) => Divider(height: 1, color: Theme.of(context).dividerColor),
            itemBuilder: (_, i) {
              final entry = library.history[i];
              return ListTile(
                title: Text(entry.title,
                    maxLines: 1, overflow: TextOverflow.ellipsis),
                subtitle: Text(
                    '${entry.artist} · ${relativeTimeRu(entry.playedAt)}${entry.device.isNotEmpty ? ' · ${entry.device}' : ''}',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis),
                trailing: entry.trackId == null
                    ? null
                    : compactIconButton(
                        icon: Icons.play_arrow_rounded,
                        tooltip: 'Слушать ${entry.title}',
                        onPressed: () async {
                          try {
                            final track = await ref
                                .read(apiProvider)
                                .track(entry.trackId!);
                            await library.playTrackList([track], 0);
                          } catch (e) {
                            if (context.mounted) {
                              ScaffoldMessenger.of(context).showSnackBar(SnackBar(
                                  content: Text(userErrorText(
                                      e, 'Не удалось воспроизвести трек'))));
                            }
                          }
                        },
                      ),
              );
            },
          ),
        ),
      ],
    );
  }
}
