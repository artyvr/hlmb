import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/api_client.dart';
import '../core/i18n.dart';
import '../core/models.dart';
import '../state/providers.dart';
import 'widgets.dart';

class AlbumDetailScreen extends ConsumerStatefulWidget {
  const AlbumDetailScreen({super.key, required this.albumId});
  final String albumId;

  @override
  ConsumerState<AlbumDetailScreen> createState() => _AlbumDetailScreenState();
}

class _AlbumDetailScreenState extends ConsumerState<AlbumDetailScreen> {
  Album? _album;
  List<Track> _tracks = [];
  String? _error;
  bool _loading = true;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final data = await ref.read(apiProvider).album(widget.albumId);
      final album = Album.fromJson(data['album']);
      final tracks = Json.asList(data['tracks']).map(Track.fromJson).toList();
      if (!mounted) return;
      setState(() {
        _album = album;
        _tracks = tracks;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _error = userErrorText(e, 'Не удалось загрузить альбом'));
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final player = ref.watch(playerProvider);
    final library = ref.watch(libraryProvider);
    final scheme = Theme.of(context).colorScheme;
    return Scaffold(
      appBar: AppBar(
          title: Text(_album?.title ?? 'Альбом',
              maxLines: 1, overflow: TextOverflow.ellipsis)),
      body: _loading
          ? const Center(child: CircularProgressIndicator())
          : _error != null
              ? ErrorBanner(_error!, onRetry: _load)
              : ListView(
                  children: [
                    Padding(
                      padding: const EdgeInsets.all(16),
                      child: Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          CoverArt(
                              coverPath: _album?.coverPath,
                              size: 110,
                              radius: 14),
                          const SizedBox(width: 16),
                          Expanded(
                              child: Column(
                                  crossAxisAlignment: CrossAxisAlignment.start,
                                  children: [
                                Text(_album?.title ?? '',
                                    maxLines: 3,
                                    overflow: TextOverflow.ellipsis,
                                    style: Theme.of(context)
                                        .textTheme
                                        .titleLarge
                                        ?.copyWith(
                                            fontWeight: FontWeight.w700)),
                                if ((_album?.albumArtist ?? '').isNotEmpty)
                                  Text(_album?.albumArtist ?? '',
                                      maxLines: 2,
                                      overflow: TextOverflow.ellipsis,
                                      style:
                                          TextStyle(color: scheme.outline)),
                                Text([
                                  _album?.year?.toString(),
                                  tracksCount(_tracks.length),
                                ].whereType<String>().join(' · '),
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style:
                                        TextStyle(color: scheme.outline)),
                                const SizedBox(height: 10),
                                Wrap(
                                  spacing: 8,
                                  runSpacing: 8,
                                  children: [
                                    FilledButton.icon(
                                        onPressed: _tracks.isEmpty
                                            ? null
                                            : () => library.playTrackList(
                                                _tracks, 0),
                                        icon: const Icon(
                                            Icons.play_arrow_rounded,
                                            size: 20),
                                        label: const Text('Слушать')),
                                    OutlinedButton.icon(
                                        onPressed: _tracks.isEmpty
                                            ? null
                                            : () => library
                                                .playShuffled(_tracks),
                                        icon: const Icon(
                                            Icons.shuffle_rounded,
                                            size: 20),
                                        label: const Text('Перемешать')),
                                  ],
                                ),
                              ])),
                        ],
                      ),
                    ),
                    Divider(height: 1, color: Theme.of(context).dividerColor),
                    ..._tracks.asMap().entries.map((entry) => TrackTile(
                          track: entry.value,
                          onPlay: () =>
                              library.playTrackList(_tracks, entry.key),
                          onFavorite: () =>
                              library.toggleFavorite('track', entry.value.id),
                          isFavorite:
                              library.favoriteTracks.contains(entry.value.id),
                          isCurrent: player.current?.id == entry.value.id,
                          isPlaying: player.playing,
                        )),
                    const SizedBox(height: 24),
                  ],
                ),
    );
  }
}
