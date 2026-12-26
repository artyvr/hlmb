import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';
import 'widgets.dart';

class HomeScreen extends ConsumerWidget {
  const HomeScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final library = ref.watch(libraryProvider);
    final player = ref.watch(playerProvider);
    final scheme = Theme.of(context).colorScheme;
    final recent = library.tracks.take(12).toList();
    final shuffled = List.of(library.tracks);

    return RefreshIndicator(
      onRefresh: () => library.refresh(),
      child: ListView(
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 16, 16, 0),
            child: Text(
                'Welcome back, ${ref.watch(authProvider).user?.label ?? 'listener'}',
                style: Theme.of(context)
                    .textTheme
                    .headlineSmall
                    ?.copyWith(fontWeight: FontWeight.w700)),
          ),
          if (library.error != null)
            ErrorBanner(library.error!, onRetry: () => library.refresh()),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 16, 16, 4),
            child: Row(
              children: [
                Expanded(
                  child: FilledButton.icon(
                    onPressed: recent.isEmpty
                        ? null
                        : () => library.playTrackList(recent, 0),
                    icon: const Icon(Icons.play_arrow),
                    label: const Text('Play recent'),
                  ),
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: OutlinedButton.icon(
                    onPressed: shuffled.isEmpty
                        ? null
                        : () => library.playShuffled(shuffled),
                    icon: const Icon(Icons.shuffle),
                    label: const Text('Shuffle all'),
                  ),
                ),
              ],
            ),
          ),
          const SectionHeader('Recently added'),
          if (library.loading && recent.isEmpty)
            const Padding(
                padding: EdgeInsets.all(32),
                child: Center(child: CircularProgressIndicator()))
          else if (recent.isEmpty)
            const EmptyState(
                'No tracks yet. Configure a library root and run a scan in the web admin panel.')
          else
            ...recent.asMap().entries.map((entry) {
              final track = entry.value;
              return TrackTile(
                track: track,
                onPlay: () => library.playTrackList(recent, entry.key),
                onFavorite: () => library.toggleFavorite('track', track.id),
                isFavorite: library.favoriteTracks.contains(track.id),
                onAddToPlaylist: () => _addToPlaylist(context, ref, track),
                isCurrent: player.current?.id == track.id,
                isPlaying: player.playing,
              );
            }),
          const SectionHeader('Browse albums'),
          SizedBox(
            height: 170,
            child: ListView.separated(
              scrollDirection: Axis.horizontal,
              padding: const EdgeInsets.symmetric(horizontal: 16),
              itemCount: library.albums.take(20).length,
              separatorBuilder: (_, __) => const SizedBox(width: 12),
              itemBuilder: (_, i) {
                final album = library.albums[i];
                return SizedBox(
                  width: 128,
                  child: InkWell(
                    borderRadius: BorderRadius.circular(12),
                    onTap: () => Navigator.of(context)
                        .pushNamed('/album', arguments: album),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        CoverArt(
                            coverPath: album.coverPath, size: 120, radius: 12),
                        const SizedBox(height: 6),
                        Text(album.title,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                                color: scheme.onSurface,
                                fontWeight: FontWeight.w600)),
                        Text(album.albumArtist,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style:
                                TextStyle(fontSize: 12, color: scheme.outline)),
                      ],
                    ),
                  ),
                );
              },
            ),
          ),
          const SectionHeader('Top artists'),
          if (library.artists.isEmpty)
            const EmptyState('No artists indexed yet.',
                icon: Icons.person_outline)
          else
            ...library.artists.take(10).map((artist) => ListTile(
                  leading: CoverArt(coverPath: artist.coverPath, size: 44),
                  title: Text(artist.name),
                  subtitle: Text(
                      '${artist.albumCount} albums · ${artist.trackCount} tracks'),
                  onTap: () => Navigator.of(context)
                      .pushNamed('/artist', arguments: artist),
                )),
          const SizedBox(height: 24),
        ],
      ),
    );
  }
}

Future<void> _addToPlaylist(
    BuildContext context, WidgetRef ref, dynamic track) async {
  final library = ref.read(libraryProvider);
  if (library.playlists.isEmpty) {
    ScaffoldMessenger.of(context).showSnackBar(
      const SnackBar(
          content: Text('Create a playlist first in the Playlists tab')),
    );
    return;
  }
  final playlist = await showDialog<dynamic>(
    context: context,
    builder: (ctx) => SimpleDialog(
      title: const Text('Add to playlist'),
      children: [
        ...library.playlists.map((p) => SimpleDialogOption(
              onPressed: () => Navigator.of(ctx).pop(p),
              child: Text(p.name),
            )),
      ],
    ),
  );
  if (playlist == null || !context.mounted) return;
  try {
    await ref.read(apiProvider).addPlaylistTrack(playlist.id, track.id);
    if (context.mounted) {
      ScaffoldMessenger.of(context)
          .showSnackBar(SnackBar(content: Text('Added to ${playlist.name}')));
    }
  } catch (e) {
    if (context.mounted) {
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('$e')));
    }
  }
}
