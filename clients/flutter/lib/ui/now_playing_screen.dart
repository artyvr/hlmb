import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/eq_controller.dart';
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
        title: const Text('Now playing'),
        bottom: TabBar(controller: _tabs, tabs: const [
          Tab(text: 'Player'),
          Tab(text: 'Lyrics'),
          Tab(text: 'EQ')
        ]),
      ),
      body: track == null
          ? const EmptyState('Nothing is playing')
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
                padding: const EdgeInsets.fromLTRB(16, 0, 16, 12),
                child: Text(
                  player.error ??
                      (player.buffering
                          ? 'Buffering...'
                          : (player.transcode == null &&
                                  !player.usingFallbackTranscode
                              ? 'Original-first streaming via MusicBox'
                              : (player.usingFallbackTranscode &&
                                      player.transcode == null
                                  ? 'Original unavailable — playing MP3 transcode fallback'
                                  : 'Transcoded ${player.transcode?.toUpperCase()}${player.bitrate != null && player.transcode != 'flac' ? ' ${player.bitrate}' : ''} stream'))),
                  textAlign: TextAlign.center,
                  style:
                      TextStyle(color: Theme.of(context).colorScheme.outline),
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
    return ListView(
      padding: const EdgeInsets.all(20),
      children: [
        Center(
            child: CoverArt(coverPath: track.coverPath, size: 260, radius: 20)),
        const SizedBox(height: 20),
        Text(track.displayTitle(),
            textAlign: TextAlign.center,
            style: Theme.of(context)
                .textTheme
                .headlineSmall
                ?.copyWith(fontWeight: FontWeight.w700)),
        const SizedBox(height: 4),
        Text(track.subtitle(),
            textAlign: TextAlign.center,
            style: TextStyle(color: Theme.of(context).colorScheme.outline)),
        const SizedBox(height: 16),
        Slider(
          value: value,
          max: maxMs,
          onChanged: (v) =>
              ref.read(playerProvider).seek(Duration(milliseconds: v.toInt())),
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
        Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            IconButton(
              tooltip: 'Shuffle',
              onPressed: () => player.setShuffle(!player.shuffleEnabled),
              icon: Icon(Icons.shuffle,
                  color: player.shuffleEnabled
                      ? Theme.of(context).colorScheme.primary
                      : null),
            ),
            IconButton(
                iconSize: 36,
                onPressed: player.previous,
                icon: const Icon(Icons.skip_previous)),
            FilledButton(
              onPressed: player.togglePlayPause,
              style: FilledButton.styleFrom(
                  shape: const CircleBorder(),
                  padding: const EdgeInsets.all(18)),
              child: Icon(player.playing ? Icons.pause : Icons.play_arrow,
                  size: 34),
            ),
            IconButton(
                iconSize: 36,
                onPressed: player.next,
                icon: const Icon(Icons.skip_next)),
            IconButton(
              tooltip: 'Repeat',
              onPressed: player.cycleRepeat,
              icon: Icon(
                player.repeatOne ? Icons.repeat_one : Icons.repeat,
                color: (player.repeatOne || player.repeatAll)
                    ? Theme.of(context).colorScheme.primary
                    : null,
              ),
            ),
          ],
        ),
        const SizedBox(height: 8),
        Row(
          children: [
            const Icon(Icons.volume_down),
            Expanded(
              child: Slider(
                  value: player.volume, onChanged: (v) => player.setVolume(v)),
            ),
            const Icon(Icons.volume_up),
          ],
        ),
        const SizedBox(height: 8),
        Row(
          children: [
            Expanded(
              child: DropdownButtonFormField<String>(
                key: ValueKey('quality-${player.transcode ?? 'original'}'),
                initialValue: player.transcode ?? 'original',
                isExpanded: true,
                decoration: const InputDecoration(labelText: 'Quality'),
                items: const [
                  DropdownMenuItem(value: 'original', child: Text('Original')),
                  DropdownMenuItem(value: 'mp3', child: Text('MP3 transcode')),
                  DropdownMenuItem(value: 'aac', child: Text('AAC transcode')),
                  DropdownMenuItem(
                      value: 'opus', child: Text('Opus transcode')),
                  DropdownMenuItem(
                      value: 'flac', child: Text('FLAC lossless transcode')),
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
                  decoration: const InputDecoration(labelText: 'Bitrate'),
                  items: const [
                    DropdownMenuItem(value: '128k', child: Text('128k')),
                    DropdownMenuItem(value: '192k', child: Text('192k')),
                    DropdownMenuItem(value: '256k', child: Text('256k')),
                    DropdownMenuItem(value: '320k', child: Text('320k')),
                  ],
                  onChanged: (value) =>
                      player.setTranscode(player.transcode, bitrate: value),
                ),
              ),
            ],
            const SizedBox(width: 12),
            IconButton(
              tooltip:
                  ref.watch(libraryProvider).favoriteTracks.contains(track.id)
                      ? 'Remove favorite'
                      : 'Add favorite',
              onPressed: () =>
                  ref.read(libraryProvider).toggleFavorite('track', track.id),
              icon: Icon(
                ref.watch(libraryProvider).favoriteTracks.contains(track.id)
                    ? Icons.favorite
                    : Icons.favorite_border,
                color:
                    ref.watch(libraryProvider).favoriteTracks.contains(track.id)
                        ? Theme.of(context).colorScheme.primary
                        : null,
              ),
            ),
          ],
        ),
        const SizedBox(height: 20),
        Text('Queue (${player.queue.length})',
            style: Theme.of(context)
                .textTheme
                .titleMedium
                ?.copyWith(fontWeight: FontWeight.w700)),
        const SizedBox(height: 8),
        ...player.queue.asMap().entries.map((entry) => ListTile(
              dense: true,
              leading: Text('${entry.key + 1}'),
              title: Text(entry.value.displayTitle(),
                  maxLines: 1, overflow: TextOverflow.ellipsis),
              subtitle: Text(entry.value.artist,
                  maxLines: 1, overflow: TextOverflow.ellipsis),
              selected: entry.key == player.index,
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
      setState(() => _error = 'No lyrics available');
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    if (_loading) return const Center(child: CircularProgressIndicator());
    if (_error != null ||
        _lyrics == null ||
        (_lyrics!.lines.isEmpty && (_lyrics!.content ?? '').isEmpty)) {
      return const EmptyState('No lyrics for this track yet.',
          icon: Icons.lyrics_outlined);
    }
    final player = ref.watch(playerProvider);
    final lines = _lyrics!.lines.isNotEmpty
        ? _lyrics!.lines
        : parseLrc(_lyrics!.content ?? '');
    if (lines.isEmpty) {
      return SingleChildScrollView(
          padding: const EdgeInsets.all(20),
          child: SelectableText(_lyrics!.content ?? ''));
    }
    final currentMs = player.position.inMilliseconds;
    int active = -1;
    for (var i = 0; i < lines.length; i++) {
      if (lines[i].timeMs <= currentMs) active = i;
    }
    return ListView.builder(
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
              lines[i].text.isEmpty ? '♪' : lines[i].text,
              textAlign: TextAlign.center,
              style: TextStyle(
                fontSize: isActive ? 20 : 16,
                fontWeight: isActive ? FontWeight.w700 : FontWeight.w400,
                color: isActive
                    ? Theme.of(context).colorScheme.primary
                    : Theme.of(context)
                        .colorScheme
                        .onSurface
                        .withValues(alpha: 0.7),
              ),
            ),
          ),
        );
      },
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
          title: const Text('Enable equalizer'),
          subtitle: Text(!caps.nativeEq
              ? 'Saved & synced to your account. Native EQ DSP is not available on ${caps.label}; playback is unaffected.'
              : (eq.nativeActive
                  ? 'Active: 10-band device equalizer attached to the playback audio session.'
                  : (eq.audioSessionId != null
                      ? 'Native equalizer effect is unavailable on this device audio HAL (preference saved only).'
                      : 'Preference enabled; native DSP attaches when audio starts playing.'))),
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
                label: Text(name),
                selected: eq.preset == name,
                onSelected: (_) => eq.applyPreset(name),
              ),
            if (eq.preset == 'Custom')
              const ChoiceChip(
                  label: Text('Custom'), selected: true, onSelected: null),
          ],
        ),
        const SizedBox(height: 16),
        SizedBox(
          height: 280,
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.end,
            children: [
              for (var i = 0; i < eqFrequenciesHz.length; i++)
                Expanded(
                  child: Column(
                    children: [
                      Text('${eq.gains[i]} dB',
                          style: const TextStyle(fontSize: 9)),
                      Expanded(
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
                      Text(_labelFreq(eqFrequenciesHz[i]),
                          style: const TextStyle(fontSize: 9)),
                    ],
                  ),
                ),
            ],
          ),
        ),
        const SizedBox(height: 12),
        Text(
          'EQ presets and gains are synced with your MusicBox account (shared with web). '
          'Native audio-effect DSP is applied on Android only when supported by the device equalizer.',
          style: TextStyle(color: Theme.of(context).colorScheme.outline),
        ),
      ],
    );
  }

  static String _labelFreq(int hz) => hz >= 1000 ? '${hz ~/ 1000}k' : '$hz';
}
