import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type EnterpriseAccessRefusal } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { useUiStore } from '../store';
import type { EnterpriseAccessPolicyInput, EnterpriseAccessPolicyView } from '../federation';
import { AppLink } from './AppLink';
import { ErrorText, useDateFormat } from './SpaceParts';

/** Values typed one per line, trimmed, without empty lines or repeats; the server compares them exactly. */
export function acceptedValues(text: string): string[] {
 const out: string[] = [];
 for (const line of text.split('\n')) {
  const value = line.trim();
  if (value && !out.includes(value)) out.push(value);
 }
 return out;
}

/** Require SSO (and Require MFA) for the repositories of the Enterprise's organizations. Owners change it; admins read it. */
export function EnterpriseAccessPolicy({ id, owner }: { id: string; owner: boolean }) {
 const t = useT();
 const key = ['enterpriseAccessPolicy', id];
 const query = useQuery({ queryKey: key, queryFn: () => api.enterpriseAccessPolicy(id) });
 const view = query.data;
 return <section className="management-policy enterprise-identity enterprise-access" aria-label={t('enterpriseAccess.title')}>
  <h2>{t('enterpriseAccess.title')}</h2>
  <p className="hint">{t('enterpriseAccess.note')}</p>
  <ErrorText error={query.error} />
  {query.isPending && <p className="hint">{t('common.loading')}</p>}
  {view && !view.available && <p className="hint">{t('enterpriseIdentity.unavailable')}</p>}
  {view?.available && <>
   <p role="status"><strong>{t(view.policy.require_sso ? 'enterpriseAccess.on' : 'enterpriseAccess.off')}</strong></p>
   {owner ? <AccessPolicyEditor key={view.policy.revision} id={id} view={view} /> : <p className="hint">{t('enterpriseAccess.adminNote')}</p>}
  </>}
 </section>;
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
 const submit = () => {
  if (sso && !policy.require_sso && !window.confirm(t('enterpriseAccess.confirmOn'))) return;
  save.mutate(input(sso));
 };
 const verified = view.credential.state === 'verified';
 const evidence = [...(view.evidence_amr ?? []), ...(view.evidence_acr ? [view.evidence_acr] : [])];
 const repairing = !!view.repair_until && new Date(view.repair_until).getTime() > Date.now();
 const busy = save.isPending;
 return <>
  <p className="hint">{!verified ? t('enterpriseAccess.credentialUnverified') : policy.require_mfa && !view.credential_mfa ? t('enterpriseAccess.credentialMfaMissing') : t('enterpriseAccess.credentialVerified')}</p>
  {verified && <p className="hint">{t('enterpriseAccess.evidence')} <code>{evidence.length ? evidence.join(', ') : t('enterpriseAccess.evidenceNone')}</code></p>}
  <p className="hint">{view.recoverable_owners > 0 ? t('enterpriseAccess.recoveryReady', { count: view.recoverable_owners }) : t('enterpriseAccess.recoveryMissing')}</p>
  {repairing && <p className="hint" role="status">{t('enterpriseAccess.repair', { time: dateTime(view.repair_until!) })}</p>}
  <form onSubmit={(e) => { e.preventDefault(); submit(); }}>
   <label><input type="checkbox" checked={sso} onChange={(e) => setSso(e.target.checked)} disabled={busy} /> {t('enterpriseAccess.requireSso')}</label>
   <label><input type="checkbox" checked={sso && mfa} onChange={(e) => setMfa(e.target.checked)} disabled={busy || !sso} /> {t('enterpriseAccess.requireMfa')}</label>
   {sso && mfa && <>
    <p className="hint">{t('enterpriseAccess.mfaNote')}</p>
    <label>{t('enterpriseAccess.amr')}<textarea rows={3} value={amr} onChange={(e) => setAmr(e.target.value)} disabled={busy} spellCheck={false} /></label>
    <label>{t('enterpriseAccess.acr')}<textarea rows={3} value={acr} onChange={(e) => setAcr(e.target.value)} disabled={busy} spellCheck={false} /></label>
   </>}
   <p className="hint">{t('enterpriseAccess.lapseNote')}</p>
   <button disabled={busy || !verified}>{t('enterpriseAccess.save')}</button>
   {policy.require_sso && repairing && !verified && <button type="button" className="ghost" disabled={busy} onClick={() => save.mutate(input(false))}>{t('enterpriseAccess.turnOff')}</button>}
   {save.isSuccess && <span className="hint" role="status"> {t('enterpriseAccess.saved')}</span>}
  </form>
  <ErrorText error={save.error} />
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
 return <div className="err-banner enterprise-access-banner" role="alert">
  <span>{t(refusal.reason === 'mfa' ? 'enterpriseAccess.refusedMFA' : 'enterpriseAccess.refusedSSO', { enterprise: refusal.enterprise })}</span>{' '}
  <AppLink href={refusal.verifyPath} onClick={onDismiss}>{t('enterpriseAccess.verify')}</AppLink>{' '}
  <button type="button" className="ghost mini" onClick={onDismiss}>{t('enterpriseAccess.dismiss')}</button>
 </div>;
}
