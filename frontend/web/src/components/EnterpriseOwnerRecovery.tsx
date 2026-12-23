import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import type { PreparedOwnerRecovery } from '../federation';
import { useSsoAtStake } from './EnterpriseAccessPolicy';
import { Field, Note, SecretInput, Section } from './Form';
import { ShownOnce } from './ShownOnce';
import { useAsk } from './Sheet';
import { ErrorText, useDateFormat } from './SpaceParts';
import { Line, Read } from './Skeleton';

export function EnterpriseOwnerRecovery({ id }: { id: string }) {
 const t = useT(); const qc = useQueryClient(); const { dateTime } = useDateFormat();
 const key = ['ownerRecovery', id];
 const query = useQuery({ queryKey: key, queryFn: () => api.ownerRecovery(id) });
 const assessment = useQuery({ queryKey: ['credentialAssessment', id], queryFn: () => api.credentialAssessment(id) });
 const [draft, setDraft] = useState<PreparedOwnerRecovery>();
 const [confirmation, setConfirmation] = useState(''); const [code, setCode] = useState('');
 const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['credentialAssessment', id] }), qc.invalidateQueries({ queryKey: ['enterpriseAccessPolicy', id] }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })]);
 // Secrets stay only in mounted component state; never in query/mutation data,
 // persistent storage, URLs or error text. Commands recheck all displayed state.
 const prepare = useMutation({ gcTime: 0, mutationFn: async () => { const p = await api.prepareOwnerRecovery(id, query.data!.revision); setDraft(p); setConfirmation(''); }, onSettled: refresh });
 const confirm = useMutation({ gcTime: 0, mutationFn: async () => { if (draft) await api.confirmOwnerRecovery(id, draft.revision, confirmation); }, onSuccess: () => { setDraft(undefined); setConfirmation(''); }, ...trackedOutcome('enterprise_setting_changed', { setting: 'owner_recovery', action: 'configured' }, refresh) });
 const revoke = useMutation({ gcTime: 0, mutationFn: () => api.revokeOwnerRecovery(id, query.data!.revision), onSuccess: () => { setDraft(undefined); setConfirmation(''); }, ...trackedOutcome('enterprise_setting_changed', { setting: 'owner_recovery', action: 'revoked' }, refresh) });
 const redeem = useMutation({ gcTime: 0, mutationFn: async () => { const value = code; setCode(''); await api.redeemOwnerRecovery(id, value); }, ...trackedOutcome('enterprise_setting_changed', { setting: 'owner_recovery', action: 'redeemed' }, refresh) });
 const [ask, sheet] = useAsk(); const { atStake, lastCode } = useSsoAtStake(id, true);
 const revokeText = !atStake || lastCode === false ? 'ownerRecovery.revokeConfirm' : lastCode ? 'ownerRecovery.revokeConfirmLast' : 'ownerRecovery.revokeConfirmUnknown';
 const data = query.data; const proof = assessment.data;
 const until = proof?.state === 'verified' && proof.authenticated_at && proof.verified_until ? Math.min(new Date(proof.authenticated_at).getTime() + 600_000, new Date(proof.verified_until).getTime()) : 0;
 const fresh = until > Date.now(); const busy = prepare.isPending || confirm.isPending || revoke.isPending || redeem.isPending;
 useEffect(() => {
  const deadlines = [until, data?.repair_until ? new Date(data.repair_until).getTime() : 0, draft ? new Date(draft.pending_until).getTime() : 0].filter(x => x > Date.now());
  if (!deadlines.length) return;
  const timer = window.setTimeout(() => {
   if (draft && new Date(draft.pending_until).getTime() <= Date.now()) { setDraft(undefined); setConfirmation(''); }
   void qc.invalidateQueries({ queryKey: ['ownerRecovery', id] }); void qc.invalidateQueries({ queryKey: ['credentialAssessment', id] });
  }, Math.max(1, Math.min(...deadlines) - Date.now() + 100));
  return () => window.clearTimeout(timer);
 }, [until, data?.repair_until, draft, qc, id]);
 // Whether this browser was verified just now decides what the section asks first.
 const waiting = query.isPending || (query.data?.available === true && assessment.isPending);
 const error = query.error || prepare.error || confirm.error || revoke.error || redeem.error;
 return <Section title={t('ownerRecovery.title')} lead={t('ownerRecovery.note')} className="owner-recovery"><div className="ds-stack ds-wide">
  <ErrorText error={error} />
  {waiting && <Read pending shape={<>
   <p><Line>{t('ownerRecovery.unprepared')}</Line></p>
   <div className="ds-row"><button type="button" className="ds-btn">{t('ownerRecovery.prepare')}</button><button type="button" className="ds-btn">{t('ownerRecovery.refresh')}</button></div>
   <details className="ds-stack-details"><summary>{t('ownerRecovery.use')}</summary></details>
  </>} />}
  {data && !data.available && <p className="ds-soft">{t('enterpriseIdentity.unavailable')}</p>}
  {data?.available && !waiting && <>
   <p role="status">{t(`ownerRecovery.${data.state}`)}</p>
   {data.repair_until && new Date(data.repair_until).getTime() > Date.now() && <p className="ds-small">{t('ownerRecovery.repairUntil')} <time dateTime={data.repair_until}>{dateTime(data.repair_until)}</time></p>}
   {!fresh && <Note level="warn" word={t('common.noteWord')}><p>{t('ownerRecovery.verifyFirst')}</p></Note>}
   <div className="ds-row">
    <button type="button" className="ds-btn ds-btn-1" disabled={!fresh || busy} onClick={() => prepare.mutate()}>{t(data.ready ? 'ownerRecovery.replace' : 'ownerRecovery.prepare')}</button>
    <button type="button" className="ds-btn" disabled={query.isFetching} onClick={() => { void refresh(); }}>{t('ownerRecovery.refresh')}</button>
    {data.ready && <button type="button" className="ds-btn" disabled={!fresh || busy} onClick={() => ask({ text: t(revokeText), action: t('ownerRecovery.revoke'), keep: t('ownerRecovery.revokeKeep'), run: () => revoke.mutate() })}>{t('ownerRecovery.revoke')}</button>}
    {sheet}
   </div>
   {draft && <ShownOnce title={t('ownerRecovery.savedCode')} note={t('ownerRecovery.saveNote')}>
    <code className="ds-any recovery-code">{draft.code}</code>
    <form className="ds-form" onSubmit={e => { e.preventDefault(); confirm.mutate(); }}>
     <Field label={t('ownerRecovery.confirmCode')}>{control => <SecretInput {...control} name={t('ownerRecovery.confirmCode')} value={confirmation} onChange={e => setConfirmation(e.target.value)} maxLength={128} required disabled={busy} />}</Field>
     <button className="ds-btn ds-btn-1" disabled={busy || !fresh || !confirmation}>{t('ownerRecovery.confirm')}</button>
    </form>
   </ShownOnce>}
   <details className="ds-stack-details"><summary>{t('ownerRecovery.use')}</summary>
    <form className="ds-form" onSubmit={e => { e.preventDefault(); redeem.mutate(); }}>
     <p className="ds-small ds-read">{t('ownerRecovery.useNote')}</p>
     <Field label={t('ownerRecovery.savedCode')}>{control => <SecretInput {...control} name={t('ownerRecovery.savedCode')} value={code} onChange={e => setCode(e.target.value)} maxLength={128} required disabled={busy} />}</Field>
     <button className="ds-btn ds-btn-1" disabled={busy || !code}>{t('ownerRecovery.redeem')}</button>
    </form>
   </details>
  </>}
 </div></Section>;
}
