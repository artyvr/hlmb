import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/i18n.dart';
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
              'С возвращением, ${ref.watch(authProvider).user?.label ?? 'слушатель'}',
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: Theme.of(context)
                  .textTheme
                  .headlineSmall
                  ?.copyWith(fontWeight: FontWeight.w700),
            ),
          ),
          if (library.error != null)
            ErrorBanner(library.error!, onRetry: () => library.refresh()),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 16, 16, 4),
            child: Wrap(
              spacing: 10,
              runSpacing: 10,
              children: [
                FilledButton.icon(
                  onPressed: recent.isEmpty
                      ? null
                      : () => library.playTrackList(recent, 0),
                  icon: const Icon(Icons.play_arrow_rounded, size: 20),
                  label: const Text('Включить все'),
                ),
                OutlinedButton.icon(
                  onPressed: shuffled.isEmpty
                      ? null
                      : () => library.playShuffled(shuffled),
                  icon: const Icon(Icons.shuffle_rounded, size: 20),
                  label: const Text('Перемешать'),
                ),
              ],
            ),
          ),
          const SectionHeader('Недавно добавленные'),
          if (library.loading && recent.isEmpty)
            const Padding(
                padding: EdgeInsets.all(32),
                child: Center(child: CircularProgressIndicator()))
          else if (recent.isEmpty)
            const Padding(
              padding: EdgeInsets.symmetric(horizontal: 16),
              child: EmptyState(
                  'Треков пока нет. Попросите администратора добавить папку с музыкой и запустить сканирование.'),
            )
          else
            ...recent.asMap().entries.map((entry) {
              final track = entry.value;
              return TrackTile(
                track: track,
                onPlay: () => library.playTrackList(recent, entry.key),
                onFavorite: () => library.toggleFavorite('track', track.id),
                isFavorite: library.favoriteTracks.contains(track.id),
                onAddToPlaylist: () =>
                    showAddToPlaylistDialog(context, track: track),
                isCurrent: player.current?.id == track.id,
                isPlaying: player.playing,
              );
            }),
          if (library.albums.isNotEmpty) ...[
            const SectionHeader('Альбомы'),
            SizedBox(
              height: 182,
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
                      child: Padding(
                        padding: const EdgeInsets.all(2),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            CoverArt(
                                coverPath: album.coverPath,
                                size: 112,
                                radius: 12),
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
                                style: TextStyle(
                                    fontSize: 12, color: scheme.outline)),
                          ],
                        ),
                      ),
                    ),
                  );
                },
              ),
            ),
          ],
          const SectionHeader('Популярные исполнители'),
          if (library.artists.isEmpty)
            const Padding(
              padding: EdgeInsets.symmetric(horizontal: 16),
              child: EmptyState('Исполнители пока не проиндексированы.',
                  icon: Icons.person_outline_rounded),
            )
          else
            ...library.artists.take(10).map((artist) => ListTile(
                  leading: CoverArt(coverPath: artist.coverPath, size: 44, radius: 22),
                  title: Text(artist.name,
                      maxLines: 1, overflow: TextOverflow.ellipsis),
                  subtitle: Text(
                      '${albumsCount(artist.albumCount)} · ${tracksCount(artist.trackCount)}',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis),
                  onTap: () => Navigator.of(context)
                      .pushNamed('/artist', arguments: artist),
                )),
          const SizedBox(height: 24),
        ],
      ),
    );
  }
}
