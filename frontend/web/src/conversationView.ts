// How a session's conversation is shown. By default only what the user and
// the agent said to each other, and what the agent exchanged with other
// agents: the agent's work before an answer (tool calls, their results,
// reasoning, and the coding tool's own notices) is folded behind that answer
// and opened on demand.
import type { DocViewEvent } from './types';
import { documentEventIsSummary } from './documentEventClassification';
import { agentExchangeOf, messageText, noticeEvent, type AgentExchange, type ConversationContext } from './agentExchange';

type ShownEvent = DocViewEvent & { seed_summary?: boolean; empty_reasoning?: boolean };

/**
 * `chat`: prompts and answers, each answer's work folded behind it.
 * `prompts`: only the prompts, each turn folded behind its prompt.
 * `all`: every event as it was recorded.
 */
export type ConversationMode = 'chat' | 'prompts' | 'all';
export const CONVERSATION_MODES: readonly ConversationMode[] = ['chat', 'prompts', 'all'];
export const DEFAULT_CONVERSATION_MODE: ConversationMode = 'chat';
/** A mode as an address carries it: nothing for the default. */
export const viewOf = (mode: ConversationMode): { view?: 'prompts' | 'all' } => (mode === 'chat' ? {} : { view: mode });

/**
 * What an event is in the conversation. `prompt`: what the person wrote. `answer`: what the agent said, or a summary of
 * an earlier context. `exchange`: what the agent and another agent sent each other. `large`: a user message too large
 * to arrive with its page, so that nothing about it is known before it is read; it starts no turn. `attachment`: a
 * message of the person's that holds no text, as an image they sent becomes; it starts no turn either. `interrupt`: the
 * coding tool's note that the person stopped the agent, shown where it happened. `work`: everything else, the coding
 * tool's other notices among it.
 */
export type ConversationRole = 'prompt' | 'answer' | 'exchange' | 'large' | 'attachment' | 'interrupt' | 'work';

// How the coding tool notes that the person stopped the agent.
const INTERRUPT_PREFIX = '[Request interrupted by user';
/**
 * `merged`: the event draws no row of its own, because the row of the one before it stands for it: a message without
 * text right after another from the same moment. One message of the person's that held an image and an empty text, or
 * two images, becomes two such events, and is shown as one attachment.
 */
export interface ConversationItem { role: ConversationRole; exchange?: AgentExchange; merged?: boolean }

/** What one event is, read on its own. */
export function conversationItemOf(event: ShownEvent, context: ConversationContext = {}): ConversationItem {
  if (event.kind === 'message' && documentEventIsSummary(event)) return { role: 'answer' };
  if (event.kind === 'message' && event.deferred && event.role === 'user') return { role: 'large' };
  if (event.kind === 'message' && event.role === 'user' && !event.agent_message && messageText(event).trim() === '') return { role: 'attachment' };
  const exchange = agentExchangeOf(event, context);
  if (exchange) return { role: 'exchange', exchange };
  if (event.kind === 'message' && noticeEvent(event) && messageText(event).trimStart().startsWith(INTERRUPT_PREFIX)) return { role: 'interrupt' };
  if (event.kind !== 'message' || noticeEvent(event)) return { role: 'work' };
  return { role: event.role === 'user' ? 'prompt' : 'answer' };
}

/**
 * What each event is, by its event_index. Reading them in order also tells the first message from the parent, when
 * the events begin the conversation: that one is the request the sub-agent was started with. A request a workflow
 * relays from the person comes before it and is not it. It tells, too, which messages without text are one with the one
 * before them (`merged`).
 */
export function conversationItems(events: readonly ShownEvent[], context: ConversationContext = {}): Map<number, ConversationItem> {
  const items = new Map<number, ConversationItem>();
  let request = events[0]?.event_index === 0;
  let previous: { event: ShownEvent; item: ConversationItem } | undefined;
  for (const event of events) {
    const item = conversationItemOf(event, context);
    if (item.exchange?.fromParent && item.exchange.label === 'messageFromParent' && request) {
      item.exchange = { ...item.exchange, label: 'requestFromParent' };
      request = false;
    } else if (item.role === 'answer' || item.role === 'prompt' || event.kind === 'tool_call') request = false;
    if (item.role === 'attachment' && previous?.item.role === 'attachment' && sameMoment(previous.event, event)) item.merged = true;
    if (event.event_index !== undefined) items.set(event.event_index, item);
    previous = { event, item };
  }
  return items;
}

function itemOf(items: ReadonlyMap<number, ConversationItem> | undefined, event: ShownEvent): ConversationItem {
  return (event.event_index !== undefined ? items?.get(event.event_index) : undefined) ?? conversationItemOf(event);
}

/** A prompt the user wrote; a summary of an earlier context, a notice and a message from another agent are not one. */
export function conversationEventIsPrompt(event: ShownEvent, context?: ConversationContext): boolean {
  return conversationItemOf(event, context).role === 'prompt';
}

/** Whether the event draws anything: reasoning that left no readable summary draws nothing. */
export function conversationEventIsShown(event: ShownEvent): boolean {
  return !event.empty_reasoning && !(event.kind === 'reasoning' && !event.deferred && !(event.redacted_summary ?? '').trim());
}

/**
 * A prompt and what followed it until the next prompt. The events before the first prompt have no prompt. In a
 * sub-session the parent's request or message stands where a prompt would. `attachments` are the messages without
 * text that came right before the prompt, from the same moment: what the person sent with it, as an image.
 */
export interface ConversationTurn<Event> { prompt: Event | null; rest: Event[]; attachments?: Event[] }

export function conversationTurns<Event extends ShownEvent>(events: readonly Event[], items?: ReadonlyMap<number, ConversationItem>): ConversationTurn<Event>[] {
  const turns: ConversationTurn<Event>[] = [];
  let current: ConversationTurn<Event> = { prompt: null, rest: [] };
  // Messages without text wait for what follows them: a prompt takes those from its own moment into its turn; anything
  // else leaves them where they are, as rows of their own.
  let held: Event[] = [];
  for (const event of events) {
    const item = itemOf(items, event);
    if (item.merged) continue;
    const prompt = item.role === 'prompt' || item.exchange?.fromParent;
    if (item.role === 'attachment') {
      held.push(event);
      continue;
    }
    if (!prompt && !conversationEventIsShown(event)) continue;
    let kept = held.length;
    while (item.role === 'prompt' && kept > 0 && sameMoment(held[kept - 1], event)) kept--;
    current.rest.push(...held.slice(0, kept));
    if (prompt) {
      if (current.prompt || current.rest.length) turns.push(current);
      current = { prompt: event, rest: [], ...(kept < held.length ? { attachments: held.slice(kept) } : {}) };
    } else current.rest.push(event);
    held = [];
  }
  current.rest.push(...held);
  if (current.prompt || current.rest.length) turns.push(current);
  return turns;
}

// Events of one record share its moment; an event without one shares it with none.
function sameMoment(first: ShownEvent, second: ShownEvent): boolean {
  return first.ts !== undefined && first.ts === second.ts;
}

/**
 * An answer and the work that came before it since the last answer. An exchange with another agent, a message too
 * large to arrive with its page, a message without text and an interrupt close the work as an answer does. The work at the end of
 * what was read has no answer yet: the agent was still working, or the rest is read later.
 */
export interface ConversationAnswer<Event> { work: Event[]; answer: Event | null }

export function conversationAnswers<Event extends ShownEvent>(rest: readonly Event[], items?: ReadonlyMap<number, ConversationItem>): ConversationAnswer<Event>[] {
  const answers: ConversationAnswer<Event>[] = [];
  let work: Event[] = [];
  for (const event of rest) {
    const role = itemOf(items, event).role;
    if (role === 'answer' || role === 'exchange' || role === 'large' || role === 'attachment' || role === 'interrupt' || role === 'prompt') {
      answers.push({ work, answer: event });
      work = [];
    } else work.push(event);
  }
  if (work.length) answers.push({ work, answer: null });
  return answers;
}
