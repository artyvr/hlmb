import { describe, expect, it } from 'vitest';
import { localizeApiMessage } from './apiErrors';
import { albumsCount, artistsCount, pluralRu, presetLabel, qualityLabel, roleLabel, scanStatusLabel, secondsPhrase, tracksCount } from './i18n';

describe('Russian pluralization & labels', () => {
  it('pluralizes tracks/albums/artists correctly including teens 11–14', () => {
    expect(tracksCount(0)).toBe('0 треков');
    expect(tracksCount(1)).toBe('1 трек');
    expect(tracksCount(2)).toBe('2 трека');
    expect(tracksCount(4)).toBe('4 трека');
    expect(tracksCount(5)).toBe('5 треков');
    expect(tracksCount(11)).toBe('11 треков');
    expect(tracksCount(14)).toBe('14 треков');
    expect(tracksCount(21)).toBe('21 трек');
    expect(tracksCount(22)).toBe('22 трека');
    expect(pluralRu(111, 'трек', 'трека', 'треков')).toBe('треков');
    expect(albumsCount(4)).toBe('4 альбома');
    expect(artistsCount(1)).toBe('1 исполнитель');
  });

  it('formats Russian seconds and labels without English UI words', () => {
    expect(secondsPhrase(1)).toBe('1 секунда');
    expect(secondsPhrase(3)).toBe('3 секунды');
    expect(secondsPhrase(11)).toBe('11 секунд');
    expect(roleLabel('admin')).toBe('Администратор');
    expect(roleLabel('user')).toBe('Пользователь');
    expect(qualityLabel('original')).toBe('Оригинал');
    expect(presetLabel('Flat')).toBe('Ровный');
    expect(presetLabel('Bass Boost')).toBe('Усиление баса');
    expect(scanStatusLabel('completed')).toBe('Завершено');
  });
});

describe('API error localization', () => {
  const isRussianOnly = (s: string) => /[А-Яа-яЁё]/.test(s) && !/[A-Za-z]{4,}\s+[A-Za-z]{4,}/.test(s.replace(/Web Audio|Play|Original/g, ''));

  it('maps all backend error codes to Russian strings, never leaking raw English', () => {
    const codes = [
      'conflict', 'forbidden', 'internal_error', 'invalid_credentials', 'invalid_token', 'method_not_allowed',
      'not_found', 'not_supported', 'registration_disabled', 'request_canceled', 'request_timeout', 'self_delete',
      'self_lockout', 'service_unavailable', 'stream_limit_reached', 'too_many_requests', 'unauthorized',
      'username_taken', 'validation_error', 'unknown_code_xyz',
    ];
    for (const c of codes) {
      const m = localizeApiMessage(c, 400, 'some internal english database failure message detail');
      expect(isRussianOnly(m), `code ${c} localized: ${m}`).toBe(true);
    }
  });

  it('localizes wrong current password and adds retry-after hint in Russian', () => {
    expect(localizeApiMessage('invalid_credentials', 401, 'invalid current password')).toBe('Неверный текущий пароль');
    expect(localizeApiMessage('invalid_credentials', 401, 'bad login')).toBe('Неверное имя пользователя или пароль');
    expect(localizeApiMessage('too_many_requests', 429, 'too many', 5)).toContain('секунд');
  });
});
