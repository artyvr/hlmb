import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/api_client.dart';
import '../core/i18n.dart';
import '../state/providers.dart';
import 'theme.dart';
import 'widgets.dart';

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
    if (mounted) setState(() => _loadingSessions = true);
    try {
      final sessions = await ref.read(apiProvider).mySessions();
      if (mounted) setState(() => _sessions = sessions);
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(
            content: Text(userErrorText(e, 'Не удалось загрузить сессии'))));
      }
    } finally {
      if (mounted) setState(() => _loadingSessions = false);
    }
  }

  void _snack(String text) {
    if (mounted) {
      ScaffoldMessenger.of(context)
          .showSnackBar(SnackBar(content: Text(text)));
    }
  }

  @override
  Widget build(BuildContext context) {
    final auth = ref.watch(authProvider);
    final player = ref.watch(playerProvider);
    final eq = ref.watch(eqProvider);
    final caps = player.capabilities;
    final user = auth.user;
    final currentFlavor = catppuccinFlavorNotifier.value;
    final scheme = Theme.of(context).colorScheme;

    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Text('Профиль и настройки',
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: Theme.of(context)
                .textTheme
                .headlineSmall
                ?.copyWith(fontWeight: FontWeight.w700)),
        const SizedBox(height: 16),
        _Card(
          title: 'Аккаунт',
          child:
              Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(user?.label ?? 'Не выполнен вход',
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: Theme.of(context).textTheme.titleMedium),
            Text('${user?.username ?? ''} · ${roleLabel(user?.role)}',
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(color: scheme.outline)),
            const SizedBox(height: 12),
            TextField(
                controller: _displayName,
                maxLength: 128,
                decoration:
                    const InputDecoration(labelText: 'Отображаемое имя')),
            const SizedBox(height: 8),
            Align(
              alignment: Alignment.centerLeft,
              child: FilledButton(
                onPressed: () async {
                  try {
                    await ref
                        .read(authProvider)
                        .updateDisplayName(_displayName.text.trim());
                    _snack('Профиль сохранён');
                  } catch (e) {
                    _snack(userErrorText(e, 'Не удалось сохранить профиль'));
                  }
                },
                child: const Text('Сохранить профиль'),
              ),
            ),
          ]),
        ),
        _Card(
          title: 'Оформление',
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text('Тема Catppuccin',
                  style: TextStyle(fontWeight: FontWeight.w600, color: scheme.outline, fontSize: 13)),
              const SizedBox(height: 10),
              for (final f in CatppuccinFlavor.values) ...[
                _FlavorTile(
                  flavor: f,
                  selected: currentFlavor == f,
                  onTap: () => saveThemeFlavor(f),
                ),
                const SizedBox(height: 8),
              ],
              Text(
                'Тема синхронизируется с вашим аккаунтом и веб-версией MusicBox.',
                style: TextStyle(fontSize: 12, color: scheme.outline),
              ),
            ],
          ),
        ),
        _Card(
          title: 'Сервер',
          child:
              Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            TextField(
              controller: _serverUrl,
              decoration: const InputDecoration(
                  labelText: 'Адрес сервера MusicBox',
                  hintText: 'http://192.168.1.10:8080'),
            ),
            const SizedBox(height: 10),
            Wrap(spacing: 8, runSpacing: 8, children: [
              FilledButton.tonal(
                onPressed: () async {
                  final value =
                      _serverUrl.text.trim().replaceFirst(RegExp(r'/+$'), '');
                  if (value.isEmpty ||
                      !value.startsWith(RegExp(r'https?://'))) {
                    _snack('Введите корректный адрес вида http:// или https://');
                    return;
                  }
                  await saveServerUrl(value);
                  final changed = value != ref.read(configProvider).apiBase;
                  if (changed) {
                    await ref.read(authProvider).switchServer(value);
                  }
                  _snack(changed
                      ? 'Адрес сервера изменён. Войдите на новом сервере.'
                      : 'Адрес сервера не изменился');
                },
                child: const Text('Сохранить адрес сервера'),
              ),
              TextButton(
                  onPressed: () => _loadSessions(),
                  child: const Text('Обновить сессии')),
            ]),
          ]),
        ),
        _Card(
          title: 'Смена пароля',
          child: Column(children: [
            TextField(
                controller: _currentPassword,
                obscureText: true,
                decoration:
                    const InputDecoration(labelText: 'Текущий пароль')),
            const SizedBox(height: 10),
            TextField(
                controller: _newPassword,
                obscureText: true,
                decoration: const InputDecoration(labelText: 'Новый пароль')),
            const SizedBox(height: 6),
            Align(
              alignment: Alignment.centerLeft,
              child: Text('Минимум 8 символов. После смены пароля все сессии будут завершены.',
                  style: TextStyle(fontSize: 12, color: scheme.outline)),
            ),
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
                    await ref.read(authProvider).completePasswordChange();
                  } catch (e) {
                    _snack(userErrorText(e, 'Не удалось сменить пароль'));
                  }
                },
                child: const Text('Сменить пароль'),
              ),
            ),
          ]),
        ),
        _Card(
          title: 'Активные сессии',
          child: _loadingSessions
              ? const Padding(
                  padding: EdgeInsets.all(16),
                  child: Center(child: CircularProgressIndicator()))
              : _sessions.isEmpty
                  ? const Text('Активных сессий не найдено.')
                  : Column(
                      children: _sessions
                          .map((s) => ListTile(
                                contentPadding: EdgeInsets.zero,
                                leading: const Icon(Icons.devices_rounded),
                                title: Text(
                                    '${s['device_name'] ?? 'Неизвестное устройство'}',
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis),
                                subtitle: Text(
                                    '${s['ip'] ?? ''} · активна ${relativeTimeRu('${s['last_used_at'] ?? ''}')}',
                                    maxLines: 2,
                                    overflow: TextOverflow.ellipsis),
                                trailing: compactIconButton(
                                  icon: Icons.logout_rounded,
                                  tooltip: 'Завершить сессию',
                                  onPressed: () async {
                                    try {
                                      await ref
                                          .read(apiProvider)
                                          .revokeMySession('${s['id']}');
                                      _snack('Сессия завершена');
                                      await _loadSessions();
                                    } catch (e) {
                                      _snack(userErrorText(
                                          e, 'Не удалось завершить сессию'));
                                    }
                                  },
                                ),
                              ))
                          .toList(),
                    ),
        ),
        _Card(
          title: 'Возможности платформы',
          child: Column(
            children: [
              _capRow('Платформа', '${caps.label} (${caps.audioEngine})'),
              _capRow('Фоновое воспроизведение', caps.backgroundPlaybackLabel),
              _capRow(
                'Экран блокировки / кнопки плеера',
                !caps.lockScreenControls
                    ? 'Недоступно'
                    : (player.mediaControlsActive
                        ? 'Поддерживается (активно)'
                        : 'Поддерживается (подключится при запуске)'),
              ),
              _capRow(
                'Аппаратный эквалайзер (10 полос)',
                !caps.nativeEq
                    ? 'Недоступен (настройки синхронизируются без DSP)'
                    : (eq.nativeActive
                        ? 'Активен в аудиосессии'
                        : (eq.audioSessionId != null
                            ? 'Не поддерживается аудиотрактом устройства'
                            : 'Доступен при старте воспроизведения')),
              ),
              _capRow(
                  'Бесшовный переход (gapless)',
                  caps.gapless
                      ? 'Поддерживается'
                      : 'Не гарантируется (переход между треками на уровне приложения)'),
              _capRow('Кроссфейд',
                  caps.appLevelCrossfade ? 'Поддерживается' : 'Недоступно'),
              const SizedBox(height: 8),
              Text(
                'MusicBox воспроизводит оригинал с однократным переходом на MP3, если поток недоступен. '
                'Громкость, качество, тема Catppuccin и эквалайзер синхронизируются с вашим аккаунтом между устройствами. '
                'Обработка эквалайзера отображается как активная только после реального подключения эффекта к аудиосессии.',
                style: TextStyle(color: scheme.outline, height: 1.4, fontSize: 12.5),
              ),
            ],
          ),
        ),
        const SizedBox(height: 8),
        FilledButton.tonalIcon(
          onPressed: () async {
            await ref.read(authProvider).logout();
          },
          icon: const Icon(Icons.logout_rounded),
          label: const Text('Выйти из аккаунта'),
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
          Expanded(flex: 2, child: Text(name, softWrap: true)),
          const SizedBox(width: 12),
          Expanded(
            flex: 3,
            child: Text(
              value,
              textAlign: TextAlign.right,
              softWrap: true,
              style: TextStyle(color: Theme.of(context).colorScheme.outline),
            ),
          ),
        ],
      ),
    );
  }
}

class _FlavorTile extends StatelessWidget {
  const _FlavorTile(
      {required this.flavor, required this.selected, required this.onTap});

  final CatppuccinFlavor flavor;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final p = flavor.palette;
    final scheme = Theme.of(context).colorScheme;
    return Material(
      color: selected
          ? scheme.primary.withValues(alpha: 0.12)
          : scheme.surfaceContainerHigh,
      borderRadius: BorderRadius.circular(12),
      child: InkWell(
        borderRadius: BorderRadius.circular(12),
        onTap: onTap,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(12),
            border: Border.all(
                color: selected ? scheme.primary : Theme.of(context).dividerColor,
                width: selected ? 1.5 : 1),
          ),
          child: Row(
            children: [
              Icon(
                  flavor.isDark
                      ? Icons.dark_mode_outlined
                      : Icons.light_mode_outlined,
                  size: 20,
                  color: selected ? scheme.primary : scheme.outline),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(flavor.label,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                            fontWeight: FontWeight.w600,
                            fontSize: 13.5,
                            color: selected ? scheme.primary : scheme.onSurface)),
                    const SizedBox(height: 5),
                    Row(
                      children: [
                        for (final hex in flavor.swatches)
                          Padding(
                            padding: const EdgeInsets.only(right: 5),
                            child: Container(
                              width: 14,
                              height: 14,
                              decoration: BoxDecoration(
                                color: hex,
                                shape: BoxShape.circle,
                                border: Border.all(
                                    color: p.text.withValues(alpha: 0.15)),
                              ),
                            ),
                          ),
                      ],
                    ),
                  ],
                ),
              ),
              if (selected)
                Icon(Icons.check_circle_rounded,
                    size: 20, color: scheme.primary),
            ],
          ),
        ),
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
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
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
