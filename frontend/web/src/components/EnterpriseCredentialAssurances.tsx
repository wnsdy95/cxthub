import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import type { AssurancePolicy, CredentialApprovalInput, CredentialAssurancesView } from '../federation';
import { useAskToVerifyAgain } from './EnterpriseAccessPolicy';
import { Field, Note, Section } from './Form';
import { ErrorText, useDateFormat } from './SpaceParts';
import { Read, Said } from './Skeleton';

/** What the section holds while it is only a shape. */
const UNREAD: CredentialAssurancesView = {
 available: true, policy: { enterprise_id: '', revision: '', max_age_hours: 8 }, browser_proof: { protocol: 'oidc', connection_revision: '', policy_revision: '' },
 credentials: ['1', '2', '3'].map((id) => ({ id, kind: 'cli', label: 'Laptop', hint: '9f2c', created_at: '2026-12-22T09:12:00Z', expires_at: '2026-12-22T09:12:00Z', state: 'unapproved' })),
};

export function EnterpriseCredentialAssurances({ id, owner }: { id: string; owner: boolean }) {
 const t = useT(); const qc = useQueryClient(); const key = ['credentialAssurances', id]; const { dateTime } = useDateFormat();
 const query = useQuery({ queryKey: key, queryFn: () => api.credentialAssurances(id) });
 const refresh = () => Promise.all([
  qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] }),
  qc.invalidateQueries({ queryKey: ['enterpriseOIDC', id] }), qc.invalidateQueries({ queryKey: ['enterpriseSAML', id] }),
 ]);
 const approve = useMutation({ mutationFn: ({ target, proof }: { target: string; proof: CredentialApprovalInput }) => api.approveCredential(id, target, proof), ...trackedOutcome('enterprise_setting_changed', { setting: 'credential_assurance', action: 'approved' }, refresh) });
 const revoke = useMutation({ mutationFn: (target: string) => api.revokeCredentialAssurance(id, target), ...trackedOutcome('enterprise_setting_changed', { setting: 'credential_assurance', action: 'revoked' }, refresh) });
 const data = query.data; const error = query.error || approve.error || revoke.error;
 // Refresh at the next displayed deadline, not on a polling loop. Server
 // commands still recheck every condition; the timer only keeps labels current.
 useEffect(() => {
  const deadlines = [data?.approval_available_until, ...(data?.credentials ?? []).flatMap(c => [c.expires_at, c.state === 'approved' ? c.verified_until : undefined])]
   .filter((d): d is string => Boolean(d)).map(d => new Date(d).getTime()).filter(d => d > Date.now());
  if (!deadlines.length) return;
  const timer = window.setTimeout(() => { void qc.invalidateQueries({ queryKey: ['credentialAssurances', id] }); }, Math.min(2_147_483_647, Math.max(1, Math.min(...deadlines) - Date.now() + 100)));
  return () => window.clearTimeout(timer);
 }, [data, qc, id]);
 return <Section title={t('credentialAssurance.title')} lead={t('credentialAssurance.note')}><div className="ds-stack ds-wide">
  <ErrorText error={error} />
  {data && !data.available && <p className="ds-soft">{t('enterpriseIdentity.unavailable')}</p>}
  <Read pending={query.isPending} shape={body(UNREAD)}>{data?.available && body(data)}</Read>
 </div></Section>;

 function body(data: CredentialAssurancesView) { return <>
   {data.browser_proof ? <p className="ds-soft"><Said>{t('credentialAssurance.ready')}</Said></p> : <Note level="warn" word={t('common.noteWord')}><p>{t('credentialAssurance.verifyFirst')}</p></Note>}
   <p><button type="button" className="ds-btn ds-btn-s" disabled={query.isFetching} onClick={() => { void refresh(); }}>{t('credentialAssurance.refresh')}</button></p>
   {data.credentials.length === 0 && <p className="ds-soft">{t('credentialAssurance.empty')}</p>}
   {data.credentials.length > 0 && <ul className="ds-rows">{data.credentials.map(c => { const name = `${c.kind.toUpperCase()} · ${c.label || t('credentialAssurance.unnamed')}${c.hint ? ` · …${c.hint}` : ''}`; return <li key={c.id} title={c.id} data-credential={c.id}>
    <div><p className="ds-row"><span className="ds-name"><Said>{name}</Said></span><span className={`ds-b${c.state === 'approved' ? ' ds-b-ok' : c.state === 'revoked' ? ' ds-b-bad' : ''}`}>{t(`credentialAssurance.${c.state}`)}</span></p>
     {c.verified_until && <p className="ds-meta">{t('credentialAssurance.until')} <time dateTime={c.verified_until}>{dateTime(c.verified_until)}</time></p>}
     <p className="ds-meta"><Said>{t('credentialAssurance.created')} <time dateTime={c.created_at}>{dateTime(c.created_at)}</time> · {t('credentialAssurance.expires')} <time dateTime={c.expires_at}>{dateTime(c.expires_at)}</time></Said></p>
    </div>
    <div className="ds-acts">
     <button type="button" className="ds-btn ds-btn-s" disabled={!data.browser_proof || approve.isPending || revoke.isPending} onClick={() => { if (data.browser_proof) approve.mutate({ target: c.id, proof: data.browser_proof }); }}>{t(c.state === 'approved' ? 'credentialAssurance.renew' : 'credentialAssurance.approve')}<span className="ds-vh"> {name}</span></button>
     {c.state !== 'unapproved' && c.state !== 'revoked' && <button type="button" className="ds-btn ds-btn-s" disabled={approve.isPending || revoke.isPending} onClick={() => revoke.mutate(c.id)}>{t('credentialAssurance.revoke')}<span className="ds-vh"> {name}</span></button>}
    </div>
   </li>; })}</ul>}
   {data.policy && (owner ? <AssurancePolicyEditor key={data.policy.revision} id={id} policy={data.policy} onSaved={refresh} /> : <p className="ds-soft">{t('credentialAssurance.duration')}: <Said>{data.policy.max_age_hours}h</Said></p>)}
  </>; }
}

function AssurancePolicyEditor({ id, policy, onSaved }: { id: string; policy: AssurancePolicy; onSaved: () => Promise<unknown> }) {
 const t = useT(); const [hours, setHours] = useState(policy.max_age_hours);
 const save = useMutation({ mutationFn: () => api.assurancePolicy(id, { revision: policy.revision, max_age_hours: hours }), ...trackedOutcome('enterprise_setting_changed', { setting: 'credential_assurance', action: 'configured' }, onSaved) });
 const [again, againSheet] = useAskToVerifyAgain(id, 'any');
 return <details className="ds-stack-details"><summary>{t('credentialAssurance.duration')}</summary>
  <form className="ds-form" onSubmit={e => { e.preventDefault(); again(t('credentialAssurance.save'), () => save.mutate()); }}>
   <Field label={t('credentialAssurance.hours')} hint={t('credentialAssurance.policyNote')}>{control => <input {...control} className="ds-input" type="number" min={1} max={24} step={1} value={hours} required onChange={e => setHours(Number(e.target.value))} disabled={save.isPending} />}</Field>
   <button className="ds-btn ds-btn-1" disabled={save.isPending || hours === policy.max_age_hours}>{t('credentialAssurance.save')}</button>
   <ErrorText error={save.error} />
   {againSheet}
  </form>
 </details>;
}
