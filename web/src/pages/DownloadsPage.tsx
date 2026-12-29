import { Link } from 'react-router-dom';
import { api } from '../api/client';
import { useAuth } from '../auth/AuthContext';
import { Icon, type IconName } from '../components/Icon';
import { safeDownloadHref } from '../utils/downloadLinks';
import { formatDateTime } from '../utils/format';
import { useAsync } from '../utils/useAsync';

const platformIcons: Record<string, IconName> = {
  android: 'download',
  windows: 'server',
  linux: 'server',
};

const sourceLabels: Record<string, string> = {
  github: 'GitHub Releases',
  local: 'Локальный источник',
};

export function DownloadsPage() {
  const { user } = useAuth();
  const state = useAsync(() => api.clientDownloads(), []);
  const data = state.data;

  return (
    <div className="content">
      <div className="section-header">
        <div style={{ minWidth: 0 }}>
          <h1>Скачать клиенты</h1>
          <p className="track-sub" style={{ marginTop: 4, overflowWrap: 'anywhere', whiteSpace: 'normal' }}>
            Приложения MusicBox для Android, Windows и Linux. Доступны скачивание с GitHub и локальная загрузка с этого сервера или из вашей сети.
          </p>
        </div>
        <div className="spacer" />
        {data && safeDownloadHref(data.github_releases_url) && (
          <a className="btn" href={safeDownloadHref(data.github_releases_url)!} target="_blank" rel="noopener noreferrer">
            <Icon name="link" size={15} /> Все релизы на GitHub
          </a>
        )}
        {user?.role === 'admin' && (
          <Link className="btn ghost small" to="/admin/downloads">
            <Icon name="edit" size={14} /> Редактировать ссылки
          </Link>
        )}
      </div>

      {state.error && (
        <div className="error-banner" role="alert">
          <span>{state.error}</span>
          <button className="btn small" onClick={state.reload}>Повторить</button>
        </div>
      )}
      {state.loading && !data && <div className="center-state">Загрузка ссылок на скачивание…</div>}

      {data && (
        <>
          <div className="grid wide" style={{ gridTemplateColumns: 'repeat(auto-fit, minmax(min(280px, 100%), 1fr))' }}>
            {data.platforms.map((p) => {
              const gh = safeDownloadHref(p.github_url);
              const loc = safeDownloadHref(p.local_url);
              const ghPrimary = p.primary_source === 'github';
              return (
                <div className="admin-panel" key={p.platform} style={{ marginBottom: 0, display: 'flex', flexDirection: 'column', gap: 10 }}>
                  <div className="row" style={{ justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
                    <h2 style={{ margin: 0, display: 'flex', alignItems: 'center', gap: 8, fontSize: 18, minWidth: 0 }}>
                      <Icon name={platformIcons[p.platform] ?? 'download'} size={20} />
                      <span style={{ overflowWrap: 'anywhere' }}>{p.title}</span>
                    </h2>
                    {p.version_label && <span className="pill">{p.version_label}</span>}
                  </div>

                  {p.hint && (
                    <p className="track-sub" style={{ margin: 0, whiteSpace: 'normal', overflowWrap: 'anywhere' }}>
                      {p.hint}
                    </p>
                  )}

                  <div style={{ fontSize: 12.5, color: 'var(--text-muted)' }}>
                    Основной источник: <strong>{sourceLabels[p.primary_source] ?? p.primary_source}</strong>
                  </div>

                  <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 'auto', paddingTop: 6, minWidth: 0 }}>
                    {gh && (
                      <a
                        className={`btn ${ghPrimary ? 'primary' : ''}`}
                        href={gh}
                        target="_blank"
                        rel="noopener noreferrer"
                        aria-label={`Скачать ${p.title} с GitHub`}
                      >
                        <Icon name="download" size={15} /> Скачать с GitHub
                      </a>
                    )}
                    {loc && (
                      <a
                        className={`btn ${!ghPrimary ? 'primary' : ''}`}
                        href={loc}
                        {...(loc.startsWith('/') ? { download: '' } : { target: '_blank', rel: 'noopener noreferrer' })}
                        aria-label={`Скачать ${p.title} локально`}
                      >
                        <Icon name="server" size={15} /> Скачать локально
                      </a>
                    )}
                    {!gh && !loc && (
                      <div className="badge warn">Ссылки для этой платформы пока не заданы администратором</div>
                    )}
                  </div>
                </div>
              );
            })}
          </div>

          <div className="admin-panel" style={{ marginTop: 20, fontSize: 13, color: 'var(--text-muted)' }}>
            <div style={{ overflowWrap: 'anywhere' }}>
              <strong style={{ color: 'var(--text)' }}>О локальной установке.</strong> Архив для Windows распакуйте целиком в отдельную папку и запустите <span className="mono">musicbox.exe</span>.
              Для Linux пакет <span className="mono">.deb</span> устанавливается командой <span className="mono">sudo apt install ./пакет.deb</span>. Для Android откройте скачанный APK и разрешите установку из этого источника.
              Локальные ссылки ведут на файлы, размещённые администратором сервера (папка <span className="mono">downloads/</span> на сервере).
            </div>
            {data.updated_at && (
              <div style={{ marginTop: 8 }}>Ссылки обновлены: {formatDateTime(data.updated_at)}</div>
            )}
          </div>
        </>
      )}
    </div>
  );
}
