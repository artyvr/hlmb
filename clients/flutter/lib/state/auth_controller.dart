import 'dart:async';

import 'package:flutter/foundation.dart';

import '../core/api_client.dart';
import '../core/models.dart';

enum AuthStatus { initializing, authenticated, unauthenticated }

class AuthController extends ChangeNotifier {
  AuthController(this._api) {
    // Keep UI auth state in sync when session ends outside explicit logout button:
    // refresh token rejected (401/403), admin revoked session, another device changed password.
    _sessionSub = _api.onSessionEnded.listen((_) {
      if (_disposed) return;
      _user = null;
      _status = AuthStatus.unauthenticated;
      _error = null;
      _notice = null;
      _notify();
    });
  }

  StreamSubscription<void>? _sessionSub;
  final ApiClient _api;
  AuthStatus _status = AuthStatus.initializing;
  User? _user;
  String? _error;
  String? _notice;
  bool _disposed = false;
  Future<void>? _restoreInFlight;

  /// Invoked on login/restore so the session's `PlayerController` can hydrate
  /// user settings once (without pushing stale local defaults back).
  void Function(User user)? onAuthenticated;

  AuthStatus get status => _status;
  User? get user => _user;
  String? get error => _error;
  String? get notice => _notice;
  bool get isAuthenticated => _status == AuthStatus.authenticated;

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  Future<void> restore({bool force = false}) {
    if (!force && _status == AuthStatus.authenticated && _user != null) {
      return Future<void>.value();
    }
    final inFlight = _restoreInFlight;
    if (inFlight != null) return inFlight;
    late final Future<void> tracked;
    tracked = _doRestore().whenComplete(() {
      if (identical(_restoreInFlight, tracked)) _restoreInFlight = null;
    });
    _restoreInFlight = tracked;
    return tracked;
  }

  Future<void> _doRestore() async {
    final access = await _api.tokens.readAccess();
    if (_disposed) return;
    if (access == null || access.isEmpty) {
      _status = AuthStatus.unauthenticated;
      _user = null;
      _notify();
      return;
    }
    try {
      final user = await _api.me();
      if (_disposed) return;
      _user = user;
      _status = AuthStatus.authenticated;
      _error = null;
      _notify();
      onAuthenticated?.call(user);
    } on ApiError catch (e) {
      if (_disposed) return;
      if (e.status == 401 || e.status == 403) {
        // Session invalid/revoked; ApiClient already cleared tokens.
        _user = null;
        _status = AuthStatus.unauthenticated;
        _error = null;
      } else {
        // Transient server/network/rate-limit error: KEEP cached tokens so the
        // session can be restored once the server is reachable again.
        _status = AuthStatus.unauthenticated;
        _error = e.message;
      }
    } catch (_) {
      if (_disposed) return;
      _status = AuthStatus.unauthenticated;
      _error = 'Не удалось подключиться к серверу MusicBox';
    }
    _notify();
  }

  Future<bool> login(String username, String password) async {
    _error = null;
    _notice = null;
    try {
      final result = await _api.login(username, password);
      if (_disposed) return false;
      _user = result.user;
      _status = AuthStatus.authenticated;
      _notify();
      onAuthenticated?.call(result.user);
      return true;
    } on ApiError catch (e) {
      if (_disposed) return false;
      _error = e.status == 0 ? e.message : e.message;
    } catch (_) {
      if (_disposed) return false;
      _error = 'Не удалось подключиться к серверу';
    }
    _notify();
    return false;
  }

  Future<bool> register(
      String username, String password, String displayName) async {
    _error = null;
    _notice = null;
    try {
      final result = await _api.register(username, password, displayName);
      if (_disposed) return false;
      _user = result.user;
      _status = AuthStatus.authenticated;
      _notify();
      onAuthenticated?.call(result.user);
      return true;
    } on ApiError catch (e) {
      if (_disposed) return false;
      _error = e.message;
    } catch (_) {
      if (_disposed) return false;
      _error = 'Не удалось подключиться к серверу';
    }
    _notify();
    return false;
  }

  Future<void> logout() async {
    // ApiClient.logout() clears tokens in finally and emits onSessionEnded
    // (synchronously), which stops playback and disconnects WebSocket.
    await _api.logout();
    if (_disposed) return;
    _user = null;
    _status = AuthStatus.unauthenticated;
    _error = null;
    _notify();
  }

  /// After server-side password change (which revokes ALL sessions), drop local
  /// session tokens, stop playback/WS via onSessionEnded and show login notice.
  Future<void> completePasswordChange() async {
    await _api.clearSession();
    if (_disposed) return;
    _user = null;
    _status = AuthStatus.unauthenticated;
    _error = null;
    _notice = 'Пароль изменён. Войдите с новым паролем.';
    _notify();
  }

  /// Switches backend server cleanly: stops playback, disconnects WS, clears
  /// old tokens, and returns to `LoginScreen` for the new server.
  Future<void> switchServer(String base) async {
    await _api.switchServer(base);
    if (_disposed) return;
    _user = null;
    _status = AuthStatus.unauthenticated;
    _error = null;
    _notify();
  }

  Future<void> refreshUser() async {
    try {
      final user = await _api.me();
      if (_disposed) return;
      _user = user;
      _notify();
    } catch (_) {
      // keep last known user
    }
  }

  Future<void> updateDisplayName(String name) async {
    final user = await _api.updateMe(displayName: name);
    if (_disposed) return;
    _user = user;
    _notify();
  }

  Future<void> updateSettings(Map<String, dynamic> patch) async {
    final user = await _api.updateMe(settings: patch);
    if (_disposed) return;
    _user = user;
    _notify();
  }

  @override
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    _sessionSub?.cancel();
    _sessionSub = null;
    super.dispose();
  }
}
