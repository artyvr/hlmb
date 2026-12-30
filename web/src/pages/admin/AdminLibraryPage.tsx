import { useEffect, useState, type FormEvent } from 'react';
import { api, type TrackMetadataPatch } from '../../api/client';
import type { AdminTrackInfo, ScanError, ScanRun } from '../../api/types';
import type { DuplicateReport } from '../../api/client';
import { Icon } from '../../components/Icon';
import { formatDateTime, formatDuration, relativeTime } from '../../utils/format';
import { pluralRu, scanStatusLabel, trackStatusLabel } from '../../utils/i18n';
import { useAsync } from '../../utils/useAsync';
import { useEventRefresh } from '../../ws/useEvents';

type ScanSummary = {
  run?: ScanRun;
  roots_scanned?: number;
};

export function AdminLibraryPage() {
  const roots = useAsync(() => api.adminRoots(), []);
  const stats = useAsync(() => api.adminLibraryStats(), []);
  const status = useAsync(() => api.adminScanStatus(), []);
  const runs = useAsync(() => api.adminScanRuns(25), []);
  const tracks = useAsync(() => api.adminLibraryTracks(50), []);

  const reloadAll = () => { roots.reload(); stats.reload(); status.reload(); runs.reload(); tracks.reload(); };

  useEventRefresh((event) => event.type.startsWith('library.'), reloadAll, 500);

  const [path, setPath] = useState('');
  const [label, setLabel] = useState('');
  const [scanning, setScanning] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
  const [errorsFor, setErrorsFor] = useState<ScanRun | null>(null);
  const [errors, setErrors] = useState<ScanError[]>([]);
  const [errorsLoading, setErrorsLoading] = useState(false);
  const [metaFor, setMetaFor] = useState<AdminTrackInfo | null>(null);
  const [metaTitle, setMetaTitle] = useState('');
  const [metaArtist, setMetaArtist] = useState('');
  const [metaAlbum, setMetaAlbum] = useState('');
  const [metaGenre, setMetaGenre] = useState('');
  const [metaYear, setMetaYear] = useState('');
  const [notice, setNotice] = useState<string | null>(null);
  const [dups, setDups] = useState<DuplicateReport | null>(null);
  const [dupsLoading, setDupsLoading] = useState(false);
  const [reprocessingId, setReprocessingId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!errorsFor && !metaFor) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      setErrorsFor(null);
      setMetaFor(null);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [errorsFor, metaFor]);

  const runAction = async (fn: () => Promise<unknown>, ok: string) => {
    setError(null); setNotice(null);
    try {
      await fn();
      setNotice(ok);
      reloadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Запрос не выполнен');
    }
  };

  const addRoot = (e: FormEvent) => {
    e.preventDefault();
    void runAction(async () => {
      await api.adminCreateRoot({ path: path.trim(), label: label.trim() });
      setPath(''); setLabel('');
    }, 'Корень библиотеки добавлен');
  };

  const triggerScan = (rootId?: string) => {
    setError(null); setNotice(null); setScanning(true);
    void api.adminTriggerScan(rootId)
      .then((res) => {
        const summary = res.summary as ScanSummary | null;
        const run = summary?.run;
        setNotice(run
          ? `Сканирование завершено: добавлено ${run.tracks_added}, обновлено ${run.tracks_updated}, удалено ${run.tracks_removed}, ${pluralRu(run.errors_count, 'ошибка', 'ошибки', 'ошибок')}: ${run.errors_count}`
          : 'Сканирование завершено');
        reloadAll();
      })
      .catch((err) => setError(err instanceof Error ? err.message : 'Сканирование не выполнено'))
      .finally(() => setScanning(false));
  };

  const showErrors = async (run: ScanRun) => {
    setErrorsFor(run);
    setErrors([]);
    setErrorsLoading(true);
    try {
      const res = await api.adminScanErrors(run.id);
      setErrors(res.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Не удалось загрузить ошибки сканирования');
    } finally {
      setErrorsLoading(false);
    }
  };

  const reprocessTrack = async (t: AdminTrackInfo) => {
    setReprocessingId(t.id);
    setError(null);
    setNotice(null);
    try {
      const out = await api.adminReprocessFile({ track_id: t.id });
      const labels: Record<string, string> = {
        added: 'файл добавлен в библиотеку',
        updated: 'метаданные файла повторно прочитаны',
        missing: 'файл отсутствует на диске — трек отмечен как missing',
        unchanged: 'файл не изменился',
        skipped: 'формат файла пропущен',
        error: `ошибка обработки: ${out.error || 'неизвестная ошибка'}`,
      };
      setNotice(`Пересканирование «${out.path}»: ${labels[out.action] || out.action}`);
      reloadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Не удалось пересканировать файл');
    } finally {
      setReprocessingId(null);
    }
  };

  const loadDuplicates = async () => {
    setDupsLoading(true);
    setError(null);
    try {
      setDups(await api.adminLibraryDuplicates(50));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Не удалось проверить дубликаты');
    } finally {
      setDupsLoading(false);
    }
  };

  const openMeta = (t: AdminTrackInfo) => {
    setMetaFor(t);
    setMetaTitle(t.title ?? '');
    setMetaArtist(t.artist ?? '');
    setMetaAlbum(t.album ?? '');
    setMetaGenre(t.genre ?? '');
    setMetaYear(t.year != null ? String(t.year) : '');
    setError(null);
  };

  const saveMetadata = (e: FormEvent) => {
    e.preventDefault();
    if (!metaFor) return;
    const patch: TrackMetadataPatch = {};
    if (metaTitle.trim()) patch.title = metaTitle.trim();
    if (metaArtist.trim()) patch.artist = metaArtist.trim();
    if (metaAlbum.trim()) patch.album = metaAlbum.trim();
    if (metaGenre.trim()) patch.genre = metaGenre.trim();
    if (metaYear.trim() && Number.isFinite(Number(metaYear))) patch.year = Number(metaYear);
    const id = metaFor.id;
    void runAction(async () => {
      await api.adminOverrideMetadata(id, patch);
      setMetaFor(null);
    }, 'Метаданные трека обновлены');
  };

  const resetMetadata = (t: AdminTrackInfo) => {
    void runAction(async () => {
      await api.adminResetMetadata(t.id);
      setMetaFor(null);
    }, 'Переопределение метаданных сброшено — восстановлены данные из файла');
  };

  return (
    <div>
      {error && <div className="error-banner" role="alert">{error}</div>}
      {notice && <div className="success-banner" role="status">{notice}</div>}

      {stats.data && (
        <div className="stat-grid">
          <div className="stat-card"><div className="stat-label">Корни</div><div className="stat-value">{stats.data.roots}</div></div>
          <div className="stat-card"><div className="stat-label">Треки</div><div className="stat-value">{stats.data.tracks.toLocaleString('ru-RU')}</div><div className="stat-sub">отсутствует: {stats.data.missing}</div></div>
          <div className="stat-card"><div className="stat-label">Альбомы</div><div className="stat-value">{stats.data.albums}</div></div>
          <div className="stat-card"><div className="stat-label">Исполнители</div><div className="stat-value">{stats.data.artists}</div></div>
        </div>
      )}

      <div className="admin-panel">
        <div className="section-header">
          <h2>Корни библиотеки</h2>
          <div className="spacer" />
          <button className="btn primary" disabled={scanning || status.data?.running} onClick={() => triggerScan()}>
            {scanning || status.data?.running ? 'Сканирование…' : 'Сканировать все'}
          </button>
          <button className="btn small" onClick={reloadAll}>Обновить</button>
        </div>
        <div className="row" style={{ marginBottom: 16 }}>
          <span className="stat-label">Статус сканирования:</span>
          <span className={`badge ${status.data?.running ? 'warn' : 'ok'}`}>{status.data?.running ? 'Выполняется' : 'Ожидание'}</span>
          {status.data?.last_run && (
            <span className="track-sub" style={{ whiteSpace: 'normal' }}>
              Последний запуск {relativeTime(status.data.last_run.started_at)} ({scanStatusLabel(status.data.last_run.status)})
            </span>
          )}
        </div>

        <form onSubmit={addRoot} className="admin-form-grid" style={{ marginBottom: 18 }}>
          <div className="field">
            <label className="label" htmlFor="root-path">Полный путь к папке</label>
            <input id="root-path" className="input mono" value={path} onChange={(e) => setPath(e.target.value)} placeholder="/music" required />
          </div>
          <div className="field">
            <label className="label" htmlFor="root-label">Подпись (необязательно)</label>
            <input id="root-label" className="input" value={label} onChange={(e) => setLabel(e.target.value)} maxLength={128} />
          </div>
          <div className="field">
            <button className="btn" type="submit" disabled={scanning}>
              <Icon name="plus" size={14} /> Добавить корень
            </button>
          </div>
        </form>

        {roots.error && <div className="error-banner" role="alert">{roots.error}</div>}
        <div className="admin-table-wrap">
          <table className="admin-table">
            <thead>
              <tr><th>Путь</th><th>Подпись</th><th>Статус</th><th>Последний скан</th><th className="actions">Действия</th></tr>
            </thead>
            <tbody>
              {(roots.data?.items ?? []).map((r) => (
                <tr key={r.id}>
                  <td className="mono">{r.path}</td>
                  <td>{r.label || '—'}</td>
                  <td><span className={`badge ${r.is_enabled ? 'ok' : 'warn'}`}>{r.is_enabled ? 'Включён' : 'Отключён'}</span></td>
                  <td style={{ whiteSpace: 'nowrap' }}>{formatDateTime(r.last_scan_at)}</td>
                  <td>
                    <div className="actions">
                      <button className="btn small" disabled={scanning || status.data?.running} onClick={() => triggerScan(r.id)}>Сканировать</button>
                      <button className="btn small" disabled={scanning} onClick={() => void runAction(() => api.adminUpdateRoot(r.id, { is_enabled: !r.is_enabled }), 'Настройки корня обновлены')}>
                        {r.is_enabled ? 'Отключить' : 'Включить'}
                      </button>
                      {confirmDelete === r.id
                        ? <button className="btn small danger" disabled={scanning} onClick={() => void runAction(() => api.adminDeleteRoot(r.id), 'Корень удалён')}>Подтвердить удаление</button>
                        : <button className="btn small danger" disabled={scanning} onClick={() => setConfirmDelete(r.id)}>Удалить</button>}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {roots.data && roots.data.items.length === 0 && <div className="empty-state">Папки библиотеки пока не настроены.</div>}
        </div>
      </div>

      <div className="admin-panel">
        <div className="section-header">
          <h2>Запуски сканирования и ошибки</h2>
          <div className="spacer" />
          <button className="btn small" onClick={() => runs.reload()}>Обновить</button>
        </div>
        <div className="admin-table-wrap">
          <table className="admin-table">
            <thead>
              <tr><th>Начато</th><th>Статус</th><th>Добавлено</th><th>Обновлено</th><th>Удалено</th><th>Ошибок</th><th className="actions">Действия</th></tr>
            </thead>
            <tbody>
              {(runs.data?.items ?? []).map((run) => (
                <tr key={run.id}>
                  <td style={{ whiteSpace: 'nowrap' }}>{formatDateTime(run.started_at)}</td>
                  <td><span className={`badge ${run.status === 'completed' ? 'ok' : 'err'}`}>{scanStatusLabel(run.status)}</span></td>
                  <td>{run.tracks_added}</td>
                  <td>{run.tracks_updated}</td>
                  <td>{run.tracks_removed}</td>
                  <td>{run.errors_count}</td>
                  <td>
                    <div className="actions">
                      <button className="btn small" onClick={() => void showErrors(run)}>Смотреть ошибки</button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {runs.data && runs.data.items.length === 0 && <div className="empty-state">Сканирования ещё не запускались.</div>}
        </div>
      </div>

      {errorsFor && (
        <div className="modal-backdrop" onClick={() => setErrorsFor(null)}>
          <div className="modal" style={{ width: 'min(720px, 100%)' }} onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="Ошибки сканирования">
            <div className="section-header">
              <h2 style={{ fontSize: 19 }}>Ошибки сканирования</h2>
              <div className="spacer" />
              <button className="btn small" onClick={() => setErrorsFor(null)}>Закрыть</button>
            </div>
            <p className="track-sub">Начато {formatDateTime(errorsFor.started_at)} · всего ошибок: {errorsFor.errors_count}</p>
            {errorsLoading && <div className="center-state">Загрузка ошибок…</div>}
            {!errorsLoading && errors.length === 0 && <div className="empty-state">Для этого сканирования ошибок файлов не зафиксировано.</div>}
            <div className="log-list">
              {errors.map((e) => (
                <div className="log-row" key={e.id} style={{ gridTemplateColumns: '1fr' }}>
                  <div className="log-msg mono">{e.path}</div>
                  <div className="log-attrs">{e.error}</div>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}

      <div className="admin-panel">
        <div className="section-header">
          <h2>Дубликаты в библиотеке</h2>
          <div className="spacer" />
          <button className="btn small" disabled={dupsLoading} onClick={() => void loadDuplicates()}>
            {dupsLoading ? 'Проверка…' : 'Найти дубликаты'}
          </button>
        </div>
        <p className="track-sub">Только информационный отчёт: одинаковые ISRC или совпадающие название, исполнитель и длительность (±3 с). Треки автоматически не удаляются.</p>
        {dups && (
          <div>
            <h3 style={{ fontSize: 15 }}>По ISRC ({dups.by_isrc?.length ?? 0})</h3>
            {(dups.by_isrc?.length ?? 0) === 0 && <div className="empty-state">Групп с одинаковым ISRC не найдено.</div>}
            {(dups.by_isrc ?? []).map((g) => (
              <div className="admin-panel" key={`isrc-${g.key}`}>
                <div className="track-title mono">ISRC: {g.key}</div>
                {g.items.map((it) => (
                  <div className="track-sub mono" key={it.id} style={{ whiteSpace: 'normal' }}>{it.title} — {it.artist} ({it.path})</div>
                ))}
              </div>
            ))}
            <h3 style={{ fontSize: 15 }}>По названию, исполнителю и длительности ({dups.by_metadata?.length ?? 0})</h3>
            {(dups.by_metadata?.length ?? 0) === 0 && <div className="empty-state">Возможных дубликатов по метаданным не найдено.</div>}
            {(dups.by_metadata ?? []).map((g) => (
              <div className="admin-panel" key={`meta-${g.key}`}>
                <div className="track-title">{g.key}</div>
                {g.items.map((it) => (
                  <div className="track-sub mono" key={it.id} style={{ whiteSpace: 'normal' }}>{it.album} · {it.path}</div>
                ))}
              </div>
            ))}
          </div>
        )}
      </div>

      {metaFor && (
        <div className="modal-backdrop" onClick={() => setMetaFor(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="Метаданные трека">
            <h2>Метаданные трека</h2>
            <p className="track-sub mono" style={{ whiteSpace: 'normal', marginBottom: 14 }}>{metaFor.path}</p>
            <form onSubmit={saveMetadata}>
              <div className="field">
                <label className="label" htmlFor="meta-title">Название</label>
                <input id="meta-title" className="input" value={metaTitle} onChange={(e) => setMetaTitle(e.target.value)} maxLength={512} />
              </div>
              <div className="field">
                <label className="label" htmlFor="meta-artist">Исполнитель</label>
                <input id="meta-artist" className="input" value={metaArtist} onChange={(e) => setMetaArtist(e.target.value)} maxLength={512} />
              </div>
              <div className="field">
                <label className="label" htmlFor="meta-album">Альбом</label>
                <input id="meta-album" className="input" value={metaAlbum} onChange={(e) => setMetaAlbum(e.target.value)} maxLength={512} />
              </div>
              <div className="row" style={{ alignItems: 'flex-end' }}>
                <div className="field" style={{ flex: 1, minWidth: 120 }}>
                  <label className="label" htmlFor="meta-genre">Жанр</label>
                  <input id="meta-genre" className="input" value={metaGenre} onChange={(e) => setMetaGenre(e.target.value)} maxLength={128} />
                </div>
                <div className="field" style={{ width: 110 }}>
                  <label className="label" htmlFor="meta-year">Год</label>
                  <input id="meta-year" className="input" type="number" min={0} max={3000} value={metaYear} onChange={(e) => setMetaYear(e.target.value)} />
                </div>
              </div>
              <div className="row">
                <button className="btn primary" type="submit">Сохранить</button>
                <button className="btn" type="button" onClick={() => resetMetadata(metaFor)}>Вернуть из тегов</button>
                <button className="btn ghost" type="button" onClick={() => setMetaFor(null)}>Отмена</button>
              </div>
            </form>
          </div>
        </div>
      )}

      <div className="admin-panel">
        <div className="section-header">
          <h2>Последние добавленные треки</h2>
          <div className="spacer" />
          <button className="btn small" onClick={() => tracks.reload()}>Обновить</button>
        </div>
        <div className="admin-table-wrap">
          <table className="admin-table">
            <thead>
              <tr><th>Название</th><th>Исполнитель / альбом</th><th>Формат</th><th>Длительность</th><th>Статус</th><th>Путь</th><th>Действия</th></tr>
            </thead>
            <tbody>
              {(tracks.data?.items ?? []).map((t) => (
                <tr key={t.id}>
                  <td>{t.title || '—'}</td>
                  <td>{t.artist || '—'}{t.album ? ` · ${t.album}` : ''}</td>
                  <td>{t.codec || t.format} {t.bitrate_kbps ? `${t.bitrate_kbps}k` : ''}</td>
                  <td>{formatDuration(t.duration_ms)}</td>
                  <td><span className={`badge ${t.scan_status === 'active' ? 'ok' : 'warn'}`}>{trackStatusLabel(t.scan_status)}</span></td>
                  <td className="mono">{t.path}</td>
                  <td>
                    <div className="actions" style={{ justifyContent: 'flex-start' }}>
                      <button className="btn small" aria-label={`Метаданные: ${t.title || t.path}`} onClick={() => openMeta(t)}>Метаданные</button>
                      <button className="btn small" aria-label={`Пересканировать: ${t.title || t.path}`} disabled={reprocessingId === t.id} onClick={() => void reprocessTrack(t)}>
                        {reprocessingId === t.id ? 'Чтение…' : 'Пересканировать'}
                      </button>
                      <button className="btn small ghost" aria-label={`Сбросить метаданные: ${t.title || t.path}`} onClick={() => resetMetadata(t)}>Сбросить</button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {tracks.data && tracks.data.items.length === 0 && <div className="empty-state">Треки ещё не проиндексированы. Добавьте корень библиотеки и запустите сканирование.</div>}
        </div>
      </div>
    </div>
  );
}
