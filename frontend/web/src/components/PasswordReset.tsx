import type { FormEvent } from 'react';
import { AuthFailure } from '../auth';
import { usePasswordReset } from '../hooks';
import { useT } from '../i18n';
import { EntryCard } from './EntryCard';
import { Failure } from './Failure';
import { Field, Note } from './Form';

/** Asks for the e-mail with a link to choose a new password. The address is shared with the sign-in card. */
export function PasswordReset({ email, onEmail, onBack }: { email: string; onEmail: (email: string) => void; onBack: () => void }) {
  const t = useT();
  const reset = usePasswordReset();
  const said = reset.error instanceof AuthFailure && reset.error.known ? reset.error.message : undefined;

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!reset.isPending) reset.mutate(email.trim());
  }

  return (
    <EntryCard title={t('auth.resetTitle')}>
      <p className="ds-small">{t('auth.resetHint')}</p>
      {/* The same answer for every address: it never tells whether there is an account. */}
      {reset.isSuccess && <Note level="info" word={t('auth.sentWord')} role="status">
        <p>{t('auth.resetSent', { email: reset.variables })}</p>
        <p>{t('auth.resetOther')}</p>
      </Note>}
      <form onSubmit={submit} className="ds-form entry-form">
        <Field label={t('auth.emailAria')}>{(control) => (
          <input {...control} className="ds-input" type="email" placeholder="you@team.com" value={email} onChange={(e) => onEmail(e.target.value)} required autoFocus autoComplete="username" />
        )}</Field>
        {reset.error && (said ? <p className="ds-err" role="alert">{said}</p> : <Failure error={reset.error} />)}
        {/* Not disabled while it waits: focus stays on it, and a second press sends nothing. */}
        <button type="submit" className="ds-btn ds-btn-1 ds-btn-l" aria-busy={reset.isPending || undefined}>
          {t(reset.isPending ? 'auth.resetSending' : reset.isSuccess ? 'auth.resetAgain' : 'auth.resetSend')}
        </button>
      </form>
      <p><button type="button" className="ds-quiet" onClick={onBack}>{t('auth.resetBack')}</button></p>
    </EntryCard>
  );
}
