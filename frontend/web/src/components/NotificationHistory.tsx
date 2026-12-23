import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { Failure } from './Failure';
import { Line, Read } from './Skeleton';
import { useDateFormat } from './SpaceParts';

const LEVELS = { pending: '', running: 'info', retrying: 'warn', delivered: 'ok', attention: 'bad' } as const;

const reasons = ['configuration_unavailable', 'destination_disabled', 'destination_changed', 'invalid_destination', 'attempts_exhausted', 'transport_failed', 'http_retryable', 'http_rejected', 'encoding_failed'] as const;

export function NotificationHistory({ repository }: { repository: string }) {
  const t = useT();
  const qc = useQueryClient();
  const { dateTime } = useDateFormat();
  const query = useQuery({ queryKey: ['notifications', repository], queryFn: ({ signal }) => api.notifications(repository, signal), refetchInterval: 10_000 });
  const retry = useMutation({ mutationFn: (id: string) => api.retryNotification(repository, id), onSuccess: () => qc.invalidateQueries({ queryKey: ['notifications', repository] }) });
  return <div className="ds-stack ds-wide">
    <p className="ds-soft ds-read">{t('notifications.hint')} {t('notifications.retryHint')}</p>
    {query.isPending && <Read pending shape={<ul className="ds-rows">{Array.from({ length: 8 }, (_, at) => <li key={at}><article>
      <p className="ds-row"><span className="ds-b">{t('notifications.delivered')}</span><span><Line>alex pushed 3 commits to ledger-core</Line></span></p>
      <p className="ds-meta"><Line>{`Dec 22, 2026, 9:12 AM · ${t('notifications.attempts')}: 1`}</Line></p></article></li>)}</ul>} />}
    {query.isError && <Failure message={t('notifications.unavailable')} error={query.error} retry={() => void query.refetch()} />}
    {retry.isError && <Failure message={t('notifications.retryFailed')} error={retry.error} />}
    {query.data?.length === 0 && <p>{t('notifications.empty')}</p>}
    {Boolean(query.data?.length) && <ul className="ds-rows">{query.data?.map(job => {
      const reason = reasons.find(r => r === job.reason);
      const level = LEVELS[job.state];
      return <li key={job.id}>
        <article aria-label={`${t(`notifications.${job.state}`)}: ${job.text}`} title={job.id}>
          <p className="ds-row"><span className={`ds-b${level ? ` ds-b-${level}` : ''}`}>{t(`notifications.${job.state}`)}</span><span className="ds-any">{job.text}</span></p>
          <p className="ds-meta"><time dateTime={job.created_at}>{dateTime(job.created_at)}</time> · {t('notifications.attempts')}: {job.attempts}{job.http_status ? ` · HTTP ${job.http_status}` : ''}</p>
          {reason && <p className="ds-small">{t('notifications.reason')}: {t(`notifications.${reason}`)}</p>}
          {job.state === 'retrying' && <p className="ds-small">{t('notifications.next')}: {dateTime(job.next_attempt)}</p>}
        </article>
        {(job.state === 'attention' || job.state === 'retrying') && <div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" disabled={retry.isPending} onClick={() => retry.mutate(job.id)}>{t('notifications.retry')}</button></div>}
      </li>;
    })}</ul>}
  </div>;
}
