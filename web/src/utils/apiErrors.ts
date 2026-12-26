/** Russian localization of API error codes/messages so users never see raw English strings. */

const CODE_MESSAGES: Record<string, string> = {
  invalid_credentials: 'Неверное имя пользователя или пароль',
  invalid_token: 'Сессия истекла или недействительна. Войдите снова',
  token_expired: 'Срок действия токена истёк',
  unauthorized: 'Требуется вход в учётную запись',
  forbidden: 'Недостаточно прав для выполнения действия',
  not_found: 'Запрашиваемый объект не найден',
  conflict: 'Конфликт данных: объект уже существует или был изменён',
  username_taken: 'Это имя пользователя уже занято',
  registration_disabled: 'Регистрация на сервере отключена. Попросите администратора создать учётную запись',
  self_lockout: 'Нельзя понизить права, отключить или заблокировать собственную учётную запись администратора',
  self_delete: 'Нельзя удалить собственную учётную запись',
  validation_error: 'Проверьте правильность заполненных полей',
  too_many_requests: 'Слишком много запросов. Подождите немного и повторите попытку',
  rate_limit_exceeded: 'Превышен лимит запросов. Повторите попытку позже',
  stream_limit_reached: 'Достигнут лимит одновременных потоков на сервере. Повторите чуть позже',
  transcoding_busy: 'Транскодирование временно занято. Повторите попытку через пару секунд или выберите оригинал',
  transcode_failed: 'Не удалось перекодировать аудио. Попробуйте оригинальное качество',
  not_supported: 'Операция не поддерживается сервером',
  method_not_allowed: 'Метод не поддерживается',
  service_unavailable: 'Сервис временно недоступен. Повторите попытку чуть позже',
  internal_error: 'Внутренняя ошибка сервера. Повторите попытку позже',
  request_timeout: 'Время ожидания ответа истекло. Повторите попытку',
  timeout: 'Превышено время ожидания ответа. Проверьте соединение и повторите попытку',
  request_canceled: 'Запрос отменён',
  network_error: 'Не удалось подключиться к серверу. Проверьте сетевое соединение и попробуйте снова',
  invalid_response: 'Сервер вернул некорректный ответ',
  request_failed: 'Не удалось выполнить запрос',
};

function hasCyrillic(s: string): boolean {
  return /[А-Яа-яЁё]/.test(s);
}

export function localizeApiMessage(code: string, status: number, serverMessage = '', retryAfter?: number): string {
  const msgLower = serverMessage.toLowerCase();
  const retrySuffix = retryAfter && Number.isFinite(retryAfter) && retryAfter > 0
    ? ` (через ${Math.ceil(retryAfter)} ${pluralSecondsWord(Math.ceil(retryAfter))})`
    : '';

  // Specific auth messages (wrong current password on change-password -> 401 with code invalid_credentials)
  if (msgLower.includes('current password') || msgLower.includes('wrong password') || msgLower.includes('password is incorrect')) {
    return 'Неверный текущий пароль';
  }
  if (code === 'invalid_credentials' || (status === 401 && msgLower.includes('invalid username'))) {
    return 'Неверное имя пользователя или пароль';
  }
  if (code === 'too_many_requests' || code === 'rate_limit_exceeded' || status === 429) {
    return `Слишком много попыток входа или запросов. Попробуйте позже${retrySuffix}`;
  }
  if (code === 'validation_error' || code === 'request_failed') {
    if (msgLower.includes('password')) {
      if (msgLower.includes('min') || msgLower.includes('length') || msgLower.includes('short') || msgLower.includes('8')) {
        return 'Пароль должен содержать от 8 до 256 символов';
      }
    }
    if (msgLower.includes('username') && (msgLower.includes('length') || msgLower.includes('taken') || msgLower.includes('characters'))) {
      return 'Имя пользователя должно быть от 3 до 64 символов (буквы, цифры, точка, дефис, подчёркивание)';
    }
    if (msgLower.includes('year')) return 'Укажите корректный год';
    if (msgLower.includes('track') && (msgLower.includes('exist') || msgLower.includes('not found'))) {
      return 'Один или несколько выбранных треков не найдены в библиотеке';
    }
  }

  const byCode = CODE_MESSAGES[code];
  if (byCode && code !== 'request_failed') return byCode;

  if (hasCyrillic(serverMessage)) return serverMessage;

  if (status === 413) return 'Размер запроса превышает допустимый лимит сервера (413)';
  if (status === 502) return 'Шлюз сервера временно недоступен (502). Повторите попытку позже';
  if (status === 503) return 'Сервис временно недоступен (503). Повторите попытку чуть позже';
  if (status === 504) return 'Шлюз сервера не ответил вовремя (504). Повторите попытку позже';
  if (status >= 500) return `Сервер временно недоступен (${status}). Повторите попытку чуть позже`;
  if (status === 404) return CODE_MESSAGES.not_found;
  if (status === 400 || status === 422) return CODE_MESSAGES.validation_error;
  if (status === 401) return CODE_MESSAGES.unauthorized;
  if (status === 403) return CODE_MESSAGES.forbidden;
  return serverMessage && hasCyrillic(serverMessage) ? serverMessage : CODE_MESSAGES.request_failed;
}

function pluralSecondsWord(n: number): string {
  const abs = n % 100;
  const last = n % 10;
  if (abs > 10 && abs < 20) return 'секунд';
  if (last === 1) return 'секунду';
  if (last >= 2 && last <= 4) return 'секунды';
  return 'секунд';
}
