import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/api_client.dart';
import '../core/i18n.dart';
import '../core/models.dart';
import '../state/providers.dart';
import 'widgets.dart';

class ArtistDetailScreen extends ConsumerStatefulWidget {
  const ArtistDetailScreen({super.key, required this.artistId});
  final String artistId;

  @override
  ConsumerState<ArtistDetailScreen> createState() => _ArtistDetailScreenState();
}

class _ArtistDetailScreenState extends ConsumerState<ArtistDetailScreen> {
  Artist? _artist;
  List<Album> _albums = [];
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
      final data = await ref.read(apiProvider).artist(widget.artistId);
      final artist = Artist.fromJson(data['artist']);
      final albums = Json.asList(data['albums']).map(Album.fromJson).toList();
      final tracks = Json.asList(data['tracks']).map(Track.fromJson).toList();
      if (!mounted) return;
      setState(() {
        _artist = artist;
        _albums = albums;
        _tracks = tracks;
      });
    } catch (e) {
      if (!mounted) return;
      setState(
          () => _error = userErrorText(e, 'Не удалось загрузить исполнителя'));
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
          title: Text(_artist?.name ?? 'Исполнитель',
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
                              coverPath: _artist?.coverPath,
                              size: 96,
                              radius: 48),
                          const SizedBox(width: 16),
                          Expanded(
                              child: Column(
                                  crossAxisAlignment: CrossAxisAlignment.start,
                                  children: [
                                Text(_artist?.name ?? '',
                                    maxLines: 3,
                                    overflow: TextOverflow.ellipsis,
                                    style: Theme.of(context)
                                        .textTheme
                                        .headlineSmall
                                        ?.copyWith(
                                            fontWeight: FontWeight.w700)),
                                Text(
                                    '${albumsCount(_albums.length)} · ${tracksCount(_tracks.length)}',
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: TextStyle(color: scheme.outline)),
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
                    if (_albums.isNotEmpty) ...[
                      const SectionHeader('Альбомы'),
                      SizedBox(
                        height: 174,
                        child: ListView.separated(
                          scrollDirection: Axis.horizontal,
                          padding: const EdgeInsets.symmetric(horizontal: 16),
                          itemCount: _albums.length,
                          separatorBuilder: (_, __) =>
                              const SizedBox(width: 12),
                          itemBuilder: (_, i) => SizedBox(
                              width: 120,
                              child: InkWell(
                                borderRadius: BorderRadius.circular(12),
                                onTap: () => Navigator.of(context)
                                    .pushNamed('/album', arguments: _albums[i]),
                                child: Padding(
                                  padding: const EdgeInsets.all(2),
                                  child: Column(
                                      crossAxisAlignment:
                                          CrossAxisAlignment.start,
                                      children: [
                                        CoverArt(
                                            coverPath: _albums[i].coverPath,
                                            size: 108,
                                            radius: 12),
                                        const SizedBox(height: 6),
                                        Expanded(
                                          child: Text(_albums[i].title,
                                              maxLines: 2,
                                              overflow:
                                                  TextOverflow.ellipsis),
                                        ),
                                      ]),
                                ),
                              )),
                        ),
                      ),
                    ],
                    const SectionHeader('Все треки'),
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
