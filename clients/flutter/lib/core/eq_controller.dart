import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'capability.dart';

/// Frequencies for the 10-band EQ shared with the web client.
const List<int> eqFrequenciesHz = [
  32,
  64,
  125,
  250,
  500,
  1000,
  2000,
  4000,
  8000,
  16000
];
const int eqMinGainDb = -12; // Matches web EQ_MIN (-12 dB).
const int eqMaxGainDb = 12; // Matches web EQ_MAX (+12 dB).
const int eqMaxGainMb = 12000; // ±12 dB in millibels.

/// Canonical presets matching `web/src/player/eq.ts` so settings round-trip
/// identically across web and Flutter, plus `Loudness` extra preset.
const Map<String, List<int>> eqPresets = {
  'Flat': [0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
  'Bass Boost': [7, 6, 4, 2, 0, 0, 0, 0, 1, 2],
  'Treble Boost': [-1, -1, 0, 0, 0, 1, 3, 5, 6, 7],
  'Vocal': [-2, -1, 0, 2, 4, 4, 2, 0, -1, -2],
  'Rock': [5, 4, 2, -1, -2, 1, 3, 5, 5, 4],
  'Electronic': [6, 5, 2, 0, -2, 1, 0, 2, 5, 6],
  'Classical': [3, 2, 1, 0, -1, -1, 0, 2, 3, 4],
  'Acoustic': [4, 3, 2, 1, 1, 2, 3, 3, 2, 1],
  'Loudness': [6, 4, 1, 0, 0, 1, 3, 5, 7, 8],
};

/// Persisted 10-band EQ state with web-compatible settings serialization.
///
/// Native DSP runs only on Android via `android.media.audiofx.Equalizer` attached
/// to the non-zero `just_audio` audio session. [nativeActive] reflects the actual
/// result of the last native `attach` call (HAL effect present & session attached)
/// — it is never assumed true merely because `Capabilities.nativeEq` is true.
/// On unsupported platforms gains are saved/synced as preferences only and the UI
/// states explicitly that DSP is not applied.
class EqController extends ChangeNotifier {
  EqController({Capabilities? capabilities, MethodChannel? channel})
      : capabilities = capabilities ?? Capabilities.detect(),
        _channel = channel ?? const MethodChannel('musicbox/equalizer');

  final Capabilities capabilities;
  final MethodChannel _channel;

  /// Invoked ONLY on user-initiated edits (never on hydration/WS sync) so
  /// `PlayerController` can debounce-push EQ preferences without echo loops.
  void Function(Map<String, dynamic> eqState)? onUserChange;

  bool _enabled = false; // preference toggle (persisted/synced)
  List<int> _gains = List<int>.from(eqPresets['Flat']!);
  int? _audioSessionId;
  bool _nativeActive = false;
  String _preset = 'Flat';
  SharedPreferences? _prefs;
  bool _disposed = false;

  /// Whether native DSP is actually attached to the current audio session.
  bool get nativeActive => capabilities.nativeEq && _nativeActive;

  /// User preference switch value (may be true before DSP session attaches).
  bool get preferenceEnabled => _enabled;

  /// Whether native DSP processing is effectively running right now.
  bool get enabled => _enabled && nativeActive;

  List<int> get gains => List.unmodifiable(_gains);
  String get preset => _preset;
  int? get audioSessionId => _audioSessionId;

  Future<void> load() async {
    try {
      _prefs = await SharedPreferences.getInstance();
    } catch (_) {
      _prefs = null;
    }
    if (_disposed) return;
    _enabled = _prefs?.getBool('eq.enabled') ?? false;
    final stored = _prefs?.getStringList('eq.gains');
    if (stored != null && stored.length == eqFrequenciesHz.length) {
      _gains = stored
          .map((s) => (int.tryParse(s) ?? 0).clamp(eqMinGainDb, eqMaxGainDb))
          .toList();
    }
    _preset = _prefs?.getString('eq.preset') ?? 'Flat';
    _notify();
    if (_audioSessionId != null && capabilities.nativeEq) {
      await _attach();
    }
  }

  /// Attaches native EQ to [sessionId]. Session `0` is NEVER attached because
  /// Android session 0 is the global output mix of all apps.
  Future<void> attachSession(int sessionId) async {
    if (sessionId <= 0) {
      _audioSessionId = null;
      _nativeActive = false;
      _notify();
      return;
    }
    _audioSessionId = sessionId;
    if (capabilities.nativeEq) await _attach();
  }

  Future<void> detachSession() async {
    final hadSession = _audioSessionId != null || _nativeActive;
    _audioSessionId = null;
    _nativeActive = false;
    if (hadSession && capabilities.nativeEq) {
      try {
        await _channel
            .invokeMethod<void>('detach')
            .timeout(const Duration(seconds: 3));
      } catch (_) {
        // Channel unavailable or activity destroyed; ignore.
      }
    }
    _notify();
  }

  Future<void> _attach() async {
    final sessionId = _audioSessionId;
    if (sessionId == null || sessionId <= 0 || !capabilities.nativeEq) {
      _nativeActive = false;
      _notify();
      return;
    }
    var active = false;
    try {
      final result = await _channel.invokeMethod<dynamic>('attach', {
        'audioSessionId': sessionId,
        'gains': _gains,
        'enabled': _enabled,
      }).timeout(const Duration(seconds: 4));
      if (result is bool) {
        active = result;
      } else if (result is Map) {
        active = result['available'] == true;
      }
    } on MissingPluginException {
      active = false;
    } on PlatformException {
      active = false;
    } on TimeoutException {
      active = false;
    }
    if (_disposed) return;
    // Ignore stale attach if session changed while the platform call was running.
    if (_audioSessionId != sessionId) return;
    _nativeActive = active;
    _notify();
  }

  Future<void> setEnabled(bool value) async {
    _enabled = value;
    await _prefs?.setBool('eq.enabled', value);
    if (nativeActive) {
      try {
        await _channel.invokeMethod<bool>('setEnabled',
            {'enabled': value}).timeout(const Duration(seconds: 3));
      } on MissingPluginException {
        _nativeActive = false;
      } on PlatformException {
        _nativeActive = false;
      } on TimeoutException {
        _nativeActive = false;
      }
    }
    if (_disposed) return;
    _notify();
    onUserChange?.call(toSettingsMap());
  }

  Future<void> setBand(int index, int gainDb) async {
    if (index < 0 || index >= _gains.length) return;
    final clamped = gainDb.clamp(eqMinGainDb, eqMaxGainDb);
    _gains[index] = clamped;
    _preset = 'Custom';
    await _persistGains();
    await _pushNativeGains();
    if (_disposed) return;
    _notify();
    onUserChange?.call(toSettingsMap());
  }

  Future<void> applyPreset(String name) async {
    final values = eqPresets[name] ?? _legacyPresetAlias(name);
    if (values == null) return;
    _gains = List<int>.from(values);
    _preset = eqPresets.containsKey(name) ? name : _canonicalName(name);
    await _persistGains();
    await _pushNativeGains();
    if (_disposed) return;
    _notify();
    onUserChange?.call(toSettingsMap());
  }

  Future<void> _pushNativeGains() async {
    if (!nativeActive) return;
    try {
      await _channel.invokeMethod(
          'setGains', {'gains': _gains}).timeout(const Duration(seconds: 3));
    } on MissingPluginException {
      _nativeActive = false;
    } on PlatformException {
      _nativeActive = false;
    } on TimeoutException {
      _nativeActive = false;
    }
  }

  /// Serializes in the exact shape used by web (`enabled`, `preset`, `bands`).
  Map<String, dynamic> toSettingsMap() => {
        'enabled': _enabled,
        'preset': _preset,
        'bands': List<int>.from(_gains),
      };

  /// Applies server/WS EQ settings locally without triggering [onUserChange].
  Future<void> applySettings(dynamic raw) async {
    if (raw is! Map) return;
    final m = raw.map((k, v) => MapEntry(k.toString(), v));
    final enabled = m['enabled'];
    final preset = m['preset'];
    final rawBands = m['bands'] is List
        ? m['bands'] as List
        : (m['gains'] is List ? m['gains'] as List : null);
    if (enabled is bool) _enabled = enabled;
    if (rawBands != null && rawBands.length == eqFrequenciesHz.length) {
      _gains = rawBands
          .map((v) => (v is num ? v.round() : (int.tryParse('$v') ?? 0))
              .clamp(eqMinGainDb, eqMaxGainDb))
          .toList();
    }
    if (preset is String && preset.isNotEmpty) {
      _preset = preset;
    } else if (rawBands != null) {
      _preset = _matchPresetName(_gains);
    }
    await _prefs?.setBool('eq.enabled', _enabled);
    await _persistGains();
    if (nativeActive) await _pushNativeGains();
    if (_disposed) return;
    _notify();
  }

  static String _matchPresetName(List<int> gains) {
    for (final entry in eqPresets.entries) {
      var same = true;
      for (var i = 0; i < gains.length; i++) {
        if (entry.value[i] != gains[i]) {
          same = false;
          break;
        }
      }
      if (same) return entry.key;
    }
    return 'Custom';
  }

  static List<int>? _legacyPresetAlias(String name) {
    switch (name) {
      case 'Bass boost':
        return eqPresets['Bass Boost'];
      case 'Treble boost':
        return eqPresets['Treble Boost'];
      default:
        return null;
    }
  }

  static String _canonicalName(String name) {
    switch (name) {
      case 'Bass boost':
        return 'Bass Boost';
      case 'Treble boost':
        return 'Treble Boost';
      default:
        return name;
    }
  }

  Future<void> _persistGains() async {
    await _prefs?.setStringList(
        'eq.gains', _gains.map((g) => g.toString()).toList());
    await _prefs?.setString('eq.preset', _preset);
  }

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    super.dispose();
  }
}
