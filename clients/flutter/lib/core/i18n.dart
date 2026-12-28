import 'dart:math' as math;

/// Russian pluralization (one / few / many) with correct 11–14 teen handling.
String pluralRu(int n, String one, String few, String many) {
  final abs = n.abs() % 100;
  final last = abs % 10;
  if (abs > 10 && abs < 20) return many;
  if (last == 1) return one;
  if (last >= 2 && last <= 4) return few;
  return many;
}

/// Formats an integer with Russian thousands separator (non-breaking space).
String formatNumberRu(int n) {
  final digits = n.abs().toString();
  final buf = StringBuffer();
  for (var i = 0; i < digits.length; i++) {
    if (i > 0 && (digits.length - i) % 3 == 0) buf.write('\u00A0');
    buf.write(digits[i]);
  }
  return n < 0 ? '-$buf' : buf.toString();
}

String countPhrase(int n, String one, String few, String many) =>
    '${formatNumberRu(n)} ${pluralRu(n, one, few, many)}';

String tracksCount(int n) => countPhrase(n, 'трек', 'трека', 'треков');
String albumsCount(int n) => countPhrase(n, 'альбом', 'альбома', 'альбомов');
String artistsCount(int n) => countPhrase(n, 'исполнитель', 'исполнителя', 'исполнителей');
String secondsPhrase(int n) => countPhrase(n, 'секунда', 'секунды', 'секунд');

String roleLabel(String? role) {
  switch (role) {
    case 'admin':
      return 'Администратор';
    case 'user':
      return 'Пользователь';
    default:
      return (role == null || role.isEmpty) ? '—' : role;
  }
}

/// Display label for stream quality/transcode values. Stored keys stay English.
String qualityLabel(String q) {
  switch (q) {
    case 'original':
      return 'Оригинал';
    case 'mp3':
      return 'MP3 192k';
    case 'aac':
      return 'AAC 192k';
    case 'opus':
      return 'Opus 192k';
    case 'flac':
      return 'FLAC (без потерь)';
    case 'high':
      return 'Высокое (MP3 320k)';
    case 'medium':
      return 'Среднее (MP3 192k)';
    case 'low':
      return 'Низкое (MP3 128k)';
    default:
      return q;
  }
}

String repeatModeLabel({required bool repeatOne, required bool repeatAll}) {
  if (repeatOne) return 'повтор одного трека';
  if (repeatAll) return 'повтор списка';
  return 'выключен';
}

const Map<String, String> _presetLabels = {
  'Flat': 'Ровный',
  'Bass Boost': 'Усиление баса',
  'Treble Boost': 'Высокие частоты',
  'Vocal': 'Вокал',
  'Rock': 'Рок',
  'Electronic': 'Электроника',
  'Classical': 'Классика',
  'Acoustic': 'Акустика',
  'Loudness': 'Тембр (громкость)',
  'Custom': 'Свой',
};

/// Russian display name for EQ preset; server/JSON key stays [name].
String presetLabel(String? name) {
  if (name == null || name.isEmpty) return 'Ровный';
  return _presetLabels[name] ?? name;
}

String _pluralSecondsWord(int n) {
  final abs = n % 100;
  final last = n % 10;
  if (abs > 10 && abs < 20) return 'секунд';
  if (last == 1) return 'секунду';
  if (last >= 2 && last <= 4) return 'секунды';
  return 'секунд';
}

const Map<String, String> _codeMessages = {
  'invalid_credentials': 'Неверное имя пользователя или пароль',
  'invalid_token': 'Сессия истекла или недействительна. Войдите снова',
  'token_expired': 'Срок действия токена истёк',
  'unauthorized': 'Требуется вход в учётную запись',
  'forbidden': 'Недостаточно прав для выполнения действия',
  'not_found': 'Запрашиваемый объект не найден',
  'conflict': 'Конфликт данных: объект уже существует или был изменён',
  'username_taken': 'Это имя пользователя уже занято',
  'registration_disabled':
      'Регистрация на сервере отключена. Попросите администратора создать учётную запись',
  'self_lockout':
      'Нельзя понизить права, отключить или заблокировать собственную учётную запись администратора',
  'self_delete': 'Нельзя удалить собственную учётную запись',
  'validation_error': 'Проверьте правильность заполненных полей',
  'too_many_requests': 'Слишком много запросов. Подождите немного и повторите попытку',
  'rate_limit_exceeded': 'Превышен лимит запросов. Повторите попытку позже',
  'stream_limit_reached':
      'Достигнут лимит одновременных потоков на сервере. Повторите чуть позже',
  'transcoding_busy':
      'Транскодирование временно занято. Повторите попытку через пару секунд или выберите оригинал',
  'transcode_failed':
      'Не удалось перекодировать аудио. Попробуйте оригинальное качество',
  'not_supported': 'Операция не поддерживается сервером',
  'method_not_allowed': 'Метод не поддерживается',
  'service_unavailable': 'Сервис временно недоступен. Повторите попытку чуть позже',
  'internal_error': 'Внутренняя ошибка сервера. Повторите попытку позже',
  'request_timeout': 'Время ожидания ответа истекло. Повторите попытку',
  'timeout': 'Превышено время ожидания ответа. Проверьте соединение и повторите попытку',
  'refresh_timeout': 'Время ожидания обновления сессии истекло. Повторите попытку',
  'request_canceled': 'Запрос отменён',
  'network_error':
      'Не удалось подключиться к серверу. Проверьте адрес сервера и сетевое соединение',
  'invalid_response': 'Сервер вернул некорректный ответ',
  'request_failed': 'Не удалось выполнить запрос',
};

bool _hasCyrillic(String s) => RegExp(r'[А-Яа-яЁё]').hasMatch(s);

/// Localizes backend error code/message into Russian without leaking raw English.
String localizeApiMessage(
  String code,
  int status, [
  String serverMessage = '',
  double? retryAfter,
]) {
  final msgLower = serverMessage.toLowerCase();
  final retrySuffix = (retryAfter != null && retryAfter.isFinite && retryAfter > 0)
      ? ' (через ${retryAfter.ceil()} ${_pluralSecondsWord(retryAfter.ceil())})'
      : '';

  if (msgLower.contains('current password') ||
      msgLower.contains('wrong password') ||
      msgLower.contains('password is incorrect')) {
    return 'Неверный текущий пароль';
  }
  if (code == 'invalid_credentials' ||
      (status == 401 && msgLower.contains('invalid username'))) {
    return 'Неверное имя пользователя или пароль';
  }
  if (code == 'too_many_requests' ||
      code == 'rate_limit_exceeded' ||
      status == 429) {
    return 'Слишком много попыток входа или запросов. Попробуйте позже$retrySuffix';
  }
  if (code == 'validation_error' || code == 'request_failed') {
    if (msgLower.contains('password') &&
        (msgLower.contains('min') ||
            msgLower.contains('length') ||
            msgLower.contains('short') ||
            msgLower.contains('8'))) {
      return 'Пароль должен содержать от 8 до 256 символов';
    }
    if (msgLower.contains('username') &&
        (msgLower.contains('length') ||
            msgLower.contains('taken') ||
            msgLower.contains('characters'))) {
      return 'Имя пользователя должно быть от 3 до 64 символов (буквы, цифры, точка, дефис, подчёркивание)';
    }
    if (msgLower.contains('year')) return 'Укажите корректный год';
  }

  final byCode = _codeMessages[code];
  if (byCode != null && code != 'request_failed') return byCode;

  if (_hasCyrillic(serverMessage)) return serverMessage;

  if (status == 413) return 'Размер запроса превышает допустимый лимит сервера (413)';
  if (status == 502) {
    return 'Шлюз сервера временно недоступен (502). Повторите попытку позже';
  }
  if (status == 503) {
    return 'Сервис временно недоступен (503). Повторите попытку чуть позже';
  }
  if (status == 504) {
    return 'Шлюз сервера не ответил вовремя (504). Повторите попытку позже';
  }
  if (status >= 500) {
    return 'Сервер временно недоступен ($status). Повторите попытку чуть позже';
  }
  if (status == 404) return _codeMessages['not_found']!;
  if (status == 400 || status == 422) return _codeMessages['validation_error']!;
  if (status == 401) return _codeMessages['unauthorized']!;
  if (status == 403) return _codeMessages['forbidden']!;
  if (status == 409) return _codeMessages['conflict']!;
  return _codeMessages['request_failed']!;
}

const List<String> _monthsShortRu = [
  'янв.', 'февр.', 'мар.', 'апр.', 'мая', 'июн.',
  'июл.', 'авг.', 'сент.', 'окт.', 'нояб.', 'дек.',
];

String _two(int v) => v.toString().padLeft(2, '0');

/// Formats ISO timestamp like `27 дек. 2026 г., 14:05` in local time (ru-RU).
String formatDateTimeRu(String? iso) {
  if (iso == null || iso.isEmpty) return '—';
  final dt = DateTime.tryParse(iso)?.toLocal();
  if (dt == null) return '—';
  return '${_two(dt.day)} ${_monthsShortRu[dt.month - 1]} ${dt.year} г., ${_two(dt.hour)}:${_two(dt.minute)}';
}

/// Russian relative time (`только что`, `5 минут назад`, `2 часа назад`...).
String relativeTimeRu(String? iso, {DateTime? now}) {
  if (iso == null || iso.isEmpty) return '';
  final dt = DateTime.tryParse(iso);
  if (dt == null) return '';
  final ref = (now ?? DateTime.now()).toUtc();
  final diffSec = ref.difference(dt.toUtc()).inSeconds;
  if (diffSec < 60) return 'только что';
  final min = (diffSec ~/ 60).clamp(1, 1 << 31);
  if (min < 60) return '$min ${pluralRu(min, 'минуту', 'минуты', 'минут')} назад';
  final hours = min ~/ 60;
  if (hours < 24) return '$hours ${pluralRu(hours, 'час', 'часа', 'часов')} назад';
  final days = hours ~/ 24;
  if (days < 31) return '$days ${pluralRu(days, 'день', 'дня', 'дней')} назад';
  final local = dt.toLocal();
  return '${_two(local.day)} ${_monthsShortRu[local.month - 1]} ${local.year}';
}

/// Binary bytes formatted in Russian (`1,5 МБ`, `12 КБ`).
String formatBytesRu(num bytes) {
  if (!bytes.isFinite || bytes <= 0) return '0 Б';
  const units = ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'];
  final idx = math.min((math.log(bytes) / math.log(1024)).floor(), units.length - 1);
  final value = bytes / math.pow(1024, idx);
  final str = (value >= 10 || idx == 0)
      ? value.round().toString()
      : value.toStringAsFixed(1).replaceAll('.', ',');
  return '$str ${units[idx]}';
}
