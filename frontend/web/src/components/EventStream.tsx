import { useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import type { CIREvent, DocViewEvent } from '../types';
import { useT } from '../i18n';
import { ANCHORED_PROVIDERS } from '../anchoredSessions';
import {
  conversationAnswers, conversationItemOf, conversationItems, conversationTurns, type ConversationAnswer, type ConversationItem, type ConversationMode,
  type ConversationTurn,
} from '../conversationView';
import { harnessAuthor, messageHeadOfFragment, messageText, noticeEvent, taskNotificationLabel } from '../agentExchange';
import { toolCallShape, toolResultText, reasoningLine } from '../toolDisplay';
import { Markdown } from './Markdown';
import { AgentExchangeContext, AgentExchangeRow, AgentText, AutomaticReads, Clamp, RequestedReads, StatusBadge, agentExchangeLabelKey, knownStatus } from './AgentExchangeRow';
import { useDocEvent, useDocEventFragment } from '../hooks';
import { ApiError } from '../api';
import { DOCUMENT_RAW_EVENT_BYTES, DocumentReadLimitError } from '../documentReads';
import { documentEventIsSummary, documentSeedPrefixes } from '../documentEventClassification';

type DisplayEvent = DocViewEvent & { seed_summary?: boolean; empty_reasoning?: boolean };
type Items = ReadonlyMap<number, ConversationItem>;

/** `target`: the event a link points to, whose fold opens by itself. */
type RowsProps = { repoId: string; hash: string; items: Items; target?: number };

/** What a row's role column says: the person, the provider's name for its agent, the tool; nothing for the rest. */
function useRoleLabel(): (role: string | undefined) => string {
  const t = useT();
  const { context } = useContext(AgentExchangeContext);
  return role => role === 'user' ? t('anchored.roleUser')
    : role === 'assistant' ? ANCHORED_PROVIDERS[context.provider as keyof typeof ANCHORED_PROVIDERS]?.name ?? t('anchored.roleAssistant')
    : role === 'tool' ? t('anchored.roleTool') : role ?? '';
}

/**
 * The events of a conversation, as the mode shows them. `continues` says that
 * the events do not start at the beginning of the conversation, so those
 * before their first prompt are the rest of a turn begun above.
 */
export function EventStream({ events, repoId = '', hash = '', mode = 'all', continues = false, target }: {
  events: DisplayEvent[]; repoId?: string; hash?: string; mode?: ConversationMode; continues?: boolean; target?: number;
}) {
  // What each event is depends on whose conversation it is: in a sub-session, the parent speaks where a person would.
  const { context } = useContext(AgentExchangeContext);
  const items = useMemo(() => conversationItems(events, context), [events, context]);
  const props = { repoId, hash, items, target };
  if (mode === 'all') return <EventRows events={events} {...props} />;
  return conversationTurns(events, items).map(turn => (
    <ConversationTurnView key={(turn.prompt ?? turn.rest[0]).event_index} turn={turn} mode={mode} continues={continues} {...props} />
  ));
}

// `attached`: the rows are the attachments of the prompt below them, which says whose they are.
function EventRows({ events, attached, ...props }: RowsProps & { events: DisplayEvent[]; attached?: boolean }) {
  return events.map(event => <DocumentEventRow key={event.event_index} event={event} index={event.event_index!} attached={attached} {...props} />);
}

/** A button that opens and closes what it names; the arrow is drawn, not read. */
function FoldButton({ open, toggle, children }: { open: boolean; toggle: () => void; children: string }) {
  return (
    <button type="button" className="turn-lead" aria-expanded={open} onClick={toggle}>
      <span aria-hidden="true">{open ? '▾' : '▸'} </span>{children}
    </button>
  );
}

// A prompt and what followed it. With only the prompts shown, the button under
// a prompt opens its turn; with the conversation shown, each answer opens the
// work before it.
function ConversationTurnView({ turn, mode, continues, ...props }: RowsProps & {
  turn: ConversationTurn<DisplayEvent>; mode: Exclude<ConversationMode, 'all'>; continues: boolean;
}) {
  const translate = useT();
  const [open, setOpen] = useState(false);
  const answers = useMemo(() => (mode === 'chat' ? conversationAnswers(turn.rest, props.items) : []), [mode, turn.rest, props.items]);
  const holds = mode === 'prompts' && turn.rest.some(event => event.event_index === props.target);
  useEffect(() => { if (holds) setOpen(true); }, [holds]);
  const toggle = () => setOpen(value => !value);
  const count = turn.rest.length;
  return (
    <div className={`turn${open ? ' open' : ''}`}>
      {turn.prompt && turn.attachments && <EventRows events={turn.attachments} attached {...props} />}
      {turn.prompt && <EventRows events={[turn.prompt]} {...props} />}
      {mode === 'prompts' && count > 0 && (
        <FoldButton open={open} toggle={toggle}>
          {translate(turn.prompt ? 'anchored.turnEvents' : continues ? 'anchored.continuedEvents' : 'anchored.leadingEvents', { count })}
        </FoldButton>
      )}
      {mode === 'prompts' && open && <EventRows events={turn.rest} {...props} />}
      {mode === 'chat' && answers.map(answer => (
        <ConversationAnswerView key={(answer.work[0] ?? answer.answer!).event_index} answer={answer} {...props} />
      ))}
    </div>
  );
}

// An answer, with the work that led to it folded above it.
function ConversationAnswerView({ answer, ...props }: RowsProps & { answer: ConversationAnswer<DisplayEvent> }) {
  const translate = useT();
  const [open, setOpen] = useState(false);
  const holds = answer.work.some(event => event.event_index === props.target);
  useEffect(() => { if (holds) setOpen(true); }, [holds]);
  return (
    <div className="turn-answer">
      {/* Work that no answer follows yet, as at the end of what is read, is not said to come before one. */}
      {answer.work.length > 0 && (
        <FoldButton open={open} toggle={() => setOpen(value => !value)}>
          {translate(answer.answer ? 'anchored.answerWork' : 'anchored.trailingWork', { count: answer.work.length })}
        </FoldButton>
      )}
      {open && <div className="asst-work"><EventRows events={answer.work} {...props} /></div>}
      {answer.answer && <EventRows events={[answer.answer]} {...props} />}
    </div>
  );
}

type DeferredEventProps = { event: DisplayEvent; repoId: string; hash: string; index: number;
  /** Draws the event once it is read, where that is not its row. */
  show?: (event: DisplayEvent) => ReactNode };

// An event as its row: an exchange between agents, a user message too large for its page, or, as before, an event
// read later on request or drawn from what the page holds. The first two read what they need by themselves.
function DocumentEventRow({ event, index, repoId, hash, items, attached, target }: RowsProps & { event: DisplayEvent; index: number; attached?: boolean }) {
  const item = items.get(index) ?? conversationItemOf(event);
  // Reasoning that left no readable summary draws nothing, nor does a message the row before it stands for.
  if (event.empty_reasoning || item.merged) return null;
  const deferred = <DeferredEventRow event={event} index={index} repoId={repoId} hash={hash} />;
  return <div data-event-index={index} className={index === target ? 'target' : undefined}>
    {item.exchange ? <AutomaticReads><AgentExchangeRow event={event} exchange={item.exchange} repoId={repoId} hash={hash} plain={full => <EventRow ev={full} />} fallback={deferred} /></AutomaticReads>
      : item.role === 'large' ? <AutomaticReads><LargeMessageRow event={event} index={index} repoId={repoId} hash={hash} /></AutomaticReads>
      : item.role === 'attachment' ? <AttachmentRow role={attached ? undefined : event.role} />
      : item.role === 'interrupt' ? <InterruptRow ev={event} />
      : event.deferred && event.kind !== 'compaction' ? deferred
      : <EventRow ev={event} />}
  </div>;
}

// A message of the person's that holds no text, as an image they sent becomes: what it held is not uploaded, so a quiet
// line says it was there. Above the prompt it came with, the prompt says whose it was; anywhere else its role does.
function AttachmentRow({ role }: { role?: string }) {
  const t = useT();
  const roleLabel = useRoleLabel();
  return <div className="msg meta attachment" data-attachment="">
    <span className="msg-role">{roleLabel(role)}</span>
    <div className="msg-body">{t('anchored.attachment')}</div>
  </div>;
}

// Where the person stopped the agent: a line of its own, which opens to the tool's words.
function InterruptRow({ ev }: { ev: DisplayEvent }) {
  const t = useT();
  return <div className="msg notice interrupt" data-interrupt="">
    <span className="msg-role" />
    <div className="msg-body">
      <details className="tool-more">
        <summary>{t('anchored.interrupted')}</summary>
        <pre>{messageText(ev)}</pre>
      </details>
    </div>
  </div>;
}

function DeferredEventRow(props: DeferredEventProps) {
  const { event } = props;
  // A summary of an earlier context is nobody's message, though it is stored on the user's side: before it is read it
  // looks as the summary row does, by its summary label.
  if (documentEventIsSummary(event)) {
    return <div className="msg meta compact-summary">
      <span className="msg-role" />
      <div className="msg-body"><DeferredEventDetails {...props} /></div>
    </div>;
  }
  return <DeferredWorkRow {...props} />;
}

// A row the page described without its content: a tool call by its tool, a result by its first line, when the server
// gives them, and by its size otherwise. Its role is said as the row it stands for says it.
function DeferredWorkRow(props: DeferredEventProps) {
  const { event } = props;
  const roleLabel = useRoleLabel();
  const call = event.kind === 'tool_call';
  const role = call ? roleLabel('tool') : event.kind === 'tool_result' || event.kind === 'reasoning' ? '' : roleLabel(event.role ?? event.kind);
  const failed = event.kind === 'tool_result' && event.is_error;
  return <div className={`msg ${call || event.kind === 'tool_result' ? 'tool' : event.role ?? 'tool'}${failed ? ' failed' : ''}`}>
    <span className="msg-role">{role}</span>
    <div className="msg-body"><DeferredEventDetails {...props} /></div>
  </div>;
}

function DeferredEventDetails({ event, repoId, hash, index }: DeferredEventProps) {
  const translate = useT();
  const [expanded, setExpanded] = useState(false);
  const summary = documentEventIsSummary(event);
  const label = event.seed_summary ? translate('context.cxtSeedSummary') : event.compact_summary ? translate('context.compactSummary')
    : event.provider_tool_name || event.tool_name || event.role || event.kind;
  const size = event.event_bytes ? ` (${event.event_bytes.toLocaleString()} B)` : '';
  // What the server says the row holds, when it says it: a call's tool and argument, a result's first line.
  const head = event.head && (event.kind === 'tool_call' || event.kind === 'tool_result') ? event.head : undefined;
  return (
    <details open={expanded} className="tool-more" data-deferred-event={index} onClick={click => click.stopPropagation()}
      onToggle={toggle => setExpanded(toggle.currentTarget.open)}>
      {head === undefined ? <summary>{summary ? '◈ ' : ''}{translate('common.expand')} — {label}{size}</summary>
        : <summary title={`${translate('common.expand')}${size}`}>
          {event.kind === 'tool_call' ? <><strong>{label}</strong> <code>({head})</code></> : <>↳ <code>{head}</code></>}
          {event.is_error && <> <span className="ds-b ds-b-bad">{translate('anchored.resultFailed')}</span></>}
        </summary>}
      {expanded && <RequestedReads><DeferredEventContent event={event} repoId={repoId} hash={hash} index={index} /></RequestedReads>}
    </details>
  );
}

// A user message too large to come with its page has no marks to read, so it starts no turn. It is read once, as far as
// one bounded read goes, to say what it is: in full when the server gives it whole, otherwise its first fragment.
function LargeMessageRow(props: DeferredEventProps) {
  return (props.event.event_bytes ?? 0) > DOCUMENT_RAW_EVENT_BYTES ? <LargeMessageHead {...props} /> : <LargeMessageRead {...props} />;
}

function LargeMessageRead(props: DeferredEventProps) {
  const { context } = useContext(AgentExchangeContext);
  const query = useDocEvent(props.repoId, props.hash, props.index);
  if (query.data?.deferred || query.error instanceof DocumentReadLimitError || (query.error instanceof ApiError && query.error.status === 413)) {
    return <LargeMessageHead {...props} />;
  }
  if (!query.data) return <LargeMessageView {...props} failed={query.isError} />;
  const full = { ...query.data, event_index: props.index };
  const item = conversationItemOf(full, context);
  return item.exchange
    ? <AgentExchangeRow event={full} exchange={item.exchange} repoId={props.repoId} hash={props.hash} plain={read => <EventRow ev={read} />}
      fallback={<DeferredEventRow {...props} />} />
    : <EventRow ev={full} />;
}

function LargeMessageHead(props: DeferredEventProps) {
  const query = useDocEventFragment(props.repoId, props.hash, props.index, 0);
  return <LargeMessageView {...props} head={query.data ? messageHeadOfFragment(query.data.json_fragment) : undefined} failed={query.isError} />;
}

// How much of a large message's beginning is shown before it is read in full.
const LARGE_PREVIEW = 2000;

function LargeMessageView({ head, failed, ...props }: DeferredEventProps & { head?: ReturnType<typeof messageHeadOfFragment>; failed?: boolean }) {
  const t = useT();
  const roleLabel = useRoleLabel();
  const { context } = useContext(AgentExchangeContext);
  const { event } = props;
  const begun = head ? { ...event, ...head, deferred: false } : undefined;
  const item = begun ? conversationItemOf(begun, context) : undefined;
  const notice = begun ? noticeEvent(begun) : false;
  const what = item?.exchange ? 'exchange' : notice ? 'notice' : begun ? 'prompt' : 'unread';
  const text = item?.exchange?.text ?? (begun ? messageText(begun) : '');
  const preview = text.length > LARGE_PREVIEW ? `${text.slice(0, LARGE_PREVIEW)}…` : text;
  return (
    <div className={`msg large ${item?.exchange ? 'agent in' : notice ? 'notice' : begun ? event.role ?? '' : ''}`} data-large-message={what}>
      <span className="msg-role">{item?.exchange ? t('anchored.agentRole') : notice ? t('anchored.noticeRole') : roleLabel(event.role)}</span>
      <div className="msg-body">
        <p className="agent-head">
          {item?.exchange && <span className="agent-label">{t(agentExchangeLabelKey(item.exchange.label))}</span>}
          <span className="ds-b">{t('anchored.largeMessage', { bytes: (event.event_bytes ?? 0).toLocaleString() })}</span>
          {!begun && !failed && <span role="status">{t('context.loadingEvents')}</span>}
        </p>
        {preview && (notice ? <pre className="notice-text">{preview}</pre> : <AgentText text={preview} />)}
        <DeferredEventDetails {...props} />
      </div>
    </div>
  );
}

/** An event read because the reader opened it: whole, or piece by piece where it is too large for that. */
export function DeferredEventContent(props: DeferredEventProps) {
  return (props.event.event_bytes ?? 0) > DOCUMENT_RAW_EVENT_BYTES
    ? <FragmentEventContent {...props} />
    : <RawEventContent {...props} />;
}

function RawEventContent(props: DeferredEventProps) {
  const translate = useT();
  const query = useDocEvent(props.repoId, props.hash, props.index);
  if (query.data?.deferred || query.error instanceof DocumentReadLimitError || (query.error instanceof ApiError && query.error.status === 413)) {
    return <FragmentEventContent {...props} />;
  }
  if (query.isError) return <div role="alert" className="ds-err" title={query.error.message}>{translate('anchored.eventReadFailed')} <button type="button" className="ds-btn ds-btn-s" onClick={() => void query.refetch()}>{translate('context.retryRead')}</button></div>;
  if (!query.data) return <span role="status">{translate('context.loadingEvents')}</span>;
  const event = { ...query.data, seed_summary: props.event.seed_summary, empty_reasoning: props.event.empty_reasoning };
  return props.show ? <>{props.show(event)}</> : <EventRow ev={event} />;
}

function FragmentEventContent({ repoId, hash, index }: DeferredEventProps) {
  const translate = useT();
  const [navigation, setNavigation] = useState({ offsets: [0], position: 0 });
  const offset = navigation.offsets[navigation.position];
  const query = useDocEventFragment(repoId, hash, index, offset);
  const fragment = query.data;
  return <div className="event-fragment" data-fragment-offset={offset}>
    {fragment && <>
      <p role="status">{translate('context.eventFragment', { start: fragment.byte_offset, end: fragment.next < 0 ? fragment.total_bytes : fragment.next, total: fragment.total_bytes })}</p>
      {/* An element of its own for each fragment, so each opens scrolled to its top. */}
      <pre key={offset} style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', maxHeight: '60vh', overflow: 'auto' }}>{fragment.json_fragment}</pre>
    </>}
    {query.isFetching && <span role="status">{translate('context.loadingEvents')}</span>}
    {query.isError && <div role="alert" className="ds-err" title={query.error.message}>{translate('anchored.eventReadFailed')} <button type="button" className="ds-btn ds-btn-s" onClick={() => void query.refetch()}>{translate('context.retryRead')}</button></div>}
    <button type="button" className="ds-btn ds-btn-s" disabled={navigation.position === 0 || query.isFetching} onClick={() => setNavigation(previous => ({ ...previous, position: previous.position - 1 }))}>{translate('context.previousFragment')}</button>
    <button type="button" className="ds-btn ds-btn-s" disabled={!fragment || fragment.next < 0 || query.isFetching || query.isError} onClick={() => {
      if (fragment && fragment.next >= 0) setNavigation(previous => ({ offsets: [...previous.offsets.slice(0, previous.position + 1), fragment.next], position: previous.position + 1 }));
    }}>{translate('context.nextFragment')}</button>
  </div>;
}

// Event line: role label + block (text is body), tool_call is tool-specific details
// (Edit=diff, Write=file content, Bash=command), tool_result/reasoning is collapsible.
// In CIR, the original tool input/output is preserved, so rendering is handled (truncation is for display — data is complete).
function EventRow({ ev }: { ev: DisplayEvent }) {
  const t = useT();
  const roleName = useRoleLabel();
  if (ev.kind === 'tool_call') return <ToolCallRow ev={ev} />;
  if (ev.kind === 'tool_result') return <ToolResultRow ev={ev} />;
  if (ev.kind === 'reasoning') return <ReasoningRow ev={ev} />;
  if (ev.kind === 'compaction') return <div className="compaction-divider">{t('context.compactionDivider')}</div>;
  if (documentEventIsSummary(ev)) return <CompactSummaryRow ev={ev} />;
  if (ev.kind !== 'message' || !ev.blocks?.length) {
    return <div className="msg meta">{t('anchored.otherEvent', { kind: ev.kind })}</div>;
  }
  if (noticeEvent(ev)) return <NoticeRow ev={ev} />;
  const roleLabel = ev.agent_message && ev.agent_author && !harnessAuthor(ev.agent_author) ? ev.agent_author : roleName(ev.role);
  const blocks = ev.blocks.map((b, i) =>
          b.type === 'text' ? (
            // Conversation body (user prompt·assistant answer) is also marked down in the same way as compressed memory
            // rendering — agent answers are usually in titles/lists/codefences, so plain text <p> can degrade readability.
            // Markdown is safe for React element creation (no raw HTML).
            <Markdown key={i} text={b.text ?? ''} />
          ) : (
            <p key={i} className="msg-block">
              [{b.type}
              {b.name ? `: ${b.name}` : ''}]
            </p>
          ),
        );
  // A long prompt, as a pasted log, is shown in part until it is asked for in full.
  return (
    <div className={`msg ${ev.role ?? ''}`}>
      <span className="msg-role">{roleLabel}</span>
      <div className="msg-body">
        {ev.role === 'user' ? <Clamp text={messageText(ev)}>{blocks}</Clamp> : blocks}
      </div>
    </div>
  );
}

const MAX_DIFF_LINES = 40; // display limit; the complete source remains preserved in CIR
const str = (v: unknown): string => (typeof v === 'string' ? v : '');

// mdSlice — truncates text to render in markdown. If the truncation point is inside ``` fences,
// an unfinished fence would encompass the entire following content in <pre>, so it closes odd-numbered fences to balance.
function mdSlice(text: string, n: number): string {
  const cut = text.slice(0, n);
  const fences = (cut.match(/^\s*```/gm) ?? []).length;
  return fences % 2 === 1 ? cut + '\n```' : cut;
}

// Diff line render (±prefix). kind: 'del' | 'add'
function DiffLines({ text, sign }: { text: string; sign: 'add' | 'del' }) {
  const t = useT();
  const lines = text.split('\n');
  const shown = lines.slice(0, MAX_DIFF_LINES);
  return (
    <>
      {shown.map((l, i) => (
        <div key={i} className={`diff-line ${sign}`}>
          {sign === 'add' ? '+' : '−'} {l}
        </div>
      ))}
      {lines.length > MAX_DIFF_LINES && <div className="diff-line more">… {t('context.moreLines', { count: lines.length - MAX_DIFF_LINES })}</div>}
    </>
  );
}

// A patch in apply_patch's format: added and removed lines by their sign, the rest as it is.
function PatchLines({ patch }: { patch: string }) {
  const t = useT();
  const lines = patch.split('\n');
  return (
    <>
      {lines.slice(0, MAX_DIFF_LINES).map((line, i) => (
        <div key={i} className={`diff-line${line.startsWith('+') && !line.startsWith('+++') ? ' add' : line.startsWith('-') && !line.startsWith('---') ? ' del' : ''}`}>{line}</div>
      ))}
      {lines.length > MAX_DIFF_LINES && <div className="diff-line more">… {t('context.moreLines', { count: lines.length - MAX_DIFF_LINES })}</div>}
    </>
  );
}

// ToolCallRow — Tool header + body. Edit/Write shows code modification logs as diff, a shell command shows once, as a
// command, and a Codex patch as its lines.
function ToolCallRow({ ev }: { ev: CIREvent }) {
  const t = useT();
  const roleLabel = useRoleLabel();
  const input = ev.input ?? {};
  const shape = toolCallShape(ev);

  let body: JSX.Element | null = null;
  if (shape.body === 'edit') {
    body = (
      <div className="tool-diff">
        {str(input.old_string) && <DiffLines text={str(input.old_string)} sign="del" />}
        {str(input.new_string) && <DiffLines text={str(input.new_string)} sign="add" />}
      </div>
    );
  } else if (shape.body === 'write') {
    body = (
      <div className="tool-diff">
        <DiffLines text={str(input.content)} sign="add" />
      </div>
    );
  } else if (shape.body === 'command') {
    body = <pre className="tool-cmd">$ {shape.command}</pre>;
  } else if (shape.body === 'patch') {
    body = <div className="tool-diff"><PatchLines patch={shape.patch} /></div>;
  } else if (shape.body === 'input') {
    body = (
      <details className="tool-more">
        <summary>{t('context.viewInput')}</summary>
        <pre>{JSON.stringify(input, null, 2).slice(0, 4000)}</pre>
      </details>
    );
  }

  return (
    <div className="msg tool">
      <span className="msg-role">{roleLabel('tool')}</span>
      <div className="msg-body">
        <p className="tool-head">
          <strong>{shape.name}</strong>
          {shape.head && <code>({shape.head})</code>}
        </p>
        {body}
      </div>
    </div>
  );
}

// ToolResultRow — Result is collapsible (first line preview); a failed one says so.
function ToolResultRow({ ev }: { ev: CIREvent }) {
  const t = useT();
  const out = toolResultText(ev.output);
  if (!out.trim()) return <div className="msg meta">{t('anchored.emptyResult')}</div>;
  const firstLine = out.trimStart().split('\n')[0].slice(0, 100);
  return (
    <div className={ev.is_error ? 'msg tool failed' : 'msg tool'}>
      <span className="msg-role" />
      <div className="msg-body">
        <details className="tool-more">
          <summary>
            ↳ <code>{firstLine}</code>
            {out.trim().length > firstLine.length && ' …'}
            {ev.is_error && <> <span className="ds-b ds-b-bad">{t('anchored.resultFailed')}</span></>}
          </summary>
          <pre>{out.slice(0, 8000)}</pre>
        </details>
      </div>
    </div>
  );
}

// NoticeRow — what the coding tool itself wrote into the conversation: a reminder, a hook's output, an interrupt, a task
// notification. Neither the person's words nor the agent's, so only its first line shows until it is opened; a task
// notification, whose first line is always its opening tag, shows its summary and its status instead: a status with a
// label of its own, so that no word of the tool's shows untranslated.
function NoticeRow({ ev }: { ev: DisplayEvent }) {
  const t = useT();
  const text = messageText(ev);
  const firstLine = text.trimStart().split('\n')[0].slice(0, 100);
  const notification = taskNotificationLabel(text);
  return (
    <div className="msg notice">
      <span className="msg-role">{t('anchored.noticeRole')}</span>
      <div className="msg-body">
        <details className="tool-more">
          <summary>
            {notification?.summary ? <span className="notice-summary">{notification.summary}</span>
              : <><code>{firstLine}</code>{text.trim().length > firstLine.length && ' …'}</>}
            {notification?.status && knownStatus(notification.status) && <> <StatusBadge status={notification.status} /></>}
          </summary>
          <pre>{text}</pre>
        </details>
      </div>
    </div>
  );
}

// ReasoningRow — Plain text summary only (locked original text is not shown). Summary-less codex
// encrypted reasoning is shown as 0 — empty "[reasoning]" line is noise and omitted.
function ReasoningRow({ ev }: { ev: CIREvent }) {
  const t = useT();
  const summary = ev.redacted_summary ?? '';
  if (!summary.trim()) return null;
  const { line, cut } = reasoningLine(summary);
  return (
    <div className="msg meta">
      <span className="msg-role" />
      <div className="msg-body">
        <details className="tool-more reasoning">
          <summary>{t('anchored.reasoning')} — {line}{cut ? '…' : ''}</summary>
          {/* Reasoning summary also markdown text — rendered like chat body */}
          <Markdown text={mdSlice(summary, 8000)} />
        </details>
      </div>
    </div>
  );
}

// How much of a summary is shown before all of it is asked for.
const SUMMARY_SHOWN = 16000;

/** The text of a memory the coding tool wrote, read in full. */
export function ToolMemoryText(props: Omit<DeferredEventProps, 'event' | 'show'>) {
  return <DeferredEventContent {...props} event={{ kind: 'message', compact_summary: true }} show={event => <LongText text={messageText(event)} />} />;
}

function LongText({ text }: { text: string }) {
  const t = useT();
  const [all, setAll] = useState(false);
  return <>
    <Markdown text={all ? text : mdSlice(text, SUMMARY_SHOWN)} />
    {text.length > SUMMARY_SHOWN && (
      <button type="button" className="agent-more" aria-expanded={all} onClick={() => setAll(value => !value)}>{t(all ? 'anchored.showLess' : 'anchored.showAll')}</button>
    )}
  </>;
}

// CompactSummaryRow — Summary generated by agent context compression. It can resemble a long user message, so a collapsible block distinguishes it (audit finding #13).
// cxt-synthesized seed digests carry the same CompactSummary marking but are not agent-written — they get their own label (#38).
function CompactSummaryRow({ ev }: { ev: DisplayEvent }) {
  const t = useT();
  const text = (ev.blocks ?? []).map((b) => b.text).join('\n');
  // The server keeps its words back from a reader who may not read all that it tells of.
  if (ev.withheld) return <div className="compaction-divider" data-withheld="">{t('context.summaryWithheld')}</div>;
  const isSeed = ev.seed_summary ?? documentSeedPrefixes.some(prefix => text.trimStart().startsWith(prefix));
  return (
    <div className="msg meta compact-summary">
      <span className="msg-role" />
      <div className="msg-body">
        <details className="tool-more">
          <summary>
            ◈ {t(isSeed ? 'context.cxtSeedSummary' : 'context.compactSummary')} — <code>{text.slice(0, 72)}…</code>
          </summary>
          <LongText text={text} />
        </details>
      </div>
    </div>
  );
}
