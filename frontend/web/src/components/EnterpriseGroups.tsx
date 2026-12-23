import { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { arriveAt } from '../arrival';
import { useOrganizations } from '../hooks';
import { useT } from '../i18n';
import { spaceRoleLabel } from '../accountText';
import { trackedOutcome } from '../telemetry/events';
import { restoreAll, undoState, type GroupChange, type GroupMapping, type GroupRestored, type GroupStay, type IdentityGroup } from '../enterpriseGroups';
import type { Organization } from '../types';
import { scimActiveTokens } from '../enterpriseSCIM';
import { AskRow } from './AskRow';
import { Leavers, LostGitHubTeams, MapGitHubTeam, UnprovisionedPeople, useGitHubTeams } from './EnterpriseGitHubTeams';
import { Field, Section, Select } from './Form';
import { useAsk } from './Sheet';
import { ErrorText, useDateFormat } from './SpaceParts';
import { ButtonShape, RowsShape } from './Shapes';
import { Line, Read } from './Skeleton';

const CHANGES_FIRST = 10;

/** Where the e-mail about people who lost access leads: the server writes this address too (groupLossMessage). */
const CHANGES_ID = 'group-changes';

/**
 * Brings the reader to the changes once they are loaded, when the address asks for them. The sections above load on
 * their own and push them down meanwhile.
 */
function useArrival(ready: boolean) {
  const place = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    const node = place.current;
    if (!ready || !node || location.hash !== `#${CHANGES_ID}`) return;
    node.focus({ preventScroll: true });
    return arriveAt(node);
  }, [ready]);
  return place;
}

/**
 * What the identity provider's groups, and GitHub teams, give access to. Owners and admins of the enterprise see it. Mapping a group,
 * undoing a change and settling who stayed behind need an owner of the enterprise who also owns the organization.
 */
export function EnterpriseGroups({ id, owner, organizations, reading }: { id: string; owner: boolean; organizations: Organization[]; /** The organizations are still read. */ reading: boolean }) {
  const t = useT();
  const qc = useQueryClient();
  const { dateTime } = useDateFormat();
  const key = ['enterpriseGroups', id];
  const view = useQuery({
    queryKey: key, queryFn: () => api.enterpriseGroups(id),
    // A large change takes effect in steps: follow it until it is done.
    refetchInterval: (query) => (query.state.data?.changes.some((change) => change.pending) ? 5000 : false),
  });
  // Whom the provider has not named matters once there is a provider. The section about SCIM reads the same.
  const scim = useQuery({ queryKey: ['enterpriseSCIM', id], queryFn: () => api.enterpriseSCIM(id) });
  const mine = useOrganizations();
  const owned = useMemo(() => {
    const own = new Set((mine.data ?? []).filter((organization) => organization.effective_role === 'owner').map((organization) => organization.id));
    return organizations.filter((organization) => own.has(organization.id));
  }, [mine.data, organizations]);
  const github = useGitHubTeams(owned, owner && owned.length > 0 && Boolean(view.data?.sources));
  const [ask, sheet] = useAsk();
  const [allChanges, setAllChanges] = useState(false);
  const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })]);
  const removal = useMutation({ mutationFn: (mapping: GroupMapping) => api.removeEnterpriseGroupMapping(id, mapping.id), ...trackedOutcome('enterprise_setting_changed', { setting: 'groups', action: 'removed' }, refresh) });
  const askRemoval = useMutation({
    mutationFn: (of: { group: IdentityGroup; mapping: GroupMapping }) => api.previewEnterpriseGroupRemoval(id, of.mapping.id),
    onSuccess: (preview, { group, mapping }) => ask({
      text: [t('enterpriseGroups.removeConfirm', { group: group.display_name, target: target(mapping) }),
        t('enterpriseGroups.removeLosing', { count: String(preview.losing) }),
        preview.losing_team > 0 && t('enterpriseGroups.removeLosingTeam', { count: String(preview.losing_team) }),
        preview.teams_by_hand > 0 && t('enterpriseGroups.removeByHand', { count: String(preview.teams_by_hand) })].filter(Boolean).join(' '),
      action: t('enterpriseGroups.unmap'), run: () => removal.mutate(mapping),
    }),
  });
  const settle = useMutation({ mutationFn: (of: { stay: GroupStay; action: 'keep' | 'remove' }) => api.settleEnterpriseGroupStay(id, of.stay, of.action), onSettled: refresh });
  // A row says the name of its organization, and has a button for its owner. Which forms there are comes with GitHub, and
  // whether people are missing at the provider with SCIM: one part, which waits for all of them.
  const pending = view.isPending || reading || (owner && mine.isPending) || github.reading || (Boolean(view.data?.unprovisioned?.length) && scim.isPending);
  const data = pending ? undefined : view.data;
  const arrival = useArrival(Boolean(data?.available));
  // The section about SCIM says why there are none.
  if (data && !data.available) return null;
  const names = new Map(organizations.map((organization) => [organization.id, organization.name]));
  const target = (of: { organization_id: string; team_id?: string; team_name?: string }) => {
    const organization = names.get(of.organization_id) ?? of.organization_id;
    return of.team_id ? t('enterpriseGroups.team', { organization, team: of.team_name || of.team_id }) : organization;
  };
  const owns = (organization: string) => owner && owned.some((each) => each.id === organization);
  // Why a row has no button. An admin of the enterprise reads it once, above.
  const whoCan = (organization: string) => owner && mine.isSuccess && !owns(organization)
    && <p className="ds-meta ds-any">{t('enterpriseGroups.otherOwner', { organization: names.get(organization) ?? organization })}</p>;
  const mapped = data?.groups.filter((group) => group.mappings.length > 0) ?? [];
  const provided = data?.groups.filter((group) => group.source !== 'github') ?? [];
  // The forms are folded away, but for a first mapping where there is only one kind to make.
  const first = (github.loaded || !github.offered) && mapped.length === 0;
  const changes = data?.changes ?? [];
  const nameOf = (organization: string) => names.get(organization) ?? organization;
  const busy = removal.isPending || askRemoval.isPending || settle.isPending;
  return <Section anchor="groups" title={t('enterpriseGroups.title')} lead={t('enterpriseGroups.note')} className="enterprise-groups"><div className="ds-stack ds-stack-l ds-wide">
    {pending && <Read pending className="ds-stack ds-stack-l ds-wide" shape={<>
      <div className="ds-stack ds-wide"><h3>{t('enterpriseGroups.mappings')}</h3><p className="ds-meta"><Line>{t('enterpriseGroups.mapped', { count: '3', total: '12' })}</Line></p>
        <RowsShape name={['ds-name ds-any', 'Engineering']} lines={[['ds-meta ds-any', t('enterpriseGroups.gives', { target: 'Acme Labs' })]]} acts={owner && <ButtonShape>{t('enterpriseGroups.unmap')}</ButtonShape>} /></div>
      <div className="ds-stack ds-wide"><h3>{t('enterpriseGroups.changes')}</h3><p className="ds-meta ds-read">{t('enterpriseGroups.changesNote')}</p>
        <RowsShape name="Engineering" lines={['Dec 22, 2026, 9:12 AM']} /></div>
    </>} />}
    <ErrorText error={view.error ?? removal.error ?? askRemoval.error ?? settle.error} />
    {data?.sources && <LostGitHubTeams sources={data.sources} name={nameOf} />}
    {data && <div className="ds-stack ds-wide">
      <h3>{t('enterpriseGroups.mappings')}</h3>
      <p className="ds-meta">{provided.length === 0 ? t('enterpriseGroups.noGroups') : t('enterpriseGroups.mapped', { count: String(provided.filter((group) => group.mappings.length > 0).length), total: String(provided.length) })}</p>
      {mapped.length > 0 && <ul className="ds-rows">{mapped.flatMap((group) => group.mappings.map((mapping) => <li key={mapping.id}>
        <div><p className="ds-row"><span className="ds-name ds-any">{group.display_name}</span>{group.source === 'github' && <span className="ds-b">{t('enterpriseGroups.githubTeam')}</span>}</p><p className="ds-meta ds-any">{t('enterpriseGroups.gives', { target: target(mapping) })}</p>{whoCan(mapping.organization_id)}</div>
        {owns(mapping.organization_id) && <div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => askRemoval.mutate({ group, mapping })}>{t('enterpriseGroups.unmap')}<span className="ds-vh"> {group.display_name}: {target(mapping)}</span></button></div>}
      </li>))}</ul>}
      {!owner && <p className="ds-meta ds-read">{t('enterpriseGroups.ownerOnly')}</p>}
      {owner && (owned.length > 0 ? provided.length > 0 && <MapGroup id={id} open={first && github.connected.length === 0} groups={provided} organizations={owned} ask={ask} onDone={refresh} /> : <p className="ds-meta">{t('enterpriseGroups.ownNone')}</p>)}
      {github.offered && <MapGitHubTeam id={id} github={github} open={first && github.connected.length > 0 && provided.length === 0} ask={ask} onDone={refresh} />}
    </div>}
    {data?.unprovisioned && data.unprovisioned.length > 0 && scimActiveTokens(scim.data) > 0 && <UnprovisionedPeople people={data.unprovisioned} total={data.unprovisioned_total ?? data.unprovisioned.length} name={nameOf} />}
    {data && data.stays.length > 0 && <div className="ds-stack ds-wide">
      <h3>{t('enterpriseGroups.stays', { count: String(data.stays.length) })}</h3>
      <p className="ds-meta ds-read">{t('enterpriseGroups.staysNote')}</p>
      <ul className="ds-rows">{data.stays.map((stay) => {
        const name = `@${stay.user?.username ?? stay.user_id}`;
        const rowKey = `${stay.organization_id}/${stay.team_id ?? ''}/${stay.user_id}`;
        const about = <div><p className="ds-name ds-any">{name}</p>
          <p className="ds-meta ds-any">{t('enterpriseGroups.stayRole', { role: stay.role === 'maintainer' ? t('enterpriseGroups.maintainer') : spaceRoleLabel(t, stay.role as 'owner' | 'admin' | 'member'), target: target(stay) })}{' · '}{stay.group_name ? t('enterpriseGroups.stayLeft', { group: stay.group_name }) : t('enterpriseGroups.stayLeftAny')} <time dateTime={stay.left_at}>{dateTime(stay.left_at)}</time></p>{whoCan(stay.organization_id)}</div>;
        return owns(stay.organization_id)
          ? <AskRow key={rowKey} action={t('common.remove')} name={name} question={t('enterpriseGroups.stayConfirm', { name, target: target(stay) })} busy={busy} onDo={() => settle.mutate({ stay, action: 'remove' })}
            before={<button type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => settle.mutate({ stay, action: 'keep' })}>{t('enterpriseGroups.keep')}<span className="ds-vh"> {name}</span></button>}>{about}</AskRow>
          : <li key={rowKey}>{about}</li>;
      })}</ul>
    </div>}
    {data?.leavers && data.leavers.length > 0 && <Leavers leavers={data.leavers} name={nameOf} />}
    {data && <div className="ds-stack ds-wide" id={CHANGES_ID} role="group" aria-labelledby={`${CHANGES_ID}-title`}>
      <h3 className="ds-focus-quiet" id={`${CHANGES_ID}-title`} ref={arrival} tabIndex={-1}>{t('enterpriseGroups.changes')}</h3>
      <p className="ds-meta ds-read">{t('enterpriseGroups.changesNote')}</p>
      {changes.length === 0 ? <p className="ds-soft">{t('enterpriseGroups.noChanges')}</p>
        : <ul className="ds-rows">{(allChanges ? changes : changes.slice(0, CHANGES_FIRST)).map((change) => <Change key={change.id} id={id} change={change} canUndo={owner && owned.length > 0} onDone={refresh} />)}</ul>}
      {!allChanges && changes.length > CHANGES_FIRST && <p><button type="button" className="ds-btn" onClick={() => setAllChanges(true)}>{t('enterpriseGroups.allChanges', { count: String(changes.length) })}</button></p>}
    </div>}
    {sheet}
  </div></Section>;
}

/** Maps a group: the answer to "who gets access" comes before the question. */
function MapGroup({ id, open, groups, organizations, ask, onDone }: { id: string; open: boolean; groups: IdentityGroup[]; organizations: Organization[]; ask: ReturnType<typeof useAsk>[0]; onDone: () => unknown }) {
  const t = useT();
  // Whoever owns one organization has nothing to choose there.
  const blank = { group: '', organization: organizations.length === 1 ? organizations[0].id : '', team: '' };
  const [form, setForm] = useState(blank);
  const teams = useQuery({ queryKey: ['teams', form.organization], queryFn: () => api.listTeams(form.organization), enabled: form.organization !== '' });
  const create = useMutation({
    mutationFn: () => api.mapEnterpriseGroup(id, form.group, form.organization, form.team), onSuccess: () => setForm(blank),
    ...trackedOutcome('enterprise_setting_changed', { setting: 'groups', action: 'configured' }, onDone),
  });
  const preview = useMutation({
    mutationFn: () => api.previewEnterpriseGroupMapping(id, form.group, form.organization, form.team),
    onSuccess: (people) => {
      const organization = organizations.find((each) => each.id === form.organization)?.name ?? form.organization;
      const team = teams.data?.find((each) => each.id === form.team)?.name;
      ask({
        text: [t('enterpriseGroups.mapConfirm', { group: groups.find((each) => each.id === form.group)?.display_name ?? '', target: team ? t('enterpriseGroups.team', { organization, team }) : organization }),
          t('enterpriseGroups.mapJoining', { count: String(people.joining), members: String(people.members) }),
          people.waiting > 0 && t('enterpriseGroups.mapWaiting', { count: String(people.waiting) }),
          t('enterpriseGroups.mapManages')].filter(Boolean).join(' '),
        action: t('enterpriseGroups.map'), run: () => create.mutate(),
      });
    },
  });
  const busy = create.isPending || preview.isPending;
  return <details className="ds-stack-details" open={open}><summary>{t('enterpriseGroups.mapTitle')}</summary><form className="ds-form" aria-label={t('enterpriseGroups.mapTitle')} onSubmit={(event) => { event.preventDefault(); create.reset(); preview.mutate(); }}>
    <Field label={t('enterpriseGroups.group')}>{(control) => <Select {...control} required value={form.group} disabled={busy} onChange={(event) => setForm({ ...form, group: event.target.value })}>
      <option value="">{t('enterpriseGroups.choose')}</option>{groups.map((group) => <option key={group.id} value={group.id}>{group.display_name}</option>)}</Select>}</Field>
    <Field label={t('enterpriseGroups.organization')} hint={t('enterpriseGroups.organizationHint')}>{(control) => <Select {...control} required value={form.organization} disabled={busy} onChange={(event) => setForm({ ...form, organization: event.target.value, team: '' })}>
      <option value="">{t('enterpriseGroups.choose')}</option>{organizations.map((organization) => <option key={organization.id} value={organization.id}>{organization.name}</option>)}</Select>}</Field>
    <Field label={t('enterpriseGroups.teamField')}>{(control) => <Select {...control} value={form.team} disabled={busy || !teams.data?.length} onChange={(event) => setForm({ ...form, team: event.target.value })}>
      <option value="">{t('enterpriseGroups.noTeam')}</option>{(form.organization ? teams.data ?? [] : []).map((team) => <option key={team.id} value={team.id}>{team.name}</option>)}</Select>}</Field>
    <button className="ds-btn" disabled={busy || !form.group || !form.organization} aria-busy={busy || undefined}>{t('enterpriseGroups.preview')}</button>
    <ErrorText error={create.error ?? preview.error ?? teams.error} />
  </form></details>;
}

/** One change, and its undo: one button that repeats the request until everything is back, and goes on after a reload. */
function Change({ id, change, canUndo, onDone }: { id: string; change: GroupChange; canUndo: boolean; onDone: () => unknown }) {
  const t = useT();
  const { dateTime } = useDateFormat();
  const [step, setStep] = useState<GroupRestored | null>(null);
  const undo = useMutation({ mutationFn: () => restoreAll(() => api.restoreEnterpriseGroupChange(id, change.id), setStep), onMutate: () => setStep(null), onSettled: onDone });
  const state = undoState(change);
  const total = step?.total ?? change.undo_total;
  const left = step?.left ?? change.undo_left;
  const showing = undo.isPending || (state === 'started' && left > 0);
  const result = undo.isSuccess ? undo.data : null;
  const skipped = result ? result.already + result.deactivated + result.gone : 0;
  return <li>
    <div>
      <p className="ds-name ds-any">{change.group_name || t('enterpriseGroups.noGroupName')}</p>
      <p className="ds-meta">{t(`enterpriseGroups.cause_${change.cause}`)}{' · '}<time dateTime={change.created_at}>{dateTime(change.created_at)}</time></p>
      <p className="ds-small">{t('enterpriseGroups.counts', { given: String(change.given), ended: String(change.ended) })}
        {change.pending && <> <span className="ds-b">{t('enterpriseGroups.pending')}</span></>}
        {state === 'done' && <> <span className="ds-b ds-b-ok">{t('enterpriseGroups.undone')}</span></>}</p>
    </div>
    {canUndo && (state === 'ready' || state === 'started') && <div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" disabled={undo.isPending} aria-busy={undo.isPending || undefined} onClick={() => undo.mutate()}>
      {t(undo.isPending ? 'enterpriseGroups.undoing' : state === 'started' ? 'enterpriseGroups.goOn' : 'enterpriseGroups.undo')}<span className="ds-vh"> {change.group_name} {dateTime(change.created_at)}</span></button></div>}
    {(showing || result || undo.error) && <div className="ds-full ds-stack ds-stack-s">
      {showing && total > 0 && <>
        <div className="ds-meter" role="progressbar" aria-label={t('enterpriseGroups.progressLabel')} aria-valuemin={0} aria-valuemax={total} aria-valuenow={total - left}><i style={{ width: `${Math.round(((total - left) / total) * 100)}%` }} /></div>
        <p className="ds-small">{t('enterpriseGroups.progress', { done: String(total - left), total: String(total) })}{!undo.isPending && !result && <> {t('enterpriseGroups.stopped')}</>}</p>
      </>}
      {result && <p className="ds-small" role="status">{t('enterpriseGroups.restored', { organizations: String(result.organizations), teams: String(result.teams) })}
        {skipped > 0 && <> {t('enterpriseGroups.skipped', { count: String(skipped) })}</>}
        {result.not_owned > 0 && <> {t('enterpriseGroups.notOwned', { count: String(result.not_owned) })}</>}</p>}
      <ErrorText error={undo.error} />
    </div>}
  </li>;
}
