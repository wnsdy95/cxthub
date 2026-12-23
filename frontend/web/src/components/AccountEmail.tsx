// Where the link of an account e-mail leads: /login/email?mode=…&oobCode=…. Firebase sends these e-mails and makes their
// codes, and its own page would carry them out at an address nobody knows. A password is typed here instead.
import { useState, type FormEvent } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { AccountLinkGone, AuthFailure, openAccountLink, setNewPassword } from '../auth';
import { useLogin, useMe } from '../hooks';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import { EntryCard } from './EntryCard';
import { Failure } from './Failure';
import { Field, SecretInput } from './Form';
import { PasswordReset } from './PasswordReset';
import { LoadingNote } from './SpaceParts';

/** `code` is what the link holds, and `forPassword` what it says it is for: the code itself no longer tells once it is used. */
export function AccountEmail({ code, forPassword, onSignIn }: { code: string; forPassword: boolean; onSignIn: () => void }) {
  const t = useT();
  const me = useMe().data;
  const [password, setPassword] = useState('');
  const [email, setEmail] = useState('');
  const [asking, setAsking] = useState(false);
  // Opened once, whatever is drawn again: a code works a single time.
  const link = useQuery({ queryKey: ['accountLink', code], queryFn: () => openAccountLink(code, t), enabled: code !== '', retry: false, staleTime: Infinity, gcTime: Infinity });
  const login = useLogin();
  const change = useMutation({
    mutationFn: async () => {
      await setNewPassword(code, password, t);
      // The password is changed, whatever becomes of the sign-in: the reader can do that one again.
      return login.mutateAsync({ mode: 'email', email: link.data?.email ?? '', password, changed: true }).catch(() => null);
    },
  });
  const said = change.error instanceof AuthFailure && change.error.known ? change.error.message : undefined;

  function submit(event: FormEvent) {
    event.preventDefault();
    if (!change.isPending) change.mutate();
  }
  function askForLink(address: string) {
    setEmail(address);
    setAsking(true);
  }

  const signIn = (first = true) => me
    ? <AppLink className={`ds-btn ds-btn-l${first ? ' ds-btn-1' : ''}`} href={`/${encodeURIComponent(me.username)}`}>{t('landing.goRepositories')}</AppLink>
    : <button type="button" className={`ds-btn ds-btn-l${first ? ' ds-btn-1' : ''}`} onClick={onSignIn}>{t('auth.tabLogin')}</button>;

  if (asking) return <PasswordReset email={email} onEmail={setEmail} onBack={onSignIn} />;
  if (change.isSuccess) return (
    <EntryCard title={t('accountEmail.changed')}>
      {change.data ? <>
        <div role="status" className="ds-stack ds-stack-s">
          <p>{t('accountEmail.signedIn')} {t(change.data.others_ended ? 'accountEmail.othersEnded' : 'accountEmail.othersLeft')}</p>
          <p className="ds-meta">{t('accountEmail.connected')}</p>
        </div>
        <div className="ds-stack ds-wide">
          {signIn()}
          <AppLink className="ds-btn ds-btn-l" href="/settings/account">{t('settings.account')}</AppLink>
        </div>
      </> : <><p role="status">{t('accountEmail.changedNext')}</p>{signIn()}</>}
    </EntryCard>
  );
  if (code === '' || link.error instanceof AccountLinkGone || change.error instanceof AccountLinkGone) return (
    <EntryCard title={t('accountEmail.gone')}>
      <p role="status">{t(code === '' ? 'accountEmail.incomplete' : forPassword ? 'accountEmail.goneForPassword' : 'accountEmail.goneForAddress')}</p>
      <div className="ds-stack ds-wide">
        {forPassword && <button type="button" className="ds-btn ds-btn-1 ds-btn-l" onClick={() => askForLink(link.data?.email ?? '')}>{t('accountEmail.newLink')}</button>}
        {signIn(!forPassword)}
      </div>
    </EntryCard>
  );
  if (!link.data) return (
    <EntryCard title={t('accountEmail.title')}>
      {link.error ? <Failure error={link.error} retry={() => void link.refetch()} /> : <LoadingNote />}
    </EntryCard>
  );
  if (link.data.does === 'password') return (
    <EntryCard title={t('accountEmail.choose')}>
      <form onSubmit={submit} className="ds-form entry-form">
        {/* A password manager keeps the new password under this address. */}
        <Field label={t('auth.emailAria')}>{(control) => <input {...control} className="ds-input" type="email" value={link.data.email} readOnly autoComplete="username" />}</Field>
        <Field label={t('accountEmail.password')} hint={t('accountEmail.passwordHint')}>{(control) => (
          <SecretInput {...control} name={t('auth.passwordName')} value={password} onChange={(event) => setPassword(event.target.value)} required autoFocus autoComplete="new-password" />
        )}</Field>
        {change.error && (said ? <p className="ds-err" role="alert">{said}</p> : <Failure error={change.error} />)}
        {/* Not disabled while it waits: focus stays on it, and a second press sends nothing. */}
        <button type="submit" className="ds-btn ds-btn-1 ds-btn-l" aria-busy={change.isPending || undefined}>{t(change.isPending ? 'accountEmail.saving' : 'accountEmail.save')}</button>
      </form>
    </EntryCard>
  );
  const restored = link.data.does === 'restore';
  return (
    <EntryCard title={t(restored ? 'accountEmail.restored' : 'accountEmail.confirmed')}>
      <p role="status">{t(restored ? 'accountEmail.restoredNext' : 'accountEmail.confirmedNext', { email: link.data.email })}</p>
      <div className="ds-stack ds-wide">
        {restored && <button type="button" className="ds-btn ds-btn-1 ds-btn-l" onClick={() => askForLink(link.data.email)}>{t('accountEmail.newPassword')}</button>}
        {signIn(!restored)}
      </div>
    </EntryCard>
  );
}
