import { useEffect, useState } from 'react';
import { Check, Cloud, Copy, FileJson, KeyRound, Server, Trash2, Upload } from 'lucide-react';
import { api, type SavedAccount, type Settings } from '../lib/api';
import { t, type Lang } from '../lib/i18n';

interface Props {
  lang: Lang;
  settings: Settings | null;
  accounts: SavedAccount[];
  onRefresh: () => void;
}

export function SettingsView({ lang, settings, accounts, onRefresh }: Props) {
  const [provider, setProvider] = useState<'mock' | 'colab'>('mock');
  const [mockTier, setMockTier] = useState<'free' | 'pro' | 'pro_plus' | 'ai_ultra'>('pro');
  const [tunnelMode, setTunnelMode] = useState<'jupyter_proxy' | 'cloudflared'>('jupyter_proxy');
  const [idleMin, setIdleMin] = useState(15);
  const [driveRoot, setDriveRoot] = useState('Blaco');
  const [quotaProject, setQuotaProject] = useState('');
  const [oauthJson, setOauthJson] = useState('');
  const [copiedUri, setCopiedUri] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);

  useEffect(() => {
    if (!settings) return;
    setProvider(settings.active_provider);
    setMockTier(settings.mock_tier);
    setTunnelMode(settings.tunnel_mode || 'jupyter_proxy');
    setIdleMin(settings.idle_timeout_minutes);
    setDriveRoot(settings.drive_root_folder);
    setQuotaProject(settings.google_quota_project || '');
  }, [settings]);

  async function saveCoreSettings(e: React.FormEvent) {
    e.preventDefault();
    setMsg(null);
    try {
      await api.updateSettings({
        active_provider: provider,
        mock_tier: mockTier,
        tunnel_mode: tunnelMode,
        idle_timeout_minutes: Number(idleMin),
        drive_root_folder: driveRoot,
        google_quota_project: quotaProject,
      });
      setMsg({ kind: 'ok', text: t(lang, 'saved') });
      onRefresh();
    } catch (err) {
      setMsg({ kind: 'err', text: err instanceof Error ? err.message : 'Save failed' });
    }
  }

  async function importOAuthJsonString(rawText: string, explicitProject = '') {
    setMsg(null);
    try {
      const res = await api.saveOAuthConfig(rawText, explicitProject);
      if (res.quota_project) {
        setQuotaProject(res.quota_project);
      }
      setOauthJson('');
      setMsg({
        kind: 'ok',
        text:
          lang === 'zh'
            ? `OAuth 客户端 JSON 已加密保存${res.quota_project ? `（自动识别项目：${res.quota_project}）` : ''}，现在可以一键点击「连接 Google 账号」。`
            : `Google OAuth client JSON encrypted & saved${res.quota_project ? ` (auto-detected project: ${res.quota_project})` : ''}. Click Connect Google Account to sign in.`,
      });
      onRefresh();
    } catch (err) {
      setMsg({ kind: 'err', text: err instanceof Error ? err.message : 'Invalid OAuth JSON' });
    }
  }

  async function handleOAuthFile(file: File) {
    const text = await file.text();
    await importOAuthJsonString(text, '');
  }

  async function saveOAuthManual(e: React.FormEvent) {
    e.preventDefault();
    await importOAuthJsonString(oauthJson, quotaProject);
  }

  async function copyCallbackURI() {
    const uri = settings?.oauth_callback_url || `${window.location.origin}/api/v1/oauth/callback`;
    try {
      await navigator.clipboard.writeText(uri);
      setCopiedUri(true);
      setTimeout(() => setCopiedUri(false), 1800);
    } catch {
      // Fallback ignored if clipboard blocked on non-HTTPS LAN IP
    }
  }

  async function connectGoogle() {
    setMsg(null);
    try {
      const { auth_url } = await api.startOAuth();
      window.location.href = auth_url;
    } catch (err) {
      setMsg({ kind: 'err', text: err instanceof Error ? err.message : 'OAuth start failed' });
    }
  }

  const callbackURI = settings?.oauth_callback_url || `${window.location.origin}/api/v1/oauth/callback`;

  return (
    <>
      <header className="page-header">
        <div>
          <h1 className="page-title">{t(lang, 'settingsTitle')}</h1>
          <p className="page-subtitle">
            {t(lang, 'serverFootprint')}:{' '}
            <span className="mono">
              {settings ? `${settings.memory_mb} MB heap / ${settings.sys_memory_mb} MB sys` : '—'}
            </span>
          </p>
        </div>
      </header>

      {msg && <div className={msg.kind === 'ok' ? 'banner-ok' : 'banner-error'}>{msg.text}</div>}

      {/* Core Runtime & Watchdog Settings */}
      <form className="panel" onSubmit={saveCoreSettings} style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
        <h2 className="panel-title">
          <Server size={16} />
          {t(lang, 'providerMode')} &amp; Watchdog
        </h2>

        <div className="form-grid">
          <div className="field">
            <label htmlFor="set-provider">{t(lang, 'providerMode')}</label>
            <select
              id="set-provider"
              className="select"
              value={provider}
              onChange={(e) => setProvider(e.target.value as 'mock' | 'colab')}
            >
              <option value="mock">{t(lang, 'modeMock')}</option>
              <option value="colab">{t(lang, 'modeColab')}</option>
            </select>
          </div>

          {provider === 'mock' ? (
            <div className="field">
              <label htmlFor="set-tier">{t(lang, 'mockTierLabel')}</label>
              <select
                id="set-tier"
                className="select"
                value={mockTier}
                onChange={(e) => setMockTier(e.target.value as Settings['mock_tier'])}
              >
                <option value="free">Colab Free (CPU + T4)</option>
                <option value="pro">Colab Pro (CPU + T4 + L4)</option>
                <option value="pro_plus">Colab Pro+ (+ A100)</option>
                <option value="ai_ultra">Google AI Ultra (+ G4 96GB)</option>
              </select>
            </div>
          ) : (
            <div className="field">
              <label htmlFor="set-tunnel">ComfyUI Transport Channel</label>
              <select
                id="set-tunnel"
                className="select"
                value={tunnelMode}
                onChange={(e) => setTunnelMode(e.target.value as 'jupyter_proxy' | 'cloudflared')}
              >
                <option value="jupyter_proxy">Colab Private Jupyter Proxy (Recommended)</option>
                <option value="cloudflared">Cloudflare Quick Tunnel (Fallback)</option>
              </select>
            </div>
          )}

          <div className="field">
            <label htmlFor="set-idle">{t(lang, 'watchdogLabel')}</label>
            <input
              id="set-idle"
              className="input mono"
              type="number"
              min={1}
              max={180}
              value={idleMin}
              onChange={(e) => setIdleMin(Number(e.target.value))}
            />
          </div>

          <div className="field">
            <label htmlFor="set-drive">{t(lang, 'driveRootLabel')}</label>
            <input
              id="set-drive"
              className="input"
              value={driveRoot}
              onChange={(e) => setDriveRoot(e.target.value)}
            />
          </div>
        </div>

        <div>
          <button id="save-settings" type="submit" className="btn btn-primary btn-sm">
            <Check size={14} />
            {t(lang, 'saveSettings')}
          </button>
        </div>
      </form>

      {/* Google OAuth2 Setup (Drag-and-drop JSON + Copy Callback URI + Least-Privilege drive.file) */}
      <section className="panel" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
        <div className="panel-header" style={{ marginBottom: 0 }}>
          <div>
            <h2 className="panel-title">
              <KeyRound size={16} />
              {t(lang, 'googleAuthTitle')}
            </h2>
            <p className="page-subtitle">
              {lang === 'zh'
                ? '仅请求 Colab 与 drive.file 最小权限（只访问 Blaco 自身目录，不读取私人网盘文件）。导入一次 JSON 后即可随时一键登录/切号。'
                : 'Uses least-privilege drive.file + colaboratory scopes (never reads unrelated private Drive files). Import your OAuth JSON once, then sign in with one click.'}
            </p>
          </div>
          <span className={`status-tag ${settings?.has_oauth_client ? 'status-ready' : 'status-muted'}`}>
            {settings?.has_oauth_client ? 'OAuth JSON Ready' : 'Not Configured'}
          </span>
        </div>

        {/* Step 1: Copy Authorized Redirect URI */}
        <div className="field">
          <label>
            {lang === 'zh'
              ? '1. Google Cloud 回调地址（Authorized redirect URI · 一键复制）'
              : '1. Authorized Redirect URI (paste into Google Cloud OAuth Web Client)'}
          </label>
          <div style={{ display: 'flex', gap: 8 }}>
            <input className="input mono" readOnly value={callbackURI} onFocus={(e) => e.currentTarget.select()} />
            <button type="button" className="btn btn-secondary btn-sm" onClick={copyCallbackURI}>
              {copiedUri ? <Check size={14} /> : <Copy size={14} />}
              {copiedUri ? (lang === 'zh' ? '已复制' : 'Copied') : lang === 'zh' ? '复制' : 'Copy'}
            </button>
          </div>
        </div>

        {/* Step 2: Drag & Drop or Select client_secret_*.json */}
        <div
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={(e) => {
            e.preventDefault();
            setDragging(false);
            const f = e.dataTransfer.files?.[0];
            if (f) handleOAuthFile(f);
          }}
          style={{
            border: `1.5px dashed ${dragging ? 'var(--accent)' : 'var(--border-strong)'}`,
            background: dragging ? 'var(--accent-soft)' : 'var(--surface-subtle)',
            borderRadius: 'var(--radius-md)',
            padding: '18px 16px',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 12,
            flexWrap: 'wrap',
            transition: 'border-color 0.14s ease, background 0.14s ease',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <FileJson size={22} color="var(--accent)" />
            <div>
              <div style={{ fontWeight: 600, fontSize: 13.5 }}>
                {lang === 'zh'
                  ? '2. 拖拽或选择上传 Google OAuth 客户端 JSON 文件'
                  : '2. Drop or choose your Google OAuth Client JSON file'}
              </div>
              <div style={{ fontSize: 12, color: 'var(--ink-muted)' }}>
                {lang === 'zh'
                  ? '自动识别 project_id 填好 Quota Project，本地 AES-256-GCM 加密保存'
                  : 'Auto-extracts project_id as Quota Project and encrypts locally with AES-256-GCM'}
                {quotaProject ? ` · Project: ${quotaProject}` : ''}
              </div>
            </div>
          </div>

          <label className="btn btn-secondary btn-sm">
            <Upload size={14} />
            {lang === 'zh' ? '选择 JSON 文件' : 'Upload JSON'}
            <input
              id="upload-oauth-json"
              type="file"
              accept=".json,application/json"
              hidden
              onChange={(e) => {
                const f = e.target.files?.[0];
                if (f) handleOAuthFile(f);
                e.currentTarget.value = '';
              }}
            />
          </label>
        </div>

        {/* Step 3: One-click Connect Google Account */}
        <div style={{ display: 'flex', gap: 10, alignItems: 'center', flexWrap: 'wrap' }}>
          <button
            id="connect-google-btn"
            type="button"
            className="btn btn-primary"
            disabled={!settings?.has_oauth_client}
            onClick={connectGoogle}
          >
            <Cloud size={15} />
            {t(lang, 'connectGoogleBtn')}
          </button>
          {!settings?.has_oauth_client && (
            <span style={{ fontSize: 12, color: 'var(--ink-muted)' }}>
              {lang === 'zh' ? '请先在上方导入一次 OAuth JSON 文件' : 'Import OAuth JSON above first'}
            </span>
          )}
        </div>

        {/* Optional Manual Paste Fallback */}
        <details style={{ borderTop: '1px solid var(--border)', paddingTop: 10 }}>
          <summary style={{ cursor: 'pointer', fontSize: 12.5, color: 'var(--ink-muted)', fontWeight: 500 }}>
            {lang === 'zh' ? '高级：手动粘贴 JSON 或覆盖 GCP Quota Project ID' : 'Advanced: Paste JSON manually or override Quota Project ID'}
          </summary>
          <form onSubmit={saveOAuthManual} style={{ display: 'flex', flexDirection: 'column', gap: 10, marginTop: 10 }}>
            <div className="field">
              <label htmlFor="set-qp">GCP Quota Project ID</label>
              <input
                id="set-qp"
                className="input mono"
                placeholder={t(lang, 'quotaProjectPlaceholder')}
                value={quotaProject}
                onChange={(e) => setQuotaProject(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor="set-oauth-json">Google OAuth Web Client JSON</label>
              <textarea
                id="set-oauth-json"
                className="textarea mono"
                placeholder={t(lang, 'oauthJsonPlaceholder')}
                value={oauthJson}
                onChange={(e) => setOauthJson(e.target.value)}
              />
            </div>
            <div>
              <button type="submit" className="btn btn-secondary btn-sm" disabled={!oauthJson.trim()}>
                {t(lang, 'saveOAuthBtn')}
              </button>
            </div>
          </form>
        </details>

        {/* Connected Multi-Account List */}
        {accounts.length > 0 && (
          <div style={{ marginTop: 8 }}>
            <div style={{ fontWeight: 600, fontSize: 13, marginBottom: 8 }}>{t(lang, 'connectedAccounts')}</div>
            <div className="file-table">
              {accounts.map((acc) => (
                <div className="file-row" key={acc.id}>
                  <div>
                    <div style={{ fontWeight: 600 }}>
                      {acc.name || acc.email}{' '}
                      <span className="status-tag status-muted" style={{ marginLeft: 6 }}>
                        {acc.tier}
                      </span>
                    </div>
                    <div className="mono" style={{ fontSize: 11.5, color: 'var(--ink-muted)' }}>
                      {acc.email}
                    </div>
                  </div>
                  <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
                    {acc.is_active ? (
                      <span className="status-tag status-ready">{t(lang, 'activeBadge')}</span>
                    ) : (
                      <button
                        type="button"
                        className="btn btn-secondary btn-sm"
                        onClick={() => api.activateAccount(acc.id).then(onRefresh)}
                      >
                        {t(lang, 'switchAccount')}
                      </button>
                    )}
                    <button
                      type="button"
                      className="btn btn-danger btn-sm"
                      onClick={() => api.deleteAccount(acc.id).then(onRefresh)}
                    >
                      <Trash2 size={13} />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}
      </section>
    </>
  );
}
