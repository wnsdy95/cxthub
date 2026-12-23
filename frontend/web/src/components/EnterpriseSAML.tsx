import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import type { SAMLInput, SAMLView, SAMLSigningInput } from '../federation';
import { useAskToVerifyAgain, useSsoAtStake } from './EnterpriseAccessPolicy';
import { ConnectionState } from './EnterpriseConnectionState';
import { Check, CopyField, Details, Field, Section, useLeaveGuard } from './Form';
import { useAsk } from './Sheet';
import { ErrorText, useDateFormat } from './SpaceParts';
import { Read, Said } from './Skeleton';

/** What the section holds while it is only a shape. */
const UNREAD: SAMLView = {
 available: true, configured: true, linked: false, entity_id: '', acs: '', connection: { enterprise_id: '', domain: '', issuer: 'https://id.acme.example', revision: '', certificate: '' },
 signing_certificate: { fingerprint: '0'.repeat(64), not_before: '', not_after: '2026-12-22T09:12:00Z', status: 'valid' },
};

export function EnterpriseSAML({ id, owner }: { id: string; owner: boolean }) {
 const t = useT(); const qc = useQueryClient(); const key = ['enterpriseSAML', id];
 const query = useQuery({ queryKey: key, queryFn: () => api.samlView(id) });
 const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['enterpriseOIDC', id] }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })]);
 const verify = useMutation({ mutationFn: () => api.samlAuthorize(id), onSuccess: ({ url }) => window.location.assign(url) });
 const disable = useMutation({ mutationFn: (revision: string) => api.samlDisable(id, revision), ...trackedOutcome('enterprise_setting_changed', { setting: 'saml', action: 'disabled' }, refresh) });
 const [ask, sheet] = useAsk(); const { atStake } = useSsoAtStake(id, owner);
 const view = query.data; const error = query.error || verify.error || disable.error;
 return <Section title={t('enterpriseSAML.title')}><div className="ds-stack ds-wide">
  <ErrorText error={error} />
  {view && !view.available && <p className="ds-soft">{t('enterpriseIdentity.unavailable')}</p>}
  <Read pending={query.isPending} shape={body(UNREAD)}>{view?.available && body(view)}</Read>
  {sheet}
 </div></Section>;

 function body(view: SAMLView) { return <>
   <ConnectionState issuer={view.configured ? view.connection?.issuer : undefined} verifiedUntil={view.verified_until} />
   {(view.configured || view.connection) && <div className="ds-row">
    {view.configured && <button type="button" className="ds-btn ds-btn-1" disabled={verify.isPending} onClick={() => verify.mutate()}>{t('enterpriseSAML.verify')}</button>}
    {view.configured && <a className="ds-btn" href={view.entity_id} target="_blank" rel="noreferrer">{t('enterpriseSAML.download')}</a>}
    {owner && view.connection && <button type="button" className="ds-btn" disabled={disable.isPending} onClick={() => ask({ text: t(atStake ? 'enterpriseIdentity.disableConfirmSso' : 'enterpriseIdentity.disableConfirm'), action: t('enterpriseIdentity.disable'), run: () => disable.mutate(view.connection!.revision) })}>{t('enterpriseIdentity.disable')}</button>}
   </div>}
   {owner && <>
    {view.connection && <SAMLSigning key={`signing:${view.connection.revision}`} id={id} view={view} onSaved={refresh} />}
    <SAMLEditor key={`editor:${view.connection?.revision ?? 'new'}`} id={id} view={view} onSaved={refresh} />
   </>}
  </>; }
}
function SAMLSigning({ id, view, onSaved }: { id: string; view: SAMLView; onSaved: () => Promise<unknown> }) {
 const t = useT(); const [confirmed, setConfirmed] = useState(false); const { dateTime } = useDateFormat();
 const c = view.connection!; const r = c.rotation;
 const [ask, sheet] = useAsk(); const { atStake } = useSsoAtStake(id, true); const [again, againSheet] = useAskToVerifyAgain(id, 'connection');
 const change = useMutation({ mutationFn: (action: SAMLSigningInput['action']) => api.samlSigning(id, { action, revision: c.revision, trust_confirmed: confirmed }),
  ...trackedOutcome('enterprise_setting_changed', (action: SAMLSigningInput['action']) => (action === 'cancel' ? null : { setting: 'saml', action: 'configured' }), onSaved) });
 // Another key that signs ends every verification of the connection. Preparing one, or cancelling that, does not: the key in use stays.
 const run = (action: SAMLSigningInput['action'], label: string) => (action === 'prepare' || action === 'cancel' ? change.mutate(action) : again(label, () => change.mutate(action)));
 const button = (action: SAMLSigningInput['action'], label: string, blocked = false, act = () => run(action, label)) => <button type="button" className="ds-btn" disabled={change.isPending || blocked} onClick={act}>{label}</button>;
 return <section className="ds-stack ds-wide" aria-label={t('enterpriseSAML.signing')}>
  <h3>{t('enterpriseSAML.signing')}</h3>
  {(view.signing_certificate || view.alternate_certificate) && <dl className="ds-dl">
   {view.signing_certificate && <><dt>{t('enterpriseSAML.current')}</dt><dd><Said>{t(`enterpriseSAML.${view.signing_certificate.status}`)} · <time dateTime={view.signing_certificate.not_after}>{dateTime(view.signing_certificate.not_after)}</time></Said><br /><code><Said>{view.signing_certificate.fingerprint}</Said></code></dd></>}
   {view.alternate_certificate && <><dt>{r?.state === 'prepared' ? t('enterpriseSAML.upcoming') : t('enterpriseSAML.previous')}</dt><dd><time dateTime={view.alternate_certificate.not_after}>{dateTime(view.alternate_certificate.not_after)}</time><br /><code>{view.alternate_certificate.fingerprint}</code></dd></>}
  </dl>}
  <ErrorText error={change.error} />
  {!r && <p>{button('prepare', t('enterpriseSAML.prepare'))}</p>}
  {r?.state === 'prepared' && <>
   <p className="ds-small ds-read">{t('enterpriseSAML.preparedNote')}</p>
   <Check label={t('enterpriseSAML.confirmTrust')} checked={confirmed} disabled={change.isPending} onChange={e => setConfirmed(e.target.checked)} />
   <div className="ds-row">{button('activate', t('enterpriseSAML.activate'), !confirmed)}{button('cancel', t('enterpriseSAML.cancel'))}</div>
  </>}
  {r?.state === 'active' && <>
   <p className="ds-small ds-read">{r.verified_at ? t('enterpriseSAML.roundtrip') : t('enterpriseSAML.testRequired')}</p>
   <div className="ds-row">{button('rollback', t('enterpriseSAML.rollback'))}{button('retire', t('enterpriseSAML.retire'), !r.verified_at, () => ask({ text: t(atStake ? 'enterpriseSAML.retireConfirmSso' : 'enterpriseSAML.retireConfirm'), action: t('enterpriseSAML.retire'), keep: t('enterpriseSAML.retireKeep'), run: () => change.mutate('retire') }))}</div>
  </>}
  {sheet}{againSheet}
 </section>;
}
function SAMLEditor({ id, view, onSaved }: { id: string; view: SAMLView; onSaved: () => Promise<unknown> }) {
 const t = useT();
 const [form, setForm] = useState<SAMLInput>({ domain: view.connection?.domain ?? '', metadata: '', revision: view.connection?.revision ?? '' });
 const save = useMutation({ mutationFn: () => api.samlConfigure(id, form), ...trackedOutcome('enterprise_setting_changed', { setting: 'saml', action: 'configured' }), onSuccess: async () => { setForm(f => ({ ...f, metadata: '' })); await onSaved(); } });
 const [again, againSheet] = useAskToVerifyAgain(id, 'connection');
 const leaving = useLeaveGuard(form.metadata !== '' || form.domain !== (view.connection?.domain ?? ''));
 return <details className="ds-stack-details"><summary>{t('enterpriseSAML.configure')}</summary><form className="ds-form" onSubmit={e => { e.preventDefault(); if (view.connection) again(t('enterpriseIdentity.save'), () => save.mutate()); else save.mutate(); }}>
  <p className="ds-small ds-read">{t('enterpriseSAML.setup')}</p>
  <Details title={t('enterpriseSAML.details')}><p>{t('enterpriseSAML.detailsProvider')}</p><p>{t('enterpriseSAML.detailsTrust')}</p></Details>
  <CopyField label={t('enterpriseSAML.entity')} value={view.entity_id} />
  <CopyField label={t('enterpriseSAML.acs')} value={view.acs} />
  <Field label={t('enterpriseIdentity.domain')}>{control => <input {...control} className="ds-input" required maxLength={253} value={form.domain} spellCheck={false} disabled={save.isPending} onChange={e => setForm({ ...form, domain: e.target.value })} />}</Field>
  <Field label={t('enterpriseSAML.metadata')}>{control => <textarea {...control} className="ds-input ds-mono" required rows={8} maxLength={262144} value={form.metadata} spellCheck={false} disabled={save.isPending} onChange={e => setForm({ ...form, metadata: e.target.value })} />}</Field>
  <button className="ds-btn ds-btn-1" disabled={save.isPending} aria-busy={save.isPending || undefined}>{t('enterpriseIdentity.save')}</button>
  <ErrorText error={save.error} />
  {leaving}{againSheet}
 </form></details>;
}
