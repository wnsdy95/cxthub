import { EnterpriseGitHubConnections } from './GitHubConnections';
import { EnterpriseDomains } from './EnterpriseDomains';
import { EnterpriseAuditSink, EnterpriseAuditSinkBanner } from './EnterpriseAuditSink';
import { EnterpriseRetention } from './EnterpriseRetention';
import { EnterpriseIdentity } from './EnterpriseIdentity';
import { EnterpriseIPAllowlist } from './EnterpriseIPAllowlist';
import { EnterpriseSCIM } from './EnterpriseSCIM';
import { EnterpriseGroups } from './EnterpriseGroups';
import { RenameSpace } from './NamespaceAdministration';
import { DeleteEnterprise } from './DeleteSpace';
import { InvitationManager } from './CollaborationInvitations';
import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { saidGone } from '../entryErrors';
import { useMe, useOrganizations } from '../hooks';
import { useT } from '../i18n';
import { countedRun } from '../telemetry/events';
import { replacePath } from '../route';
import { useNothingHere } from '../store';
import { safeAvatarUrl } from '../urls';
import { auditActionLabel, ENTERPRISE_TABS, enterpriseTabFromSearch, leaveEnterpriseTab, ORGANIZATION_ROLES, spaceRoleLabel, type EnterpriseTab } from '../accountText';
import type { Enterprise, EnterpriseMembership, EnterprisePolicy } from '../types';
import { AvatarSpace, AvatarSquare } from './Avatar';
import { Check, Field, SaveBar, Section, SectionList, Select } from './Form';
import { PictureUpload } from './PictureUpload';
import { useAsk } from './Sheet';
import { SpacePlan, useSpacePlan } from './SpacePlan';
import { DangerSection, SpaceShell } from './SpaceShell';
import { AppLink } from './AppLink';
import { AuditList, downloadAudit, ErrorText, SpaceNotFound } from './SpaceParts';
import { ADDRESS, ButtonShape, RoleShape, RowsShape } from './Shapes';
import { Count, LoadingNote, Read } from './Skeleton';
import { EnterpriseWaiting } from './EnterpriseFrame';
import { JoinRequestForm, JoinRequests } from './EnterpriseJoins';
import { AssignmentShape, EnterpriseUsage, MemberAssignment } from './EnterpriseStructure';


export function EnterpriseProfile({ slug }: { slug: string }) {
 const t = useT();
 const query = useQuery({ queryKey: ['enterprise', slug], queryFn: () => api.getEnterprise(slug), retry: false });
 useNothingHere(!query.data && saidGone(query.error));
 if (query.isLoading) return <EnterpriseWaiting />;
 return query.data ? <EnterpriseBody key={query.data.id} enterprise={query.data} /> : <SpaceNotFound title={t('enterprise.unavailable')} detail={slug} />;
}

function EnterpriseBody({ enterprise }: { enterprise: Enterprise }) {
 const t = useT(); const qc = useQueryClient(); const me = useMe().data;
 const members = useQuery({ queryKey: ['enterpriseMembers', enterprise.id], queryFn: () => api.listEnterpriseMembers(enterprise.id) });
 const organizations = useQuery({ queryKey: ['enterpriseOrganizations', enterprise.id], queryFn: () => api.listEnterpriseOrganizations(enterprise.id) });
 const mine = useOrganizations();
 // Only an owner may delete the enterprise, so an owner is known before the member list is read.
 const role = members.data ? members.data.find((member) => member.user_id === me?.id)?.role : enterprise.can_delete ? 'owner' : undefined;
 const canAdmin = role === 'owner' || role === 'admin';
 const [tab, setTab] = useState<EnterpriseTab>(() => enterpriseTabFromSearch(location.search));
 const address = (next: EnterpriseTab) => {
  const params = new URLSearchParams(location.search);
  if (next === 'organizations') params.delete('tab'); else params.set('tab', next);
  const query = params.toString();
  return `${location.pathname}${query ? `?${query}` : ''}`;
 };
 const select = (next: EnterpriseTab) => { setTab(next); replacePath(address(next)); };
 // An administrators' tab named in the address falls back to Organizations for anyone else.
 const leave = leaveEnterpriseTab(tab, { roleLoaded: !members.isPending, canAdmin });
 useEffect(() => {
  if (leave) select('organizations');
  // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the tab may not be open; select is a new function in every render.
 }, [leave]);
 const assignments = useQuery({ queryKey: ['enterpriseAssignments', enterprise.id], queryFn: () => api.listEnterpriseAssignments(enterprise.id), enabled: canAdmin && tab === 'members' });
 // To someone who is not a member an organization's page opens only while it has a public repository, which is not
 // known here: the others are named, not linked.
 const memberOf = useMemo(() => new Set((mine.data ?? []).map((organization) => organization.id)), [mine.data]);
 // The audit log is read a page at a time, newest first; Export saves the pages loaded.
 const audit = useInfiniteQuery({ queryKey: ['enterpriseAudit', enterprise.id, 'pages'], initialPageParam: '', queryFn: ({ pageParam }) => api.enterpriseAuditPage(enterprise.id, pageParam), getNextPageParam: page => page.next_cursor || undefined, enabled: canAdmin && tab === 'audit' });
 const auditEvents = audit.data?.pages.flatMap(page => page.events) ?? [];
 const mutation = useMutation({ mutationFn: (run: () => Promise<unknown>) => run(), onSuccess: async () => { await Promise.all([
  qc.invalidateQueries({ queryKey: ['enterprise', enterprise.slug] }), qc.invalidateQueries({ queryKey: ['enterprises'] }),
  qc.invalidateQueries({ queryKey: ['enterpriseMembers', enterprise.id] }), qc.invalidateQueries({ queryKey: ['enterpriseOrganizations', enterprise.id] }),
  qc.invalidateQueries({ queryKey: ['enterpriseAudit', enterprise.id] }), qc.invalidateQueries({ queryKey: ['enterpriseGroups', enterprise.id] }), qc.invalidateQueries({ queryKey: ['organizationEffectivePolicy'] }), qc.invalidateQueries({ queryKey: ['organizations'] }),
 ]); } });
 const busy = mutation.isPending;
 const error = members.error ?? organizations.error ?? mine.error ?? mutation.error;
 const [ask, sheet] = useAsk();
 // People that groups had brought to an organization just removed: they stay there.
 const [stayed, setStayed] = useState<{ name: string; count: number } | null>(null);
 const memberLabel = (member: EnterpriseMembership) => member.user?.nickname || member.user?.name || member.user?.username || member.user_id;
 const names = useMemo(() => {
  const known = new Map<string, string>([[enterprise.id, enterprise.name]]);
  for (const member of members.data ?? []) known.set(member.user_id, memberLabel(member));
  for (const organization of organizations.data ?? []) known.set(organization.id, organization.name);
  return known;
 }, [enterprise.id, enterprise.name, members.data, organizations.data]);
 // The enterprise's only owner: the server keeps them in that place.
 const onlyOwner = (member: EnterpriseMembership) => member.role === 'owner' && (members.data ?? []).filter((each) => each.role === 'owner').length <= 1;
 const canDelete = role === 'owner' || enterprise.can_delete === true;
 // What the section itself reads: without groups it is not on the page.
 const groups = useQuery({ queryKey: ['enterpriseGroups', enterprise.id], queryFn: () => api.enterpriseGroups(enterprise.id), enabled: tab === 'settings' && canAdmin });
 const plan = useSpacePlan({ kind: 'enterprise', id: enterprise.id }, tab === 'settings' && role === 'owner');
 const tabs = ENTERPRISE_TABS.filter((item) => canAdmin || (item !== 'audit' && item !== 'settings'));
 const named = (organization: { name: string; slug: string; id: string }) => <div>{memberOf.has(organization.id)
  ? <AppLink className="ds-name" href={`/${encodeURIComponent(organization.slug)}`}>{organization.name}</AppLink>
  : <p className="ds-name">{organization.name}</p>}<p className="ds-mono ds-soft ds-any">/{organization.slug}</p></div>;
 return <SpaceShell space={enterprise} kind={t('enterprise.label')} role={role && spaceRoleLabel(t, role)} facts={<p className="ds-meta">{t('enterprise.note')}</p>} tab={tab} onTab={select} tabsLabel={t('enterprise.tabsAria')}
  tabs={tabs.map((item) => ({ id: item, label: t(`enterprise.${item}`), href: address(item) }))}>
   {canAdmin && tab !== 'settings' && <EnterpriseAuditSinkBanner id={enterprise.id} onOpen={() => select('settings')} />}
   {tab === 'identity' && <EnterpriseIdentity id={enterprise.id} owner={role === 'owner'} admin={canAdmin} />}
   <ErrorText error={error} />
   {tab === 'organizations' && <>
    <section className="ds-stack ds-wide" aria-labelledby="enterprise-organizations"><h2 id="enterprise-organizations">{t('enterprise.organizations')} {!organizations.isError && <Count of={organizations.data?.length} />}</h2>
    {stayed && <p className="ds-small" role="status">{t('enterprise.unlinkStayed', { name: stayed.name, count: String(stayed.count) })}</p>}
    <Read keep pending={organizations.isPending || members.isPending} shape={<RowsShape name="Acme Labs" lines={[[ADDRESS, '/acme-labs']]} acts={canAdmin && <ButtonShape>{t('enterprise.unlink')}</ButtonShape>} />}>{Boolean(organizations.data?.length) && <ul className="ds-rows enterprise-organizations">{organizations.data!.map((organization) => <li key={organization.id}>{named(organization)}
     <div className="ds-acts">{role === 'owner' && !memberOf.has(organization.id) && (['member', 'owner'] as const).map((as) => <button key={as} type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => ask({ text: t('enterprise.joinConfirm', { name: organization.name, role: spaceRoleLabel(t, as) }), action: t(as === 'owner' ? 'enterprise.joinAsOwner' : 'enterprise.joinAsMember'), keep: t('common.cancel'), run: () => mutation.mutate(() => api.joinEnterpriseOrganization(enterprise.id, organization.id, as)) })}>{t(as === 'owner' ? 'enterprise.joinAsOwner' : 'enterprise.joinAsMember')}<span className="ds-vh"> {organization.name}</span></button>)}
     {canAdmin && <button type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => ask({ text: t('enterprise.unlinkConfirm', { name: organization.name }), action: t('enterprise.unlink'), keep: t('enterprise.unlinkKeep'), run: () => mutation.mutate(async () => { const { group_people_kept: count = 0 } = await api.unlinkEnterpriseOrganization(enterprise.id, organization.id); setStayed(count > 0 ? { name: organization.name, count } : null); }) })}>{t('enterprise.unlink')}<span className="ds-vh"> {organization.name}</span></button>}</div></li>)}</ul>}</Read>
    {role === 'owner' && <p className="ds-meta ds-read">{t('enterprise.joinOwnerHint')}</p>}
    <EnterpriseGitHubConnections id={enterprise.id} />
    </section>
    {role === 'owner' && <JoinRequestForm enterpriseId={enterprise.id} />}
    {role === 'owner' && <JoinRequests enterpriseId={enterprise.id} />}
    {canAdmin && <EnterpriseUsage enterpriseId={enterprise.id} memberOf={memberOf} />}
   </>}
   {tab === 'members' && <>
    <section className="ds-stack ds-wide" aria-labelledby="enterprise-members"><h2 id="enterprise-members">{t('enterprise.members')} {!members.isError && <Count of={members.data?.length} />}</h2>
    {canAdmin && <p className="ds-meta ds-read">{t('enterprise.assignHint')}</p>}
    <Read keep pending={members.isPending} shape={<RowsShape avatar name="Alex Park" acts={enterprise.can_delete ? <><Select small><option>{spaceRoleLabel(t, 'member')}</option></Select><ButtonShape>{t('common.remove')}</ButtonShape></> : <RoleShape />} full={enterprise.can_delete && <AssignmentShape />} />}><ul className="ds-rows">{members.data?.map((member) => <li key={member.user_id}><div className="ds-row"><AvatarSquare size="m" user={member.user ?? { username: member.user_id }} /><div className="ds-row-text"><p className="ds-name">{memberLabel(member)}</p>{role === 'owner' && onlyOwner(member) && <p className="ds-meta" id="enterprise-only-owner">{t('enterprise.lastOwnerRequired')}</p>}</div></div>
     <div className="ds-acts">{role === 'owner' || role === 'admin' && member.role === 'member' ? <><Select small aria-label={`${memberLabel(member)} ${t('dashboard.roleChangeAria')}`} value={member.role} disabled={busy || onlyOwner(member)} aria-describedby={onlyOwner(member) ? 'enterprise-only-owner' : undefined} onChange={(event) => { const value = event.target.value as EnterpriseMembership['role']; mutation.mutate(() => api.setEnterpriseMember(enterprise.id, member.user_id, value)); }}>{(role === 'owner' ? ORGANIZATION_ROLES : ['member'] as const).map((item) => <option key={item} value={item}>{spaceRoleLabel(t, item)}</option>)}</Select><button type="button" className="ds-btn ds-btn-s" disabled={busy || onlyOwner(member)} aria-describedby={onlyOwner(member) ? 'enterprise-only-owner' : undefined} onClick={() => ask({ text: t('enterprise.removeMemberConfirm', { name: memberLabel(member) }), action: t('common.remove'), keep: t('dashboard.removeKeep'), run: () => mutation.mutate(() => api.removeEnterpriseMember(enterprise.id, member.user_id)) })}>{t('common.remove')}<span className="ds-vh"> {memberLabel(member)}</span></button></> : <span className="ds-b">{spaceRoleLabel(t, member.role)}</span>}</div>
     {canAdmin && <MemberAssignment enterpriseId={enterprise.id} userId={member.user_id} organizations={organizations.data ?? []} pending={assignments.isPending} assignment={assignments.data?.find((a) => a.user_id === member.user_id)} label={memberLabel(member)} assignable={member.role === 'member' && member.user_id !== me?.id} />}</li>)}</ul></Read>
    </section>
    {canAdmin && <InvitationManager kind="enterprise" spaceId={enterprise.id} owner={role === 'owner'} />}
   </>}
   {tab === 'policies' && <EnterprisePolicies key={JSON.stringify(enterprise.policy)} value={enterprise.policy} disabled={!canAdmin || busy} canEdit={canAdmin} saving={busy} onSave={(policy) => mutation.mutate(countedRun('enterprise_setting_changed', { setting: 'policy', action: 'configured' }, () => api.updateEnterprise(enterprise.id, { policy })))} />}
   {(tab === 'audit' || tab === 'settings') && !canAdmin && members.isPending && <LoadingNote />}
   {tab === 'audit' && canAdmin && <AuditList
    title={t('enterprise.audit')}
    loading={audit.isLoading}
    error={audit.error}
    onExport={() => downloadAudit('enterprise-audit.jsonl', auditEvents)}
    more={audit.hasNextPage ? { pending: audit.isFetchingNextPage, load: () => void audit.fetchNextPage() } : undefined}
    entries={auditEvents.map((event) => ({
     id: event.id, action: event.action, label: auditActionLabel(t, event.action),
     actor: names.get(event.actor_id) ?? event.actor_id, actorId: event.actor_id,
     target: event.target_id ? names.get(event.target_id) ?? event.target_id : undefined, targetId: event.target_id,
     createdAt: event.created_at,
    }))}
   />}
   {tab === 'settings' && canAdmin && <div className="ds-wide">
    <SectionList sections={[
     ['settings', t('enterprise.settings')], ['domains', t('enterpriseDomains.title')], ['audit-delivery', t('enterpriseAuditSink.title')],
     ['retention', t('enterpriseRetention.title')], ['ip-allowlist', t('enterpriseIPAllowlist.title')], ['scim', t('enterpriseSCIM.title')],
     ...(groups.data?.available === false ? [] : [['groups', t('enterpriseGroups.title')] as const]),
     ...(plan ? [['plan', t('billing.planTitle')] as const] : []),
     ...(canDelete ? [['danger', t('settings.dangerZone')] as const] : []),
    ]} />
    <EnterpriseSettings enterprise={enterprise} disabled={busy} onSave={(patch) => mutation.mutate(countedRun('enterprise_setting_changed', { setting: 'profile', action: 'configured' }, () => api.updateEnterprise(enterprise.id, patch)))} />
    <EnterpriseDomains id={enterprise.id} owner={role === 'owner'} /><EnterpriseAuditSink id={enterprise.id} owner={role === 'owner'} /><EnterpriseRetention id={enterprise.id} owner={role === 'owner'} /><EnterpriseIPAllowlist id={enterprise.id} /><EnterpriseSCIM id={enterprise.id} owner={role === 'owner'} /><EnterpriseGroups id={enterprise.id} owner={role === 'owner'} organizations={organizations.data ?? []} reading={organizations.isPending} />
    {plan && <SpacePlan space={plan} />}
    {canDelete && <DangerSection>
     {role === 'owner' && <RenameSpace key={enterprise.slug} kind="enterprise" id={enterprise.id} slug={enterprise.slug} />}
     <DeleteEnterprise enterprise={enterprise} />
    </DangerSection>}
   </div>}
   {sheet}
 </SpaceShell>;
}
function EnterprisePolicies({ value, disabled, canEdit, saving, onSave }: { value: EnterprisePolicy; disabled: boolean; canEdit: boolean; saving: boolean; onSave: (value: EnterprisePolicy) => void }) {
 const t = useT(); const [policy, setPolicy] = useState(value);
 const changed = policy.repository_creation !== value.repository_creation || policy.allow_public_repositories !== value.allow_public_repositories || policy.allow_break_glass !== value.allow_break_glass;
 return <Section title={t('enterprise.policies')} lead={t('enterprise.policyHint')}><form className="ds-form" onSubmit={(event) => { event.preventDefault(); onSave(policy); }}>
  <Field label={t('enterprise.creation')}>{control => <Select {...control} value={policy.repository_creation} disabled={disabled} onChange={(event) => setPolicy({ ...policy, repository_creation: event.target.value as EnterprisePolicy['repository_creation'] })}><option value="admins">{t('enterprise.adminsOnly')}</option><option value="members">{t('enterprise.membersAllowed')}</option></Select>}</Field>
  <Check label={t('enterprise.public')} checked={policy.allow_public_repositories} disabled={disabled} onChange={(event) => setPolicy({ ...policy, allow_public_repositories: event.target.checked })} />
  <Check label={t('enterprise.breakGlass')} checked={policy.allow_break_glass} disabled={disabled} onChange={(event) => setPolicy({ ...policy, allow_break_glass: event.target.checked })} />
  {canEdit && <SaveBar dirty={changed} saving={saving} />}
 </form></Section>;
}
function EnterpriseSettings({ enterprise, disabled, onSave }: { enterprise: Enterprise; disabled: boolean; onSave: (patch: { name: string; logo: string }) => void }) {
 const t = useT(); const [name, setName] = useState(enterprise.name); const [logo, setLogo] = useState(enterprise.logo ?? '');
 const submit = (event: FormEvent) => { event.preventDefault(); onSave({ name, logo }); };
 return <Section anchor="settings" title={t('enterprise.settings')}><form className="ds-form enterprise-settings-form" onSubmit={submit}>
  <PictureUpload label={t('organization.uploadLogo')} accept="image/png,image/jpeg,image/webp" chosen={Boolean(safeAvatarUrl(logo))} disabled={disabled} onPick={setLogo} onRemove={() => setLogo('')}>
   <AvatarSpace size="l" name={name || enterprise.slug} logo={logo} />
  </PictureUpload>
  <Field label={t('enterprise.name')}>{control => <input {...control} className="ds-input" value={name} onChange={(event) => setName(event.target.value)} required maxLength={128} disabled={disabled} />}</Field>
  <SaveBar dirty={name !== enterprise.name || logo !== (enterprise.logo ?? '')} saving={disabled} disabled={!name.trim()} />
 </form></Section>;
}
