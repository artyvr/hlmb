import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/i18n.dart';
import '../state/providers.dart';
import 'widgets.dart';

class SearchScreen extends ConsumerStatefulWidget {
  const SearchScreen({super.key});

  @override
  ConsumerState<SearchScreen> createState() => _SearchScreenState();
}

class _SearchScreenState extends ConsumerState<SearchScreen> {
  final _query = TextEditingController();
  Timer? _debounce;
  int _tab = 0;

  @override
  void dispose() {
    _debounce?.cancel();
    _query.dispose();
    super.dispose();
  }

  void _scheduleSearch(String value) {
    setState(() {});
    _debounce?.cancel();
    _debounce = Timer(const Duration(milliseconds: 300), () {
      if (mounted) ref.read(libraryProvider).search(value.trim());
    });
  }

  @override
  Widget build(BuildContext context) {
    final library = ref.watch(libraryProvider);
    final player = ref.watch(playerProvider);
    final result = library.searchResult;
    final tabs = [
      ('Треки', result.tracks.length),
      ('Альбомы', result.albums.length),
      ('Исполнители', result.artists.length),
    ];
    final hasQuery = _query.text.trim().isNotEmpty;

    return Column(
      children: [
        Padding(
          padding: const EdgeInsets.all(16),
          child: TextField(
            controller: _query,
            autofocus: false,
            maxLength: 200,
            decoration: InputDecoration(
              counterText: '',
              hintText: 'Поиск треков, альбомов, исполнителей…',
              prefixIcon: const Icon(Icons.search_rounded),
              suffixIcon: _query.text.isEmpty
                  ? null
                  : IconButton(
                      tooltip: 'Очистить поиск',
                      icon: const Icon(Icons.clear_rounded),
                      onPressed: () {
                        _debounce?.cancel();
                        _query.clear();
                        setState(() {});
                        library.search('');
                      }),
            ),
            onSubmitted: (v) {
              _debounce?.cancel();
              library.search(v.trim());
            },
            onChanged: _scheduleSearch,
          ),
        ),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16),
          child: Align(
            alignment: Alignment.centerLeft,
            child: SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: SegmentedButton<int>(
                showSelectedIcon: false,
                segments: [
                  for (var i = 0; i < tabs.length; i++)
                    ButtonSegment(
                        value: i, label: Text('${tabs[i].$1} (${tabs[i].$2})'))
                ],
                selected: {_tab},
                onSelectionChanged: (s) => setState(() => _tab = s.first),
              ),
            ),
          ),
        ),
        const SizedBox(height: 8),
        Expanded(
          child: !hasQuery
              ? const EmptyState(
                  'Введите запрос, чтобы найти музыку в вашей медиатеке.',
                  icon: Icons.search_rounded)
              : _tab == 0
                  ? (result.tracks.isEmpty
                      ? const EmptyState('Треки не найдены')
                      : ListView.builder(
                          itemCount: result.tracks.length,
                          itemBuilder: (_, i) => TrackTile(
                            track: result.tracks[i],
                            onPlay: () =>
                                library.playTrackList(result.tracks, i),
                            onFavorite: () => library.toggleFavorite(
                                'track', result.tracks[i].id),
                            isFavorite: library.favoriteTracks
                                .contains(result.tracks[i].id),
                            onAddToPlaylist: () => showAddToPlaylistDialog(
                                context, track: result.tracks[i]),
                            isCurrent:
                                player.current?.id == result.tracks[i].id,
                            isPlaying: player.playing,
                          ),
                        ))
                  : _tab == 1
                      ? (result.albums.isEmpty
                          ? const EmptyState('Альбомы не найдены')
                          : ListView.separated(
                              itemCount: result.albums.length,
                              separatorBuilder: (_, __) => Divider(
                                  height: 1,
                                  color: Theme.of(context).dividerColor),
                              itemBuilder: (_, i) => ListTile(
                                leading: CoverArt(
                                    coverPath: result.albums[i].coverPath,
                                    size: 52),
                                title: Text(result.albums[i].title,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis),
                                subtitle: Text(
                                    '${result.albums[i].albumArtist} · ${tracksCount(result.albums[i].trackCount)}',
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis),
                                onTap: () => Navigator.of(context).pushNamed(
                                    '/album',
                                    arguments: result.albums[i]),
                              ),
                            ))
                      : (result.artists.isEmpty
                          ? const EmptyState('Исполнители не найдены')
                          : ListView.separated(
                              itemCount: result.artists.length,
                              separatorBuilder: (_, __) => Divider(
                                  height: 1,
                                  color: Theme.of(context).dividerColor),
                              itemBuilder: (_, i) => ListTile(
                                leading: CoverArt(
                                    coverPath: result.artists[i].coverPath,
                                    size: 52,
                                    radius: 26),
                                title: Text(result.artists[i].name,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis),
                                subtitle: Text(
                                    '${albumsCount(result.artists[i].albumCount)} · ${tracksCount(result.artists[i].trackCount)}',
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis),
                                onTap: () => Navigator.of(context).pushNamed(
                                    '/artist',
                                    arguments: result.artists[i]),
                              ),
                            )),
        ),
      ],
    );
  }
}
