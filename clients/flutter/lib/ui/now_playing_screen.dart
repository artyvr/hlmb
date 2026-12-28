import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/api_client.dart';
import '../core/eq_controller.dart';
import '../core/i18n.dart';
import '../core/models.dart';
import '../state/providers.dart';
import 'widgets.dart';

class NowPlayingScreen extends ConsumerStatefulWidget {
  const NowPlayingScreen({super.key});

  @override
  ConsumerState<NowPlayingScreen> createState() => _NowPlayingScreenState();
}

class _NowPlayingScreenState extends ConsumerState<NowPlayingScreen>
    with SingleTickerProviderStateMixin {
  late final TabController _tabs = TabController(length: 3, vsync: this);

  @override
  void dispose() {
    _tabs.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final player = ref.watch(playerProvider);
    final track = player.current;
    return Scaffold(
      appBar: AppBar(
        title: const Text('Сейчас играет'),
        bottom: TabBar(controller: _tabs, tabs: const [
          Tab(text: 'Плеер'),
          Tab(text: 'Текст'),
          Tab(text: 'Эквалайзер'),
        ]),
      ),
      body: track == null
          ? const EmptyState('Сейчас ничего не играет')
          : TabBarView(
              controller: _tabs,
              children: [
                _PlayerTab(track: track),
                _LyricsTab(track: track),
                const _EqTab(),
              ],
            ),
      bottomNavigationBar: track == null
          ? null
          : SafeArea(
              top: false,
              child: Padding(
                padding: const EdgeInsets.fromLTRB(16, 4, 16, 10),
                child: Text(
                  player.error ??
                      (player.buffering
                          ? 'Буферизация…'
                          : (player.transcode == null &&
                                  !player.usingFallbackTranscode
                              ? 'Поток оригинала через MusicBox'
                              : (player.usingFallbackTranscode &&
                                      player.transcode == null
                                  ? 'Оригинал недоступен — играет перекодирование MP3'
                                  : 'Поток с перекодированием: ${player.transcode?.toUpperCase()}${player.bitrate != null && player.transcode != 'flac' ? ' (${player.bitrate})' : ''}'))),
                  textAlign: TextAlign.center,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                      fontSize: 12,
                      color: player.error != null
                          ? Theme.of(context).colorScheme.error
                          : Theme.of(context).colorScheme.outline),
                ),
              ),
            ),
    );
  }
}

class _PlayerTab extends ConsumerWidget {
  const _PlayerTab({required this.track});
  final Track track;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final player = ref.watch(playerProvider);
    final duration =
        player.duration ?? Duration(milliseconds: track.durationMs);
    final maxMs =
        duration.inMilliseconds <= 0 ? 1.0 : duration.inMilliseconds.toDouble();
    final value =
        player.position.inMilliseconds.clamp(0, maxMs.toInt()).toDouble();
    final scheme = Theme.of(context).colorScheme;
    final isFav =
        ref.watch(libraryProvider).favoriteTracks.contains(track.id);

    return ListView(
      padding: const EdgeInsets.all(20),
      children: [
        LayoutBuilder(builder: (context, c) {
          final cover = c.maxWidth.clamp(140.0, 250.0);
          return Center(
              child: CoverArt(
                  coverPath: track.coverPath,
                  size: cover,
                  radius: 18));
        }),
        const SizedBox(height: 18),
        Tooltip(
          message: track.displayTitle(),
          child: Text(track.displayTitle(),
              textAlign: TextAlign.center,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: Theme.of(context)
                  .textTheme
                  .headlineSmall
                  ?.copyWith(fontWeight: FontWeight.w700)),
        ),
        const SizedBox(height: 4),
        Tooltip(
          message: track.subtitle(),
          child: Text(track.subtitle(),
              textAlign: TextAlign.center,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(color: scheme.outline)),
        ),
        const SizedBox(height: 14),
        Tooltip(
          message: 'Перемотка',
          child: Slider(
            value: value,
            max: maxMs,
            onChanged: (v) =>
                ref.read(playerProvider).seek(Duration(milliseconds: v.toInt())),
          ),
        ),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 8),
          child: Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              Text(formatDuration(player.position.inMilliseconds)),
              Text(formatDuration(duration.inMilliseconds)),
            ],
          ),
        ),
        Wrap(
          alignment: WrapAlignment.center,
          crossAxisAlignment: WrapCrossAlignment.center,
          spacing: 6,
          children: [
            compactIconButton(
              tooltip: 'Перемешать',
              icon: Icons.shuffle_rounded,
              iconSize: 21,
              color: player.shuffleEnabled ? scheme.primary : null,
              onPressed: () => player.setShuffle(!player.shuffleEnabled),
            ),
            compactIconButton(
              tooltip: 'Предыдущий трек',
              icon: Icons.skip_previous_rounded,
              iconSize: 28,
              onPressed: player.previous,
            ),
            Tooltip(
              message: player.playing ? 'Пауза' : 'Воспроизвести',
              child: FilledButton(
                onPressed: player.togglePlayPause,
                style: FilledButton.styleFrom(
                    shape: const CircleBorder(),
                    minimumSize: Size.zero,
                    padding: const EdgeInsets.all(14)),
                child: Icon(
                    player.playing
                        ? Icons.pause_rounded
                        : Icons.play_arrow_rounded,
                    size: 32),
              ),
            ),
            compactIconButton(
              tooltip: 'Следующий трек',
              icon: Icons.skip_next_rounded,
              iconSize: 28,
              onPressed: player.next,
            ),
            compactIconButton(
              tooltip:
                  'Режим повтора: ${repeatModeLabel(repeatOne: player.repeatOne, repeatAll: player.repeatAll)}',
              icon: player.repeatOne ? Icons.repeat_one_rounded : Icons.repeat_rounded,
              iconSize: 21,
              color: (player.repeatOne || player.repeatAll) ? scheme.primary : null,
              onPressed: player.cycleRepeat,
            ),
          ],
        ),
        const SizedBox(height: 8),
        Row(
          children: [
            const Icon(Icons.volume_down_rounded),
            Expanded(
              child: Semantics(
                label: 'Громкость',
                slider: true,
                child: Slider(
                    value: player.volume, onChanged: (v) => player.setVolume(v)),
              ),
            ),
            const Icon(Icons.volume_up_rounded),
          ],
        ),
        const SizedBox(height: 8),
        Row(
          crossAxisAlignment: CrossAxisAlignment.center,
          children: [
            Expanded(
              child: DropdownButtonFormField<String>(
                key: ValueKey('quality-${player.transcode ?? 'original'}'),
                initialValue: player.transcode ?? 'original',
                isExpanded: true,
                decoration: const InputDecoration(labelText: 'Качество'),
                items: const [
                  DropdownMenuItem(
                      value: 'original',
                      child: Text('Оригинал',
                          maxLines: 1, overflow: TextOverflow.ellipsis)),
                  DropdownMenuItem(
                      value: 'mp3',
                      child: Text('MP3 192k',
                          maxLines: 1, overflow: TextOverflow.ellipsis)),
                  DropdownMenuItem(
                      value: 'aac',
                      child: Text('AAC 192k',
                          maxLines: 1, overflow: TextOverflow.ellipsis)),
                  DropdownMenuItem(
                      value: 'opus',
                      child: Text('Opus 192k',
                          maxLines: 1, overflow: TextOverflow.ellipsis)),
                  DropdownMenuItem(
                      value: 'flac',
                      child: Text('FLAC (без потерь)',
                          maxLines: 1, overflow: TextOverflow.ellipsis)),
                ],
                onChanged: (value) => player.setTranscode(
                    value == 'original' ? null : value,
                    bitrate: player.bitrate),
              ),
            ),
            if (player.transcode != null && player.transcode != 'flac') ...[
              const SizedBox(width: 8),
              Expanded(
                child: DropdownButtonFormField<String>(
                  key: ValueKey('bitrate-${player.bitrate}'),
                  initialValue: player.bitrate ?? '192k',
                  isExpanded: true,
                  decoration: const InputDecoration(labelText: 'Битрейт'),
                  items: const [
                    DropdownMenuItem(
                        value: '128k',
                        child: Text('128k',
                            maxLines: 1, overflow: TextOverflow.ellipsis)),
                    DropdownMenuItem(
                        value: '192k',
                        child: Text('192k',
                            maxLines: 1, overflow: TextOverflow.ellipsis)),
                    DropdownMenuItem(
                        value: '256k',
                        child: Text('256k',
                            maxLines: 1, overflow: TextOverflow.ellipsis)),
                    DropdownMenuItem(
                        value: '320k',
                        child: Text('320k',
                            maxLines: 1, overflow: TextOverflow.ellipsis)),
                  ],
                  onChanged: (value) =>
                      player.setTranscode(player.transcode, bitrate: value),
                ),
              ),
            ],
            const SizedBox(width: 8),
            compactIconButton(
              tooltip: isFav ? 'Убрать из избранного' : 'В избранное',
              icon: isFav ? Icons.favorite_rounded : Icons.favorite_border_rounded,
              color: isFav ? scheme.primary : null,
              onPressed: () =>
                  ref.read(libraryProvider).toggleFavorite('track', track.id),
            ),
          ],
        ),
        const SizedBox(height: 20),
        Text('Очередь (${tracksCount(player.queue.length)})',
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: Theme.of(context)
                .textTheme
                .titleMedium
                ?.copyWith(fontWeight: FontWeight.w700)),
        const SizedBox(height: 8),
        ...player.queue.asMap().entries.map((entry) => ListTile(
              dense: true,
              contentPadding:
                  const EdgeInsets.symmetric(horizontal: 8, vertical: 0),
              leading: SizedBox(
                  width: 24,
                  child: Text('${entry.key + 1}',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      textAlign: TextAlign.center)),
              title: Text(entry.value.displayTitle(),
                  maxLines: 1, overflow: TextOverflow.ellipsis),
              subtitle: Text(entry.value.artist,
                  maxLines: 1, overflow: TextOverflow.ellipsis),
              selected: entry.key == player.index,
              selectedColor: scheme.primary,
              onTap: () => ref.read(playerProvider).playAt(entry.key),
            )),
      ],
    );
  }
}

class _LyricsTab extends ConsumerStatefulWidget {
  const _LyricsTab({required this.track});
  final Track track;

  @override
  ConsumerState<_LyricsTab> createState() => _LyricsTabState();
}

class _LyricsTabState extends ConsumerState<_LyricsTab> {
  LyricsResponse? _lyrics;
  bool _loading = true;
  String? _error;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void didUpdateWidget(covariant _LyricsTab oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.track.id != widget.track.id) _load();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final lyrics = await ref.read(apiProvider).lyrics(widget.track.id);
      if (!mounted) return;
      setState(() => _lyrics = lyrics);
    } catch (e) {
      if (!mounted) return;
      if (e is ApiError && e.status == 404) {
        // No lyrics for this track yet is a normal state, not an error (same as web).
        setState(() {
          _lyrics = null;
          _error = null;
        });
      } else {
        setState(
            () => _error = userErrorText(e, 'Не удалось загрузить текст песни'));
      }
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  Future<void> _openEditor() async {
    final saved = await showDialog<bool>(
      context: context,
      builder: (ctx) => _LyricsEditorDialog(
        trackId: widget.track.id,
        initialContent: _lyrics?.content ?? '',
      ),
    );
    if (saved == true && mounted) {
      await _load();
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
            const SnackBar(content: Text('Текст песни сохранён')));
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    Widget body;
    if (_loading) {
      body = const Center(child: CircularProgressIndicator());
    } else {
      final rawContent = _lyrics?.content ?? '';
      if (_error != null ||
          _lyrics == null ||
          (_lyrics!.lines.isEmpty && rawContent.isEmpty)) {
        body = _error != null
            ? Padding(
                padding: const EdgeInsets.all(16),
                child: ErrorBanner(_error!, onRetry: _load),
              )
            : const EmptyState(
                'Для этого трека текста пока нет. Нажмите «Изменить», чтобы добавить текст.',
                icon: Icons.lyrics_outlined,
              );
      } else {
        final player = ref.watch(playerProvider);
        final lines = _lyrics!.lines.isNotEmpty
            ? _lyrics!.lines
            : parseLrc(rawContent);
        if (lines.isEmpty) {
          body = SingleChildScrollView(
              padding: const EdgeInsets.all(20),
              child: SelectableText(rawContent));
        } else {
          final currentMs = player.position.inMilliseconds;
          int active = -1;
          for (var i = 0; i < lines.length; i++) {
            if (lines[i].timeMs <= currentMs) active = i;
          }
          body = ListView.builder(
            padding: const EdgeInsets.all(16),
            itemCount: lines.length,
            itemBuilder: (_, i) {
              final isActive = i == active;
              return InkWell(
                onTap: () => ref
                    .read(playerProvider)
                    .seek(Duration(milliseconds: lines[i].timeMs)),
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 8),
                  child: Text(
                    lines[i].text.isEmpty ? '···' : lines[i].text,
                    textAlign: TextAlign.center,
                    softWrap: true,
                    style: TextStyle(
                      fontSize: isActive ? 20 : 16,
                      fontWeight: isActive ? FontWeight.w700 : FontWeight.w400,
                      color: isActive
                          ? Theme.of(context).colorScheme.primary
                          : Theme.of(context)
                              .colorScheme
                              .onSurface
                              .withValues(alpha: 0.75),
                    ),
                  ),
                ),
              );
            },
          );
        }
      }
    }

    return Column(
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
          child: Row(
            children: [
              if ((_lyrics?.format ?? '').isNotEmpty)
                Text((_lyrics!.format!).toUpperCase(),
                    style: TextStyle(
                        fontSize: 11,
                        fontWeight: FontWeight.w700,
                        color: Theme.of(context).colorScheme.outline)),
              const Spacer(),
              TextButton.icon(
                onPressed: _openEditor,
                icon: const Icon(Icons.edit_outlined, size: 18),
                label: const Text('Изменить'),
              ),
            ],
          ),
        ),
        Expanded(child: body),
      ],
    );
  }
}

class _LyricsEditorDialog extends ConsumerStatefulWidget {
  const _LyricsEditorDialog({required this.trackId, required this.initialContent});

  final String trackId;
  final String initialContent;

  @override
  ConsumerState<_LyricsEditorDialog> createState() =>
      _LyricsEditorDialogState();
}

class _LyricsEditorDialogState extends ConsumerState<_LyricsEditorDialog> {
  late final TextEditingController _draft =
      TextEditingController(text: widget.initialContent);
  bool _saving = false;
  String? _error;

  @override
  void dispose() {
    _draft.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    setState(() {
      _saving = true;
      _error = null;
    });
    try {
      await ref.read(apiProvider).saveLyrics(widget.trackId, _draft.text);
      if (mounted) Navigator.of(context).pop(true);
    } catch (e) {
      if (mounted) {
        setState(() {
          _saving = false;
          _error = userErrorText(e, 'Не удалось сохранить текст песни');
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: const Text('Редактирование текста'),
      content: SizedBox(
        width: 480,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              TextField(
                controller: _draft,
                minLines: 6,
                maxLines: 12,
                decoration: const InputDecoration(
                  labelText: 'Текст песни LRC',
                  hintText: '[00:12.50]Строка',
                  alignLabelWithHint: true,
                ),
              ),
              if (_error != null)
                Padding(
                  padding: const EdgeInsets.only(top: 10),
                  child: Text(_error!,
                      style: TextStyle(
                          color: Theme.of(context).colorScheme.error)),
                ),
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: _saving ? null : () => Navigator.of(context).pop(false),
          child: const Text('Отмена'),
        ),
        FilledButton(
          onPressed: _saving ? null : _save,
          child: Text(_saving ? 'Сохранение…' : 'Сохранить текст'),
        ),
      ],
    );
  }
}

class _EqTab extends ConsumerWidget {
  const _EqTab();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final eq = ref.watch(eqProvider);
    final caps = eq.capabilities;
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        SwitchListTile(
          title: const Text('Включить эквалайзер'),
          subtitle: Text(!caps.nativeEq
              ? 'Параметры сохраняются и синхронизируются с аккаунтом. Аппаратная обработка эквалайзера на платформе ${caps.label} недоступна; воспроизведение не изменяется.'
              : (eq.nativeActive
                  ? 'Эквалайзер включён: аппаратный фильтр на 10 полос подключён к аудиосессии устройства.'
                  : (eq.audioSessionId != null
                      ? 'Аппаратный эквалайзер не поддерживается аудиотрактом этого устройства (настройки сохраняются без DSP).'
                      : 'Параметры включены в настройках; аппаратная обработка подключится при начале воспроизведения.'))),
          value: eq.preferenceEnabled,
          onChanged: caps.nativeEq ? (v) => eq.setEnabled(v) : null,
        ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            for (final name in eqPresets.keys)
              ChoiceChip(
                label: Text(presetLabel(name)),
                selected: eq.preset == name,
                onSelected: (_) => eq.applyPreset(name),
              ),
            if (eq.preset == 'Custom')
              ChoiceChip(
                  label: Text(presetLabel('Custom')),
                  selected: true,
                  onSelected: null),
          ],
        ),
        const SizedBox(height: 16),
        const Text('Усиление по полосам (дБ) и частоты (Гц)',
            style: TextStyle(fontSize: 11, fontWeight: FontWeight.w600)),
        const SizedBox(height: 8),
        SizedBox(
          height: 272,
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.end,
            children: [
              for (var i = 0; i < eqFrequenciesHz.length; i++)
                Expanded(
                  child: Column(
                    children: [
                      Text('${eq.gains[i] > 0 ? '+' : ''}${eq.gains[i]}',
                          maxLines: 1,
                          style: const TextStyle(fontSize: 10)),
                      Expanded(
                        child: Semantics(
                          label: '${_labelFreq(eqFrequenciesHz[i])} Гц усиление',
                          slider: true,
                          child: RotatedBox(
                            quarterTurns: -1,
                            child: Slider(
                              min: eqMinGainDb.toDouble(),
                              max: eqMaxGainDb.toDouble(),
                              divisions: eqMaxGainDb - eqMinGainDb,
                              value: eq.gains[i]
                                  .clamp(eqMinGainDb, eqMaxGainDb)
                                  .toDouble(),
                              onChanged: (v) => eq.setBand(i, v.round()),
                            ),
                          ),
                        ),
                      ),
                      Text(_labelFreq(eqFrequenciesHz[i]),
                          maxLines: 1,
                          style: const TextStyle(fontSize: 9.5)),
                    ],
                  ),
                ),
            ],
          ),
        ),
        const SizedBox(height: 12),
        Text(
          'Пресеты и уровни эквалайзера синхронизируются с вашим аккаунтом MusicBox (общие с веб-версией). '
          'Аппаратная обработка DSP применяется на Android, если устройство её поддерживает. '
          'На Windows и Linux настройки хранятся и синхронизируются без изменения звука.',
          style: TextStyle(
              fontSize: 12,
              height: 1.4,
              color: Theme.of(context).colorScheme.outline),
        ),
      ],
    );
  }

  static String _labelFreq(int hz) => hz >= 1000 ? '${hz ~/ 1000}k' : '$hz';
}
