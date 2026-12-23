import { useId, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { useLocale, useT } from '../i18n';
import { Failure } from './Failure';
import { Field, Note, Section, Select } from './Form';
import { ErrorText, useDateFormat } from './SpaceParts';
import { storageMonths } from '../storageMonths';

function bytes(value: number) {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let index = 0;
  while (Math.abs(value) >= 1024 && index < units.length - 1) { value /= 1024; index++; }
  return `${value.toLocaleString(undefined, { maximumFractionDigits: 2 })} ${units[index]}`;
}
export function StorageUsage({ namespace, canReconcile, heading = 'h2' }: { namespace: string; canReconcile: boolean; heading?: 'h2' | 'h3' }) {
  const t = useT();
  const [month, setMonth] = useState(() => new Date().toISOString().slice(0, 7));
  const qc = useQueryClient();
  const usage = useQuery({ queryKey: ['storage', namespace, month], queryFn: ({ signal }) => api.storageUsage(namespace, month, signal), retry: false });
  const reconcile = useMutation({ mutationFn: () => api.reconcileStorage(namespace), onSuccess: () => qc.invalidateQueries({ queryKey: ['storage', namespace] }) });
  const { dateTime, date } = useDateFormat();
  const monthName = new Intl.DateTimeFormat(useLocale(), { year: 'numeric', month: 'long', timeZone: 'UTC' });
  const id = useId();
  const title = (plan: string | null) => <>{t('storage.title')}{plan && <> · {t(`storage.plan_${plan as StoragePlan}`)}</>}</>;
  const Heading = heading;
  if (usage.isPending) return <div className="ds-stack ds-wide" aria-busy="true"><p role="status">{t('storage.loading')}</p><div className="ds-sk" aria-hidden="true"><i /><i /></div></div>;
  // A server that measures nothing says so (503); any other failure can be tried again.
  if (usage.isError) return usage.error instanceof ApiError && usage.error.status === 503
    ? <div className="ds-stack" role="alert"><p>{t('storage.unavailable')}</p><button type="button" className="ds-btn ds-btn-s" onClick={() => void usage.refetch()}>{t('storage.retry')}</button></div>
    : <Failure error={usage.error} retry={() => void usage.refetch()} />;
  const data = usage.data;
  const plan = data.policy.plan || null;
  const labels = { metering: t('storage.metering'), active: t('storage.active'), warning: t('storage.warning'), overage: t('storage.overage'), grace: t('storage.grace'), read_only: t('storage.read_only') };
  const levels = { metering: '', active: ' ds-b-ok', warning: ' ds-b-warn', overage: ' ds-b-warn', grace: ' ds-b-warn', read_only: ' ds-b-bad' };
  return <section className="ds-stack ds-wide" aria-labelledby={id}>
    <div className="ds-row"><Heading id={id}>{title(plan)}</Heading>
      {(plan || data.state === 'read_only') && <span className={`ds-b${levels[data.state]}`} role="status">{labels[data.state]}</span>}</div>
    {data.state === 'read_only' && <Note level="warn" word={t('repositoryStorage.fullWord')}><p>{t('storage.limited')}</p></Note>}
    <dl className="ds-stats">
      <div><dt>{t('storage.current')}</dt><dd>{bytes(data.current_bytes)}</dd></div>
      {plan && <div><dt>{t('storage.included')}</dt><dd>{bytes(data.policy.included_bytes)}</dd></div>}
      {plan && <div><dt>{t('storage.excess')}</dt><dd>{bytes(data.excess_bytes)}</dd></div>}
      {plan && <div><dt>{t('storage.hours')}</dt><dd>{(Number(data.overage_byte_hours) / 2 ** 30).toLocaleString(undefined, { maximumFractionDigits: 4 })}</dd></div>}
    </dl>
    {plan && <Field label={t('storage.month')} narrow>{(control) => <Select {...control} value={month} onChange={(event) => setMonth(event.target.value)}>
      {storageMonths(data.metered_since, month).map((each) => <option key={each} value={each}>{monthName.format(new Date(`${each}-01T00:00:00Z`))}</option>)}
    </Select>}</Field>}
    <p className="ds-meta ds-read">{t('storage.definition')} {t('storage.measured')}{data.metered_since && <> {t('storage.since', { date: date(data.metered_since) })}</>}</p>
    {canReconcile && <div className="ds-row"><button type="button" className="ds-btn" disabled={reconcile.isPending} aria-busy={reconcile.isPending || undefined} onClick={() => reconcile.mutate()}>{t(reconcile.isPending ? 'storage.reconciling' : 'storage.reconcile')}</button> <span className="ds-meta">{t('storage.reconcileHint')}</span></div>}
    <ErrorText error={reconcile.error} />
    {data.entries.length > 0 && <details className="ds-stack-details"><summary>{t('storage.ledger')}</summary>
      <div className="ds-tbl-box" role="region" aria-label={t('storage.ledger')} tabIndex={0}><table className="ds-tbl">
        <caption className="ds-vh">{t('storage.ledger')}</caption>
        <thead><tr><th scope="col">{t('storage.when')}</th><th scope="col">{t('storage.why')}</th><th scope="col" className="ds-num">{t('storage.amount')}</th></tr></thead>
        <tbody>{data.entries.map(e => <tr key={e.sequence}>
          <td><time dateTime={e.occurred_at}>{dateTime(e.occurred_at)}</time></td>
          <td>{t(e.reason.startsWith('reconcile') ? 'storage.correction' : e.reason === 'policy.changed' || e.reason === 'policy.billing' ? 'storage.policy' : 'storage.change')}</td>
          <td className="ds-num">{e.delta_bytes > 0 ? '+' : e.delta_bytes < 0 ? '\u2212' : ''}{bytes(Math.abs(e.delta_bytes))}</td>
        </tr>)}</tbody>
      </table></div></details>}
  </section>;
}

type StoragePlan = 'free' | 'team' | 'enterprise' | 'basic' | 'pro' | 'enterprise_pool';

/** The storage of a personal account: measured only once it is asked for. */
export function PersonalStorageUsage() {
  const t = useT(); const [open, setOpen] = useState(false);
  return <Section anchor="storage" title={t('storage.title')}>
    <details className="ds-stack-details" open={open} onToggle={e => setOpen(e.currentTarget.open)}><summary>{t('accountUI.storageHint')}</summary>{open && <StorageUsage namespace="self" canReconcile heading="h3" />}</details>
  </Section>;
}
