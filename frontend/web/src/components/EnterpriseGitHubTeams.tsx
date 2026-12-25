// GitHub teams among what groups give access to (EnterpriseGroups): mapping one, what is wrong with reading them,
// who has access through them alone, and who left.
import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { githubAccessEnds, type GitHubSource, type GroupLeaver, type UnprovisionedPerson } from '../enterpriseGroups';
import type { Organization } from '../types';
import { AppLink } from './AppLink';
import { Field, Note, Select } from './Form';
import type { useAsk } from './Sheet';
import { ErrorText, useDateFormat } from './SpaceParts';

const FIRST = 10;

/** The organizations among these that are connected to a GitHub organization, with its teams. */
export function useGitHubTeams(organizations: Organization[], enabled: boolean) {
  const github = useQuery({ queryKey: ['github-connections'], queryFn: api.githubOverview, enabled });
  const connected = organizations.flatMap((organization) => {
    const connection = github.data?.owners.find((each) => each.namespace.id === organization.namespace_id)?.connection;
    return connection?.enabled && connection.installation.kind === 'Organization' ? [{ organization, teams: connection.teams }] : [];
  });
  // Without the GitHub App on this server there is nothing to map.
  return { offered: enabled && github.data?.enabled !== false, loaded: github.isSuccess, reading: github.isLoading, connected, error: github.error };
}

/** Maps a GitHub team, for an owner of both sides: the organization first, because it says which teams there are. */
export function MapGitHubTeam({ id, github, open, ask, onDone }: { id: string; github: ReturnType<typeof useGitHubTeams>; open: boolean; ask: ReturnType<typeof useAsk>[0]; onDone: () => unknown }) {
  const t = useT();
  const { connected } = github;
  const [form, setForm] = useState({ organization: '', github: '', team: '' });
  // Whoever owns one connected organization has nothing to choose there.
  const organization = form.organization || (connected.length === 1 ? connected[0].organization.id : '');
  const chosen = connected.find((each) => each.organization.id === organization);
  const teams = useQuery({ queryKey: ['teams', organization], queryFn: () => api.listTeams(organization), enabled: organization !== '' });
  const create = useMutation({
    mutationFn: () => api.mapGitHubTeam(id, organization, Number(form.github), form.team), onSuccess: () => setForm({ organization: '', github: '', team: '' }),
    ...trackedOutcome('enterprise_setting_changed', { setting: 'groups', action: 'configured' }, onDone),
  });
  const preview = useMutation({
    mutationFn: () => api.previewGitHubTeam(id, organization, Number(form.github), form.team),
    onSuccess: (people) => {
      const name = chosen?.organization.name ?? organization;
      const team = teams.data?.find((each) => each.id === form.team)?.name;
      ask({
        text: [t('enterpriseGroups.mapConfirm', { group: chosen?.teams.find((each) => String(each.id) === form.github)?.name ?? '', target: team ? t('enterpriseGroups.team', { organization: name, team }) : name }),
          t('enterpriseGroups.mapJoining', { count: String(people.joining), members: String(people.members) }),
          people.waiting > 0 && t('enterpriseGroups.githubWaiting', { count: String(people.waiting) }),
          t('enterpriseGroups.githubManages')].filter(Boolean).join(' '),
        action: t('enterpriseGroups.githubMap'), keep: t('common.cancel'), run: () => create.mutate(),
      });
    },
  });
  const busy = create.isPending || preview.isPending;
  return <details className="ds-stack-details" open={open}><summary>{t('enterpriseGroups.githubTitle')}</summary>
    <p className="ds-meta ds-read">{t('enterpriseGroups.githubNote')}</p>
    <ErrorText error={github.error} />
    {github.loaded && connected.length === 0 && <p className="ds-small ds-read">{t('enterpriseGroups.githubNone')} <AppLink href="/connect/github">{t('enterpriseGroups.githubConnect')}</AppLink></p>}
    {connected.length > 0 && <form className="ds-form" aria-label={t('enterpriseGroups.githubTitle')} onSubmit={(event) => { event.preventDefault(); create.reset(); preview.mutate(); }}>
      <Field label={t('enterpriseGroups.organization')} hint={t('enterpriseGroups.githubOrganizationHint')}>{(control) => <Select {...control} required value={organization} disabled={busy} onChange={(event) => setForm({ organization: event.target.value, github: '', team: '' })}>
        <option value="">{t('enterpriseGroups.choose')}</option>{connected.map((each) => <option key={each.organization.id} value={each.organization.id}>{each.organization.name}</option>)}</Select>}</Field>
      <Field label={t('enterpriseGroups.githubTeam')} hint={chosen?.teams.length === 0 && t('enterpriseGroups.githubNoTeams')}>{(control) => <Select {...control} required value={form.github} disabled={busy || !chosen?.teams.length} onChange={(event) => setForm({ ...form, github: event.target.value })}>
        <option value="">{t('enterpriseGroups.choose')}</option>{chosen?.teams.map((team) => <option key={team.id} value={team.id}>{team.name}</option>)}</Select>}</Field>
      <Field label={t('enterpriseGroups.teamField')}>{(control) => <Select {...control} value={form.team} disabled={busy || !teams.data?.length} onChange={(event) => setForm({ ...form, team: event.target.value })}>
        <option value="">{t('enterpriseGroups.noTeam')}</option>{(teams.data ?? []).map((team) => <option key={team.id} value={team.id}>{team.name}</option>)}</Select>}</Field>
      <button className="ds-btn" disabled={busy || !form.github || !organization} aria-busy={busy || undefined}>{t('enterpriseGroups.preview')}</button>
      <ErrorText error={create.error ?? preview.error ?? teams.error} />
    </form>}
  </details>;
}

/** The organizations whose GitHub teams cannot be read: why, and when the access ends or ended. */
export function LostGitHubTeams({ sources, name }: { sources: GitHubSource[]; name: (organization: string) => string }) {
  const t = useT();
  const { dateTime } = useDateFormat();
  return <>{sources.map((source) => {
    const ends = githubAccessEnds(source);
    if (!ends || !source.lost_reason) return null;
    return <Note key={source.organization_id} level={source.ended_at ? 'bad' : 'warn'} word={t('common.noteWord')} role="status">
      <p>{t('enterpriseGroups.lost', { organization: name(source.organization_id), date: dateTime(source.lost_at!) })} {t(`enterpriseGroups.lost_${source.lost_reason}`)}</p>
      <p>{source.ended_at ? t('enterpriseGroups.lostEnded', { date: dateTime(source.ended_at) }) : t('enterpriseGroups.lostEnds', { date: dateTime(ends) })} <AppLink href="/connect/github">{t('enterpriseGroups.githubConnect')}</AppLink></p>
    </Note>;
  })}</>;
}

/** People who have access through GitHub teams only and whom the identity provider has not named. */
export function UnprovisionedPeople({ people, total, name }: { people: UnprovisionedPerson[]; total: number; name: (organization: string) => string }) {
  const t = useT();
  const [all, setAll] = useState(false);
  return <div className="ds-stack ds-wide">
    <h3>{t('enterpriseGroups.unprovisioned', { count: String(total) })}</h3>
    <p className="ds-meta ds-read">{t('enterpriseGroups.unprovisionedNote')}</p>
    <ul className="ds-rows">{(all ? people : people.slice(0, FIRST)).map((person) => <li key={person.user_id}><div>
      <p className="ds-name ds-any">@{person.user?.username ?? person.user_id}</p>
      <p className="ds-meta ds-any">{person.organization_ids.map(name).join(', ')}</p></div></li>)}</ul>
    {!all && people.length > FIRST && <p><button type="button" className="ds-btn" onClick={() => setAll(true)}>{t('enterpriseGroups.allChanges', { count: String(people.length) })}</button></p>}
    {total > people.length && <p className="ds-meta">{t('enterpriseGroups.unprovisionedMore', { shown: String(people.length), total: String(total) })}</p>}
  </div>;
}

/** Who left an organization by themselves: GitHub teams do not bring them back. */
export function Leavers({ leavers, name }: { leavers: GroupLeaver[]; name: (organization: string) => string }) {
  const t = useT();
  const { dateTime } = useDateFormat();
  const [all, setAll] = useState(false);
  return <div className="ds-stack ds-wide">
    <h3>{t('enterpriseGroups.leavers', { count: String(leavers.length) })}</h3>
    <p className="ds-meta ds-read">{t('enterpriseGroups.leaversNote')}</p>
    <ul className="ds-rows">{(all ? leavers : leavers.slice(0, FIRST)).map((leaver) => <li key={`${leaver.organization_id}/${leaver.user_id}`}><div>
      <p className="ds-name ds-any">@{leaver.user?.username ?? leaver.user_id}</p>
      <p className="ds-meta ds-any">{t('enterpriseGroups.leaver', { organization: name(leaver.organization_id) })}{' · '}<time dateTime={leaver.left_at}>{dateTime(leaver.left_at)}</time></p></div></li>)}</ul>
    {!all && leavers.length > FIRST && <p><button type="button" className="ds-btn" onClick={() => setAll(true)}>{t('enterpriseGroups.allChanges', { count: String(leavers.length) })}</button></p>}
  </div>;
}
