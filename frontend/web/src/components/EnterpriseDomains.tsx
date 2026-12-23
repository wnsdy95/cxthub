import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import type { EnterpriseDomain } from '../enterpriseDomains';
import { useSsoAtStake } from './EnterpriseAccessPolicy';
import { CopyField, Field, Section } from './Form';
import { useAsk } from './Sheet';
import { ErrorText, useDateFormat } from './SpaceParts';
import { Read, Said } from './Skeleton';

const DOMAIN_ACTIONS = { request: 'requested', verify: 'verified', release: 'released' } as const;

/** What a domain's box holds while it is only a shape. */
const UNREAD: EnterpriseDomain = { enterprise_id: '', domain: 'acme.example', challenge: '', revision: '', challenge_expires_at: '2026-12-22T09:12:00Z', verified_at: '', verified_until: '2026-12-22T09:12:00Z', record_name: '', state: 'verified' };

export function EnterpriseDomains({ id, owner }: { id: string; owner: boolean }) {
 const t = useT(); const qc = useQueryClient(); const [name, setName] = useState(''); const { dateTime } = useDateFormat();
 const key = ['enterpriseDomains', id];
 const list = useQuery({ queryKey: key, queryFn: () => api.enterpriseDomains(id) });
 const mutation = useMutation({
  mutationFn: ({ action, domain, revision }: { action: 'request' | 'verify' | 'release'; domain: string; revision: string }) => api.enterpriseDomainCommand(id, action, domain, revision),
  onSuccess: () => setName(''),
  ...trackedOutcome('enterprise_setting_changed', ({ action }: { action: 'request' | 'verify' | 'release' }) => ({ setting: 'domain', action: DOMAIN_ACTIONS[action] }), async () => { await Promise.all([qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })]); }),
 });
 const run = (action: 'request' | 'verify' | 'release', row: EnterpriseDomain) => mutation.mutate({ action, domain: row.domain, revision: row.revision });
 const [ask, sheet] = useAsk(); const { atStake } = useSsoAtStake(id, owner);
 const oidc = useQuery({ queryKey: ['enterpriseOIDC', id], queryFn: () => api.oidcView(id), enabled: owner });
 const saml = useQuery({ queryKey: ['enterpriseSAML', id], queryFn: () => api.samlView(id), enabled: owner });
 // A verification holds for one revision of the domain of its connection, and each of these acts ends that revision.
 // What cannot be told counts as in use.
 const endsAccess = (row: EnterpriseDomain) => atStake && row.state === 'verified' && [oidc, saml].some(({ data, isError }) => isError || !data || data.connection?.domain === row.domain);
 const renews = (action: 'request' | 'verify', row: EnterpriseDomain) => (endsAccess(row)
  ? ask({ text: t(`enterpriseDomains.${action}ConfirmSso`, { domain: row.domain }), action: t(action === 'verify' ? 'enterpriseDomains.verify' : 'enterpriseDomains.renew'), run: () => run(action, row) })
  : run(action, row));
 const error = mutation.error || list.error;
 return <Section anchor="domains" title={t('enterpriseDomains.title')} lead={t('enterpriseDomains.note')} className="enterprise-domains"><div className="ds-stack ds-wide">
  {owner && <form className="ds-wide" onSubmit={(event) => { event.preventDefault(); mutation.mutate({ action: 'request', domain: name, revision: '' }); }}>
   <Field label={t('enterpriseDomains.name')}>{control => <div className="ds-with-btn">
    <input {...control} className="ds-input" value={name} onChange={(event) => setName(event.target.value)} required maxLength={253} placeholder="example.com" spellCheck={false} disabled={mutation.isPending} />
    <button className="ds-btn" disabled={mutation.isPending || !name.trim() || Boolean(list.error)}>{t('enterpriseDomains.request')}</button>
   </div>}</Field>
  </form>}
  <ErrorText error={error} />
  {list.data?.length === 0 && <p className="ds-soft">{t('enterpriseDomains.empty')}</p>}
  <Read pending={list.isPending} shape={[UNREAD].map(box)}>{list.data?.map(box)}</Read>
  {sheet}
 </div></Section>;

 function box(row: EnterpriseDomain) { return <article className="ds-box" key={row.domain}>
   <div className="ds-row"><h3 className="ds-any"><Said>{row.domain}</Said></h3><span className={`ds-b${row.state === 'verified' ? ' ds-b-ok' : ' ds-b-warn'}`}>{t(`enterpriseDomains.${row.state}`)}</span></div>
   <CopyField label={t('enterpriseDomains.recordName')} value={row.record_name} />
   <CopyField label={t('enterpriseDomains.recordValue')} value={row.challenge} />
   <p className="ds-meta">{t('enterpriseDomains.challengeExpiry')} <time dateTime={row.challenge_expires_at}><Said>{dateTime(row.challenge_expires_at)}</Said></time></p>
   {row.state === 'verified' && <p className="ds-meta">{t('enterpriseDomains.verifiedUntil')} <time dateTime={row.verified_until}><Said>{dateTime(row.verified_until)}</Said></time></p>}
   {owner && <div className="ds-row">
    <button type="button" className="ds-btn ds-btn-1" disabled={mutation.isPending} onClick={() => renews('verify', row)}>{t('enterpriseDomains.verify')}</button>
    <button type="button" className="ds-btn" disabled={mutation.isPending} onClick={() => renews('request', row)}>{t('enterpriseDomains.renew')}</button>
    <button type="button" className="ds-btn" disabled={mutation.isPending} onClick={() => ask({ text: t(endsAccess(row) ? 'enterpriseDomains.releaseConfirmSso' : 'enterpriseDomains.releaseConfirm', { domain: row.domain }), action: t('enterpriseDomains.release'), run: () => run('release', row) })}>{t('enterpriseDomains.release')}</button>
   </div>}
  </article>; }
}
