import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { formatAllowlist, parseAllowlist, singleAddressNetwork, type IPAllowlistView } from '../enterpriseIPAllowlist';
import { useDateFormat } from './SpaceParts';

/**
 * The enterprise's IP allowlist. Owners and admins see it and the address the server sees for this
 * browser; owners change it. A list that leaves out the owner's own address, or a network matching
 * every address, is saved only after the server asks and the owner confirms it.
 */
export function EnterpriseIPAllowlist({ id }: { id: string }) {
 const t = useT(); const qc = useQueryClient(); const { dateTime } = useDateFormat();
 const key = ['enterpriseIPAllowlist', id];
 const view = useQuery({ queryKey: key, queryFn: () => api.enterpriseIPAllowlist(id) });
 const [draft, setDraft] = useState<{ text: string; enabled: boolean } | null>(null);
 const [confirm, setConfirm] = useState<{ lockout: boolean; allowAll: boolean }>({ lockout: false, allowAll: false });
 const data = view.data;
 const form = draft ?? { text: formatAllowlist(data?.entries ?? []), enabled: data?.enabled ?? false };
 const save = useMutation({
  mutationFn: () => api.configureEnterpriseIPAllowlist(id, { enabled: form.enabled, entries: parseAllowlist(form.text), revision: data?.revision ?? '', confirm_lockout: confirm.lockout, confirm_allow_all: confirm.allowAll }),
  onSuccess: (saved) => { setDraft(null); setConfirm({ lockout: false, allowAll: false }); qc.setQueryData<IPAllowlistView>(key, saved); },
  ...trackedOutcome('enterprise_setting_changed', { setting: 'ip_allowlist', action: 'configured' }, () => Promise.all([qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })])),
 });
 const edit = (patch: Partial<typeof form>) => { setDraft({ ...form, ...patch }); setConfirm({ lockout: false, allowAll: false }); };
 const code = save.error instanceof ApiError ? save.error.code : '';
 if (data && !data.available) return <section className="management-policy" aria-label={t('enterpriseIPAllowlist.title')}>
  <h2>{t('enterpriseIPAllowlist.title')}</h2><p className="hint">{t('enterpriseIPAllowlist.unavailable')}</p>
 </section>;
 const entries = parseAllowlist(form.text);
 const address = data?.address_resolved ? data.current_address : '';
 const listed = address !== '' && entries.some((entry) => entry.cidr === address || entry.cidr === singleAddressNetwork(address));
 const busy = save.isPending;
 return <section className="management-policy enterprise-ip-allowlist" aria-label={t('enterpriseIPAllowlist.title')}>
  <h2>{t('enterpriseIPAllowlist.title')}</h2>
  <p className="hint">{t('enterpriseIPAllowlist.note')}</p>
  {view.isPending && <p className="hint">{t('common.loading')}</p>}
  {data && <div className="enterprise-domain-card">
   <p><span className="role">{t(data.enabled ? 'enterpriseIPAllowlist.on' : 'enterpriseIPAllowlist.off')}</span>{' '}
    {data.enabled ? t('enterpriseIPAllowlist.networks', { count: String(data.entries.length) }) : null}</p>
   <p className="hint">{address ? t('enterpriseIPAllowlist.yourAddress', { address }) : t('enterpriseIPAllowlist.addressUnknown')}{' '}
    {data.enabled && <strong className={data.current_allowed ? undefined : 'warn-red'}>{t(data.current_allowed ? 'enterpriseIPAllowlist.youAreIn' : 'enterpriseIPAllowlist.youAreOut')}</strong>}</p>
   {data.updated_at && <p className="hint">{t('enterpriseIPAllowlist.updated')} <time>{dateTime(data.updated_at)}</time></p>}
   {data.repair_until && <p className="hint" role="status">{t('enterpriseIPAllowlist.repairUntil')} <time>{dateTime(data.repair_until)}</time></p>}
   {data.enabled && !data.current_allowed && data.can_edit && !data.repair_until && <p className="warn-red" role="status">{t('enterpriseIPAllowlist.outsideOwner')}</p>}
  </div>}
  {data?.can_edit && <form className="management-form" onSubmit={(event) => { event.preventDefault(); save.mutate(); }}>
   <label>{t('enterpriseIPAllowlist.entries')}
    <textarea rows={6} value={form.text} onChange={(event) => edit({ text: event.target.value })} placeholder={'203.0.113.0/24 Head office\n2001:db8::/32 Head office (IPv6)'}
     spellCheck={false} autoComplete="off" disabled={busy} />
   </label>
   <p className="hint">{t('enterpriseIPAllowlist.entriesHint', { max: String(data.max_entries) })}</p>
   {address && !listed && <button type="button" className="ghost" disabled={busy} onClick={() => edit({ text: `${form.text.trim() ? `${form.text.trim()}\n` : ''}${singleAddressNetwork(address)} ${t('enterpriseIPAllowlist.myAddressLabel')}` })}>
    {t('enterpriseIPAllowlist.addMine', { address })}
   </button>}
   <label className="checkbox"><input type="checkbox" checked={form.enabled} onChange={(event) => edit({ enabled: event.target.checked })} disabled={busy} /> {t('enterpriseIPAllowlist.enable')}</label>
   {code === 'ip_allowlist_lockout' && (data.recovery_ready
    ? <label className="checkbox warn-red"><input type="checkbox" checked={confirm.lockout} onChange={(event) => setConfirm({ ...confirm, lockout: event.target.checked })} disabled={busy} /> {t('enterpriseIPAllowlist.confirmLockout', { address: address || t('accountErrors.addressUnknown') })}</label>
    : <p className="warn-red" role="status">{t('enterpriseIPAllowlist.lockoutNoRecovery', { address: address || t('accountErrors.addressUnknown') })}</p>)}
   {code === 'ip_allowlist_allow_all' && <label className="checkbox warn-red"><input type="checkbox" checked={confirm.allowAll} onChange={(event) => setConfirm({ ...confirm, allowAll: event.target.checked })} disabled={busy} /> {t('enterpriseIPAllowlist.confirmAllowAll')}</label>}
   <button disabled={busy || (form.enabled && entries.length === 0) || entries.length > data.max_entries}>{t('enterpriseIPAllowlist.save')}</button>
  </form>}
  {save.error && code !== 'ip_allowlist_lockout' && code !== 'ip_allowlist_allow_all' && <p className="err" role="alert">{code === 'enterprise_ip_not_allowed' ? t('enterpriseIPAllowlist.outsideOwner') : save.error.message}</p>}
  {view.error && <p className="err" role="alert">{view.error.message}</p>}
 </section>;
}
