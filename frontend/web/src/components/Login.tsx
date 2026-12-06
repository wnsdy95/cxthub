import { useState, type FormEvent } from 'react';
import { firebaseEnabled, githubLoginEnabled, AuthStepError } from '../auth';
import { useLogin, useSignUp } from '../hooks';
import { useT, Rich } from '../i18n';
import { LocaleSwitcher } from './LocaleSwitcher';
import { isPostHogEnabled, posthog, posthogLog } from '../posthog';

/**
 * The sign-in card. `reason` says why it appeared (a link that needs an
 * account); `onBack` leaves it for the page the person came from.
 */
export function Login({ initialMode = 'login', reason, onBack }: { initialMode?: 'login' | 'signup'; reason?: string; onBack?: () => void } = {}) {
  const t = useT();
  const login = useLogin();
  const signUp = useSignUp();
  const [authMode, setAuthMode] = useState<'login' | 'signup'>(initialMode);
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [name, setName] = useState('');
  const [signedUp, setSignedUp] = useState(false); // show the email-verification notice after sign-up

  const busy = login.isPending || signUp.isPending;
  const err = login.error || signUp.error;
  const step = err instanceof AuthStepError ? err.step : null;

  function switchMode(mode: 'login' | 'signup') {
    setAuthMode(mode);
    setSignedUp(false);
    login.reset();
    signUp.reset();
  }

  function captureLogin(method: 'dev' | 'email') {
    if (isPostHogEnabled) posthog.capture('login_completed', { method });
    posthogLog.info('authentication completed', { auth_method: method });
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!firebaseEnabled) {
      login.mutate({ mode: 'dev', email, name }, { onSuccess: () => captureLogin('dev') });
      return;
    }
    if (authMode === 'signup') {
      signUp.mutate(
        { email, password },
        {
          // No session exists — Guide user to log in after clicking the verification link and switch to the login tab.
          onSuccess: () => {
            if (isPostHogEnabled) posthog.capture('account_signup_completed', { method: 'email' });
            posthogLog.info('account signup completed', { signup_method: 'email' });
            setSignedUp(true);
            setAuthMode('login');
            setPassword('');
          },
        },
      );
    } else {
      login.mutate({ mode: 'email', email, password }, { onSuccess: () => captureLogin('email') });
    }
  }

  return (
    <div className="auth-wrap">
      <div className="auth-card">
        {onBack && (
          <button type="button" className="ghost auth-back" onClick={onBack}>
            ← {t('auth.back')}
          </button>
        )}
        <div className="auth-head">
          <div className="brand">
            cxthub<span>/</span>
          </div>
          <div className="auth-head-side">
            {!firebaseEnabled && <span className="mode-chip">DEV</span>}
            <LocaleSwitcher className="in-form" />
          </div>
        </div>
        <p className="auth-tagline">{t('auth.tagline')}</p>
        {reason && <p className="auth-reason" role="status">{reason}</p>}

        {firebaseEnabled && (
          <div className="auth-tabs" role="tablist" aria-label={t('auth.tabsLabel')}>
            <button
              type="button"
              role="tab"
              aria-selected={authMode === 'login'}
              className={authMode === 'login' ? 'on' : ''}
              onClick={() => switchMode('login')}
            >
              {t('auth.tabLogin')}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={authMode === 'signup'}
              className={authMode === 'signup' ? 'on' : ''}
              onClick={() => switchMode('signup')}
            >
              {t('common.signUp')}
            </button>
          </div>
        )}

        {signedUp && (
          <p className="hint ok-msg" role="status">
            {t('auth.verifySent')}
          </p>
        )}

        <form onSubmit={submit} className="form">
          <input
            type="email"
            placeholder="you@team.com"
            aria-label={t('auth.emailAria')}
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            required
            autoFocus
          />
          {firebaseEnabled ? (
            <input
              type="password"
              placeholder={t('auth.password')}
              aria-label={t('auth.password')}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              required
              autoComplete={authMode === 'signup' ? 'new-password' : 'current-password'}
            />
          ) : (
            <input
              type="text"
              placeholder={t('auth.namePlaceholder')}
              aria-label={t('auth.nameDevAria')}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          )}
          <button type="submit" disabled={busy}>
            {busy
              ? t('auth.signingIn')
              : !firebaseEnabled
                ? t('auth.submitDev')
                : authMode === 'signup'
                  ? t('common.signUp')
                  : t('auth.tabLogin')}
          </button>
        </form>

        {firebaseEnabled && (
          <button className="google" type="button" disabled={busy} onClick={() => login.mutate({ mode: 'google' })}>
            {t('auth.google')}
          </button>
        )}
        {githubLoginEnabled && (
          <button className="google" type="button" disabled={busy} onClick={() => login.mutate({ mode: 'github' })}>
            {t('auth.github')}
          </button>
        )}
        {(step === 'verify-email' || step === 'missing-email') && <div className="form">
          {step === 'missing-email' && <button type="button" disabled={busy || !email.trim()} onClick={() => login.mutate({ mode: 'verification', action: 'email', email })}>{t('auth.verifyAddress')}</button>}
          <button type="button" disabled={busy} onClick={() => login.mutate({ mode: 'verification', action: 'check' })}>{t('auth.verificationDone')}</button>
          {step === 'verify-email' && <button type="button" className="ghost" disabled={busy} onClick={() => login.mutate({ mode: 'verification', action: 'resend' })}>{t('auth.resendVerification')}</button>}
        </div>}

        {!firebaseEnabled && (
          <p className="hint">
            <Rich>{t('auth.firebaseHint')}</Rich>
          </p>
        )}
        {err && (
          <p className="err" role="alert">
            {err.message}
          </p>
        )}
      </div>
    </div>
  );
}
