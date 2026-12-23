import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { formatAllowlist, parseAllowlist, singleAddressNetwork, type IPAllowlistView } from '../enterpriseIPAllowlist';
import { Failure } from './Failure';
import { Check, Field, Note, Section, useLeaveGuard } from './Form';
import { ErrorText, useDateFormat } from './SpaceParts';
import { Line, Read, Said } from './Skeleton';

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
 const leaving = useLeaveGuard(draft !== null && (draft.text !== formatAllowlist(data?.entries ?? []) || draft.enabled !== data?.enabled));
 const code = save.error instanceof ApiError ? save.error.code : '';
 if (data && !data.available) return <Section anchor="ip-allowlist" title={t('enterpriseIPAllowlist.title')}><p className="ds-soft">{t('enterpriseIPAllowlist.unavailable')}</p></Section>;
 const entries = parseAllowlist(form.text);
 const address = data?.address_resolved ? data.current_address : '';
 const listed = address !== '' && entries.some((entry) => entry.cidr === address || entry.cidr === singleAddressNetwork(address));
 const busy = save.isPending;
 const editor = (data ? data.can_edit : view.isPending) && <form className="ds-form" onSubmit={(event) => { event.preventDefault(); save.mutate(); }}>
   <Field label={t('enterpriseIPAllowlist.entries')} hint={<Said>{t('enterpriseIPAllowlist.entriesHint', { max: String(data?.max_entries ?? 0) })}</Said>}>{control => <textarea {...control} className="ds-input ds-mono" rows={6} value={form.text} onChange={(event) => edit({ text: event.target.value })} placeholder={'203.0.113.0/24 Head office\n2001:db8::/32 Head office (IPv6)'}
     spellCheck={false} autoComplete="off" disabled={busy} />}</Field>
   {address && !listed && <button type="button" className="ds-btn" disabled={busy} onClick={() => edit({ text: `${form.text.trim() ? `${form.text.trim()}\n` : ''}${singleAddressNetwork(address)} ${t('enterpriseIPAllowlist.myAddressLabel')}` })}>
    {t('enterpriseIPAllowlist.addMine', { address })}
   </button>}
   <Check label={t('enterpriseIPAllowlist.enable')} checked={form.enabled} onChange={(event) => edit({ enabled: event.target.checked })} disabled={busy} />
   {/* A list that shuts the owner out, or lets everyone in, is confirmed by a box of its own, never by the same button. */}
   {code === 'ip_allowlist_lockout' && <Note level="warn" word={t('common.warningWord')} role="status">{data?.recovery_ready
    ? <Check label={t('enterpriseIPAllowlist.confirmLockout', { address: address || t('accountErrors.addressUnknown') })} checked={confirm.lockout} onChange={(event) => setConfirm({ ...confirm, lockout: event.target.checked })} disabled={busy} />
    : <p>{t('enterpriseIPAllowlist.lockoutNoRecovery', { address: address || t('accountErrors.addressUnknown') })}</p>}</Note>}
   {code === 'ip_allowlist_allow_all' && <Note level="warn" word={t('common.warningWord')} role="status"><Check label={t('enterpriseIPAllowlist.confirmAllowAll')} checked={confirm.allowAll} onChange={(event) => setConfirm({ ...confirm, allowAll: event.target.checked })} disabled={busy} /></Note>}
   <button className="ds-btn ds-btn-1" disabled={busy || (form.enabled && entries.length === 0) || entries.length > (data?.max_entries ?? 0)}>{t('enterpriseIPAllowlist.save')}</button>
  </form>;
 return <Section anchor="ip-allowlist" title={t('enterpriseIPAllowlist.title')} lead={t('enterpriseIPAllowlist.note')} className="enterprise-ip-allowlist"><div className="ds-stack ds-wide">
  <Read pending={view.isPending} shape={<>
   <div className="ds-stack ds-stack-s ds-wide"><p className="ds-row"><span className="ds-b">{t('enterpriseIPAllowlist.off')}</span></p><p className="ds-small"><Line>{t('enterpriseIPAllowlist.yourAddress', { address: '198.51.100.7' })}</Line></p></div>
   {editor}
  </>}>
  {data && <div className="ds-stack ds-stack-s ds-wide">
   <p className="ds-row"><span className={`ds-b${data.enabled ? ' ds-b-ok' : ''}`}>{t(data.enabled ? 'enterpriseIPAllowlist.on' : 'enterpriseIPAllowlist.off')}</span>{data.enabled && <span>{t('enterpriseIPAllowlist.networks', { count: String(data.entries.length) })}</span>}</p>
   <p className="ds-small">{address ? t('enterpriseIPAllowlist.yourAddress', { address }) : t('enterpriseIPAllowlist.addressUnknown')}{' '}
    {data.enabled && <strong>{t(data.current_allowed ? 'enterpriseIPAllowlist.youAreIn' : 'enterpriseIPAllowlist.youAreOut')}</strong>}</p>
   {data.updated_at && <p className="ds-meta">{t('enterpriseIPAllowlist.updated')} <time dateTime={data.updated_at}>{dateTime(data.updated_at)}</time></p>}
   {data.repair_until && <p className="ds-meta" role="status">{t('enterpriseIPAllowlist.repairUntil')} <time dateTime={data.repair_until}>{dateTime(data.repair_until)}</time></p>}
   {data.enabled && !data.current_allowed && data.can_edit && !data.repair_until && <Note level="warn" word={t('common.warningWord')} role="status"><p>{t('enterpriseIPAllowlist.outsideOwner')}</p></Note>}
  </div>}
  {editor}
  </Read>
  {save.error && code !== 'ip_allowlist_lockout' && code !== 'ip_allowlist_allow_all' && (code === 'enterprise_ip_not_allowed' ? <Failure message={t('enterpriseIPAllowlist.outsideOwner')} error={save.error} /> : <ErrorText error={save.error} />)}
  <ErrorText error={view.error} />
  {leaving}
 </div></Section>;
}
