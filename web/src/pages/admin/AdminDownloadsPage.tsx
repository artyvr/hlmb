import { useEffect, useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { api } from '../../api/client';
import type { ClientDownloadsUpdateRequest, DownloadSource } from '../../api/types';
import { Icon } from '../../components/Icon';
import { formatDateTime } from '../../utils/format';
import { configToForm, defaultDownloadsForm, toUpdateBody, validateDownloadsForm } from '../../utils/downloadLinks';
import { useAsync } from '../../utils/useAsync';

export function AdminDownloadsPage() {
  const state = useAsync(() => api.clientDownloads(), []);
  const [form, setForm] = useState<ClientDownloadsUpdateRequest | null>(null);
  const [savedUpdatedAt, setSavedUpdatedAt] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (state.data) {
      setForm(configToForm(state.data));
      setSavedUpdatedAt(state.data.updated_at);
    }
  }, [state.data]);

  const updateRoot = (value: string) => {
    setForm((f) => (f ? { ...f, github_releases_url: value } : f));
    setNotice(null);
  };

  const updatePlatform = (index: number, field: string, value: string) => {
    setForm((f) => {
      if (!f) return f;
      const next = f.platforms.map((p, i) => (i === index ? { ...p, [field]: value } : p));
      return { ...f, platforms: next };
    });
    setNotice(null);
    setError(null);
  };

  const onSave = (e: FormEvent) => {
    e.preventDefault();
    if (!form || busy) return;
    setError(null);
    setNotice(null);
    const validationError = validateDownloadsForm(form);
    if (validationError) {
      setError(validationError);
      return;
    }
    setBusy(true);
    void api
      .adminUpdateClientDownloads(toUpdateBody(form))
      .then((saved) => {
        setForm(configToForm(saved));
        setSavedUpdatedAt(saved.updated_at);
        setNotice('Ссылки на скачивание клиентов сохранены');
        state.reload();
      })
      .catch((err) => {
        setError(err instanceof Error ? err.message : 'Не удалось сохранить ссылки');
      })
      .finally(() => setBusy(false));
  };

  return (
    <div>
      <div className="admin-panel">
        <div className="section-header">
          <h2 style={{ marginBottom: 0 }}>Ссылки на скачивание клиентов</h2>
          <div className="spacer" />
          <Link className="btn small" to="/downloads">
            <Icon name="download" size={14} /> Открыть страницу скачивания
          </Link>
        </div>
        <p className="track-sub" style={{ whiteSpace: 'normal', overflowWrap: 'anywhere', marginBottom: 10 }}>
          Здесь настраиваются ссылки, которые пользователи видят на странице «Скачать клиенты». Для каждой платформы можно указать и ссылку с GitHub, и локальную ссылку, а также выбрать источник по умолчанию (выделенную кнопку).
        </p>
        <div style={{ fontSize: 13, color: 'var(--text-muted)', overflowWrap: 'anywhere' }}>
          <strong style={{ color: 'var(--text)' }}>Локальная раздача без GitHub:</strong> положите пакеты (<span className="mono">.apk</span>, <span className="mono">.zip</span>, <span className="mono">.deb</span>, <span className="mono">.tar.gz</span>) в папку <span className="mono">downloads/</span> рядом с <span className="mono">docker-compose.yml</span> на сервере (она монтируется в контейнер как <span className="mono">/downloads</span>) и укажите локальную ссылку вида <span className="mono">/api/v1/client-downloads/files/&lt;имя файла&gt;</span>. Путь в контейнере: <span className="mono">/downloads</span>. Также поддерживаются обычные ссылки на сервер в локальной сети, например <span className="mono">http://192.168.1.10:8080/clients/musicbox.apk</span>.
        </div>
      </div>

      {(state.error || error) && <div className="error-banner" role="alert">{error || state.error}</div>}
      {notice && <div className="success-banner" role="status">{notice}</div>}
      {state.loading && !form && <div className="center-state">Загрузка ссылок…</div>}

      {form && (
        <form onSubmit={onSave}>
          <div className="admin-panel">
            <div className="field" style={{ marginBottom: 0 }}>
              <label className="label" htmlFor="dl-github-releases-url">Ссылка на страницу релизов GitHub</label>
              <input
                id="dl-github-releases-url"
                className="input"
                type="text"
                value={form.github_releases_url}
                onChange={(e) => updateRoot(e.target.value)}
                placeholder="https://github.com/artyvr/hlmb/releases"
              />
            </div>
          </div>

          {form.platforms.map((p, idx) => (
            <div className="admin-panel" key={p.platform}>
              <div className="section-header">
                <h2 style={{ marginBottom: 0 }}>{p.title || p.platform}</h2>
                <span className="badge">{(p.platform).toUpperCase()}</span>
                <div className="spacer" />
                <span style={{ fontSize: 12, color: 'var(--text-muted)' }}>Основной: {p.primary_source === 'github' ? 'GitHub' : 'локальный'}</span>
              </div>
              <div className="admin-form-grid" style={{ marginBottom: 12 }}>
                <div className="field">
                  <label className="label" htmlFor={`dl-title-${p.platform}`}>Название для пользователей</label>
                  <input
                    id={`dl-title-${p.platform}`}
                    className="input"
                    value={p.title}
                    maxLength={80}
                    onChange={(e) => updatePlatform(idx, 'title', e.target.value)}
                  />
                </div>
                <div className="field">
                  <label className="label" htmlFor={`dl-version-${p.platform}`}>Подпись версии</label>
                  <input
                    id={`dl-version-${p.platform}`}
                    className="input"
                    value={p.version_label}
                    maxLength={80}
                    onChange={(e) => updatePlatform(idx, 'version_label', e.target.value)}
                    placeholder="1.1.0"
                  />
                </div>
                <div className="field">
                  <label className="label" htmlFor={`dl-source-${p.platform}`}>Источник по умолчанию</label>
                  <select
                    id={`dl-source-${p.platform}`}
                    className="select"
                    value={p.primary_source}
                    onChange={(e) => updatePlatform(idx, 'primary_source', e.target.value as DownloadSource)}
                  >
                    <option value="github">GitHub Releases</option>
                    <option value="local">Локальный источник</option>
                  </select>
                </div>
              </div>
              <div className="field">
                <label className="label" htmlFor={`dl-gh-${p.platform}`}>Ссылка на скачивание с GitHub</label>
                <input
                  id={`dl-gh-${p.platform}`}
                  className="input mono"
                  type="text"
                  value={p.github_url}
                  onChange={(e) => updatePlatform(idx, 'github_url', e.target.value)}
                  placeholder="https://github.com/artyvr/hlmb/releases/download/v1.1.0/..."
                />
              </div>
              <div className="field">
                <label className="label" htmlFor={`dl-loc-${p.platform}`}>Локальная ссылка (сервер или LAN)</label>
                <input
                  id={`dl-loc-${p.platform}`}
                  className="input mono"
                  type="text"
                  value={p.local_url}
                  onChange={(e) => updatePlatform(idx, 'local_url', e.target.value)}
                  placeholder="/api/v1/client-downloads/files/... или http://192.168.1.10/..."
                />
              </div>
              <div className="field" style={{ marginBottom: 0 }}>
                <label className="label" htmlFor={`dl-hint-${p.platform}`}>Подсказка под названием (необязательно)</label>
                <input
                  id={`dl-hint-${p.platform}`}
                  className="input"
                  value={p.hint}
                  maxLength={300}
                  onChange={(e) => updatePlatform(idx, 'hint', e.target.value)}
                  placeholder="Описание пакета для пользователей"
                />
              </div>
            </div>
          ))}

          <div className="admin-panel">
            <div className="row">
              <button type="submit" className="btn primary" disabled={busy}>
                <Icon name="check" size={15} /> {busy ? 'Сохранение…' : 'Сохранить ссылки'}
              </button>
              <button
                type="button"
                className="btn"
                disabled={busy}
                onClick={() => {
                  setForm(defaultDownloadsForm());
                  setError(null);
                  setNotice('В форму подставлены стандартные ссылки — нажмите «Сохранить ссылки», чтобы применить их');
                }}
              >
                <Icon name="refresh" size={14} /> Вернуть стандартные ссылки
              </button>
              <button
                type="button"
                className="btn ghost"
                disabled={busy}
                onClick={() => {
                  if (state.data) {
                    setForm(configToForm(state.data));
                    setError(null);
                    setNotice(null);
                  }
                }}
              >
                Отменить изменения
              </button>
            </div>
            {savedUpdatedAt && (
              <div style={{ marginTop: 10, fontSize: 12, color: 'var(--text-muted)' }}>
                Последнее сохранение: {formatDateTime(savedUpdatedAt)}
              </div>
            )}
          </div>
        </form>
      )}
    </div>
  );
}
