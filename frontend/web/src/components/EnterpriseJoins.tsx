// Asking an organization into an enterprise, and answering: on the enterprise's page and on the organization's.
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import type { EnterpriseJoinRequest } from '../types';
import { Field } from './Form';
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
  const { dateTime } = useDateFormat();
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
      <div><p className="ds-name">{label(r)}</p><p className="ds-meta">{r.status === 'pending' ? t('enterprise.requestUntil', { date: dateTime(r.expires_at) }) : t(`enterprise.requestStatus_${r.status}`)}</p></div>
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
