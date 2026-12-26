import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';
import 'widgets.dart';

class SearchScreen extends ConsumerStatefulWidget {
  const SearchScreen({super.key});

  @override
  ConsumerState<SearchScreen> createState() => _SearchScreenState();
}

class _SearchScreenState extends ConsumerState<SearchScreen> {
  final _query = TextEditingController();
  int _tab = 0;

  @override
  void dispose() {
    _query.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final library = ref.watch(libraryProvider);
    final player = ref.watch(playerProvider);
    final result = library.searchResult;
    final tabs = [
      ('Tracks', result.tracks.length),
      ('Albums', result.albums.length),
      ('Artists', result.artists.length),
    ];
    return Column(
      children: [
        Padding(
          padding: const EdgeInsets.all(16),
          child: TextField(
            controller: _query,
            autofocus: false,
            decoration: InputDecoration(
              hintText: 'Search tracks, albums, artists...',
              prefixIcon: const Icon(Icons.search),
              suffixIcon: _query.text.isEmpty
                  ? null
                  : IconButton(
                      icon: const Icon(Icons.clear),
                      onPressed: () {
                        _query.clear();
                        library.search('');
                      }),
            ),
            onSubmitted: library.search,
            onChanged: (v) => setState(() {}),
          ),
        ),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16),
          child: SegmentedButton<int>(
            segments: [
              for (var i = 0; i < tabs.length; i++)
                ButtonSegment(
                    value: i, label: Text('${tabs[i].$1} (${tabs[i].$2})'))
            ],
            selected: {_tab},
            onSelectionChanged: (s) => setState(() => _tab = s.first),
          ),
        ),
        const SizedBox(height: 8),
        Expanded(
          child: _tab == 0
              ? (result.tracks.isEmpty
                  ? const EmptyState('No matching tracks')
                  : ListView.builder(
                      itemCount: result.tracks.length,
                      itemBuilder: (_, i) => TrackTile(
                        track: result.tracks[i],
                        onPlay: () => library.playTrackList(result.tracks, i),
                        onFavorite: () => library.toggleFavorite(
                            'track', result.tracks[i].id),
                        isFavorite: library.favoriteTracks
                            .contains(result.tracks[i].id),
                        isCurrent: player.current?.id == result.tracks[i].id,
                        isPlaying: player.playing,
                      ),
                    ))
              : _tab == 1
                  ? (result.albums.isEmpty
                      ? const EmptyState('No matching albums')
                      : ListView.separated(
                          itemCount: result.albums.length,
                          separatorBuilder: (_, __) => const Divider(height: 1),
                          itemBuilder: (_, i) => ListTile(
                            leading: CoverArt(
                                coverPath: result.albums[i].coverPath,
                                size: 52),
                            title: Text(result.albums[i].title),
                            subtitle: Text(result.albums[i].albumArtist),
                            onTap: () => Navigator.of(context).pushNamed(
                                '/album',
                                arguments: result.albums[i]),
                          ),
                        ))
                  : (result.artists.isEmpty
                      ? const EmptyState('No matching artists')
                      : ListView.separated(
                          itemCount: result.artists.length,
                          separatorBuilder: (_, __) => const Divider(height: 1),
                          itemBuilder: (_, i) => ListTile(
                            leading: CoverArt(
                                coverPath: result.artists[i].coverPath,
                                size: 52),
                            title: Text(result.artists[i].name),
                            subtitle: Text(
                                '${result.artists[i].albumCount} albums · ${result.artists[i].trackCount} tracks'),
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
