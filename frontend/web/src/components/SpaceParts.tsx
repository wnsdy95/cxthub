// Small pieces shared by the account, organization and enterprise pages: an error a person can act
// on, a loading line, a not-found page with a way back, an audit list and dates without seconds.
import { useCallback, useId } from 'react';
import { useLocale, useT } from '../i18n';
import { formatDate, formatDateTime } from '../accountText';
import { useMe } from '../hooks';
import { AppLink } from './AppLink';
import { Failure } from './Failure';

/** Formats dates in the reader's language: `dateTime` with the minute, `date` alone. */
export function useDateFormat() {
  const locale = useLocale();
  return {
    dateTime: useCallback((value?: string) => formatDateTime(value, locale), [locale]),
    date: useCallback((value?: string) => formatDate(value, locale), [locale]),
  };
}

/** A failed request in words the reader can act on; the server's own words are folded away under them. */
export function ErrorText({ error }: { error: unknown }) {
  return error ? <Failure error={error} /> : null;
}

export function LoadingNote() {
  const t = useT();
  return <p className="ds-soft" role="status">{t('common.loadingLabel')}</p>;
}

/** The address names nothing this person can see. It says so and offers a way back. */
export function SpaceNotFound({ title, detail }: { title: string; detail?: string }) {
  const t = useT();
  const me = useMe().data;
  return <main className="ds-wrap ds-page-main"><section className="ds-empty" role="alert">
    <h1>{title}</h1>
    {detail && <p className="ds-mono ds-soft ds-any">{detail}</p>}
    <p className="ds-read">{t('profile.checkAddress')}</p>
    <AppLink className="ds-btn ds-btn-1" href={me ? `/${encodeURIComponent(me.username)}` : '/'}>{t(me ? 'profile.backToProfile' : 'profile.backHome')}</AppLink>
  </section></main>;
}

export interface AuditEntry { id: string; label: string; action: string; actor: string; actorId: string; target?: string; targetId?: string; reason?: string; correlation?: string; createdAt: string }

/** One audit list for organizations and enterprises: who did what, to what, and when. */
export function AuditList({ title, entries, loading, error, onExport, more }: {
  title: string;
  entries: AuditEntry[];
  loading: boolean;
  error: unknown;
  onExport: () => void;
  more?: { pending: boolean; load: () => void };
}) {
  const t = useT();
  const { dateTime } = useDateFormat();
  const id = useId();
  return <section className="ds-stack ds-wide" aria-labelledby={id}>
    <div className="ds-row ds-row-end"><h2 id={id}>{title}</h2>
      <button type="button" className="ds-btn ds-btn-s" disabled={!entries.length} onClick={onExport}>{t('organization.auditExport')}</button></div>
    <ErrorText error={error} />
    {loading ? <LoadingNote /> : entries.length === 0 ? !error && <p className="ds-soft">{t('organization.noAudit')}</p> : <ul className="ds-rows">
      {entries.map((entry) => <li key={entry.id}>
        <div>
          <p className="ds-name" title={entry.action}>{entry.label}</p>
          <p className="ds-meta ds-any"><span title={entry.actorId}>{t('auditLog.actor', { name: entry.actor })}</span>{entry.target && <> · <span title={entry.targetId}>{t('auditLog.target', { name: entry.target })}</span></>}</p>
          {entry.reason && <p className="ds-small ds-any">{entry.reason}</p>}
          {entry.correlation && <p className="ds-meta"><code className="ds-any">{entry.correlation}</code></p>}
        </div>
        <time className="ds-mono ds-soft" dateTime={entry.createdAt}>{dateTime(entry.createdAt)}</time>
      </li>)}
    </ul>}
    {more && <p><button type="button" className="ds-btn" disabled={more.pending} onClick={more.load}>{t('organization.auditMore')}</button></p>}
  </section>;
}

/** Saves audit records as JSON lines: the raw records, so nothing is lost in the words above. */
export function downloadAudit(name: string, records: unknown[]) {
  const url = URL.createObjectURL(new Blob([records.map((record) => JSON.stringify(record)).join('\n') + '\n'], { type: 'application/x-ndjson' }));
  const link = document.createElement('a'); link.href = url; link.download = name; link.click(); setTimeout(() => URL.revokeObjectURL(url), 1000);
}
