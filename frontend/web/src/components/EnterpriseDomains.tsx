import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import type { EnterpriseDomain } from '../enterpriseDomains';
import { CopyField, Field, Section } from './Form';
import { useAsk } from './Sheet';
import { ErrorText, LoadingNote, useDateFormat } from './SpaceParts';

const DOMAIN_ACTIONS = { request: 'requested', verify: 'verified', release: 'released' } as const;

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
 const [ask, sheet] = useAsk();
 const error = mutation.error || list.error;
 return <Section title={t('enterpriseDomains.title')} lead={t('enterpriseDomains.note')} className="enterprise-domains"><div className="ds-stack ds-wide">
  {owner && <form className="ds-wide" onSubmit={(event) => { event.preventDefault(); mutation.mutate({ action: 'request', domain: name, revision: '' }); }}>
   <Field label={t('enterpriseDomains.name')}>{control => <div className="ds-with-btn">
    <input {...control} className="ds-input" value={name} onChange={(event) => setName(event.target.value)} required maxLength={253} placeholder="example.com" spellCheck={false} disabled={mutation.isPending} />
    <button className="ds-btn" disabled={mutation.isPending || !name.trim() || Boolean(list.error)}>{t('enterpriseDomains.request')}</button>
   </div>}</Field>
  </form>}
  <ErrorText error={error} />
  {list.isPending && <LoadingNote />}
  {list.data?.length === 0 && <p className="ds-soft">{t('enterpriseDomains.empty')}</p>}
  {list.data?.map((row) => <article className="ds-box" key={row.domain}>
   <div className="ds-row"><h3 className="ds-any">{row.domain}</h3><span className={`ds-b${row.state === 'verified' ? ' ds-b-ok' : ' ds-b-warn'}`}>{t(`enterpriseDomains.${row.state}`)}</span></div>
   <CopyField label={t('enterpriseDomains.recordName')} value={row.record_name} />
   <CopyField label={t('enterpriseDomains.recordValue')} value={row.challenge} />
   <p className="ds-meta">{t('enterpriseDomains.challengeExpiry')} <time dateTime={row.challenge_expires_at}>{dateTime(row.challenge_expires_at)}</time></p>
   {row.state === 'verified' && <p className="ds-meta">{t('enterpriseDomains.verifiedUntil')} <time dateTime={row.verified_until}>{dateTime(row.verified_until)}</time></p>}
   {owner && <div className="ds-row">
    <button type="button" className="ds-btn ds-btn-1" disabled={mutation.isPending} onClick={() => run('verify', row)}>{t('enterpriseDomains.verify')}</button>
    <button type="button" className="ds-btn" disabled={mutation.isPending} onClick={() => run('request', row)}>{t('enterpriseDomains.renew')}</button>
    <button type="button" className="ds-btn" disabled={mutation.isPending} onClick={() => ask({ text: t('enterpriseDomains.releaseConfirm', { domain: row.domain }), action: t('enterpriseDomains.release'), run: () => run('release', row) })}>{t('enterpriseDomains.release')}</button>
   </div>}
  </article>)}
  {sheet}
 </div></Section>;
}
