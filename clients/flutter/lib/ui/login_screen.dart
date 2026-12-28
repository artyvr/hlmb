import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';
import 'theme.dart';
import 'widgets.dart';

class LoginScreen extends ConsumerStatefulWidget {
  const LoginScreen({super.key});

  @override
  ConsumerState<LoginScreen> createState() => _LoginScreenState();
}

class _LoginScreenState extends ConsumerState<LoginScreen> {
  final _formKey = GlobalKey<FormState>();
  final _username = TextEditingController();
  final _password = TextEditingController();
  final _displayName = TextEditingController();
  final _serverUrl = TextEditingController();
  bool _registering = false;
  bool _showServer = false;
  bool _submitting = false;

  @override
  void initState() {
    super.initState();
    _serverUrl.text = ref.read(configProvider).apiBase;
  }

  @override
  void dispose() {
    _username.dispose();
    _password.dispose();
    _displayName.dispose();
    _serverUrl.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    if (!_formKey.currentState!.validate()) return;
    final base = _serverUrl.text.trim().replaceFirst(RegExp(r'/+$'), '');
    if (base != ref.read(configProvider).apiBase) {
      await saveServerUrl(base);
      await ref.read(authProvider).switchServer(base);
    }
    if (!mounted) return;
    setState(() => _submitting = true);
    final auth = ref.read(authProvider);
    if (_registering) {
      await auth.register(
        _username.text.trim(),
        _password.text,
        _displayName.text.trim(),
      );
    } else {
      await auth.login(_username.text.trim(), _password.text);
    }
    if (mounted) {
      setState(() => _submitting = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final auth = ref.watch(authProvider);
    final scheme = Theme.of(context).colorScheme;
    final ctp = catppuccinFlavorNotifier.value.palette;
    return Scaffold(
      body: Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(24),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 420),
            child: Form(
              key: _formKey,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Row(
                    children: [
                      const MusicBoxLogo(size: 44),
                      const SizedBox(width: 12),
                      Expanded(
                        child: Text('MusicBox',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: Theme.of(context)
                                .textTheme
                                .headlineMedium
                                ?.copyWith(fontWeight: FontWeight.w800)),
                      ),
                      IconButton(
                        onPressed: () => toggleThemeFlavor(),
                        tooltip: 'Переключить светлую и тёмную тему',
                        icon: Icon(
                            catppuccinFlavorNotifier.value.isDark
                                ? Icons.light_mode_outlined
                                : Icons.dark_mode_outlined,
                            color: scheme.primary),
                      ),
                    ],
                  ),
                  const SizedBox(height: 16),
                  Text(
                    _registering ? 'Создать аккаунт' : 'С возвращением',
                    style: Theme.of(context)
                        .textTheme
                        .headlineSmall
                        ?.copyWith(fontWeight: FontWeight.w700),
                  ),
                  const SizedBox(height: 6),
                  Text('Ваша музыка на своём сервере — везде, где вы есть',
                      style: Theme.of(context)
                          .textTheme
                          .bodyMedium
                          ?.copyWith(color: scheme.outline)),
                  const SizedBox(height: 24),
                  TextFormField(
                    controller: _username,
                    textInputAction: TextInputAction.next,
                    decoration: const InputDecoration(
                        labelText: 'Имя пользователя',
                        prefixIcon: Icon(Icons.person_outline_rounded)),
                    validator: (v) => (v == null || v.trim().isEmpty)
                        ? 'Введите имя пользователя'
                        : null,
                  ),
                  const SizedBox(height: 12),
                  TextFormField(
                    controller: _password,
                    obscureText: true,
                    decoration: const InputDecoration(
                        labelText: 'Пароль',
                        prefixIcon: Icon(Icons.lock_outline_rounded)),
                    validator: (v) => (v == null || v.length < 4)
                        ? 'Введите пароль'
                        : null,
                    onFieldSubmitted: (_) => _submit(),
                  ),
                  if (_registering) ...[
                    const SizedBox(height: 12),
                    TextFormField(
                      controller: _displayName,
                      decoration: const InputDecoration(
                          labelText: 'Отображаемое имя (необязательно)',
                          prefixIcon: Icon(Icons.badge_outlined)),
                    ),
                  ],
                  const SizedBox(height: 8),
                  TextButton(
                    onPressed: () => setState(() => _showServer = !_showServer),
                    child: Row(
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        Icon(Icons.dns_outlined, size: 18, color: scheme.primary),
                        const SizedBox(width: 8),
                        Flexible(
                          child: Text(
                            _showServer
                                ? 'Скрыть адрес сервера'
                                : 'Сервер: ${_serverUrl.text}',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                      ],
                    ),
                  ),
                  if (_showServer)
                    Padding(
                      padding: const EdgeInsets.only(top: 8),
                      child: TextFormField(
                        controller: _serverUrl,
                        decoration: const InputDecoration(
                          labelText: 'Адрес сервера',
                          hintText: 'http://192.168.1.10:8080',
                          prefixIcon: Icon(Icons.link_rounded),
                        ),
                        keyboardType: TextInputType.url,
                        validator: (v) {
                          final uri = Uri.tryParse(v ?? '');
                          if (uri == null ||
                              (uri.scheme != 'http' && uri.scheme != 'https') ||
                              uri.host.isEmpty) {
                            return 'Введите адрес вида http://хост:порт';
                          }
                          return null;
                        },
                      ),
                    ),
                  if (auth.notice != null) ...[
                    const SizedBox(height: 12),
                    Container(
                      padding: const EdgeInsets.all(12),
                      decoration: BoxDecoration(
                        color: ctp.green.withValues(alpha: 0.14),
                        borderRadius: BorderRadius.circular(12),
                        border: Border.all(
                            color: ctp.green.withValues(alpha: 0.35)),
                      ),
                      child: Row(
                        children: [
                          Icon(Icons.check_circle_outline_rounded,
                              size: 20, color: ctp.green),
                          const SizedBox(width: 10),
                          Expanded(
                            child: Text(auth.notice!,
                                softWrap: true,
                                style: TextStyle(color: scheme.onSurface)),
                          ),
                        ],
                      ),
                    ),
                  ],
                  if (auth.error != null) ...[
                    const SizedBox(height: 12),
                    Semantics(
                      liveRegion: true,
                      child: Material(
                        color: scheme.errorContainer,
                        borderRadius: BorderRadius.circular(12),
                        child: Padding(
                          padding: const EdgeInsets.all(12),
                          child: Row(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Icon(Icons.error_outline_rounded,
                                  size: 20, color: scheme.onErrorContainer),
                              const SizedBox(width: 10),
                              Expanded(
                                child: Text(auth.error!,
                                    softWrap: true,
                                    style: TextStyle(
                                        color: scheme.onErrorContainer)),
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  ],
                  const SizedBox(height: 20),
                  FilledButton(
                    onPressed: _submitting ? null : _submit,
                    child: _submitting
                        ? const SizedBox(
                            height: 20,
                            width: 20,
                            child: CircularProgressIndicator(strokeWidth: 2))
                        : Text(_registering ? 'Регистрация' : 'Войти'),
                  ),
                  const SizedBox(height: 8),
                  Wrap(
                    alignment: WrapAlignment.center,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: [
                      Text(_registering ? 'Уже есть аккаунт?' : 'Нет аккаунта?',
                          style: TextStyle(color: scheme.outline, fontSize: 13)),
                      TextButton(
                        onPressed: () =>
                            setState(() => _registering = !_registering),
                        child: Text(
                            _registering ? 'Войти' : 'Регистрация'),
                      ),
                    ],
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}
