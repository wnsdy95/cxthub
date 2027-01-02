import { leave } from '../leaving';
import { useEffect, useState, type FormEvent, type MouseEvent } from 'react';
import type { Invite, Membership, Repo, Repository } from '../types';
import { useUiStore } from '../store';
import {
  repositoryPath,
  anchoredPath,
  repositoryCreationPath,
  invitePath,
  parseRoute,
  findByRoute,
  findRepositoryByRoute,
  resolvedRepositoryTab,
  navigate,
  replacePath,
  type AnchoredSelection,
} from '../route';
import {
  useEarlyReads,
  useMe,
  useRepositories,
  useMembers,
  useRepos,
  useCreateInvite,
  useInvites,
  useRevokeInvite,
  useUpdateMemberRole,
  useRemoveMember,
} from '../hooks';
import { AppBar, type AppBarTab } from './AppBar';
import { HeaderActions } from './HeaderActions';
import { AppLink } from './AppLink';
import { useLocale, useT } from '../i18n';
import { Breadcrumb } from './Breadcrumb';
import { AnchoredView } from './AnchoredView';
import { RepositorySettings } from './RepositorySettings';
import { AvatarSquare } from './Avatar';
import { Failure } from './Failure';
import { Field, Section, Select } from './Form';
import { SetupSteps } from './SetupSteps';
import { useAsk } from './Sheet';
import { ButtonShape, RowsShape } from './Shapes';
import { Count, Line, LoadingNote, Read } from './Skeleton';
import { useDateFormat } from './SpaceParts';
import type { CopyOutcome } from '../copyText';
import { RepositoryStorageBanner } from './RepositoryStorage';
import { RoleCapabilities } from './RoleCapabilities';
import { onlyReader } from '../restNotice';
import { restShareOffer } from '../restShare';
import { myRole, atLeast, ROLES, type Role } from '../roles';
import { gitWebUrl, sanitizeRemoteUrl } from '../urls';
import { AccessDenied } from './AccessDenied';
import { EnterpriseAccessBanner } from './EnterpriseAccessBanner';
import { repositorySettingChoices, SettingChangeRequest } from './SettingChangeRequest';
import { RepositoryDetails } from './RepositoryDetails';
import { SessionSearch } from './SessionSearch';
import { Toast } from './Toast';
import { useSideMenu } from './SideMenu';
import { CopyButton, CopyCommand } from './CopyCommand';
import { copiedSetup, track } from '../telemetry/events';
import { primaryOwnerLabelKey } from '../accountText';

/** Each role as the invite and role menus name it: the role and what it adds. */
function useRoleLabels(): Record<Role, string> {
  const t = useT();
  return { viewer: t('roles.viewer'), puller: t('roles.puller'), member: t('roles.member'), maintainer: t('roles.maintainer'), owner: t('roles.owner') };
}

const INVITE_STATUSES = ['pending', 'accepted', 'revoked'] as const;

/** The list of repositories could not be read: said in a sentence, never in the server's words. */
function RepositoriesFailed({ error }: { error: Error }) {
  const t = useT();
  return <Failure message={t('dashboard.repositoriesFailed')} error={error} />;
}

/** While the list is not read. One list, so that an effect that reads it does not run in every render. */
const NONE: Repository[] = [];

export function Dashboard() {
  const t = useT();
  const locale = useLocale();
  const user = useMe().data;
  const selectedId = useUiStore((s) => s.selectedRepositoryId);
  const selectRepository = useUiStore((s) => s.selectRepository);

  const repositoriesQ = useRepositories();
  const repositories = repositoriesQ.data ?? NONE;
  // Guard against null with [] (backend can return null for empty lists — destructuring defaults only cover undefined).
  const [path, setPath] = useState(() => ({ pathname: location.pathname, search: location.search }));
  const route = parseRoute(path.pathname, path.search);
  // The address says which repository it is, from the first drawing on.
  const selected = findByRoute(route, repositories) ?? repositories.find((w) => w.id === selectedId) ?? null;
  const membersQ = useMembers(selected?.id ?? null);
  const members = membersQ.data ?? [];
  const reposQ = useRepos(selected?.id ?? null);
  const repos = reposQ.data ?? [];

  // A repository has one stable content identity; routes never select an arbitrary child.
  const [accessNotice, setAccessNotice] = useState<string | null>(null);

  // URL (/<username>/<slug>) → synchronize selection. The URL is the source of truth on entry, refresh, and back navigation.
  // slug → id interpretation requires a list, so the path is kept in state and reinterpreted with the list.
  // (navigate/replacePath synthesizes popstate events, so a single listener is sufficient).
  useEffect(() => {
    const onChange = () => setPath({ pathname: location.pathname, search: location.search });
    window.addEventListener('popstate', onChange);
    return () => window.removeEventListener('popstate', onChange);
  }, []);
  useEffect(() => {
    const found = findByRoute(parseRoute(path.pathname, path.search), repositories);
    if (found) selectRepository(found.id);
  }, [path, repositories, selectRepository]);

  // After list load: if URL doesn't point to my repository, correct to the first item (without history).
  // Invite paths (/invite/…) are handled by App on accept→redirect, so don't interfere here.
  useEffect(() => {
    if (!repositoriesQ.isSuccess || repositories.length === 0) return;
    const route = parseRoute(path.pathname, path.search);
    if (route?.kind === 'invite') return;
    if (!findByRoute(route, repositories)) {
      selectRepository(repositories[0].id);
      replacePath(repositoryPath(repositories[0]));
    }
  }, [repositoriesQ.isSuccess, repositories, path, selectRepository]);

  const routedRepo = findRepositoryByRoute(route, repos);
  const activeRepo = routedRepo;

  // Repository click = navigate to that path (history is pushed for back action).
  function goRepository(w: Repository) {
    leave(() => {
      setAccessNotice(null);
      selectRepository(w.id);
      navigate(repositoryPath(w));
    });
  }

  // My role — UI gating (security boundary is server requireRepoRole).
  const role = myRole(selected, user?.id, members);

  // Tabs are query parameters, independent of repository names.
  const routedTab = resolvedRepositoryTab(route);
  // The sessions tab is the first one and what an address without a tab shows.
  const tab: 'connections' | 'members' | 'sessions' | 'settings' = routedTab ?? 'sessions';
  const anchoredSelection = route?.kind === 'repository' || route?.kind === 'repositoryId' ? route.anchored : undefined;
  const err = repositoriesQ.error;
  // While the list is read, the names in the address are what is known.
  const address = selected ?? (repositoriesQ.isLoading && route?.kind === 'repository' ? { id: '', owner_username: route.username, slug: route.slug } : null);
  // What `cxt setup` connects a clone of the code repository with.
  const setupAddress = address ? `${location.origin}/${address.owner_username}/${address.slug}` : '';
  useEarlyReads(tab === 'sessions' ? findByRoute(route, repositories)?.context_repo_id : undefined);
  // There is something to find as soon as something is uploaded. Until that is known the search is in the bar: on a
  // small screen it has a row of its own, and a row that came later would move the page.
  const searchable = Boolean(address && (activeRepo || reposQ.isPending));
  const shell = searchable && tab === 'sessions';
  const menu = useSideMenu();
  const href = (selection?: AnchoredSelection) => anchoredPath(address!, selection);
  const known: AppBarTab[] = selected ? [
    { href: anchoredPath(selected), label: t('dashboard.sessions'), current: tab === 'sessions' },
    { href: repositoryPath(selected, 'connections'), label: t('dashboard.connected'), count: reposQ.isSuccess ? repos.length : reposQ.isPending ? null : undefined, current: tab === 'connections' },
    { href: repositoryPath(selected, 'members'), label: t('dashboard.members'), count: membersQ.isSuccess ? members.length : membersQ.isPending ? null : undefined, current: tab === 'members' },
    // The settings are an owner's: anyone else is told so where they are.
    ...(selected.visibility === 'public' || atLeast(role, 'owner') ? [{
      href: repositoryPath(selected, 'settings'), label: t('dashboard.settings'), current: tab === 'settings',
      onOpen: (event: MouseEvent) => {
        if (atLeast(role, 'owner')) return;
        event.preventDefault();
        setAccessNotice(t('dashboard.repositoryAccessDenied'));
      },
    }] : []),
  ] : address ? [{ href: anchoredPath(address), label: t('dashboard.sessions'), current: tab === 'sessions' }] : [];
  const tabs = known.map((entry) => ({ ...entry, onOpen: (event: MouseEvent<HTMLAnchorElement>) => { setAccessNotice(null); entry.onOpen?.(event); } }));

  const strip = <>
    {err && <RepositoriesFailed error={err} />}
    <EnterpriseAccessBanner />
    {selected && atLeast(role, 'owner') && <RepositoryStorageBanner key={selected.id} repositoryId={selected.id} />}
  </>;

  return (
    <div className={`app ds${shell ? ' app-shell' : ''}`} lang={locale}>
      <AppBar home={user ? `/${encodeURIComponent(user.username)}` : '/'} menu={shell ? menu : undefined} tabs={address ? tabs : undefined} tabsLabel={t('dashboard.tabsAria')}
        crumb={selected && <Breadcrumb key={selected.id} owner={selected.owner_username} name={selected.name} isPrivate={selected.visibility !== 'public'}
          repositories={repositories} currentId={selected.id} onSelect={goRepository} /> || address && <Breadcrumb owner={address.owner_username} name={address.slug} />}
        search={searchable && <SessionSearch selection={anchoredSelection} href={href} />}>
        {user && <HeaderActions user={user} />}
      </AppBar>
      {accessNotice && <Toast message={accessNotice} onClose={() => setAccessNotice(null)} />}
      {shell && address ? (
        <AnchoredView key={`${address.owner_username}/${address.slug}`} repo={activeRepo} title={selected?.name ?? address.slug} member={!selected || atLeast(role, 'member')} manage={atLeast(role, 'maintainer')} archived={Boolean(selected?.archived)}
          onlyReader={selected !== null && onlyReader(selected, user, membersQ.data)} offer={membersQ.isPending ? undefined : restShareOffer(selected, Boolean(user), role)}
          selection={anchoredSelection} href={href} setupAddress={setupAddress} strip={strip} details={selected && activeRepo && <RepositoryDetails repo={activeRepo} repositoryMetadata={selected} role={role} />} />
      ) : <main className="ds-wrap ds-page-main">
        <div className="ds-stack ds-wide app-notices">
          {err && <RepositoriesFailed error={err} />}
          <EnterpriseAccessBanner />
          {selected && user && atLeast(role, 'owner') && <RepositoryStorageBanner key={selected.id} repositoryId={selected.id} />}
        </div>
        {selected ? (
          tab === 'members' ? membersQ.error && !membersQ.data ? <Failure error={membersQ.error} retry={() => void membersQ.refetch()} /> : <MembersTab repository={selected} members={membersQ.data ?? (membersQ.isPending ? undefined : [])} role={role} />
            : tab === 'connections' ? reposQ.error && !reposQ.data ? <RepositoriesFailed error={reposQ.error} /> : <CodeRepositoriesTab repository={selected} repos={reposQ.isPending ? undefined : repos} setupAddress={setupAddress} />
              : tab === 'settings' ? <>
                <h1 className="ds-page-title">{t('dashboard.repositorySettings')}</h1>
                {user && atLeast(role, 'owner') ? <RepositorySettings repositoryMetadata={selected} /> : <div className="ds-stack ds-stack-l ds-wide">
                  <AccessDenied message={user && role ? `${t('dashboard.repositoryAccessDenied')} ${t('dashboard.askOwner', { role: t(`roles.${role}_name`) })}` : t('dashboard.repositoryAccessDenied')} />
                  {user && role && <SettingChangeRequest kind="repository" targetId={selected.id} choices={repositorySettingChoices(t)} />}
                </div>}
              </> : reposQ.error ? <RepositoriesFailed error={reposQ.error} /> : <>
                <h1 className="ds-vh">{t('dashboard.sessions')}</h1>
                <div className="ds-empty">
                  <p><b>{t('dashboard.sessionsEmptyLead')}</b></p>
                  <SetupSteps address={setupAddress} place="sessions_empty" />
                  <p className="ds-soft ds-read">{t('dashboard.sessionsEmptyTail')}</p>
                </div>
              </>
        ) : repositoriesQ.isLoading ? <LoadingNote /> : (
          <div className="ds-empty">
            <h1 className="ds-h2">{t('dashboard.pickRepository')}</h1>
            <AppLink className="ds-btn ds-btn-1" href={repositoryCreationPath()}>{t('createMenu.repository')}</AppLink>
          </div>
        )}
      </main>}
    </div>
  );
}

/** The clones of the code repository connected with cxt setup, or how to connect the first one. */
function CodeRepositoriesTab({ repository, repos, setupAddress }: { repository: Repository; /** Not given while they are read. */ repos?: Repo[]; setupAddress: string }) {
  const t = useT();
  return (
    <div className="ds-stack ds-wide">
      <h1>{t('dashboard.connectedRepos')} <Count of={repos?.length} /></h1>
      {/* A repository has one clone at least once it is connected, and seldom more: one row. */}
      {!repos ? <Read pending shape={<>
        <p className="ds-soft ds-read">{t('dashboard.connectedHint')}</p>
        <ul className="ds-rows"><li>
          <div><p className="ds-name ds-mono"><Line>github.com/acme-labs/checkout-service</Line></p><p className="ds-meta">{t('dashboard.setupAddress')}: <span className="ds-mono ds-any remote">{setupAddress}</span></p></div>
          <div className="ds-acts"><ButtonShape>{t('common.copy')}</ButtonShape><ButtonShape>{t('dashboard.openCodeRepo')}</ButtonShape><ButtonShape>{t('dashboard.viewRepoSessions')}</ButtonShape></div>
        </li></ul>
      </>} /> : repos.length > 0 ? <>
        <p className="ds-soft ds-read">{t('dashboard.connectedHint')}</p>
        <ul className="ds-rows">
          {repos.map((repo) => {
            const code = gitWebUrl(repo.git_remote_url);
            const address = sanitizeRemoteUrl(repo.remote_url) || setupAddress;
            return (
              <li key={repo.id}>
                <div>
                  {code && <p className="ds-name ds-mono">{code.replace(/^https?:\/\//, '')}</p>}
                  <p className={code ? 'ds-meta' : undefined}>{t('dashboard.setupAddress')}: <span className="ds-mono ds-any remote">{address}</span></p>
                </div>
                <div className="ds-acts">
                  <CopyButton text={address} label={t('dashboard.setupAddress')} target={(button) => button.closest('li')?.querySelector('.remote') ?? null} onCopy={copiedSetup('setup_address')} />
                  {code && <a className="ds-btn ds-btn-s" href={code} target="_blank" rel="noreferrer">{t('dashboard.openCodeRepo')}</a>}
                  <AppLink className="ds-btn ds-btn-s" href={anchoredPath(repository)}>{t('dashboard.viewRepoSessions')}</AppLink>
                </div>
              </li>
            );
          })}
        </ul>
      </> : (
        <div className="ds-empty">
          <p><b>{t('dashboard.sessionsEmptyLead')}</b></p>
          <SetupSteps address={setupAddress} place="connections_empty" />
          <p className="ds-soft ds-read">{t('dashboard.connEmptyTail')}</p>
        </div>
      )}
    </div>
  );
}

/** The people of a repository with their roles, then the links that invite more, then what each role may do. */
function MembersTab({ repository, members, role }: { repository: Repository; /** Not given while they are read. */ members?: Membership[]; role: Role | null }) {
  const t = useT();
  const user = useMe().data;
  const roleLabel = useRoleLabels();
  const setRole = useUpdateMemberRole();
  const removeMember = useRemoveMember();
  const isOwner = role === 'owner';
  const error = setRole.error ?? removeMember.error;
  const [ask, sheet] = useAsk();
  return <>
    <div className="ds-stack ds-wide">
      <h1>{t('dashboard.members')} <Count of={members?.length} /></h1>
      <Read keep pending={!members} shape={<RowsShape avatar name="Alex Park" lines={['alex@example.com']} acts={isOwner ? <><Select small className="role-select"><option>{roleLabel.member}</option></Select><ButtonShape>{t('common.remove')}</ButtonShape></> : <span className="ds-meta"><Line>{roleLabel.member}</Line></span>} />}>
      <ul className="ds-rows members">
        {members?.map((member) => {
          const isPrimary = member.user_id === repository.owner_id; // The primary owner's role is fixed, and nobody removes them.
          const isSelf = member.user_id === user?.id;
          const name = member.user?.nickname || member.user?.name || member.user_id;
          return (
            <li key={member.user_id}>
              <div className="ds-row">
                <AvatarSquare size="m" user={member.user ?? { username: name, name, email: '' }} />
                <div className="ds-row-text"><p className="ds-name">{name}</p>{member.user?.email && <p className="ds-meta ds-any">{member.user.email}</p>}</div>
              </div>
              <div className="ds-acts">
                {isOwner && !isPrimary ? (
                  <Select small className="role-select" value={member.role} disabled={setRole.isPending} aria-label={`${t('dashboard.roleChangeAria')}, ${name}`}
                    onChange={(event) => setRole.mutate({ repositoryId: repository.id, userId: member.user_id, role: event.target.value as 'owner' | 'member' })}>
                    {ROLES.map((entry) => <option key={entry} value={entry}>{roleLabel[entry]}</option>)}
                  </Select>
                ) : <span className="ds-meta">{isPrimary ? t(primaryOwnerLabelKey(repository, member)) : roleLabel[member.role as Role] ?? member.role}</span>}
                {!isPrimary && (isOwner || isSelf) && (
                  <button type="button" className="ds-btn ds-btn-s" disabled={removeMember.isPending} onClick={() => ask({
                    text: isSelf ? t('dashboard.leaveConfirm', { repository: repository.name }) : t('dashboard.removeConfirm', { name, repository: repository.name }),
                    action: isSelf ? t('dashboard.leave') : t('common.remove'), keep: t(isSelf ? 'dashboard.leaveKeep' : 'dashboard.removeKeep'),
                    run: () => removeMember.mutate({ repositoryId: repository.id, userId: member.user_id }) })}>
                    {isSelf ? t('dashboard.leave') : t('common.remove')}{!isSelf && <span className="ds-vh">, {name}</span>}
                  </button>
                )}
              </div>
            </li>
          );
        })}
      </ul></Read>
      {error && <Failure error={error} />}
      {sheet}
    </div>
    <div className="ds-after">
      {atLeast(role, 'maintainer') && <InvitePanel key={repository.id} repositoryId={repository.id} />}
      <RoleCapabilities />
    </div>
  </>;
}

/** Links that invite people: a new one with its role, expiry and address, then every one made. Only the waiting ones are listed until asked. */
function InvitePanel({ repositoryId }: { repositoryId: string }) {
  const t = useT();
  const { date, dateTime } = useDateFormat();
  const createInv = useCreateInvite();
  const revoke = useRevokeInvite();
  const invitesQ = useInvites(repositoryId, true);
  const invites = invitesQ.data ?? [];
  const [role, setRole] = useState('member');
  const [email, setEmail] = useState('');
  const [expDays, setExpDays] = useState(1); // 0 = never
  const [made, setMade] = useState<Invite | null>(null);
  const [showAll, setShowAll] = useState(false);
  const [ask, sheet] = useAsk();
  const roleLabel = useRoleLabels();
  const list = invites.filter((invite) => showAll || invite.status === 'pending');
  const address = (invite: Invite) => location.origin + invitePath(invite.token);
  const copied = (outcome: CopyOutcome) => { if (outcome === 'copied') track('command_copied', { command: 'invitation_link', result: 'copied' }); };

  function make(event: FormEvent) {
    event.preventDefault();
    if (createInv.isPending) return;
    createInv.mutate({ repositoryId, role, email: email.trim(), expiresInDays: expDays }, { onSuccess: (invite) => { setMade(invite); setEmail(''); } });
  }

  return (
    <Section title={<>{t('dashboard.invites')} {(invitesQ.data || !invitesQ.error) && <Count of={invitesQ.isPending ? undefined : list.length} />}</>} lead={t('dashboard.inviteHint')}>
      <div className="ds-stack ds-wide">
        <form className="ds-form" onSubmit={make} aria-label={t('dashboard.createInvite')}>
          <div className="ds-row ds-row-fields">
            <Field narrow label={t('dashboard.inviteRoleAria')}>{(control) => <Select {...control} value={role} onChange={(event) => setRole(event.target.value)}>
              {ROLES.map((entry) => <option key={entry} value={entry}>{roleLabel[entry]}</option>)}
            </Select>}</Field>
            <Field narrow label={t('dashboard.inviteExpiryAria')}>{(control) => <Select {...control} value={expDays} onChange={(event) => setExpDays(Number(event.target.value))}>
              {[1, 7, 30].map((count) => <option key={count} value={count}>{t('dashboard.expInDays', { count })}</option>)}
              <option value={0}>{t('dashboard.expNever')}</option>
            </Select>}</Field>
          </div>
          <Field label={t('common.optional', { label: t('dashboard.inviteEmailAria') })} hint={t('dashboard.inviteEmailHint')}>{(control) => (
            <input {...control} className="ds-input" type="email" autoComplete="off" value={email} onChange={(event) => setEmail(event.target.value)} />
          )}</Field>
          <button type="submit" className="ds-btn ds-btn-1" disabled={createInv.isPending} aria-busy={createInv.isPending || undefined}>{createInv.isPending ? t('common.creating') : t('dashboard.createInvite')}</button>
        </form>
        {made && <CopyCommand text={address(made)} onCopy={copied} />}
        {createInv.error && <Failure error={createInv.error} />}
        {revoke.error && <Failure error={revoke.error} />}
        <div className="ds-row ds-row-end">
          <h3>{showAll ? t('dashboard.allHistory') : t('dashboard.onlyPending')}</h3>
          <button type="button" className="ds-btn ds-btn-s" onClick={() => setShowAll(!showAll)}>{showAll ? t('dashboard.onlyPending') : t('dashboard.allHistory')}</button>
        </div>
        <Read keep pending={invitesQ.isPending} shape={<RowsShape name={t('dashboard.anyoneWithLink')} lines={[`${roleLabel.member} · Dec 22, 2026 · ${t('dashboard.expiresOn', { date: 'Dec 25, 2026, 9:12 AM' })}`]} acts={<><span className="ds-b">{t('dashboard.inviteStatus_pending')}</span><ButtonShape>{t('dashboard.revoke')}</ButtonShape></>} />}>{invitesQ.error && !invitesQ.data ? <Failure error={invitesQ.error} retry={() => void invitesQ.refetch()} /> : list.length > 0 ? (
          <ul className="ds-rows invites">
            {list.map((invite) => {
              const expired = Boolean(invite.expires_at) && new Date(invite.expires_at!) < new Date();
              const who = invite.email || t('dashboard.anyoneWithLink');
              const about = [roleLabel[invite.role as Role] ?? invite.role, date(invite.created_at), expired ? '' : invite.expires_at ? t('dashboard.expiresOn', { date: dateTime(invite.expires_at) }) : ''].filter(Boolean).join(' · ');
              const status = INVITE_STATUSES.find((entry) => entry === invite.status);
              const level = expired && status === 'pending' ? 'warn' : status === 'pending' ? 'info' : status === 'accepted' ? 'ok' : '';
              return (
                <li key={invite.token}>
                  <div>
                    <p className="ds-name">{who}</p>
                    <p className="ds-meta">{about}</p>
                  </div>
                  <div className="ds-acts">
                    <span className={`ds-b${level ? ` ds-b-${level}` : ''}`}>{expired && status === 'pending' ? t('dashboard.expired') : status ? t(`dashboard.inviteStatus_${status}`) : invite.status}</span>
                    {invite.status === 'pending' && <>
                      {!expired && <CopyButton text={address(invite)} label={`${t('dashboard.copyLink')}, ${who}`} target={() => null} onCopy={copied} />}
                      <button type="button" className="ds-btn ds-btn-s" disabled={revoke.isPending} onClick={() => ask({ text: invite.email ? t('dashboard.revokeConfirm', { email: invite.email }) : t('dashboard.revokeConfirmAnyone'), about: expired ? `${about} \u00b7 ${t('dashboard.expired')}` : about, action: t('dashboard.revoke'), keep: t('dashboard.revokeKeep'), run: () => revoke.mutate({ repositoryId, token: invite.token }) })}>{t('dashboard.revoke')}<span className="ds-vh">, {who}</span></button>
                    </>}
                  </div>
                </li>
              );
            })}
          </ul>
        ) : <p className="ds-soft">{showAll ? t('dashboard.noInviteHistory') : t('dashboard.noPendingInvites')}</p>}</Read>
        {sheet}
      </div>
    </Section>
  );
}
