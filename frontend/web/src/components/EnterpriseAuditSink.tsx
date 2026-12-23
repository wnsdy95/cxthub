import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { auditSinkHeaderValueNeeded, auditSinkPending, auditSinkReason, type AuditSinkView } from '../enterpriseAuditSink';
import { CopyField, Details, Field, Note, SecretInput, Section, useLeaveGuard } from './Form';
import { useAsk } from './Sheet';
import { ShownOnce } from './ShownOnce';
import { ErrorText, useDateFormat } from './SpaceParts';
import { Read } from './Skeleton';

/**
 * Delivery of the enterprise's audit log to an HTTPS endpoint. Owners change it;
 * admins see how it goes. The endpoint's URL is never shown, only its origin (and to
 * owners a masked hint); an empty URL keeps it. The signing key is shown once, in
 * component memory only.
 */
export function EnterpriseAuditSink({ id, owner }: { id: string; owner: boolean }) {
 const t = useT(); const qc = useQueryClient(); const { dateTime } = useDateFormat();
 const key = ['enterpriseAuditSink', id];
 const view = useQuery({ queryKey: key, queryFn: () => api.enterpriseAuditSink(id) });
 const [draft, setDraft] = useState<{ url: string; header_name: string; header_value: string } | null>(null);
 const [secret, setSecret] = useState('');
 const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })]);
 const data = view.data;
 const form = draft ?? { url: '', header_name: data?.header_name ?? '', header_value: '' };
 const save = useMutation({
  mutationFn: (rotate: boolean) => api.configureEnterpriseAuditSink(id, { ...form, url: form.url.trim(), rotate_secret: rotate, revision: data?.revision ?? '' }),
  onSuccess: (saved) => { setSecret(saved.signing_secret ?? ''); setDraft(null); qc.setQueryData<AuditSinkView>(key, { ...saved, signing_secret: undefined }); },
  ...trackedOutcome('enterprise_setting_changed', { setting: 'audit_sink', action: 'configured' }, refresh),
 });
 const remove = useMutation({ mutationFn: () => api.removeEnterpriseAuditSink(id, data?.revision ?? ''), onSuccess: () => { setSecret(''); setDraft(null); }, ...trackedOutcome('enterprise_setting_changed', { setting: 'audit_sink', action: 'removed' }, refresh) });
 const test = useMutation({ mutationFn: () => api.testEnterpriseAuditSink(id), ...trackedOutcome('enterprise_setting_changed', { setting: 'audit_sink', action: 'tested' }, refresh) });
 const busy = save.isPending || remove.isPending || test.isPending;
 // The stored header value is sent only to the origin it was saved for.
 const headerNeeded = auditSinkHeaderValueNeeded(data, form);
 const edit = (patch: Partial<typeof form>) => {
  const next = { ...form, ...patch };
  // A value typed for another host or header is cleared when the rule changes.
  setDraft(auditSinkHeaderValueNeeded(data, next) !== auditSinkHeaderValueNeeded(data, form) && auditSinkHeaderValueNeeded(data, next) === 'host' ? { ...next, header_value: '' } : next);
 };
 const error = save.error || remove.error || test.error || view.error;
 const [ask, sheet] = useAsk();
 const leaving = useLeaveGuard(Boolean(form.url || form.header_value) || form.header_name !== (data?.header_name ?? ''));
 if (data && !data.available) return <Section anchor="audit-delivery" title={t('enterpriseAuditSink.title')}><p className="ds-soft">{t('enterpriseAuditSink.unavailable')}</p></Section>;
 const endpoint = data?.configured ? `${data.origin ?? ''}${data.url_hint ?? ''}` : '';
 const state = data?.state ?? 'ok';
 const editor = owner && <form className="ds-form" onSubmit={(event) => { event.preventDefault(); save.mutate(false); }}>
   <Field label={t('enterpriseAuditSink.url')} hint={data?.configured ? t('enterpriseAuditSink.urlKept', { endpoint }) : undefined}>{control => <input {...control} className="ds-input" type="url" value={form.url} onChange={(event) => edit({ url: event.target.value })} required={!data?.configured} maxLength={2048} placeholder="https://" autoComplete="off" disabled={busy} />}</Field>
   <Field label={t('enterpriseAuditSink.headerName')}>{control => <input {...control} className="ds-input" value={form.header_name} onChange={(event) => edit({ header_name: event.target.value })} maxLength={64} placeholder="Authorization" disabled={busy} />}</Field>
   <Field label={t('enterpriseAuditSink.headerValue')} hint={headerNeeded === 'host' ? t('enterpriseAuditSink.headerAgain') : headerNeeded === 'name' ? t('enterpriseAuditSink.headerRenamed') : data?.configured && data.header_name ? t('enterpriseAuditSink.headerKept') : undefined}>{control => <SecretInput {...control} name={t('enterpriseAuditSink.headerValue')} value={form.header_value} onChange={(event) => edit({ header_value: event.target.value })} maxLength={4096} required={headerNeeded !== ''} disabled={busy} />}</Field>
   <div className="ds-row">
    <button className="ds-btn ds-btn-1" disabled={busy || (!data?.configured && !form.url.trim()) || (headerNeeded !== '' && !form.header_value)}>
     {t(data?.state === 'suspended' ? 'enterpriseAuditSink.resume' : data?.configured ? 'enterpriseAuditSink.save' : 'enterpriseAuditSink.create')}
    </button>
    {data?.configured && <>
     <button type="button" className="ds-btn" disabled={busy} onClick={() => test.mutate()}>{t('enterpriseAuditSink.test')}</button>
     <button type="button" className="ds-btn" disabled={busy} onClick={() => ask({ text: t('enterpriseAuditSink.rotateConfirm'), action: t('enterpriseAuditSink.rotate'), keep: t('enterpriseAuditSink.rotateKeep'), run: () => save.mutate(true) })}>{t('enterpriseAuditSink.rotate')}</button>
     <button type="button" className="ds-btn" disabled={busy} onClick={() => ask({ text: t('enterpriseAuditSink.removeConfirm'), action: t('enterpriseAuditSink.remove'), keep: t('enterpriseAuditSink.removeKeep'), run: () => remove.mutate() })}>{t('enterpriseAuditSink.remove')}</button>
    </>}
   </div>
  </form>;
 return <Section anchor="audit-delivery" title={t('enterpriseAuditSink.title')} lead={t('enterpriseAuditSink.note')} className="enterprise-audit-sink"><div className="ds-stack ds-wide">
  <Details title={t('enterpriseAuditSink.details')}><p>{t('enterpriseAuditSink.detailsFormat')}</p><p>{t('enterpriseAuditSink.detailsSignature')}</p><p>{t('enterpriseAuditSink.detailsStorage')}</p></Details>
  <Read pending={view.isPending} shape={editor}>
  {data?.state === 'suspended' && <Note level="bad" word={t('common.warningWord')} role="status">
   <p>{t('enterpriseAuditSink.suspended', { since: data.failing_since ? dateTime(data.failing_since) : '\u2014' })}{owner ? ` ${t('enterpriseAuditSink.suspendedResume')}` : ''}</p>
  </Note>}
  {data?.configured && <div className="ds-stack ds-stack-s ds-wide">
   <p className="ds-row"><span className={`ds-b${state === 'ok' ? ' ds-b-ok' : state === 'suspended' ? ' ds-b-bad' : ' ds-b-warn'}`}>{t(`enterpriseAuditSink.state_${state}`)}</span> <span>{t('enterpriseAuditSink.pending', { count: data.pending, shown: auditSinkPending(data) })}</span></p>
   <dl className="ds-dl">
    <dt>{t('enterpriseAuditSink.endpoint')}</dt><dd><code>{endpoint}</code>{data.header_name ? <> · {data.header_name}</> : null}</dd>
    {data.last_delivered_at && <><dt>{t('enterpriseAuditSink.lastDelivered')}</dt><dd><time dateTime={data.last_delivered_at}>{dateTime(data.last_delivered_at)}</time></dd></>}
    {data.failing_since && data.state === 'failing' && <><dt>{t('enterpriseAuditSink.failingSince')}</dt><dd><time dateTime={data.failing_since}>{dateTime(data.failing_since)}</time></dd></>}
    {data.next_attempt && data.state !== 'ok' && data.state !== 'suspended' && <><dt>{t('enterpriseAuditSink.nextAttempt')}</dt><dd><time dateTime={data.next_attempt}>{dateTime(data.next_attempt)}</time></dd></>}
    {data.previous_key_until && <><dt>{t('enterpriseAuditSink.previousKey')}</dt><dd><time dateTime={data.previous_key_until}>{dateTime(data.previous_key_until)}</time></dd></>}
   </dl>
   {data.last_error && <p className="ds-err">{t('enterpriseAuditSink.lastError', { reason: auditSinkReason(t, data.last_error, data.last_status) })}</p>}
  </div>}
  {secret && <ShownOnce title={t('enterpriseAuditSink.secret')} note={t('enterpriseAuditSink.secretOnce')} done={t('enterpriseAuditSink.secretSaved')} onDone={() => setSecret('')}><CopyField label={t('enterpriseAuditSink.secret')} value={secret} /></ShownOnce>}
  {editor}
  </Read>
  {test.data && <p className={test.data.delivered ? 'ds-soft' : 'ds-err'} role="status">
   {test.data.delivered ? t('enterpriseAuditSink.testDelivered', { status: String(test.data.status ?? '') }) : t('enterpriseAuditSink.testFailed', { reason: auditSinkReason(t, test.data.error, test.data.status) })}
  </p>}
  <ErrorText error={error} />
  {sheet}{leaving}
 </div></Section>;
}

/**
 * The suspended sink, on every tab of the enterprise but Settings (which says it
 * itself), for its owners and admins: delivery stopped a week ago and nothing is
 * queued until an owner saves the sink.
 */
export function EnterpriseAuditSinkBanner({ id, onOpen }: { id: string; onOpen: () => void }) {
 const t = useT(); const { dateTime } = useDateFormat();
 const view = useQuery({ queryKey: ['enterpriseAuditSink', id], queryFn: () => api.enterpriseAuditSink(id) });
 const data = view.data;
 if (data?.state !== 'suspended') return null;
 return <Note level="bad" word={t('common.warningWord')} role="status">
  <p>{t('enterpriseAuditSink.suspended', { since: data.failing_since ? dateTime(data.failing_since) : '\u2014' })}</p>
  <p><button type="button" className="ds-btn ds-btn-s" onClick={onOpen}>{t('enterpriseAuditSink.openSettings')}</button></p>
 </Note>;
}
