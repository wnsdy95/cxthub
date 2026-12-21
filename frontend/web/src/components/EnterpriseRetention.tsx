import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import {
  MAX_ENTERPRISE_RETENTION_DAYS, MIN_ENTERPRISE_RETENTION_DAYS, parseEnterpriseRetentionDays, retentionDeletesMore, retentionRepositoryName,
  type RetentionPreview, type RetentionView,
} from '../enterpriseRetention';
import { useDateFormat } from './SpaceParts';

/**
 * The enterprise's retention period for session content and the legal holds on its repositories. Owners change
 * them; admins see them. Saving a period that deletes more than the one in place asks for a confirmation with the
 * counts of a preview, and the server waits a week before its first deletion.
 */
export function EnterpriseRetention({ id, owner }: { id: string; owner: boolean }) {
  const t = useT(); const qc = useQueryClient(); const { date, dateTime } = useDateFormat();
  const key = ['enterpriseRetention', id];
  const view = useQuery({ queryKey: key, queryFn: () => api.enterpriseRetention(id) });
  const data = view.data;
  const [draft, setDraft] = useState<string | null>(null);
  const [preview, setPreview] = useState<RetentionPreview | null>(null);
  const text = draft ?? (data?.days ? String(data.days) : '');
  const days = parseEnterpriseRetentionDays(text);
  const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })]);
  const saved = (next: RetentionView) => { qc.setQueryData<RetentionView>(key, next); };
  const count = useMutation({ mutationFn: (value: number) => api.previewEnterpriseRetention(id, value), onSuccess: setPreview });
  const save = useMutation({
    mutationFn: async (value: number) => {
      const counted = preview?.days === value ? preview : await api.previewEnterpriseRetention(id, value);
      setPreview(counted);
      const confirm = retentionDeletesMore(data, value, new Date()) || counted.deletes_more;
      if (confirm && !window.confirm(t('enterpriseRetention.confirm', {
        days: String(value), date: dateTime(counted.first_deletion_at), sessions: String(counted.sessions), reports: String(counted.replaced_reports),
      }))) return null;
      return api.saveEnterpriseRetention(id, { days: value, revision: data?.revision ?? '', confirm });
    },
    onSuccess: (next) => { if (next) { saved(next); setDraft(null); setPreview(null); } },
    // A change the owner did not confirm was never sent.
    ...trackedOutcome('enterprise_setting_changed', (_value: number, next) => (next === null ? null : { setting: 'retention', action: 'configured' }), refresh),
  });
  const remove = useMutation({
    mutationFn: () => api.removeEnterpriseRetention(id, data?.revision ?? ''),
    onSuccess: () => { setDraft(null); setPreview(null); },
    ...trackedOutcome('enterprise_setting_changed', { setting: 'retention', action: 'removed' }, refresh),
  });
  const hold = useMutation({ mutationFn: ({ repository, held }: { repository: string; held: boolean }) => api.setEnterpriseLegalHold(id, repository, held), onSuccess: saved,
    ...trackedOutcome('enterprise_setting_changed', ({ held }: { repository: string; held: boolean }) => ({ setting: 'legal_hold', action: held ? 'enabled' : 'disabled' }), refresh) });
  const busy = count.isPending || save.isPending || remove.isPending || hold.isPending;
  const error = count.error || save.error || remove.error || hold.error || view.error;
  if (data && !data.available) return <section className="management-policy" aria-label={t('enterpriseRetention.title')}>
    <h2>{t('enterpriseRetention.title')}</h2><p className="hint">{t('enterpriseRetention.unavailable')}</p>
  </section>;
  const pending = data?.configured && data.effective_at && new Date(data.effective_at).getTime() > Date.now();
  return <section className="management-policy enterprise-retention" aria-label={t('enterpriseRetention.title')}>
    <h2>{t('enterpriseRetention.title')}</h2>
    <p className="hint">{t('enterpriseRetention.note')}</p>
    {view.isPending && <p className="hint">{t('common.loading')}</p>}
    {data && !data.configured && <p>{t('enterpriseRetention.none')}</p>}
    {data?.configured && <div className="enterprise-domain-card">
      {pending ? <>
        <p>{t('enterpriseRetention.pending', { date: dateTime(data.effective_at), days: String(data.days ?? '') })}</p>
        <p className="hint">{data.previous_days ? t('enterpriseRetention.pendingPrevious', { days: String(data.previous_days) }) : t('enterpriseRetention.pendingNone')}</p>
      </> : <p>{t('enterpriseRetention.current', { days: String(data.days ?? '') })}</p>}
      {data.last_run_at && <p className="hint">{t('enterpriseRetention.lastRun', {
        date: dateTime(data.last_run_at), sessions: String(data.last_run_sessions ?? 0), reports: String(data.last_run_replaced_reports ?? 0),
      })}{data.last_run_failed ? ` ${t('enterpriseRetention.lastRunFailed', { failed: String(data.last_run_failed) })}` : ''}</p>}
    </div>}
    {owner && data && <form className="management-form" onSubmit={(event) => { event.preventDefault(); if (days !== null) save.mutate(days); }}>
      <label>{t('enterpriseRetention.days')}<input type="number" inputMode="numeric" min={MIN_ENTERPRISE_RETENTION_DAYS} max={MAX_ENTERPRISE_RETENTION_DAYS} step={1}
        value={text} onChange={(event) => { setDraft(event.target.value); setPreview(null); }} disabled={busy} /></label>
      {text !== '' && days === null && <p className="hint" role="status">{t('enterpriseRetention.daysInvalid')}</p>}
      <p className="hint">{t('enterpriseRetention.grace')}</p>
      <button type="button" className="ghost" disabled={busy || days === null} onClick={() => { if (days !== null) count.mutate(days); }}>{t('enterpriseRetention.preview')}</button>
      <button disabled={busy || days === null || (data.configured && days === data.days && !pending)}>{t('enterpriseRetention.save')}</button>
      {data.configured && <button type="button" className="ghost danger" disabled={busy}
        onClick={() => { if (window.confirm(t('enterpriseRetention.removeConfirm'))) remove.mutate(); }}>{t('enterpriseRetention.remove')}</button>}
    </form>}
    {preview && <div className="enterprise-domain-card" role="status">
      {preview.deletes_more
        ? <p>{t('enterpriseRetention.previewResult', { date: dateTime(preview.first_deletion_at), sessions: String(preview.sessions), reports: String(preview.replaced_reports), repositories: String(preview.repositories) })}</p>
        : <p>{t('enterpriseRetention.previewNow')}</p>}
      {preview.held_sessions > 0 && <p className="hint">{t('enterpriseRetention.previewHeld', { sessions: String(preview.held_sessions), repositories: String(preview.held_repositories) })}</p>}
    </div>}
    {data && <>
      <h3>{t('enterpriseRetention.holdsTitle')}</h3>
      <p className="hint">{t('enterpriseRetention.holdsNote')}</p>
      {data.repositories.length === 0 && <p className="hint">{t('enterpriseRetention.holdsNone')}</p>}
      <ul className="enterprise-retention-holds">
        {data.repositories.map((repository) => <li key={repository.id}>
          <span>{retentionRepositoryName(repository)}</span>{' '}
          <span className="hint">{repository.hold ? t('enterpriseRetention.held', { date: date(repository.hold.held_at) }) : t('enterpriseRetention.notHeld')}</span>
          {owner && <>{' '}<button type="button" className="ghost mini" disabled={busy} onClick={() => {
            if (repository.hold && !window.confirm(t('enterpriseRetention.releaseConfirm', { name: retentionRepositoryName(repository) }))) return;
            hold.mutate({ repository: repository.id, held: !repository.hold });
          }}>{repository.hold ? t('enterpriseRetention.release') : t('enterpriseRetention.hold')}</button></>}
        </li>)}
      </ul>
      {data.more_repositories && <p className="hint">{t('enterpriseRetention.holdsMore')}</p>}
    </>}
    {error && <p className="err" role="alert">{error.message}</p>}
  </section>;
}
