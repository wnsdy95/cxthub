import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { useDateFormat } from './SpaceParts';

const reasons = ['configuration_unavailable', 'destination_disabled', 'destination_changed', 'invalid_destination', 'attempts_exhausted', 'transport_failed', 'http_retryable', 'http_rejected', 'encoding_failed'] as const;

export function NotificationHistory({ repository }: { repository: string }) {
  const t = useT();
  const qc = useQueryClient();
  const { dateTime } = useDateFormat();
  const query = useQuery({ queryKey: ['notifications', repository], queryFn: ({ signal }) => api.notifications(repository, signal), refetchInterval: 10_000 });
  const retry = useMutation({ mutationFn: (id: string) => api.retryNotification(repository, id), onSuccess: () => qc.invalidateQueries({ queryKey: ['notifications', repository] }) });
  return <section className="settings-upload notification-history" aria-label={t('notifications.title')}>
    <span className="label">{t('notifications.title')}</span>
    <p className="hint">{t('notifications.hint')}</p>
    <p className="hint">{t('notifications.retryHint')}</p>
    {query.isError && <p role="alert" className="err">{t('notifications.unavailable')}</p>}
    {retry.isError && <p role="alert" className="err">{t('notifications.retryFailed')}</p>}
    {query.data?.length === 0 && <p className="hint">{t('notifications.empty')}</p>}
    <div className="notification-list">{query.data?.map(job => {
      const reason = reasons.find(r => r === job.reason);
      return <article key={job.id} className="notification-entry" title={job.id}>
        <strong>{t(`notifications.${job.state}`)}</strong>
        <p>{job.text}</p>
        <small><time>{dateTime(job.created_at)}</time> · {t('notifications.attempts')}: {job.attempts}{job.http_status ? ` · HTTP ${job.http_status}` : ''}</small>
        {reason && <p>{t('notifications.reason')}: {t(`notifications.${reason}`)}</p>}
        {job.state === 'retrying' && <p>{t('notifications.next')}: {dateTime(job.next_attempt)}</p>}
        {(job.state === 'attention' || job.state === 'retrying') && <button type="button" className="ghost mini" disabled={retry.isPending} onClick={() => retry.mutate(job.id)}>{t('notifications.retry')}</button>}
      </article>;
    })}</div>
  </section>;
}
