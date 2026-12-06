import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import type { AuditSinkView } from '../enterpriseAuditSink';
import { useDateFormat } from './SpaceParts';

/**
 * Delivery of the enterprise's audit log to an HTTPS endpoint. Owners change it;
 * admins see how it goes. The signing key is shown once, in component memory only.
 */
export function EnterpriseAuditSink({ id, owner }: { id: string; owner: boolean }) {
 const t = useT(); const qc = useQueryClient(); const { dateTime } = useDateFormat();
 const key = ['enterpriseAuditSink', id];
 const view = useQuery({ queryKey: key, queryFn: () => api.enterpriseAuditSink(id) });
 const [draft, setDraft] = useState<{ url: string; header_name: string; header_value: string } | null>(null);
 const [secret, setSecret] = useState('');
 const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })]);
 const save = useMutation({
  mutationFn: (rotate: boolean) => {
   const current = view.data;
   const form = draft ?? { url: current?.url ?? '', header_name: current?.header_name ?? '', header_value: '' };
   return api.configureEnterpriseAuditSink(id, { ...form, rotate_secret: rotate, revision: current?.revision ?? '' });
  },
  onSuccess: (data) => { setSecret(data.signing_secret ?? ''); setDraft(null); qc.setQueryData<AuditSinkView>(key, { ...data, signing_secret: undefined }); },
  onSettled: refresh,
 });
 const remove = useMutation({ mutationFn: () => api.removeEnterpriseAuditSink(id, view.data?.revision ?? ''), onSuccess: () => { setSecret(''); setDraft(null); }, onSettled: refresh });
 const test = useMutation({ mutationFn: () => api.testEnterpriseAuditSink(id), onSettled: refresh });
 const data = view.data;
 const busy = save.isPending || remove.isPending || test.isPending;
 const form = draft ?? { url: data?.url ?? '', header_name: data?.header_name ?? '', header_value: '' };
 const edit = (patch: Partial<typeof form>) => setDraft({ ...form, ...patch });
 const error = save.error || remove.error || test.error || view.error;
 if (data && !data.available) return <section className="management-policy" aria-label={t('enterpriseAuditSink.title')}>
  <h2>{t('enterpriseAuditSink.title')}</h2><p className="hint">{t('enterpriseAuditSink.unavailable')}</p>
 </section>;
 return <section className="management-policy enterprise-audit-sink" aria-label={t('enterpriseAuditSink.title')}>
  <h2>{t('enterpriseAuditSink.title')}</h2>
  <p className="hint">{t('enterpriseAuditSink.note')}</p>
  {view.isPending && <p className="hint">{t('common.loading')}</p>}
  {data?.configured && <div className="enterprise-domain-card">
   <p><span className="role">{t(`enterpriseAuditSink.state_${data.state ?? 'ok'}`)}</span> {t('enterpriseAuditSink.pending', { count: String(data.pending) })}</p>
   {data.last_delivered_at && <p className="hint">{t('enterpriseAuditSink.lastDelivered')} <time>{dateTime(data.last_delivered_at)}</time></p>}
   {data.last_error && <p className="warn-red">{t('enterpriseAuditSink.lastError', { code: data.last_error, status: String(data.last_status ?? '—') })}</p>}
   {data.next_attempt && data.state !== 'ok' && <p className="hint">{t('enterpriseAuditSink.nextAttempt')} <time>{dateTime(data.next_attempt)}</time></p>}
  </div>}
  {secret && <div className="enterprise-domain-card" role="status">
   <p>{t('enterpriseAuditSink.secretOnce')}</p>
   <label>{t('enterpriseAuditSink.secret')}<input readOnly value={secret} onFocus={(event) => event.currentTarget.select()} /></label>
   <button type="button" className="ghost" onClick={() => setSecret('')}>{t('enterpriseAuditSink.secretSaved')}</button>
  </div>}
  {owner && <form className="management-form" onSubmit={(event) => { event.preventDefault(); save.mutate(false); }}>
   <label>{t('enterpriseAuditSink.url')}<input type="url" value={form.url} onChange={(event) => edit({ url: event.target.value })} required maxLength={2048} placeholder="https://" disabled={busy} /></label>
   <label>{t('enterpriseAuditSink.headerName')}<input value={form.header_name} onChange={(event) => edit({ header_name: event.target.value })} maxLength={64} placeholder="Authorization" disabled={busy} /></label>
   <label>{t('enterpriseAuditSink.headerValue')}<input type="password" autoComplete="off" value={form.header_value} onChange={(event) => edit({ header_value: event.target.value })} maxLength={4096}
    placeholder={data?.configured && data.header_name ? t('enterpriseAuditSink.headerKept') : ''} disabled={busy} /></label>
   <button disabled={busy || !form.url.trim()}>{t(data?.configured ? 'enterpriseAuditSink.save' : 'enterpriseAuditSink.create')}</button>
   {data?.configured && <>
    <button type="button" className="ghost" disabled={busy} onClick={() => test.mutate()}>{t('enterpriseAuditSink.test')}</button>
    <button type="button" className="ghost" disabled={busy} onClick={() => { if (window.confirm(t('enterpriseAuditSink.rotateConfirm'))) save.mutate(true); }}>{t('enterpriseAuditSink.rotate')}</button>
    <button type="button" className="ghost danger" disabled={busy} onClick={() => { if (window.confirm(t('enterpriseAuditSink.removeConfirm'))) remove.mutate(); }}>{t('enterpriseAuditSink.remove')}</button>
   </>}
  </form>}
  {test.data && <p className={test.data.delivered ? 'hint' : 'warn-red'} role="status">
   {test.data.delivered ? t('enterpriseAuditSink.testDelivered', { status: String(test.data.status ?? '') }) : t('enterpriseAuditSink.testFailed', { code: test.data.error ?? '', status: String(test.data.status ?? '—') })}
  </p>}
  {error && <p className="err" role="alert">{error.message}</p>}
 </section>;
}
