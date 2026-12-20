import { useEffect, useState } from 'react';
import type { Invite } from '../types';
import type { Repository } from '../types';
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
} from '../route';
import {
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
import { Logo } from './Logo';
import { HeaderActions } from './HeaderActions';
import { AppLink } from './AppLink';
import { useLocale, useT } from '../i18n';
import { Breadcrumb } from './Breadcrumb';
import { AnchoredView } from './AnchoredView';
import { RepositorySettings } from './Settings';
import { RepositoryStorageBanner } from './RepositoryStorage';
import { RoleCapabilities } from './RoleCapabilities';
import { LockIcon } from './Breadcrumb';
import { myRole, atLeast, ROLES, type Role } from '../roles';
import { gitWebUrl, sanitizeRemoteUrl } from '../urls';
import { AccessDenied } from './AccessDenied';
import { EnterpriseAccessBanner } from './EnterpriseAccessPolicy';
import { repositorySettingChoices, SettingChangeRequest } from './SettingChangeRequest';
import { RepositorySidebar, RepositorySidebarToggle } from './RepositorySidebar';
import { CopyButton, CopyCommand } from './CopyCommand';
import { copiedSetup, track } from '../telemetry/events';
import { primaryOwnerLabelKey } from '../accountText';

/** Each role as the invite and role menus name it: the role and what it adds. */
function useRoleLabels(): Record<Role, string> {
  const t = useT();
  return { viewer: t('roles.viewer'), puller: t('roles.puller'), member: t('roles.member'), maintainer: t('roles.maintainer'), owner: t('roles.owner') };
}

const INVITE_STATUSES = ['pending', 'accepted', 'revoked'] as const;

export function Dashboard() {
  const t = useT();
  const [locale] = useLocale();
  const roleLabel = useRoleLabels();
  const user = useMe().data;
  const selectedId = useUiStore((s) => s.selectedRepositoryId);
  const selectRepository = useUiStore((s) => s.selectRepository);
  const detailsOpen = useUiStore((state) => state.repositoryDetailsOpen);

  const repositoriesQ = useRepositories();
  const repositories = repositoriesQ.data ?? [];
  // Guard against null with [] (backend can return null for empty lists — destructuring defaults only cover undefined).
  const members = useMembers(selectedId).data ?? [];
  const repos = useRepos(selectedId).data ?? [];

  const setRole = useUpdateMemberRole();
  const removeMember = useRemoveMember();

  // A repository has one stable content identity; routes never select an arbitrary child.
  const [accessNotice, setAccessNotice] = useState<string | null>(null);

  // URL (/<username>/<slug>) → synchronize selection. The URL is the source of truth on entry, refresh, and back navigation.
  // slug → id interpretation requires a list, so the path is kept in state and reinterpreted with the list.
  // (navigate/replacePath synthesizes popstate events, so a single listener is sufficient).
  const [path, setPath] = useState(() => ({ pathname: location.pathname, search: location.search }));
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

  const route = parseRoute(path.pathname, path.search);
  const routedRepo = findRepositoryByRoute(route, repos);
  const activeRepo = routedRepo;

  // Repository click = navigate to that path (history is pushed for back action).
  function goRepository(w: Repository) {
    setAccessNotice(null);
    selectRepository(w.id);
    navigate(repositoryPath(w));
  }

  const selected = repositories.find((w) => w.id === selectedId) ?? null;
  // My role — UI gating (security boundary is server requireRepoRole).
  const role = myRole(selected, user?.id, members);

  // Tabs are query parameters, independent of repository names.
  const routedTab = resolvedRepositoryTab(route, repos);
  // The sessions tab is the first one and what an address without a tab shows.
  const tab: 'connections' | 'members' | 'sessions' | 'settings' = routedTab ?? 'sessions';
  const anchoredSelection = route?.kind === 'repository' || route?.kind === 'repositoryId' ? route.anchored : undefined;
  function goTab(next: 'connections' | 'members' | 'sessions' | 'settings') {
    if (!selected) return;
    if (next === 'settings' && !atLeast(role, 'owner')) {
      setAccessNotice(t('dashboard.repositoryAccessDenied'));
      return;
    }
    setAccessNotice(null);
    navigate(next === 'sessions' ? anchoredPath(selected) : repositoryPath(selected, next));
  }

  const err = repositoriesQ.error;
  // What `cxt setup` connects a clone of the code repository with.
  const setupAddress = selected ? `${location.origin}/${selected.owner_username}/${selected.slug}` : '';

  return (
    <div className="app" lang={locale}>
      <header className="topbar">
        <div className="topbar-left">
          <button className="linkish-logo" onClick={() => navigate(user ? `/${encodeURIComponent(user.username)}` : '/')} aria-label={t('common.home')}>
            <div className="brand sm">
              <Logo />
            </div>
          </button>
          {selected && (
            <Breadcrumb
              key={selected.id}
              owner={selected.owner_username}
              name={selected.name}
              isPrivate={selected.visibility !== 'public'}
              repositories={repositories}
              currentId={selected.id}
              onSelect={goRepository}
            />
          )}
        </div>
        <div className="who">
          {selected && activeRepo && <RepositorySidebarToggle />}
          {user && <HeaderActions user={user} />}
        </div>
      </header>

      <div className={`cols repository-cols${selected && activeRepo && detailsOpen ? ' has-details' : ''}`}>
        <main className="main">
          {err && <p className="err-banner">{err.message}</p>}
          <EnterpriseAccessBanner />
          {selected ? (
            <>
              <div className="repository-head">
                <h2>
                  {selected.name}
                  <span className="repository-card-vis">
                    {selected.visibility === 'public' ? (
                      t('common.public')
                    ) : (
                      <>
                        <LockIcon /> {t('common.private')}
                      </>
                    )}
                  </span>
                </h2>
                <p className="repository-meta">
                  <code>
                    {selected.owner_username}/{selected.slug}
                  </code>
                </p>
                <nav className="tabs" aria-label={t('dashboard.tabsAria')}>
                  <button className={`tab${tab === 'sessions' ? ' on' : ''}`} aria-current={tab === 'sessions' ? 'page' : undefined} onClick={() => goTab('sessions')}>
                    {t('dashboard.sessions')}
                  </button>
                  <button className={`tab${tab === 'connections' ? ' on' : ''}`} aria-current={tab === 'connections' ? 'page' : undefined} onClick={() => goTab('connections')}>
                    {t('dashboard.connected')} <span className="count-badge">{repos.length}</span>
                  </button>
                  <button className={`tab${tab === 'members' ? ' on' : ''}`} aria-current={tab === 'members' ? 'page' : undefined} onClick={() => goTab('members')}>
                    {t('dashboard.members')} <span className="count-badge">{members.length}</span>
                  </button>
                  {(selected.visibility === 'public' || (user && atLeast(role, 'owner'))) && (
                    <button className={`tab${tab === 'settings' ? ' on' : ''}`} aria-current={tab === 'settings' ? 'page' : undefined} onClick={() => goTab('settings')}>
                      {t('dashboard.settings')}
                    </button>
                  )}
                </nav>
              </div>

              {accessNotice && (
                <div className="toast" role="alert" onClick={() => setAccessNotice(null)}>
                  {accessNotice}
                </div>
              )}
              {user && atLeast(role, 'owner') && <RepositoryStorageBanner key={selected.id} repositoryId={selected.id} />}

              {tab === 'members' ? (
                <>
                  {atLeast(role, 'maintainer') && <InvitePanel key={selected.id} repositoryId={selected.id} />}

                  <RoleCapabilities />

                  <section className="panel members-panel">
                    <div className="panel-head">
                      <h4>
                        {t('dashboard.members')} <span className="count-badge">{members.length}</span>
                      </h4>
                    </div>
                    <ul className="members">
                      {members.map((m) => {
                        const isPrimary = m.user_id === selected.owner_id; // Primary owner — role fixed and removal not allowed
                        const iAmOwner = role === 'owner';
                        const isSelf = m.user_id === user?.id;
                        return (
                          <li key={m.user_id}>
                            <div className="member-id">
                              <span>{m.user?.nickname || m.user?.name || m.user_id}</span>
                              {m.user?.email && <em>{m.user.email}</em>}
                            </div>
                            {iAmOwner && !isPrimary ? (
                              <select
                                className="role-select"
                                value={m.role}
                                onChange={(e) =>
                                  setRole.mutate({ repositoryId: selected.id, userId: m.user_id, role: e.target.value as 'owner' | 'member' })
                                }
                                disabled={setRole.isPending}
                                aria-label={t('dashboard.roleChangeAria')}
                              >
                                {ROLES.map((r) => (
                                  <option key={r} value={r}>
                                    {roleLabel[r]}
                                  </option>
                                ))}
                              </select>
                            ) : (
                              <span className={`role ${m.role}`}>{isPrimary ? t(primaryOwnerLabelKey(selected, m)) : roleLabel[m.role as Role] ?? m.role}</span>
                            )}
                            {!isPrimary && (iAmOwner || isSelf) && (
                              <button
                                className="ghost mini"
                                onClick={() => removeMember.mutate({ repositoryId: selected.id, userId: m.user_id })}
                                disabled={removeMember.isPending}
                              >
                                {isSelf ? t('dashboard.leave') : t('common.remove')}
                              </button>
                            )}
                          </li>
                        );
                      })}
                    </ul>
                    {(setRole.error || removeMember.error) && (
                      <p className="err">{(setRole.error ?? removeMember.error)!.message}</p>
                    )}
                  </section>

                </>
              ) : tab === 'sessions' ? (
                <section className="panel">
                  <div className="panel-head">
                    <h4>{t('dashboard.sessions')}</h4>
                    <span className="setup-address">
                      <span>{t('dashboard.setupAddress')}</span>
                      <code className="repo-tag">{setupAddress}</code>
                      <CopyButton text={setupAddress} label={t('dashboard.setupAddress')} onCopy={copiedSetup('setup_address')} />
                    </span>
                  </div>
                  {activeRepo ? (
                    <AnchoredView key={activeRepo.id} repo={activeRepo} member={atLeast(role, 'member')} manage={atLeast(role, 'maintainer')} archived={Boolean(selected?.archived)} selection={anchoredSelection}
                      href={(selection) => anchoredPath(selected, selection)} setupAddress={setupAddress} />
                  ) : (
                    <div className="empty-box">
                      {t('dashboard.sessionsEmptyLead')}
                      <br />
                      <CopyCommand text={`cxt setup ${setupAddress}`} onCopy={copiedSetup('sessions_empty')} />
                      <br />
                      {t('dashboard.sessionsEmptyTail')}
                    </div>
                  )}
                </section>
              ) : null}

              {tab === 'settings' && user && atLeast(role, 'owner') && (
                <section className="panel">
                  <div className="panel-head">
                    <h4>{t('dashboard.repositorySettings')}</h4>
                  </div>
                  <RepositorySettings repositoryMetadata={selected} />
                </section>
              )}
              {tab === 'settings' && (!user || !atLeast(role, 'owner')) && (
                <section className="panel">
                  <div className="panel-head">
                    <h4>{t('dashboard.repositorySettings')}</h4>
                  </div>
                  <AccessDenied message={user && role ? `${t('dashboard.repositoryAccessDenied')} ${t('dashboard.askOwner', { role })}` : t('dashboard.repositoryAccessDenied')} />
                  {user && role && <SettingChangeRequest kind="repository" targetId={selected.id} choices={repositorySettingChoices(t)} />}
                </section>
              )}

              {tab === 'connections' && (
                <section className="panel">
                  <div className="panel-head">
                    <h4>
                      {t('dashboard.connectedRepos')} <span className="count-badge">{repos.length}</span>
                    </h4>
                  </div>
                  <p className="hint connected-hint">{t('dashboard.connectedHint')}</p>
                  {repos.length > 0 ? (
                    <ul className="repos">
                      {repos.map((r) => {
                        const gh = gitWebUrl(r.git_remote_url);
                        const address = sanitizeRemoteUrl(r.remote_url) || setupAddress;
                        return (
                          <li key={r.id}>
                            <button
                              className={`repo-row${activeRepo?.id === r.id ? ' on' : ''}`}
                              onClick={() => {
                                navigate(anchoredPath(selected));
                              }}
                              title={t('dashboard.viewRepoSessions')}
                            >
                              <span className="repo-label">{t('dashboard.setupAddress')}</span>
                              <span className="remote">{address}</span>
                            </button>
                            <CopyButton text={address} label={t('dashboard.setupAddress')} target={(button) => button.closest('li')?.querySelector('.remote') ?? null} onCopy={copiedSetup('setup_address')} />
                            {gh && (
                              <a
                                className="gh-link"
                                href={gh}
                                target="_blank"
                                rel="noreferrer"
                                title={t('dashboard.openCodeRepo')}
                                onClick={(e) => e.stopPropagation()}
                              >
                                {gh.replace(/^https?:\/\//, '')} ↗
                              </a>
                            )}
                          </li>
                        );
                      })}
                    </ul>
                  ) : (
                    <div className="empty-box">
                      {t('dashboard.connEmptyPre')}
                      <CopyCommand text={`cxt setup ${setupAddress}`} onCopy={copiedSetup('connections_empty')} />
                      {t('dashboard.connEmptyTail')}
                    </div>
                  )}
                </section>
              )}
            </>
          ) : repositoriesQ.isLoading ? (
            <div className="skel" style={{ height: 120, marginTop: '8vh' }} aria-label={t('common.loadingLabel')} />
          ) : (
            <div className="empty-box">
              <p>{t('dashboard.pickRepository')}</p>
              <AppLink className="account-create-link" href={repositoryCreationPath()}>{t('createMenu.repository')}</AppLink>
            </div>
          )}
        </main>
        {selected && activeRepo && <RepositorySidebar key={activeRepo.id} repo={activeRepo} repositoryMetadata={selected} role={role} />}
      </div>
    </div>
  );
}

// InvitePanel — Invite management (maintainer and above): create (role and email restrictions) + pending list + revoke.
// Like GitHub, all invite records are kept (including revoked) — only pending is shown by default.
function InvitePanel({ repositoryId }: { repositoryId: string }) {
  const t = useT();
  const createInv = useCreateInvite();
  const revoke = useRevokeInvite();
  const invites = useInvites(repositoryId, true).data ?? [];
  const [role, setRole] = useState('member');
  const [email, setEmail] = useState('');
  const [expDays, setExpDays] = useState(0); // 0=unlimited
  const [made, setMade] = useState<Invite | null>(null);
  const [copiedTok, setCopiedTok] = useState<string | null>(null);
  const [showAll, setShowAll] = useState(false);

  const list = (invites ?? []).filter((i) => showAll || i.status === 'pending');
  const roleLabel = useRoleLabels();

  function make() {
    createInv.mutate(
      { repositoryId: repositoryId, role, email: email.trim(), expiresInDays: expDays },
      {
        onSuccess: (inv) => {
          setMade(inv);
          setEmail('');
        },
      },
    );
  }

  function copy(token: string) {
    void navigator.clipboard?.writeText(location.origin + invitePath(token)).then(() => track('command_copied', { command: 'invitation_link', result: 'copied' }), () => undefined);
    setCopiedTok(token);
    setTimeout(() => setCopiedTok(null), 1600);
  }

  return (
    <section className="panel invite-panel">
      <div className="panel-head">
        <h4>
          {t('dashboard.invites')} <span className="count-badge">{list.length}</span>
        </h4>
        <button className="ghost mini" onClick={() => setShowAll(!showAll)}>
          {showAll ? t('dashboard.onlyPending') : t('dashboard.allHistory')}
        </button>
      </div>

      <div className="invite-make">
        <select value={role} onChange={(e) => setRole(e.target.value)} aria-label={t('dashboard.inviteRoleAria')}>
          {ROLES.map((r) => (
            <option key={r} value={r}>
              {roleLabel[r]}
            </option>
          ))}
        </select>
        <select value={expDays} onChange={(e) => setExpDays(Number(e.target.value))} aria-label={t('dashboard.inviteExpiryAria')}>
          <option value={0}>{t('dashboard.expNever')}</option>
          <option value={1}>{t('dashboard.expInDays', { n: 1 })}</option>
          <option value={7}>{t('dashboard.expInDays', { n: 7 })}</option>
          <option value={30}>{t('dashboard.expInDays', { n: 30 })}</option>
        </select>
        <input
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          placeholder={t('dashboard.inviteEmailPlaceholder')}
          aria-label={t('dashboard.inviteEmailAria')}
        />
        <button onClick={make} disabled={createInv.isPending}>
          {createInv.isPending ? t('common.creating') : t('dashboard.createInvite')}
        </button>
      </div>
      {made && (
        <div className="invite-row fresh">
          <code>{location.origin + invitePath(made.token)}</code>
          <button className={`copy${copiedTok === made.token ? ' done' : ''}`} onClick={() => copy(made.token)}>
            {copiedTok === made.token ? t('common.copied') : t('common.copy')}
          </button>
        </div>
      )}

      {list.length > 0 ? (
        <ul className="members invites">
          {list.map((i) => (
            <li key={i.token}>
              <span className={`role ${i.role}`}>{roleLabel[i.role as Role] ?? i.role}</span>
              <span className="inv-target">{i.email || t('dashboard.anyoneWithLink')}</span>
              <em>
                {(INVITE_STATUSES as readonly string[]).includes(i.status) ? t(`dashboard.inviteStatus_${i.status as (typeof INVITE_STATUSES)[number]}`) : i.status}
                {i.created_at ? ` · ${i.created_at.slice(0, 10)}` : ''}
                {i.expires_at &&
                  (new Date(i.expires_at) < new Date() ? ` · ${t('dashboard.expired')}` : ` · ~${i.expires_at.slice(0, 10)}`)}
              </em>
              {i.status === 'pending' && (
                <>
                  <button className="ghost mini" onClick={() => copy(i.token)}>
                    {copiedTok === i.token ? t('common.copied') : t('dashboard.copyLink')}
                  </button>
                  <button
                    className="ghost mini"
                    onClick={() => revoke.mutate({ repositoryId: repositoryId, token: i.token })}
                    disabled={revoke.isPending}
                  >
                    {t('dashboard.revoke')}
                  </button>
                </>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <div className="empty-box">
          {showAll ? t('dashboard.noInviteHistory') : t('dashboard.noPendingInvites')}
        </div>
      )}
      <p className="hint">{t('dashboard.inviteHint')}</p>
      {(createInv.error || revoke.error) && <p className="err">{(createInv.error ?? revoke.error)!.message}</p>}
    </section>
  );
}
