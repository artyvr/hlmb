import type { StreamQuality } from '../player/PlayerContext';
import type { RepeatMode } from '../player/PlayerContext';

/** Russian pluralization (one, few, many) with correct 11–14 teen handling. */
export function pluralRu(n: number, one: string, few: string, many: string): string {
  const abs = Math.abs(Math.trunc(n)) % 100;
  const last = abs % 10;
  if (abs > 10 && abs < 20) return many;
  if (last === 1) return one;
  if (last >= 2 && last <= 4) return few;
  return many;
}

export function countPhrase(n: number, one: string, few: string, many: string): string {
  return `${n.toLocaleString('ru-RU')} ${pluralRu(n, one, few, many)}`;
}

export const tracksCount = (n: number) => countPhrase(n, 'трек', 'трека', 'треков');
export const albumsCount = (n: number) => countPhrase(n, 'альбом', 'альбома', 'альбомов');
export const artistsCount = (n: number) => countPhrase(n, 'исполнитель', 'исполнителя', 'исполнителей');

export function secondsPhrase(n: number): string {
  return countPhrase(n, 'секунда', 'секунды', 'секунд');
}

export function roleLabel(role?: string): string {
  if (role === 'admin') return 'Администратор';
  if (role === 'user') return 'Пользователь';
  return role || '—';
}

export function qualityLabel(q: StreamQuality | string): string {
  switch (q) {
    case 'original': return 'Оригинал';
    case 'mp3': return 'MP3 192k';
    case 'aac': return 'AAC 192k';
    case 'opus': return 'Opus 192k';
    default: return q;
  }
}

export function repeatLabel(mode: string): string {
  switch (mode) {
    case 'off': return 'выключен';
    case 'all': return 'повтор списка';
    case 'one': return 'повтор трека';
    default: return mode;
  }
}

export type { RepeatMode };

const PRESET_LABELS: Record<string, string> = {
  Flat: 'Ровный',
  'Bass Boost': 'Усиление баса',
  'Treble Boost': 'Высокие частоты',
  Vocal: 'Вокал',
  Rock: 'Рок',
  Electronic: 'Электроника',
  Classical: 'Классика',
  Acoustic: 'Акустика',
  Custom: 'Свой',
};

export function presetLabel(name?: string): string {
  if (!name) return 'Ровный';
  return PRESET_LABELS[name] ?? name;
}

export function scanStatusLabel(status?: string): string {
  switch (status) {
    case 'completed': return 'Завершено';
    case 'running': return 'Выполняется';
    case 'failed': return 'Ошибка';
    case 'cancelled': return 'Отменено';
    case 'partial': return 'Частично';
    default: return status || '—';
  }
}

export function trackStatusLabel(status?: string): string {
  switch (status) {
    case 'active': return 'Активен';
    case 'missing': return 'Отсутствует';
    case 'deleted': return 'Удалён';
    default: return status || '—';
  }
}
