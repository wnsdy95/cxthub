import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { bytesLabel } from '../billing';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import type { EnterpriseAssignment, EnterpriseJoinRequest, Organization } from '../types';
import { AppLink } from './AppLink';
import { Field, Select } from './Form';
import { ErrorText, useDateFormat } from './SpaceParts';

const JOIN_ACTIONS = { accept: 'accepted', decline: 'declined', cancel: 'cancelled' } as const;

/** The request with this id, from either list: who asked decides the direction. */
function rowsById(data: { incoming?: EnterpriseJoinRequest[]; sent?: EnterpriseJoinRequest[] } | undefined, id: string) {
  return [...(data?.incoming ?? []), ...(data?.sent ?? [])].find((r) => r.id === id);
}

/** The join requests of one enterprise, or of one organization, that the viewer owns a side of. */
export function JoinRequests({ enterpriseId, organizationId }: { enterpriseId?: string; organizationId?: string }) {
  const t = useT();
  const qc = useQueryClient();
  const { date } = useDateFormat();
  const joins = useQuery({ queryKey: ['enterpriseJoins'], queryFn: api.listEnterpriseJoins });
  const answer = useMutation({
    mutationFn: ({ id, action }: { id: string; action: 'accept' | 'decline' | 'cancel' }) => api.answerEnterpriseJoin(id, action),
    ...trackedOutcome('join_request_changed', ({ id, action }: { id: string; action: 'accept' | 'decline' | 'cancel' }) => {
      const asked = rowsById(joins.data, id)?.asked_by;
      return { direction: asked === 'enterprise' ? 'to_organization' : 'to_enterprise', action: JOIN_ACTIONS[action] };
    }),
    onSuccess: async () => {
      await Promise.all([qc.invalidateQueries({ queryKey: ['enterpriseJoins'] }), qc.invalidateQueries({ queryKey: ['enterpriseOrganizations'] }),
        qc.invalidateQueries({ queryKey: ['enterpriseOrganizationUsage'] }), qc.invalidateQueries({ queryKey: ['enterprises'] })]);
    },
  });
  const mine = (r: EnterpriseJoinRequest) => (enterpriseId ? r.enterprise_id === enterpriseId : r.organization_id === organizationId);
  const rows = [...(joins.data?.incoming ?? []), ...(joins.data?.sent ?? [])].filter(mine);
  if (!rows.length && !joins.error) return null;
  const label = (r: EnterpriseJoinRequest) => {
    const fromEnterprise = r.asked_by === 'enterprise';
    if (enterpriseId) return t(fromEnterprise ? 'enterprise.toOrganization' : 'enterprise.fromOrganization', { name: r.organization_name || r.organization_slug });
    return t(fromEnterprise ? 'enterprise.fromEnterprise' : 'enterprise.toEnterprise', { name: r.enterprise_name || r.enterprise_slug });
  };
  return <section className="ds-stack ds-wide enterprise-join-requests" aria-labelledby="enterprise-join-requests">
    <h3 id="enterprise-join-requests">{t('enterprise.requests')}</h3>
    <ErrorText error={joins.error ?? answer.error} />
    {rows.length > 0 && <ul className="ds-rows">{rows.map((r) => <li key={r.id}>
      <div><p className="ds-name">{label(r)}</p><p className="ds-meta">{r.status === 'pending' ? t('enterprise.requestUntil', { date: date(r.expires_at) }) : t(`enterprise.requestStatus_${r.status}`)}</p></div>
      <div className="ds-acts">
        {r.can_answer && <><button type="button" className="ds-btn ds-btn-1 ds-btn-s" disabled={answer.isPending} onClick={() => answer.mutate({ id: r.id, action: 'accept' })}>{t('enterprise.accept')}</button>
          <button type="button" className="ds-btn ds-btn-s" disabled={answer.isPending} onClick={() => answer.mutate({ id: r.id, action: 'decline' })}>{t('enterprise.decline')}</button></>}
        {r.can_cancel && <button type="button" className="ds-btn ds-btn-s" disabled={answer.isPending} onClick={() => answer.mutate({ id: r.id, action: 'cancel' })}>{t('enterprise.cancelRequest')}</button>}
      </div>
    </li>)}</ul>}
  </section>;
}

/** A form that asks the other side by its slug: an organization (from an enterprise) or an enterprise (from an organization). */
export function JoinRequestForm({ enterpriseId, organizationId }: { enterpriseId?: string; organizationId?: string }) {
  const t = useT();
  const qc = useQueryClient();
  const [slug, setSlug] = useState('');
  const ask = useMutation({
    mutationFn: () => (enterpriseId ? api.requestOrganizationJoin(enterpriseId, slug.trim()) : api.requestEnterpriseJoin(organizationId!, slug.trim())),
    ...trackedOutcome('join_request_changed', { direction: enterpriseId ? 'to_organization' : 'to_enterprise', action: 'requested' }),
    onSuccess: async () => {
      setSlug('');
      await Promise.all([qc.invalidateQueries({ queryKey: ['enterpriseJoins'] }), qc.invalidateQueries({ queryKey: ['enterpriseOrganizations'] }),
        qc.invalidateQueries({ queryKey: ['enterpriseOrganizationUsage'] }), qc.invalidateQueries({ queryKey: ['enterprises'] })]);
    },
  });
  const field = enterpriseId ? t('enterprise.organizationSlug') : t('enterprise.enterpriseSlug');
  return <form className="ds-stack ds-wide enterprise-join-form" onSubmit={(event) => { event.preventDefault(); if (slug.trim()) ask.mutate(); }}>
    <Field label={field} hint={enterpriseId ? t('enterprise.inviteHint') : undefined}>{(control) => <div className="ds-with-btn">
      <input {...control} className="ds-input" value={slug} onChange={(event) => setSlug(event.target.value)} required maxLength={64} spellCheck={false} />
      <button className="ds-btn" disabled={ask.isPending || !slug.trim()}>{t('enterprise.link')}</button>
    </div>}</Field>
    <ErrorText error={ask.error} />
  </form>;
}

/** Each organization's name, people, repositories and storage, for the enterprise's owners and admins. */
export function EnterpriseUsage({ enterpriseId, memberOf }: { enterpriseId: string; memberOf: Set<string> }) {
  const t = useT();
  const usage = useQuery({ queryKey: ['enterpriseOrganizationUsage', enterpriseId], queryFn: () => api.enterpriseOrganizationUsage(enterpriseId) });
  return <section className="ds-stack ds-wide enterprise-usage" aria-labelledby="enterprise-usage">
    <h3 id="enterprise-usage">{t('enterprise.usage')}</h3>
    <p className="ds-meta ds-read">{t('enterprise.usageHint')}</p>
    <ErrorText error={usage.error} />
    {Boolean(usage.data?.length) && <ul className="ds-rows">{usage.data!.map((u) => <li key={u.organization_id}>
      <div>{memberOf.has(u.organization_id)
        ? <AppLink className="ds-name" href={`/${encodeURIComponent(u.slug)}`}>{u.name}</AppLink>
        : <p className="ds-name">{u.name}</p>}<p className="ds-mono ds-soft ds-any">/{u.slug}</p></div>
      <p className="ds-meta">{t('enterprise.usagePeople', { count: u.people })} · {t('enterprise.usageRepositories', { count: u.repositories })} · {bytesLabel(u.current_bytes)}</p>
    </li>)}</ul>}
  </section>;
}

/** The organizations one member of an enterprise belongs to, and the enterprise's admins' controls to change that. */
export function MemberAssignment({ enterpriseId, userId, organizations, assignment, label, assignable }: {
  enterpriseId: string; userId: string; organizations: Organization[]; assignment?: EnterpriseAssignment; label: string;
  /** Only the enterprise's ordinary members, never the viewer, are assigned: the others are only shown. */
  assignable: boolean;
}) {
  const t = useT();
  const qc = useQueryClient();
  const [choice, setChoice] = useState('');
  const change = useMutation({
    mutationFn: ({ organization, assign }: { organization: string; assign: boolean }) => api.assignEnterpriseMember(enterpriseId, organization, userId, assign),
    ...trackedOutcome('member_changed', ({ assign }: { organization: string; assign: boolean }) => ({ scope: 'enterprise', action: assign ? 'assigned' : 'unassigned' })),
    onSuccess: async () => {
      setChoice('');
      await Promise.all([qc.invalidateQueries({ queryKey: ['enterpriseAssignments', enterpriseId] }), qc.invalidateQueries({ queryKey: ['enterpriseOrganizationUsage', enterpriseId] })]);
    },
  });
  const held = assignment?.organizations ?? [];
  const name = (id: string) => organizations.find((o) => o.id === id)?.name ?? id;
  const open = organizations.filter((o) => !held.some((h) => h.organization_id === o.id));
  return <div className="ds-full ds-stack ds-stack-s enterprise-assignment" role="group" aria-label={`${label} ${t('enterprise.assigned')}`}>
    {held.length === 0 ? <p className="ds-meta">{t('enterprise.notAssigned')}</p> : <ul className="ds-row">{held.map((h) => <li key={h.organization_id} className="ds-row">
      <span className="ds-b">{name(h.organization_id)}</span>{assignable && h.role === 'member' && <button type="button" className="ds-btn ds-btn-s" disabled={change.isPending} aria-label={`${t('enterprise.unassign')} ${name(h.organization_id)}`} onClick={() => change.mutate({ organization: h.organization_id, assign: false })}>{t('enterprise.unassign')}</button>}
    </li>)}</ul>}
    {assignable && open.length > 0 && <div className="ds-row">
      <Select small aria-label={`${label} ${t('enterprise.chooseAssign')}`} value={choice} onChange={(event) => setChoice(event.target.value)}><option value="">{t('enterprise.chooseAssign')}</option>{open.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}</Select>
      <button type="button" className="ds-btn ds-btn-s" disabled={change.isPending || !choice} onClick={() => change.mutate({ organization: choice, assign: true })}>{t('enterprise.assign')}</button>
    </div>}
    <ErrorText error={change.error} />
  </div>;
}
