import { useEffect, useRef, useState, type FormEvent } from 'react';
import { ApiError } from '../api';
import {
  useUpdateMe,
  useCreateCliToken,
  useCliTokens,
  useRevokeCliToken,
  useWebSessions,
  useRevokeWebSession,
} from '../hooks';
import { useT, Rich } from '../i18n';
import { copiedCommand } from '../telemetry/events';
import { useUntold } from '../telemetry/untold';
import { LEGAL_LINKS } from '../billing';
import { OPERATOR, asksForAdvertising } from '../legal';
import type { User } from '../types';
import { safeAvatarUrl } from '../urls';
import { AppLink } from './AppLink';
import { AskRow } from './AskRow';
import { AvatarSquare } from './Avatar';
import { CopyCommand } from './CopyCommand';
import { Field, Note, SaveBar, Section, SectionList, Switch, useFocusRefused } from './Form';
import { GitHubAccount } from './GitHubAccount';
import { MCPApplications } from './MCPApplications';
import { PictureUpload } from './PictureUpload';
import { ShownOnce } from './ShownOnce';
import { ErrorText, useDateFormat } from './SpaceParts';
import { ButtonShape, RowsShape } from './Shapes';
import { Read } from './Skeleton';
import { PersonalStorageUsage } from './StorageUsage';
import { UploadTokens } from './UploadTokens';

export function AccountSettings({ user, terms = LEGAL_LINKS.terms }: { user: User; terms?: string }) {
  const t = useT();
  return (
    <>
      <SectionList sections={[
        ['profile', t('accountUI.profileTitle')],
        ['preferences', t('accountUI.preferencesTitle')],
        ['connections', t('accountUI.connectionsTitle')],
        ['upload-tokens', t('uploadTokens.title')],
        ['mcp', t('mcpApplications.title')],
        ['storage', t('storage.title')],
      ]} />
      <Section anchor="profile" title={t('accountUI.profileTitle')} lead={t('accountUI.profileHint')}><ProfileForm user={user} /></Section>
      <Section anchor="preferences" title={t('accountUI.preferencesTitle')} lead={t('accountUI.preferencesHint')}>
        <div className="ds-stack ds-wide">
          <div>
            <TokenActivityPreference user={user} />
            <ComputerNamePreference user={user} />
            {(user.marketing_consent || asksForAdvertising(terms)) && <MarketingPreference consent={user.marketing_consent} />}
          </div>
        </div>
      </Section>
      <Section anchor="connections" title={t('accountUI.connectionsTitle')} lead={t('accountUI.connectionsHint')}>
        <div className="ds-stack ds-stack-l ds-wide">
          <ul className="ds-rows">
            <li>
              <div><h3>GitHub</h3><p className="ds-meta">{t('accountUI.githubHint')}</p></div>
              <div className="ds-acts"><AppLink className="ds-btn ds-btn-s" href="/connect/github">{t('accountUI.manageGitHub')}</AppLink></div>
            </li>
            <GitHubAccount uid={user.id} />
          </ul>
          <WebSessionSection />
          <CliTokenSection />
        </div>
      </Section>
      <UploadTokens />
      <MCPApplications />
      <PersonalStorageUsage />
    </>
  );
}

/** The picture, the display name and the username: one form with one Save. */
function ProfileForm({ user }: { user: User }) {
  const t = useT();
  const [nickname, setNickname] = useState(user.nickname ?? '');
  const [username, setUsername] = useState(user.username);
  const [avatar, setAvatar] = useState(safeAvatarUrl(user.avatar));
  const [avatarBusy, setAvatarBusy] = useState(false);
  const save = useUpdateMe();
  const busy = save.isPending || avatarBusy;
  const usernameChanged = username.trim() !== user.username;
  const changed = usernameChanged || nickname.trim() !== (user.nickname ?? '') || avatar !== safeAvatarUrl(user.avatar);
  const taken = save.error !== null && ((save.error instanceof ApiError && save.error.status === 409) || save.error.message.includes('conflict'));
  const form = useFocusRefused(taken && usernameChanged);

  function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || !changed) return;
    const patch: { username?: string; nickname?: string; avatar?: string } = {};
    if (nickname.trim() !== (user.nickname ?? '')) patch.nickname = nickname.trim();
    if (usernameChanged) patch.username = username.trim();
    if (avatar !== safeAvatarUrl(user.avatar)) patch.avatar = avatar;
    save.mutate(patch, {
      onSuccess: (updated) => {
        setUsername(updated.username);
        setNickname(updated.nickname ?? '');
        setAvatar(safeAvatarUrl(updated.avatar));
      },
    });
  }

  return (
    <form ref={form} onSubmit={submit} className="ds-form" aria-label={t('settings.editProfile')}>
      <PictureUpload label={t('settings.uploadPhoto')} chosen={Boolean(avatar)} disabled={busy} onPick={setAvatar} onRemove={() => setAvatar('')} onBusy={setAvatarBusy}>
        <AvatarSquare size="l" user={{ ...user, nickname, avatar }} />
      </PictureUpload>
      <Field label={t('settings.nicknameLabel')} hint={t('settings.nicknameHint')}>{(control) => (
        <input {...control} className="ds-input" value={nickname} disabled={busy} onChange={(e) => setNickname(e.target.value)} placeholder={t('settings.nicknamePlaceholder')} />
      )}</Field>
      <Field label={t('settings.usernameLabel')} hint={t('settings.usernameHint')} error={taken && usernameChanged && t('settings.usernameTaken')}>{(control) => (
        <input {...control} className="ds-input" value={username} disabled={busy} onChange={(e) => { setUsername(e.target.value); save.reset(); }} placeholder="url-handle" spellCheck={false} autoCapitalize="none" />
      )}</Field>
      {usernameChanged && <Note level="warn" word={t('settings.addressWord')}><p><Rich>{t('settings.usernameWarn', { username: user.username })}</Rich></p></Note>}
      <SaveBar dirty={changed} saving={save.isPending} disabled={avatarBusy} />
      {!taken && <ErrorText error={save.error} />}
    </form>
  );
}

// Whether others see the token activity on this person's profile. It applies at once,
// like the language, and stays hidden on a server that has no such setting.
function TokenActivityPreference({ user }: { user: User }) {
  const t = useT();
  const update = useUpdateMe();
  if (typeof user.show_token_activity !== 'boolean') return null;
  const shown = update.isPending ? update.variables?.show_token_activity !== false : user.show_token_activity;
  return <Switch label={t('accountUI.tokenActivityLabel')} hint={t('accountUI.tokenActivityHint')} error={update.isError && t('accountUI.tokenActivityError')}
    checked={shown} busy={update.isPending} onChange={(checked) => update.mutate({ show_token_activity: checked })} />;
}

// Whether other readers are told the names of this person's computers on their sessions, worktrees and collectors:
// off by default, when they are told "name · computer 3f9a" instead. It applies at once to everything already
// uploaded, and stays hidden on a server that has no such setting.
export function ComputerNamePreference({ user }: { user: User }) {
  const t = useT();
  const update = useUpdateMe();
  if (typeof user.show_computer_name !== 'boolean') return null;
  const shown = update.isPending ? update.variables?.show_computer_name === true : user.show_computer_name;
  return <Switch label={t('accountUI.computerNameLabel')} hint={t('accountUI.computerNameHint')} error={update.isError && t('accountUI.computerNameError')}
    checked={shown} busy={update.isPending} onChange={(checked) => update.mutate({ show_computer_name: checked })} />;
}

// Whether CXTHub may send this person advertising by e-mail. It is asked when a trial starts (TrialSheet.tsx), and can be
// given and taken back here from the day the privacy policy says so (asksForAdvertising), with or without a trial.
export function MarketingPreference({ consent }: { consent: User['marketing_consent'] }) {
  const t = useT();
  const update = useUpdateMe();
  const { date } = useDateFormat();
  useUntold();
  const agreed = update.isPending ? update.variables?.marketing_consent === true : consent?.consented ?? false;
  const said = consent && t(consent.consented ? 'accountUI.marketingAgreed' : 'accountUI.marketingWithdrawn', { date: date(consent.at), operator: OPERATOR.name });
  return <Switch label={t('accountUI.marketingLabel')} hint={<><Rich>{t('accountUI.marketingHint', { operator: OPERATOR.name })}</Rich>{said && <br />}<span role="status">{said}</span></>} error={update.isError && t('accountUI.marketingError')}
    checked={agreed} busy={update.isPending} onChange={(checked) => update.mutate({ marketing_consent: checked })} />;
}

/** The browsers signed in to this account. Signing out the one in use signs out at once. */
function WebSessionSection() {
  const t = useT();
  const sessions = useWebSessions(true);
  const revoke = useRevokeWebSession();
  const { date } = useDateFormat();
  const list = sessions.data ?? [];
  return (
    <section className="ds-stack ds-stack-s ds-wide" aria-labelledby="account-sessions-title">
      <h3 id="account-sessions-title">{t('settings.webSessions')}</h3>
      <p className="ds-meta ds-read">{t('settings.webSessionsHint')}</p>
      <Read keep pending={sessions.isPending} shape={<RowsShape name="Chrome on macOS …1a2b" lines={[t('settings.loginExpiry', { login: 'Dec 22, 2026', expiry: 'Dec 22, 2026' })]} acts={<ButtonShape>{t('common.logout')}</ButtonShape>} />}>{list.length > 0 && <ul className="ds-rows">
        {list.map((session) => (
          <li key={session.suffix}>
            <div>
              <p className="ds-row"><span className="ds-name">{session.label} <code>…{session.suffix}</code></span>{session.current && <span className="ds-b ds-b-info">{t('settings.currentSession')}</span>}</p>
              <p className="ds-meta">{t('settings.loginExpiry', { login: date(session.created_at), expiry: date(session.expires_at) })}</p>
            </div>
            <div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" onClick={() => revoke.mutate(session.suffix)} disabled={revoke.isPending}>{t('common.logout')}<span className="ds-vh"> {session.label || `…${session.suffix}`}</span></button></div>
          </li>
        ))}
      </ul>}
      {sessions.isSuccess && list.length === 0 && <p className="ds-soft">{t('settings.noSessions')}</p>}</Read>
      <ErrorText error={sessions.error ?? revoke.error} />
    </section>
  );
}

/** Tokens that sign cxt in on a machine without a browser. A new one is shown only in the answer that made it. */
function CliTokenSection() {
  const t = useT();
  const create = useCreateCliToken();
  const revoke = useRevokeCliToken();
  const tokens = useCliTokens(true);
  const { date } = useDateFormat();
  const list = tokens.data ?? [];
  const made = create.data?.token;
  const issue = useRef<HTMLButtonElement>(null);
  const shown = useRef(false);
  useEffect(() => {
    if (!made && shown.current) issue.current?.focus();
    shown.current = Boolean(made);
  }, [made]);
  return (
    <section className="ds-stack ds-stack-s ds-wide" aria-labelledby="account-cli-title">
      <h3 id="account-cli-title">{t('settings.cliTokens')}</h3>
      <p className="ds-meta ds-read"><Rich>{t('settings.cliTokensHint')}</Rich></p>
      <Read keep pending={tokens.isPending} shape={<RowsShape name="cxt on a laptop …9f2c" lines={[t('settings.issuedExpiry', { issued: 'Dec 22, 2026', expiry: 'Dec 22, 2026' })]} acts={<ButtonShape>{t('settings.revokeToken')}</ButtonShape>} />}>{list.length > 0 && <ul className="ds-rows">
        {list.map((token) => (
          <AskRow key={token.suffix} action={t('settings.revokeToken')} name={token.label || `…${token.suffix}`} keep={t('settings.keepToken')} busy={revoke.isPending}
            question={t('settings.revokeTokenConfirm', { suffix: token.suffix, label: token.label || t('settings.unnamedToken') })} onDo={() => revoke.mutate(token.suffix)}>
            <div>
              <p className="ds-name">{token.label} <code>…{token.suffix}</code></p>
              <p className="ds-meta">{t('settings.issuedExpiry', { issued: date(token.created_at), expiry: date(token.expires_at) })}</p>
            </div>
          </AskRow>
        ))}
      </ul>}</Read>
      <ErrorText error={tokens.error ?? create.error ?? revoke.error} />
      {made ? <ShownOnce title={t('settings.newCliToken')} note={t('settings.tokenOnce')} onDone={() => create.reset()}>
        <CopyCommand text={`cxt login ${made}`} onCopy={copiedCommand('login')} />
      </ShownOnce> : <p><button ref={issue} type="button" className="ds-btn" onClick={() => create.mutate()} disabled={create.isPending} aria-busy={create.isPending || undefined}>{create.isPending ? t('settings.issuing') : t('settings.issueToken')}</button></p>}
    </section>
  );
}
