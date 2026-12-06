import { useCallback, useEffect, useState } from 'react';
import {
  Cpu,
  HardDrive,
  Languages,
  LogOut,
  Moon,
  Settings as SettingsIcon,
  Sparkles,
  Sun,
} from 'lucide-react';
import {
  api,
  type AccountStatus,
  type AuthStatus,
  type BootLogEntry,
  type DriveFile,
  type Job,
  type Runtime,
  type RuntimeSpec,
  type SavedAccount,
  type Settings,
  type Workflow,
} from './lib/api';
import { t, type Lang } from './lib/i18n';
import { AuthGate } from './components/AuthGate';
import { ComputeView } from './components/ComputeView';
import { StudioView } from './components/StudioView';
import { DriveView } from './components/DriveView';
import { SettingsView } from './components/SettingsView';

type Tab = 'compute' | 'studio' | 'drive' | 'settings';

export function App() {
  const [lang, setLang] = useState<Lang>(() => (localStorage.getItem('blaco_lang') as Lang) || 'zh');
  const [theme, setTheme] = useState<'light' | 'dark'>(
    () => (localStorage.getItem('blaco_theme') as 'light' | 'dark') || 'light',
  );
  const [tab, setTab] = useState<Tab>(() => {
    const q = new URLSearchParams(window.location.search).get('tab');
    return q === 'compute' || q === 'drive' || q === 'settings' ? q : 'studio';
  });

  const [auth, setAuth] = useState<AuthStatus | null>(null);
  const [account, setAccount] = useState<AccountStatus | null>(null);
  const [accounts, setAccounts] = useState<SavedAccount[]>([]);
  const [settings, setSettings] = useState<Settings | null>(null);
  const [specs, setSpecs] = useState<RuntimeSpec[]>([]);
  const [runtimes, setRuntimes] = useState<Runtime[]>([]);
  const [logs, setLogs] = useState<BootLogEntry[]>([]);
  const [workflows, setWorkflows] = useState<Workflow[]>([]);
  const [jobs, setJobs] = useState<Job[]>([]);
  const [outputs, setOutputs] = useState<DriveFile[]>([]);
  const [models, setModels] = useState<DriveFile[]>([]);
  const [inputs, setInputs] = useState<DriveFile[]>([]);
  const [previewImg, setPreviewImg] = useState<string | null>(null);

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme);
    localStorage.setItem('blaco_theme', theme);
  }, [theme]);

  useEffect(() => {
    localStorage.setItem('blaco_lang', lang);
  }, [lang]);

  const checkAuth = useCallback(async () => {
    try {
      const st = await api.authStatus();
      setAuth(st);
    } catch {
      setAuth({ setup_complete: false, authenticated: false });
    }
  }, []);

  const refreshDrive = useCallback(async () => {
    const [o, m, i] = await Promise.allSettled([
      api.listDriveFiles('output'),
      api.listDriveFiles('models'),
      api.listDriveFiles('input'),
    ]);
    if (o.status === 'fulfilled') setOutputs(o.value.files);
    if (m.status === 'fulfilled') setModels(m.value.files);
    if (i.status === 'fulfilled') setInputs(i.value.files);
  }, []);

  const refreshAll = useCallback(async () => {
    const [accRes, accsRes, setRes, specRes, rtRes, wfRes, jobRes] = await Promise.allSettled([
      api.accountStatus(),
      api.listAccounts(),
      api.getSettings(),
      api.listSpecs(),
      api.listRuntimes(),
      api.listWorkflows(),
      api.listJobs(),
    ]);
    if (accRes.status === 'fulfilled') setAccount(accRes.value);
    if (accsRes.status === 'fulfilled') setAccounts(accsRes.value.accounts);
    if (setRes.status === 'fulfilled') setSettings(setRes.value);
    if (specRes.status === 'fulfilled') setSpecs(specRes.value.specs);
    if (rtRes.status === 'fulfilled') setRuntimes(rtRes.value.runtimes);
    if (wfRes.status === 'fulfilled') setWorkflows(wfRes.value.workflows);
    if (jobRes.status === 'fulfilled') setJobs(jobRes.value.jobs);
    await refreshDrive();
  }, [refreshDrive]);

  useEffect(() => {
    checkAuth();
  }, [checkAuth]);

  useEffect(() => {
    if (!auth?.authenticated) return;
    refreshAll();

    // Real-time lightweight SSE subscription
    const es = new EventSource('/api/v1/events');
    es.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data) as { type: string; payload?: unknown };
        switch (msg.type) {
          case 'runtimes_sync':
            setRuntimes((msg.payload as Runtime[]) || []);
            break;
          case 'runtime_log': {
            const p = msg.payload as { entry?: BootLogEntry };
            if (p?.entry) {
              setLogs((prev) => [...prev.slice(-120), p.entry!]);
            }
            break;
          }
          case 'prep_log': {
            const entry = msg.payload as BootLogEntry;
            if (entry?.message) {
              setLogs((prev) => [...prev.slice(-120), entry]);
            }
            break;
          }
          case 'job_update': {
            const job = msg.payload as Job;
            setJobs((prev) => {
              const idx = prev.findIndex((x) => x.id === job.id);
              if (idx >= 0) {
                const copy = [...prev];
                copy[idx] = job;
                return copy;
              }
              return [job, ...prev];
            });
            break;
          }
          case 'drive_updated':
            refreshDrive();
            break;
          case 'runtime_destroyed':
            api.listRuntimes().then((r) => setRuntimes(r.runtimes)).catch(() => {});
            break;
        }
      } catch {
        // Ignore non-JSON keepalive frames
      }
    };
    return () => es.close();
  }, [auth?.authenticated, refreshAll, refreshDrive]);

  async function handleLogout() {
    await api.logout();
    await checkAuth();
  }

  if (!auth) {
    return (
      <main className="auth-screen">
        <div className="mono" style={{ color: 'var(--ink-muted)' }}>
          Loading Blaco...
        </div>
      </main>
    );
  }

  if (!auth.authenticated) {
    return <AuthGate setupComplete={auth.setup_complete} lang={lang} onSuccess={checkAuth} />;
  }

  const navItems: { id: Tab; label: string; icon: typeof Cpu; badge?: number }[] = [
    { id: 'studio', label: t(lang, 'navStudio'), icon: Sparkles },
    { id: 'compute', label: t(lang, 'navCompute'), icon: Cpu, badge: runtimes.length || undefined },
    { id: 'drive', label: t(lang, 'navDrive'), icon: HardDrive },
    { id: 'settings', label: t(lang, 'navSettings'), icon: SettingsIcon },
  ];

  return (
    <div className="app-shell">
      {/* Desktop Left Navigation Rail */}
      <aside className="sidebar">
        <div>
          <div className="brand">
            <img src="/icon.svg" alt="Blaco" className="brand-mark" />
            <div>
              <div className="brand-name">Blaco</div>
              <div className="brand-sub">{t(lang, 'brandSub')}</div>
            </div>
          </div>

          <nav className="nav-list" aria-label="Primary Navigation">
            {navItems.map((item) => {
              const Icon = item.icon;
              return (
                <button
                  key={item.id}
                  id={`nav-${item.id}`}
                  type="button"
                  className={`nav-btn ${tab === item.id ? 'active' : ''}`}
                  onClick={() => setTab(item.id)}
                >
                  <Icon size={17} />
                  <span>{item.label}</span>
                  {item.badge ? <span className="nav-badge">{item.badge}</span> : null}
                </button>
              );
            })}
          </nav>
        </div>

        <div className="sidebar-footer">
          {account && (
            <div className="tier-chip">
              <span className="tier-chip-label">{account.tier_label}</span>
              <span className="tier-chip-email">{account.email || 'Not connected'}</span>
            </div>
          )}
          <div className="utility-row">
            <button
              type="button"
              className="icon-btn"
              style={{ flex: 1 }}
              onClick={() => setLang(lang === 'zh' ? 'en' : 'zh')}
            >
              <Languages size={14} />
              {lang === 'zh' ? 'EN' : '中文'}
            </button>
            <button
              type="button"
              className="icon-btn"
              style={{ flex: 1 }}
              onClick={() => setTheme(theme === 'light' ? 'dark' : 'light')}
            >
              {theme === 'light' ? <Moon size={14} /> : <Sun size={14} />}
            </button>
            <button
              type="button"
              className="icon-btn"
              title={t(lang, 'logout')}
              onClick={handleLogout}
            >
              <LogOut size={14} />
            </button>
          </div>
        </div>
      </aside>

      {/* Main Content Area */}
      <div className="main-area">
        {/* Mobile Top Bar */}
        <header className="mobile-topbar">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <img src="/icon.svg" alt="Blaco" style={{ width: 24, height: 24, borderRadius: 6 }} />
            <span className="brand-name">Blaco</span>
            {runtimes.length > 0 && (
              <span className="status-tag status-ready mono">{runtimes.length} ON</span>
            )}
          </div>
          <div style={{ display: 'flex', gap: 6 }}>
            <button
              type="button"
              className="icon-btn"
              onClick={() => setLang(lang === 'zh' ? 'en' : 'zh')}
            >
              {lang === 'zh' ? 'EN' : '中'}
            </button>
            <button
              type="button"
              className="icon-btn"
              onClick={() => setTheme(theme === 'light' ? 'dark' : 'light')}
            >
              {theme === 'light' ? <Moon size={14} /> : <Sun size={14} />}
            </button>
          </div>
        </header>

        <main className="workspace">
          {tab === 'compute' && (
            <ComputeView
              lang={lang}
              account={account}
              specs={specs}
              runtimes={runtimes}
              logs={logs}
              onRefresh={refreshAll}
              onAppendLog={(entry) => setLogs((prev) => [...prev.slice(-120), entry])}
              onJumpToStudio={() => setTab('studio')}
            />
          )}

          {tab === 'studio' && (
            <StudioView
              lang={lang}
              specs={specs}
              runtimes={runtimes}
              workflows={workflows}
              jobs={jobs}
              models={models}
              inputs={inputs}
              onRefreshWorkflows={() => api.listWorkflows().then((r) => setWorkflows(r.workflows))}
              onRefreshJobs={() => api.listJobs().then((r) => setJobs(r.jobs))}
              onRefreshDrive={refreshDrive}
              onPreviewImage={setPreviewImg}
            />
          )}

          {tab === 'drive' && (
            <DriveView
              lang={lang}
              outputs={outputs}
              models={models}
              inputs={inputs}
              onRefresh={refreshDrive}
              onPreviewImage={setPreviewImg}
            />
          )}

          {tab === 'settings' && (
            <SettingsView
              lang={lang}
              settings={settings}
              accounts={accounts}
              onRefresh={refreshAll}
            />
          )}
        </main>
      </div>

      {/* Mobile Bottom Navigation */}
      <nav className="mobile-bottombar" aria-label="Mobile Navigation">
        {navItems.map((item) => {
          const Icon = item.icon;
          return (
            <button
              key={item.id}
              type="button"
              className={`mobile-tab ${tab === item.id ? 'active' : ''}`}
              onClick={() => setTab(item.id)}
            >
              <Icon size={19} />
              <span>{item.label}</span>
            </button>
          );
        })}
      </nav>

      {/* Image Preview Lightbox */}
      {previewImg && (
        <div className="modal-backdrop" onClick={() => setPreviewImg(null)}>
          <img src={previewImg} alt="Generated output preview" className="lightbox-img" />
        </div>
      )}
    </div>
  );
}

export default App;
