// A repository's settings: sections with the name at the left and the form at the right (SPEC.md section 52). Only an
// owner reaches them (Dashboard). Each form has its own Save; what acts at once stands outside a form and says so.
import { useId, useState, type FormEvent } from 'react';
import { addressInUse } from '../api';
import { useMembers, useRepos, useSecretsEnvelope, useSyncVisibility, useTransferRepository, useUpdateRepository } from '../hooks';
import { Rich, useT } from '../i18n';
import { MAX_RETENTION_DAYS, parseRetentionDays, retentionDaysText, retentionShortens } from '../retention';
import type { Membership, Repo, Repository, RepositoryPatch } from '../types';
import { sanitizeRemoteUrl } from '../urls';
import { DangerButtons, DangerRow } from './DangerZone';
import { DeleteRepository } from './DeleteSpace';
import { Failure } from './Failure';
import { Check, Field, Note, SaveBar, Section, SectionList, Select } from './Form';
import { RepositoryGitHub } from './GitHubConnections';
import { TransferNamespace } from './NamespaceAdministration';
import { NotificationHistory } from './NotificationHistory';
import { RepositoryStorageUsage } from './RepositoryStorage';
import { useAsk } from './Sheet';
import { useDateFormat } from './SpaceParts';

type Policy = 'members' | 'owner';
const asPolicy = (value?: string): Policy => (value === 'owner' ? 'owner' : 'members');
type PublicRole = 'viewer' | 'puller';
const asPublicRole = (value?: string): PublicRole => (value === 'puller' ? 'puller' : 'viewer');

interface SettingsProps { repository: Repository }

/** Who may open the repository: the visibility, GitHub's say in it, and what a person who is not a member may do. */
function VisibilityForm({ repository }: SettingsProps) {
  const t = useT();
  const id = useId();
  const { dateTime } = useDateFormat();
  const savedPublic = repository.visibility === 'public';
  const savedSync = repository.gh_visibility_sync ?? false;
  const [pub, setPub] = useState(savedPublic);
  const [sync, setSync] = useState(savedSync);
  const [role, setRole] = useState<PublicRole>(asPublicRole(repository.public_role));
  const save = useUpdateRepository();
  const syncNow = useSyncVisibility();
  const [ask, sheet] = useAsk();
  // With GitHub sync on, the server sets the visibility; the form shows what is saved.
  const shownPublic = sync ? savedPublic : pub;
  const visibilityChanged = !sync && pub !== savedPublic;
  // Teammates may have quoted what they were shown before a push: that opens with their sessions.
  const quotes = savedPublic ? '' : ` ${t('settings.publicQuotes')}`;
  const word = (visibility?: string) => (visibility === 'public' ? t('common.public') : t('common.private'));

  const patch: RepositoryPatch = {};
  if (sync !== savedSync) patch.gh_visibility_sync = sync;
  // While sync is on, or being turned on, the visibility is not sent: the server refuses it too.
  if (visibilityChanged) patch.visibility = pub ? 'public' : 'private';
  if (role !== asPublicRole(repository.public_role)) patch.public_role = role;
  const dirty = Object.keys(patch).length > 0;

  function submit(event: FormEvent) {
    event.preventDefault();
    if (!dirty || save.isPending) return;
    const send = () => save.mutate({ repositoryId: repository.id, patch });
    // What was public for a moment may have been read: this cannot be taken back. With GitHub's say it can happen later, unseen.
    if (patch.gh_visibility_sync) ask({ text: `${t('settings.ghSyncConfirm')}${quotes}`, action: t('settings.ghSyncDo'), keep: t('settings.ghSyncKeep'), run: send });
    else if (patch.visibility === 'public') ask({ text: `${t('settings.publicConfirm')} ${t('settings.publicWarn')}${quotes}`, action: t('settings.publicDo'), keep: t('settings.keepPrivate'), run: send });
    // A public repository is free with unlimited storage; a private one has its plan's limit again.
    else if (patch.visibility === 'private') ask({ text: t('settings.privateStorageConfirm'), action: t('settings.privateDo'), keep: t('settings.keepPublic'), run: send });
    else send();
  }

  return (
    <form className="ds-form" onSubmit={submit} aria-label={t('settings.visibility')}>
      <p className="ds-soft ds-read" id={`${id}-hint`}>{t('settings.visibilityHint')}</p>
      <fieldset className="ds-choices" role="radiogroup" aria-label={t('settings.visibility')} aria-describedby={`${id}-hint`}>
        {([false, true] as const).map((isPublic) => (
          <Check key={String(isPublic)} type="radio" name={`${id}-visibility`} title={sync ? t('settings.ghLockTitle') : undefined}
            label={isPublic ? t('common.public') : t('common.private')} hint={isPublic ? t('settings.publicHint') : t('settings.privateHint')}
            checked={shownPublic === isPublic} disabled={sync} onChange={() => setPub(isPublic)} />
        ))}
      </fieldset>
      {visibilityChanged && <Note level="warn" word={pub ? t('common.public') : t('common.private')}><p>{pub ? `${t('settings.publicWarn')}${quotes}` : t('settings.privateStorageWarn')}</p></Note>}
      <div className="ds-stack ds-stack-s ds-one-column">
        <Check label={t('settings.ghSync')} hint={<Rich>{t('settings.ghSyncHint')}</Rich>} checked={sync} onChange={(event) => setSync(event.target.checked)} />
        {sync && <p className="ds-meta">{t('settings.ghManages')}{repository.gh_synced_at && ` ${t('settings.lastSync', { when: dateTime(repository.gh_synced_at) })}`}</p>}
        {savedSync && sync && (
          <div className="ds-row">
            <button type="button" className="ds-btn ds-btn-s" onClick={() => syncNow.mutate(repository.id)} disabled={syncNow.isPending}>{syncNow.isPending ? t('settings.syncing') : t('settings.syncNow')}</button>
            {syncNow.data && <span className="ds-small" role="status">{t('settings.synced', { vis: word(syncNow.data.visibility) })}</span>}
          </div>
        )}
        {syncNow.error && <Failure error={syncNow.error} />}
      </div>
      {shownPublic && (
        <Field label={t('settings.nonMemberRole')} hint={<Rich>{t('settings.nonMemberHint')}</Rich>}>{(control) => (
          <Select {...control} value={role} onChange={(event) => setRole(asPublicRole(event.target.value))}>
            <option value="viewer">{t('settings.roleViewerWeb')}</option>
            <option value="puller">{t('settings.rolePullerWeb')}</option>
          </Select>
        )}</Field>
      )}
      <SaveBar dirty={dirty} saving={save.isPending} />
      {save.error && <Failure error={save.error} />}
      {sheet}
    </form>
  );
}

/** What each role may write, where notices go, and how long replaced reports are kept. */
function PermissionsForm({ repository }: SettingsProps) {
  const t = useT();
  const [secrets, setSecrets] = useState<Policy>(asPolicy(repository.secrets_policy));
  const [settings, setSettings] = useState<Policy>(asPolicy(repository.settings_policy));
  const [webhook, setWebhook] = useState(repository.webhook_url ?? '');
  const savedDays = repository.replaced_report_retention_days ?? 0;
  const [retention, setRetention] = useState(retentionDaysText(repository.replaced_report_retention_days));
  const days = parseRetentionDays(retention);
  const save = useUpdateRepository();
  const [ask, sheet] = useAsk();

  const patch: RepositoryPatch = {};
  if (secrets !== asPolicy(repository.secrets_policy)) patch.secrets_policy = secrets;
  if (settings !== asPolicy(repository.settings_policy)) patch.settings_policy = settings;
  if (webhook.trim() !== (repository.webhook_url ?? '')) patch.webhook_url = webhook.trim();
  if (days !== null && days !== savedDays) patch.replaced_report_retention_days = days;
  const dirty = Object.keys(patch).length > 0 || days === null;

  function submit(event: FormEvent) {
    event.preventDefault();
    if (!dirty || days === null || save.isPending) return;
    const send = () => save.mutate({ repositoryId: repository.id, patch });
    const next = patch.replaced_report_retention_days;
    if (next !== undefined && retentionShortens(savedDays, next)) ask({ text: t('settings.replacedRetentionConfirm', { days: next }), action: t('settings.replacedRetentionDo'), keep: t('settings.keepThem'), run: send });
    else send();
  }
  const policies = <>
    <option value="members">{t('settings.policyMaintainer')}</option>
    <option value="owner">{t('settings.policyOwner')}</option>
  </>;

  return (
    <form className="ds-form" onSubmit={submit} aria-label={t('settings.permissions')}>
      <p className="ds-soft ds-read">{t('settings.permissionsHint')}</p>
      <Field label={t('about.secretsSettings')}>{(control) => <Select {...control} value={secrets} onChange={(event) => setSecrets(asPolicy(event.target.value))}>{policies}</Select>}</Field>
      <Field label={t('settings.settingsPolicy')}>{(control) => <Select {...control} value={settings} onChange={(event) => setSettings(asPolicy(event.target.value))}>{policies}</Select>}</Field>
      <Field label={t('settings.webhook')} hint={<Rich>{t('settings.webhookHint')}</Rich>}>{(control) => (
        <input {...control} className="ds-input" value={webhook} onChange={(event) => setWebhook(event.target.value)} placeholder="https://hooks.example.com/…" spellCheck={false} />
      )}</Field>
      <Field label={t('settings.replacedRetention')} hint={t('settings.replacedRetentionHint')} error={days === null && t('settings.replacedRetentionInvalid', { max: MAX_RETENTION_DAYS })}>{(control) => (
        <input {...control} className="ds-input" value={retention} onChange={(event) => setRetention(event.target.value)} inputMode="numeric" placeholder={t('settings.replacedRetentionNone')} spellCheck={false} />
      )}</Field>
      <SaveBar dirty={dirty} saving={save.isPending} disabled={days === null} />
      {save.error && <Failure error={save.error} />}
      {sheet}
    </form>
  );
}

/** Whether each clone's team passphrase is set. The passphrase itself is never known to the server. */
function PassphraseRow({ repo, label, nameOf }: { repo: Repo; label: string | null; nameOf: (account: string) => string }) {
  const t = useT();
  const envelope = useSecretsEnvelope(repo.id).data;
  return (
    <li>
      <div>
        {label && <p className="ds-mono ds-any">{label}</p>}
        <p className={label ? 'ds-meta' : undefined}>
          {envelope ? <>{t('secrets.tpConfigured')}
            {envelope.fingerprint ? ` · ${t('about.fingerprint', { id: envelope.fingerprint })}` : ''}
            {envelope.updated_by ? ` · ${t('secrets.tpBy', { by: nameOf(envelope.updated_by) })}` : ''}</> : t('common.unset')}
        </p>
      </div>
    </li>
  );
}

/** Archiving makes the repository read-only; it asks first. Unarchiving gives writing back and does not. */
function ArchiveRow({ repository }: SettingsProps) {
  const t = useT();
  const save = useUpdateRepository();
  const [ask, sheet] = useAsk();
  const archived = repository.archived ?? false;
  const send = () => save.mutate({ repositoryId: repository.id, patch: { archived: !archived } });
  return (
    <li>
      <div>
        <p className="ds-name">{t('settings.archive')}</p>
        <p className="ds-meta ds-read"><Rich>{archived ? t('settings.archivedDesc') : t('settings.archiveDesc')}</Rich></p>
      </div>
      <div className="ds-acts">
        <button type="button" className="ds-btn" disabled={save.isPending} aria-busy={save.isPending || undefined}
          onClick={() => (archived ? send() : ask({ text: t('settings.archiveConfirm'), action: t('settings.doArchive'), keep: t('settings.keepActive'), run: send }))}>
          {archived ? t('settings.unarchive') : t('settings.doArchive')}
        </button>
      </div>
      {save.error && <div className="ds-full"><Failure error={save.error} /></div>}
      {sheet}
    </li>
  );
}

/** The last part of the repository's address. */
function SlugRow({ repository }: SettingsProps) {
  const t = useT();
  const [slug, setSlug] = useState(repository.slug);
  const save = useUpdateRepository();
  const next = slug.trim();
  const owner = repository.owner_username;
  const change = (takeOver: boolean) => save.mutate({ repositoryId: repository.id, patch: takeOver ? { slug: next, take_over_address: true } : { slug: next } });
  return (
    <DangerRow name={t('settings.slugChange')} text={<Rich>{t('settings.slugWarn', { owner, slug: repository.slug })}</Rich>} action={t('settings.change')} onClose={() => { setSlug(repository.slug); save.reset(); }}>
      {(close) => <>
        <Field label={t('settings.slugChange')}>{(control) => (
          <input {...control} className="ds-input" value={slug} onChange={(event) => { setSlug(event.target.value); save.reset(); }} spellCheck={false} autoComplete="off" />
        )}</Field>
        {addressInUse(save.error) ? (
          <Note level="warn" word={t('settings.addressWord')} role="alert" className="repository-address-in-use">
            <p><Rich>{t('settings.slugOldAddress', { owner, slug: next })}</Rich></p>
            <button type="button" className="ds-btn ds-btn-s" disabled={save.isPending} onClick={() => change(true)}>{t('settings.slugTakeOver')}</button>
          </Note>
        ) : save.error && <Failure error={save.error} message={save.error.message.includes('conflict') ? t('settings.slugTaken') : undefined} />}
        <DangerButtons action={t('settings.change')} busy={save.isPending} disabled={next === '' || next === repository.slug || save.isPending} onDo={() => change(false)} onClose={close} />
      </>}
    </DangerRow>
  );
}

/**
 * Changes the primary owner of an organization's repository (the owner nobody can remove or demote), confirmed by
 * typing its name. The organization stays the creator and the address stays; the server offers it
 * (can_transfer_ownership) only for an organization's repositories, since a personal one changes creator only by a
 * transfer request the destination accepts.
 */
function PrimaryOwnerRow({ repository, members }: SettingsProps & { members: Membership[] }) {
  const t = useT();
  const [target, setTarget] = useState('');
  const [typed, setTyped] = useState('');
  const transfer = useTransferRepository();
  const ready = target !== '' && typed === repository.name;
  return (
    <DangerRow name={t('settings.transferTitle')} text={<Rich>{t('settings.transferWarn', { owner: repository.owner_username, slug: repository.slug })}</Rich>} action={t('settings.transfer')}
      onClose={() => { if (!transfer.isPending) { setTarget(''); setTyped(''); transfer.reset(); } }}>
      {(close) => <>
        <Field label={t('settings.transferToAria')}>{(control) => (
          <Select {...control} value={target} onChange={(event) => setTarget(event.target.value)}>
            <option value="">{t('settings.transferToPlaceholder')}</option>
            {members.filter((member) => member.user_id !== repository.owner_id).map((member) => (
              <option key={member.user_id} value={member.user_id}>{member.user?.nickname || member.user?.name || member.user_id}</option>
            ))}
          </Select>
        )}</Field>
        <Field label={t('settings.transferConfirm', { name: repository.name })}>{(control) => (
          <input {...control} className="ds-input" value={typed} onChange={(event) => setTyped(event.target.value)} autoComplete="off" spellCheck={false} />
        )}</Field>
        {transfer.error && <Failure error={transfer.error} />}
        <DangerButtons action={transfer.isPending ? t('settings.transferring') : t('settings.transfer')} busy={transfer.isPending} disabled={!ready || transfer.isPending}
          onDo={() => transfer.mutate({ repositoryId: repository.id, toUserId: target })} onClose={close} />
      </>}
    </DangerRow>
  );
}

export function RepositorySettings({ repositoryMetadata: repository }: { repositoryMetadata: Repository }) {
  const t = useT();
  const members = useMembers(repository.id).data ?? [];
  const repos = useRepos(repository.id).data ?? [];
  const nameOf = (account: string) => {
    const member = members.find((entry) => entry.user_id === account);
    return member?.user?.nickname || member?.user?.name || t('anchored.aMember');
  };
  // Every form starts from what is saved, so another repository starts it again.
  return (
    <div className="repository-settings" key={repository.id}>
      <SectionList sections={[
        ['visibility', t('settings.visibility')],
        ['github', t('github.settingsTitle')],
        ['permissions', t('settings.permissions')],
        ['passphrase', t('secrets.tpLabel')],
        ['notifications', t('notifications.title')],
        ['storage', t('repositoryStorage.title')],
        ['danger', t('settings.dangerZone')],
      ]} />
      {repository.archived && <Note word={t('settings.archivedWord')}><p>{t('settings.archivedDesc')}</p></Note>}
      <Section anchor="visibility" title={t('settings.visibility')}><VisibilityForm repository={repository} /></Section>
      <Section anchor="github" title={t('github.settingsTitle')}><RepositoryGitHub repository={repository} repos={repos} /></Section>
      <Section anchor="permissions" title={t('settings.permissions')}><PermissionsForm repository={repository} /></Section>
      <Section anchor="passphrase" title={t('secrets.tpLabel')}>
        <div className="ds-stack ds-wide">
          <p className="ds-soft ds-read"><Rich>{t('secrets.tpHint')}</Rich></p>
          {repos.length === 0 ? <p>{t('secrets.tpNoRepo')}</p> : <ul className="ds-rows">{repos.map((repo) => (
            <PassphraseRow key={repo.id} repo={repo} nameOf={nameOf} label={repos.length > 1 ? sanitizeRemoteUrl(repo.git_remote_url) || sanitizeRemoteUrl(repo.remote_url) || repo.id : null} />
          ))}</ul>}
        </div>
      </Section>
      <Section anchor="notifications" title={t('notifications.title')}><NotificationHistory repository={repository.id} /></Section>
      <Section anchor="storage" title={t('repositoryStorage.title')}><RepositoryStorageUsage repositoryId={repository.id} isPublic={repository.visibility === 'public'} /></Section>
      <Section anchor="danger" title={t('settings.dangerZone')} lead={t('settings.dangerZoneHint')}>
        <ul className="ds-rows">
          <SlugRow repository={repository} />
          {repository.can_transfer_ownership && <PrimaryOwnerRow repository={repository} members={members} />}
          <TransferNamespace key={repository.owner_namespace_id} repository={repository} />
          <ArchiveRow repository={repository} />
          <DeleteRepository repository={repository} />
        </ul>
      </Section>
    </div>
  );
}
