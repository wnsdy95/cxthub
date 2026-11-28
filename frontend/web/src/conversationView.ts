// How a session's conversation is shown. By default only what the user and
// the agent said to each other, and what the agent exchanged with other
// agents: the agent's work before an answer (tool calls, their results,
// reasoning, and the coding tool's own notices) is folded behind that answer
// and opened on demand.
import type { DocViewEvent } from './types';
import { documentEventIsSummary } from './documentEventClassification';
import { agentExchangeOf, noticeEvent, type AgentExchange, type ConversationContext } from './agentExchange';

type ShownEvent = DocViewEvent & { seed_summary?: boolean; empty_reasoning?: boolean };

/**
 * `chat`: prompts and answers, each answer's work folded behind it.
 * `prompts`: only the prompts, each turn folded behind its prompt.
 * `all`: every event as it was recorded.
 */
export type ConversationMode = 'chat' | 'prompts' | 'all';
export const CONVERSATION_MODES: readonly ConversationMode[] = ['chat', 'prompts', 'all'];
export const DEFAULT_CONVERSATION_MODE: ConversationMode = 'chat';

/**
 * What an event is in the conversation. `prompt`: what the person wrote. `answer`: what the agent said, or a summary of
 * an earlier context. `exchange`: what the agent and another agent sent each other. `large`: a user message too large
 * to arrive with its page, so that nothing about it is known before it is read; it starts no turn. `work`: everything
 * else, the coding tool's notices among it.
 */
export type ConversationRole = 'prompt' | 'answer' | 'exchange' | 'large' | 'work';
export interface ConversationItem { role: ConversationRole; exchange?: AgentExchange }

/** What one event is, read on its own. */
export function conversationItemOf(event: ShownEvent, context: ConversationContext = {}): ConversationItem {
  if (event.kind === 'message' && documentEventIsSummary(event)) return { role: 'answer' };
  if (event.kind === 'message' && event.deferred && event.role === 'user') return { role: 'large' };
  const exchange = agentExchangeOf(event, context);
  if (exchange) return { role: 'exchange', exchange };
  if (event.kind !== 'message' || noticeEvent(event)) return { role: 'work' };
  return { role: event.role === 'user' ? 'prompt' : 'answer' };
}

/**
 * What each event is, by its event_index. Reading them in order also tells the first message from the parent, when
 * the events begin the conversation: that one is the request the sub-agent was started with. A request a workflow
 * relays from the person comes before it and is not it.
 */
export function conversationItems(events: readonly ShownEvent[], context: ConversationContext = {}): Map<number, ConversationItem> {
  const items = new Map<number, ConversationItem>();
  let request = events[0]?.event_index === 0;
  for (const event of events) {
    const item = conversationItemOf(event, context);
    if (item.exchange?.fromParent && item.exchange.label === 'messageFromParent' && request) {
      item.exchange = { ...item.exchange, label: 'requestFromParent' };
      request = false;
    } else if (item.role === 'answer' || item.role === 'prompt' || event.kind === 'tool_call') request = false;
    if (event.event_index !== undefined) items.set(event.event_index, item);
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
 * sub-session the parent's request or message stands where a prompt would.
 */
export interface ConversationTurn<Event> { prompt: Event | null; rest: Event[] }

export function conversationTurns<Event extends ShownEvent>(events: readonly Event[], items?: ReadonlyMap<number, ConversationItem>): ConversationTurn<Event>[] {
  const turns: ConversationTurn<Event>[] = [];
  let current: ConversationTurn<Event> = { prompt: null, rest: [] };
  for (const event of events) {
    const item = itemOf(items, event);
    if (item.role === 'prompt' || item.exchange?.fromParent) {
      if (current.prompt || current.rest.length) turns.push(current);
      current = { prompt: event, rest: [] };
    } else if (conversationEventIsShown(event)) current.rest.push(event);
  }
  if (current.prompt || current.rest.length) turns.push(current);
  return turns;
}

/**
 * An answer and the work that came before it since the last answer. An exchange with another agent, and a message
 * too large to arrive with its page, close the work as an answer does. The work at the end of what was read has no
 * answer yet: the agent was still working, or the rest is read later.
 */
export interface ConversationAnswer<Event> { work: Event[]; answer: Event | null }

export function conversationAnswers<Event extends ShownEvent>(rest: readonly Event[], items?: ReadonlyMap<number, ConversationItem>): ConversationAnswer<Event>[] {
  const answers: ConversationAnswer<Event>[] = [];
  let work: Event[] = [];
  for (const event of rest) {
    const role = itemOf(items, event).role;
    if (role === 'answer' || role === 'exchange' || role === 'large' || role === 'prompt') {
      answers.push({ work, answer: event });
      work = [];
    } else work.push(event);
  }
  if (work.length) answers.push({ work, answer: null });
  return answers;
}
