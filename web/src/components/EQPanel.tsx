import { EQ_FREQUENCIES, EQ_MAX, EQ_MIN, EQ_PRESETS } from '../player/eq';
import { usePlayer } from '../player/PlayerContext';

function label(freq: number): string {
  return freq >= 1000 ? `${freq / 1000}k` : String(freq);
}

export function EQPanel() {
  const { eq, setEQBand, toggleEQ, applyEQPreset, setEQ } = usePlayer();
  return (
    <div>
      <div className="row" style={{ marginBottom: 12 }}>
        <button className={`btn small ${eq.enabled ? 'primary' : ''}`} onClick={toggleEQ} aria-pressed={eq.enabled}>
          {eq.enabled ? 'EQ On' : 'EQ Off'}
        </button>
        <label className="row" style={{ gap: 6 }}>
          <span className="label" style={{ margin: 0 }}>Preset</span>
          <select className="select" style={{ width: 160 }} value={eq.preset}
            onChange={(e) => applyEQPreset(e.target.value)} aria-label="EQ preset">
            {Object.keys(EQ_PRESETS).map((name) => <option key={name} value={name}>{name}</option>)}
            {eq.preset === 'Custom' && <option value="Custom">Custom</option>}
          </select>
        </label>
        <button className="btn ghost small" onClick={() => applyEQPreset('Flat')}>Reset</button>
        <span className="pill">{eq.enabled ? 'Web Audio 10-band' : 'Bypassed'}</span>
      </div>
      <div className="eq-grid" role="group" aria-label="10-band equalizer">
        {EQ_FREQUENCIES.map((freq, i) => (
          <div className="eq-band" key={freq}>
            <span className="eq-gain">{eq.bands[i] > 0 ? `+${eq.bands[i]}` : eq.bands[i]} dB</span>
            <input
              type="range" min={EQ_MIN} max={EQ_MAX} step={1} value={eq.bands[i]}
              aria-label={`${label(freq)} Hz gain`}
              onChange={(e) => setEQBand(i, Number(e.target.value))}
            />
            <span className="eq-freq">{label(freq)}</span>
          </div>
        ))}
      </div>
      <p className="track-sub" style={{ marginTop: 8 }}>
        Applied client-side via Web Audio without modifying your audio files. Curve changes are debounced and synced to your account settings across devices. Crossfade and ReplayGain options are in Profile & settings.
      </p>
      <button className="btn ghost small" onClick={() => setEQ({ enabled: eq.enabled, preset: 'Flat', bands: [...EQ_PRESETS.Flat] })}>
        Zero all bands
      </button>
    </div>
  );
}
