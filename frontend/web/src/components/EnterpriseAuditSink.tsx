import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { auditSinkHeaderValueNeeded, auditSinkPending, type AuditSinkView } from '../enterpriseAuditSink';
import { useDateFormat } from './SpaceParts';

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
 if (data && !data.available) return <section className="management-policy" aria-label={t('enterpriseAuditSink.title')}>
  <h2>{t('enterpriseAuditSink.title')}</h2><p className="hint">{t('enterpriseAuditSink.unavailable')}</p>
 </section>;
 const endpoint = data?.configured ? `${data.origin ?? ''}${data.url_hint ?? ''}` : '';
 return <section className="management-policy enterprise-audit-sink" aria-label={t('enterpriseAuditSink.title')}>
  <h2>{t('enterpriseAuditSink.title')}</h2>
  <p className="hint">{t('enterpriseAuditSink.note')}</p>
  {view.isPending && <p className="hint">{t('common.loading')}</p>}
  {data?.state === 'suspended' && <p className="warn-red" role="status">
   {t('enterpriseAuditSink.suspended', { since: data.failing_since ? dateTime(data.failing_since) : '—' })}{owner ? ` ${t('enterpriseAuditSink.suspendedResume')}` : ''}
  </p>}
  {data?.configured && <div className="enterprise-domain-card">
   <p><span className="role">{t(`enterpriseAuditSink.state_${data.state ?? 'ok'}`)}</span> {t('enterpriseAuditSink.pending', { count: auditSinkPending(data) })}</p>
   <p className="hint">{t('enterpriseAuditSink.endpoint')} <code>{endpoint}</code>{data.header_name ? <> · {data.header_name}</> : null}</p>
   {data.last_delivered_at && <p className="hint">{t('enterpriseAuditSink.lastDelivered')} <time>{dateTime(data.last_delivered_at)}</time></p>}
   {data.last_error && <p className="warn-red">{t('enterpriseAuditSink.lastError', { code: data.last_error, status: String(data.last_status || '—') })}</p>}
   {data.failing_since && data.state === 'failing' && <p className="hint">{t('enterpriseAuditSink.failingSince')} <time>{dateTime(data.failing_since)}</time></p>}
   {data.next_attempt && data.state !== 'ok' && data.state !== 'suspended' && <p className="hint">{t('enterpriseAuditSink.nextAttempt')} <time>{dateTime(data.next_attempt)}</time></p>}
   {data.previous_key_until && <p className="hint">{t('enterpriseAuditSink.previousKey')} <time>{dateTime(data.previous_key_until)}</time></p>}
  </div>}
  {secret && <div className="enterprise-domain-card" role="status">
   <p>{t('enterpriseAuditSink.secretOnce')}</p>
   <label>{t('enterpriseAuditSink.secret')}<input readOnly value={secret} onFocus={(event) => event.currentTarget.select()} /></label>
   <button type="button" className="ghost" onClick={() => setSecret('')}>{t('enterpriseAuditSink.secretSaved')}</button>
  </div>}
  {owner && <form className="management-form" onSubmit={(event) => { event.preventDefault(); save.mutate(false); }}>
   <label>{t('enterpriseAuditSink.url')}<input type="url" value={form.url} onChange={(event) => edit({ url: event.target.value })} required={!data?.configured} maxLength={2048}
    placeholder={data?.configured ? t('enterpriseAuditSink.urlKept', { endpoint }) : 'https://'} autoComplete="off" disabled={busy} /></label>
   <label>{t('enterpriseAuditSink.headerName')}<input value={form.header_name} onChange={(event) => edit({ header_name: event.target.value })} maxLength={64} placeholder="Authorization" disabled={busy} /></label>
   <label>{t('enterpriseAuditSink.headerValue')}<input type="password" autoComplete="off" value={form.header_value} onChange={(event) => edit({ header_value: event.target.value })} maxLength={4096}
    required={headerNeeded !== ''} placeholder={data?.configured && data.header_name && !headerNeeded ? t('enterpriseAuditSink.headerKept') : ''} disabled={busy} /></label>
   {headerNeeded === 'host' && <p className="hint" role="status">{t('enterpriseAuditSink.headerAgain')}</p>}
   {headerNeeded === 'name' && <p className="hint" role="status">{t('enterpriseAuditSink.headerRenamed')}</p>}
   <button disabled={busy || (!data?.configured && !form.url.trim()) || (headerNeeded !== '' && !form.header_value)}>
    {t(data?.state === 'suspended' ? 'enterpriseAuditSink.resume' : data?.configured ? 'enterpriseAuditSink.save' : 'enterpriseAuditSink.create')}
   </button>
   {data?.configured && <>
    <button type="button" className="ghost" disabled={busy} onClick={() => test.mutate()}>{t('enterpriseAuditSink.test')}</button>
    <button type="button" className="ghost" disabled={busy} onClick={() => { if (window.confirm(t('enterpriseAuditSink.rotateConfirm'))) save.mutate(true); }}>{t('enterpriseAuditSink.rotate')}</button>
    <button type="button" className="ghost danger" disabled={busy} onClick={() => { if (window.confirm(t('enterpriseAuditSink.removeConfirm'))) remove.mutate(); }}>{t('enterpriseAuditSink.remove')}</button>
   </>}
  </form>}
  {test.data && <p className={test.data.delivered ? 'hint' : 'warn-red'} role="status">
   {test.data.delivered ? t('enterpriseAuditSink.testDelivered', { status: String(test.data.status ?? '') }) : t('enterpriseAuditSink.testFailed', { code: test.data.error ?? '', status: String(test.data.status || '—') })}
  </p>}
  {error && <p className="err" role="alert">{error.message}</p>}
 </section>;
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
 return <p className="warn-red" role="status">
  {t('enterpriseAuditSink.suspended', { since: data.failing_since ? dateTime(data.failing_since) : '—' })}{' '}
  <button type="button" className="ghost mini" onClick={onOpen}>{t('enterpriseAuditSink.openSettings')}</button>
 </p>;
}
