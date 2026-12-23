import { useEffect, useState, type FormEvent } from 'react';
import { firebaseEnabled, githubLoginEnabled, AuthFailure, AuthStepError } from '../auth';
import { useLogin, useSignUp } from '../hooks';
import { useT, Rich } from '../i18n';
import { EntryCard } from './EntryCard';
import { Failure } from './Failure';
import { Field, Note, SecretInput } from './Form';
import { PasswordReset } from './PasswordReset';
import { SignUpTerms } from './SignUpTerms';
import { track, type AuthSource } from '../telemetry/events';

/**
 * The sign-in card. `reason` says why it appeared (a link that needs an
 * account); `onBack` leaves it for the page the person came from.
 */
export function Login({ initialMode = 'login', source = 'gate', reason, onBack }: { initialMode?: 'login' | 'signup'; source?: AuthSource; reason?: string; onBack?: () => void } = {}) {
  const t = useT();
  const login = useLogin();
  const signUp = useSignUp();
  const [authMode, setAuthMode] = useState<'login' | 'signup'>(initialMode);
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [name, setName] = useState('');
  const [resetting, setResetting] = useState(false);
  const [signedUp, setSignedUp] = useState(false); // show the email-verification notice after sign-up
  // Counted once each time the card opens (App gives it a new key for each opening).
  // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the card opens.
  useEffect(() => { track('auth_opened', { mode: initialMode, source }); }, []);

  const busy = login.isPending || signUp.isPending;
  const err = login.error || signUp.error;
  const step = err instanceof AuthStepError ? err.step : null;

  function switchMode(mode: 'login' | 'signup') {
    if (mode !== authMode) track('auth_opened', { mode, source: 'switch' });
    setAuthMode(mode);
    setSignedUp(false);
    login.reset();
    signUp.reset();
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    if (!firebaseEnabled) {
      login.mutate({ mode: 'dev', email, name });
      return;
    }
    if (authMode === 'signup') {
      signUp.mutate(
        { email, password },
        {
          // No session exists — Guide user to log in after clicking the verification link and switch to the login tab.
          onSuccess: () => {
            setSignedUp(true);
            setAuthMode('login');
            setPassword('');
          },
        },
      );
    } else {
      login.mutate({ mode: 'email', email, password });
    }
  }

  const signingUp = firebaseEnabled && authMode === 'signup';
  const stopped = err instanceof AuthFailure && err.category === 'cancelled';
  // The form's own refusal is said over its button. What a provider or a further step says stands under the form.
  const onForm = Boolean(err) && !step && !stopped && (signUp.error !== null || login.variables?.mode === 'email' || login.variables?.mode === 'dev');
  // Only the sentences written for people are shown as they are; anything else gets the sentence for its kind.
  const said = err instanceof AuthStepError || (err instanceof AuthFailure && err.known) ? err.message : undefined;

  if (resetting) return <PasswordReset email={email} onEmail={setEmail} onBack={() => setResetting(false)} />;

  return (
    <EntryCard title={t('auth.tagline')} badge={firebaseEnabled ? undefined : 'DEV'}>
      {reason && <p className="ds-small entry-reason" role="status">{reason}</p>}

      {firebaseEnabled && (
        <fieldset className="ds-seg">
          <legend className="ds-vh">{t('auth.tabsLabel')}</legend>
          {(['login', 'signup'] as const).map((mode) => (
            <label key={mode}><input type="radio" name="auth-mode" checked={authMode === mode} onChange={() => switchMode(mode)} />{t(mode === 'login' ? 'auth.tabLogin' : 'common.signUp')}</label>
          ))}
        </fieldset>
      )}

      {signedUp && <Note level="info" word={t('auth.sentWord')} role="status"><p>{t('auth.verifySent')}</p></Note>}

      <form onSubmit={submit} className="ds-form entry-form">
        <Field label={t('auth.emailAria')}>{(control) => (
          <input {...control} className="ds-input" type="email" placeholder="you@team.com" value={email} onChange={(e) => setEmail(e.target.value)} required autoFocus autoComplete="username" />
        )}</Field>
        {firebaseEnabled ? (
          <Field label={t('auth.password')}>{(control) => (
            <SecretInput {...control} name={t('auth.passwordName')} value={password} onChange={(e) => setPassword(e.target.value)} required autoComplete={signingUp ? 'new-password' : 'current-password'} />
          )}</Field>
        ) : (
          <Field label={t('auth.nameDevAria')}>{(control) => (
            <input {...control} className="ds-input" type="text" value={name} onChange={(e) => setName(e.target.value)} />
          )}</Field>
        )}
        {onForm && (said ? <p className="ds-err" role="alert">{said}</p> : <Failure error={err} />)}
        {signingUp && <SignUpTerms />}
        {/* Not disabled while it waits: focus stays on it, and a second press sends nothing. */}
        <button type="submit" className="ds-btn ds-btn-1 ds-btn-l" aria-busy={busy || undefined}>
          {busy ? t('auth.signingIn') : !firebaseEnabled ? t('auth.submitDev') : signingUp ? t('common.signUp') : t('auth.tabLogin')}
        </button>
      </form>
      {firebaseEnabled && !signingUp && <p><button type="button" className="ds-quiet" disabled={busy} onClick={() => { login.reset(); setSignedUp(false); setPassword(''); setResetting(true); }}>{t('auth.forgot')}</button></p>}

      {err && !onForm && (stopped
        ? <Note word={t('auth.stoppedWord')} role="status"><p>{err.message}</p></Note>
        : step === 'verify-email'
          ? <Note level={err instanceof AuthStepError && err.sent ? 'info' : 'warn'} word={t(err instanceof AuthStepError && err.sent ? 'auth.sentWord' : 'common.checkWord')} role="alert"><p>{err.message}</p></Note>
          : <Failure message={said} error={err} />)}
      {(step === 'verify-email' || step === 'missing-email') && <div className="ds-stack ds-wide">
        {step === 'missing-email' && <button type="button" className="ds-btn" disabled={busy || !email.trim()} onClick={() => login.mutate({ mode: 'verification', action: 'email', email })}>{t('auth.verifyAddress')}</button>}
        <button type="button" className="ds-btn ds-btn-1" disabled={busy} onClick={() => login.mutate({ mode: 'verification', action: 'check' })}>{t('auth.verificationDone')}</button>
        {step === 'verify-email' && <button type="button" className="ds-btn" disabled={busy} onClick={() => login.mutate({ mode: 'verification', action: 'resend' })}>{t('auth.resendVerification')}</button>}
      </div>}

      {firebaseEnabled && <>
        <p className="ds-or">{t('auth.or')}</p>
        <SignUpTerms provider />
        <button className="ds-btn ds-btn-l" type="button" disabled={busy} onClick={() => login.mutate({ mode: 'google' })}>{t('auth.google')}</button>
        {githubLoginEnabled && <button className="ds-btn ds-btn-l" type="button" disabled={busy} onClick={() => login.mutate({ mode: 'github' })}>{t('auth.github')}</button>}
      </>}

      {!firebaseEnabled && <p className="ds-meta"><Rich>{t('auth.firebaseHint')}</Rich></p>}
      {onBack && <p><button type="button" className="ds-quiet" onClick={onBack}>{t('auth.back')}</button></p>}
    </EntryCard>
  );
}
