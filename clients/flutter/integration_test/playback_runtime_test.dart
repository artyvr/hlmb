import 'dart:io';

import 'package:flutter/widgets.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:just_audio/just_audio.dart' show LoopMode;
import 'package:material_ui/material_ui.dart' show MaterialApp;
import 'package:musicbox/main.dart' as app;
import 'package:musicbox/state/auth_controller.dart';
import 'package:musicbox/state/providers.dart';
import 'package:musicbox/ui/player_bar.dart';

void main() {
  const defineBase = String.fromEnvironment('MUSICBOX_SMOKE_BASE');
  const defineUser = String.fromEnvironment('MUSICBOX_SMOKE_USER');
  const definePass = String.fromEnvironment('MUSICBOX_SMOKE_PASSWORD');
  const requireLive = bool.fromEnvironment('MUSICBOX_SMOKE_REQUIRE_LIVE');

  testWidgets(
    'Android playback: progress, background FGS, OS media buttons keep position/track, resume UI',
    (tester) async {
      if (requireLive && defineBase.isEmpty) {
        fail('MUSICBOX_SMOKE_BASE must be set via literal --dart-define');
      }
      final base = defineBase.replaceAll(RegExp(r'/+$'), '');

      await app.main();
      await tester.pump(const Duration(milliseconds: 800));

      await tester.runAsync(() async {
        final deadline = DateTime.now().add(const Duration(seconds: 15));
        while (DateTime.now().isBefore(deadline)) {
          final ctx = tester.element(find.byType(MaterialApp).first);
          final c = ProviderScope.containerOf(ctx, listen: false);
          final st = c.read(authProvider).status;
          if (st == AuthStatus.authenticated ||
              st == AuthStatus.unauthenticated) {
            return;
          }
          await Future<void>.delayed(const Duration(milliseconds: 200));
        }
      });
      await tester.pump(const Duration(milliseconds: 300));

      final rootCtx = tester.element(find.byType(MaterialApp).first);
      final container = ProviderScope.containerOf(rootCtx, listen: false);

      if (container.read(authProvider).status == AuthStatus.authenticated) {
        await tester.runAsync(() => container.read(authProvider).logout());
        await _pumpUntilLive(
            tester,
            () =>
                container.read(authProvider).status ==
                AuthStatus.unauthenticated,
            timeout: const Duration(seconds: 10));
      }

      final ok = await tester.runAsync(() async {
        await container.read(authProvider).switchServer(base);
        return container.read(authProvider).login(defineUser, definePass);
      });
      expect(ok, isTrue, reason: 'Live login to $base must succeed');
      expect(container.read(authProvider).status, AuthStatus.authenticated);
      await tester.pump(const Duration(seconds: 1));

      await tester.runAsync(() => container.read(libraryProvider).refresh());
      await _pumpUntilLive(
          tester, () => container.read(libraryProvider).tracks.isNotEmpty,
          timeout: const Duration(seconds: 20));

      final tracks = container.read(libraryProvider).tracks;
      final player = container.read(playerProvider);
      await _pumpUntilLive(tester, () => player.audioHandler != null,
          timeout: const Duration(seconds: 10));
      expect(player.audioHandler, isNotNull,
          reason: 'audio_service AudioHandler must be active on Android');

      final idx = tracks.indexWhere((t) => t.durationMs > 15000);
      final startIndex = idx >= 0 ? idx : 0;
      final expectedTrackId = tracks[startIndex].id;

      // Repeat-one prevents natural end-of-file transitions from confounding
      // position tracking during a ~20s multi-phase test.
      await tester.runAsync(() => player.setRepeatMode(LoopMode.one));
      await tester.runAsync(() => player.playQueue(tracks, startIndex));
      await _pumpUntilLive(
          tester, () => player.playing && player.current != null,
          timeout: const Duration(seconds: 25));
      await tester.runAsync(() => player.seek(const Duration(seconds: 1)));
      await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 800)));

      final marker = File(
          '/data/user/0/com.musicbox.musicbox/cache/musicbox_bg_marker.txt');

      await marker.writeAsString('FOREGROUND_PLAYING', flush: true);
      final fgBefore = player.position;
      await tester
          .runAsync(() => Future<void>.delayed(const Duration(seconds: 3)));
      await tester.pump();
      final fgAfter = player.position;
      expect(player.playing, isTrue, reason: 'Must be playing in foreground');
      expect(
          fgAfter.inMilliseconds - fgBefore.inMilliseconds, greaterThan(1500),
          reason: 'Foreground position must advance ($fgBefore -> $fgAfter)');
      expect(player.current?.id, expectedTrackId);
      debugPrint(
          'MUSICBOX_BG_FACT foreground_pos_delta_ms=${fgAfter.inMilliseconds - fgBefore.inMilliseconds}');

      await marker.writeAsString('ENTER_BACKGROUND', flush: true);

      // Wait until host confirms MusicBox is no longer topResumedActivity.
      await _waitMarker(marker, 'BG_CONFIRMED', tester);
      debugPrint('MUSICBOX_BG_FACT host_confirmed_background=true');

      final bgPositions = <Duration>[];
      var sawPlayingInBg = true;
      await tester.runAsync(() async {
        bgPositions.add(player.position);
        final deadline = DateTime.now().add(const Duration(seconds: 8));
        while (DateTime.now().isBefore(deadline)) {
          await Future<void>.delayed(const Duration(milliseconds: 500));
          bgPositions.add(player.position);
          if (!player.playing) sawPlayingInBg = false;
        }
      });

      expect(sawPlayingInBg, isTrue,
          reason: 'Playback must not stop while app is in background');
      final bgDeltaMs =
          bgPositions.last.inMilliseconds - bgPositions.first.inMilliseconds;
      debugPrint(
          'MUSICBOX_BG_FACT bg_pos_delta_ms=$bgDeltaMs bg_samples=${bgPositions.length} playing=$sawPlayingInBg');
      expect(bgDeltaMs, greaterThan(6000),
          reason:
              'Position must keep advancing by >6s during 8s confirmed background (got ${bgDeltaMs}ms)');
      expect(player.current?.id, expectedTrackId,
          reason: 'Same track must still be playing after background window');

      // OS-level media button PAUSE while backgrounded.
      final posBeforePauseMs = player.position.inMilliseconds;
      await marker.writeAsString('READY_MEDIA_PAUSE', flush: true);
      await _waitMarker(marker, 'PAUSE_SENT', tester);
      await tester
          .runAsync(() => Future<void>.delayed(const Duration(seconds: 2)));
      await tester.pump();

      final posDuringPauseMs = player.position.inMilliseconds;
      expect(player.playing, isFalse,
          reason:
              'KEYCODE_MEDIA_PAUSE from OS must pause playback while app is in background');
      expect(posDuringPauseMs, greaterThan(2000),
          reason:
              'Paused position must NOT be reset to zero (got ${posDuringPauseMs}ms)');
      expect((posDuringPauseMs - posBeforePauseMs).abs(), lessThan(2000),
          reason:
              'Paused position should stay near pre-pause position ($posBeforePauseMs -> $posDuringPauseMs)');

      // OS-level media button PLAY while backgrounded.
      await marker.writeAsString('READY_MEDIA_PLAY', flush: true);
      await _waitMarker(marker, 'PLAY_SENT', tester);
      await _pumpUntilLive(tester, () => player.playing,
          timeout: const Duration(seconds: 10));
      await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 1200)));
      final posAfterResumeMs = player.position.inMilliseconds;
      expect(posAfterResumeMs, greaterThanOrEqualTo(posDuringPauseMs),
          reason:
              'Resumed playback must continue from paused position, not restart ($posDuringPauseMs -> $posAfterResumeMs)');
      expect(player.current?.id, expectedTrackId,
          reason: 'Media button pause/play must keep the same track');
      debugPrint(
          'MUSICBOX_BG_FACT media_button_pause_and_play_ok=true posBeforePause=$posBeforePauseMs posPaused=$posDuringPauseMs posResumed=$posAfterResumeMs track=${player.current?.title}');

      await marker.writeAsString('READY_RESTORE', flush: true);
      await _waitMarker(marker, 'RESTORED', tester);

      for (var i = 0; i < 8; i++) {
        await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 250)));
        await tester.pump(const Duration(milliseconds: 250));
      }
      expect(player.playing, isTrue,
          reason: 'Must still be playing after returning to foreground');

      final bar = find.byType(PlayerBar);
      if (bar.evaluate().isNotEmpty) {
        await tester.tap(bar.last);
        await tester.pump(const Duration(milliseconds: 500));
      }
      for (var i = 0; i < 6; i++) {
        await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 200)));
        await tester.pump(const Duration(milliseconds: 200));
      }
      await marker.writeAsString('READY_FOR_SHOT', flush: true);
      await _waitMarker(marker, 'RESTORE_DONE', tester);

      expect(player.playing, isTrue);
      debugPrint(
          'MUSICBOX_BG_FACT resumed_playing=true current=${player.current?.title} pos=${player.position}');

      await tester.runAsync(() => player.pause());
      await tester.pump(const Duration(milliseconds: 200));
      expect(player.playing, isFalse);

      await tester.runAsync(() => container.read(authProvider).logout());
      await _pumpUntilLive(
          tester,
          () =>
              container.read(authProvider).status == AuthStatus.unauthenticated,
          timeout: const Duration(seconds: 10));
    },
    timeout: const Timeout(Duration(minutes: 4)),
  );
}

Future<void> _waitMarker(File marker, String token, WidgetTester tester) async {
  final deadline = DateTime.now().add(const Duration(seconds: 25));
  var val = '';
  while (DateTime.now().isBefore(deadline)) {
    if (await marker.exists()) val = await marker.readAsString();
    if (val.contains(token)) return;
    await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 150)));
  }
  fail('Timed out waiting for marker token $token (last=$val)');
}

Future<void> _pumpUntilLive(
  WidgetTester tester,
  bool Function() cond, {
  required Duration timeout,
}) async {
  final deadline = DateTime.now().add(timeout);
  while (!cond() && DateTime.now().isBefore(deadline)) {
    await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 200)));
    await tester.pump();
  }
  if (!cond()) {
    fail('Timed out after $timeout waiting for live condition');
  }
}
