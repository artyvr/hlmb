import { EQ_FREQUENCIES, EQ_MAX, EQ_MIN, EQ_PRESETS } from '../player/eq';
import { usePlayer } from '../player/PlayerContext';
import { presetLabel } from '../utils/i18n';

function label(freq: number): string {
  return freq >= 1000 ? `${freq / 1000}k` : String(freq);
}

export function EQPanel() {
  const { eq, setEQBand, toggleEQ, applyEQPreset, setEQ } = usePlayer();
  return (
    <div style={{ minWidth: 0 }}>
      <div className="row" style={{ marginBottom: 12 }}>
        <button className={`btn small ${eq.enabled ? 'primary' : ''}`} onClick={toggleEQ} aria-pressed={eq.enabled}>
          {eq.enabled ? 'Эквалайзер вкл.' : 'Эквалайзер выкл.'}
        </button>
        <label className="row" style={{ gap: 6 }}>
          <span className="label" style={{ margin: 0 }}>Пресет</span>
          <select className="select" style={{ width: 180, maxWidth: '100%' }} value={eq.preset}
            onChange={(e) => applyEQPreset(e.target.value)} aria-label="Пресет эквалайзера">
            {Object.keys(EQ_PRESETS).map((name) => <option key={name} value={name}>{presetLabel(name)}</option>)}
            {eq.preset === 'Custom' && <option value="Custom">{presetLabel('Custom')}</option>}
          </select>
        </label>
        <button className="btn ghost small" onClick={() => applyEQPreset('Flat')}>Сброс</button>
        <span className="pill">{eq.enabled ? 'Web Audio · 10 полос' : 'Обход (выкл.)'}</span>
      </div>

      <div className="eq-grid" role="group" aria-label="Эквалайзер на 10 полос">
        {EQ_FREQUENCIES.map((freq, i) => (
          <div className="eq-band" key={freq}>
            <span className="eq-gain">{eq.bands[i] > 0 ? `+${eq.bands[i]}` : eq.bands[i]} дБ</span>
            <input
              type="range" min={EQ_MIN} max={EQ_MAX} step={1} value={eq.bands[i]}
              aria-label={`${label(freq)} Гц усиление`}
              onChange={(e) => setEQBand(i, Number(e.target.value))}
            />
            <span className="eq-freq">{label(freq)}</span>
          </div>
        ))}
      </div>

      <p className="track-sub" style={{ marginTop: 8 }}>
        Обработка выполняется в браузере через Web Audio и не изменяет исходные аудиофайлы. Изменения кривой применяются с небольшой задержкой и синхронизируются с настройками вашего аккаунта между устройствами. Настройки кроссфейда и ReplayGain находятся в разделе «Профиль и настройки».
      </p>

      <button className="btn ghost small" onClick={() => setEQ({ enabled: eq.enabled, preset: 'Flat', bands: [...EQ_PRESETS.Flat] })}>
        Обнулить все полосы
      </button>
    </div>
  );
}
