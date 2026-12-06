import { useState } from 'react';
import { Lock, ShieldCheck } from 'lucide-react';
import { api } from '../lib/api';
import { t, type Lang } from '../lib/i18n';

interface Props {
  setupComplete: boolean;
  lang: Lang;
  onSuccess: () => void;
}

export function AuthGate({ setupComplete, lang, onSuccess }: Props) {
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError('');
    if (!setupComplete && password !== confirm) {
      setError(t(lang, 'passwordMismatch'));
      return;
    }
    setBusy(true);
    try {
      if (setupComplete) {
        await api.login(password);
      } else {
        await api.setup(password);
      }
      onSuccess();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Request failed');
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="auth-screen">
      <form className="auth-card" onSubmit={handleSubmit}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
          <img src="/icon.svg" alt="Blaco" className="brand-mark" />
          <div>
            <div className="brand-name">Blaco</div>
            <div className="brand-sub">{t(lang, 'brandSub')}</div>
          </div>
        </div>

        <div>
          <h1 style={{ margin: '0 0 6px', fontSize: 20 }}>
            {setupComplete ? t(lang, 'loginTitle') : t(lang, 'setupTitle')}
          </h1>
          <p style={{ margin: 0, color: 'var(--ink-muted)', fontSize: 13 }}>
            {setupComplete ? t(lang, 'loginDesc') : t(lang, 'setupDesc')}
          </p>
        </div>

        {error && <div className="banner-error">{error}</div>}

        <div className="field">
          <label htmlFor="auth-password">Password</label>
          <input
            id="auth-password"
            className="input"
            type="password"
            required
            minLength={6}
            autoFocus
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder={t(lang, 'passwordPlaceholder')}
          />
        </div>

        {!setupComplete && (
          <div className="field">
            <label htmlFor="auth-confirm">Confirm</label>
            <input
              id="auth-confirm"
              className="input"
              type="password"
              required
              minLength={6}
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
              placeholder={t(lang, 'confirmPasswordPlaceholder')}
            />
          </div>
        )}

        <button id="auth-submit" type="submit" className="btn btn-primary" disabled={busy}>
          {setupComplete ? <Lock size={15} /> : <ShieldCheck size={15} />}
          {setupComplete ? t(lang, 'loginBtn') : t(lang, 'setupBtn')}
        </button>
      </form>
    </main>
  );
}
