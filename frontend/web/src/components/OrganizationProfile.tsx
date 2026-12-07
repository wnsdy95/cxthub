import { GitHubConnectionsLink } from './GitHubConnections';
import { RenameSpace } from './NamespaceAdministration';
import { DeleteOrganization } from './DeleteSpace';
import { JoinRequestForm, JoinRequests } from './EnterpriseStructure';
import { InvitationManager } from './CollaborationInvitations';
import { OrganizationTeams } from './OrganizationTeams';
import { StorageUsage } from './StorageUsage';
import { useEffect, useMemo, useRef, useState, type ChangeEvent, type ReactNode } from 'react';
import { useInfiniteQuery, useIsFetching, useQuery } from '@tanstack/react-query';
import { api } from '../api';
import {
  useOrganizationMembers,
  useOrganizationPolicy,
  useOrganizations,
  useOrganizationRepositories,
  useMe,
  useRemoveOrganizationMember,
  useUpdateOrganization,
  useUpdateOrganizationMember,
  useUpdateOrganizationPolicy,
  useRepositories,
} from '../hooks';
import { useT } from '../i18n';
import { navigate, replacePath, repositoryCreationPath, repositoryPath } from '../route';
import { ADMIN_TABS, auditActionLabel, leaveOrganizationTab, MEMBER_TABS, ORGANIZATION_ROLES, organizationTabAddress, organizationTabFromSearch, repositoryRoleLabel, spaceRoleLabel, type OrganizationTab } from '../accountText';
import { safeAvatarUrl } from '../urls';
import type {
  Organization,
  OrganizationMembership,
  OrganizationPolicy,
  OrganizationRole,
  PublicOrganization,
  PublicRepository,
  Repository,
} from '../types';
import { avatarColor } from './Avatar';
import { LockIcon } from './Breadcrumb';
import { resizeToDataURL } from './Settings';
import { AppLink } from './AppLink';
import { AuditList, downloadAudit, ErrorText, LoadingNote } from './SpaceParts';
import { organizationSettingChoices, SettingChangeRequest } from './SettingChangeRequest';


function roleRank(role: OrganizationRole | undefined): number {
  return role === 'owner' ? 3 : role === 'admin' ? 2 : role === 'member' ? 1 : 0;
}

export function OrganizationProfile({ data }: { data: PublicOrganization }) {
  const t = useT();
  const account = useMe();
  const me = account.data;
  // A server that sends viewer_role tells the viewer's role with the name itself, so the
  // organization's own reads start at once. An older server does not: the viewer's
  // organizations are listed first and the role is read from the member list.
  const knownRole = data.viewer_role;
  const roleFromName = knownRole !== undefined;
  const organizations = useOrganizations(!roleFromName);
  const listed = roleFromName ? null : (organizations.data ?? []).find((organization) => organization.id === data.id) ?? null;
  const joinedId = roleFromName ? (knownRole ? data.id : null) : listed?.id ?? null;
  const privateOrganization = useQuery({
    queryKey: ['organization', joinedId],
    queryFn: () => api.getOrganization(joinedId!),
    enabled: Boolean(joinedId),
  });
  const joined: Organization | null = privateOrganization.data ?? listed;
  const organization: Organization | PublicOrganization = joined ?? data;
  const [tab, setTab] = useState<OrganizationTab>(() => organizationTabFromSearch(location.search));
  // The member list is read where it is shown, or, from an older server, to learn the role.
  const members = useOrganizationMembers(joinedId && (!roleFromName || tab === 'people' || tab === 'audit') ? joinedId : null);
  const role = roleFromName ? knownRole || undefined : members.data?.find((member) => member.user_id === me?.id)?.role;
  const canAdmin = roleRank(role) >= roleRank('admin');
  const logo = safeAvatarUrl(organization.logo);
  const initial = (organization.name || organization.slug || '?').trim().charAt(0).toUpperCase();
  const select = (next: OrganizationTab) => {
    setTab(next);
    const address = organizationTabAddress(location.pathname, location.search, next);
    if (address !== `${location.pathname}${location.search}`) replacePath(address);
  };

  // A tab the viewer may not open falls back to the repositories tab, once the viewer's role is known.
  // A signed-out visitor has no organizations to wait for: their list query never runs. The page is
  // drawn before /me answers, and whether the viewer is signed in is not known until then.
  // After signing in or accepting an invitation the name is read again for the new role: until it answers,
  // the role the page holds may be the signed-out one, and no tab is left on its account.
  const nameRefreshing = useIsFetching({ queryKey: ['publicNamespace'] }) > 0;
  const leave = !account.isPending && leaveOrganizationTab(tab, { signedIn: Boolean(me), organizationsLoaded: roleFromName ? !nameRefreshing : !organizations.isPending, joined: Boolean(joinedId), roleLoaded: roleFromName || !members.isPending, canAdmin });
  useEffect(() => {
    if (leave) select('repositories');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [leave]);
  const tabCount = 1 + (joinedId ? MEMBER_TABS.length : 0) + (canAdmin ? ADMIN_TABS.length : 0);

  return (
    <div className="profile organization-profile">
      <div className="profile-grid">
        <aside className="profile-side">
          {logo ? (
            <img className="avatar-lg avatar-img organization-logo" src={logo} alt={organization.name} />
          ) : (
            <div
              className="avatar-lg organization-logo"
              style={{ background: avatarColor(organization.slug) }}
              aria-hidden="true"
            >
              {initial}
            </div>
          )}
          <div className="profile-id">
            <h1 className="profile-name">{organization.name}</h1>
            <div className="profile-handle">{organization.slug}</div>
          </div>
          <span className="organization-badge">{t('organization.label')}</span>
          {joinedId ? (
            <p className="hint">{t('organization.roleLabel', { role: role ? spaceRoleLabel(t, role) : t('organization.roleLoading') })}</p>
          ) : (
            <p className="hint">{t('organization.publicProfile')}</p>
          )}
        </aside>

        <main className="profile-main">
          {tabCount > 1 && <nav className="tabs organization-tabs" aria-label={t('organization.tabsAria')}>
            <OrganizationTabButton active={tab === 'repositories'} onClick={() => select('repositories')}>
              {t('common.repositories')}
            </OrganizationTabButton>
            {joinedId && <OrganizationTabButton active={tab === 'teams'} onClick={() => select('teams')}>{t('teams.title')}</OrganizationTabButton>}
            {joinedId && (
              <OrganizationTabButton active={tab === 'people'} onClick={() => select('people')}>
                {t('organization.people')}
              </OrganizationTabButton>
            )}
            {joinedId && (
              <OrganizationTabButton active={tab === 'policies'} onClick={() => select('policies')}>
                {t('organization.policies')}
              </OrganizationTabButton>
            )}
            {canAdmin && (
              <OrganizationTabButton active={tab === 'audit'} onClick={() => select('audit')}>
                {t('organization.audit')}
              </OrganizationTabButton>
            )}
            {canAdmin && <OrganizationTabButton active={tab === 'storage'} onClick={() => select('storage')}>{t('storage.title')}</OrganizationTabButton>}
            {canAdmin && (
              <OrganizationTabButton active={tab === 'settings'} onClick={() => select('settings')}>
                {t('organization.settings')}
              </OrganizationTabButton>
            )}
          </nav>}

          {tab === 'repositories' && (
            <OrganizationRepositories
              publicRepositories={data.repositories ?? []}
              organizationId={joinedId}
              organizationSlug={organization.slug}
              role={role}
            />
          )}
          {tab === 'teams' && joinedId && <OrganizationTeams organizationId={joinedId} canCreate={canAdmin} />}
          {joinedId && !joined && (tab === 'people' || tab === 'storage' || tab === 'settings') && (privateOrganization.isError ? <ErrorText error={privateOrganization.error} /> : <LoadingNote />)}
          {tab === 'people' && joined && (members.isError ? <ErrorText error={members.error} /> : members.isPending ? <LoadingNote /> : (
            <OrganizationPeople organization={organization as Organization} members={members.data ?? []} role={role} />
          ))}
          {tab === 'policies' && joinedId && <OrganizationPolicies organizationId={joinedId} canAdmin={canAdmin} canOwner={role === 'owner'} />}
          {tab === 'audit' && joinedId && canAdmin && <OrganizationAudit organizationId={joinedId} organizationName={organization.name} members={members.data ?? []} />}
          {tab === 'storage' && joined && canAdmin && <StorageUsage namespace={joined.namespace_id} canReconcile={role === 'owner'} />}
          {tab === 'settings' && joined && canAdmin && (
            <><OrganizationSettings organization={organization as Organization} namespace={joined.namespace_id} canRename={role === 'owner'} />{role === 'owner' && <RenameSpace key={organization.slug} kind="organization" id={organization.id} slug={organization.slug} />}
              {role === 'owner' && <section className="organization-enterprise" aria-labelledby="organization-enterprise"><h3 id="organization-enterprise">{t('enterprise.joinTitle')}</h3><JoinRequestForm organizationId={organization.id} /><JoinRequests organizationId={organization.id} /></section>}</>
          )}
        </main>
      </div>
    </div>
  );
}

function OrganizationTabButton({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button type="button" aria-current={active ? 'page' : undefined} className={`tab${active ? ' on' : ''}`} onClick={onClick}>
      {children}
    </button>
  );
}

function OrganizationRepositories({
  publicRepositories,
  organizationId,
  organizationSlug,
  role,
}: {
  publicRepositories: PublicRepository[];
  organizationId: string | null;
  organizationSlug: string;
  role?: OrganizationRole;
}) {
  const t = useT();
  const policy = useOrganizationPolicy(organizationId);
  const privateRepositories = useOrganizationRepositories(organizationId);
  const personalAccess = useRepositories();
  const repositories: Array<Repository | PublicRepository> = organizationId
    ? privateRepositories.data ?? []
    : publicRepositories;
  const accessible = useMemo(
    () => new Set((personalAccess.data ?? []).map((repository) => repository.id)),
    [personalAccess.data],
  );
  const canCreate =
    Boolean(organizationId) &&
    (roleRank(role) >= roleRank('admin') ||
      (role === 'member' && policy.data?.repository_creation === 'members'));

  function openRepository(repository: Repository | PublicRepository) {
    if (repository.visibility === 'public' || accessible.has(repository.id)) navigate(repositoryPath(repository));
  }

  return (
    <section className="organization-panel">
      <div className="profile-section-head">
        <h2 className="profile-section">{t('common.repositories')}</h2>
        <span className="count-badge">{repositories.length}</span>
        {canCreate && <AppLink className="profile-new-link" href={`${repositoryCreationPath()}?owner=${encodeURIComponent(organizationSlug)}`}>{t('createMenu.repository')}</AppLink>}
      </div>
      {repositories.length === 0 ? (
        <div className="empty-box">{t('organization.noRepositories')}</div>
      ) : (
        <div className="repository-cards">
          {repositories.map((repository) => {
            const canOpen = repository.visibility === 'public' || accessible.has(repository.id);
            return (
              <div className="organization-repository-card" key={repository.id}>
                <button className="repository-card" disabled={!canOpen} onClick={() => openRepository(repository)}>
                  <span className="repository-card-top">
                    <span className="repository-card-name">{repository.name}</span>
                    <span className="repository-card-vis">
                      {repository.visibility === 'public' ? (
                        t('common.public')
                      ) : (
                        <><LockIcon /> {t('common.private')}</>
                      )}
                    </span>
                  </span>
                  <span className="repository-card-path">{repository.owner_username}/{repository.slug}</span>
                  {!canOpen && <span className="repository-card-access">{t('organization.explicitRepositoryRole')}</span>}
                </button>

              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}

function OrganizationPeople({
  organization,
  members,
  role,
}: {
  organization: Organization;
  members: OrganizationMembership[];
  role?: OrganizationRole;
}) {
  const t = useT();
  const update = useUpdateOrganizationMember();
  const remove = useRemoveOrganizationMember();
  const [removing, setRemoving] = useState('');
  const [removalAccess, setRemovalAccess] = useState<'' | 'revoke' | 'retain'>('');
  const removeButtons = useRef(new Map<string, HTMLButtonElement>());
  const canAdmin = roleRank(role) >= roleRank('admin');
  const canAssignOwner = role === 'owner';
  const ownerCount = members.filter((member) => member.role === 'owner').length;
  const cancelRemoval = () => {
    const button = removeButtons.current.get(removing);
    setRemoving('');
    requestAnimationFrame(() => button?.focus());
  };

  return (
    <section className="organization-panel">
      <p className="organization-access-note">{t('organization.accessSeparation')}</p>
      <div className="profile-section-head">
        <h2 className="profile-section">{t('organization.members')}</h2>
        <span className="count-badge">{members.length}</span>
      </div>
      <ErrorText error={update.error ?? remove.error} />
      <div className="organization-member-list">
        {members.map((member) => {
          const display = member.user?.nickname || member.user?.name || member.user?.username || member.user_id;
          const isLastOwner = member.role === 'owner' && ownerCount <= 1;
          const canRemove = canAssignOwner ? !isLastOwner : member.role === 'member';
          return (
            <div className="organization-member-row" key={member.user_id}>
              <div>
                <strong>{display}</strong>
                <code>{member.user?.username ? `@${member.user.username}` : member.user_id}</code>
              </div>
              {canAdmin ? (
                <div className="settings-row">
                  {canAssignOwner ? (
                    <select
                      aria-label={t('organization.changeRole', { name: display })}
                      value={member.role}
                      disabled={isLastOwner}
                      title={isLastOwner ? t('organization.lastOwnerRequired') : undefined}
                      onChange={(event) =>
                        update.mutate({
                          organizationId: organization.id,
                          userId: member.user_id,
                          role: event.target.value as OrganizationRole,
                        })
                      }
                    >
                      {ORGANIZATION_ROLES.map((item) => <option key={item} value={item}>{spaceRoleLabel(t, item)}</option>)}
                    </select>
                  ) : (
                    <span className="ref-badge">{spaceRoleLabel(t, member.role)}</span>
                  )}
                  {canRemove && (
                    <button
                      type="button"
                      className="ghost mini"
                      ref={(element) => { if (element) removeButtons.current.set(member.user_id, element); else removeButtons.current.delete(member.user_id); }}
                      onClick={() => { setRemoving(member.user_id); setRemovalAccess(''); }}
                    >
                      {t('common.remove')}
                    </button>
                  )}
                </div>
              ) : (
                <span className="ref-badge">{spaceRoleLabel(t, member.role)}</span>
              )}
              {removing === member.user_id && <form className="management-form organization-member-removal" aria-label={t('organization.removeTitle', { name: display, organization: organization.name })} onSubmit={event => {
               event.preventDefault(); if (!removalAccess) return;
               remove.mutate({organizationId:organization.id,userId:removing,access:removalAccess},{onSuccess:()=>setRemoving('')});
              }}>
               <strong className="organization-member-removal-title">{t('organization.removeTitle', { name: display, organization: organization.name })}</strong>
               <label>{t('organization.removalAccess')}<select autoFocus required value={removalAccess} onChange={event=>setRemovalAccess(event.target.value as 'revoke' | 'retain')}>
                <option value="">{t('organization.chooseRemovalAccess')}</option><option value="revoke">{t('organization.revokeDirectAccess')}</option><option value="retain">{t('organization.retainDirectAccess')}</option>
               </select></label>
               <p className="hint">{t('organization.removalHint')}</p>
               <button disabled={!removalAccess || remove.isPending}>{t('common.remove')}</button><button type="button" className="ghost" onClick={cancelRemoval}>{t('common.cancel')}</button>
              </form>}
            </div>
          );
        })}
      </div>
      {canAdmin && <InvitationManager kind="organization" spaceId={organization.id} owner={canAssignOwner} />}
    </section>
  );
}

function OrganizationPolicies({ organizationId, canAdmin, canOwner }: { organizationId: string; canAdmin: boolean; canOwner: boolean }) {
  const t = useT();
  const query = useOrganizationPolicy(organizationId);
  const effective = useQuery({ queryKey: ['organizationEffectivePolicy', organizationId], queryFn: () => api.effectiveOrganizationPolicy(organizationId) });
  const update = useUpdateOrganizationPolicy();
  const [draft, setDraft] = useState<OrganizationPolicy | null>(null);
  useEffect(() => {
    if (query.data) setDraft((previous) => previous ?? query.data);
  }, [query.data]);
  if (!draft) return <LoadingNote />;

  return (
    <section className="organization-panel">
      <h2 className="profile-section">{t('organization.policies')}</h2>
      <p className="hint">{t('organization.policyEnforcedOnly')}</p>
      {effective.data && <details className="organization-access-note"><summary>{t('enterprise.inherited')}</summary><ul>
        <li>{t('enterprise.creation')}: {effective.data.repository_creation === 'admins' ? t('enterprise.adminsOnly') : t('organization.allMembers')}</li>
        <li>{t('organization.allowPublic')}: {effective.data.allow_public_repositories ? t('common.yes') : t('common.no')}</li>
      </ul></details>}
      <ErrorText error={effective.error} />
      <div className="organization-policy-list">
        <label className="policy-row">
          <span>{t('organization.repositoryCreation')}</span>
          <select
            disabled={!canAdmin || update.isPending}
            value={draft.repository_creation}
            onChange={(event) => setDraft({ ...draft, repository_creation: event.target.value as 'admins' | 'members' })}
          >
            <option value="admins">{t('organization.adminsOnly')}</option>
            <option value="members">{t('organization.allMembers')}</option>
          </select>
        </label>
        <label className="policy-row">
          <span>{t('organization.defaultVisibility')}</span>
          <select
            disabled={!canAdmin || update.isPending}
            value={draft.default_repository_visibility}
            onChange={(event) =>
              setDraft({ ...draft, default_repository_visibility: event.target.value as 'private' | 'public' })
            }
          >
            <option value="private">{t('common.private')}</option>
            <option value="public" disabled={!draft.allow_public_repositories}>{t('common.public')}</option>
          </select>
        </label>
        <label className="policy-row">
          <span>{t('organization.allowPublic')}</span>
          <input
            type="checkbox"
            disabled={!canAdmin || update.isPending}
            checked={draft.allow_public_repositories}
            onChange={(event) =>
              setDraft({
                ...draft,
                allow_public_repositories: event.target.checked,
                default_repository_visibility: event.target.checked ? draft.default_repository_visibility : 'private',
              })
            }
          />
        </label>
        <label className="policy-row">
          <span>{t('organization.baseAccess')}</span>
          <select disabled={!canOwner || update.isPending} value={draft.default_repository_role ?? ''} onChange={(event) => setDraft({ ...draft, default_repository_role: event.target.value as OrganizationPolicy['default_repository_role'] })}>
            <option value="">{t('organization.noBaseAccess')}</option>
            {['viewer', 'puller', 'member', 'maintainer', 'owner'].map((role) => <option key={role} value={role}>{repositoryRoleLabel(t, role)}</option>)}
          </select>
        </label>
        <p className="hint">{t('organization.baseAccessHint')}</p>
      </div>
      {canAdmin && (
        <button
          className="primary organization-save"
          disabled={update.isPending}
          onClick={() =>
            update.mutate({
              organizationId,
              patch: {
                expected_updated_at: draft.updated_at,
                default_repository_role: draft.default_repository_role ?? '',
                repository_creation: draft.repository_creation,
                default_repository_visibility: draft.default_repository_visibility,
                allow_public_repositories: draft.allow_public_repositories,
              },
            }, { onSuccess: (policy) => setDraft(policy) })
          }
        >
          {update.isPending ? t('common.saving') : t('common.save')}
        </button>
      )}
      {!canOwner && <SettingChangeRequest kind="organization" targetId={organizationId} choices={organizationSettingChoices(t, canAdmin)} />}
      <ErrorText error={update.error} />
    </section>
  );
}

function OrganizationAudit({ organizationId, organizationName, members }: { organizationId: string; organizationName: string; members: OrganizationMembership[] }) {
  const t = useT();
  const audit = useInfiniteQuery({ queryKey: ['organization-audit', organizationId, 'pages'], initialPageParam: '', queryFn: ({ pageParam }) => api.organizationAuditPage(organizationId, pageParam), getNextPageParam: page => page.next_cursor || undefined });
  const repositories = useOrganizationRepositories(organizationId);
  const events = audit.data?.pages.flatMap(page => page.events) ?? [];
  const names = useMemo(() => {
    const known = new Map<string, string>([[organizationId, organizationName]]);
    for (const member of members) known.set(member.user_id, member.user?.nickname || member.user?.name || (member.user?.username ? `@${member.user.username}` : member.user_id));
    for (const repository of repositories.data ?? []) known.set(repository.id, `${repository.owner_username}/${repository.slug}`);
    return known;
  }, [organizationId, organizationName, members, repositories.data]);
  return <AuditList
    title={t('organization.audit')}
    loading={audit.isLoading}
    error={audit.error}
    onExport={() => downloadAudit('organization-audit.jsonl', events)}
    more={audit.hasNextPage ? { pending: audit.isFetchingNextPage, load: () => void audit.fetchNextPage() } : undefined}
    entries={events.map((event) => ({
      id: event.id, action: event.action, label: auditActionLabel(t, event.action),
      actor: names.get(event.actor_id) ?? event.actor_id, actorId: event.actor_id,
      target: event.target_id ? names.get(event.target_id) ?? event.target_id : undefined, targetId: event.target_id,
      reason: event.reason, correlation: event.correlation_id, createdAt: event.created_at,
    }))}
  />;
}

function OrganizationSettings({ organization, namespace, canRename }: { organization: Organization; namespace: string; canRename: boolean }) {
  const t = useT();
  const update = useUpdateOrganization();
  const [name, setName] = useState(organization.name);
  const [logo, setLogo] = useState(safeAvatarUrl(organization.logo));
  const [imageError, setImageError] = useState('');

  useEffect(() => {
    setName(organization.name);
    setLogo(safeAvatarUrl(organization.logo));
  }, [organization.name, organization.logo]);

  async function pickLogo(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) return;
    setImageError('');
    try {
      setLogo(await resizeToDataURL(file, t));
    } catch (error) {
      setImageError(error instanceof Error ? error.message : t('settings.imgProcessFail'));
    }
  }

  return (
    <section className="organization-panel">
      <h2 className="profile-section">{t('organization.settings')}</h2>
      <form
        className="form organization-settings-form"
        onSubmit={(event) => {
          event.preventDefault();
          const patch: { name?: string; logo?: string } = {};
          if (name.trim() !== organization.name) patch.name = name.trim();
          if (logo !== (organization.logo ?? '')) patch.logo = logo;
          if (Object.keys(patch).length > 0) update.mutate({ organizationId: organization.id, patch });
        }}
      >
        <div className="avatar-field">
          <div className="avatar-preview organization-logo" style={logo ? undefined : { background: avatarColor(organization.slug) }}>
            {logo ? <img src={logo} alt={organization.name} /> : <span className="avatar-preview-empty avatar-preview-initial">{organization.name.charAt(0).toUpperCase()}</span>}
          </div>
          <div className="avatar-actions">
            <label className="file-btn">
              {t('organization.uploadLogo')}
              <input type="file" accept="image/*" onChange={pickLogo} hidden />
            </label>
            {logo && <button type="button" className="ghost mini" onClick={() => setLogo('')}>{t('common.remove')}</button>}
            {imageError && <p className="err">{imageError}</p>}
          </div>
        </div>
        <label>
          {t('organization.displayName')}
          <input value={name} onChange={(event) => setName(event.target.value)} maxLength={128} />
        </label>
        <p className="hint">{t('organization.addressLine', { address: `${location.host}/${organization.slug}` })}{canRename && <> · {t('organization.addressChangeBelow')}</>}</p>
        <button className="primary" disabled={!name.trim() || update.isPending}>
          {update.isPending ? t('common.saving') : t('common.save')}
        </button>
        <ErrorText error={update.error} />
      </form>
      <div className="organization-github-row">
        <div><strong>GitHub</strong><p className="hint">{t('organization.githubHint')}</p></div>
        <GitHubConnectionsLink namespace={namespace} />
      </div>
      <DeleteOrganization organization={organization} />
    </section>
  );
}
