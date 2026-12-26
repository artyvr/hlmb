import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/models.dart';
import '../state/providers.dart';
import 'widgets.dart';

class PlaylistDetailScreen extends ConsumerStatefulWidget {
  const PlaylistDetailScreen({super.key, required this.playlistId});
  final String playlistId;

  @override
  ConsumerState<PlaylistDetailScreen> createState() =>
      _PlaylistDetailScreenState();
}

class _PlaylistDetailScreenState extends ConsumerState<PlaylistDetailScreen> {
  Playlist? _playlist;
  List<Track> _tracks = [];
  String? _error;
  bool _loading = true;
  StreamSubscription<String?>? _updatesSub;

  @override
  void initState() {
    super.initState();
    _load();
    _updatesSub = ref.read(libraryProvider).playlistUpdates.listen((id) {
      if (!mounted || _loading) return;
      if (id == null || id == widget.playlistId) _load();
    });
  }

  @override
  void dispose() {
    unawaited(_updatesSub?.cancel());
    super.dispose();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final data = await ref.read(apiProvider).playlist(widget.playlistId);
      final playlist = Playlist.fromJson(data['playlist']);
      final tracks = Json.asList(data['tracks']).map(Track.fromJson).toList();
      if (!mounted) return;
      setState(() {
        _playlist = playlist;
        _tracks = tracks;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _error = '$e');
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  Future<void> _delete() async {
    final ok = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
              title: const Text('Delete playlist?'),
              content: Text(
                  'Delete "${_playlist?.name ?? 'playlist'}"? This cannot be undone.'),
              actions: [
                TextButton(
                    onPressed: () => Navigator.of(ctx).pop(false),
                    child: const Text('Cancel')),
                FilledButton(
                    onPressed: () => Navigator.of(ctx).pop(true),
                    child: const Text('Delete')),
              ],
            ));
    if (ok != true) return;
    await ref.read(libraryProvider).deletePlaylist(widget.playlistId);
    if (mounted) Navigator.of(context).pop();
  }

  @override
  Widget build(BuildContext context) {
    final player = ref.watch(playerProvider);
    final library = ref.watch(libraryProvider);
    return Scaffold(
      appBar: AppBar(
        title: Text(_playlist?.name ?? 'Playlist'),
        actions: [
          IconButton(
              icon: const Icon(Icons.delete_outline),
              onPressed: _delete,
              tooltip: 'Delete playlist'),
        ],
      ),
      body: _loading
          ? const Center(child: CircularProgressIndicator())
          : _error != null
              ? ErrorBanner(_error!, onRetry: _load)
              : ListView(
                  children: [
                    Padding(
                      padding: const EdgeInsets.all(16),
                      child: Row(
                        children: [
                          CoverArt(
                              coverPath: _playlist?.coverPath,
                              size: 96,
                              radius: 14),
                          const SizedBox(width: 16),
                          Expanded(
                            child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(_playlist?.name ?? '',
                                      style: Theme.of(context)
                                          .textTheme
                                          .titleLarge
                                          ?.copyWith(
                                              fontWeight: FontWeight.w700)),
                                  if ((_playlist?.description ?? '').isNotEmpty)
                                    Text(_playlist!.description),
                                  Text('${_tracks.length} tracks'),
                                  const SizedBox(height: 8),
                                  Row(children: [
                                    FilledButton.icon(
                                        onPressed: _tracks.isEmpty
                                            ? null
                                            : () => library.playTrackList(
                                                _tracks, 0),
                                        icon: const Icon(Icons.play_arrow),
                                        label: const Text('Play')),
                                    const SizedBox(width: 8),
                                    OutlinedButton.icon(
                                        onPressed: _tracks.isEmpty
                                            ? null
                                            : () =>
                                                library.playShuffled(_tracks),
                                        icon: const Icon(Icons.shuffle),
                                        label: const Text('Shuffle')),
                                  ]),
                                ]),
                          ),
                        ],
                      ),
                    ),
                    const Divider(height: 1),
                    if (_tracks.isEmpty)
                      const EmptyState('This playlist is empty')
                    else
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
                            trailing: IconButton(
                              icon: const Icon(Icons.remove_circle_outline),
                              tooltip: 'Remove from playlist',
                              onPressed: () async {
                                await ref.read(apiProvider).removePlaylistTrack(
                                    widget.playlistId, entry.value.id);
                                await _load();
                              },
                            ),
                          )),
                    const SizedBox(height: 24),
                  ],
                ),
    );
  }
}
