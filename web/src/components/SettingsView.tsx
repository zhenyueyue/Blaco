import { useEffect, useState } from 'react';
import { Check, Cloud, KeyRound, Server, Trash2 } from 'lucide-react';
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

  async function saveOAuth(e: React.FormEvent) {
    e.preventDefault();
    setMsg(null);
    try {
      await api.saveOAuthConfig(oauthJson, quotaProject);
      setOauthJson('');
      setMsg({ kind: 'ok', text: 'Google OAuth client JSON encrypted & saved.' });
      onRefresh();
    } catch (err) {
      setMsg({ kind: 'err', text: err instanceof Error ? err.message : 'Invalid OAuth JSON' });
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

      {/* Google OAuth2 Setup */}
      <section className="panel" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
        <div className="panel-header" style={{ marginBottom: 0 }}>
          <div>
            <h2 className="panel-title">
              <KeyRound size={16} />
              {t(lang, 'googleAuthTitle')}
            </h2>
            <p className="page-subtitle">{t(lang, 'googleAuthDesc')}</p>
          </div>
          <span className={`status-tag ${settings?.has_oauth_client ? 'status-ready' : 'status-muted'}`}>
            {settings?.has_oauth_client ? 'OAuth JSON Configured' : 'Not Configured'}
          </span>
        </div>

        <form onSubmit={saveOAuth} style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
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
            <label htmlFor="set-oauth-json">Google OAuth Web Client JSON (encrypted at rest via AES-256-GCM)</label>
            <textarea
              id="set-oauth-json"
              className="textarea mono"
              placeholder={t(lang, 'oauthJsonPlaceholder')}
              value={oauthJson}
              onChange={(e) => setOauthJson(e.target.value)}
            />
          </div>
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
            <button type="submit" className="btn btn-secondary btn-sm" disabled={!oauthJson.trim()}>
              {t(lang, 'saveOAuthBtn')}
            </button>
            <button
              id="connect-google-btn"
              type="button"
              className="btn btn-primary btn-sm"
              disabled={!settings?.has_oauth_client}
              onClick={connectGoogle}
            >
              <Cloud size={14} />
              {t(lang, 'connectGoogleBtn')}
            </button>
          </div>
        </form>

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
