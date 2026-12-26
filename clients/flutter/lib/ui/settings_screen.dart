import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';
import 'theme.dart';

class SettingsScreen extends ConsumerStatefulWidget {
  const SettingsScreen({super.key});

  @override
  ConsumerState<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends ConsumerState<SettingsScreen> {
  final _displayName = TextEditingController();
  final _currentPassword = TextEditingController();
  final _newPassword = TextEditingController();
  final _serverUrl = TextEditingController();
  List<Map<String, dynamic>> _sessions = [];
  bool _loadingSessions = false;

  @override
  void initState() {
    super.initState();
    final user = ref.read(authProvider).user;
    _displayName.text = user?.displayName ?? '';
    _serverUrl.text = ref.read(configProvider).apiBase;
    _loadSessions();
  }

  @override
  void dispose() {
    _displayName.dispose();
    _currentPassword.dispose();
    _newPassword.dispose();
    _serverUrl.dispose();
    super.dispose();
  }

  Future<void> _loadSessions() async {
    setState(() => _loadingSessions = true);
    try {
      final sessions = await ref.read(apiProvider).mySessions();
      if (mounted) setState(() => _sessions = sessions);
    } catch (_) {
      // best-effort
    } finally {
      if (mounted) setState(() => _loadingSessions = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final auth = ref.watch(authProvider);
    final player = ref.watch(playerProvider);
    final eq = ref.watch(eqProvider);
    final caps = player.capabilities;
    final user = auth.user;
    final mode = themeModeNotifier.value;
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Text('Settings',
            style: Theme.of(context)
                .textTheme
                .headlineSmall
                ?.copyWith(fontWeight: FontWeight.w700)),
        const SizedBox(height: 16),
        _Card(
          title: 'Profile',
          child:
              Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(user?.label ?? 'Not signed in',
                style: Theme.of(context).textTheme.titleMedium),
            Text('${user?.username ?? ''} · ${user?.role ?? ''}',
                style: TextStyle(color: Theme.of(context).colorScheme.outline)),
            const SizedBox(height: 12),
            TextField(
                controller: _displayName,
                decoration: const InputDecoration(labelText: 'Display name')),
            const SizedBox(height: 10),
            Align(
              alignment: Alignment.centerLeft,
              child: FilledButton(
                onPressed: () async {
                  await ref
                      .read(authProvider)
                      .updateDisplayName(_displayName.text.trim());
                  if (context.mounted) {
                    ScaffoldMessenger.of(context).showSnackBar(
                        const SnackBar(content: Text('Profile updated')));
                  }
                },
                child: const Text('Save profile'),
              ),
            ),
          ]),
        ),
        _Card(
          title: 'Appearance',
          child: SegmentedButton<ThemeMode>(
            segments: const [
              ButtonSegment(
                  value: ThemeMode.dark,
                  label: Text('Dark'),
                  icon: Icon(Icons.dark_mode_outlined)),
              ButtonSegment(
                  value: ThemeMode.light,
                  label: Text('Light'),
                  icon: Icon(Icons.light_mode_outlined)),
              ButtonSegment(
                  value: ThemeMode.system,
                  label: Text('System'),
                  icon: Icon(Icons.settings_suggest_outlined)),
            ],
            selected: {mode},
            onSelectionChanged: (s) async {
              await saveThemeMode(s.first);
              if (mounted) setState(() {});
            },
          ),
        ),
        _Card(
          title: 'Server',
          child:
              Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            TextField(
              controller: _serverUrl,
              decoration: const InputDecoration(
                  labelText: 'MusicBox server URL',
                  hintText: 'http://192.168.1.10:8080'),
            ),
            const SizedBox(height: 10),
            Wrap(spacing: 8, children: [
              FilledButton.tonal(
                onPressed: () async {
                  final value =
                      _serverUrl.text.trim().replaceFirst(RegExp(r'/+$'), '');
                  if (value.isEmpty ||
                      !value.startsWith(RegExp(r'https?://'))) {
                    if (context.mounted) {
                      ScaffoldMessenger.of(context).showSnackBar(
                        const SnackBar(
                            content:
                                Text('Enter a valid http:// or https:// URL')),
                      );
                    }
                    return;
                  }
                  await saveServerUrl(value);
                  final changed = value != ref.read(configProvider).apiBase;
                  if (changed) {
                    // Stops playback, disconnects old WS, clears old server tokens
                    // and navigates back to LoginScreen for the new server.
                    await ref.read(authProvider).switchServer(value);
                  }
                  if (context.mounted) {
                    ScaffoldMessenger.of(context).showSnackBar(
                      SnackBar(
                        content: Text(changed
                            ? 'Server URL changed. Sign in to the new server.'
                            : 'Server URL unchanged.'),
                      ),
                    );
                  }
                },
                child: const Text('Save server URL'),
              ),
              TextButton(
                  onPressed: () => _loadSessions(),
                  child: const Text('Refresh sessions')),
            ]),
          ]),
        ),
        _Card(
          title: 'Change password',
          child: Column(children: [
            TextField(
                controller: _currentPassword,
                obscureText: true,
                decoration:
                    const InputDecoration(labelText: 'Current password')),
            const SizedBox(height: 10),
            TextField(
                controller: _newPassword,
                obscureText: true,
                decoration: const InputDecoration(labelText: 'New password')),
            const SizedBox(height: 10),
            Align(
              alignment: Alignment.centerLeft,
              child: FilledButton(
                onPressed: () async {
                  try {
                    await ref.read(apiProvider).changePassword(
                        _currentPassword.text, _newPassword.text);
                    _currentPassword.clear();
                    _newPassword.clear();
                    // Server revokes ALL sessions on password change: end local
                    // session too so playback stops and user lands on LoginScreen.
                    await ref.read(authProvider).completePasswordChange();
                  } catch (e) {
                    if (context.mounted) {
                      ScaffoldMessenger.of(context)
                          .showSnackBar(SnackBar(content: Text('$e')));
                    }
                  }
                },
                child: const Text('Change password'),
              ),
            ),
          ]),
        ),
        _Card(
          title: 'Active sessions',
          child: _loadingSessions
              ? const Padding(
                  padding: EdgeInsets.all(16),
                  child: CircularProgressIndicator())
              : _sessions.isEmpty
                  ? const Text('No sessions found.')
                  : Column(
                      children: _sessions
                          .map((s) => ListTile(
                                contentPadding: EdgeInsets.zero,
                                leading: const Icon(Icons.devices),
                                title: Text(
                                    '${s['device_name'] ?? 'Unknown device'}'),
                                subtitle: Text(
                                    '${s['ip'] ?? ''} · last used ${s['last_used_at'] ?? ''}'),
                                trailing: IconButton(
                                  icon: const Icon(Icons.logout),
                                  tooltip: 'Revoke session',
                                  onPressed: () async {
                                    await ref
                                        .read(apiProvider)
                                        .revokeMySession('${s['id']}');
                                    await _loadSessions();
                                  },
                                ),
                              ))
                          .toList(),
                    ),
        ),
        _Card(
          title: 'Platform capabilities',
          child: Column(
            children: [
              _capRow('Platform', '${caps.label} (${caps.audioEngine})'),
              _capRow('Background playback', caps.backgroundPlaybackLabel),
              _capRow(
                'Lock screen / media controls',
                !caps.lockScreenControls
                    ? 'Not available'
                    : (player.mediaControlsActive
                        ? 'Supported (active)'
                        : 'Supported (connects on startup)'),
              ),
              _capRow(
                'Native 10-band EQ',
                !caps.nativeEq
                    ? 'Not available (preferences synced only, no DSP)'
                    : (eq.nativeActive
                        ? 'Active on this audio session'
                        : (eq.audioSessionId != null
                            ? 'Not supported by this device audio HAL'
                            : 'Available on playback start (Android audio effect)')),
              ),
              _capRow(
                  'Gapless',
                  caps.gapless
                      ? 'Supported'
                      : 'Not guaranteed (app-level queue advance)'),
              _capRow('Crossfade',
                  caps.appLevelCrossfade ? 'Supported' : 'Not available'),
              const SizedBox(height: 8),
              Text(
                'MusicBox streams originals first with one-time MP3 transcode fallback. '
                'Volume, quality, and EQ preferences sync to your account and across devices. '
                'EQ DSP is only reported active when the native effect attaches to a real audio session.',
                style: TextStyle(color: Theme.of(context).colorScheme.outline),
              ),
            ],
          ),
        ),
        const SizedBox(height: 8),
        FilledButton.tonalIcon(
          onPressed: () async {
            await ref.read(authProvider).logout();
          },
          icon: const Icon(Icons.logout),
          label: const Text('Sign out'),
        ),
        const SizedBox(height: 24),
      ],
    );
  }

  Widget _capRow(String name, String value) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 6),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(flex: 2, child: Text(name)),
          const SizedBox(width: 12),
          Expanded(
            flex: 3,
            child: Text(
              value,
              textAlign: TextAlign.right,
              style: TextStyle(color: Theme.of(context).colorScheme.outline),
            ),
          ),
        ],
      ),
    );
  }
}

class _Card extends StatelessWidget {
  const _Card({required this.title, required this.child});
  final String title;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    return Card(
      margin: const EdgeInsets.only(bottom: 14),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(title,
              style: Theme.of(context)
                  .textTheme
                  .titleMedium
                  ?.copyWith(fontWeight: FontWeight.w700)),
          const SizedBox(height: 12),
          child,
        ]),
      ),
    );
  }
}
