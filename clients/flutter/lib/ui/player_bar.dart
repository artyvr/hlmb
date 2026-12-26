import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';
import 'widgets.dart';

class PlayerBar extends ConsumerWidget {
  const PlayerBar({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final player = ref.watch(playerProvider);
    final track = player.current;
    if (track == null) return const SizedBox.shrink();
    final scheme = Theme.of(context).colorScheme;
    return Material(
      color: scheme.surfaceContainerHigh,
      child: SafeArea(
        top: false,
        child: InkWell(
          onTap: () => Navigator.of(context).pushNamed('/now-playing'),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(12, 8, 8, 8),
            child: Row(
              children: [
                CoverArt(coverPath: track.coverPath, size: 48),
                const SizedBox(width: 12),
                Expanded(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(track.displayTitle(),
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: const TextStyle(fontWeight: FontWeight.w600)),
                      Text(track.subtitle(),
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style:
                              TextStyle(color: scheme.outline, fontSize: 12)),
                      const SizedBox(height: 4),
                      LinearProgressIndicator(
                        value: player.duration == null ||
                                player.duration!.inMilliseconds == 0
                            ? 0
                            : (player.position.inMilliseconds /
                                    player.duration!.inMilliseconds)
                                .clamp(0.0, 1.0),
                        minHeight: 3,
                        borderRadius: BorderRadius.circular(2),
                      ),
                    ],
                  ),
                ),
                IconButton(
                    onPressed: player.previous,
                    icon: const Icon(Icons.skip_previous)),
                IconButton(
                  onPressed: player.togglePlayPause,
                  icon: Icon(player.playing
                      ? Icons.pause_circle_filled
                      : Icons.play_circle_filled),
                  iconSize: 34,
                  color: scheme.primary,
                ),
                IconButton(
                    onPressed: player.next, icon: const Icon(Icons.skip_next)),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
