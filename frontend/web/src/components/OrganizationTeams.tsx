import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useOrganizationMembers, useOrganizationRepositories } from '../hooks';
import { useT } from '../i18n';
import { ROLES, type Role } from '../roles';
import type { Team, TeamMembership } from '../types';
import { repositoryRoleLabel } from '../accountText';
import { Field, Select } from './Form';
import { useAsk } from './Sheet';
import { ErrorText } from './SpaceParts';
import { ADDRESS, ButtonShape, RoleShape, RowsShape } from './Shapes';
import { Read } from './Skeleton';
import { countedRun, trackedOutcome } from '../telemetry/events';

export function OrganizationTeams({ organizationId, canCreate }: { organizationId: string; canCreate: boolean }) {
 const t = useT();
 const qc = useQueryClient();
 const teams = useQuery({ queryKey: ['teams', organizationId], queryFn: () => api.listTeams(organizationId) });
 const [selected, setSelected] = useState('');
 const team = teams.data?.find((item) => item.id === selected) ?? teams.data?.[0];
 const teamId = team?.id ?? '';
 const people = useOrganizationMembers(organizationId);
 const repositories = useOrganizationRepositories(organizationId);
 const members = useQuery({ queryKey: ['teamMembers', organizationId, teamId], queryFn: () => api.listTeamMembers(organizationId, teamId), enabled: Boolean(teamId) });
 const grants = useQuery({ queryKey: ['teamRepositories', organizationId, teamId], queryFn: () => api.listTeamRepositories(organizationId, teamId), enabled: Boolean(teamId) });
 const [name, setName] = useState('');
 const [slug, setSlug] = useState('');
 const [description, setDescription] = useState('');
 const [person, setPerson] = useState('');
 const [memberRole, setMemberRole] = useState<TeamMembership['role']>('member');
 const [repositoryId, setRepositoryId] = useState('');
 const [grantRole, setGrantRole] = useState<Role>('member');
 useEffect(() => { setPerson(''); setRepositoryId(''); }, [teamId]);
 const mutation = useMutation({ mutationFn: (run: () => Promise<unknown>) => run(), onSuccess: async () => {
  await Promise.all([
   qc.invalidateQueries({ queryKey: ['teams', organizationId] }),
   qc.invalidateQueries({ queryKey: ['teamMembers', organizationId] }),
   qc.invalidateQueries({ queryKey: ['teamRepositories', organizationId] }),
   qc.invalidateQueries({ queryKey: ['repositories'] }),
   qc.invalidateQueries({ queryKey: ['organization-repositories', organizationId] }),
  ]);
 } });
 const error = teams.error ?? people.error ?? repositories.error ?? members.error ?? grants.error ?? mutation.error;
 const busy = mutation.isPending;
 const personLabel = (id: string) => {
  const user = people.data?.find((item) => item.user_id === id)?.user;
  return user?.nickname || user?.name || user?.username || id;
 };
 const [ask, sheet] = useAsk();
 const roleOptions = <><option value="member">{t('teams.member')}</option><option value="maintainer">{t('teams.maintainer')}</option></>;
 const remove = (what: string, run: () => void) => <button type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => ask({ text: t('teams.removeConfirm', { name: what }), action: t('common.remove'), keep: t('teams.removeKeep'), run })}>{t('common.remove')}<span className="ds-vh"> {what}</span></button>;
 return <div className="ds-stack ds-stack-l ds-wide">
  <div className="ds-stack ds-wide"><h2>{t('teams.title')}</h2>
  <p className="ds-meta ds-read">{t('teams.note')}</p>
  <ErrorText error={error} />
  <Read keep pending={teams.isLoading} shape={<RowsShape name="Platform" lines={[[ADDRESS, 'platform']]} acts={<ButtonShape>{t('common.show')}</ButtonShape>} />}>{teams.data?.length === 0 ? <p className="ds-soft">{t('teams.empty')}</p> :
   <ul className="ds-rows" aria-label={t('teams.title')}>
    {teams.data?.map((item) => <li key={item.id}><div><p className="ds-name">{item.name}</p><p className="ds-mono ds-soft ds-any">{item.slug}</p></div>
     <div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" aria-pressed={teamId === item.id} onClick={() => setSelected(item.id)}>{t('common.show')}<span className="ds-vh"> {item.name}</span></button></div></li>)}
   </ul>}</Read>
  {canCreate && <details className="ds-stack-details"><summary>{t('teams.create')}</summary><form className="ds-form" onSubmit={(event) => {
   event.preventDefault(); mutation.mutate(countedRun('team_changed', { action: 'created' }, async () => { const created = await api.createTeam(organizationId, name, slug, description); setSelected(created.id); setName(''); setSlug(''); setDescription(''); }));
  }}>
   <Field label={t('teams.name')}>{control => <input {...control} className="ds-input" value={name} onChange={(event) => setName(event.target.value)} required maxLength={100} />}</Field>
   <Field label={t('teams.slug')}>{control => <input {...control} className="ds-input" value={slug} onChange={(event) => setSlug(event.target.value)} placeholder="backend" maxLength={64} />}</Field>
   <Field label={t('teams.description')}>{control => <input {...control} className="ds-input" value={description} onChange={(event) => setDescription(event.target.value)} maxLength={1000} />}</Field>
   <button className="ds-btn ds-btn-1" disabled={busy || !name.trim()}>{t('teams.create')}</button>
  </form></details>}
  </div>
  {team && <section className="ds-stack ds-stack-l ds-wide" aria-labelledby="team-name">
    <div className="ds-stack ds-wide">
    <div className="ds-row ds-row-end"><h2 id="team-name">{team.name}</h2>{team.can_delete && <button type="button" className="ds-btn" disabled={busy} onClick={() => ask({ text: t('teams.deleteConfirm', { name: team.name }), action: t('teams.delete'), keep: t('teams.deleteKeep'), run: () => mutation.mutate(countedRun('team_changed', { action: 'deleted' }, () => api.deleteTeam(organizationId, teamId))) })}>{t('teams.delete')}</button>}</div>
    {team.description && <p className="ds-read">{team.description}</p>}
    {team.can_manage && <TeamProfileEditor key={team.id} organizationId={organizationId} team={team} />}
    </div>
    <section className="ds-stack ds-wide" aria-labelledby="team-members"><h3 id="team-members">{t('teams.members')}</h3>
     {team.can_manage && <form className="ds-form" onSubmit={(event) => { event.preventDefault(); mutation.mutate(countedRun('team_changed', { action: 'member_added' }, () => api.setTeamMember(organizationId, teamId, person, memberRole))); }}>
      <Field label={t('teams.chooseMember')}>{control => <Select {...control} value={person} onChange={(event) => setPerson(event.target.value)} required><option value="">{t('teams.chooseMember')}</option>{people.data?.filter((item) => !members.data?.some((member) => member.user_id === item.user_id)).map((item) => <option key={item.user_id} value={item.user_id}>{personLabel(item.user_id)}</option>)}</Select>}</Field>
      <Field label={t('teams.role')} narrow>{control => <Select {...control} value={memberRole} onChange={(event) => setMemberRole(event.target.value as TeamMembership['role'])}>{roleOptions}</Select>}</Field>
      <button className="ds-btn" disabled={busy || !person}>{t('teams.addMember')}</button>
     </form>}
     <Read keep pending={members.isPending || people.isPending} shape={<RowsShape name="Alex Park" acts={<>{team.can_manage ? <Select small>{roleOptions}</Select> : <RoleShape />}{team.can_manage && <ButtonShape>{t('common.remove')}</ButtonShape>}</>} />}>{Boolean(members.data?.length) && <ul className="ds-rows">{members.data!.map((member) => { const label = personLabel(member.user_id); return <li key={member.user_id}><p className="ds-row"><span className="ds-name">{label}</span>{member.source === 'github' && <span className="ds-b" title={t('teams.syncedFromGitHub')}>GitHub</span>}</p><div className="ds-acts">{team.can_manage ? <Select small aria-label={`${label} ${t('dashboard.roleChangeAria')}`} value={member.role} disabled={busy} onChange={(event) => { const role = event.target.value as TeamMembership['role']; mutation.mutate(countedRun('team_changed', { action: 'updated' }, () => api.setTeamMember(organizationId, teamId, member.user_id, role))); }}>{roleOptions}</Select> : <span className="ds-b">{t(member.role === 'maintainer' ? 'teams.maintainer' : 'teams.member')}</span>}{team.can_manage && member.source !== 'github' && remove(label, () => mutation.mutate(countedRun('team_changed', { action: 'member_removed' }, () => api.removeTeamMember(organizationId, teamId, member.user_id))))}</div></li>; })}</ul>}</Read>
    </section>
    <section className="ds-stack ds-wide" aria-labelledby="team-repositories"><h3 id="team-repositories">{t('teams.repository')}</h3>
     {team.can_manage && <form className="ds-form" onSubmit={(event) => { event.preventDefault(); mutation.mutate(countedRun('team_changed', { action: 'updated' }, () => api.setTeamRepository(organizationId, teamId, repositoryId, grantRole))); }}>
      <Field label={t('teams.chooseRepository')}>{control => <Select {...control} value={repositoryId} onChange={(event) => setRepositoryId(event.target.value)} required><option value="">{t('teams.chooseRepository')}</option>{repositories.data?.filter((item) => item.effective_role === 'owner').map((item) => <option key={item.id} value={item.id}>{item.owner_username}/{item.slug}</option>)}</Select>}</Field>
      <Field label={t('teams.role')} narrow>{control => <Select {...control} value={grantRole} onChange={(event) => setGrantRole(event.target.value as Role)}>{ROLES.map((role) => <option key={role} value={role}>{repositoryRoleLabel(t, role)}</option>)}</Select>}</Field>
      <button className="ds-btn" disabled={busy || !repositoryId}>{t('teams.grant')}</button>
     </form>}
     <Read pending={grants.isPending || repositories.isPending} shape={<RowsShape name="acme-labs/ledger-core" acts={<><RoleShape />{team.can_manage && <ButtonShape>{t('common.remove')}</ButtonShape>}</>} />}>{Boolean(grants.data?.length) && <ul className="ds-rows">{grants.data!.map((grant) => {
      const repository = repositories.data?.find((item) => item.id === grant.repository_id);
      const label = repository ? `${repository.owner_username}/${repository.slug}` : grant.repository_id;
      return <li key={grant.repository_id}><p className="ds-mono ds-any">{label}</p><div className="ds-acts"><span className="ds-b">{repositoryRoleLabel(t, grant.role)}</span>{team.can_manage && repository?.effective_role === 'owner' && remove(label, () => mutation.mutate(countedRun('team_changed', { action: 'updated' }, () => api.removeTeamRepository(organizationId, teamId, grant.repository_id))))}</div></li>;
     })}</ul>}</Read>
    </section>
  </section>}
  {sheet}
 </div>;
}

function TeamProfileEditor({ organizationId, team }: { organizationId: string; team: Team }) {
 const t = useT();
 const qc = useQueryClient();
 const [baseline, setBaseline] = useState({ name: team.name, description: team.description ?? '' });
 const [name, setName] = useState(baseline.name);
 const [description, setDescription] = useState(baseline.description);
 const reload = useMutation({ mutationFn: () => qc.fetchQuery({ queryKey: ['teams', organizationId], queryFn: () => api.listTeams(organizationId), staleTime: 0 }), onSuccess: teams => {
  const current = teams.find(item => item.id === team.id);
  if (current) { const next = { name: current.name, description: current.description ?? '' }; setBaseline(next); setName(next.name); setDescription(next.description); save.reset(); }
 } });
 const save = useMutation({
  mutationFn: () => api.updateTeam(organizationId, team.id, baseline, { name, description }),
  ...trackedOutcome('team_changed', { action: 'updated' }),
  onSuccess: async (updated) => {
   const next = { name: updated.name, description: updated.description ?? '' };
   setBaseline(next); setName(next.name); setDescription(next.description);
   await qc.invalidateQueries({ queryKey: ['teams', organizationId] });
  },
 });
 return <details className="ds-stack-details"><summary>{t('teams.edit')}</summary>
  <form className="ds-form" onSubmit={(event) => { event.preventDefault(); save.mutate(); }}>
   <Field label={t('teams.name')}>{control => <input {...control} className="ds-input" value={name} onChange={(event) => setName(event.target.value)} maxLength={100} required />}</Field>
   <Field label={t('teams.description')}>{control => <input {...control} className="ds-input" value={description} onChange={(event) => setDescription(event.target.value)} maxLength={1000} />}</Field>
   <button className="ds-btn ds-btn-1" disabled={save.isPending || !name.trim() || (name === baseline.name && description === baseline.description)}>{t('common.save')}</button>
   {(save.error || reload.error) && <><ErrorText error={reload.error ?? save.error} /><button type="button" className="ds-btn" disabled={save.isPending || reload.isPending} onClick={() => reload.mutate()}>{t('teams.reload')}</button></>}
  </form>
 </details>;
}
