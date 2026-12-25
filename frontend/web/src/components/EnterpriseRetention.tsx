import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useEnterpriseRefresh } from '../hooks';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import {
  MAX_ENTERPRISE_RETENTION_DAYS, MIN_ENTERPRISE_RETENTION_DAYS, parseEnterpriseRetentionDays, retentionDeletesMore, retentionRepositoryName,
  type RetentionPreview, type RetentionView,
} from '../enterpriseRetention';
import { Field, Note, Section, useLeaveGuard } from './Form';
import { useAsk } from './Sheet';
import { ErrorText, useDateFormat } from './SpaceParts';
import { ButtonShape, RowsShape } from './Shapes';
import { Line, Read } from './Skeleton';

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
  const refresh = useEnterpriseRefresh(id, key);
  const saved = (next: RetentionView) => { qc.setQueryData<RetentionView>(key, next); };
  const count = useMutation({ mutationFn: (value: number) => api.previewEnterpriseRetention(id, value), onSuccess: setPreview });
  const save = useMutation({
    mutationFn: ({ value, confirm }: { value: number; confirm: boolean }) => api.saveEnterpriseRetention(id, { days: value, revision: data?.revision ?? '', confirm }),
    onSuccess: (next) => { saved(next); setDraft(null); setPreview(null); },
    ...trackedOutcome('enterprise_setting_changed', { setting: 'retention', action: 'configured' }, refresh),
  });
  const [ask, sheet] = useAsk();
  const leaving = useLeaveGuard(draft !== null && draft !== (data?.days ? String(data.days) : ''));
  // Saving first counts what the period deletes. When that is more than now, the owner is asked with those counts,
  // and a change they do not confirm is never sent. A count that fails is a save that failed.
  const begin = useMutation({
    mutationFn: async (value: number) => (preview?.days === value ? preview : await api.previewEnterpriseRetention(id, value)),
    onSuccess: (counted, value) => {
      setPreview(counted);
      if (!retentionDeletesMore(data, value, new Date()) && !counted.deletes_more) { save.mutate({ value, confirm: false }); return; }
      ask({
        text: t('enterpriseRetention.confirm', {
          days: String(value), date: dateTime(counted.first_deletion_at), sessions: String(counted.sessions), reports: String(counted.replaced_reports),
        }),
        action: t('enterpriseRetention.save'),
        keep: t('enterpriseRetention.confirmKeep'),
        run: () => save.mutate({ value, confirm: true }),
      });
    },
    ...trackedOutcome('enterprise_setting_changed', (_value: number, counted) => (counted ? null : { setting: 'retention', action: 'configured' })),
  });
  const remove = useMutation({
    mutationFn: () => api.removeEnterpriseRetention(id, data?.revision ?? ''),
    onSuccess: () => { setDraft(null); setPreview(null); },
    ...trackedOutcome('enterprise_setting_changed', { setting: 'retention', action: 'removed' }, refresh),
  });
  const hold = useMutation({ mutationFn: ({ repository, held }: { repository: string; held: boolean }) => api.setEnterpriseLegalHold(id, repository, held), onSuccess: saved,
    ...trackedOutcome('enterprise_setting_changed', ({ held }: { repository: string; held: boolean }) => ({ setting: 'legal_hold', action: held ? 'enabled' : 'disabled' }), refresh) });
  const busy = count.isPending || begin.isPending || save.isPending || remove.isPending || hold.isPending;
  const error = count.error || begin.error || save.error || remove.error || hold.error || view.error;
  if (data && !data.available) return <Section anchor="retention" title={t('enterpriseRetention.title')}><p className="ds-soft">{t('enterpriseRetention.unavailable')}</p></Section>;
  const pending = data?.configured && data.effective_at && new Date(data.effective_at).getTime() > Date.now();
  const editor = owner && !view.isError && <form className="ds-form" onSubmit={(event) => { event.preventDefault(); if (days !== null) begin.mutate(days); }}>
      <Field label={t('enterpriseRetention.days')} hint={t('enterpriseRetention.grace')} error={text !== '' && days === null && t('enterpriseRetention.daysInvalid')} narrow>{(control) => <input {...control} className="ds-input" type="number" inputMode="numeric" min={MIN_ENTERPRISE_RETENTION_DAYS} max={MAX_ENTERPRISE_RETENTION_DAYS} step={1}
        value={text} onChange={(event) => { setDraft(event.target.value); setPreview(null); }} disabled={busy} />}</Field>
      <div className="ds-row">
        <button className="ds-btn ds-btn-1" disabled={busy || days === null || (data?.configured && days === data.days && !pending)}>{t('enterpriseRetention.save')}</button>
        <button type="button" className="ds-btn" disabled={busy || days === null} onClick={() => { if (days !== null) count.mutate(days); }}>{t('enterpriseRetention.preview')}</button>
        {data?.configured && <button type="button" className="ds-btn" disabled={busy} onClick={() => ask({ text: t('enterpriseRetention.removeConfirm'), action: t('enterpriseRetention.remove'), keep: t('enterpriseRetention.removeKeep'), run: () => remove.mutate() })}>{t('enterpriseRetention.remove')}</button>}
      </div>
    </form>;
  return <Section anchor="retention" title={t('enterpriseRetention.title')} lead={t('enterpriseRetention.note')} className="enterprise-retention"><div className="ds-stack ds-wide">
    <Read pending={view.isPending} shape={<><p><Line>{t('enterpriseRetention.none')}</Line></p>{editor}</>}>
    {data && !data.configured && <p>{t('enterpriseRetention.none')}</p>}
    {data?.configured && <div className="ds-stack ds-stack-s">
      {pending ? <>
        <p>{t('enterpriseRetention.pending', { date: dateTime(data.effective_at), days: String(data.days ?? '') })}</p>
        <p className="ds-meta">{data.previous_days ? t('enterpriseRetention.pendingPrevious', { days: String(data.previous_days) }) : t('enterpriseRetention.pendingNone')}</p>
      </> : <p>{t('enterpriseRetention.current', { days: String(data.days ?? '') })}</p>}
      {data.last_run_at && <p className="ds-meta">{t('enterpriseRetention.lastRun', {
        date: dateTime(data.last_run_at), sessions: String(data.last_run_sessions ?? 0), reports: String(data.last_run_replaced_reports ?? 0),
      })}{data.last_run_failed ? ` ${t('enterpriseRetention.lastRunFailed', { failed: String(data.last_run_failed) })}` : ''}</p>}
    </div>}
    {editor}
    </Read>
    {preview && <Note level={preview.deletes_more ? 'warn' : 'info'} word={t('common.noteWord')} role="status">
      {preview.deletes_more
        ? <p>{t('enterpriseRetention.previewResult', { date: dateTime(preview.first_deletion_at), sessions: String(preview.sessions), reports: String(preview.replaced_reports), repositories: String(preview.repositories) })}</p>
        : <p>{t('enterpriseRetention.previewNow')}</p>}
      {preview.held_sessions > 0 && <p className="ds-small">{t('enterpriseRetention.previewHeld', { sessions: String(preview.held_sessions), repositories: String(preview.held_repositories) })}</p>}
    </Note>}
    <ErrorText error={error} />
    {(data || view.isPending) && <div className="ds-stack ds-wide">
      <h3>{t('enterpriseRetention.holdsTitle')}</h3>
      <p className="ds-meta ds-read">{t('enterpriseRetention.holdsNote')}</p>
      <Read pending={!data} shape={<RowsShape name={['ds-mono ds-any', 'acme-labs/ledger-core']} lines={[t('enterpriseRetention.notHeld')]} acts={owner && <ButtonShape>{t('enterpriseRetention.hold')}</ButtonShape>} />}>{data && <>{data.repositories.length === 0 ? <p className="ds-soft">{t('enterpriseRetention.holdsNone')}</p> : <ul className="ds-rows enterprise-retention-holds">
        {data.repositories.map((repository) => { const name = retentionRepositoryName(repository); return <li key={repository.id}>
          <div><p className="ds-mono ds-any">{name}</p>
          <p className="ds-meta">{repository.hold ? t('enterpriseRetention.held', { date: date(repository.hold.held_at) }) : t('enterpriseRetention.notHeld')}</p></div>
          {owner && <div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => {
            const change = () => hold.mutate({ repository: repository.id, held: !repository.hold });
            if (repository.hold) ask({ text: t('enterpriseRetention.releaseConfirm', { name }), action: t('enterpriseRetention.release'), keep: t('deletions.releaseKeep'), run: change });
            else change();
          }}>{repository.hold ? t('enterpriseRetention.release') : t('enterpriseRetention.hold')}<span className="ds-vh"> {name}</span></button></div>}
        </li>; })}
      </ul>}
      {data.more_repositories && <p className="ds-meta">{t('enterpriseRetention.holdsMore')}</p>}</>}</Read>
    </div>}
    {sheet}{leaving}
  </div></Section>;
}
