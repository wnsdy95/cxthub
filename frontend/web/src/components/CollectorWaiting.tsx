/**
 * The pushes that came without a session and still wait for a computer with cxt to say it made them, and the
 * controls around that wait: stopping it for one computer, naming one's own computers, and how many days a push
 * waits in this repository.
 */
import { createContext, useContext, useEffect, useId, useState } from 'react';
import type { PushCollector, PushOriginView } from '../types';
import { clampWaitDays, collectorLabel, MAX_WAIT_DAYS, mayRename, mayStopWaiting, waitingPushes } from '../pushOrigins';
import { anchoredShortSha } from '../anchoredSessions';
import { hiddenComputerText } from '../computerName';
import { useNameCollector, useSetPushOriginWait, useStopWaitingForCollector } from '../hooks';
import { when } from '../timeFormat';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import { onEscape } from './fold';

/** What naming a collector, and acting on it, needs from the view around it. */
export interface CollectorContext {
  repoId: string;
  /** The title of a session as the reader's list of sessions shows it; nothing for one the reader does not have. */
  title: (provider: string, sessionId: string) => string | undefined;
  /** The reader is a member who may write, and the repository takes writes: the server takes a member's own rename and stop. */
  write: boolean;
  /** The reader also manages the repository: the server takes their stop for anyone's collector, and the wait period. */
  manage: boolean;
}
export const CollectorNaming = createContext<CollectorContext>({ repoId: '', title: () => undefined, write: false, manage: false });

/** A collector's name in words. */
export function useCollectorText(): (collector: PushCollector | undefined) => string {
  const t = useT();
  const { title } = useContext(CollectorNaming);
  return collector => {
    const label = collectorLabel(collector, title);
    switch (label.kind) {
      case 'cloud': return t('anchored.cloudCollector', { id: label.id });
      case 'computer': return hiddenComputerText(label.by || t('anchored.aMember'), label.number, t);
      case 'none': return t('anchored.originSomeComputer');
      default: return label.text;
    }
  };
}

/** A collector's name, and for the reader's own collector a way to rename it. */
export function CollectorName({ collector }: { collector: PushCollector }) {
  const t = useT();
  const text = useCollectorText();
  const { repoId, write } = useContext(CollectorNaming);
  const rename = useNameCollector();
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(collector.name ?? '');
  const field = useId();
  const own = mayRename(collector, write);
  if (!editing) {
    return (
      <span className="collector-name" data-collector={collector.id ?? ''}>
        <strong>{text(collector)}</strong>
        {own && (
          <> <button type="button" className="ds-btn ds-btn-s" onClick={() => { setDraft(collector.name ?? ''); rename.reset(); setEditing(true); }}>
            {t('anchored.collectorRename')}
          </button></>
        )}
      </span>
    );
  }
  const save = (name: string) => rename.mutate({ repoId, collectorId: collector.id as string, name: name.trim() }, { onSuccess: () => setEditing(false) });
  return (
    <form className="collector-rename" data-collector={collector.id ?? ''} onSubmit={event => { event.preventDefault(); save(draft); }}>
      <label htmlFor={field}>{t('anchored.collectorRenameLabel')}</label>
      <input id={field} className="ds-input" value={draft} maxLength={80} autoFocus placeholder={text({ ...collector, name: undefined })}
        onChange={event => setDraft(event.target.value)} onKeyDown={onEscape(() => setEditing(false))} />
      <button type="submit" className="ds-btn ds-btn-s ds-btn-1" disabled={rename.isPending}>{t('anchored.collectorRenameSave')}</button>
      {collector.name && <button type="button" className="ds-btn ds-btn-s" disabled={rename.isPending} onClick={() => save('')}>{t('anchored.collectorRenameClear')}</button>}
      <button type="button" className="ds-btn ds-btn-s" onClick={() => setEditing(false)}>{t('anchored.collectorRenameCancel')}</button>
      <p className="anchor-card-meta">{t('anchored.collectorRenameHint')}</p>
      {rename.error && <p role="alert" className="anchor-card-meta">{t('anchored.collectorRenameFailed')}</p>}
    </form>
  );
}

/** How many days a push waits, as a slider: whoever manages the repository moves it, everyone else reads it. */
function WaitDays({ days }: { days: number }) {
  const t = useT();
  const { repoId, manage: manager, write } = useContext(CollectorNaming);
  const manage = manager && write;
  const save = useSetPushOriginWait();
  const { mutate } = save;
  const [draft, setDraft] = useState(days);
  const field = useId();
  useEffect(() => setDraft(days), [days]);
  // A value is saved once the slider rests: a drag or a run of arrow keys saves once.
  useEffect(() => {
    if (!manage || draft === days) return;
    const timer = window.setTimeout(() => mutate({ repoId, days: draft }), 600);
    return () => window.clearTimeout(timer);
  }, [draft, days, manage, repoId, mutate]);
  const said = draft === 0 ? t('anchored.waitDaysNone') : t('anchored.waitDays', { count: draft });
  return (
    <div className="collector-wait" data-wait-days={days}>
      <label htmlFor={field}>{t('anchored.waitDaysLabel')}</label>
      <div className="collector-wait-row">
        <input id={field} type="range" min={0} max={MAX_WAIT_DAYS} step={1} value={draft} disabled={!manage}
          aria-valuetext={said} onChange={event => setDraft(clampWaitDays(Number(event.target.value)))} />
        <output htmlFor={field} aria-live="polite">{said}</output>
      </div>
      <p className="anchor-card-meta">{manage ? t('anchored.waitDaysHint') : t('anchored.waitDaysReadOnly')}</p>
      {save.isPending && <p className="anchor-card-meta" role="status">{t('anchored.waitDaysSaving')}</p>}
      {save.error && <p role="alert" className="anchor-card-meta">{t('anchored.waitDaysFailed')}</p>}
    </div>
  );
}

/** One collector a push waits for. */
function WaitedFor({ collector, waitEnds, pushes }: { collector: PushCollector; waitEnds: string; pushes: number }) {
  const t = useT();
  const { repoId, write, manage } = useContext(CollectorNaming);
  const stop = useStopWaitingForCollector();
  return (
    <li className="collector-waited" data-collector={collector.id ?? ''}>
      <CollectorName collector={collector} />
      <span className="anchor-card-meta">
        {collector.by && <>{t('anchored.collectorBy', { by: collector.by })} · </>}
        {collector.short_lived && <>{t('anchored.collectorShortLived')} · </>}
        {t('anchored.collectorHeard')} <time dateTime={collector.heard_at}>{when(collector.heard_at, true)}</time>
        {' · '}{t('anchored.collectorWaitEnds')} <time dateTime={waitEnds}>{when(waitEnds, true)}</time>
        {' · '}{t('anchored.collectorWaitedBy', { count: pushes })}
      </span>
      {mayStopWaiting(collector, write, manage) && (
        <button type="button" className="ds-btn ds-btn-s" disabled={stop.isPending} title={t('anchored.stopWaitingHint')}
          onClick={() => stop.mutate({ repoId, collectorId: collector.id as string })}>
          {t('anchored.stopWaiting')}
        </button>
      )}
      {stop.error && <p role="alert" className="anchor-card-meta">{t('anchored.stopWaitingFailed')}</p>}
    </li>
  );
}

/** How many waiting commits are listed before the rest are only counted. */
const WAITING_SHOWN = 10;

/**
 * The Waiting section at the top of the Sessions tab, shown while at least one push waits: the commits that wait, the
 * computers they wait for, and how long they wait.
 */
export function WaitingSection({ view, commitHref }: { view: PushOriginView | undefined; commitHref: (sha: string) => string }) {
  const t = useT();
  const { manage, write } = useContext(CollectorNaming);
  const waiting = waitingPushes(view);
  const heading = useId();
  if (!view) return null;
  const days = view.wait_days ?? 3;
  // While nothing waits, one line says so and how long a push would wait; whoever manages the repository changes it
  // there, so a wait of 0 days, after which nothing ever waits, can be raised again.
  if (waiting.pushes.length === 0) {
    return (
      <div className="anchor-wait-line" data-wait-line={days}>
        <p className="anchor-card-meta">
          {t('anchored.waitingNone')} · {days === 0 ? t('anchored.waitDaysNoneLine') : t('anchored.waitDaysLine', { count: days })}
        </p>
        {manage && write && (
          <details className="anchor-wait-change">
            <summary>{t('anchored.waitDaysChange')}</summary>
            <WaitDays days={days} />
          </details>
        )}
      </div>
    );
  }
  const hidden = waiting.pushes.length - WAITING_SHOWN;
  return (
    <section className="anchor-waiting" aria-labelledby={heading} data-waiting={waiting.pushes.length}>
      <h2 className="ds-h1" id={heading}>
        {t('anchored.waitingTitle')} <span className="ds-count">{waiting.pushes.length}</span>
      </h2>
      <p className="anchor-card-meta">{t('anchored.waitingLead')}</p>
      <h3 className="ds-lbl">{t('anchored.waitingCommits')}</h3>
      <ul className="anchor-waiting-commits">
        {waiting.pushes.slice(0, WAITING_SHOWN).map(push => (
          <li key={`${push.branch}\u0000${push.sha}`} data-waiting-commit={push.sha}>
            <AppLink href={commitHref(push.sha)}><code>{anchoredShortSha(push.sha)}</code></AppLink>{' '}
            <span className="ds-tag">{push.branch}</span>{' '}
            <span className="anchor-card-meta">
              {t('anchored.waitingPushed')} <time dateTime={push.at}>{when(push.at, true)}</time>
              {push.wait_until && <>{' · '}{t('anchored.collectorWaitEnds')} <time dateTime={push.wait_until}>{when(push.wait_until, true)}</time></>}
            </span>
          </li>
        ))}
      </ul>
      {hidden > 0 && <p className="anchor-card-meta">{t('anchored.waitingMore', { count: hidden })}</p>}
      <h3 className="ds-lbl">{t('anchored.waitingFor')}</h3>
      <ul className="anchor-waiting-collectors">
        {waiting.collectors.map(entry => (
          <WaitedFor key={entry.collector.id ?? `${entry.collector.by}\u0000${entry.collector.heard_at}`} collector={entry.collector}
            waitEnds={entry.waitEnds} pushes={entry.pushes} />
        ))}
      </ul>
      <WaitDays days={days} />
    </section>
  );
}
