// Small pieces shared by the account, organization and enterprise pages: an error a person can act
// on, a loading line, a not-found page with a way back, an audit list and dates without seconds.
import { useCallback } from 'react';
import { useLocale, useT } from '../i18n';
import { errorText, formatDate, formatDateTime } from '../accountText';
import { useMe } from '../hooks';
import { AppLink } from './AppLink';

/** Formats dates in the reader's language: `dateTime` with the minute, `date` alone. */
export function useDateFormat() {
  const [locale] = useLocale();
  return {
    dateTime: useCallback((value?: string) => formatDateTime(value, locale), [locale]),
    date: useCallback((value?: string) => formatDate(value, locale), [locale]),
  };
}

/** A failed request in words the reader can act on. The server's own text stays in the tooltip. */
export function ErrorText({ error }: { error: unknown }) {
  const t = useT();
  if (!error) return null;
  return <p className="err" role="alert" title={error instanceof Error ? error.message : undefined}>{errorText(t, error)}</p>;
}

export function LoadingNote() {
  const t = useT();
  return <p className="hint" role="status">{t('common.loadingLabel')}</p>;
}

/** The address names nothing this person can see. It says so and offers a way back. */
export function SpaceNotFound({ title, detail }: { title: string; detail?: string }) {
  const t = useT();
  const me = useMe().data;
  return <div className="profile"><section className="space-not-found" role="alert">
    <h1>{title}</h1>
    {detail && <p><code>{detail}</code></p>}
    <p className="hint">{t('profile.checkAddress')}</p>
    <AppLink className="account-secondary-button" href={me ? `/${encodeURIComponent(me.username)}` : '/'}>{t(me ? 'profile.backToProfile' : 'profile.backHome')}</AppLink>
  </section></div>;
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
  return <section className="organization-panel">
    <div className="profile-section-head"><h2 className="profile-section">{title}</h2>
      <button type="button" className="ghost mini audit-export" disabled={!entries.length} onClick={onExport}>{t('organization.auditExport')}</button></div>
    <ErrorText error={error} />
    {loading ? <LoadingNote /> : entries.length === 0 ? <div className="empty-box">{t('organization.noAudit')}</div> : <div className="organization-audit-list">
      {entries.map((entry) => <div className="organization-audit-row" key={entry.id}>
        <strong title={entry.action}>{entry.label}</strong>
        <span title={entry.actorId}>{t('auditLog.actor', { name: entry.actor })}{entry.target && <> · <span title={entry.targetId}>{t('auditLog.target', { name: entry.target })}</span></>}</span>
        {entry.reason && <p>{entry.reason}</p>}
        <div className="organization-audit-meta">{entry.correlation && <code>{entry.correlation}</code>}<time dateTime={entry.createdAt}>{dateTime(entry.createdAt)}</time></div>
      </div>)}
    </div>}
    {more && <button type="button" className="ghost" disabled={more.pending} onClick={more.load}>{t('organization.auditMore')}</button>}
  </section>;
}

/** Saves audit records as JSON lines: the raw records, so nothing is lost in the words above. */
export function downloadAudit(name: string, records: unknown[]) {
  const url = URL.createObjectURL(new Blob([records.map((record) => JSON.stringify(record)).join('\n') + '\n'], { type: 'application/x-ndjson' }));
  const link = document.createElement('a'); link.href = url; link.download = name; link.click(); setTimeout(() => URL.revokeObjectURL(url), 1000);
}
