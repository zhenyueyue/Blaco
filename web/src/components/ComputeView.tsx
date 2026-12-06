import { useState } from 'react';
import {
  Cpu,
  Download,
  ExternalLink,
  Flame,
  Power,
  ShieldAlert,
  Sparkles,
  Square,
  Terminal,
  Trash2,
} from 'lucide-react';
import {
  api,
  formatCountdown,
  type AccountStatus,
  type BootLogEntry,
  type Runtime,
  type RuntimeSpec,
} from '../lib/api';
import { t, type Lang } from '../lib/i18n';

interface Props {
  lang: Lang;
  account: AccountStatus | null;
  specs: RuntimeSpec[];
  runtimes: Runtime[];
  logs: BootLogEntry[];
  onRefresh: () => void;
  onAppendLog: (entry: BootLogEntry) => void;
  onJumpToStudio: () => void;
}

export function ComputeView({
  lang,
  account,
  specs,
  runtimes,
  logs,
  onRefresh,
  onAppendLog,
  onJumpToStudio,
}: Props) {
  const [bootingSpec, setBootingSpec] = useState<string | null>(null);
  const [destroyingId, setDestroyingId] = useState<string | null>(null);
  const [actionMsg, setActionMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);

  // CPU Prep form state
  const [prepUrl, setPrepUrl] = useState('');
  const [prepSubdir, setPrepSubdir] = useState('checkpoints');
  const [prepFilename, setPrepFilename] = useState('');
  const [prepHfToken, setPrepHfToken] = useState('');
  const [prepBusy, setPrepBusy] = useState(false);

  async function handleManualBoot(spec: RuntimeSpec) {
    setActionMsg(null);
    setBootingSpec(spec.id);
    try {
      await api.createRuntime(spec.id, `Blaco ${spec.accelerator}`, spec.high_mem);
      setActionMsg({ kind: 'ok', text: `${spec.label} is ready.` });
      onRefresh();
    } catch (err) {
      setActionMsg({ kind: 'err', text: err instanceof Error ? err.message : 'Boot failed' });
    } finally {
      setBootingSpec(null);
    }
  }

  async function handleDestroy(id: string) {
    setActionMsg(null);
    setDestroyingId(id);
    try {
      await api.deleteRuntime(id);
      setActionMsg({ kind: 'ok', text: `Runtime ${id} destroyed.` });
      onRefresh();
    } catch (err) {
      setActionMsg({ kind: 'err', text: err instanceof Error ? err.message : 'Destroy failed' });
    } finally {
      setDestroyingId(null);
    }
  }

  async function handleFree(id: string) {
    try {
      await api.freeMemory(id);
      setActionMsg({ kind: 'ok', text: 'ComfyUI VRAM & RAM cache cleared.' });
      onRefresh();
    } catch (err) {
      setActionMsg({ kind: 'err', text: err instanceof Error ? err.message : 'Free failed' });
    }
  }

  async function handleInterrupt(id: string) {
    try {
      await api.interruptRuntime(id);
      setActionMsg({ kind: 'ok', text: 'Interrupt signal sent to ComfyUI.' });
    } catch (err) {
      setActionMsg({ kind: 'err', text: err instanceof Error ? err.message : 'Interrupt failed' });
    }
  }

  async function handleCPUPrep(e: React.FormEvent) {
    e.preventDefault();
    if (!prepUrl.trim()) return;
    setPrepBusy(true);
    setActionMsg(null);
    try {
      const res = await api.runCPUPrep({
        url: prepUrl.trim(),
        subdir: prepSubdir,
        filename: prepFilename.trim(),
        hf_token: prepHfToken.trim() || undefined,
      });
      res.logs?.forEach(onAppendLog);
      setActionMsg({ kind: 'ok', text: `Saved ${res.file.name} to Google Drive /models/${prepSubdir}.` });
      setPrepUrl('');
      setPrepFilename('');
    } catch (err) {
      setActionMsg({ kind: 'err', text: err instanceof Error ? err.message : 'CPU Prep failed' });
    } finally {
      setPrepBusy(false);
    }
  }

  return (
    <>
      <header className="page-header">
        <div>
          <h1 className="page-title">{t(lang, 'activeRuntimes')}</h1>
          <p className="page-subtitle">
            {account ? `${account.tier_label} · ${account.email || 'Unconnected'}` : 'Loading account tier...'}
          </p>
        </div>
        {account && (
          <span className={`status-tag ${account.mode === 'colab' ? 'status-ready' : 'status-muted'}`}>
            {account.mode === 'colab' ? 'LIVE COLAB API' : 'DEMO MOCK MODE'}
          </span>
        )}
      </header>

      {account?.warning && (
        <div className="banner-warn">
          <ShieldAlert size={16} />
          <span>{account.warning}</span>
        </div>
      )}

      {actionMsg && (
        <div className={actionMsg.kind === 'ok' ? 'banner-ok' : 'banner-error'}>{actionMsg.text}</div>
      )}

      {/* Running Instances Monitor & Controls */}
      <section className="panel">
        <div className="panel-header">
          <h2 className="panel-title">
            <Power size={16} />
            {t(lang, 'activeRuntimes')} ({runtimes.length})
          </h2>
        </div>

        {runtimes.length === 0 ? (
          <div className="empty-state" style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 10 }}>
            <div style={{ fontWeight: 600, color: 'var(--ink)' }}>{t(lang, 'noRuntimes')}</div>
            <div style={{ fontSize: 12.5, maxWidth: 460 }}>{t(lang, 'noRuntimesHint')}</div>
            <button type="button" className="btn btn-primary btn-sm" onClick={onJumpToStudio}>
              <Sparkles size={14} />
              {t(lang, 'goToStudioBtn')}
            </button>
          </div>
        ) : (
          <div className="runtime-list">
            {runtimes.map((rt) => {
              const vramPct =
                rt.vram_total_mb > 0 ? Math.min(100, Math.round((rt.vram_used_mb / rt.vram_total_mb) * 100)) : 0;
              const ramPct =
                rt.ram_total_mb > 0 ? Math.min(100, Math.round((rt.ram_used_mb / rt.ram_total_mb) * 100)) : 0;
              return (
                <article className="runtime-card" key={rt.id}>
                  <div className="runtime-head">
                    <div>
                      <div style={{ fontWeight: 700, fontSize: 15 }}>{rt.name}</div>
                      <div className="mono" style={{ fontSize: 11.5, color: 'var(--ink-muted)' }}>
                        {rt.id} · {rt.gpu_name}
                      </div>
                    </div>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                      <span className={`status-tag status-${rt.state}`}>{rt.state.toUpperCase()}</span>
                      {rt.idle_timeout_sec > 0 && (
                        <span className="status-tag status-muted mono">
                          {t(lang, 'idleCountdown')} {formatCountdown(rt.idle_remaining_sec)}
                        </span>
                      )}
                    </div>
                  </div>

                  <div className="runtime-meters">
                    {rt.vram_total_mb > 0 && (
                      <div className="meter-box">
                        <div className="meter-label">
                          <span>VRAM</span>
                          <span className="mono">
                            {(rt.vram_used_mb / 1024).toFixed(1)} / {(rt.vram_total_mb / 1024).toFixed(0)} GB
                          </span>
                        </div>
                        <div className="meter-track">
                          <div className="meter-fill" style={{ width: `${vramPct}%` }} />
                        </div>
                      </div>
                    )}
                    <div className="meter-box">
                      <div className="meter-label">
                        <span>System RAM</span>
                        <span className="mono">
                          {(rt.ram_used_mb / 1024).toFixed(1)} / {(rt.ram_total_mb / 1024).toFixed(0)} GB
                        </span>
                      </div>
                      <div className="meter-track">
                        <div className="meter-fill ok" style={{ width: `${ramPct}%` }} />
                      </div>
                    </div>
                  </div>

                  <div className="runtime-actions">
                    <button
                      id={`free-vram-${rt.id}`}
                      type="button"
                      className="btn btn-secondary btn-sm"
                      onClick={() => handleFree(rt.id)}
                    >
                      <Flame size={14} />
                      {t(lang, 'freeVramBtn')}
                    </button>
                    <button
                      id={`interrupt-${rt.id}`}
                      type="button"
                      className="btn btn-secondary btn-sm"
                      onClick={() => handleInterrupt(rt.id)}
                    >
                      <Square size={14} />
                      {t(lang, 'interruptBtn')}
                    </button>
                    {rt.comfy_proxy_path && (
                      <a
                        className="btn btn-secondary btn-sm"
                        href={rt.comfy_proxy_path}
                        target="_blank"
                        rel="noreferrer"
                      >
                        <ExternalLink size={14} />
                        {t(lang, 'openComfyBtn')}
                      </a>
                    )}
                    <button
                      id={`destroy-${rt.id}`}
                      type="button"
                      className="btn btn-danger btn-sm"
                      style={{ marginLeft: 'auto' }}
                      disabled={destroyingId === rt.id}
                      onClick={() => handleDestroy(rt.id)}
                    >
                      <Trash2 size={14} />
                      {t(lang, 'destroyBtn')}
                    </button>
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </section>

      {/* Account Tier Hardware Overview (Read-only by default; manual pre-warm tucked in Advanced) */}
      <section className="panel" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
        <div className="panel-header" style={{ marginBottom: 0 }}>
          <h2 className="panel-title">
            <Cpu size={16} />
            {t(lang, 'accountSpecsTitle')}
          </h2>
        </div>

        <div className="spec-grid">
          {specs.map((sp) => (
            <div key={sp.id} className={`spec-card ${sp.eligible ? '' : 'locked'}`}>
              <div className="spec-top">
                <span className="spec-name">{sp.label}</span>
                <span className={`status-tag ${sp.eligible ? 'status-ready' : 'status-muted'}`}>
                  {sp.eligible ? t(lang, 'eligible') : t(lang, 'ineligible')}
                </span>
              </div>
              <div className="spec-meta">
                <span>RAM {sp.ram_gb}GB</span>
                <span>~{sp.est_cu_per_hour} CU/h</span>
              </div>
              <p className="spec-desc">{sp.description}</p>
            </div>
          ))}
        </div>

        <details style={{ borderTop: '1px solid var(--border)', paddingTop: 12 }}>
          <summary style={{ cursor: 'pointer', fontSize: 12.5, color: 'var(--ink-muted)', fontWeight: 500 }}>
            {t(lang, 'manualWarmupSummary')}
          </summary>
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', marginTop: 10 }}>
            {specs
              .filter((sp) => sp.eligible && sp.accelerator !== 'CPU')
              .map((sp) => (
                <button
                  key={sp.id}
                  id={`boot-spec-${sp.id}`}
                  type="button"
                  className="btn btn-secondary btn-sm"
                  disabled={bootingSpec !== null}
                  onClick={() => handleManualBoot(sp)}
                >
                  <Power size={13} />
                  {bootingSpec === sp.id ? t(lang, 'booting') : `${t(lang, 'bootBtn')} ${sp.accelerator}`}
                </button>
              ))}
          </div>
        </details>
      </section>

      {/* CPU Prep Model Downloader (Task-Driven: auto-boots CPU -> downloads to Drive -> auto-destroys) */}
      <section className="panel">
        <div className="panel-header">
          <div>
            <h2 className="panel-title">
              <Download size={16} />
              {t(lang, 'cpuPrepTitle')}
            </h2>
            <p className="page-subtitle">{t(lang, 'cpuPrepDesc')}</p>
          </div>
        </div>
        <form className="form-grid" onSubmit={handleCPUPrep}>
          <div className="field full">
            <label htmlFor="prep-url">Model Download URL (HuggingFace / Direct)</label>
            <input
              id="prep-url"
              className="input"
              required
              placeholder="https://huggingface.co/.../model.safetensors"
              value={prepUrl}
              onChange={(e) => setPrepUrl(e.target.value)}
            />
          </div>
          <div className="field">
            <label htmlFor="prep-subdir">Drive Models Subfolder</label>
            <select
              id="prep-subdir"
              className="select"
              value={prepSubdir}
              onChange={(e) => setPrepSubdir(e.target.value)}
            >
              <option value="checkpoints">checkpoints</option>
              <option value="unet">unet</option>
              <option value="loras">loras</option>
              <option value="vae">vae</option>
              <option value="controlnet">controlnet</option>
              <option value="clip">clip</option>
            </select>
          </div>
          <div className="field">
            <label htmlFor="prep-filename">Target Filename (optional)</label>
            <input
              id="prep-filename"
              className="input"
              placeholder="flux1-schnell-fp8.safetensors"
              value={prepFilename}
              onChange={(e) => setPrepFilename(e.target.value)}
            />
          </div>
          <div className="field full">
            <label htmlFor="prep-hf">HuggingFace Token (optional, for gated repos)</label>
            <input
              id="prep-hf"
              className="input"
              type="password"
              placeholder="hf_..."
              value={prepHfToken}
              onChange={(e) => setPrepHfToken(e.target.value)}
            />
          </div>
          <div className="field full">
            <button id="prep-submit" type="submit" className="btn btn-secondary" disabled={prepBusy}>
              <Download size={15} />
              {prepBusy ? t(lang, 'cpuPrepRunning') : t(lang, 'cpuPrepBtn')}
            </button>
          </div>
        </form>
      </section>

      {/* Live Console Log */}
      {logs.length > 0 && (
        <section className="panel">
          <div className="panel-header">
            <h2 className="panel-title">
              <Terminal size={16} />
              {t(lang, 'bootLogs')}
            </h2>
          </div>
          <div className="console-box">
            {logs.slice(-40).map((entry, idx) => (
              <div className="log-line" key={`${entry.timestamp}-${idx}`}>
                <span className="log-time">
                  {new Date(entry.timestamp * 1000).toLocaleTimeString([], { hour12: false })}
                </span>
                <span className={`log-${entry.level}`}>{entry.message}</span>
              </div>
            ))}
          </div>
        </section>
      )}
    </>
  );
}
