import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { bytesLabel } from '../billing';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import type { EnterpriseAssignment, Organization } from '../types';
import { AppLink } from './AppLink';
import { Select } from './Form';
import { ADDRESS, RowsShape } from './Shapes';
import { Read } from './Skeleton';
import { ErrorText } from './SpaceParts';

/** Each organization's name, people, repositories and storage, for the enterprise's owners and admins. */
export function EnterpriseUsage({ enterpriseId, memberOf }: { enterpriseId: string; memberOf: Set<string> }) {
  const t = useT();
  const usage = useQuery({ queryKey: ['enterpriseOrganizationUsage', enterpriseId], queryFn: () => api.enterpriseOrganizationUsage(enterpriseId) });
  return <section className="ds-stack ds-wide enterprise-usage" aria-labelledby="enterprise-usage">
    <h3 id="enterprise-usage">{t('enterprise.usage')}</h3>
    <p className="ds-meta ds-read">{t('enterprise.usageHint')}</p>
    <ErrorText error={usage.error} />
    <Read pending={usage.isPending} shape={<RowsShape name="Acme Labs" lines={[[ADDRESS, '/acme-labs']]} meta={`${t('enterprise.usagePeople', { count: 12 })} · ${t('enterprise.usageRepositories', { count: 12 })} · 41 GiB`} />}>{Boolean(usage.data?.length) && <ul className="ds-rows">{usage.data!.map((u) => <li key={u.organization_id}>
      <div>{memberOf.has(u.organization_id)
        ? <AppLink className="ds-name" href={`/${encodeURIComponent(u.slug)}`}>{u.name}</AppLink>
        : <p className="ds-name">{u.name}</p>}<p className="ds-mono ds-soft ds-any">/{u.slug}</p></div>
      <p className="ds-meta">{t('enterprise.usagePeople', { count: u.people })} · {t('enterprise.usageRepositories', { count: u.repositories })} · {bytesLabel(u.current_bytes)}</p>
    </li>)}</ul>}</Read>
  </section>;
}

function Assigned() {
  return <ul className="ds-row ds-sk" aria-hidden="true"><li className="ds-row"><span className="ds-b ds-b-name">Acme Labs</span></li></ul>;
}

/** What stands for a member's organizations in a row whose member is not read either. */
export function AssignmentShape() {
  return <div className="ds-full ds-stack ds-stack-s enterprise-assignment"><Assigned /></div>;
}

/** The organizations one member of an enterprise belongs to, and the enterprise's admins' controls to change that. */
export function MemberAssignment({ enterpriseId, userId, organizations, pending, assignment, label, assignable }: {
  enterpriseId: string; userId: string; organizations: Organization[]; /** The assignments are not read yet. */ pending: boolean; assignment?: EnterpriseAssignment; label: string;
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
    {pending ? <Assigned /> : held.length === 0 ? <p className="ds-meta">{t('enterprise.notAssigned')}</p> : <ul className="ds-row">{held.map((h) => <li key={h.organization_id} className="ds-row">
      <span className="ds-b ds-b-name">{name(h.organization_id)}</span>{assignable && h.role === 'member' && <button type="button" className="ds-btn ds-btn-s" disabled={change.isPending} aria-label={`${t('enterprise.unassign')} ${name(h.organization_id)}`} onClick={() => change.mutate({ organization: h.organization_id, assign: false })}>{t('enterprise.unassign')}</button>}
    </li>)}</ul>}
    {assignable && !pending && open.length > 0 && <div className="ds-row">
      <Select small aria-label={`${label} ${t('enterprise.chooseAssign')}`} value={choice} onChange={(event) => setChoice(event.target.value)}><option value="">{t('enterprise.chooseAssign')}</option>{open.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}</Select>
      <button type="button" className="ds-btn ds-btn-s" disabled={change.isPending || !choice} onClick={() => change.mutate({ organization: choice, assign: true })}>{t('enterprise.assign')}</button>
    </div>}
    <ErrorText error={change.error} />
  </div>;
}
