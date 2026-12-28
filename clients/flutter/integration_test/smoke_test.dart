import 'package:material_ui/material_ui.dart';
import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:integration_test/integration_test.dart';
import 'package:musicbox/main.dart' as app;
import 'package:musicbox/state/auth_controller.dart';
import 'package:musicbox/state/providers.dart';
import 'package:musicbox/ui/player_bar.dart';
import 'package:musicbox/ui/widgets.dart';

import 'support/env_reader.dart';

/// End-to-end UI smoke test for real targets (Android emulator/device recommended).
///
/// Note on this Flutter 3.50 harness: `integration_test` with `-d linux` failed to
/// complete in our environment and `-d chrome` is rejected by the CLI ("Web devices
/// are not supported for integration tests yet"). Android emulator verification is
/// the tested path (run against a live server via adb reverse or 10.0.2.2).
///
/// Configure backend & credentials via literal `--dart-define` keys (always literal —
/// `String.fromEnvironment(variable)` is a compile-time macro that returns "") or
/// process env on native targets via integration_test/support/env_reader.dart:
///
///   flutter test integration_test/smoke_test.dart -d emulator-5554 \
///     --dart-define=MUSICBOX_SMOKE_REQUIRE_LIVE=true \
///     --dart-define=MUSICBOX_SMOKE_BASE=http://127.0.0.1:18089 \
///     --dart-define=MUSICBOX_SMOKE_USER=admin \
///     --dart-define=MUSICBOX_SMOKE_PASSWORD=...
///
/// With MUSICBOX_SMOKE_REQUIRE_LIVE=true an empty/resolved-empty base FAILS explicitly
/// instead of returning early. Without it, an empty base runs launch-only smoke.
/// Live mode signs in, loads catalog, plays a dynamically chosen track, verifies
/// real position advancement over 3s and shuffle state, exercises Lyrics/EQ tabs,
/// walks main sections responsively and signs out (verifying auth & player state).
void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();

  String fromEnvNative(String envKey, String fallback) {
    if (!kIsWeb) {
      final env = readEnv(envKey);
      if (env != null && env.isNotEmpty) return env;
    }
    return fallback;
  }

  // String.fromEnvironment is a COMPILE-TIME macro: its key argument must be a
  // string literal. Passing a variable key always returns defaultValue ("").
  const defineBase = String.fromEnvironment('MUSICBOX_SMOKE_BASE');
  const defineApiBase = String.fromEnvironment('MUSICBOX_API_BASE');
  const defineUser = String.fromEnvironment('MUSICBOX_SMOKE_USER');
  const definePass = String.fromEnvironment('MUSICBOX_SMOKE_PASSWORD');
  const requireLive = bool.fromEnvironment('MUSICBOX_SMOKE_REQUIRE_LIVE');

  final baseRaw = defineBase.isNotEmpty
      ? defineBase
      : (defineApiBase.isNotEmpty
          ? defineApiBase
          : fromEnvNative('MUSICBOX_SMOKE_BASE', ''));
  final base = baseRaw.replaceFirst(RegExp(r'/+$'), '');
  final username = defineUser.isNotEmpty
      ? defineUser
      : fromEnvNative('MUSICBOX_SMOKE_USER', 'admin');
  final password = definePass.isNotEmpty
      ? definePass
      : fromEnvNative('MUSICBOX_SMOKE_PASSWORD', 'CorrectHorseBatteryStaple1!');

  final binding = IntegrationTestWidgetsFlutterBinding.instance;

  testWidgets(
      'smoke: app launches, signs in, browses and plays dynamically chosen track',
      (tester) async {
    clearHttpOverrides();

    app.main();
    await _waitForAny(
      [find.text('Войти'), find.textContaining('С возвращением')],
      tester,
      timeout: const Duration(seconds: 20),
    );

    final appContext = tester.element(find.byType(MaterialApp));
    final container = ProviderScope.containerOf(appContext, listen: false);

    // If a previous run left a restored session, sign out first for a clean flow.
    if (find.text('Войти').evaluate().isEmpty) {
      await _tapPrimarySection(tester, 'Настройки');
      await _waitFor(find.text('Выйти из аккаунта'), tester,
          timeout: const Duration(seconds: 10));
      await tester.ensureVisible(find.text('Выйти из аккаунта'));
      await tester.pump(const Duration(milliseconds: 200));
      await tester.tap(find.text('Выйти из аккаунта'));
      await _waitFor(find.text('Войти'), tester);
    } else {
      expect(find.text('MusicBox'), findsWidgets);
    }

    if (base.isEmpty) {
      if (requireLive) {
        fail(
            'MUSICBOX_SMOKE_BASE resolved empty in live-required smoke — check --dart-define literal keys');
      }
      return; // Launch-only smoke only when explicitly allowed (requireLive false).
    }

    // Configure server URL and credentials on LoginScreen.
    await tester.tap(find.textContaining('Сервер: '));
    await tester.pump(const Duration(milliseconds: 300));
    final fields = find.byType(TextFormField);
    expect(fields, findsNWidgets(3));
    await tester.enterText(fields.at(0), username);
    await tester.enterText(fields.at(1), password);
    await tester.enterText(fields.at(2), base);
    await tester.tap(find.text('Войти'));

    await _waitFor(find.textContaining('С возвращением'), tester,
        timeout: const Duration(seconds: 20));
    await _waitFor(find.text('Включить все'), tester);
    expect(container.read(playerProvider).current, isNull,
        reason: 'No track selected before starting playback');

    final hasRail = find.byType(NavigationRail).evaluate().isNotEmpty;
    final hasBar = find.byType(NavigationBar).evaluate().isNotEmpty;
    expect(hasRail || hasBar, isTrue,
        reason:
            'Either NavigationRail (wide) or NavigationBar (narrow) must be present');
    expect(find.text('Недавно добавленные'), findsOneWidget);

    // Choose a track dynamically from visible TrackTiles (prefer 'First Song' only if present).
    await _waitFor(find.byType(TrackTile), tester,
        timeout: const Duration(seconds: 15));
    final visibleTracks = tester
        .widgetList<TrackTile>(find.byType(TrackTile))
        .map((w) => w.track.displayTitle())
        .toList();
    expect(visibleTracks, isNotEmpty);
    final preferredTitle = visibleTracks.contains('First Song')
        ? 'First Song'
        : visibleTracks.first;

    final player = container.read(playerProvider);
    final trackBefore = player.current;
    await tester.tap(find.text(preferredTitle).first);
    // Wait for real playback to start (not just widget presence): track loaded and playing.
    await _pumpUntilLive(tester, () => player.current != null && player.playing,
        timeout: const Duration(seconds: 25));
    if (trackBefore == null) {
      expect(player.current, isNotNull);
    }

    // Prove real audio decoding/streaming progresses over live HTTP stream on device.
    await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 700)));
    final posBefore = player.position;
    await tester
        .runAsync(() => Future<void>.delayed(const Duration(seconds: 3)));
    await tester.pump();
    final posAfter = player.position;
    expect(player.playing, isTrue,
        reason: 'Playback must still be active after 3s');
    expect(posAfter.inMilliseconds, greaterThan(posBefore.inMilliseconds),
        reason:
            'ExoPlayer position must advance while streaming ($posBefore -> $posAfter)');

    // Open Now Playing and exercise queue / shuffle / tabs.
    await tester.tap(find.byType(PlayerBar));
    await _waitFor(find.text('Сейчас играет'), tester,
        timeout: const Duration(seconds: 10));
    final shuffleIcons = find.byIcon(Icons.shuffle_rounded).hitTestable();
    expect(shuffleIcons.evaluate().isNotEmpty, isTrue,
        reason: 'At least one hit-testable shuffle control must be on screen');
    final shuffleBefore = player.shuffleEnabled;
    await tester.tap(shuffleIcons.first);
    await tester.pump(const Duration(milliseconds: 350));
    expect(player.shuffleEnabled, isNot(shuffleBefore),
        reason: 'Shuffle toggle must change real queue shuffle state');
    final shuffleIcons2 = find.byIcon(Icons.shuffle_rounded).hitTestable();
    await tester.tap(shuffleIcons2.first); // restore
    await tester.pump(const Duration(milliseconds: 200));

    await tester.tap(find.text('Текст'));
    await _waitForAny([
      find.textContaining('текста пока нет'),
      find.byType(ListView),
    ], tester, timeout: const Duration(seconds: 10));
    await tester.pump(const Duration(milliseconds: 500));

    // Capture real Android device screenshot while Now Playing is open.
    try {
      await binding.takeScreenshot('android-now-playing');
    } catch (_) {
      // Non-fatal on harnesses without screenshot channel.
    }

    await tester.tap(find.text('Эквалайзер'));
    await _waitFor(find.text('Включить эквалайзер'), tester);
    expect(find.text('Включить эквалайзер'), findsOneWidget);

    await tester.tap(find.text('Плеер').first);
    await tester.pump(const Duration(milliseconds: 100));
    await tester.pump(const Duration(milliseconds: 450));
    await _scrollUntilBuilt(tester, find.textContaining('Очередь'));
    expect(find.textContaining('Очередь'), findsOneWidget);

    await tester.tap(find.byTooltip('Назад').first);
    await tester.pump(const Duration(milliseconds: 500));

    // Walk all primary sections flexibly (NavigationRail on wide, NavigationBar on narrow).
    for (final label in ['Поиск', 'Медиатека', 'Плейлисты', 'Настройки']) {
      await _tapPrimarySection(tester, label);
      await tester.pump(const Duration(milliseconds: 400));
    }

    // Settings is a lazy ListView on phone portrait: scroll its exact vertical ListView
    // until Sign out is built, then bring into view and tap.
    final curPw = find.widgetWithText(TextField, 'Текущий пароль');
    await _scrollUntilBuilt(tester, curPw);
    final sv = find
        .descendant(
            of: find
                .ancestor(
                    of: curPw,
                    matching: find.byType(ListView, skipOffstage: true))
                .first,
            matching: find.byType(Scrollable))
        .first;
    final scrollState = tester.state<ScrollableState>(sv);
    final signOutFinder = find.text('Выйти из аккаунта');
    bool foundSignOut = false;
    for (int step = 0; step < 60; step++) {
      if (signOutFinder.evaluate().isNotEmpty) {
        foundSignOut = true;
        break;
      }
      final pos = scrollState.position;
      if (pos.pixels >= pos.maxScrollExtent - 0.5) break;
      pos.jumpTo((pos.pixels + 180).clamp(0.0, pos.maxScrollExtent));
      await tester.pump(const Duration(milliseconds: 100));
    }
    if (!foundSignOut && signOutFinder.evaluate().isEmpty) {
      fail('Sign out button never built in Settings ListView');
    }
    await tester.ensureVisible(signOutFinder.last);
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(signOutFinder.last);
    await _waitFor(find.text('Войти'), tester,
        timeout: const Duration(seconds: 15));
    expect(container.read(authProvider).status, AuthStatus.unauthenticated);
    expect(player.playing, isFalse,
        reason: 'Logout must stop real audio playback');
    expect(player.current, isNull, reason: 'Logout must clear private queue');
  }, timeout: const Timeout(Duration(minutes: 3)));
}

Future<void> _pumpUntilLive(WidgetTester tester, bool Function() cond,
    {required Duration timeout}) async {
  final deadline = DateTime.now().add(timeout);
  while (!cond() && DateTime.now().isBefore(deadline)) {
    await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 250)));
    await tester.pump();
  }
  if (!cond()) {
    fail('Timed out after $timeout waiting for live async playback condition');
  }
}

Future<void> _scrollUntilBuilt(WidgetTester tester, Finder target,
    {int maxSteps = 80}) async {
  final lists = find.byType(ListView, skipOffstage: true);
  if (lists.evaluate().isEmpty) return;
  final list = lists.last;
  final sv = find
      .descendant(of: list, matching: find.byType(Scrollable))
      .first;
  ScrollPosition pos() => tester.state<ScrollableState>(sv).position;
  pos().jumpTo(0);
  await tester.pump(const Duration(milliseconds: 100));
  for (var i = 0; i < maxSteps; i++) {
    if (target.evaluate().isNotEmpty) {
      await tester.ensureVisible(target.first);
      await tester.pump(const Duration(milliseconds: 150));
      if (target.evaluate().isNotEmpty) return;
    }
    final p = pos();
    if (p.pixels >= p.maxScrollExtent - 0.5) break;
    p.jumpTo((p.pixels + 220).clamp(0.0, p.maxScrollExtent));
    await tester.pump(const Duration(milliseconds: 120));
  }
}

Future<void> _tapPrimarySection(WidgetTester tester, String label) async {
  final rail = find.byType(NavigationRail);
  final bar = find.byType(NavigationBar);
  if (rail.evaluate().isNotEmpty) {
    await tester
        .tap(find.descendant(of: rail, matching: find.text(label)).first);
  } else if (bar.evaluate().isNotEmpty) {
    await tester
        .tap(find.descendant(of: bar, matching: find.text(label)).first);
  } else {
    await tester.tap(find.text(label).first);
  }
  await tester.pump(const Duration(milliseconds: 400));
}

Future<void> _waitFor(Finder finder, WidgetTester tester,
        {Duration timeout = const Duration(seconds: 15)}) =>
    _waitForAny([finder], tester, timeout: timeout);

Future<void> _waitForAny(
  List<Finder> finders,
  WidgetTester tester, {
  Duration timeout = const Duration(seconds: 15),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    await tester.pump(const Duration(milliseconds: 200));
    if (finders.any((f) => f.evaluate().isNotEmpty)) return;
  }
  final visible = tester
      .widgetList<Text>(find.byType(Text))
      .map((t) => t.data)
      .where((d) => d != null && d.isNotEmpty)
      .toList();
  fail('Timed out waiting for finders; visible texts: $visible');
}
