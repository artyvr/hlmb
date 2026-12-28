import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'catppuccin_palette.dart';

export 'catppuccin_palette.dart';

const String themeFlavorPrefKey = 'musicbox.theme_flavor';
const String legacyThemeModePrefKey = 'musicbox.theme_mode';

final ValueNotifier<CatppuccinFlavor> catppuccinFlavorNotifier =
    ValueNotifier<CatppuccinFlavor>(CatppuccinFlavor.mocha);

Future<CatppuccinFlavor> loadThemeFlavor() async {
  final prefs = await SharedPreferences.getInstance();
  final raw = prefs.getString(themeFlavorPrefKey) ??
      prefs.getString(legacyThemeModePrefKey);
  final flavor = normalizeCatppuccinFlavor(raw);
  catppuccinFlavorNotifier.value = flavor;
  await prefs.setString(themeFlavorPrefKey, flavor.storageKey);
  return flavor;
}

Future<void> saveThemeFlavor(CatppuccinFlavor flavor) async {
  catppuccinFlavorNotifier.value = flavor;
  final prefs = await SharedPreferences.getInstance();
  await prefs.setString(themeFlavorPrefKey, flavor.storageKey);
}

/// Applies a theme flavor coming from server settings/WS without echoing back.
Future<void> applyThemeFlavorFromServer(Object? raw) async {
  final flavor = normalizeCatppuccinFlavor(raw);
  if (catppuccinFlavorNotifier.value == flavor) return;
  await saveThemeFlavor(flavor);
}

Future<CatppuccinFlavor> toggleThemeFlavor() async {
  final next = catppuccinFlavorNotifier.value.isDark
      ? CatppuccinFlavor.latte
      : CatppuccinFlavor.mocha;
  await saveThemeFlavor(next);
  return next;
}

ThemeData buildTheme(Brightness brightness) => buildCatppuccinTheme(
    brightness == Brightness.light ? CatppuccinFlavor.latte : CatppuccinFlavor.mocha);

ThemeData buildCatppuccinTheme(CatppuccinFlavor flavor) {
  final p = flavor.palette;
  final brightness = flavor.isDark ? Brightness.dark : Brightness.light;
  final scheme = ColorScheme(
    brightness: brightness,
    primary: p.mauve,
    onPrimary: p.accentContrast,
    primaryContainer: p.surface1,
    onPrimaryContainer: p.text,
    secondary: p.blue,
    onSecondary: p.accentContrast,
    secondaryContainer: p.surface0,
    onSecondaryContainer: p.text,
    tertiary: p.peach,
    onTertiary: p.accentContrast,
    error: p.danger,
    onError: p.accentContrast,
    errorContainer: p.red.withValues(alpha: flavor.isDark ? 0.20 : 0.12),
    onErrorContainer: flavor.isDark ? p.red : const Color(0xFFB00020),
    surface: p.bg,
    onSurface: p.text,
    surfaceDim: p.crust,
    surfaceBright: p.bgElevated,
    surfaceContainerLowest: p.crust,
    surfaceContainerLow: p.mantle,
    surfaceContainer: p.bgPanel,
    surfaceContainerHigh: p.bgElevated,
    surfaceContainerHighest: p.surface1,
    onSurfaceVariant: p.textMuted,
    outline: p.textMuted,
    outlineVariant: p.border,
    shadow: p.crust,
    scrim: p.crust,
    inverseSurface: p.text,
    onInverseSurface: p.base,
    inversePrimary: p.mauve,
    surfaceTint: Colors.transparent,
  );

  final baseText = (flavor.isDark ? Typography.material2021().white : Typography.material2021().black)
      .apply(bodyColor: p.text, displayColor: p.text);

  return ThemeData(
    useMaterial3: true,
    brightness: brightness,
    colorScheme: scheme,
    scaffoldBackgroundColor: p.bg,
    canvasColor: p.bg,
    cardColor: p.bgElevated,
    dividerColor: p.border,
    textTheme: baseText,
    splashColor: p.mauve.withValues(alpha: 0.12),
    highlightColor: p.mauve.withValues(alpha: 0.08),
    iconTheme: IconThemeData(color: p.textMuted),
    appBarTheme: AppBarTheme(
      backgroundColor: p.bg,
      foregroundColor: p.text,
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      scrolledUnderElevation: 0,
      centerTitle: false,
      iconTheme: IconThemeData(color: p.textMuted),
      actionsIconTheme: IconThemeData(color: p.textMuted),
      titleTextStyle: TextStyle(
        fontSize: 20,
        fontWeight: FontWeight.w700,
        color: p.text,
      ),
    ),
    cardTheme: CardThemeData(
      color: p.bgElevated,
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      margin: EdgeInsets.zero,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(14),
        side: BorderSide(color: p.border),
      ),
    ),
    dialogTheme: DialogThemeData(
      backgroundColor: flavor.isDark ? p.mantle : p.bgElevated,
      surfaceTintColor: Colors.transparent,
      elevation: 6,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(16)),
      titleTextStyle: TextStyle(
        fontSize: 18,
        fontWeight: FontWeight.w700,
        color: p.text,
      ),
      contentTextStyle: TextStyle(fontSize: 14, color: p.text),
    ),
    navigationBarTheme: NavigationBarThemeData(
      backgroundColor: p.mantle,
      surfaceTintColor: Colors.transparent,
      indicatorColor: p.mauve.withValues(alpha: flavor.isDark ? 0.20 : 0.14),
      elevation: 0,
      height: 68,
      labelTextStyle: WidgetStateProperty.resolveWith((states) => TextStyle(
            fontSize: 11.5,
            color: states.contains(WidgetState.selected) ? p.mauve : p.textMuted,
            fontWeight: states.contains(WidgetState.selected)
                ? FontWeight.w700
                : FontWeight.w500,
          )),
      iconTheme: WidgetStateProperty.resolveWith((states) => IconThemeData(
            color: states.contains(WidgetState.selected) ? p.mauve : p.textMuted,
            size: 22,
          )),
    ),
    navigationRailTheme: NavigationRailThemeData(
      backgroundColor: p.mantle,
      indicatorColor: p.mauve.withValues(alpha: flavor.isDark ? 0.20 : 0.14),
      elevation: 0,
      minWidth: 96,
      labelType: NavigationRailLabelType.all,
      selectedIconTheme: IconThemeData(color: p.mauve, size: 22),
      unselectedIconTheme: IconThemeData(color: p.textMuted, size: 22),
      selectedLabelTextStyle: TextStyle(
          fontSize: 11.5, fontWeight: FontWeight.w700, color: p.mauve),
      unselectedLabelTextStyle: TextStyle(
          fontSize: 11.5, fontWeight: FontWeight.w500, color: p.textMuted),
    ),
    tabBarTheme: TabBarThemeData(
      labelColor: p.mauve,
      unselectedLabelColor: p.textMuted,
      indicatorColor: p.mauve,
      dividerColor: p.border,
      labelStyle: const TextStyle(fontWeight: FontWeight.w700, fontSize: 14),
      unselectedLabelStyle: const TextStyle(fontWeight: FontWeight.w500, fontSize: 14),
    ),
    dividerTheme: DividerThemeData(color: p.border, thickness: 1, space: 1),
    inputDecorationTheme: InputDecorationThemeData(
      filled: true,
      fillColor: p.bgPanel,
      hintStyle: TextStyle(color: p.textDim),
      labelStyle: TextStyle(color: p.textMuted),
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(12),
        borderSide: BorderSide(color: p.border),
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(12),
        borderSide: BorderSide(color: p.border),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(12),
        borderSide: BorderSide(color: p.mauve, width: 1.5),
      ),
      contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 13),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        backgroundColor: p.mauve,
        foregroundColor: p.accentContrast,
        disabledBackgroundColor: p.surface1,
        disabledForegroundColor: p.textDim,
        minimumSize: const Size(0, 44),
        padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 12),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
        textStyle: const TextStyle(fontWeight: FontWeight.w700, fontSize: 14),
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        foregroundColor: p.text,
        side: BorderSide(color: p.border),
        minimumSize: const Size(0, 44),
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
        textStyle: const TextStyle(fontWeight: FontWeight.w600, fontSize: 14),
      ),
    ),
    textButtonTheme: TextButtonThemeData(
      style: TextButton.styleFrom(
        foregroundColor: p.mauve,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
        textStyle: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13.5),
      ),
    ),
    chipTheme: ChipThemeData(
      backgroundColor: p.bgPanel,
      selectedColor: p.mauve.withValues(alpha: 0.22),
      side: BorderSide(color: p.border),
      labelStyle: TextStyle(color: p.text, fontSize: 12.5),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
    ),
    segmentedButtonTheme: SegmentedButtonThemeData(
      style: ButtonStyle(
        visualDensity: VisualDensity.compact,
        padding: WidgetStateProperty.all(
            const EdgeInsets.symmetric(horizontal: 12, vertical: 10)),
        textStyle: WidgetStateProperty.all(
            const TextStyle(fontSize: 13, fontWeight: FontWeight.w600)),
      ),
    ),
    sliderTheme: SliderThemeData(
      activeTrackColor: p.mauve,
      thumbColor: p.mauve,
      inactiveTrackColor: p.surface1,
      overlayColor: p.mauve.withValues(alpha: 0.16),
    ),
    switchTheme: SwitchThemeData(
      thumbColor: WidgetStateProperty.resolveWith((states) =>
          states.contains(WidgetState.selected) ? p.accentContrast : p.textMuted),
      trackColor: WidgetStateProperty.resolveWith((states) =>
          states.contains(WidgetState.selected) ? p.mauve : p.surface1),
    ),
    snackBarTheme: SnackBarThemeData(
      backgroundColor: p.surface1,
      contentTextStyle: TextStyle(color: p.text),
      behavior: SnackBarBehavior.floating,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
    ),
    listTileTheme: ListTileThemeData(
      iconColor: p.textMuted,
      textColor: p.text,
      contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 2),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
    ),
    progressIndicatorTheme: ProgressIndicatorThemeData(
      color: p.mauve,
      linearTrackColor: p.surface0,
    ),
  );
}
