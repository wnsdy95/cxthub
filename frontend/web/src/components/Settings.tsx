import { AppLink } from './AppLink';
import { MCPApplications } from './MCPApplications';
import { UploadTokens } from './UploadTokens';
import { GitHubAccount } from './GitHubAccount';
import { RepositoryGitHub } from './GitHubConnections';
import { TransferNamespace } from './NamespaceAdministration';
import { DeleteRepository } from './DeleteSpace';
import { NotificationHistory } from './NotificationHistory';
import { PersonalStorageUsage } from './StorageUsage';
import { RepositoryStorageUsage } from './RepositoryStorage';
import { useEffect, useId, useState, type ChangeEvent, type FormEvent } from 'react';
import type { User, Repository, RepositoryPatch } from '../types';
import { LocaleSwitcher } from './LocaleSwitcher';
import {
  useUpdateMe,
  useUpdateRepository,
  useCreateCliToken,
  useCliTokens,
  useRevokeCliToken,
  useWebSessions,
  useRevokeWebSession,
  useMembers,
  useTransferRepository,
  useSyncVisibility,
  useRepos,
  useSecretsEnvelope,
} from '../hooks';
import { useT, Rich } from '../i18n';
import { addressInUse } from '../api';
import { safeAvatarUrl, sanitizeRemoteUrl } from '../urls';
import { avatarColor } from './Avatar';
import { ErrorText, useDateFormat } from './SpaceParts';
import { CopyCommand } from './CopyCommand';
import { MAX_RETENTION_DAYS, parseRetentionDays, retentionDaysText, retentionShortens } from '../retention';
import { copiedCommand } from '../telemetry/events';

// resizeToDataURL reduces uploaded images to a 256px square JPEG data URL (center crop).
// Stores the record as is, keeping it small (server limit ~700KB).
export async function resizeToDataURL(file: File, t: ReturnType<typeof useT>, size = 256): Promise<string> {
  const url = URL.createObjectURL(file);
  try {
    const img = await new Promise<HTMLImageElement>((res, rej) => {
      const im = new Image();
      im.onload = () => res(im);
      im.onerror = () => rej(new Error(t('settings.imgReadFail')));
      im.src = url;
    });
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (!ctx) throw new Error(t('settings.canvasUnsupported'));
    const s = Math.min(img.width, img.height);
    ctx.drawImage(img, (img.width - s) / 2, (img.height - s) / 2, s, s, 0, 0, size, size);
    return canvas.toDataURL('image/jpeg', 0.85);
  } finally {
    URL.revokeObjectURL(url);
  }
}

export function AccountSettings({ user }: { user: User }) {
  const t = useT();
  const [nickname, setNickname] = useState(user.nickname ?? '');
  const [username, setUsername] = useState(user.username);
  const [avatar, setAvatar] = useState(safeAvatarUrl(user.avatar));
  const [avatarErr, setAvatarErr] = useState('');
  const [avatarBusy, setAvatarBusy] = useState(false);
  const save = useUpdateMe();

  async function onPickAvatar(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = ''; // Allows reselecting the same file
    if (!file) return;
    setAvatarErr('');
    setAvatarBusy(true);
    try {
      setAvatar(await resizeToDataURL(file, t));
    } catch (err) {
      setAvatarErr(err instanceof Error ? err.message : t('settings.imgProcessFail'));
    } finally {
      setAvatarBusy(false);
    }
  }

  const usernameChanged = username.trim() !== user.username;
  const changed = usernameChanged || nickname.trim() !== (user.nickname ?? '') || avatar !== safeAvatarUrl(user.avatar);

  function submit(e: FormEvent) {
    e.preventDefault();
    if (save.isPending || avatarBusy || !changed) return;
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
    <div className="account-settings">
      <form onSubmit={submit} className="account-profile-form" aria-label={t('settings.editProfile')}>
        <fieldset disabled={save.isPending || avatarBusy}>
          <section className="account-card" aria-labelledby="account-profile-title">
          <header className="account-card-heading">
            <h2 id="account-profile-title">{t('accountUI.profileTitle')}</h2>
            <p>{t('accountUI.profileHint')}</p>
          </header>
          <div className="avatar-field">
            <div className="avatar-preview" style={avatar ? undefined : { background: avatarColor(user.username) }}>
              {avatar ? (
                <img src={avatar} alt={t('settings.avatarPreview')} />
              ) : (
                <span className="avatar-preview-empty avatar-preview-initial">
                  {(nickname || username || '?').trim().charAt(0).toUpperCase()}
                </span>
              )}
            </div>
            <div className="account-avatar-identity">
              <strong>{user.nickname || user.name || user.username}</strong>
              <span>@{user.username}</span>
            </div>
            <div className="avatar-actions">
              <label className="file-btn">
                {t('settings.uploadPhoto')}
                <input type="file" accept="image/*" onChange={onPickAvatar} className="account-file-input" />
              </label>
              {avatar && (
                <button type="button" className="ghost mini" onClick={() => setAvatar('')}>
                  {t('common.remove')}
                </button>
              )}
              {avatarErr && <p className="err">{avatarErr}</p>}
            </div>
          </div>

          <div className="account-field-grid">
          <div className="account-field">
          <label htmlFor="account-nickname">
            {t('settings.nicknameLabel')}
          </label>
            <input
              id="account-nickname"
              aria-describedby="account-nickname-hint"
              value={nickname}
              onChange={(e) => setNickname(e.target.value)}
              placeholder={t('settings.nicknamePlaceholder')}
            />
          <p className="hint" id="account-nickname-hint">{t('settings.nicknameHint')}</p>
          </div>

          <div className="account-field">
          <label htmlFor="account-username">
            {t('settings.usernameLabel')}
          </label>
            <input
              id="account-username"
              aria-describedby="account-username-hint"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              placeholder="url-handle"
              spellCheck={false}
            />
          {usernameChanged ? (
            <p className="warn-red" id="account-username-hint">
              <Rich>{t('settings.usernameWarn', { username: user.username })}</Rich>
            </p>
          ) : (
            <p className="hint" id="account-username-hint">{t('settings.usernameHint')}</p>
          )}
          </div>
          </div>
          </section>

          <section className="account-card" aria-labelledby="account-preferences-title">
          <header className="account-card-heading">
            <h2 id="account-preferences-title">{t('accountUI.preferencesTitle')}</h2>
            <p>{t('accountUI.preferencesHint')}</p>
          </header>
          <div className="account-preference-row">
            <div><span className="account-field-label">{t('common.language')}</span><p className="hint">{t('accountUI.languageHint')}</p></div>
            <LocaleSwitcher className="in-form" />
          </div>
          <TokenActivityPreference user={user} />
          <ComputerNamePreference user={user} />
          </section>

          <div className="account-savebar">
            <span className={save.isSuccess && !changed ? 'ok-msg' : 'hint'} role="status">
              {save.isSuccess && !changed ? t('settings.saved') : changed ? t('settings.unsaved') : t('accountUI.saveHint')}
            </span>
            <button type="submit" disabled={!changed || save.isPending || avatarBusy}>
              {save.isPending ? t('common.saving') : t('common.save')}
            </button>
          </div>
        </fieldset>
        {save.error && (
          <p className="err" role="alert">
            {save.error.message.includes('conflict') ? t('settings.usernameTaken') : save.error.message}
          </p>
        )}
      </form>
      <section className="account-access" aria-labelledby="account-access-title">
      <header className="account-group-heading">
        <h2 id="account-access-title">{t('accountUI.connectionsTitle')}</h2>
        <p>{t('accountUI.connectionsHint')}</p>
      </header>
      <section className="account-card account-github" aria-labelledby="account-github-title">
        <div className="account-card-toolbar">
          <div><h3 id="account-github-title">GitHub</h3><p className="hint">{t('accountUI.githubHint')}</p></div>
          <AppLink className="account-secondary-button" href="/connect/github">{t('accountUI.manageGitHub')} <span aria-hidden="true">→</span></AppLink>
        </div>
        <GitHubAccount uid={user.id} />
      </section>
      <MCPApplications />
      <UploadTokens />
      <CliTokenSection />
      <WebSessionSection />
      </section>
      <PersonalStorageUsage />
    </div>
  );
}

// Whether others see the token activity on this person's profile. It applies at once,
// like the language, and stays hidden on a server that has no such setting.
function TokenActivityPreference({ user }: { user: User }) {
  const t = useT();
  const update = useUpdateMe();
  if (typeof user.show_token_activity !== 'boolean') return null;
  const shown = update.isPending ? update.variables?.show_token_activity !== false : user.show_token_activity;
  return (
    <div className="account-preference-row">
      <div>
        <label className="account-field-label" htmlFor="account-token-activity">{t('accountUI.tokenActivityLabel')}</label>
        <p className="hint" id="account-token-activity-hint">{t('accountUI.tokenActivityHint')}</p>
        {update.isError && <p className="err" role="alert">{t('accountUI.tokenActivityError')}</p>}
      </div>
      <input
        id="account-token-activity"
        type="checkbox"
        role="switch"
        className="account-switch"
        checked={shown}
        aria-describedby="account-token-activity-hint"
        onChange={(event) => {
          if (!update.isPending) update.mutate({ show_token_activity: event.target.checked });
        }}
      />
    </div>
  );
}

// Whether other readers are told the names of this person's computers on their sessions, worktrees and collectors:
// off by default, when they are told "name · computer 3f9a" instead. It applies at once to everything already
// uploaded, and stays hidden on a server that has no such setting.
export function ComputerNamePreference({ user }: { user: User }) {
  const t = useT();
  const update = useUpdateMe();
  if (typeof user.show_computer_name !== 'boolean') return null;
  const shown = update.isPending ? update.variables?.show_computer_name === true : user.show_computer_name;
  return (
    <div className="account-preference-row">
      <div>
        <label className="account-field-label" htmlFor="account-computer-name">{t('accountUI.computerNameLabel')}</label>
        <p className="hint" id="account-computer-name-hint">{t('accountUI.computerNameHint')}</p>
        {update.isError && <p className="err" role="alert">{t('accountUI.computerNameError')}</p>}
      </div>
      <input
        id="account-computer-name"
        type="checkbox"
        role="switch"
        className="account-switch"
        checked={shown}
        aria-describedby="account-computer-name-hint"
        onChange={(event) => {
          if (!update.isPending) update.mutate({ show_computer_name: event.target.checked });
        }}
      />
    </div>
  );
}

// ArchiveSection is the archive toggle (read-only). A repository cannot be deleted, so archiving is how one is retired.
function ArchiveSection({ repositoryMetadata }: { repositoryMetadata: Repository }) {
  const t = useT();
  const save = useUpdateRepository();
  const archived = repositoryMetadata.archived ?? false;
  return (
    <div className="danger-zone">
      <span className="warn-red-label">{t('settings.archive')}</span>
      <p className={archived ? 'warn-red' : 'hint'}>
        <Rich>{archived ? t('settings.archivedDesc') : t('settings.archiveDesc')}</Rich>
      </p>
      <button
        type="button"
        className={archived ? 'ghost mini' : 'danger-btn'}
        onClick={() => save.mutate({ repositoryId: repositoryMetadata.id, patch: { archived: !archived } })}
        disabled={save.isPending}
      >
        {save.isPending ? '…' : archived ? t('settings.unarchive') : t('settings.doArchive')}
      </button>
      {save.error && <p className="err">{save.error.message}</p>}
    </div>
  );
}

// SlugSection — Danger Zone: Manual URL slug change (Korean possible — Unicode slug support).
function SlugSection({ repositoryMetadata }: { repositoryMetadata: Repository }) {
  const t = useT();
  const [slug, setSlug] = useState(repositoryMetadata.slug);
  const slugId = useId();
  const save = useUpdateRepository();
  const changed = slug.trim() !== repositoryMetadata.slug;
  return (
    <div className="danger-zone">
      <label className="warn-red-label" htmlFor={slugId}>{t('settings.slugChange')}</label>
      <p className="warn-red">
        <Rich>{t('settings.slugWarn', { owner: repositoryMetadata.owner_username, slug: repositoryMetadata.slug })}</Rich>
      </p>
      <div className="settings-row">
        <input id={slugId} value={slug} onChange={(e) => { setSlug(e.target.value); save.reset(); }} spellCheck={false} />
        <button
          type="button"
          className="danger-btn"
          disabled={!changed || save.isPending}
          onClick={() => save.mutate({ repositoryId: repositoryMetadata.id, patch: { slug: slug.trim() } })}
        >
          {save.isPending ? '…' : t('settings.change')}
        </button>
      </div>
      {addressInUse(save.error) ? (
        <div className="warn-red repository-address-in-use" role="alert">
          <p><Rich>{t('settings.slugOldAddress', { owner: repositoryMetadata.owner_username, slug: slug.trim() })}</Rich></p>
          <button
            type="button"
            className="danger-btn"
            disabled={save.isPending}
            onClick={() => save.mutate({ repositoryId: repositoryMetadata.id, patch: { slug: slug.trim(), take_over_address: true } })}
          >
            {t('settings.slugTakeOver')}
          </button>
        </div>
      ) : save.error && (
        <p className="err">{save.error.message.includes('conflict') ? t('settings.slugTaken') : save.error.message}</p>
      )}
    </div>
  );
}

// TransferSection — changes the primary owner of an organization repository (the owner nobody can remove or
// demote), with name confirmation. The organization stays the creator and the address stays; the server offers it
// (can_transfer_ownership) only for organization repositories, since a personal repository changes creator only by a
// transfer request the destination accepts.
function TransferSection({
  repositoryMetadata,
  members,
  onDone,
}: {
  repositoryMetadata: Repository;
  members: import('../types').Membership[];
  onDone: () => void;
}) {
  const t = useT();
  const confirmId = useId();
  const [target, setTarget] = useState('');
  const [confirm, setConfirm] = useState('');
  const transfer = useTransferRepository();
  const candidates = members.filter((m) => m.user_id !== repositoryMetadata.owner_id);
  const ready = target !== '' && confirm === repositoryMetadata.name;

  return (
    <div className="danger-zone">
      <span className="warn-red-label">{t('settings.transferTitle')}</span>
      <p className="warn-red">
        <Rich>{t('settings.transferWarn', { owner: repositoryMetadata.owner_username, slug: repositoryMetadata.slug })}</Rich>
      </p>
      <div className="settings-row">
        <select value={target} onChange={(e) => setTarget(e.target.value)} aria-label={t('settings.transferToAria')}>
          <option value="">{t('settings.transferToPlaceholder')}</option>
          {candidates.map((m) => (
            <option key={m.user_id} value={m.user_id}>
              {m.user?.nickname || m.user?.name || m.user_id}
            </option>
          ))}
        </select>
      </div>
      {/* What to type is a label above the field, not a placeholder: a phone would cut it, and it would go once typing starts. */}
      <label className="danger-confirm-label" htmlFor={confirmId}>{t('settings.transferConfirm', { name: repositoryMetadata.name })}</label>
      <div className="settings-row">
        <input
          id={confirmId}
          value={confirm}
          onChange={(e) => setConfirm(e.target.value)}
          autoComplete="off"
          spellCheck={false}
        />
        <button
          type="button"
          className="danger-btn"
          disabled={!ready || transfer.isPending}
          onClick={() => transfer.mutate({ repositoryId: repositoryMetadata.id, toUserId: target }, { onSuccess: onDone })}
        >
          {transfer.isPending ? t('settings.transferring') : t('settings.transfer')}
        </button>
      </div>
      {transfer.error && <p className="err">{transfer.error.message}</p>}
    </div>
  );
}

// PolicyControl — Permission policy item: maintainer or higher (role-based) / Owner only.
// User unit segmentation is handled by the 5-tier role ladder (member tab).
function PolicyControl({
  label,
  policy,
  setPolicy,
}: {
  label: string;
  policy: Policy;
  setPolicy: (p: Policy) => void;
}) {
  const t = useT();
  const id = useId();
  return (
    <div className="policy-row">
      <label htmlFor={id}>{label}</label>
      <select id={id} value={policy} onChange={(e) => setPolicy(e.target.value as Policy)}>
        <option value="members">{t('settings.policyMaintainer')}</option>
        <option value="owner">{t('settings.policyOwner')}</option>
      </select>
    </div>
  );
}

// WebSessionSection — List of logged-in devices (web sessions) and logout. Discard current session = immediate logout.
function WebSessionSection() {
  const tr = useT();
  const sessions = useWebSessions(true).data ?? [];
  const revoke = useRevokeWebSession();
  const { date } = useDateFormat();
  return (
    <section className="account-card" aria-labelledby="account-sessions-title">
      <h3 id="account-sessions-title">{tr('settings.webSessions')}</h3>
      <p className="hint">{tr('settings.webSessionsHint')}</p>
      {(sessions ?? []).map((t) => (
        <div key={t.suffix} className="settings-slot">
          <div className="settings-slot-info">
            <code>…{t.suffix}</code>
            {t.label && <span className="dev-label">{t.label}</span>}
            {t.current && <span className="vis-chip cur">{tr('settings.currentSession')}</span>}
            <em>{tr('settings.loginExpiry', { login: date(t.created_at), expiry: date(t.expires_at) })}</em>
          </div>
          <button type="button" className="ghost mini" onClick={() => revoke.mutate(t.suffix)} disabled={revoke.isPending}>
            {tr('common.logout')}
          </button>
        </div>
      ))}
      {(sessions ?? []).length === 0 && <p className="account-empty-state">{tr('settings.noSessions')}</p>}
      <ErrorText error={revoke.error} />
    </section>
  );
}

// CliTokenSection — CLI login token issuance, listing, and revocation. Token value is shown only once in the issuance response.
function CliTokenSection() {
  const tr = useT();
  const create = useCreateCliToken();
  const revoke = useRevokeCliToken();
  const tokens = useCliTokens(true).data ?? [];
  const { date } = useDateFormat();
  const tok = create.data?.token;

  return (
    <section className="account-card" aria-labelledby="account-cli-title">
      <div className="account-card-toolbar">
      <div><h3 id="account-cli-title">{tr('settings.cliTokens')}</h3>
      <p className="hint">
        <Rich>{tr('settings.cliTokensHint')}</Rich>
      </p></div>
      {!tok && <button type="button" className="ghost" onClick={() => create.mutate()} disabled={create.isPending}>
        {create.isPending ? tr('settings.issuing') : tr('settings.issueToken')}
      </button>}
      </div>
      {(tokens ?? []).map((t) => (
        <div key={t.suffix} className="settings-slot">
          <div className="settings-slot-info">
            <code>…{t.suffix}</code>
            {t.label && <span className="dev-label">{t.label}</span>}
            <em>{tr('settings.issuedExpiry', { issued: date(t.created_at), expiry: date(t.expires_at) })}</em>
          </div>
          <button type="button" className="ghost mini" onClick={() => { if (confirm(tr('settings.revokeTokenConfirm', { suffix: t.suffix, label: t.label || tr('settings.unnamedToken') }))) revoke.mutate(t.suffix); }} disabled={revoke.isPending}>
            {tr('settings.revokeToken')}
          </button>
        </div>
      ))}
      {tok && (
        <CopyCommand text={`cxt login ${tok}`} onCopy={copiedCommand('login')} />
      )}
      {tok && <p className="warn-red">{tr('settings.tokenOnce')}</p>}
      <ErrorText error={create.error ?? revoke.error} />
    </section>
  );
}

type Policy = 'members' | 'owner';
const asPolicy = (v?: string): Policy => (v === 'owner' ? 'owner' : 'members');

// RepositorySettings is an inline repository settings form rendered in the 'Settings' tab body.
// (Not a modal — centered content area). Owner-only calls are gated by the caller (Dashboard).
// TeamPassphraseStatus — Displays team passphrase status only in the repository settings tab (read-only).
// Fingerprint (id) is stored in an envelope and can be read instantly without calculation — the passphrase text is not exposed.
function TeamPassphraseStatus({ repoId, label, nameOf }: { repoId: string; label: string | null; nameOf: (account: string) => string }) {
  const t = useT();
  const env = useSecretsEnvelope(repoId).data;
  return (
    <div className="tp-status">
      {label && <code>{label}</code>}
      {env ? (
        <span className="ok-msg">
          {t('secrets.tpConfigured')}
          {env.fingerprint ? ` · ${t('about.fingerprint', { id: env.fingerprint })}` : ''}
          {env.updated_by ? ` · ${t('secrets.tpBy', { by: nameOf(env.updated_by) })}` : ''}
        </span>
      ) : (
        <em className="hint">{t('common.unset')}</em>
      )}
    </div>
  );
}

export function RepositorySettings({ repositoryMetadata }: { repositoryMetadata: Repository }) {
  const t = useT();
  const [pub, setPub] = useState(repositoryMetadata.visibility === 'public');
  const [ghSync, setGhSync] = useState(repositoryMetadata.gh_visibility_sync ?? false);
  const [secretsPolicy, setSecretsPolicy] = useState<Policy>(asPolicy(repositoryMetadata.secrets_policy));
  const [settingsPolicy, setSettingsPolicy] = useState<Policy>(asPolicy(repositoryMetadata.settings_policy));
  const [webhook, setWebhook] = useState(repositoryMetadata.webhook_url ?? '');
  const webhookId = useId();
  const [publicRole, setPublicRole] = useState<'viewer' | 'puller'>(repositoryMetadata.public_role === 'puller' ? 'puller' : 'viewer');
  const [retention, setRetention] = useState(retentionDaysText(repositoryMetadata.replaced_report_retention_days));
  const retentionDays = parseRetentionDays(retention);
  const retentionLabel = useId();
  const save = useUpdateRepository();
  const syncNow = useSyncVisibility();
  const members = useMembers(repositoryMetadata.id).data ?? [];
  const repos = useRepos(repositoryMetadata.id).data ?? [];
  const { dateTime } = useDateFormat();
  const visibilityLabel = useId();
  const savedPublic = repositoryMetadata.visibility === 'public';
  // With GitHub sync on, the server sets the visibility; the form shows what is saved.
  const shownPublic = ghSync ? savedPublic : pub;
  const visibilityChanged = !ghSync && pub !== savedPublic;
  const visibilityWord = (visibility?: string) => (visibility === 'public' ? t('common.public') : t('common.private'));
  const nameOf = (account: string) => {
    const member = members.find((entry) => entry.user_id === account);
    return member?.user?.nickname || member?.user?.name || t('anchored.aMember');
  };

  // Reinitialize form state with the values of the new repository when switching repositories.
  useEffect(() => {
    setPub(repositoryMetadata.visibility === 'public');
    setGhSync(repositoryMetadata.gh_visibility_sync ?? false);
    setSecretsPolicy(asPolicy(repositoryMetadata.secrets_policy));
    setSettingsPolicy(asPolicy(repositoryMetadata.settings_policy));
    setWebhook(repositoryMetadata.webhook_url ?? '');
    setPublicRole(repositoryMetadata.public_role === 'puller' ? 'puller' : 'viewer');
    setRetention(retentionDaysText(repositoryMetadata.replaced_report_retention_days));
    save.reset();
    syncNow.reset();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [repositoryMetadata.id]);

  // All items in this form (publicity, member role, permission policy, webhook, GH sync) only change local state,
  // and must be applied by pressing the save button — toggling or entering alone does not reflect on the server.
  function buildPatch(): RepositoryPatch {
    const patch: RepositoryPatch = {};
    if (ghSync !== (repositoryMetadata.gh_visibility_sync ?? false)) patch.gh_visibility_sync = ghSync;
    // If synchronization is enabled (including while enabling), manual visibility is not sent — the server also rejects it.
    if (!ghSync && pub !== (repositoryMetadata.visibility === 'public')) patch.visibility = pub ? 'public' : 'private';
    if (secretsPolicy !== asPolicy(repositoryMetadata.secrets_policy)) patch.secrets_policy = secretsPolicy;
    if (settingsPolicy !== asPolicy(repositoryMetadata.settings_policy)) patch.settings_policy = settingsPolicy;
    if (webhook.trim() !== (repositoryMetadata.webhook_url ?? '')) patch.webhook_url = webhook.trim();
    if (publicRole !== (repositoryMetadata.public_role === 'puller' ? 'puller' : 'viewer')) patch.public_role = publicRole;
    if (retentionDays !== null && retentionDays !== (repositoryMetadata.replaced_report_retention_days ?? 0)) {
      patch.replaced_report_retention_days = retentionDays;
    }
    return patch;
  }
  const dirty = Object.keys(buildPatch()).length > 0; // Check if there are any unsaved changes.

  function submit(e: FormEvent) {
    e.preventDefault();
    const patch = buildPatch();
    if (Object.keys(patch).length === 0 || retentionDays === null) return;
    const days = patch.replaced_report_retention_days;
    if (days !== undefined && retentionShortens(repositoryMetadata.replaced_report_retention_days ?? 0, days)
      && !window.confirm(t('settings.replacedRetentionConfirm', { days }))) return;
    // A public repository is free with unlimited storage; a private one has its plan's limit again.
    if (patch.visibility === 'private' && !window.confirm(t('settings.privateStorageConfirm'))) return;
    save.mutate({ repositoryId: repositoryMetadata.id, patch });
  }

  return (
    <form onSubmit={submit} className="form repository-settings-form">
              <RepositoryStorageUsage repositoryId={repositoryMetadata.id} isPublic={savedPublic} />
              <div className="settings-upload visibility-settings">
                <span id={visibilityLabel} className={visibilityChanged ? 'warn-red-label' : 'label'}>{t('settings.visibility')}</span>
                <p className="hint">{t('settings.visibilityHint')}</p>
                <div className="visibility-options" role="radiogroup" aria-labelledby={visibilityLabel}>
                  {([false, true] as const).map((isPublic) => (
                    <label key={String(isPublic)} className={`visibility-option${shownPublic === isPublic ? ' on' : ''}${ghSync ? ' locked' : ''}`}
                      title={ghSync ? t('settings.ghLockTitle') : undefined}>
                      <input type="radio" name={`${visibilityLabel}-choice`} checked={shownPublic === isPublic} disabled={ghSync}
                        onChange={() => setPub(isPublic)} />
                      <span>
                        <strong>{isPublic ? t('common.public') : t('common.private')}</strong>
                        <small>{isPublic ? t('settings.publicHint') : t('settings.privateHint')}</small>
                      </span>
                    </label>
                  ))}
                </div>
                {visibilityChanged && pub && <p className="warn-red">{t('settings.publicWarn')}</p>}
                {visibilityChanged && !pub && <p className="warn-red">{t('settings.privateStorageWarn')}</p>}
                <label className="vis-sync">
                  <input type="checkbox" checked={ghSync} onChange={(e) => setGhSync(e.target.checked)} />
                  {t('settings.ghSync')}
                </label>
                {ghSync && (
                  <div className="sync-row">
                    <p className="hint">
                      {t('settings.ghManages')} <Rich>{t('settings.ghSyncHint')}</Rich>
                      {repositoryMetadata.gh_synced_at && ` ${t('settings.lastSync', { when: dateTime(repositoryMetadata.gh_synced_at) })}`}
                    </p>
                    {(repositoryMetadata.gh_visibility_sync ?? false) && (
                      <button
                        type="button"
                        className="ghost mini"
                        onClick={() => syncNow.mutate(repositoryMetadata.id)}
                        disabled={syncNow.isPending}
                      >
                        {syncNow.isPending ? t('settings.syncing') : t('settings.syncNow')}
                      </button>
                    )}
                    {syncNow.data && <p className="hint ok-msg">{t('settings.synced', { vis: visibilityWord(syncNow.data.visibility) })}</p>}
                    {syncNow.error && <p className="err">{syncNow.error.message}</p>}
                  </div>
                )}
              </div>

              <RepositoryGitHub repository={repositoryMetadata} repos={repos} />

              {shownPublic && (
                <div className="settings-upload">
                  <span className="label">{t('settings.nonMemberRole')}</span>
                  <p className="hint">
                    <Rich>{t('settings.nonMemberHint')}</Rich>
                  </p>
                  <select className="settings-select" aria-label={t('settings.nonMemberRole')} value={publicRole} onChange={(e) => setPublicRole(e.target.value as 'viewer' | 'puller')}>
                    <option value="viewer">{t('settings.roleViewerWeb')}</option>
                    <option value="puller">{t('settings.rolePullerWeb')}</option>
                  </select>
                </div>
              )}

              <div className="settings-upload permission-controls">
                <span className="label">{t('settings.permissions')}</span>
                <p className="hint">{t('settings.permissionsHint')}</p>
                <PolicyControl label={t('about.secretsSettings')} policy={secretsPolicy} setPolicy={setSecretsPolicy} />
                <PolicyControl label={t('settings.settingsPolicy')} policy={settingsPolicy} setPolicy={setSettingsPolicy} />
              </div>

              <div className="settings-upload">
                <span className="label">{t('secrets.tpLabel')}</span>
                <p className="hint">
                  <Rich>{t('secrets.tpHint')}</Rich>
                </p>
                {repos.length === 0 ? (
                  <em className="hint">{t('secrets.tpNoRepo')}</em>
                ) : (
                  repos.map((r) => <TeamPassphraseStatus key={r.id} repoId={r.id} nameOf={nameOf}
                    label={repos.length > 1 ? sanitizeRemoteUrl(r.git_remote_url) || sanitizeRemoteUrl(r.remote_url) || r.id : null} />)
                )}
              </div>

              <div className="settings-upload">
                <label className="label" htmlFor={webhookId}>{t('settings.webhook')}</label>
                <p className="hint">
                  <Rich>{t('settings.webhookHint')}</Rich>
                </p>
                <input
                  id={webhookId}
                  value={webhook}
                  onChange={(e) => setWebhook(e.target.value)}
                  placeholder="https://hooks.slack.com/services/…"
                  spellCheck={false}
                />
              </div>

              <div className="settings-upload">
                <label className="label" htmlFor={retentionLabel}>{t('settings.replacedRetention')}</label>
                <p className="hint">{t('settings.replacedRetentionHint')}</p>
                <input
                  id={retentionLabel}
                  className="retention-days"
                  value={retention}
                  onChange={(e) => setRetention(e.target.value)}
                  inputMode="numeric"
                  placeholder={t('settings.replacedRetentionNone')}
                  aria-invalid={retentionDays === null}
                  spellCheck={false}
                />
                {retentionDays === null && <p className="err">{t('settings.replacedRetentionInvalid', { max: MAX_RETENTION_DAYS })}</p>}
              </div>

              {/* The save button is placed immediately below the main form it applies to — the Danger Zone below
                  is clearly positioned to indicate that this save is independent of the button. */}
              <div className="modal-actions">
                {dirty && <span className="unsaved-note">{t('settings.unsaved')}</span>}
                {save.isSuccess && !dirty && <span className="ok-msg">{t('settings.saved')}</span>}
                <button type="submit" disabled={save.isPending || !dirty || retentionDays === null}>
                  {save.isPending ? t('common.saving') : t('common.save')}
                </button>
              </div>
              {save.error && <p className="err">{save.error.message}</p>}

              <NotificationHistory repository={repositoryMetadata.id} />
              <section className="settings-danger" aria-labelledby={`${visibilityLabel}-danger`}>
                <h3 id={`${visibilityLabel}-danger`} className="settings-danger-title">{t('settings.dangerZone')}</h3>
                <p className="hint">{t('settings.dangerZoneHint')}</p>
                <ArchiveSection repositoryMetadata={repositoryMetadata} />
                <SlugSection repositoryMetadata={repositoryMetadata} />
                <TransferNamespace key={repositoryMetadata.owner_namespace_id} repository={repositoryMetadata} />
                {repositoryMetadata.can_transfer_ownership && <TransferSection repositoryMetadata={repositoryMetadata} members={members} onDone={() => {}} />}
                <DeleteRepository repository={repositoryMetadata} />
              </section>
    </form>
  );
}
