import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/models.dart';
import '../state/providers.dart';

class CoverArt extends ConsumerWidget {
  const CoverArt({super.key, this.coverPath, this.size = 48, this.radius = 8});

  final String? coverPath;
  final double size;
  final double radius;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final url = ref.watch(configProvider).coverUrl(coverPath);
    return ClipRRect(
      borderRadius: BorderRadius.circular(radius),
      child: Container(
        width: size,
        height: size,
        color: Theme.of(context).colorScheme.surfaceContainerHighest,
        child: coverPath == null || coverPath!.isEmpty
            ? Icon(Icons.album,
                size: size * 0.45, color: Theme.of(context).colorScheme.primary)
            : Image.network(
                url,
                fit: BoxFit.cover,
                errorBuilder: (_, __, ___) =>
                    Icon(Icons.album, size: size * 0.45),
              ),
      ),
    );
  }
}

class SectionHeader extends StatelessWidget {
  const SectionHeader(this.title, {super.key, this.action});

  final String title;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 20, 16, 8),
      child: Row(
        children: [
          Expanded(
            child: Text(title,
                style: Theme.of(context)
                    .textTheme
                    .titleLarge
                    ?.copyWith(fontWeight: FontWeight.w700)),
          ),
          if (action != null) action!,
        ],
      ),
    );
  }
}

class EmptyState extends StatelessWidget {
  const EmptyState(this.message, {super.key, this.icon = Icons.music_note});

  final String message;
  final IconData icon;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.all(32),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(icon, size: 40, color: Theme.of(context).colorScheme.outline),
          const SizedBox(height: 12),
          Text(message,
              textAlign: TextAlign.center,
              style: Theme.of(context).textTheme.bodyMedium),
        ],
      ),
    );
  }
}

class ErrorBanner extends StatelessWidget {
  const ErrorBanner(this.message, {super.key, this.onRetry});

  final String message;
  final VoidCallback? onRetry;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.all(16),
      child: Material(
        color: Theme.of(context).colorScheme.errorContainer,
        borderRadius: BorderRadius.circular(12),
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Row(
            children: [
              Icon(Icons.error_outline,
                  color: Theme.of(context).colorScheme.onErrorContainer),
              const SizedBox(width: 10),
              Expanded(
                  child: Text(message,
                      style: TextStyle(
                          color:
                              Theme.of(context).colorScheme.onErrorContainer))),
              if (onRetry != null)
                TextButton(onPressed: onRetry, child: const Text('Retry')),
            ],
          ),
        ),
      ),
    );
  }
}

class TrackTile extends StatelessWidget {
  const TrackTile({
    super.key,
    required this.track,
    required this.onPlay,
    this.onFavorite,
    this.isFavorite = false,
    this.onAddToPlaylist,
    this.isCurrent = false,
    this.isPlaying = false,
    this.trailing,
  });

  final Track track;
  final VoidCallback onPlay;
  final VoidCallback? onFavorite;
  final bool isFavorite;
  final VoidCallback? onAddToPlaylist;
  final bool isCurrent;
  final bool isPlaying;
  final Widget? trailing;

  @override
  Widget build(BuildContext context) {
    final color = isCurrent ? Theme.of(context).colorScheme.primary : null;
    return ListTile(
      contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
      leading: Stack(
        alignment: Alignment.center,
        children: [
          CoverArt(coverPath: track.coverPath, size: 48),
          if (isCurrent && isPlaying)
            Container(
              width: 48,
              height: 48,
              color: Colors.black45,
              child: const Icon(Icons.equalizer, color: Colors.white, size: 22),
            ),
        ],
      ),
      title: Text(
        track.displayTitle(),
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: TextStyle(
            color: color,
            fontWeight: isCurrent ? FontWeight.w700 : FontWeight.w500),
      ),
      subtitle:
          Text(track.subtitle(), maxLines: 1, overflow: TextOverflow.ellipsis),
      onTap: onPlay,
      trailing: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (onFavorite != null)
            IconButton(
              tooltip:
                  isFavorite ? 'Remove from favorites' : 'Add to favorites',
              icon: Icon(isFavorite ? Icons.favorite : Icons.favorite_border,
                  color: isFavorite
                      ? Theme.of(context).colorScheme.primary
                      : null),
              onPressed: onFavorite,
            ),
          if (onAddToPlaylist != null)
            IconButton(
              tooltip: 'Add to playlist',
              icon: const Icon(Icons.playlist_add),
              onPressed: onAddToPlaylist,
            ),
          if (trailing != null) trailing!,
          Text(formatDuration(track.durationMs)),
        ],
      ),
    );
  }
}
