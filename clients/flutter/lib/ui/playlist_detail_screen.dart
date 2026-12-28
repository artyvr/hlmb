import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/api_client.dart';
import '../core/i18n.dart';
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
      setState(
          () => _error = userErrorText(e, 'Не удалось загрузить плейлист'));
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  Future<void> _delete() async {
    final name = _playlist?.name ?? 'плейлист';
    final ok = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
              title: const Text('Удалить плейлист?'),
              content: Text('Удалить плейлист «$name»? Это действие нельзя отменить.'),
              actions: [
                TextButton(
                    onPressed: () => Navigator.of(ctx).pop(false),
                    child: const Text('Отмена')),
                FilledButton(
                    onPressed: () => Navigator.of(ctx).pop(true),
                    child: const Text('Удалить')),
              ],
            ));
    if (ok != true || !mounted) return;
    try {
      await ref.read(libraryProvider).deletePlaylist(widget.playlistId);
      if (mounted) Navigator.of(context).pop();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(
            content: Text(userErrorText(e, 'Не удалось удалить плейлист'))));
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final player = ref.watch(playerProvider);
    final library = ref.watch(libraryProvider);
    final scheme = Theme.of(context).colorScheme;
    final ownerId = _playlist?.ownerId;
    final meId = ref.watch(authProvider).user?.id;
    final isOwner = ownerId != null && meId != null && ownerId == meId;

    return Scaffold(
      appBar: AppBar(
        title: Text(_playlist?.name ?? 'Плейлист',
            maxLines: 1, overflow: TextOverflow.ellipsis),
        actions: [
          if (isOwner)
            IconButton(
                icon: const Icon(Icons.delete_outline_rounded),
                onPressed: _delete,
                tooltip: 'Удалить плейлист'),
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
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          _playlist?.coverPath != null &&
                                  _playlist!.coverPath!.isNotEmpty
                              ? CoverArt(
                                  coverPath: _playlist?.coverPath,
                                  size: 96,
                                  radius: 14)
                              : Container(
                                  width: 96,
                                  height: 96,
                                  decoration: BoxDecoration(
                                    color: scheme.primary
                                        .withValues(alpha: 0.14),
                                    borderRadius: BorderRadius.circular(14),
                                  ),
                                  child: Icon(Icons.queue_music_rounded,
                                      size: 48, color: scheme.primary),
                                ),
                          const SizedBox(width: 16),
                          Expanded(
                            child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(_playlist?.name ?? '',
                                      maxLines: 3,
                                      overflow: TextOverflow.ellipsis,
                                      style: Theme.of(context)
                                          .textTheme
                                          .titleLarge
                                          ?.copyWith(
                                              fontWeight: FontWeight.w700)),
                                  if ((_playlist?.description ?? '')
                                      .isNotEmpty)
                                    Padding(
                                      padding: const EdgeInsets.only(top: 2),
                                      child: Text(_playlist!.description,
                                          maxLines: 3,
                                          overflow: TextOverflow.ellipsis,
                                          style: TextStyle(
                                              color: scheme.outline)),
                                    ),
                                  Text(
                                      tracksCount(_tracks.length),
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                      style:
                                          TextStyle(color: scheme.outline)),
                                  const SizedBox(height: 8),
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
                                ]),
                          ),
                        ],
                      ),
                    ),
                    Divider(height: 1, color: Theme.of(context).dividerColor),
                    if (_tracks.isEmpty)
                      const EmptyState('В этом плейлисте пока нет треков')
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
                            trailing: isOwner
                                ? compactIconButton(
                                    icon: Icons.remove_circle_outline_rounded,
                                    tooltip:
                                        'Удалить ${entry.value.displayTitle()}',
                                    onPressed: () async {
                                      try {
                                        await ref
                                            .read(apiProvider)
                                            .removePlaylistTrack(
                                                widget.playlistId,
                                                entry.value.id);
                                        if (mounted) {
                                          setState(() {
                                            _tracks = [
                                              for (final t in _tracks)
                                                if (t.id != entry.value.id) t
                                            ];
                                          });
                                        }
                                      } catch (e) {
                                        if (context.mounted) {
                                          ScaffoldMessenger.of(context)
                                              .showSnackBar(SnackBar(
                                                  content: Text(userErrorText(
                                                      e,
                                                      'Не удалось удалить трек из плейлиста'))));
                                        }
                                      }
                                    },
                                  )
                                : null,
                          )),
                    const SizedBox(height: 24),
                  ],
                ),
    );
  }
}
