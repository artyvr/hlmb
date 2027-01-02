import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../config.dart';
import '../core/api_client.dart';
import '../core/i18n.dart';
import '../core/models.dart';
import '../state/library_controller.dart';
import '../state/providers.dart';
import 'theme.dart';

/// Vector brand mark matching `web/public/favicon.svg` and `<LogoMark>`:
/// mauve→blue rounded square with Catppuccin base equalizer bars.
class MusicBoxLogo extends StatelessWidget {
  const MusicBoxLogo({super.key, this.size = 40});

  final double size;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: size,
      height: size,
      child: CustomPaint(painter: _LogoMarkPainter()),
    );
  }
}

class _LogoMarkPainter extends CustomPainter {
  @override
  void paint(Canvas canvas, Size size) {
    final scale = size.width / 64.0;
    canvas.save();
    canvas.scale(scale);

    final bgRect = RRect.fromRectAndRadius(
        const Rect.fromLTWH(2, 2, 60, 60), const Radius.circular(16));
    canvas.drawRRect(bgRect, Paint()..color = mochaPalette.mantle);

    final gradRect = RRect.fromRectAndRadius(
        const Rect.fromLTWH(3, 3, 58, 58), const Radius.circular(15));
    final gradPaint = Paint()
      ..shader = const LinearGradient(
        colors: [Color(0xFFCBA6F7), Color(0xFF89B4FA)],
        begin: Alignment.topLeft,
        end: Alignment.bottomRight,
      ).createShader(const Rect.fromLTWH(3, 3, 58, 58));
    canvas.drawRRect(gradRect, gradPaint);

    final bars = [
      RRect.fromRectAndRadius(const Rect.fromLTWH(13, 25, 5, 14), const Radius.circular(2.5)),
      RRect.fromRectAndRadius(const Rect.fromLTWH(21, 16, 5, 32), const Radius.circular(2.5)),
      RRect.fromRectAndRadius(const Rect.fromLTWH(29, 22, 5, 20), const Radius.circular(2.5)),
      RRect.fromRectAndRadius(const Rect.fromLTWH(37, 12, 5, 40), const Radius.circular(2.5)),
      RRect.fromRectAndRadius(const Rect.fromLTWH(45, 25, 5, 14), const Radius.circular(2.5)),
    ];
    final barPaint = Paint()..color = const Color(0xFF1E1E2E);
    for (final r in bars) {
      canvas.drawRRect(r, barPaint);
    }
    canvas.restore();
  }

  @override
  bool shouldRepaint(covariant CustomPainter oldDelegate) => false;
}

class CoverArt extends ConsumerWidget {
  const CoverArt(
      {super.key, this.coverPath, this.size = 48, this.radius = 8, this.round = false});

  final String? coverPath;
  final double size;
  final double radius;
  final bool round;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final dpr = MediaQuery.devicePixelRatioOf(context);
    final url = ref.watch(configProvider).coverUrl(
          coverPath,
          size: AppConfig.coverSizeFor(size, dpr),
        );
    final br = round ? BorderRadius.circular(size) : BorderRadius.circular(radius);
    final placeholder = Container(
      width: size,
      height: size,
      color: Theme.of(context).colorScheme.surfaceContainerHigh,
      alignment: Alignment.center,
      child: Icon(Icons.music_note_rounded,
          size: size * 0.45, color: Theme.of(context).colorScheme.primary),
    );
    return ClipRRect(
      borderRadius: br,
      child: SizedBox(
        width: size,
        height: size,
        child: coverPath == null || coverPath!.isEmpty
            ? placeholder
            : Image.network(
                url,
                fit: BoxFit.cover,
                cacheWidth: (size * (dpr > 0 ? dpr : 1)).clamp(48.0, 1024.0).round(),
                errorBuilder: (_, __, ___) => placeholder,
                loadingBuilder: (context, child, progress) =>
                    progress == null ? child : placeholder,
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
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: Theme.of(context)
                    .textTheme
                    .titleLarge
                    ?.copyWith(fontWeight: FontWeight.w700)),
          ),
          if (action != null) ...[
            const SizedBox(width: 8),
            action!,
          ],
        ],
      ),
    );
  }
}

class EmptyState extends StatelessWidget {
  const EmptyState(this.message, {super.key, this.icon = Icons.music_note_rounded});

  final String message;
  final IconData icon;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Center(
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(32),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Container(
              width: 72,
              height: 72,
              decoration: BoxDecoration(
                color: scheme.primary.withValues(alpha: 0.12),
                shape: BoxShape.circle,
              ),
              child: Icon(icon, size: 34, color: scheme.primary),
            ),
            const SizedBox(height: 14),
            Text(message,
                textAlign: TextAlign.center,
                softWrap: true,
                style: Theme.of(context)
                    .textTheme
                    .bodyMedium
                    ?.copyWith(color: scheme.outline, height: 1.4)),
          ],
        ),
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
    final scheme = Theme.of(context).colorScheme;
    return Padding(
      padding: const EdgeInsets.all(12),
      child: Material(
        color: scheme.errorContainer,
        borderRadius: BorderRadius.circular(12),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Padding(
                padding: const EdgeInsets.only(top: 10),
                child: Icon(Icons.error_outline_rounded,
                    size: 20, color: scheme.onErrorContainer),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 10),
                  child: Text(message,
                      softWrap: true,
                      style: TextStyle(color: scheme.onErrorContainer)),
                ),
              ),
              if (onRetry != null) ...[
                const SizedBox(width: 6),
                TextButton(
                  onPressed: onRetry,
                  child: const Text('Повторить'),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}

/// Compact, overflow-safe icon button (36px tap target inside fixed 36px slot).
Widget compactIconButton({
  required IconData icon,
  required String tooltip,
  required VoidCallback? onPressed,
  Color? color,
  double iconSize = 19,
}) {
  return Tooltip(
    message: tooltip,
    child: IconButton(
      onPressed: onPressed,
      tooltip: tooltip,
      iconSize: iconSize,
      color: color,
      padding: EdgeInsets.zero,
      visualDensity: VisualDensity.compact,
      constraints: const BoxConstraints.tightFor(width: 36, height: 38),
      icon: Icon(icon),
    ),
  );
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
    this.showAlbum = true,
  });

  final Track track;
  final VoidCallback onPlay;
  final VoidCallback? onFavorite;
  final bool isFavorite;
  final VoidCallback? onAddToPlaylist;
  final bool isCurrent;
  final bool isPlaying;
  final Widget? trailing;
  final bool showAlbum;

  @override
  Widget build(BuildContext context) {
    final colorScheme = Theme.of(context).colorScheme;
    final color = isCurrent ? colorScheme.primary : colorScheme.onSurface;
    final title = track.displayTitle();
    final sub = track.subtitle();

    return ListTile(
      contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
      leading: InkWell(
        borderRadius: BorderRadius.circular(8),
        onTap: onPlay,
        child: Tooltip(
          message: 'Слушать $title',
          child: Stack(
            alignment: Alignment.center,
            children: [
              CoverArt(coverPath: track.coverPath, size: 48),
              if (isCurrent)
                Container(
                  width: 48,
                  height: 48,
                  decoration: BoxDecoration(
                    color: Colors.black.withValues(alpha: 0.45),
                    borderRadius: BorderRadius.circular(8),
                  ),
                  child: Icon(
                      isPlaying ? Icons.equalizer_rounded : Icons.play_arrow_rounded,
                      color: colorScheme.primary,
                      size: 22),
                ),
            ],
          ),
        ),
      ),
      title: Tooltip(
        message: title,
        child: Text(
          title,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: TextStyle(
              color: color,
              fontWeight: isCurrent ? FontWeight.w700 : FontWeight.w600),
        ),
      ),
      subtitle: sub.isEmpty
          ? null
          : Tooltip(
              message: sub,
              child: Text(sub,
                  maxLines: 1, overflow: TextOverflow.ellipsis),
            ),
      onTap: onPlay,
      trailing: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (onFavorite != null)
            compactIconButton(
              tooltip: isFavorite ? 'Убрать из избранного' : 'В избранное',
              icon: isFavorite
                  ? Icons.favorite_rounded
                  : Icons.favorite_border_rounded,
              color: isFavorite ? colorScheme.primary : null,
              onPressed: onFavorite,
            ),
          if (onAddToPlaylist != null)
            compactIconButton(
              tooltip: 'В плейлист',
              icon: Icons.playlist_add_rounded,
              onPressed: onAddToPlaylist,
            ),
          if (trailing != null) trailing!,
          const SizedBox(width: 2),
          SizedBox(
            width: 38,
            child: Text(
              track.durationMs > 0 ? formatDuration(track.durationMs) : '',
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              textAlign: TextAlign.right,
              style: TextStyle(fontSize: 12, color: colorScheme.outline),
            ),
          ),
        ],
      ),
    );
  }
}

/// Shows a modal «Добавить в плейлист» dialog (mirrors the web modal instead of
/// an unscrollable inline menu), lists playlists with track counts, lets the
/// user create a playlist inline, and reports Russian snackbars.
Future<void> showAddToPlaylistDialog(
  BuildContext context, {
  required Track track,
}) async {
  final container = ProviderScope.containerOf(context, listen: false);
  final library = container.read(libraryProvider);

  final picked = await showDialog<Playlist>(
    context: context,
    builder: (ctx) => _AddToPlaylistDialog(track: track, library: library),
  );

  if (picked == null || !context.mounted) return;
  try {
    await container
        .read(apiProvider)
        .addPlaylistTrack(picked.id, track.id);
    if (context.mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('Добавлено в плейлист «${picked.name}»')),
      );
    }
  } catch (e) {
    if (context.mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(userErrorText(e, 'Не удалось добавить трек в плейлист'))),
      );
    }
  }
}

class _AddToPlaylistDialog extends StatefulWidget {
  const _AddToPlaylistDialog({required this.track, required this.library});

  final Track track;
  final LibraryController library;

  @override
  State<_AddToPlaylistDialog> createState() => _AddToPlaylistDialogState();
}

class _AddToPlaylistDialogState extends State<_AddToPlaylistDialog> {
  late List<Playlist> _playlists = List<Playlist>.from(widget.library.playlists);

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return AlertDialog(
      title: const Text('Добавить в плейлист'),
      content: SizedBox(
        width: 380,
        child: ConstrainedBox(
          constraints: BoxConstraints(
              maxHeight: MediaQuery.sizeOf(context).height * 0.55),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                widget.track.displayTitle(),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(color: scheme.outline, fontSize: 13),
              ),
              const SizedBox(height: 10),
              if (_playlists.isEmpty)
                const Padding(
                  padding: EdgeInsets.symmetric(vertical: 16),
                  child: Text(
                    'Плейлистов пока нет. Создайте плейлист прямо здесь или во вкладке «Плейлисты».',
                    softWrap: true,
                  ),
                )
              else
                Flexible(
                  child: ListView.builder(
                    shrinkWrap: true,
                    itemCount: _playlists.length,
                    itemBuilder: (_, i) {
                      final p = _playlists[i];
                      return ListTile(
                        contentPadding: EdgeInsets.zero,
                        leading: Icon(Icons.queue_music_rounded,
                            color: scheme.primary),
                        title: Text(p.name,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis),
                        subtitle: Text(tracksCount(p.trackCount),
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                                fontSize: 12, color: scheme.outline)),
                        onTap: () => Navigator.of(context).pop(p),
                      );
                    },
                  ),
                ),
            ],
          ),
        ),
      ),
      actionsOverflowButtonSpacing: 8,
      actions: [
        TextButton.icon(
          onPressed: () async {
            final created = await _createInline(context);
            if (created != null && mounted) {
              Navigator.of(context).pop(created);
            }
          },
          icon: const Icon(Icons.add_rounded, size: 18),
          label: const Text('Создать плейлист'),
        ),
        TextButton(
          onPressed: () => Navigator.of(context).pop(),
          child: const Text('Закрыть'),
        ),
      ],
    );
  }

  Future<Playlist?> _createInline(BuildContext context) async {
    final created = await showCreatePlaylistDialog(context, showSuccessSnack: false);
    if (created != null) {
      setState(() => _playlists = [..._playlists, created]);
    }
    return created;
  }
}

/// Modal «Новый плейлист» dialog with name, description and visibility.
Future<Playlist?> showCreatePlaylistDialog(BuildContext context,
    {bool showSuccessSnack = true}) async {
  final created = await showDialog<Playlist>(
    context: context,
    builder: (ctx) => const _CreatePlaylistFormDialog(),
  );
  if (created == null || !context.mounted || !showSuccessSnack) return created;
  ScaffoldMessenger.of(context).showSnackBar(
    const SnackBar(content: Text('Плейлист создан')),
  );
  return created;
}

class _CreatePlaylistFormDialog extends StatefulWidget {
  const _CreatePlaylistFormDialog();

  @override
  State<_CreatePlaylistFormDialog> createState() =>
      _CreatePlaylistFormDialogState();
}

class _CreatePlaylistFormDialogState
    extends State<_CreatePlaylistFormDialog> {
  final _name = TextEditingController();
  final _desc = TextEditingController();
  bool _isPublic = false;
  bool _busy = false;
  String? _error;

  @override
  void dispose() {
    _name.dispose();
    _desc.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    final name = _name.text.trim();
    if (name.isEmpty) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final p = await ProviderScope.containerOf(context, listen: false)
          .read(libraryProvider)
          .createPlaylist(name,
              description: _desc.text.trim().isEmpty ? null : _desc.text.trim(),
              isPublic: _isPublic);
      if (mounted) Navigator.of(context).pop(p);
    } catch (e) {
      if (mounted) {
        setState(() {
          _busy = false;
          _error = userErrorText(e, 'Не удалось создать плейлист');
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: const Text('Новый плейлист'),
      content: SingleChildScrollView(
        child: SizedBox(
          width: 380,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              TextField(
                controller: _name,
                autofocus: true,
                maxLength: 200,
                decoration: const InputDecoration(labelText: 'Название'),
                onSubmitted: (_) => _submit(),
              ),
              const SizedBox(height: 10),
              TextField(
                controller: _desc,
                maxLength: 2000,
                decoration: const InputDecoration(labelText: 'Описание'),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                dense: true,
                title: const Text('Публичный'),
                subtitle: const Text('Виден другим пользователям сервера'),
                value: _isPublic,
                onChanged: (v) => setState(() => _isPublic = v),
              ),
              if (_error != null)
                Padding(
                  padding: const EdgeInsets.only(top: 8),
                  child: Text(_error!,
                      style: TextStyle(color: Theme.of(context).colorScheme.error)),
                ),
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: _busy ? null : () => Navigator.of(context).pop(),
          child: const Text('Отмена'),
        ),
        FilledButton(
          onPressed: _busy ? null : _submit,
          child: Text(_busy ? 'Создание…' : 'Создать'),
        ),
      ],
    );
  }
}
