// The conversation of a session from one of its parts on, read page by page: the whole rest of it with a divider where
// each part begins, or that one part alone.
import { Fragment, useEffect, useMemo, useRef, type ReactNode } from 'react';
import type { AnchoredSelection } from '../route';
import type { AnchoredProvider, AnchoredSessionSummary, AnchoredShown } from '../types';
import { api } from '../api';
import { useAnchoredEvents } from '../hooks';
import { anchoredKey, anchoredNextStart, anchoredOpenStarts, anchoredShortSha, anchoredStart, anchoredStream, promptLead, type AnchoredIndex, type AnchoredPart } from '../anchoredSessions';
import { conversationHash, openMark } from '../shownAnswers';
import { DocumentReadScope } from '../documentReadScope';
import { DocumentEventReaderContext, type DocumentEventReader } from '../documentEventReader';
import { useT } from '../i18n';
import { EventStream } from './EventStream';
import { ConversationShape, Part } from './RepositoryShapes';
import { LoadingNote } from './Skeleton';
import { ToolsUsed } from './ToolsUsed';
import { AgentExchangeContext, type AgentExchangeLinks } from './AgentExchangeRow';
import { conversationItems, type ConversationMode } from '../conversationView';
import { delegateResultCandidates, messageText, notificationName, taskNotificationCall, workflowMessage } from '../agentExchange';

type Href = (selection?: AnchoredSelection) => string;

// Where a part begins in the conversation: a heading, so that a screen reader says it and moves from one to the next.
function PartDivider({ part, restLabel, says }: { part: AnchoredPart; restLabel: string; says?: string }) {
  const t = useT();
  return (
    <h4 className={part.hidden ? 'session-divider anchor-divider hidden' : 'session-divider anchor-divider'} data-part={part.kind === 'segment' ? part.no : 'rest'}>
      {part.kind === 'segment' ? t('anchored.segmentNo', { no: part.no }) : restLabel}
      {part.commits.map(commit => <code key={commit.sha}>{anchoredShortSha(commit.sha)}</code>)}
      {part.hidden && <span> · {t('anchored.notOpenYet')}</span>}
      {says && <span> · {says}</span>}
    </h4>
  );
}

/** Who the session's exchanges are with: its parent when it is a sub-session, and the sessions it spawned. */
export interface AnchoredExchanges {
  sub: boolean; parent?: string; parentHref?: string; children: AnchoredSessionSummary[]; index: AnchoredIndex; href: Href;
}

export function AnchoredEvents({ repoId, provider, sessionId, revision, total, parts, first, alone = false, shown, teamFrom, says, after, mode, target, onLead, restLabel, exchanges }: {
  repoId: string; provider: AnchoredProvider; sessionId: string; revision: number; total: number; parts: AnchoredPart[]; first: number; mode: ConversationMode;
  target?: number; onLead?: (lead: string | undefined) => void;
  /** Shows the first part alone, without its divider, and reads no further than its end. */
  alone?: boolean;
  /** What stands below the last event, once all of them are read. */
  after?: ReactNode;
  restLabel: string;
  /** What teammates of the session's author read of it before it is pushed, as the report says it to whoever reads it. */
  shown?: AnchoredShown;
  /** The event the reader's own session is shown to teammates from, where that is said. */
  teamFrom?: number;
  /** Who reads a part, where that is said. */
  says?: (part: AnchoredPart) => string | undefined;
  exchanges: AnchoredExchanges;
}) {
  const t = useT();
  const start = anchoredStart(parts, first) ?? total;
  const starts = useMemo(() => anchoredOpenStarts(parts), [parts]);
  // What another member reads can change without a new report.
  const open = useMemo(() => openMark(parts, shown), [parts, shown]);
  const query = useAnchoredEvents(repoId, provider, sessionId, revision, open, start, starts, start < total);
  // One part alone ends where its last event is, also when a page it is read with goes on past it.
  const end = alone && parts[first] ? parts[first].firstEvent + parts[first].events : Infinity;
  const pages = query.data?.pages;
  const runs = useMemo(() => (pages ?? []).map(page => (end === Infinity ? page : { ...page, events: page.events.filter(event => event.event_index! < end) })), [pages, end]);
  const { sub, parent, parentHref, children, index, href } = exchanges;
  // What the exchanges in the conversation are read with: every page read so far, in order.
  const events = useMemo(() => runs.flatMap(run => run.events), [runs]);
  const context = useMemo(() => {
    const calls = new Map<string, string>();
    for (const event of events) if (event.kind === 'tool_call' && event.call_id && event.tool_name) calls.set(event.call_id, event.tool_name);
    const workflow = sub && events.some(event => event.kind === 'message' && workflowMessage(messageText(event)));
    return { provider, sub, parent, workflow, calls };
  }, [events, provider, sub, parent]);
  // What they link to.
  const links = useMemo<AgentExchangeLinks>(() => {
    // The sub-sessions by the call that spawned them, when the server says which one it was.
    const childrenByCall = new Map<string, AnchoredSessionSummary[]>();
    for (const child of children) {
      const call = child.spawned_in?.call_id;
      if (call) childrenByCall.set(call, [...(childrenByCall.get(call) ?? []), child]);
    }
    const delegates = new Map<string, string>();
    const notified = new Set<string>();
    const workflowNames = new Map<string, string>();
    for (const event of events) {
      const description = event.kind === 'tool_call' && event.call_id && typeof event.input?.description === 'string' ? event.input.description : '';
      if (description) for (const child of childrenByCall.get(event.call_id!) ?? []) delegates.set(child.session_id, description);
      const text = event.kind === 'message' && !event.deferred ? messageText(event) : '';
      const call = text ? taskNotificationCall(text) : undefined;
      if (call) {
        notified.add(call);
        const summary = text.match(/<summary>([\s\S]*?)<\/summary>/)?.[1];
        const name = summary?.trim().startsWith('Dynamic workflow "') ? notificationName(summary.trim()) : undefined;
        if (name) workflowNames.set(call, name);
      }
    }
    const positions = new Map(events.map((event, position) => [event.event_index, position]));
    return {
      context,
      sessionHref: id => (index.sessions.has(anchoredKey(provider, id)) || index.archived.has(anchoredKey(provider, id)) ? href({ kind: 'session', provider, id }) : undefined),
      parentHref, childrenByCall, delegates, notified, workflowNames,
      resultCandidates: eventIndex => {
        const position = positions.get(eventIndex);
        return position === undefined ? [] : delegateResultCandidates(events, position);
      },
    };
  }, [events, context, provider, parentHref, children, index, href]);
  // The conversation is read by the session, never by its document's hash; this key stands for it in the cache.
  const hash = conversationHash(provider, sessionId, revision, open);
  const reader = useMemo<DocumentEventReader>(() => ({
    key: hash,
    event: (position, signal) => api.anchoredEvent(repoId, provider, sessionId, position, signal),
    fragment: (position, offset, signal) => api.anchoredEventFragment(repoId, provider, sessionId, position, offset, signal),
  }), [hash, repoId, provider, sessionId]);
  const more = useRef<HTMLButtonElement>(null);
  const { isFetching, fetchNextPage } = query;
  const last = pages?.at(-1);
  const hasNextPage = query.hasNextPage && (last === undefined || (anchoredNextStart(last, starts) ?? Infinity) < end);
  // The session's first prompt names it, when the conversation is read from its beginning.
  const lead = useMemo(() => {
    if (start !== 0 || !events.length) return undefined;
    const items = conversationItems(events, context);
    const prompt = events.find(event => {
      const item = items.get(event.event_index!);
      return item?.role === 'prompt' || item?.exchange?.fromParent;
    });
    const item = prompt ? items.get(prompt.event_index!) : undefined;
    return prompt ? promptLead(item?.exchange?.text ?? messageText(prompt)) : undefined;
  }, [start, events, context]);
  // Not before the first page is there, or cannot be read: until then the lead is unknown.
  const known = pages !== undefined || Boolean(query.error);
  useEffect(() => { if (known) onLead?.(lead); }, [known, lead, onLead]);
  // A link to one event reads the conversation as far as it, then brings it into view once.
  const reached = target === undefined || events.some(event => event.event_index! >= target);
  useEffect(() => {
    if (!reached && hasNextPage && !isFetching && !query.error) void fetchNextPage();
  }, [reached, hasNextPage, isFetching, query.error, fetchNextPage]);
  // The event last brought into view: another link into the same part, as the next search hit, is brought into view too.
  const scrolled = useRef<number>();
  useEffect(() => {
    if (target === undefined || scrolled.current === target || !reached) return;
    let frame = 0;
    let tries = 0;
    // A fold that holds the event opens a render later, so it is looked for over a few frames.
    const look = () => {
      const row = document.querySelector(`.anchor-conversation [data-event-index="${target}"]`);
      if (row) {
        scrolled.current = target;
        row.scrollIntoView({ block: 'center' });
      } else if (tries++ < 30) frame = requestAnimationFrame(look);
    };
    look();
    return () => cancelAnimationFrame(frame);
  }, [target, reached, events, mode]);
  // The next page is read when the end of what is shown scrolls into view.
  useEffect(() => {
    const node = more.current;
    if (!node || !hasNextPage || isFetching || typeof IntersectionObserver === 'undefined') return;
    const observer = new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) void fetchNextPage();
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, [hasNextPage, isFetching, fetchNextPage, runs.length]);
  return (
    <DocumentEventReaderContext.Provider value={reader}>
    <DocumentReadScope.Provider value={['anchored-events', repoId, hash, start]}>
    <AgentExchangeContext.Provider value={links}>
      {anchoredStream(runs, alone ? parts.slice(0, first + 1) : parts, first, teamFrom).map(item => {
        const key = `${item.kind}:${item.part.kind}:${item.part.no}`;
        if (item.kind === 'divider') return (
          <Fragment key={key}>
            {!alone && <PartDivider part={item.part} restLabel={restLabel} says={says?.(item.part)} />}
            {item.part.beforeHidden && <p className="session-left-out" data-left-out="before">{t('anchored.beforeHidden')}</p>}
            <ToolsUsed repoId={repoId} provider={provider} sessionId={sessionId} revision={revision} open={open} part={item.part} ready={pages !== undefined} />
          </Fragment>
        );
        if (item.kind === 'shown') return <p key={key} className="session-divider" data-shown-from={teamFrom}>{t('anchored.teamReadsFrom')}</p>;
        if (item.kind === 'gap') return <p key={`${key}:${item.at}`} className="session-left-out" data-left-out="between">{t('anchored.notShownHere')}</p>;
        const from = item.events[0].event_index!;
        return <EventStream key={`${key}:${from}`} events={item.events} repoId={repoId} hash={hash} mode={mode} continues={from > 0} target={target} />;
      })}
      {isFetching && (pages ? <LoadingNote text={t('context.loadingEvents')} /> : <Part shape={<ConversationShape />} />)}
      {query.error && (
        <p role="alert" className="ds-err" title={query.error.message}>
          {t('anchored.conversationReadFailed')} <button type="button" className="ds-btn ds-btn-s" onClick={() => void (runs.length ? fetchNextPage() : query.refetch())}>{t('context.retryRead')}</button>
        </p>
      )}
      {hasNextPage && !isFetching && !query.error && (
        <button ref={more} className="ds-btn" onClick={() => void fetchNextPage()}>{t('anchored.loadMore')}</button>
      )}
      {pages && !hasNextPage && !isFetching && !query.error && after}
    </AgentExchangeContext.Provider>
    </DocumentReadScope.Provider>
    </DocumentEventReaderContext.Provider>
  );
}

