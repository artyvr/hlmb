import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/i18n.dart';
import '../state/providers.dart';
import 'widgets.dart';

class PlaylistsScreen extends ConsumerWidget {
  const PlaylistsScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final library = ref.watch(libraryProvider);
    return Column(
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
          child: Wrap(
            alignment: WrapAlignment.spaceBetween,
            crossAxisAlignment: WrapCrossAlignment.center,
            spacing: 12,
            runSpacing: 8,
            children: [
              ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 280),
                child: Text('Плейлисты',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: Theme.of(context)
                        .textTheme
                        .headlineSmall
                        ?.copyWith(fontWeight: FontWeight.w700)),
              ),
              FilledButton.icon(
                onPressed: () => showCreatePlaylistDialog(context),
                icon: const Icon(Icons.add_rounded, size: 20),
                label: const Text('Новый плейлист'),
              ),
            ],
          ),
        ),
        Expanded(
          child: library.playlists.isEmpty
              ? const EmptyState(
                  'Плейлистов пока нет. Создайте плейлист, чтобы собрать любимые треки.',
                  icon: Icons.queue_music_rounded)
              : ListView.separated(
                  itemCount: library.playlists.length,
                  separatorBuilder: (_, __) =>
                      Divider(height: 1, color: Theme.of(context).dividerColor),
                  itemBuilder: (_, i) {
                    final p = library.playlists[i];
                    return ListTile(
                      leading: CoverArt(coverPath: p.coverPath, size: 52),
                      title: Text(p.name,
                          maxLines: 1, overflow: TextOverflow.ellipsis),
                      subtitle: Text(
                          '${tracksCount(p.trackCount)} · ${p.isPublic ? 'Публичный' : 'Приватный'}',
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis),
                      trailing: const Icon(Icons.chevron_right_rounded),
                      onTap: () => Navigator.of(context)
                          .pushNamed('/playlist', arguments: p),
                    );
                  },
                ),
        ),
      ],
    );
  }
}
