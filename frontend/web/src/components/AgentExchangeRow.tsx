// AgentExchangeRow — what one agent sent another: a request to a sub-agent, a
// workflow started, a message, a wait, a report, or a message received from
// the parent or another session. It is said, not work, so it is never folded
// away, and it has its own look: neither the person's prompt nor the agent's
// answer. Where the other side is an uploaded session the reader may open, the
// row links to it.
import { createContext, useContext, useMemo, useState, type ReactNode } from 'react';
import type { AnchoredSessionSummary, DocViewEvent } from '../types';
import { useT, type MsgKey } from '../i18n';
import { useDocEvent } from '../hooks';
import { DOCUMENT_RAW_EVENT_BYTES } from '../documentReads';
import { DocumentEventReaderContext, useDocumentEventReader, type DocumentEventReader } from '../documentEventReader';
import { anchoredShortId } from '../anchoredSessions';
import { agentExchangeOf, delegateResultOf, type AgentExchange, type AgentExchangeLabel, type ConversationContext, type DelegateResult } from '../agentExchange';
import { Markdown } from './Markdown';
import { AppLink } from './AppLink';

/**
 * What an exchange row links to, and what it is read with. `sessionHref` gives the page of a session the reader may
 * open, by its id. `childrenByCall` holds the sub-sessions by the parent's call that spawned them. `delegates` names
 * what each sub-session was asked to do, by its id. `resultCandidates` gives, for a delegate call by its event index,
 * the tool results that may be its own. `notified` holds the calls a task notification read so far is about, and
 * `workflowNames` the name each one's notification gives the workflow a call started.
 */
export interface AgentExchangeLinks {
  context: ConversationContext;
  sessionHref: (id: string) => string | undefined;
  parentHref?: string;
  childrenByCall: ReadonlyMap<string, AnchoredSessionSummary[]>;
  delegates?: ReadonlyMap<string, string>;
  resultCandidates?: (index: number) => DocViewEvent[];
  notified?: ReadonlySet<string>;
  workflowNames?: ReadonlyMap<string, string>;
}

export const AgentExchangeContext = createContext<AgentExchangeLinks>({ context: {}, sessionHref: () => undefined, childrenByCall: new Map() });

const LABELS: Record<AgentExchangeLabel, MsgKey> = {
  delegate: 'anchored.agentDelegate',
  workflow: 'anchored.agentWorkflow',
  messageOut: 'anchored.agentMessageOut',
  messageToSession: 'anchored.agentMessageToSession',
  messageIn: 'anchored.agentMessageIn',
  wait: 'anchored.agentWait',
  reportIn: 'anchored.agentReportIn',
  workflowReport: 'anchored.agentWorkflowReport',
  reportOut: 'anchored.agentReportOut',
  resultToWorkflow: 'anchored.agentResultToWorkflow',
  requestFromParent: 'anchored.agentRequestFromParent',
  messageFromParent: 'anchored.agentMessageFromParent',
  relayedRequest: 'anchored.agentRelayedRequest',
  fromSession: 'anchored.agentFromSession',
};
const STATUSES: Record<string, MsgKey> = {
  completed: 'anchored.agentStatus_completed',
  failed: 'anchored.agentStatus_failed',
  killed: 'anchored.agentStatus_killed',
  stopped: 'anchored.agentStatus_stopped',
  pending: 'anchored.agentStatus_pending',
};
/** Whether a status has a label of its own, in every language. */
export function knownStatus(status: string): boolean {
  return Object.hasOwn(STATUSES, status);
}
/** The i18n key of what an exchange row says it is. */
export function agentExchangeLabelKey(label: AgentExchangeLabel): MsgKey {
  return LABELS[label];
}
// The outcomes in which a sub-agent did not finish its work.
const UNFINISHED = new Set(['failed', 'killed', 'stopped']);
// Results of a delegate call read at most, to find its own.
const RESULT_READS = 3;

/**
 * A sub-agent's or a background task's status, marked when it did not finish its work. A badge with no label of its
 * own, as a sub-agent's type, shows as it is.
 */
export function StatusBadge({ status }: { status: string }) {
  const t = useT();
  return <span className={UNFINISHED.has(status) ? 'ref-badge failed' : 'ref-badge'}>{knownStatus(status) ? t(STATUSES[status]) : status}</span>;
}

type RowProps = { event: DocViewEvent; exchange: AgentExchange; repoId: string; hash: string };

// The reads a row makes by itself, to draw what its page gave it only in part, go one after another. Conversation pages
// and events share two read slots (documentReads.ts), so one of them is always free for the next page and for an event
// the reader opens, however many rows on the page read themselves.
let automaticTail: Promise<unknown> = Promise.resolve();

/** Runs `read` once the reads rows made by themselves before it are done. A read given up while it waits never starts. */
export function readByItself<T>(read: () => Promise<T>, signal?: AbortSignal): Promise<T> {
  const turn = automaticTail.then(() => {
    if (signal?.aborted) throw signal.reason ?? new DOMException('Aborted', 'AbortError');
    return read();
  });
  automaticTail = turn.catch(() => undefined);
  return turn;
}

// The reader the rows inside AutomaticReads were given, for what the reader opens there.
const RequestedReader = createContext<DocumentEventReader | null>(null);

/** Rows that read themselves: the events they read are read one after another, behind pages and what the reader opens. */
export function AutomaticReads({ children }: { children: ReactNode }) {
  const requested = useContext(RequestedReader);
  const reader = useDocumentEventReader();
  const automatic = useMemo<DocumentEventReader>(() => ({
    key: reader.key,
    event: (index, signal) => readByItself(() => reader.event(index, signal), signal),
    fragment: (index, offset, signal) => readByItself(() => reader.fragment(index, offset, signal), signal),
  }), [reader]);
  if (requested) return <>{children}</>;
  return (
    <RequestedReader.Provider value={reader}>
      <DocumentEventReaderContext.Provider value={automatic}>{children}</DocumentEventReaderContext.Provider>
    </RequestedReader.Provider>
  );
}

/** What the reader opens is read at once, also inside a row that reads itself. */
export function RequestedReads({ children }: { children: ReactNode }) {
  const requested = useContext(RequestedReader);
  if (!requested) return <>{children}</>;
  return (
    <RequestedReader.Provider value={null}>
      <DocumentEventReaderContext.Provider value={requested}>{children}</DocumentEventReaderContext.Provider>
    </RequestedReader.Provider>
  );
}

/**
 * An exchange. An event its page deferred is read once and drawn from what it holds; `plain` draws it when it turns
 * out to be no exchange, and `fallback` when it cannot be read.
 */
export function AgentExchangeRow({ plain, fallback, ...props }: RowProps & { plain: (event: DocViewEvent) => ReactNode; fallback: ReactNode }) {
  if (props.event.deferred) return <DeferredExchange {...props} plain={plain} fallback={fallback} />;
  return <ExchangeView {...props} />;
}

function DeferredExchange({ event, exchange, repoId, hash, plain, fallback }: RowProps & { plain: (event: DocViewEvent) => ReactNode; fallback: ReactNode }) {
  const t = useT();
  const { context } = useContext(AgentExchangeContext);
  const query = useDocEvent(repoId, hash, event.event_index!);
  if (query.isError || query.data?.deferred) return <>{fallback}</>;
  if (!query.data) return <ExchangeView event={event} exchange={exchange} repoId={repoId} hash={hash} status={t('context.loadingEvents')} />;
  const full = { ...query.data, event_index: event.event_index };
  const read = agentExchangeOf(full, context);
  return read ? <ExchangeView event={full} exchange={read} repoId={repoId} hash={hash} /> : <>{plain(full)}</>;
}

function ExchangeView({ event, exchange, repoId, hash, status }: RowProps & { status?: string }) {
  const t = useT();
  const links = useContext(AgentExchangeContext);
  const spawned = exchange.callId ? links.childrenByCall.get(exchange.callId) ?? [] : [];
  // What the exchange is about: its own title, what its sub-agent was asked, the name the workflow's report gives it, what
  // the call says of itself, and at least which sub-agent it is.
  const title = exchange.title ?? (exchange.label === 'reportIn' && exchange.peer ? links.delegates?.get(exchange.peer) : undefined)
    ?? (exchange.label === 'workflow' && exchange.callId ? links.workflowNames?.get(exchange.callId) : undefined) ?? exchange.name
    ?? (exchange.label === 'reportIn' && exchange.peer ? t('anchored.subAgentNamed', { id: anchoredShortId(exchange.peer) }) : undefined);
  // A sub-agent a task notification reports on ran in the background: its call's result only says it was launched, so
  // it is not read once the call already links its sub-session.
  const known = exchange.callId !== undefined && spawned.length > 0 && links.notified?.has(exchange.callId);
  const probe = exchange.kind === 'delegate' && exchange.callId && !event.deferred && links.context.provider !== 'codex' && !known
    ? links.resultCandidates?.(event.event_index!) ?? [] : [];
  return (
    <div className={`msg agent ${exchange.direction}`} data-agent-exchange={exchange.kind} data-agent-label={exchange.label}>
      <span className="msg-role">{t('anchored.agentRole')}</span>
      <div className="msg-body">
        <p className="agent-head">
          <span className="agent-label">{t(LABELS[exchange.label])}</span>
          {title && <strong>{title}</strong>}
          {exchange.badge && <StatusBadge status={exchange.badge} />}
          {exchange.agentType && <span className="agent-kind">{t('anchored.agentKind', { type: exchange.agentType })}</span>}
          <ExchangeLinks exchange={exchange} spawned={spawned} />
          {status && <span role="status">{status}</span>}
        </p>
        {exchange.text && <AgentText text={exchange.text} json={exchange.json} />}
        {exchange.cut && <p className="agent-note">{t('anchored.workflowReportCut')}</p>}
        {exchange.frame && (
          <details className="tool-more agent-frame">
            <summary>{t('anchored.showFrame')}</summary>
            <pre>{exchange.frame}</pre>
          </details>
        )}
        {exchange.script && (
          <details className="tool-more agent-script">
            <summary>{t('anchored.viewScript')}</summary>
            <pre>{exchange.script}</pre>
          </details>
        )}
        {probe.length > 0 && (
          <DelegateResultProbe callId={exchange.callId!} candidates={probe} repoId={repoId} hash={hash} reads={0} linked={spawned.length > 0} />
        )}
      </div>
    </div>
  );
}

/** Where an exchange leads: the sub-sessions it is about, the other agent, or the parent. */
function ExchangeLinks({ exchange, spawned }: { exchange: AgentExchange; spawned: AnchoredSessionSummary[] }) {
  const t = useT();
  const links = useContext(AgentExchangeContext);
  if (exchange.peers?.length) return <PeerLinks peers={exchange.peers} />;
  switch (exchange.label) {
    case 'delegate':
    case 'workflow':
    case 'workflowReport':
      return <ChildLinks spawned={spawned} many={exchange.label !== 'delegate'} />;
    case 'reportIn':
      if (exchange.callId) return <ChildLinks spawned={spawned} many={spawned.length > 1} />;
      return exchange.peer ? <SessionLink id={exchange.peer} /> : null;
    case 'messageOut':
      return exchange.peer ? <SessionLink id={exchange.peer} /> : null;
    case 'messageIn':
    case 'wait':
      return exchange.peer ? <SessionLink id={exchange.peer} short /> : null;
    case 'reportOut':
    case 'resultToWorkflow':
    case 'requestFromParent':
    case 'messageFromParent':
    case 'relayedRequest':
      return links.parentHref ? <AppLink className="agent-link" href={links.parentHref}>{t('anchored.openParentSession')}</AppLink> : null;
    default:
      return null;
  }
}

/** The sub-sessions a call spawned: one is opened by name; several, a workflow's, are counted and listed by their ids. */
function ChildLinks({ spawned, many }: { spawned: AnchoredSessionSummary[]; many: boolean }) {
  const t = useT();
  const { sessionHref, delegates } = useContext(AgentExchangeContext);
  if (!spawned.length) return null;
  if (!many && spawned.length === 1) {
    const href = sessionHref(spawned[0].session_id);
    return href ? <AppLink className="agent-link" href={href} title={spawned[0].session_id}>{t('anchored.openSubSession')}</AppLink> : null;
  }
  return (
    <span className="agent-children">
      {t('anchored.workflowAgents', { count: spawned.length })}{' '}
      {spawned.map(child => {
        const href = sessionHref(child.session_id);
        // A sub-agent is named by what it was asked, when its call is read; otherwise by its id.
        const asked = delegates?.get(child.session_id);
        const name = asked ? <span>{asked}</span> : <code>{anchoredShortId(child.session_id)}</code>;
        return href ? <AppLink key={child.session_id} href={href} title={child.session_id}>{name}</AppLink>
          : <span key={child.session_id} title={child.session_id}>{name}</span>;
      })}
    </span>
  );
}

/** Another agent by its session id: a link when the reader may open its session, otherwise a note that it is not open. */
function SessionLink({ id, short = false }: { id: string; short?: boolean }) {
  const t = useT();
  const { sessionHref } = useContext(AgentExchangeContext);
  const href = sessionHref(id);
  if (short) return href ? <AppLink href={href} title={id}><code>{anchoredShortId(id)}</code></AppLink> : <code title={id}>{anchoredShortId(id)}</code>;
  return href ? <AppLink className="agent-link" href={href} title={id}>{t('anchored.openSubSession')}</AppLink>
    : <span className="agent-missing" title={id}>{t('anchored.subSessionNotReported')}</span>;
}

function PeerLinks({ peers }: { peers: string[] }) {
  return <span className="agent-children">{peers.map(peer => <SessionLink key={peer} id={peer} short />)}</span>;
}

/** What was said, as Markdown, or JSON as it is. A long one is shown in part until asked for in full. */
export function AgentText({ text, json = false }: { text: string; json?: boolean }) {
  return <Clamp text={text}>{json ? <pre>{text}</pre> : <Markdown text={text} />}</Clamp>;
}

/** What draws `text`, shown in part when the text is long, with a button that shows all of it. */
export function Clamp({ text, children }: { text: string; children: ReactNode }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const long = text.length > 800 || text.split('\n').length > 10;
  return (
    <>
      <div className={long && !open ? 'agent-text clamped' : 'agent-text'}>{children}</div>
      {long && (
        <button type="button" className="agent-more" aria-expanded={open} onClick={() => setOpen(value => !value)}>
          {t(open ? 'anchored.showLess' : 'anchored.showAll')}
        </button>
      )}
    </>
  );
}

type ProbeProps = { callId: string; candidates: DocViewEvent[]; repoId: string; hash: string; reads: number; linked: boolean };

/**
 * A delegate call's own result, found among the tool results after it: one already read is looked at, a deferred one
 * is read, at most three, and the search stops at the result whose call id is the call's.
 */
function DelegateResultProbe({ candidates, ...props }: ProbeProps) {
  const [next, ...rest] = candidates;
  if (!next || props.reads >= RESULT_READS) return null;
  if (!next.deferred) return next.call_id === props.callId ? <DelegateResultView result={delegateResultOf(next)} linked={props.linked} />
    : <DelegateResultProbe {...props} candidates={rest} />;
  if ((next.event_bytes ?? 0) > DOCUMENT_RAW_EVENT_BYTES) return <DelegateResultProbe {...props} candidates={rest} />;
  return <DelegateResultRead {...props} event={next} rest={rest} />;
}

function DelegateResultRead({ event, rest, ...props }: Omit<ProbeProps, 'candidates'> & { event: DocViewEvent; rest: DocViewEvent[] }) {
  const query = useDocEvent(props.repoId, props.hash, event.event_index!);
  if (!query.data) return null;
  if (!query.data.deferred && query.data.call_id === props.callId) return <DelegateResultView result={delegateResultOf(query.data)} linked={props.linked} />;
  return <DelegateResultProbe {...props} candidates={rest} reads={props.reads + 1} />;
}

/**
 * The report a delegate call's result holds, and the sub-session it names when no spawn record linked one; or the
 * tool's error, when it refused the call and no sub-agent ran.
 */
function DelegateResultView({ result, linked }: { result: DelegateResult; linked: boolean }) {
  const t = useT();
  if (result.error) {
    return (
      <div className="agent-report" data-agent-error="">
        <p className="agent-head"><span className="ref-badge failed">{t('anchored.agentCallFailed')}</span></p>
        <AgentText text={result.error} json />
      </div>
    );
  }
  const link = !linked && result.agentId ? <SessionLink id={result.agentId} /> : null;
  if (!result.report) return link ? <p className="agent-head">{link}</p> : null;
  return (
    <div className="agent-report" data-agent-report="">
      <p className="agent-head"><span className="agent-label">{t('anchored.agentReportIn')}</span>{link}</p>
      <AgentText text={result.report} />
    </div>
  );
}
