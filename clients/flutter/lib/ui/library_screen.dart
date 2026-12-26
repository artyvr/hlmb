import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/models.dart';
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
            Tab(text: 'Tracks'),
            Tab(text: 'Albums'),
            Tab(text: 'Artists'),
            Tab(text: 'Favorites'),
            Tab(text: 'History'),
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
    if (tracks.isEmpty) return const EmptyState('No tracks in the library');
    return ListView.builder(
      itemCount: tracks.length,
      itemBuilder: (_, i) {
        final track = tracks[i];
        return TrackTile(
          track: track,
          onPlay: () => library.playTrackList(tracks, i),
          onFavorite: () => library.toggleFavorite('track', track.id),
          isFavorite: library.favoriteTracks.contains(track.id),
          onAddToPlaylist: () => _showAddToPlaylistDialog(context, track),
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
      return const EmptyState('No albums in the library');
    }
    return ListView.separated(
      itemCount: library.albums.length,
      separatorBuilder: (_, __) => const Divider(height: 1),
      itemBuilder: (_, i) {
        final album = library.albums[i];
        return ListTile(
          leading: CoverArt(coverPath: album.coverPath, size: 52),
          title: Text(album.title),
          subtitle: Text(
              '${album.albumArtist}${album.year == null ? '' : ' · ${album.year}'} · ${album.trackCount} tracks'),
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
      return const EmptyState('No artists in the library');
    }
    return ListView.separated(
      itemCount: library.artists.length,
      separatorBuilder: (_, __) => const Divider(height: 1),
      itemBuilder: (_, i) {
        final artist = library.artists[i];
        return ListTile(
          leading: CoverArt(coverPath: artist.coverPath, size: 52),
          title: Text(artist.name),
          subtitle:
              Text('${artist.albumCount} albums · ${artist.trackCount} tracks'),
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
      return const EmptyState('No favorite tracks yet',
          icon: Icons.favorite_border);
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
      return const EmptyState('No play history yet', icon: Icons.history);
    }
    return Column(
      children: [
        Align(
          alignment: Alignment.centerRight,
          child: TextButton.icon(
            onPressed: () async {
              await library.clearHistory();
              if (context.mounted) {
                ScaffoldMessenger.of(context).showSnackBar(
                    const SnackBar(content: Text('History cleared')));
              }
            },
            icon: const Icon(Icons.delete_outline),
            label: const Text('Clear history'),
          ),
        ),
        Expanded(
          child: ListView.separated(
            itemCount: library.history.length,
            separatorBuilder: (_, __) => const Divider(height: 1),
            itemBuilder: (_, i) {
              final entry = library.history[i];
              return ListTile(
                title: Text(entry.title),
                subtitle: Text(
                    '${entry.artist} · ${entry.device} · ${entry.playedAt}'),
                trailing: entry.trackId == null
                    ? null
                    : IconButton(
                        icon: const Icon(Icons.play_arrow),
                        onPressed: () async {
                          final track =
                              await ref.read(apiProvider).track(entry.trackId!);
                          await library.playTrackList([track], 0);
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

Future<void> _showAddToPlaylistDialog(BuildContext context, Track track) async {
  final container = ProviderScope.containerOf(context);
  final playlists = container.read(libraryProvider).playlists;
  if (playlists.isEmpty) {
    ScaffoldMessenger.of(context)
        .showSnackBar(const SnackBar(content: Text('Create a playlist first')));
    return;
  }
  final picked = await showDialog<Playlist>(
    context: context,
    builder: (ctx) => SimpleDialog(
      title: const Text('Add to playlist'),
      children: playlists
          .map((p) => SimpleDialogOption(
                onPressed: () => Navigator.of(ctx).pop(p),
                child: Text(p.name),
              ))
          .toList(),
    ),
  );
  if (picked == null || !context.mounted) return;
  await container.read(apiProvider).addPlaylistTrack(picked.id, track.id);
  if (context.mounted) {
    ScaffoldMessenger.of(context)
        .showSnackBar(SnackBar(content: Text('Added to ${picked.name}')));
  }
}
