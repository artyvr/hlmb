import type { ClientDownloadsConfig, ClientDownloadsUpdateRequest } from '../api/types';

/** Default links matching backend defaultClientDownloads(). */
export const DEFAULT_DOWNLOADS_CONFIG: ClientDownloadsUpdateRequest = {
  github_releases_url: 'https://github.com/artyvr/hlmb/releases',
  platforms: [
    {
      platform: 'android',
      title: 'Android',
      version_label: '1.1.0',
      github_url: 'https://github.com/artyvr/hlmb/releases/download/v1.1.0/musicbox-1.1.0-android-universal.apk',
      local_url: '/api/v1/client-downloads/files/musicbox-1.1.0-android-universal.apk',
      primary_source: 'github',
      hint: 'Универсальный APK для большинства смартфонов Android',
    },
    {
      platform: 'windows',
      title: 'Windows',
      version_label: '1.1.0 (x64)',
      github_url: 'https://github.com/artyvr/hlmb/releases/download/v1.1.0/musicbox-1.1.0-windows-x64.zip',
      local_url: '/api/v1/client-downloads/files/musicbox-1.1.0-windows-x64.zip',
      primary_source: 'github',
      hint: 'Портативный архив ZIP для Windows 10/11 x64',
    },
    {
      platform: 'linux',
      title: 'Linux',
      version_label: '1.1.0 (amd64)',
      github_url: 'https://github.com/artyvr/hlmb/releases/download/v1.1.0/musicbox_1.1.0_amd64.deb',
      local_url: '/api/v1/client-downloads/files/musicbox_1.1.0_amd64.deb',
      primary_source: 'github',
      hint: 'Пакет .deb для Debian/Ubuntu x86_64',
    },
  ],
};

export function defaultDownloadsForm(): ClientDownloadsUpdateRequest {
  return JSON.parse(JSON.stringify(DEFAULT_DOWNLOADS_CONFIG)) as ClientDownloadsUpdateRequest;
}

/**
 * Sanitize a configured download link before rendering in <a href>.
 * Only http(s) URLs or server-relative paths starting with a single '/' are allowed.
 */
export function safeDownloadHref(raw: string | undefined | null): string | null {
  if (!raw || typeof raw !== 'string') return null;
  const v = raw.trim();
  if (!v || /[\s\u0000-\u001f]/.test(v)) return null;
  if (v.startsWith('/')) {
    return v.startsWith('//') || v.length < 2 ? null : v;
  }
  try {
    const u = new URL(v);
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return null;
    return u.host ? v : null;
  } catch {
    return null;
  }
}

export function isValidDownloadInputUrl(raw: string, allowEmpty: boolean): boolean {
  if (!raw.trim()) return allowEmpty;
  return safeDownloadHref(raw) !== null;
}

/** Returns a Russian error message when invalid, or null when the form can be saved. */
export function validateDownloadsForm(form: ClientDownloadsUpdateRequest): string | null {
  const releasesUrl = form.github_releases_url.trim();
  if (!isValidDownloadInputUrl(releasesUrl, true)) {
    return 'Ссылка на релизы GitHub должна быть http(s)-ссылкой, путём от / или пустой';
  }
  if (releasesUrl.length > 2048) {
    return 'Ссылка на релизы GitHub слишком длинная (максимум 2048 символов)';
  }
  if (!Array.isArray(form.platforms) || form.platforms.length !== 3) {
    return 'Должны быть заполнены ровно 3 платформы: Android, Windows и Linux';
  }
  const ids = new Set<string>();
  for (const p of form.platforms) {
    if (p.platform !== 'android' && p.platform !== 'windows' && p.platform !== 'linux') {
      return `Неподдерживаемая платформа: ${String(p.platform)}`;
    }
    if (ids.has(p.platform)) {
      return `Платформа указана повторно: ${p.platform}`;
    }
    ids.add(p.platform);
    const title = p.title.trim();
    if (!title || title.length > 80) {
      return `Название для ${p.platform} обязательно (от 1 до 80 символов)`;
    }
    if ((p.version_label ?? '').trim().length > 80) {
      return `Подпись версии для ${p.platform} слишком длинная (максимум 80 символов)`;
    }
    if ((p.hint ?? '').trim().length > 300) {
      return `Подсказка для ${p.platform} слишком длинная (максимум 300 символов)`;
    }
    if (!isValidDownloadInputUrl(p.github_url ?? '', true)) {
      return `Ссылка GitHub для ${p.title} должна быть http(s)-ссылкой или путём от / без пробелов`;
    }
    if (!isValidDownloadInputUrl(p.local_url ?? '', true)) {
      return `Локальная ссылка для ${p.title} должна быть http(s)-ссылкой или путём от / (одиночный слэш, без //)`;
    }
    if (p.github_url.trim().length > 2048 || p.local_url.trim().length > 2048) {
      return `Ссылка для ${p.title} слишком длинная (максимум 2048 символов)`;
    }
    if (!p.github_url.trim() && !p.local_url.trim()) {
      return `Для ${p.title} нужно указать хотя бы одну ссылку: GitHub или локальную`;
    }
    if (p.primary_source !== 'github' && p.primary_source !== 'local') {
      return `Источник по умолчанию для ${p.title} должен быть GitHub или локальный`;
    }
  }
  return null;
}

export function toUpdateBody(form: ClientDownloadsUpdateRequest): ClientDownloadsUpdateRequest {
  const byId = new Map(form.platforms.map((p) => [p.platform, p]));
  const order: Array<'android' | 'windows' | 'linux'> = ['android', 'windows', 'linux'];
  return {
    github_releases_url: form.github_releases_url.trim(),
    platforms: order.map((id) => {
      const p = byId.get(id)!;
      const github_url = (p.github_url ?? '').trim();
      const local_url = (p.local_url ?? '').trim();
      let primary_source = p.primary_source;
      if (primary_source === 'local' && !local_url && github_url) primary_source = 'github';
      if (primary_source === 'github' && !github_url && local_url) primary_source = 'local';
      return {
        platform: p.platform,
        title: (p.title ?? '').trim(),
        version_label: (p.version_label ?? '').trim(),
        github_url,
        local_url,
        primary_source,
        hint: (p.hint ?? '').trim(),
      };
    }),
  };
}

export function configToForm(cfg: ClientDownloadsConfig): ClientDownloadsUpdateRequest {
  return {
    github_releases_url: cfg.github_releases_url ?? '',
    platforms: cfg.platforms.map((p) => ({ ...p })),
  };
}
