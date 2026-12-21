import { EnterpriseGitHubConnections } from './GitHubConnections';
import { EnterpriseDomains } from './EnterpriseDomains';
import { EnterpriseAuditSink, EnterpriseAuditSinkBanner } from './EnterpriseAuditSink';
import { EnterpriseRetention } from './EnterpriseRetention';
import { EnterpriseIdentity } from './EnterpriseIdentity';
import { EnterpriseIPAllowlist } from './EnterpriseIPAllowlist';
import { EnterpriseSCIM } from './EnterpriseSCIM';
import { RenameSpace } from './NamespaceAdministration';
import { DeleteEnterprise } from './DeleteSpace';
import { InvitationManager } from './CollaborationInvitations';
import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useMe, useOrganizations } from '../hooks';
import { useT } from '../i18n';
import { countedRun } from '../telemetry/events';
import { replacePath } from '../route';
import { safeAvatarUrl } from '../urls';
import { auditActionLabel, ENTERPRISE_TABS, enterpriseTabFromSearch, leaveEnterpriseTab, ORGANIZATION_ROLES, spaceRoleLabel, type EnterpriseTab } from '../accountText';
import type { Enterprise, EnterpriseMembership, EnterprisePolicy } from '../types';
import { Logo } from './Logo';
import { avatarColor } from './Avatar';
import { AppLink } from './AppLink';
import { HeaderActions } from './HeaderActions';
import { resizeToDataURL } from './Settings';
import { AuditList, downloadAudit, ErrorText, SpaceNotFound } from './SpaceParts';
import { EnterpriseUsage, JoinRequestForm, JoinRequests, MemberAssignment } from './EnterpriseStructure';


export function EnterpriseProfile({ slug }: { slug: string }) {
 const t = useT(); const me = useMe().data;
 const query = useQuery({ queryKey: ['enterprise', slug], queryFn: () => api.getEnterprise(slug), retry: false });
 return <div className="app"><header className="topbar"><AppLink className="linkish-logo" href={me ? `/${encodeURIComponent(me.username)}` : '/'} aria-label={t('common.home')}><div className="brand sm"><Logo /></div></AppLink><div className="who">{me && <HeaderActions user={me} />}</div></header>
  {query.isLoading ? <div className="loading" role="status">{t('common.loadingLabel')}</div> : query.data ? <EnterpriseBody key={query.data.id} enterprise={query.data} /> : <SpaceNotFound title={t('enterprise.unavailable')} detail={slug} />}
 </div>;
}

function EnterpriseBody({ enterprise }: { enterprise: Enterprise }) {
 const t = useT(); const qc = useQueryClient(); const me = useMe().data;
 const members = useQuery({ queryKey: ['enterpriseMembers', enterprise.id], queryFn: () => api.listEnterpriseMembers(enterprise.id) });
 const organizations = useQuery({ queryKey: ['enterpriseOrganizations', enterprise.id], queryFn: () => api.listEnterpriseOrganizations(enterprise.id) });
 const mine = useOrganizations();
 const role = members.data?.find((member) => member.user_id === me?.id)?.role;
 const canAdmin = role === 'owner' || role === 'admin';
 const [tab, setTab] = useState<EnterpriseTab>(() => enterpriseTabFromSearch(location.search));
 const select = (next: EnterpriseTab) => {
  setTab(next);
  const params = new URLSearchParams(location.search);
  if (next === 'organizations') params.delete('tab'); else params.set('tab', next);
  const query = params.toString();
  replacePath(`${location.pathname}${query ? `?${query}` : ''}`);
 };
 // An administrators' tab named in the address falls back to Organizations for anyone else.
 const leave = leaveEnterpriseTab(tab, { roleLoaded: !members.isPending, canAdmin });
 useEffect(() => {
  if (leave) select('organizations');
  // eslint-disable-next-line react-hooks/exhaustive-deps
 }, [leave]);
 const assignments = useQuery({ queryKey: ['enterpriseAssignments', enterprise.id], queryFn: () => api.listEnterpriseAssignments(enterprise.id), enabled: canAdmin && tab === 'members' });
 // An organization's page opens only for its members: the others are named, not linked.
 const memberOf = useMemo(() => new Set((mine.data ?? []).map((organization) => organization.id)), [mine.data]);
 // The audit log is read a page at a time, newest first; Export saves the pages loaded.
 const audit = useInfiniteQuery({ queryKey: ['enterpriseAudit', enterprise.id, 'pages'], initialPageParam: '', queryFn: ({ pageParam }) => api.enterpriseAuditPage(enterprise.id, pageParam), getNextPageParam: page => page.next_cursor || undefined, enabled: canAdmin && tab === 'audit' });
 const auditEvents = audit.data?.pages.flatMap(page => page.events) ?? [];
 const mutation = useMutation({ mutationFn: (run: () => Promise<unknown>) => run(), onSuccess: async () => { await Promise.all([
  qc.invalidateQueries({ queryKey: ['enterprise', enterprise.slug] }), qc.invalidateQueries({ queryKey: ['enterprises'] }),
  qc.invalidateQueries({ queryKey: ['enterpriseMembers', enterprise.id] }), qc.invalidateQueries({ queryKey: ['enterpriseOrganizations', enterprise.id] }),
  qc.invalidateQueries({ queryKey: ['enterpriseAudit', enterprise.id] }), qc.invalidateQueries({ queryKey: ['organizationEffectivePolicy'] }), qc.invalidateQueries({ queryKey: ['organizations'] }),
 ]); } });
 const busy = mutation.isPending;
 const error = members.error ?? organizations.error ?? mine.error ?? mutation.error;
 const logo = safeAvatarUrl(enterprise.logo);
 const memberLabel = (member: EnterpriseMembership) => member.user?.nickname || member.user?.name || member.user?.username || member.user_id;
 const names = useMemo(() => {
  const known = new Map<string, string>([[enterprise.id, enterprise.name]]);
  for (const member of members.data ?? []) known.set(member.user_id, memberLabel(member));
  for (const organization of organizations.data ?? []) known.set(organization.id, organization.name);
  return known;
 }, [enterprise.id, enterprise.name, members.data, organizations.data]);
 const tabs = ENTERPRISE_TABS.filter((item) => canAdmin || (item !== 'audit' && item !== 'settings'));
 return <div className="profile"><div className="profile-grid">
  <aside className="profile-side">{logo ? <img className="avatar-lg avatar-img organization-logo" src={logo} alt={enterprise.name} /> : <div className="avatar-lg organization-logo" style={{ background: avatarColor(enterprise.slug) }} aria-hidden="true">{enterprise.name.charAt(0).toUpperCase()}</div>}<div className="profile-id"><h1 className="profile-name">{enterprise.name}</h1><div className="profile-handle">{enterprise.slug}</div></div><span className="organization-badge">{t('enterprise.label')}</span></aside>
  <main className="profile-main"><p className="organization-access-note">{t('enterprise.note')}</p>
   <nav className="tabs organization-tabs" aria-label={t('enterprise.tabsAria')}>{tabs.map((item) => <button key={item} type="button" className={`tab${tab === item ? ' on' : ''}`} aria-current={tab === item ? 'page' : undefined} onClick={() => select(item)}>{t(`enterprise.${item}`)}</button>)}</nav>
   {canAdmin && tab !== 'settings' && <EnterpriseAuditSinkBanner id={enterprise.id} onOpen={() => select('settings')} />}
   {tab === 'identity' && <EnterpriseIdentity id={enterprise.id} owner={role === 'owner'} admin={canAdmin} />}
   <ErrorText error={error} />
   {tab === 'organizations' && <section><EnterpriseGitHubConnections id={enterprise.id} />
    {role === 'owner' && <JoinRequestForm enterpriseId={enterprise.id} />}
    {role === 'owner' && <JoinRequests enterpriseId={enterprise.id} />}
    <ul className="management-rows enterprise-organizations">{organizations.data?.map((organization) => <li key={organization.id}>{memberOf.has(organization.id)
     ? <AppLink className="enterprise-organization-link" href={`/${encodeURIComponent(organization.slug)}`}><strong>{organization.name}</strong><small>/{organization.slug}</small></AppLink>
     : <span className="enterprise-organization-link"><strong>{organization.name}</strong><small>/{organization.slug}</small></span>}
     {role === 'owner' && !memberOf.has(organization.id) && (['member', 'owner'] as const).map((as) => <button key={as} className="ghost mini" disabled={busy} onClick={() => { if (confirm(t('enterprise.joinConfirm', { name: organization.name, role: spaceRoleLabel(t, as) }))) mutation.mutate(() => api.joinEnterpriseOrganization(enterprise.id, organization.id, as)); }}>{t(as === 'owner' ? 'enterprise.joinAsOwner' : 'enterprise.joinAsMember')}</button>)}
     {canAdmin && <button className="ghost mini" disabled={busy} onClick={() => { if (confirm(t('enterprise.unlinkConfirm', { name: organization.name }))) mutation.mutate(() => api.unlinkEnterpriseOrganization(enterprise.id, organization.id)); }}>{t('enterprise.unlink')}</button>}</li>)}</ul>
    {role === 'owner' && <p className="hint">{t('enterprise.joinOwnerHint')}</p>}
    {canAdmin && <EnterpriseUsage enterpriseId={enterprise.id} memberOf={memberOf} />}
   </section>}
   {tab === 'members' && <section>
    {canAdmin && <p className="hint">{t('enterprise.assignHint')}</p>}
    <ul className="management-rows">{members.data?.map((member) => <li key={member.user_id}><span>{memberLabel(member)}</span>{canAdmin && <MemberAssignment enterpriseId={enterprise.id} userId={member.user_id} organizations={organizations.data ?? []} assignment={assignments.data?.find((a) => a.user_id === member.user_id)} label={memberLabel(member)} assignable={member.role === 'member' && member.user_id !== me?.id} />}{role === 'owner' || role === 'admin' && member.role === 'member' ? <><select aria-label={`${memberLabel(member)} ${t('dashboard.roleChangeAria')}`} value={member.role} disabled={busy} onChange={(event) => { const value = event.target.value as EnterpriseMembership['role']; mutation.mutate(() => api.setEnterpriseMember(enterprise.id, member.user_id, value)); }}>{(role === 'owner' ? ORGANIZATION_ROLES : ['member'] as const).map((item) => <option key={item} value={item}>{spaceRoleLabel(t, item)}</option>)}</select><button className="ghost mini" disabled={busy} onClick={() => mutation.mutate(() => api.removeEnterpriseMember(enterprise.id, member.user_id))}>{t('common.remove')}</button></> : <span className="role">{spaceRoleLabel(t, member.role)}</span>}</li>)}</ul>
    {canAdmin && <InvitationManager kind="enterprise" spaceId={enterprise.id} owner={role === 'owner'} />}
   </section>}
   {tab === 'policies' && <EnterprisePolicies key={JSON.stringify(enterprise.policy)} value={enterprise.policy} disabled={!canAdmin || busy} onSave={(policy) => mutation.mutate(countedRun('enterprise_setting_changed', { setting: 'policy', action: 'configured' }, () => api.updateEnterprise(enterprise.id, { policy })))} />}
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
   {tab === 'settings' && canAdmin && <><EnterpriseSettings enterprise={enterprise} disabled={busy} onSave={(patch) => mutation.mutate(countedRun('enterprise_setting_changed', { setting: 'profile', action: 'configured' }, () => api.updateEnterprise(enterprise.id, patch)))} /><EnterpriseDomains id={enterprise.id} owner={role === 'owner'} /><EnterpriseAuditSink id={enterprise.id} owner={role === 'owner'} /><EnterpriseRetention id={enterprise.id} owner={role === 'owner'} /><EnterpriseIPAllowlist id={enterprise.id} /><EnterpriseSCIM id={enterprise.id} owner={role === 'owner'} /></>}
   {tab === 'settings' && role === 'owner' && <RenameSpace key={enterprise.slug} kind="enterprise" id={enterprise.id} slug={enterprise.slug} />}
   {tab === 'settings' && canAdmin && <DeleteEnterprise enterprise={enterprise} />}
  </main>
 </div></div>;
}
function EnterprisePolicies({ value, disabled, onSave }: { value: EnterprisePolicy; disabled: boolean; onSave: (value: EnterprisePolicy) => void }) {
 const t = useT(); const [policy, setPolicy] = useState(value);
 return <form className="management-policy" onSubmit={(event) => { event.preventDefault(); onSave(policy); }}><p className="hint">{t('enterprise.policyHint')}</p>
  <label>{t('enterprise.creation')}<select value={policy.repository_creation} disabled={disabled} onChange={(event) => setPolicy({ ...policy, repository_creation: event.target.value as EnterprisePolicy['repository_creation'] })}><option value="admins">{t('enterprise.adminsOnly')}</option><option value="members">{t('enterprise.membersAllowed')}</option></select></label>
  <label><input type="checkbox" checked={policy.allow_public_repositories} disabled={disabled} onChange={(event) => setPolicy({ ...policy, allow_public_repositories: event.target.checked })} />{t('enterprise.public')}</label>
  <label><input type="checkbox" checked={policy.allow_break_glass} disabled={disabled} onChange={(event) => setPolicy({ ...policy, allow_break_glass: event.target.checked })} />{t('enterprise.breakGlass')}</label>
  {!disabled && <button>{t('common.save')}</button>}
 </form>;
}
function EnterpriseSettings({ enterprise, disabled, onSave }: { enterprise: Enterprise; disabled: boolean; onSave: (patch: { name: string; logo: string }) => void }) {
 const t = useT(); const [name, setName] = useState(enterprise.name); const [logo, setLogo] = useState(enterprise.logo ?? ''); const [error, setError] = useState('');
 const submit = (event: FormEvent) => { event.preventDefault(); onSave({ name, logo }); };
 const shown = safeAvatarUrl(logo);
 return <form className="management-policy enterprise-settings-form" onSubmit={submit}>
  <div className="avatar-field">
   <div className="avatar-preview organization-logo" style={shown ? undefined : { background: avatarColor(enterprise.slug) }}>{shown ? <img src={shown} alt={name} /> : <span className="avatar-preview-empty avatar-preview-initial">{(name || enterprise.slug).charAt(0).toUpperCase()}</span>}</div>
   <div className="avatar-actions">
    <label className="file-btn">{t('organization.uploadLogo')}<input type="file" accept="image/png,image/jpeg,image/webp" disabled={disabled} hidden onChange={async (event) => { const file = event.target.files?.[0]; event.target.value = ''; if (!file) return; try { setLogo(await resizeToDataURL(file, t)); setError(''); } catch (error) { setError(error instanceof Error ? error.message : t('settings.imgProcessFail')); } }} /></label>
    {shown && <button type="button" className="ghost mini" disabled={disabled} onClick={() => setLogo('')}>{t('common.remove')}</button>}
   </div>
  </div>
  <label>{t('enterprise.name')}<input value={name} onChange={(event) => setName(event.target.value)} required maxLength={128} disabled={disabled} /></label>
  <button disabled={disabled || !name.trim()}>{t('common.save')}</button>{error && <p className="err" role="alert">{error}</p>}
 </form>;
}
