import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type EnterpriseAccessRefusal } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { useUiStore } from '../store';
import type { EnterpriseAccessPolicyInput, EnterpriseAccessPolicyView } from '../federation';
import { AppLink } from './AppLink';
import { Check, Field, Note, Section, useLeaveGuard } from './Form';
import { useAsk } from './Sheet';
import { ErrorText, LoadingNote, useDateFormat } from './SpaceParts';

/** Values typed one per line, trimmed, without empty lines or repeats; the server compares them exactly. */
export function acceptedValues(text: string): string[] {
 const out: string[] = [];
 for (const line of text.split('\n')) {
  const value = line.trim();
  if (value && !out.includes(value)) out.push(value);
 }
 return out;
}

/**
 * Whether ending everybody's verification takes their access away: Require SSO is on, or it cannot be told. And whether
 * a saved recovery code is the last one of an owner, undefined when it cannot be told. For a question before an act.
 */
export function useSsoAtStake(id: string, owner: boolean): { atStake: boolean; lastCode?: boolean } {
 const { data, isError } = useQuery({ queryKey: ['enterpriseAccessPolicy', id], queryFn: () => api.enterpriseAccessPolicy(id), enabled: owner });
 if (isError || !data) return { atStake: true };
 return { atStake: data.available && data.policy.require_sso, lastCode: data.recoverable_owners <= 1 };
}

/**
 * For an act of an owner after which everybody has to verify again, with one connection or with any: asks first when that
 * takes their access away, and acts at once when it does not. `button` is what the button says. Draw what it returns: the question.
 */
export function useAskToVerifyAgain(id: string, who: 'connection' | 'any'): [(button: string, run: () => void) => void, ReactNode] {
 const t = useT(); const [ask, sheet] = useAsk(); const { atStake } = useSsoAtStake(id, true);
 return [(button, run) => (atStake ? ask({ text: t(who === 'any' ? 'enterpriseAccess.againAnyConfirm' : 'enterpriseAccess.againConfirm'), action: button, keep: t('enterpriseAccess.againKeep'), run }) : run()), sheet];
}

/** Require SSO (and Require MFA) for the repositories of the Enterprise's organizations. Owners change it; admins read it. */
export function EnterpriseAccessPolicy({ id, owner }: { id: string; owner: boolean }) {
 const t = useT();
 const key = ['enterpriseAccessPolicy', id];
 const query = useQuery({ queryKey: key, queryFn: () => api.enterpriseAccessPolicy(id) });
 const view = query.data;
 return <Section title={t('enterpriseAccess.title')} lead={t('enterpriseAccess.note')} className="enterprise-access"><div className="ds-stack ds-wide">
  <ErrorText error={query.error} />
  {query.isPending && <LoadingNote />}
  {view && !view.available && <p className="ds-soft">{t('enterpriseIdentity.unavailable')}</p>}
  {view?.available && <>
   <p role="status"><span className={`ds-b${view.policy.require_sso ? ' ds-b-ok' : ''}`}>{t(view.policy.require_sso ? 'enterpriseAccess.on' : 'enterpriseAccess.off')}</span></p>
   {owner ? <AccessPolicyEditor key={view.policy.revision} id={id} view={view} /> : <p className="ds-soft">{t('enterpriseAccess.adminNote')}</p>}
  </>}
 </div></Section>;
}

function AccessPolicyEditor({ id, view }: { id: string; view: EnterpriseAccessPolicyView }) {
 const t = useT(); const qc = useQueryClient(); const { dateTime } = useDateFormat();
 const policy = view.policy;
 const [sso, setSso] = useState(policy.require_sso);
 const [mfa, setMfa] = useState(policy.require_mfa);
 const [amr, setAmr] = useState(policy.accepted_amr.join('\n'));
 const [acr, setAcr] = useState(policy.accepted_acr.join('\n'));
 const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: ['enterpriseAccessPolicy', id] }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })]);
 const save = useMutation({ mutationFn: (input: EnterpriseAccessPolicyInput) => api.updateEnterpriseAccessPolicy(id, input), ...trackedOutcome('enterprise_setting_changed', { setting: 'access_policy', action: 'configured' }, refresh) });
 const input = (requireSso: boolean): EnterpriseAccessPolicyInput => ({
  revision: policy.revision, require_sso: requireSso, require_mfa: requireSso && mfa,
  accepted_amr: requireSso && mfa ? acceptedValues(amr) : [], accepted_acr: requireSso && mfa ? acceptedValues(acr) : [],
 });
 const [ask, sheet] = useAsk();
 const submit = () => {
  if (sso && !policy.require_sso) ask({ text: t('enterpriseAccess.confirmOn'), action: t('enterpriseAccess.save'), run: () => save.mutate(input(sso)) });
  else save.mutate(input(sso));
 };
 const leaving = useLeaveGuard(sso !== policy.require_sso || mfa !== policy.require_mfa || amr !== policy.accepted_amr.join('\n') || acr !== policy.accepted_acr.join('\n'));
 const verified = view.credential.state === 'verified';
 const evidence = [...(view.evidence_amr ?? []), ...(view.evidence_acr ? [view.evidence_acr] : [])];
 const repairing = !!view.repair_until && new Date(view.repair_until).getTime() > Date.now();
 const busy = save.isPending;
 // What has to be true first stands above the form, and says whether it is.
 return <>
  <Note level={verified && !(policy.require_mfa && !view.credential_mfa) ? 'info' : 'warn'} word={t('common.noteWord')}>
   <p>{!verified ? t('enterpriseAccess.credentialUnverified') : policy.require_mfa && !view.credential_mfa ? t('enterpriseAccess.credentialMfaMissing') : t('enterpriseAccess.credentialVerified')}</p>
   {verified && <p className="ds-small">{t('enterpriseAccess.evidence')} <code>{evidence.length ? evidence.join(', ') : t('enterpriseAccess.evidenceNone')}</code></p>}
   <p className="ds-small">{view.recoverable_owners > 0 ? t('enterpriseAccess.recoveryReady', { count: view.recoverable_owners }) : t('enterpriseAccess.recoveryMissing')}</p>
  </Note>
  {repairing && <p className="ds-soft" role="status">{t('enterpriseAccess.repair', { time: dateTime(view.repair_until!) })}</p>}
  <form className="ds-form" onSubmit={(e) => { e.preventDefault(); submit(); }}>
   <Check label={t('enterpriseAccess.requireSso')} checked={sso} onChange={(e) => setSso(e.target.checked)} disabled={busy} />
   <Check label={t('enterpriseAccess.requireMfa')} hint={sso && mfa ? t('enterpriseAccess.mfaNote') : undefined} checked={sso && mfa} onChange={(e) => setMfa(e.target.checked)} disabled={busy || !sso} />
   {sso && mfa && <>
    <Field label={t('enterpriseAccess.amr')}>{control => <textarea {...control} className="ds-input ds-mono" rows={3} value={amr} onChange={(e) => setAmr(e.target.value)} disabled={busy} spellCheck={false} />}</Field>
    <Field label={t('enterpriseAccess.acr')}>{control => <textarea {...control} className="ds-input ds-mono" rows={3} value={acr} onChange={(e) => setAcr(e.target.value)} disabled={busy} spellCheck={false} />}</Field>
   </>}
   <p className="ds-meta ds-read">{t('enterpriseAccess.lapseNote')}</p>
   <div className="ds-row">
    <button className="ds-btn ds-btn-1" disabled={busy || !verified} aria-busy={busy || undefined}>{t('enterpriseAccess.save')}</button>
    {policy.require_sso && repairing && !verified && <button type="button" className="ds-btn" disabled={busy} onClick={() => save.mutate(input(false))}>{t('enterpriseAccess.turnOff')}</button>}
    {save.isSuccess && <span className="ds-meta" role="status">{t('enterpriseAccess.saved')}</span>}
   </div>
   <ErrorText error={save.error} />
  </form>
  {sheet}
  {leaving}
 </>;
}

/** Announces the last repository request an Enterprise's Require SSO policy refused, with the page to verify on. */
export function EnterpriseAccessBanner() {
 const refusal = useUiStore((state) => state.enterpriseAccess);
 const dismiss = useUiStore((state) => state.setEnterpriseAccess);
 return refusal ? <EnterpriseAccessNotice refusal={refusal} onDismiss={() => dismiss(null)} /> : null;
}

export function EnterpriseAccessNotice({ refusal, onDismiss }: { refusal: EnterpriseAccessRefusal; onDismiss: () => void }) {
 const t = useT();
 return <Note word={t('common.noAccess')} role="alert" className="enterprise-access-banner">
  <p>{t(refusal.reason === 'mfa' ? 'enterpriseAccess.refusedMFA' : 'enterpriseAccess.refusedSSO', { enterprise: refusal.enterprise })}</p>
  <div className="ds-row"><AppLink className="ds-btn ds-btn-s" href={refusal.verifyPath} onClick={onDismiss}>{t('enterpriseAccess.verify')}</AppLink>
  <button type="button" className="ds-btn ds-btn-s" onClick={onDismiss}>{t('enterpriseAccess.dismiss')}</button></div>
 </Note>;
}
