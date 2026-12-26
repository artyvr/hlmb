import { useEffect, useState, type FormEvent } from 'react';
import { api, type TrackMetadataPatch } from '../../api/client';
import type { AdminTrackInfo, ScanError, ScanRun } from '../../api/types';
import { formatDateTime, formatDuration, relativeTime } from '../../utils/format';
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
      setError(err instanceof Error ? err.message : 'Request failed');
    }
  };

  const addRoot = (e: FormEvent) => {
    e.preventDefault();
    void runAction(async () => {
      await api.adminCreateRoot({ path: path.trim(), label: label.trim() });
      setPath(''); setLabel('');
    }, 'Library root added');
  };

  const triggerScan = (rootId?: string) => {
    setError(null); setNotice(null); setScanning(true);
    void api.adminTriggerScan(rootId)
      .then((res) => {
        const summary = res.summary as ScanSummary | null;
        const run = summary?.run;
        setNotice(run
          ? `Scan completed: +${run.tracks_added} added, ${run.tracks_updated} updated, ${run.tracks_removed} removed, ${run.errors_count} errors`
          : 'Scan completed');
        reloadAll();
      })
      .catch((err) => setError(err instanceof Error ? err.message : 'Scan failed'))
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
      setError(err instanceof Error ? err.message : 'Could not load scan errors');
    } finally {
      setErrorsLoading(false);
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
    }, 'Metadata override saved');
  };

  const resetMetadata = (t: AdminTrackInfo) => {
    void runAction(async () => {
      await api.adminResetMetadata(t.id);
      setMetaFor(null);
    }, 'Metadata override reset to scanned values');
  };

  return (
    <div>
      {error && <div className="error-banner" role="alert">{error}</div>}
      {notice && <div className="success-banner" role="status">{notice}</div>}

      {stats.data && (
        <div className="stat-grid">
          <div className="stat-card"><div className="stat-label">Roots</div><div className="stat-value">{stats.data.roots}</div></div>
          <div className="stat-card"><div className="stat-label">Tracks</div><div className="stat-value">{stats.data.tracks.toLocaleString('en-US')}</div><div className="stat-sub">{stats.data.missing} missing</div></div>
          <div className="stat-card"><div className="stat-label">Albums</div><div className="stat-value">{stats.data.albums}</div></div>
          <div className="stat-card"><div className="stat-label">Artists</div><div className="stat-value">{stats.data.artists}</div></div>
        </div>
      )}

      <div className="admin-panel">
        <div className="section-header">
          <h2>Library roots</h2>
          <div className="spacer" />
          <button className="btn primary" disabled={scanning || status.data?.running} onClick={() => triggerScan()}>
            {scanning || status.data?.running ? 'Scanning…' : 'Scan all roots'}
          </button>
          <button className="btn small" onClick={reloadAll}>Refresh</button>
        </div>
        <div className="section-header">
          <div>
            <span className="stat-label">Scan status:</span>{' '}
            <span className={`badge ${status.data?.running ? 'warn' : 'ok'}`}>{status.data?.running ? 'Running' : 'Idle'}</span>
            {status.data?.last_run && (
              <span className="track-sub" style={{ marginLeft: 10 }}>
                Last run {relativeTime(status.data.last_run.started_at)} ({status.data.last_run.status})
              </span>
            )}
          </div>
        </div>

        <form onSubmit={addRoot} className="admin-form-grid" style={{ marginBottom: 18 }}>
          <div className="field">
            <label className="label" htmlFor="root-path">Absolute directory path</label>
            <input id="root-path" className="input mono" value={path} onChange={(e) => setPath(e.target.value)} placeholder="/media/music" required />
          </div>
          <div className="field">
            <label className="label" htmlFor="root-label">Label (optional)</label>
            <input id="root-label" className="input" value={label} onChange={(e) => setLabel(e.target.value)} maxLength={128} />
          </div>
          <div className="field">
            <button className="btn" type="submit" disabled={scanning}>Add root</button>
          </div>
        </form>

        {roots.error && <div className="error-banner" role="alert">{roots.error}</div>}
        <div className="admin-table-wrap">
          <table className="admin-table">
            <thead>
              <tr><th>Path</th><th>Label</th><th>Enabled</th><th>Last scan</th><th className="actions">Actions</th></tr>
            </thead>
            <tbody>
              {(roots.data?.items ?? []).map((r) => (
                <tr key={r.id}>
                  <td className="mono">{r.path}</td>
                  <td>{r.label || '—'}</td>
                  <td><span className={`badge ${r.is_enabled ? 'ok' : 'warn'}`}>{r.is_enabled ? 'enabled' : 'disabled'}</span></td>
                  <td>{formatDateTime(r.last_scan_at)}</td>
                  <td className="actions">
                    <button className="btn small" disabled={scanning || status.data?.running} onClick={() => triggerScan(r.id)}>Scan</button>
                    <button className="btn small" disabled={scanning} onClick={() => void runAction(() => api.adminUpdateRoot(r.id, { is_enabled: !r.is_enabled }), 'Root updated')}>
                      {r.is_enabled ? 'Disable' : 'Enable'}
                    </button>
                    {confirmDelete === r.id
                      ? <button className="btn small danger" disabled={scanning} onClick={() => void runAction(() => api.adminDeleteRoot(r.id), 'Root deleted')}>Confirm delete</button>
                      : <button className="btn small danger" disabled={scanning} onClick={() => setConfirmDelete(r.id)}>Delete</button>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {roots.data && roots.data.items.length === 0 && <div className="empty-state">No library roots configured yet.</div>}
        </div>
      </div>

      <div className="admin-panel">
        <div className="section-header">
          <h2>Scan runs &amp; errors</h2>
          <div className="spacer" />
          <button className="btn small" onClick={() => runs.reload()}>Refresh</button>
        </div>
        <div className="admin-table-wrap">
          <table className="admin-table">
            <thead>
              <tr><th>Started</th><th>Status</th><th>Added</th><th>Updated</th><th>Removed</th><th>Errors</th><th className="actions">Details</th></tr>
            </thead>
            <tbody>
              {(runs.data?.items ?? []).map((run) => (
                <tr key={run.id}>
                  <td>{formatDateTime(run.started_at)}</td>
                  <td><span className={`badge ${run.status === 'completed' ? 'ok' : 'err'}`}>{run.status}</span></td>
                  <td>{run.tracks_added}</td>
                  <td>{run.tracks_updated}</td>
                  <td>{run.tracks_removed}</td>
                  <td>{run.errors_count}</td>
                  <td className="actions">
                    <button className="btn small" onClick={() => void showErrors(run)}>View errors</button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {runs.data && runs.data.items.length === 0 && <div className="empty-state">No scan runs recorded yet.</div>}
        </div>
      </div>

      {errorsFor && (
        <div className="modal-backdrop" onClick={() => setErrorsFor(null)}>
          <div className="modal" style={{ width: 'min(720px, 100%)' }} onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="Scan errors">
            <div className="section-header">
              <h2>Scan errors</h2>
              <div className="spacer" />
              <button className="btn small" onClick={() => setErrorsFor(null)}>Close</button>
            </div>
            <p className="track-sub">Run started {formatDateTime(errorsFor.started_at)} · {errorsFor.errors_count} reported error(s)</p>
            {errorsLoading && <div className="center-state">Loading errors…</div>}
            {!errorsLoading && errors.length === 0 && <div className="empty-state">No file errors recorded for this scan run.</div>}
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

      {metaFor && (
        <div className="modal-backdrop" onClick={() => setMetaFor(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="Override metadata">
            <h2>Override track metadata</h2>
            <p className="track-sub mono">{metaFor.path}</p>
            <form onSubmit={saveMetadata}>
              <div className="field">
                <label className="label" htmlFor="meta-title">Title</label>
                <input id="meta-title" className="input" value={metaTitle} onChange={(e) => setMetaTitle(e.target.value)} maxLength={512} />
              </div>
              <div className="field">
                <label className="label" htmlFor="meta-artist">Artist</label>
                <input id="meta-artist" className="input" value={metaArtist} onChange={(e) => setMetaArtist(e.target.value)} maxLength={512} />
              </div>
              <div className="field">
                <label className="label" htmlFor="meta-album">Album</label>
                <input id="meta-album" className="input" value={metaAlbum} onChange={(e) => setMetaAlbum(e.target.value)} maxLength={512} />
              </div>
              <div className="row">
                <div className="field" style={{ flex: 1, minWidth: 120 }}>
                  <label className="label" htmlFor="meta-genre">Genre</label>
                  <input id="meta-genre" className="input" value={metaGenre} onChange={(e) => setMetaGenre(e.target.value)} maxLength={128} />
                </div>
                <div className="field" style={{ width: 120 }}>
                  <label className="label" htmlFor="meta-year">Year</label>
                  <input id="meta-year" className="input" type="number" min={0} max={3000} value={metaYear} onChange={(e) => setMetaYear(e.target.value)} />
                </div>
              </div>
              <div className="row">
                <button className="btn primary" type="submit">Save override</button>
                <button className="btn" type="button" onClick={() => resetMetadata(metaFor)}>Reset override</button>
                <button className="btn ghost" type="button" onClick={() => setMetaFor(null)}>Cancel</button>
              </div>
            </form>
          </div>
        </div>
      )}

      <div className="admin-panel">
        <div className="section-header">
          <h2>Recent tracks</h2>
          <div className="spacer" />
          <button className="btn small" onClick={() => tracks.reload()}>Refresh</button>
        </div>
        <div className="admin-table-wrap">
          <table className="admin-table">
            <thead>
              <tr><th>Title</th><th>Artist / Album</th><th>Format</th><th>Duration</th><th>Status</th><th>Path</th><th>Actions</th></tr>
            </thead>
            <tbody>
              {(tracks.data?.items ?? []).map((t) => (
                <tr key={t.id}>
                  <td>{t.title || '—'}</td>
                  <td>{t.artist || '—'}{t.album ? ` · ${t.album}` : ''}</td>
                  <td>{t.codec || t.format} {t.bitrate_kbps ? `${t.bitrate_kbps}k` : ''}</td>
                  <td>{formatDuration(t.duration_ms)}</td>
                  <td><span className={`badge ${t.scan_status === 'active' ? 'ok' : 'warn'}`}>{t.scan_status}</span></td>
                  <td className="mono">{t.path}</td>
                  <td>
                    <div className="actions">
                      <button className="btn small" aria-label={`Edit metadata for ${t.title || t.path}`} onClick={() => openMeta(t)}>Metadata</button>
                      <button className="btn small ghost" aria-label={`Reset metadata for ${t.title || t.path}`} onClick={() => resetMetadata(t)}>Reset</button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {tracks.data && tracks.data.items.length === 0 && <div className="empty-state">No tracks indexed yet. Add a root and run a scan.</div>}
        </div>
      </div>
    </div>
  );
}
