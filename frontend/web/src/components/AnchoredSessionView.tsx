// AnchoredSessionView — one session: who spawned it, the parts it is cut into,
// the sessions spawned inside each part, the agents it exchanged calls with,
// and the whole conversation with a divider where each part begins.
import { useEffect, useMemo, useRef, useState } from 'react';
import { replacePath, type AnchoredSelection } from '../route';
import type { AnchoredProvider, AnchoredSessionSummary, Repo } from '../types';
import { api, ApiError } from '../api';
import { useAnchoredEvents, useAnchoredSession, useAnchoredSessionCalls, useSetAnchoredSessionArchived } from '../hooks';
import {
  ANCHORED_PROVIDERS, anchoredKey, anchoredOpenStarts, anchoredSessionName, anchoredPartIndex, anchoredPartners, anchoredParts, anchoredShortId, anchoredShortSha,
  anchoredStart, anchoredStream, type AnchoredIndex, type AnchoredPart, type AnchoredPartner,
} from '../anchoredSessions';
import { DocumentReadScope } from '../documentReadScope';
import { DocumentEventReaderContext, type DocumentEventReader } from '../documentEventReader';
import { when } from '../timeFormat';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import { CopyCommand } from './CopyCommand';
import { WorkedIn } from './WorkedIn';
import { EventStream } from './EventStream';
import { AgentExchangeContext, type AgentExchangeLinks } from './AgentExchangeRow';
import { CONVERSATION_MODES, DEFAULT_CONVERSATION_MODE, conversationItems, type ConversationMode } from '../conversationView';
import { delegateResultCandidates, messageText, notificationName, taskNotificationCall, workflowMessage } from '../agentExchange';
import { copiedCommand } from '../telemetry/events';
import { computerText } from '../computerName';

type Href = (selection?: AnchoredSelection) => string;

export function AnchoredSessionView({ repo, provider, sessionId, segment, rest, event, view, index, href, manage = false }: {
  repo: Repo; provider: AnchoredProvider; sessionId: string; segment?: number; rest?: boolean; index: AnchoredIndex; href: Href;
  /** The event a link points to, as a search hit: the conversation is read and scrolled to it. */
  event?: number;
  /** How the conversation is shown, when the address says it. */
  view?: 'prompts' | 'all';
  /** True for a reader who manages the repository and so archives and restores any member's session. */
  manage?: boolean;
}) {
  const t = useT();
  // An archived session is in no list of the index but the one of archived sessions.
  const listed = index.sessions.get(anchoredKey(provider, sessionId)) ?? index.archived.get(anchoredKey(provider, sessionId));
  const archive = useSetAnchoredSessionArchived();
  const [confirming, setConfirming] = useState(false);
  // The conversation opens with only what was said; the work behind an answer opens on demand. The address keeps another choice.
  const mode: ConversationMode = view ?? DEFAULT_CONVERSATION_MODE;
  // The session's first prompt, once the conversation is read from its beginning: what the session is about.
  const [lead, setLead] = useState<string>();
  const [allParts, setAllParts] = useState(false);
  const sessionQ = useAnchoredSession(repo.id, provider, sessionId, listed?.revision);
  const body = sessionQ.data?.body;
  const parts = useMemo(() => (body ? anchoredParts(body) : []), [body]);
  // Another member's session is read as far as it is open; its agent calls stay with its uploader.
  const shared = Boolean(listed?.shared);
  // The calls a session received sit in other sessions' reports; the server gathers both directions.
  // Until that answer arrives, the calls this session made are shown from its own report.
  const reports = useMemo(() => [...index.sessions.values()].reduce((sum, summary) => sum + summary.revision, index.sessions.size), [index.sessions]);
  const callsQ = useAnchoredSessionCalls(repo.id, shared ? null : provider, shared ? null : sessionId, String(reports));
  const partners = useMemo(() => anchoredPartners(sessionId, callsQ.data ?? body?.agent_calls ?? []), [sessionId, callsQ.data, body]);
  if (sessionQ.isLoading) return <div className="skel" role="status" aria-label={t('anchored.loading')} style={{ height: 120 }} />;
  if (sessionQ.error || !body) {
    // A session the server does not have cannot come back by reading it again; a failed read can.
    const missing = !sessionQ.error || (sessionQ.error instanceof ApiError && sessionQ.error.status === 404);
    return missing ? (
      <p role="alert" className="err anchor-session-missing" title={sessionQ.error?.message}>
        {t('anchored.sessionMissing')} <AppLink href={href({ kind: 'all' })}>{t('anchored.allSessions')}</AppLink>
      </p>
    ) : (
      <p role="alert" className="err" title={sessionQ.error?.message}>
        {t('anchored.sessionReadFailed')} <button onClick={() => void sessionQ.refetch()}>{t('context.retryRead')}</button>
      </p>
    );
  }
  const key = anchoredKey(provider, sessionId);
  const summary = listed;
  // The page is headed by the name the lists give the session; its first prompt, when read, says what it began with.
  const name = anchoredSessionName(summary, place => t('anchored.notCommittedYet', { place })) ?? lead;
  const archivedAt = sessionQ.data?.archived_at ?? listed?.archived_at;
  // Its uploader archives and restores a session, and so does whoever manages the repository.
  const mayArchive = Boolean(listed) && (!shared || manage);
  const setArchived = (archived: boolean) => archive.mutate({ repoId: repo.id, provider, sessionId, archived }, { onSuccess: () => setConfirming(false) });
  const children = index.children.get(key) ?? [];
  // The parent at the part it spawned this session in, when the reader may open it.
  const parentHref = body.parent && index.sessions.has(anchoredKey(provider, body.parent)) ? href({ kind: 'session', provider, id: body.parent,
    ...(summary?.spawned_in?.segment_no ? { segment: summary.spawned_in.segment_no } : summary?.spawned_in?.uncommitted ? { rest: true as const } : {}) }) : undefined;
  const first = anchoredPartIndex(parts, segment, rest);
  // There is a conversation to show from the first part on.
  const readable = Boolean(body.content) && anchoredStart(parts, first) !== undefined;
  const session = (part?: AnchoredPart): Extract<AnchoredSelection, { kind: 'session' }> => ({
    kind: 'session', provider, id: sessionId,
    ...(part?.kind === 'segment' ? { segment: part.no } : part?.kind === 'uncommitted' ? { rest: true as const } : {}),
    ...(view ? { view } : {}),
  });
  const setMode = (next: ConversationMode) => {
    replacePath(href({ kind: 'session', provider, id: sessionId, ...(segment ? { segment } : rest ? { rest: true as const } : {}),
      ...(event !== undefined ? { event } : {}), ...(next !== DEFAULT_CONVERSATION_MODE ? { view: next as 'prompts' | 'all' } : {}) }));
  };
  // A session that made no commit has only the part a commit would have closed.
  const restLabel = body.segments.length === 0 ? t('anchored.noCommitYet') : t('anchored.afterLastCommit');
  // A long list of segments shows the open one and those next to it until all are asked for.
  const shownParts = allParts || parts.length <= 5 ? parts.map((part, position) => ({ part, position }))
    : parts.map((part, position) => ({ part, position })).filter(({ position }) => Math.abs(position - first) <= 1);
  return (
    <article className="anchor-session">
      <header className="anchor-session-head">
        <p className="anchor-crumb">
          <AppLink href={href({ kind: 'all' })}>{t('anchored.allSessions')}</AppLink> /{' '}
          <span className="anchor-provider" style={{ color: ANCHORED_PROVIDERS[provider]?.ink }}>{ANCHORED_PROVIDERS[provider]?.name ?? provider}</span>{' '}
          <code title={sessionId}>{name ? anchoredShortId(sessionId) : sessionId}</code>
        </p>
        {name && <h4 className="anchor-title">{name}</h4>}
        {lead && lead !== name && <p className="anchor-card-meta anchor-session-lead">{t('anchored.firstPrompt', { text: lead })}</p>}
        {shared && (
          <p className="anchor-card-meta anchor-shared">{t('anchored.sharedBy', { name: listed?.uploader_name || t('anchored.aMember') })}</p>
        )}
        <p className="anchor-card-meta">
          {body.machine && <><em>{computerText(body.machine, listed?.uploader_display_name || listed?.uploader_name, t('anchored.aMember'), t)}</em> · </>}
          {body.started_at && <time dateTime={body.started_at}>{when(body.started_at)}</time>}
          {body.ended_at && <> – <time dateTime={body.ended_at}>{when(body.ended_at)}</time></>}
          {(body.started_at || body.ended_at) && ' · '}
          <span title={t('anchored.sessionCountsHint', { records: body.records })}>
            {t('anchored.commandCount', { count: body.commands })} · {t('anchored.segmentCount', { count: body.segments.length })}
          </span>
        </p>
        {body.parent && (
          <p className="anchor-card-meta anchor-spawned-by">
            {t('anchored.spawnedBy')}{' '}
            {parentHref ? (
              <AppLink href={parentHref}>
                <code>{anchoredShortId(body.parent)}</code>
              </AppLink>
            ) : (
              <code title={t('anchored.parentNotReported')}>{anchoredShortId(body.parent)}</code>
            )}
            {/* Where in the parent it started; how that was found is said on demand. */}
            {summary?.spawned_in && (
              <>{' '}<span title={t(`anchored.spawn_${summary.spawned_in.rule}`)}>
                {summary.spawned_in.segment_no ? t('anchored.spawnedInSegment', { no: summary.spawned_in.segment_no }) : t('anchored.spawnedAfterLastCommit')}
              </span></>
            )}
          </p>
        )}
        {body.copied_records > 0 && <p className="anchor-card-meta">{t('anchored.copiedRecords', { count: body.copied_records })}</p>}
        {archivedAt && (
          <p className="anchor-card-meta anchor-archived-note">
            <span className="ref-badge archived">{t('anchored.archivedBadge')}</span>{' '}
            {t('anchored.archivedNote')} <time dateTime={archivedAt}>{when(archivedAt)}</time>
          </p>
        )}
        {mayArchive && (confirming ? (
          <p className="anchor-archive-confirm" role="group" aria-label={t(archivedAt ? 'anchored.restoreSession' : 'anchored.archiveSession')}>
            {t(archivedAt ? 'anchored.restoreWarning' : 'anchored.archiveWarning')}{' '}
            {!archivedAt && <span className="anchor-archive-remove">{t('anchored.archiveNotRemove')} <CopyCommand text={`cxt segments remove ${provider} ${sessionId} --yes`}  onCopy={copiedCommand('segments_remove')} /></span>}{' '}
            <button type="button" disabled={archive.isPending} onClick={() => setArchived(!archivedAt)}>
              {archive.isPending ? t('anchored.archiveSaving') : t(archivedAt ? 'anchored.restoreSession' : 'anchored.archiveSession')}
            </button>{' '}
            <button type="button" className="ghost" disabled={archive.isPending} onClick={() => setConfirming(false)}>{t('common.cancel')}</button>
          </p>
        ) : (
          <p className="anchor-archive-ask">
            <button type="button" className="ghost" onClick={() => { archive.reset(); setConfirming(true); }}>
              {t(archivedAt ? 'anchored.restoreSession' : 'anchored.archiveSession')}
            </button>
          </p>
        ))}
        {archive.error && <p role="alert" className="err">{archive.error.message}</p>}
      </header>

      <section className="anchor-parts" aria-label={t('anchored.parts')}>
        <h5 className="label">{t('anchored.parts')}</h5>
        <p className="anchor-lead">{t('anchored.partsLead')}</p>
        <ol>
          {shownParts.map(({ part, position }) => {
            const spawned = children.filter(child => (part.kind === 'segment' ? child.spawned_in?.segment_no === part.no : child.spawned_in?.uncommitted));
            return (
              <li key={part.kind + part.no} className={position === first ? 'on' : part.hidden ? 'hidden' : undefined}>
                {part.hidden ? (
                  <>
                    <span>{t('anchored.segmentNo', { no: part.no })}</span>
                    <span className="ref-badge pending">{t('anchored.notOpen')}</span>
                  </>
                ) : (
                  <>
                    <AppLink href={href(session(part))}>{part.kind === 'segment' ? t('anchored.segmentNo', { no: part.no }) : restLabel}</AppLink>
                    {!part.partial && <span className="anchor-card-meta"> · {t('anchored.commandCount', { count: part.range.commands })}</span>}
                    {part.partial && <span className="ref-badge pending">{t('anchored.partlyOpen')}</span>}
                    {part.origin && <span className="anchor-card-meta"> · <WorkedIn origin={part.origin} /></span>}
                  </>
                )}
                {part.commits.map(commit => (
                  <AppLink key={commit.sha} className="anchor-part-commit" href={href({ kind: 'commit', sha: commit.sha })}>
                    <code>{anchoredShortSha(commit.sha)}</code> {commit.subject}
                  </AppLink>
                ))}
                {part.places.map(place => (
                  <span key={place.worktree + '\n' + (place.branch ?? '')} className="anchor-part-place">
                    <AppLink href={href({ kind: 'worktree', name: place.worktree, ...(body.machine ? { machine: body.machine } : {}) })}>{place.worktree}</AppLink>
                    {place.branch && <AppLink className="ref-badge branch" href={href({ kind: 'branch', name: place.branch })}>{place.branch}</AppLink>}
                    {place.removed && <span className="ref-badge archived">{t('anchored.removedWorktree')}</span>}
                  </span>
                ))}
                {part.unplaced && <span className="ref-badge pending">{t('anchored.unplaced')}</span>}
                {spawned.length > 0 && (
                  <details className="anchor-part-spawned">
                    <summary>{t('anchored.spawnedCount', { count: spawned.length })}</summary>
                    {t('anchored.spawnedHere')}{' '}
                    {spawned.map(child => (
                      <AppLink key={child.session_id} href={href({ kind: 'session', provider: child.provider, id: child.session_id })} title={child.session_id}>
                        <code>{anchoredShortId(child.session_id)}</code>
                      </AppLink>
                    ))}
                  </details>
                )}
              </li>
            );
          })}
        </ol>
        {shownParts.length < parts.length && (
          <button type="button" className="ghost anchor-parts-more" onClick={() => setAllParts(true)}>{t('anchored.showAllParts', { count: parts.length })}</button>
        )}
        {children.some(child => !child.spawned_in) && (
          <p className="anchor-card-meta">
            {t('anchored.spawnedUnplaced')}{' '}
            {children.filter(child => !child.spawned_in).map(child => (
              <AppLink key={child.session_id} href={href({ kind: 'session', provider: child.provider, id: child.session_id })} title={child.session_id}>
                <code>{anchoredShortId(child.session_id)}</code>
              </AppLink>
            ))}
          </p>
        )}
      </section>

      {partners.length > 0 && <AgentCalls partners={partners} provider={provider} index={index} href={href} />}

      <section className="viewer anchor-conversation" aria-label={t('anchored.conversation')}
        style={{ ['--assistant-ink' as string]: ANCHORED_PROVIDERS[provider]?.ink ?? 'var(--text)' } as React.CSSProperties}>
        {(first > 0 || readable) && (
          <p className="anchor-card-meta anchor-conversation-head">
            {first > 0 && <AppLink href={href(session())}>{t('anchored.fromStart')}</AppLink>}
            {readable && (
              <select className="view-mode" aria-label={t('anchored.viewMode')} title={t('anchored.viewModeHint')} value={mode}
                onChange={change => setMode(change.target.value as ConversationMode)}>
                {CONVERSATION_MODES.map(value => <option key={value} value={value}>{t(`anchored.viewMode_${value}`)}</option>)}
              </select>
            )}
          </p>
        )}
        {readable && body.content ? (
          <AnchoredEvents key={first} repoId={repo.id} provider={provider} sessionId={sessionId} revision={listed?.revision ?? 0}
            total={body.content.events} parts={parts} first={first} mode={mode} target={event} onLead={setLead} restLabel={restLabel}
            exchanges={{ sub: body.sub, parent: body.parent, parentHref, children, index, href }} />
        ) : (
          <p className="empty-box">{t('anchored.noContent')}</p>
        )}
      </section>
    </article>
  );
}

// Where a part begins in the conversation: a heading, so that a screen reader says it and moves from one to the next.
function PartDivider({ part, restLabel }: { part: AnchoredPart; restLabel: string }) {
  const t = useT();
  return (
    <h4 className={part.hidden ? 'session-divider anchor-divider hidden' : 'session-divider anchor-divider'} data-part={part.kind === 'segment' ? part.no : 'rest'}>
      {part.kind === 'segment' ? t('anchored.segmentNo', { no: part.no }) : restLabel}
      {part.commits.map(commit => <code key={commit.sha}>{anchoredShortSha(commit.sha)}</code>)}
      {part.hidden && <span> · {t('anchored.notOpenYet')}</span>}
    </h4>
  );
}

// How long the first prompt may be as the session's title.
const LEAD_LENGTH = 80;

/** What a prompt says first, on one line and without Markdown marks, cut to a title's length. */
export function promptLead(text: string): string | undefined {
  const line = text.split('\n').map(value => value.replace(/^[#>\-*\s]+/, '').replace(/\*\*|__|`/g, '').trim()).find(value => value !== '');
  if (!line) return undefined;
  return line.length > LEAD_LENGTH ? `${line.slice(0, LEAD_LENGTH - 1).trimEnd()}…` : line;
}

/** Who the session's exchanges are with: its parent when it is a sub-session, and the sessions it spawned. */
interface AnchoredExchanges {
  sub: boolean; parent?: string; parentHref?: string; children: AnchoredSessionSummary[]; index: AnchoredIndex; href: Href;
}

function AnchoredEvents({ repoId, provider, sessionId, revision, total, parts, first, mode, target, onLead, restLabel, exchanges }: {
  repoId: string; provider: AnchoredProvider; sessionId: string; revision: number; total: number; parts: AnchoredPart[]; first: number; mode: ConversationMode;
  target?: number; onLead: (lead: string | undefined) => void; restLabel: string; exchanges: AnchoredExchanges;
}) {
  const t = useT();
  const start = anchoredStart(parts, first) ?? total;
  const starts = useMemo(() => anchoredOpenStarts(parts), [parts]);
  const query = useAnchoredEvents(repoId, provider, sessionId, revision, start, starts, start < total);
  const runs = useMemo(() => query.data?.pages ?? [], [query.data]);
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
  const hash = `anchored:${provider}/${sessionId}@${revision}`;
  const reader = useMemo<DocumentEventReader>(() => ({
    key: hash,
    event: (position, signal) => api.anchoredEvent(repoId, provider, sessionId, position, signal),
    fragment: (position, offset, signal) => api.anchoredEventFragment(repoId, provider, sessionId, position, offset, signal),
  }), [hash, repoId, provider, sessionId]);
  const more = useRef<HTMLButtonElement>(null);
  const { hasNextPage, isFetching, fetchNextPage } = query;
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
  useEffect(() => onLead(lead), [lead, onLead]);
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
      {anchoredStream(runs, parts, first).map(item => item.kind === 'divider'
        ? <PartDivider key={`divider:${item.part.kind}:${item.part.no}`} part={item.part} restLabel={restLabel} />
        : <EventStream key={`events:${item.part.kind}:${item.part.no}`} events={item.events} repoId={repoId} hash={hash} mode={mode}
          continues={item.part.firstEvent > 0} target={target} />)}
      {isFetching && <p role="status">{t('context.loadingEvents')}</p>}
      {query.error && (
        <p role="alert" className="err" title={query.error.message}>
          {t('anchored.conversationReadFailed')} <button onClick={() => void (runs.length ? fetchNextPage() : query.refetch())}>{t('context.retryRead')}</button>
        </p>
      )}
      {hasNextPage && !isFetching && !query.error && (
        <button ref={more} className="ghost" onClick={() => void fetchNextPage()}>{t('anchored.loadMore')}</button>
      )}
    </AgentExchangeContext.Provider>
    </DocumentReadScope.Provider>
    </DocumentEventReaderContext.Provider>
  );
}

/** Recorded calls between agents: first the other party, then the calls exchanged with it. */
function AgentCalls({ partners, provider, index, href }: { partners: AnchoredPartner[]; provider: AnchoredProvider; index: AnchoredIndex; href: Href }) {
  const t = useT();
  const [selected, setSelected] = useState('');
  const partner = partners.find(entry => entry.id === selected);
  return (
    <section className="anchor-calls" aria-label={t('anchored.agentCalls')}>
      <h5 className="label">{t('anchored.agentCalls')}</h5>
      <ul className="anchor-partners">
        {partners.map(entry => (
          <li key={entry.id}>
            <button className={`dl-btn${entry.id === selected ? ' on' : ''}`} aria-pressed={entry.id === selected} onClick={() => setSelected(entry.id === selected ? '' : entry.id)} title={entry.id}>
              {anchoredShortId(entry.id)} · {t('anchored.callCounts', { sent: entry.sent, received: entry.received })}
            </button>
          </li>
        ))}
      </ul>
      {partner && (
        <>
          <p className="anchor-card-meta">
            {index.sessions.has(anchoredKey(provider, partner.id))
              ? <AppLink href={href({ kind: 'session', provider, id: partner.id })}>{t('anchored.openPartner')} <code>{anchoredShortId(partner.id)}</code></AppLink>
              : t('anchored.partnerNotReported')}
          </p>
          <ol className="anchor-call-list">
            {partner.calls.map((call, position) => (
              <li key={position}>
                <span className="ref-badge">{call.from === partner.id ? t('anchored.callReceived') : t('anchored.callSent')}</span>
                <code>{call.tool}</code>
                {call.status && <em>{call.status}</em>}
                {call.at && <time dateTime={call.at}>{when(call.at, true)}</time>}
              </li>
            ))}
          </ol>
        </>
      )}
    </section>
  );
}
