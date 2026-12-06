import { useState } from 'react';
import { Download, HardDrive, Trash2, Upload } from 'lucide-react';
import { api, formatBytes, type DriveFile } from '../lib/api';
import { t, type Lang } from '../lib/i18n';

interface Props {
  lang: Lang;
  outputs: DriveFile[];
  models: DriveFile[];
  inputs: DriveFile[];
  onRefresh: () => void;
  onPreviewImage: (url: string) => void;
}

export function DriveView({ lang, outputs, models, inputs, onRefresh, onPreviewImage }: Props) {
  const [cat, setCat] = useState<'output' | 'models' | 'input'>('output');
  const [uploading, setUploading] = useState(false);
  const [error, setError] = useState('');

  const files = cat === 'output' ? outputs : cat === 'models' ? models : inputs;

  async function handleUpload(file: File) {
    setUploading(true);
    setError('');
    try {
      await api.uploadDriveFile(file, cat === 'models' ? 'models' : 'input', cat === 'models' ? 'checkpoints' : '');
      onRefresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Upload failed');
    } finally {
      setUploading(false);
    }
  }

  async function handleDelete(id: string) {
    try {
      await api.deleteDriveFile(id);
      onRefresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Delete failed');
    }
  }

  return (
    <>
      <header className="page-header">
        <div>
          <h1 className="page-title">{t(lang, 'driveTitle')}</h1>
          <p className="page-subtitle">/MyDrive/Blaco/{cat}/</p>
        </div>
        <span className="status-tag status-ready">{t(lang, 'driveOfflineBadge')}</span>
      </header>

      {error && <div className="banner-error">{error}</div>}

      <section className="panel" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        <div className="panel-header" style={{ marginBottom: 0 }}>
          <div className="segmented">
            <button
              type="button"
              className={`seg-btn ${cat === 'output' ? 'active' : ''}`}
              onClick={() => setCat('output')}
            >
              {t(lang, 'tabOutput')} ({outputs.length})
            </button>
            <button
              type="button"
              className={`seg-btn ${cat === 'models' ? 'active' : ''}`}
              onClick={() => setCat('models')}
            >
              {t(lang, 'tabModels')} ({models.length})
            </button>
            <button
              type="button"
              className={`seg-btn ${cat === 'input' ? 'active' : ''}`}
              onClick={() => setCat('input')}
            >
              {t(lang, 'tabInput')} ({inputs.length})
            </button>
          </div>

          {cat !== 'output' && (
            <label className="btn btn-secondary btn-sm">
              <Upload size={14} />
              {uploading ? 'Uploading...' : t(lang, 'uploadInput')}
              <input
                type="file"
                hidden
                disabled={uploading}
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  if (f) handleUpload(f);
                }}
              />
            </label>
          )}
        </div>

        {files.length === 0 ? (
          <div className="empty-state">{t(lang, 'emptyFolder')}</div>
        ) : cat === 'output' || cat === 'input' ? (
          <div className="gallery-grid">
            {files.map((f) => {
              const isImg = f.mime_type.startsWith('image/') || /\.(png|jpe?g|webp)$/i.test(f.name);
              return (
                <article className="gallery-item" key={f.id}>
                  {isImg ? (
                    <img
                      src={f.content_url}
                      alt={f.name}
                      loading="lazy"
                      onClick={() => onPreviewImage(f.content_url)}
                    />
                  ) : (
                    <div
                      style={{
                        aspectRatio: '1',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'center',
                        background: 'var(--surface-subtle)',
                      }}
                    >
                      <HardDrive size={28} color="var(--ink-muted)" />
                    </div>
                  )}
                  <div className="gallery-meta">
                    <div
                      style={{
                        fontWeight: 600,
                        fontSize: 12.5,
                        whiteSpace: 'nowrap',
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                      }}
                      title={f.name}
                    >
                      {f.name}
                    </div>
                    <div className="mono" style={{ fontSize: 11, color: 'var(--ink-muted)' }}>
                      {formatBytes(f.size_bytes)}
                    </div>
                    <div style={{ display: 'flex', gap: 6, marginTop: 2 }}>
                      <a
                        className="btn btn-secondary btn-sm"
                        style={{ flex: 1 }}
                        href={`${f.content_url}?download=1`}
                      >
                        <Download size={13} />
                        {t(lang, 'download')}
                      </a>
                      <button
                        type="button"
                        className="btn btn-danger btn-sm"
                        aria-label={t(lang, 'delete')}
                        onClick={() => handleDelete(f.id)}
                      >
                        <Trash2 size={13} />
                      </button>
                    </div>
                  </div>
                </article>
              );
            })}
          </div>
        ) : (
          <div className="file-table">
            {files.map((f) => (
              <div className="file-row" key={f.id}>
                <div>
                  <div style={{ fontWeight: 600 }}>{f.name}</div>
                  <div className="mono" style={{ fontSize: 11.5, color: 'var(--ink-muted)' }}>
                    models/{f.subdir || 'root'} · {formatBytes(f.size_bytes)}
                  </div>
                </div>
                <button
                  type="button"
                  className="btn btn-danger btn-sm"
                  onClick={() => handleDelete(f.id)}
                >
                  <Trash2 size={13} />
                  {t(lang, 'delete')}
                </button>
              </div>
            ))}
          </div>
        )}
      </section>
    </>
  );
}
