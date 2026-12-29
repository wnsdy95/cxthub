import { GitHubConnectionsLink } from './GitHubConnections';
import { RenameSpace } from './NamespaceAdministration';
import { DeleteOrganization } from './DeleteSpace';
import { JoinRequestForm, JoinRequests } from './EnterpriseJoins';
import { LeaveOrganization, LeaveOrganizationRow } from './LeaveOrganization';
import { InvitationManager } from './CollaborationInvitations';
import { OrganizationTeams } from './OrganizationTeams';
import { StorageUsage } from './StorageUsage';
import { useEffect, useId, useMemo, useRef, useState } from 'react';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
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
import { replacePath, repositoryCreationPath } from '../route';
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
import { AvatarSpace, AvatarSquare } from './Avatar';
import { Check, Field, SaveBar, Section, Select } from './Form';
import { PictureUpload } from './PictureUpload';
import { CardsShape, RepositoryCards } from './RepositoryCards';
import { SpacePlan, useSpacePlan } from './SpacePlan';
import { DangerSection, SpaceShell } from './SpaceShell';
import { AppLink } from './AppLink';
import { onEscape } from './fold';
import { AuditList, downloadAudit, ErrorText } from './SpaceParts';
import { ADDRESS, ButtonShape, RoleShape, RowsShape } from './Shapes';
import { Count, LoadingNote, Read, Word } from './Skeleton';
import { organizationSettingChoices, SettingChangeRequest } from './SettingChangeRequest';


function roleRank(role: OrganizationRole | undefined): number {
  return role === 'owner' ? 3 : role === 'admin' ? 2 : role === 'member' ? 1 : 0;
}

/** The organization as its members' tabs need it. Someone who is not a member is told no id. */
type OwnOrganization = Pick<Organization, 'id' | 'name' | 'slug' | 'logo'>;

/** An organization's page: to its members with their tabs, to anyone else its name and its public repositories. */
export function OrganizationProfile({ data, refreshing }: {
  data: PublicOrganization;
  /** Whether the name is read again. True already in the first drawing after the sign-in form, before the request is sent. */
  refreshing: boolean;
}) {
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
  const joinedId = (roleFromName ? knownRole && data.id : listed?.id) || null;
  const privateOrganization = useQuery({
    queryKey: ['organization', joinedId],
    queryFn: () => api.getOrganization(joinedId!),
    enabled: Boolean(joinedId),
  });
  const joined: Organization | null = privateOrganization.data ?? listed;
  const organization: Organization | PublicOrganization = joined ?? data;
  const own: OwnOrganization | null = joinedId ? { ...organization, id: joinedId } : null;
  const unread = !joined && privateOrganization.isError;
  const [asked, setAsked] = useState<OrganizationTab>(() => organizationTabFromSearch(location.search));
  // The member list is read where it is shown, or, from an older server, to learn the role.
  const members = useOrganizationMembers(joinedId && (!roleFromName || asked === 'people' || asked === 'audit') ? joinedId : null);
  const role = roleFromName ? knownRole || undefined : members.data?.find((member) => member.user_id === me?.id)?.role;
  const canAdmin = roleRank(role) >= roleRank('admin');
  const select = (next: OrganizationTab) => {
    setAsked(next);
    const address = organizationTabAddress(location.pathname, location.search, next);
    if (address !== `${location.pathname}${location.search}`) replacePath(address);
  };

  // A tab the viewer may not open falls back to the repositories tab, once the viewer's role is known.
  // Signed out, the address keeps its tab: it opens for a member who signs in here.
  // After signing in or accepting an invitation the name is read again for the new role: until it answers,
  // the role the page holds may be the signed-out one, and no tab is left on its account.
  const leave = leaveOrganizationTab(asked, { signedIn: Boolean(me), organizationsLoaded: roleFromName ? !refreshing : !organizations.isPending, joined: Boolean(joinedId), roleLoaded: roleFromName || !members.isPending, canAdmin });
  // From an older server: whether the viewer belongs here, and may see an administrators' tab, is still read.
  const unsure = !roleFromName && (account.isPending || (Boolean(me) && (joinedId ? members.isPending : organizations.isPending)));
  // Whoever is not a member, as far as is known, is shown the repositories, whichever tab the address names.
  const tab = joinedId || unsure ? asked : 'repositories';
  useEffect(() => {
    if (leave) select('repositories');
  }, [leave]);
  const labels: Record<OrganizationTab, string> = {
    repositories: t('common.repositories'), teams: t('teams.title'), people: t('organization.people'), policies: t('organization.policies'),
    audit: t('organization.audit'), storage: t('storage.title'), settings: t('organization.settings'),
  };
  const plan = useSpacePlan({ kind: 'namespace', id: joined?.namespace_id ?? '' }, tab === 'settings' && role === 'owner' && Boolean(joined?.namespace_id));
  const shown = TAB_ORDER.filter((item) => item === 'repositories' || (joinedId && (MEMBER_TABS as readonly string[]).includes(item)) || (canAdmin && (ADMIN_TABS as readonly string[]).includes(item)));

  return (
    <SpaceShell space={organization} kind={t('organization.label')} role={role && spaceRoleLabel(t, role)} tab={tab} onTab={select} tabsLabel={t('organization.tabsAria')}
      tabs={shown.map((id) => ({ id, label: labels[id], href: organizationTabAddress(location.pathname, location.search, id) }))}
      facts={<><p className="ds-meta">{!joinedId ? t('organization.publicProfile') : role || !members.isPending ? t('organization.roleLabel', { role: spaceRoleLabel(t, role) }) : <Word>{t('organization.roleLabel', { role: spaceRoleLabel(t, 'member') })}</Word>}</p>
        {joinedId && role && role !== 'owner' && <LeaveOrganization organization={{ id: joinedId, name: organization.name, effective_role: role }} />}</>}>
      {tab === 'repositories' && (
        <OrganizationRepositories
          publicRepositories={data.repositories ?? []}
          organizationId={joinedId}
          unsure={unsure && !joinedId}
          organizationSlug={organization.slug}
          role={role}
        />
      )}
      {unsure && tab !== 'repositories' && (!joinedId || (!canAdmin && (ADMIN_TABS as readonly string[]).includes(tab))) && <LoadingNote />}
      {tab === 'teams' && joinedId && <OrganizationTeams organizationId={joinedId} canCreate={canAdmin} />}
      {joinedId && !joined && (tab === 'people' || tab === 'storage' || tab === 'settings') && <ErrorText error={privateOrganization.error} />}
      {tab === 'people' && own && !unread && (members.isError ? <ErrorText error={members.error} /> : (
        <OrganizationPeople organization={own} members={joined ? members.data : undefined} role={role} />
      ))}
      {tab === 'policies' && joinedId && <OrganizationPolicies organizationId={joinedId} canAdmin={canAdmin} canOwner={role === 'owner'} />}
      {tab === 'audit' && joinedId && canAdmin && <OrganizationAudit organizationId={joinedId} organizationName={organization.name} members={members.data ?? []} />}
      {tab === 'storage' && joinedId && !unread && canAdmin && <StorageUsage namespace={joined?.namespace_id ?? null} canReconcile={role === 'owner'} />}
      {tab === 'settings' && own && !joined && !unread && canAdmin && <Read pending shape={<OrganizationSettings organization={own} canRename={role === 'owner'} />} className="ds-wide" />}
      {tab === 'settings' && joined && canAdmin && <div className="ds-wide">
        <OrganizationSettings organization={joined} namespace={joined.namespace_id} canRename={role === 'owner'} />
        {role === 'owner' && <Section title={t('enterprise.joinTitle')} lead={t('enterprise.joinHint')}><div className="ds-stack ds-stack-l ds-wide"><JoinRequestForm organizationId={joined.id} /><JoinRequests organizationId={joined.id} /></div></Section>}
        {plan && <SpacePlan space={plan} />}
        {(role === 'owner' || joined.can_delete === true) && <DangerSection>
          {role === 'owner' && <RenameSpace key={joined.slug} kind="organization" id={joined.id} slug={joined.slug} />}
          <DeleteOrganization organization={joined} />
          {role === 'owner' && <LeaveOrganizationRow organization={{ id: joined.id, name: joined.name, effective_role: role }} />}
        </DangerSection>}
      </div>}
    </SpaceShell>
  );
}

const TAB_ORDER: readonly OrganizationTab[] = ['repositories', 'teams', 'people', 'policies', 'audit', 'storage', 'settings'];

function OrganizationRepositories({
  publicRepositories,
  organizationId,
  unsure,
  organizationSlug,
  role,
}: {
  publicRepositories: PublicRepository[];
  organizationId: string | null;
  /** Whether the reader belongs here is not known, so neither is which repositories they see. */
  unsure: boolean;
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
  // Until the reader's own repositories are read, it is not known which cards they may open.
  const pending = unsure || Boolean(organizationId) && (privateRepositories.isPending || personalAccess.isPending);
  const accessible = useMemo(
    () => new Set((personalAccess.data ?? []).map((repository) => repository.id)),
    [personalAccess.data],
  );
  const canCreate =
    Boolean(organizationId) &&
    (roleRank(role) >= roleRank('admin') ||
      (role === 'member' && policy.data?.repository_creation === 'members'));

  return (
    <section className="ds-stack ds-wide" aria-labelledby="organization-repositories">
      <div className="ds-row ds-row-end">
        <h2 id="organization-repositories">{t('common.repositories')} {!privateRepositories.isError && <Count of={pending ? undefined : repositories.length} />}</h2>
        {canCreate && <AppLink className="ds-btn ds-btn-1" href={`${repositoryCreationPath()}?owner=${encodeURIComponent(organizationSlug)}`}>{t('createMenu.repository')}</AppLink>}
      </div>
      <ErrorText error={privateRepositories.error} />
      <Read pending={pending} shape={<CardsShape />}>{repositories.length === 0 ? !privateRepositories.isError && <p className="ds-soft">{t('organization.noRepositories')}</p>
        : <RepositoryCards<Repository | PublicRepository> repositories={repositories} canOpen={(repository) => repository.visibility === 'public' || accessible.has(repository.id)} />}</Read>
    </section>
  );
}

function OrganizationPeople({
  organization,
  members: listed,
  role,
}: {
  organization: OwnOrganization;
  members: OrganizationMembership[] | undefined;
  role?: OrganizationRole;
}) {
  const t = useT();
  const members = listed ?? [];
  const update = useUpdateOrganizationMember();
  const remove = useRemoveOrganizationMember();
  const [removing, setRemoving] = useState('');
  const [removalAccess, setRemovalAccess] = useState<'' | 'revoke' | 'retain'>('');
  const removeButtons = useRef(new Map<string, HTMLButtonElement>());
  const rows = useRef(new Map<string, HTMLElement>());
  const formId = useId();
  const canAdmin = roleRank(role) >= roleRank('admin');
  const canAssignOwner = role === 'owner';
  const ownerCount = members.filter((member) => member.role === 'owner').length;
  const cancelRemoval = () => {
    const button = removeButtons.current.get(removing);
    setRemoving('');
    requestAnimationFrame(() => button?.focus());
  };
  // Once a person is removed, focus goes to the name of the one after them, or before when they were the last.
  const removed = (id: string) => {
    const at = members.findIndex((member) => member.user_id === id);
    const next = members[at + 1] ?? members[at - 1];
    setRemoving('');
    requestAnimationFrame(() => { if (next) rows.current.get(next.user_id)?.focus(); });
  };

  return (
    <>
    <section className="ds-stack ds-wide" aria-labelledby="organization-members">
      <h2 id="organization-members">{t('organization.members')} <Count of={listed?.length} /></h2>
      <p className="ds-meta ds-read">{t('organization.accessSeparation')}</p>
      <ErrorText error={update.error ?? remove.error} />
      <Read keep pending={!listed} shape={<RowsShape avatar name="Alex Park" lines={[[ADDRESS, '@alex-park']]}
        acts={<>{canAssignOwner ? <Select small><option>{spaceRoleLabel(t, 'member')}</option></Select> : <RoleShape />}{canAssignOwner && <ButtonShape>{t('common.remove')}</ButtonShape>}</>} />}>
      <ul className="ds-rows">
        {members.map((member) => {
          const display = member.user?.nickname || member.user?.name || member.user?.username || member.user_id;
          const isLastOwner = member.role === 'owner' && ownerCount <= 1;
          const canRemove = canAssignOwner ? !isLastOwner : member.role === 'member';
          const open = removing === member.user_id;
          return (
            <li key={member.user_id}>
              <div className="ds-row">
                <AvatarSquare size="m" user={member.user ?? { username: member.user_id }} />
                <div className="ds-row-text">
                  <p className="ds-name ds-focus-quiet" tabIndex={-1} ref={(element) => { if (element) rows.current.set(member.user_id, element); else rows.current.delete(member.user_id); }}>{display}</p>
                  <p className="ds-mono ds-soft ds-any">{member.user?.username ? `@${member.user.username}` : member.user_id}</p>
                  {canAssignOwner && isLastOwner && <p className="ds-meta" id={`${formId}-last`}>{t('organization.lastOwnerRequired')}</p>}
                </div>
              </div>
              <div className="ds-acts">
                {canAssignOwner ? (
                  <Select small
                    aria-label={t('organization.changeRole', { name: display })}
                    aria-describedby={isLastOwner ? `${formId}-last` : undefined}
                    value={member.role}
                    disabled={isLastOwner}
                    onChange={(event) =>
                      update.mutate({
                        organizationId: organization.id,
                        userId: member.user_id,
                        role: event.target.value as OrganizationRole,
                      })
                    }
                  >
                    {ORGANIZATION_ROLES.map((item) => <option key={item} value={item}>{spaceRoleLabel(t, item)}</option>)}
                  </Select>
                ) : (
                  <span className="ds-b">{spaceRoleLabel(t, member.role)}</span>
                )}
                {canAdmin && (canRemove || (canAssignOwner && isLastOwner)) && (
                  <button
                    type="button"
                    className="ds-btn ds-btn-s"
                    disabled={!canRemove}
                    aria-describedby={isLastOwner ? `${formId}-last` : undefined}
                    aria-expanded={open}
                    aria-controls={open ? formId : undefined}
                    ref={(element) => { if (element) removeButtons.current.set(member.user_id, element); else removeButtons.current.delete(member.user_id); }}
                    onClick={() => { if (open) { cancelRemoval(); return; } setRemoving(member.user_id); setRemovalAccess(''); }}
                  >
                    {t('common.remove')}<span className="ds-vh"> {display}</span>
                  </button>
                )}
              </div>
              {open && <form id={formId} className="ds-full ds-box" aria-label={t('organization.removeTitle', { name: display, organization: organization.name })} onKeyDown={onEscape(cancelRemoval)} onSubmit={event => {
               event.preventDefault(); if (!removalAccess) return;
               remove.mutate({organizationId:organization.id,userId:removing,access:removalAccess},{onSuccess:()=>removed(member.user_id)});
              }}>
               <h3>{t('organization.removeTitle', { name: display, organization: organization.name })}</h3>
               <Field label={t('organization.removalAccess')} hint={t('organization.removalHint')}>{control => <Select {...control} autoFocus required value={removalAccess} onChange={event=>setRemovalAccess(event.target.value as 'revoke' | 'retain')}>
                <option value="">{t('organization.chooseRemovalAccess')}</option><option value="revoke">{t('organization.revokeDirectAccess')}</option><option value="retain">{t('organization.retainDirectAccess')}</option>
               </Select>}</Field>
               <div className="ds-row"><button className="ds-btn" disabled={!removalAccess || remove.isPending} aria-busy={remove.isPending || undefined}>{t('common.remove')}</button><button type="button" className="ds-btn ds-btn-1" onClick={cancelRemoval}>{t('dashboard.removeKeep')}</button></div>
              </form>}
            </li>
          );
        })}
      </ul>
      </Read>
    </section>
    {canAdmin && <InvitationManager kind="organization" spaceId={organization.id} owner={canAssignOwner} />}
    </>
  );
}

/** What the form of the policies holds while it is only a shape. */
const UNREAD_POLICY: OrganizationPolicy = { organization_id: '', repository_creation: 'admins', default_repository_visibility: 'private', allow_public_repositories: false, break_glass_enabled: false, break_glass_max_minutes: 0, updated_at: '' };

function OrganizationPolicies({ organizationId, canAdmin, canOwner }: { organizationId: string; canAdmin: boolean; canOwner: boolean }) {
  const t = useT();
  const query = useOrganizationPolicy(organizationId);
  const effective = useQuery({ queryKey: ['organizationEffectivePolicy', organizationId], queryFn: () => api.effectiveOrganizationPolicy(organizationId) });
  const update = useUpdateOrganizationPolicy();
  const [drafted, setDraft] = useState<OrganizationPolicy | null>(null);
  useEffect(() => {
    if (query.data) setDraft((previous) => previous ?? query.data);
  }, [query.data]);
  if (query.isError && !drafted) return <ErrorText error={query.error} />;
  const pending = !drafted || effective.isPending;
  const draft = drafted ?? UNREAD_POLICY;
  const stored = query.data;
  // Nothing is changed before there is something to change.
  const changed = drafted !== null && stored !== undefined && (draft.repository_creation !== stored.repository_creation || draft.default_repository_visibility !== stored.default_repository_visibility
    || draft.allow_public_repositories !== stored.allow_public_repositories || (draft.default_repository_role ?? '') !== (stored.default_repository_role ?? ''));
  const off = !canAdmin || update.isPending;
  const form = (
        <form className="ds-form" onSubmit={(event) => {
          event.preventDefault();
          update.mutate({
            organizationId,
            patch: {
              expected_updated_at: draft.updated_at,
              default_repository_role: draft.default_repository_role ?? '',
              repository_creation: draft.repository_creation,
              default_repository_visibility: draft.default_repository_visibility,
              allow_public_repositories: draft.allow_public_repositories,
            },
          }, { onSuccess: (policy) => setDraft(policy) });
        }}>
          {(effective.data || pending) && <details className="ds-stack-details"><summary>{t('enterprise.inherited')}</summary>{effective.data && <dl className="ds-dl">
            <dt>{t('enterprise.creation')}</dt><dd>{effective.data.repository_creation === 'admins' ? t('enterprise.adminsOnly') : t('organization.allMembers')}</dd>
            <dt>{t('organization.allowPublic')}</dt><dd>{effective.data.allow_public_repositories ? t('common.yes') : t('common.no')}</dd>
          </dl>}</details>}
          <ErrorText error={effective.error} />
          <Field label={t('organization.repositoryCreation')}>{(control) => <Select {...control} disabled={off} value={draft.repository_creation} onChange={(event) => setDraft({ ...draft, repository_creation: event.target.value as 'admins' | 'members' })}>
            <option value="admins">{t('organization.adminsOnly')}</option>
            <option value="members">{t('organization.allMembers')}</option>
          </Select>}</Field>
          <Field label={t('organization.defaultVisibility')}>{(control) => <Select {...control} disabled={off} value={draft.default_repository_visibility} onChange={(event) => setDraft({ ...draft, default_repository_visibility: event.target.value as 'private' | 'public' })}>
            <option value="private">{t('common.private')}</option>
            <option value="public" disabled={!draft.allow_public_repositories}>{t('common.public')}</option>
          </Select>}</Field>
          <Check label={t('organization.allowPublic')} disabled={off} checked={draft.allow_public_repositories} onChange={(event) => setDraft({
            ...draft,
            allow_public_repositories: event.target.checked,
            default_repository_visibility: event.target.checked ? draft.default_repository_visibility : 'private',
          })} />
          <Field label={t('organization.baseAccess')} hint={t('organization.baseAccessHint')}>{(control) => <Select {...control} disabled={!canOwner || update.isPending} value={draft.default_repository_role ?? ''} onChange={(event) => setDraft({ ...draft, default_repository_role: event.target.value as OrganizationPolicy['default_repository_role'] })}>
            <option value="">{t('organization.noBaseAccess')}</option>
            {['viewer', 'puller', 'member', 'maintainer', 'owner'].map((role) => <option key={role} value={role}>{repositoryRoleLabel(t, role)}</option>)}
          </Select>}</Field>
          {canAdmin && <SaveBar dirty={changed} saving={update.isPending} />}
          <ErrorText error={update.error} />
        </form>
  );

  return (
    <div className="ds-wide">
      <Section title={t('organization.policies')} lead={t('organization.policyEnforcedOnly')}><Read pending={pending} shape={form}>{form}</Read></Section>
      {!canOwner && <div className="ds-sec"><SettingChangeRequest kind="organization" targetId={organizationId} choices={organizationSettingChoices(t, canAdmin)} /></div>}
    </div>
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
    correlated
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

function OrganizationSettings({ organization, namespace, canRename }: { organization: OwnOrganization; namespace?: string; canRename: boolean }) {
  const t = useT();
  const update = useUpdateOrganization();
  const [name, setName] = useState(organization.name);
  const [logo, setLogo] = useState(safeAvatarUrl(organization.logo));

  useEffect(() => {
    setName(organization.name);
    setLogo(safeAvatarUrl(organization.logo));
  }, [organization.name, organization.logo]);
  const changed = name.trim() !== organization.name || logo !== (organization.logo ?? '');

  return (
    <>
      <Section title={t('organization.settings')} lead={<>{t('organization.addressLine', { address: `${location.host}/${organization.slug}` })}{canRename && <> · {t('organization.addressChangeBelow')}</>}</>}>
        <form
          className="ds-form"
          onSubmit={(event) => {
            event.preventDefault();
            const patch: { name?: string; logo?: string } = {};
            if (name.trim() !== organization.name) patch.name = name.trim();
            if (logo !== (organization.logo ?? '')) patch.logo = logo;
            if (Object.keys(patch).length > 0) update.mutate({ organizationId: organization.id, patch });
          }}
        >
          <PictureUpload label={t('organization.uploadLogo')} chosen={Boolean(logo)} disabled={update.isPending} onPick={setLogo} onRemove={() => setLogo('')}>
            <AvatarSpace size="l" name={name || organization.name} logo={logo} />
          </PictureUpload>
          <Field label={t('organization.displayName')}>{(control) => <input {...control} className="ds-input" value={name} onChange={(event) => setName(event.target.value)} maxLength={128} />}</Field>
          <SaveBar dirty={changed} saving={update.isPending} disabled={!name.trim()} />
          <ErrorText error={update.error} />
        </form>
      </Section>
      <Section title="GitHub" lead={t('organization.githubHint')}><GitHubConnectionsLink namespace={namespace} /></Section>
    </>
  );
}
