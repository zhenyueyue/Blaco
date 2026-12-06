import { useEffect, useMemo, useState } from 'react';
import { Play, Plus, Shuffle, Sparkles, Upload, X } from 'lucide-react';
import { api, type DriveFile, type FieldSpec, type Job, type Runtime, type Workflow } from '../lib/api';
import { t, type Lang } from '../lib/i18n';

interface Props {
  lang: Lang;
  runtimes: Runtime[];
  workflows: Workflow[];
  jobs: Job[];
  models: DriveFile[];
  inputs: DriveFile[];
  onRefreshWorkflows: () => void;
  onRefreshJobs: () => void;
  onRefreshDrive: () => void;
  onPreviewImage: (url: string) => void;
}

export function StudioView({
  lang,
  runtimes,
  workflows,
  jobs,
  models,
  inputs,
  onRefreshWorkflows,
  onRefreshJobs,
  onRefreshDrive,
  onPreviewImage,
}: Props) {
  const [selectedWfId, setSelectedWfId] = useState<string>('');
  const [selectedRuntimeId, setSelectedRuntimeId] = useState<string>('');
  const [formValues, setFormValues] = useState<Record<string, unknown>>({});
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  // Import workflow modal
  const [showImport, setShowImport] = useState(false);
  const [wfName, setWfName] = useState('');
  const [wfDesc, setWfDesc] = useState('');
  const [wfGpu, setWfGpu] = useState('T4');
  const [wfJson, setWfJson] = useState('');
  const [importErr, setImportErr] = useState('');

  const readyRuntimes = useMemo(
    () => runtimes.filter((r) => r.comfy_ready && (r.state === 'ready' || r.state === 'busy')),
    [runtimes],
  );

  const activeWorkflow = useMemo(
    () => workflows.find((w) => w.id === selectedWfId) || workflows[0] || null,
    [workflows, selectedWfId],
  );

  useEffect(() => {
    if (!selectedWfId && workflows.length > 0) {
      setSelectedWfId(workflows[0].id);
    }
  }, [workflows, selectedWfId]);

  useEffect(() => {
    if (readyRuntimes.length > 0 && !readyRuntimes.some((r) => r.id === selectedRuntimeId)) {
      setSelectedRuntimeId(readyRuntimes[0].id);
    }
  }, [readyRuntimes, selectedRuntimeId]);

  useEffect(() => {
    if (!activeWorkflow) return;
    const defaults: Record<string, unknown> = {};
    for (const f of activeWorkflow.fields || []) {
      defaults[f.key] = f.default;
    }
    setFormValues(defaults);
  }, [activeWorkflow?.id]);

  function setField(key: string, val: unknown) {
    setFormValues((prev) => ({ ...prev, [key]: val }));
  }

  async function handleImageUpload(fieldKey: string, file: File) {
    try {
      const uploaded = await api.uploadDriveFile(file, 'input');
      setField(fieldKey, uploaded.name);
      onRefreshDrive();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Upload failed');
    }
  }

  async function handleRun(e: React.FormEvent) {
    e.preventDefault();
    if (!activeWorkflow) return;
    setError('');
    setSubmitting(true);
    try {
      await api.createJob(selectedRuntimeId, activeWorkflow.id, formValues);
      onRefreshJobs();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Submit failed');
    } finally {
      setSubmitting(false);
    }
  }

  async function handleImportWorkflow(e: React.FormEvent) {
    e.preventDefault();
    setImportErr('');
    try {
      const created = await api.createWorkflow({
        name: wfName,
        description: wfDesc,
        category: 'Custom',
        recommended_gpu: wfGpu,
        graph_json: wfJson,
      });
      setShowImport(false);
      setWfName('');
      setWfDesc('');
      setWfJson('');
      onRefreshWorkflows();
      setSelectedWfId(created.id);
    } catch (err) {
      setImportErr(err instanceof Error ? err.message : 'Import failed');
    }
  }

  function renderField(f: FieldSpec) {
    const val = formValues[f.key] ?? f.default ?? '';
    const isFull = f.type === 'textarea' || f.type === 'image';

    if (f.type === 'textarea') {
      return (
        <div className="field full" key={f.key}>
          <label htmlFor={`f-${f.key}`}>{f.label}</label>
          <textarea
            id={`f-${f.key}`}
            className="textarea"
            value={String(val)}
            onChange={(e) => setField(f.key, e.target.value)}
          />
        </div>
      );
    }

    if (f.type === 'image') {
      return (
        <div className="field full" key={f.key}>
          <label htmlFor={`f-${f.key}`}>{f.label} (Drive /Blaco/input)</label>
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
            <select
              id={`f-${f.key}`}
              className="select"
              style={{ flex: 1, minWidth: 180 }}
              value={String(val)}
              onChange={(e) => setField(f.key, e.target.value)}
            >
              {val ? <option value={String(val)}>{String(val)}</option> : null}
              {inputs
                .filter((i) => i.name !== String(val))
                .map((i) => (
                  <option key={i.id} value={i.name}>
                    {i.name}
                  </option>
                ))}
            </select>
            <label className="btn btn-secondary btn-sm">
              <Upload size={14} />
              {t(lang, 'uploadInput')}
              <input
                type="file"
                accept="image/*"
                hidden
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  if (file) handleImageUpload(f.key, file);
                }}
              />
            </label>
          </div>
        </div>
      );
    }

    if (f.type === 'select') {
      const groupModels = f.model_group
        ? models.filter((m) => m.subdir === f.model_group).map((m) => m.name)
        : [];
      const optionSet = Array.from(new Set([String(val), ...(f.options || []), ...groupModels].filter(Boolean)));
      return (
        <div className="field" key={f.key}>
          <label htmlFor={`f-${f.key}`}>{f.label}</label>
          <select
            id={`f-${f.key}`}
            className="select"
            value={String(val)}
            onChange={(e) => setField(f.key, e.target.value)}
          >
            {optionSet.map((opt) => (
              <option key={opt} value={opt}>
                {opt}
              </option>
            ))}
          </select>
        </div>
      );
    }

    if (f.type === 'seed') {
      return (
        <div className="field" key={f.key}>
          <label htmlFor={`f-${f.key}`}>{f.label}</label>
          <div style={{ display: 'flex', gap: 6 }}>
            <input
              id={`f-${f.key}`}
              className="input mono"
              type="number"
              value={Number(val)}
              onChange={(e) => setField(f.key, Number(e.target.value))}
            />
            <button
              type="button"
              className="icon-btn"
              title="Random seed (-1)"
              onClick={() => setField(f.key, -1)}
            >
              <Shuffle size={14} />
            </button>
          </div>
        </div>
      );
    }

    return (
      <div className={`field ${isFull ? 'full' : ''}`} key={f.key}>
        <label htmlFor={`f-${f.key}`}>{f.label}</label>
        <input
          id={`f-${f.key}`}
          className="input mono"
          type={f.type === 'number' ? 'number' : 'text'}
          min={f.min}
          max={f.max}
          step={f.step}
          value={String(val)}
          onChange={(e) => setField(f.key, f.type === 'number' ? Number(e.target.value) : e.target.value)}
        />
      </div>
    );
  }

  return (
    <>
      <header className="page-header">
        <div>
          <h1 className="page-title">{t(lang, 'studioTitle')}</h1>
          <p className="page-subtitle">
            {activeWorkflow?.description || 'Auto-generated mobile & desktop form for ComfyUI API workflows.'}
          </p>
        </div>
        <button
          id="open-import-wf"
          type="button"
          className="btn btn-secondary btn-sm"
          onClick={() => setShowImport(true)}
        >
          <Plus size={14} />
          {t(lang, 'importWorkflow')}
        </button>
      </header>

      {error && <div className="banner-error">{error}</div>}

      <div className="studio-layout">
        {/* Left: Workflow Form */}
        <form className="panel" onSubmit={handleRun} style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <div className="form-grid">
            <div className="field">
              <label htmlFor="wf-select">{t(lang, 'selectWorkflow')}</label>
              <select
                id="wf-select"
                className="select"
                value={activeWorkflow?.id || ''}
                onChange={(e) => setSelectedWfId(e.target.value)}
              >
                {workflows.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name} ({w.recommended_gpu})
                  </option>
                ))}
              </select>
            </div>
            <div className="field">
              <label htmlFor="rt-select">{t(lang, 'targetRuntime')}</label>
              <select
                id="rt-select"
                className="select"
                value={selectedRuntimeId}
                onChange={(e) => setSelectedRuntimeId(e.target.value)}
                disabled={readyRuntimes.length === 0}
              >
                {readyRuntimes.length === 0 ? (
                  <option value="">{t(lang, 'noReadyRuntime')}</option>
                ) : (
                  readyRuntimes.map((r) => (
                    <option key={r.id} value={r.id}>
                      {r.name} · {r.accelerator}
                    </option>
                  ))
                )}
              </select>
            </div>
          </div>

          <div className="form-grid">{activeWorkflow?.fields?.map(renderField)}</div>

          <button
            id="submit-generation"
            type="submit"
            className="btn btn-primary"
            disabled={submitting || readyRuntimes.length === 0 || !activeWorkflow}
          >
            <Play size={15} />
            {submitting ? t(lang, 'submitting') : t(lang, 'runPromptBtn')}
          </button>
        </form>

        {/* Right: Live Queue & History */}
        <section className="panel" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <h2 className="panel-title">
            <Sparkles size={16} />
            {t(lang, 'recentJobs')} ({jobs.length})
          </h2>

          {jobs.length === 0 ? (
            <div className="empty-state">No jobs queued yet.</div>
          ) : (
            jobs.slice(0, 12).map((job) => (
              <article className="job-card" key={job.id}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
                  <div>
                    <div style={{ fontWeight: 600, fontSize: 13.5 }}>{job.workflow_name}</div>
                    <div className="mono" style={{ fontSize: 11, color: 'var(--ink-muted)' }}>
                      {job.id} · {job.current_node}
                    </div>
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <span className={`status-tag status-${job.status}`}>{job.status}</span>
                    {(job.status === 'queued' || job.status === 'running') && (
                      <button
                        type="button"
                        className="btn btn-secondary btn-sm"
                        onClick={() => api.cancelJob(job.id).then(onRefreshJobs)}
                      >
                        {t(lang, 'cancelJob')}
                      </button>
                    )}
                  </div>
                </div>

                {(job.status === 'running' || job.status === 'queued') && (
                  <div className="meter-track">
                    <div className="meter-fill" style={{ width: `${Math.max(6, job.progress)}%` }} />
                  </div>
                )}

                {job.error_msg && (
                  <div style={{ fontSize: 12, color: 'var(--danger)' }}>{job.error_msg}</div>
                )}

                {job.outputs && job.outputs.length > 0 && (
                  <div className="job-outputs">
                    {job.outputs.map((url) => (
                      <img
                        key={url}
                        src={url}
                        alt={job.workflow_name}
                        className="thumb-img"
                        loading="lazy"
                        onClick={() => onPreviewImage(url)}
                      />
                    ))}
                  </div>
                )}
              </article>
            ))
          )}
        </section>
      </div>

      {/* Import ComfyUI API Workflow JSON Modal */}
      {showImport && (
        <div className="modal-backdrop" onClick={() => setShowImport(false)}>
          <form className="modal-card" onClick={(e) => e.stopPropagation()} onSubmit={handleImportWorkflow}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <h3 style={{ margin: 0 }}>Import ComfyUI API Workflow JSON</h3>
              <button type="button" className="icon-btn" onClick={() => setShowImport(false)}>
                <X size={15} />
              </button>
            </div>
            {importErr && <div className="banner-error">{importErr}</div>}
            <div className="field">
              <label htmlFor="imp-name">Workflow Name</label>
              <input
                id="imp-name"
                className="input"
                required
                placeholder="My Custom Flux LoRA"
                value={wfName}
                onChange={(e) => setWfName(e.target.value)}
              />
            </div>
            <div className="form-grid">
              <div className="field">
                <label htmlFor="imp-desc">Description</label>
                <input
                  id="imp-desc"
                  className="input"
                  placeholder="Short summary..."
                  value={wfDesc}
                  onChange={(e) => setWfDesc(e.target.value)}
                />
              </div>
              <div className="field">
                <label htmlFor="imp-gpu">Recommended GPU</label>
                <select id="imp-gpu" className="select" value={wfGpu} onChange={(e) => setWfGpu(e.target.value)}>
                  <option value="T4">T4 (16GB)</option>
                  <option value="L4">L4 (24GB)</option>
                  <option value="A100">A100 (40GB)</option>
                  <option value="G4">G4 (96GB)</option>
                </select>
              </div>
            </div>
            <div className="field">
              <label htmlFor="imp-json">ComfyUI API Format JSON (Export API)</label>
              <textarea
                id="imp-json"
                className="textarea mono"
                style={{ minHeight: 160 }}
                required
                placeholder='{"3": {"class_type": "KSampler", "inputs": {...}}}'
                value={wfJson}
                onChange={(e) => setWfJson(e.target.value)}
              />
            </div>
            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
              <button type="button" className="btn btn-secondary" onClick={() => setShowImport(false)}>
                Cancel
              </button>
              <button type="submit" className="btn btn-primary">
                Parse &amp; Save Workflow
              </button>
            </div>
          </form>
        </div>
      )}
    </>
  );
}
