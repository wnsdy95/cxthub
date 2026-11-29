import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  CONVERSATION_MODES, DEFAULT_CONVERSATION_MODE, conversationAnswers, conversationEventIsPrompt, conversationEventIsShown, conversationItemOf, conversationItems,
  conversationTurns,
} from '../src/conversationView';
import type { DocViewEvent } from '../src/types';

type Event = DocViewEvent & { seed_summary?: boolean; empty_reasoning?: boolean };
let next = 0;
const event = (extra: Partial<Event>): Event => ({ kind: 'message', event_index: next++, ...extra });
const said = (role: string, text: string, extra: Partial<Event> = {}) => event({ role, blocks: [{ type: 'text', text }], ...extra });
const indexes = (events: Event[]) => events.map(shown => shown.event_index);

test('the conversation opens with only what was said', () => {
  assert.equal(DEFAULT_CONVERSATION_MODE, 'chat');
  assert.deepEqual([...CONVERSATION_MODES], ['chat', 'prompts', 'all']);
});

test('a prompt is what the user wrote, not a summary of an earlier context', () => {
  assert.equal(conversationEventIsPrompt(said('user', 'Fix the parser')), true);
  assert.equal(conversationEventIsPrompt(said('assistant', 'Fixed.')), false);
  assert.equal(conversationEventIsPrompt(event({ kind: 'tool_result', role: 'user', output: 'ok' })), false);
  assert.equal(conversationEventIsPrompt(event({ role: 'user', compact_summary: true, blocks: [{ type: 'text', text: 'Earlier work' }] })), false);
  assert.equal(conversationEventIsPrompt(said('user', '[cxt seed] Branch-switch context: main')), false);
});

test('reasoning without a readable summary draws nothing and is not counted', () => {
  assert.equal(conversationEventIsShown(event({ kind: 'reasoning' })), false);
  assert.equal(conversationEventIsShown(event({ kind: 'reasoning', redacted_summary: '  ' })), false);
  assert.equal(conversationEventIsShown(event({ kind: 'reasoning', redacted_summary: 'Looked at the parser' })), true);
  assert.equal(conversationEventIsShown(event({ kind: 'reasoning', deferred: true })), true, 'a described event is read when opened');
  assert.equal(conversationEventIsShown(event({ kind: 'reasoning', deferred: true, empty_reasoning: true })), false,
    'the server says of a described reasoning event that it has no summary');
  assert.equal(conversationEventIsShown(event({ kind: 'tool_call', empty_reasoning: true })), false);
});

test('each prompt starts a turn; what came before the first prompt has none', () => {
  const lead = event({ kind: 'tool_call', tool_name: 'Read' });
  const first = said('user', 'Fix the parser');
  const silent = event({ kind: 'reasoning' });
  const call = event({ kind: 'tool_call', tool_name: 'Edit' });
  const answer = said('assistant', 'Fixed.');
  const second = said('user', 'Add a test');
  const turns = conversationTurns([lead, first, silent, call, answer, second]);
  assert.deepEqual(turns.map(turn => ({ prompt: turn.prompt?.event_index ?? null, rest: indexes(turn.rest) })), [
    { prompt: null, rest: [lead.event_index] },
    { prompt: first.event_index, rest: [call.event_index, answer.event_index] },
    { prompt: second.event_index, rest: [] },
  ]);
  assert.deepEqual(conversationTurns([]), []);
});

test('an answer carries the work since the answer before it; work read without its answer stays on its own', () => {
  const read = event({ kind: 'tool_call', tool_name: 'Read' });
  const result = event({ kind: 'tool_result', role: 'user', output: 'source' });
  const first = said('assistant', 'The parser drops the last line.');
  const second = said('assistant', 'Fixing it now.');
  const edit = event({ kind: 'tool_call', tool_name: 'Edit' });
  const answers = conversationAnswers([read, result, first, second, edit]);
  assert.deepEqual(answers.map(answer => ({ work: indexes(answer.work), answer: answer.answer?.event_index ?? null })), [
    { work: [read.event_index, result.event_index], answer: first.event_index },
    { work: [], answer: second.event_index },
    { work: [edit.event_index], answer: null },
  ]);
  const summary = event({ role: 'user', compact_summary: true, blocks: [{ type: 'text', text: 'Earlier work' }] });
  assert.deepEqual(conversationAnswers([summary]).map(answer => answer.answer?.event_index), [summary.event_index], 'a summary is said, not work');
});

const claude = { provider: 'claude' };
const sub = { provider: 'claude', sub: true, parent: 'lead' };
const roles = (events: Event[], context = {}) => [...conversationItems(events, context).values()].map(item => item.role);
const split = (answers: { work: Event[]; answer: Event | null }[]) => answers.map(found => ({ work: indexes(found.work), answer: found.answer?.event_index }));

test('a notice the coding tool wrote is work: neither a prompt nor an answer', () => {
  const codexNotice = said('system', 'Codex compacted the conversation here.');
  const developer = said('developer', 'Instructions');
  const marked = said('user', 'Base directory for this skill: /work/skills', { agent_message: true, agent_author: 'harness:claude-code' });
  const reminder = said('user', '<system-reminder>\nThe date has changed.\n</system-reminder>');
  for (const notice of [codexNotice, developer, marked, reminder]) {
    assert.equal(conversationItemOf(notice, claude).role, 'work');
    assert.equal(conversationEventIsPrompt(notice, claude), false);
  }
  const answer = said('assistant', 'Done.');
  const events = [codexNotice, reminder, answer];
  assert.deepEqual(split(conversationAnswers(events, conversationItems(events))), [{ work: [codexNotice.event_index, reminder.event_index], answer: answer.event_index }]);
});

test('where the person stopped the agent shows in the conversation, and the work before it folds before it', () => {
  const work = { kind: 'tool_call', tool_name: 'Read', event_index: 90 } as Event;
  for (const text of ['[Request interrupted by user]', '[Request interrupted by user for tool use]']) {
    const interrupt = said('user', text);
    assert.equal(conversationItemOf(interrupt, claude).role, 'interrupt');
    assert.equal(conversationEventIsPrompt(interrupt, claude), false);
    const answer = said('assistant', 'Stopped.');
    const events = [work, interrupt, answer];
    assert.deepEqual(split(conversationAnswers(events, conversationItems(events))), [
      { work: [work.event_index], answer: interrupt.event_index }, { work: [], answer: answer.event_index },
    ]);
  }
});

test('a task notification starts no turn; one about a sub-agent is its report and shows', () => {
  const prompt = said('user', 'Run the tests in the background.');
  const done = said('user', '<task-notification>\n<tool-use-id>toolu_B</tool-use-id>\n<status>completed</status>\n<summary>Background command "make" completed</summary>\n</task-notification>');
  const agentDone = said('user', '<task-notification>\n<tool-use-id>toolu_A</tool-use-id>\n<status>completed</status>\n<summary>Agent "Check" finished</summary>\n<result>All good.</result>\n</task-notification>');
  const answer = said('assistant', 'The tests pass.');
  const events = [prompt, done, agentDone, answer];
  const items = conversationItems(events, claude);
  const turns = conversationTurns(events, items);
  assert.deepEqual(turns.map(turn => turn.prompt?.event_index ?? null), [prompt.event_index]);
  assert.deepEqual(split(conversationAnswers(turns[0].rest, items)), [
    { work: [done.event_index], answer: agentDone.event_index },
    { work: [], answer: answer.event_index },
  ], 'the report closes the work before it as an answer does');
  assert.equal(items.get(agentDone.event_index!)?.exchange?.label, 'reportIn');
});

test('an exchange closes the work before it like an answer; a hand-back in the parent starts no turn', () => {
  const prompt = said('user', 'Check the lexer with a sub-agent.');
  const read = event({ kind: 'tool_call', tool_name: 'Read' });
  const delegate = event({ kind: 'tool_call', tool_name: 'unknown:Agent', call_id: 'toolu_1', input: { description: 'Check', prompt: 'Read lexer.go.' } });
  const result = event({ kind: 'tool_result', deferred: true });
  const handBack = said('user', 'Another Claude session sent a message:\n<agent-message from="a1">\n[Subagent hand-back] The report follows:\n  Fine.');
  const answer = said('assistant', 'The lexer is fine.');
  const events = [prompt, read, delegate, result, handBack, answer];
  const items = conversationItems(events, claude);
  const turns = conversationTurns(events, items);
  assert.deepEqual(turns.map(turn => turn.prompt?.event_index), [prompt.event_index]);
  assert.deepEqual(split(conversationAnswers(turns[0].rest, items)), [
    { work: [read.event_index], answer: delegate.event_index },
    { work: [result.event_index], answer: handBack.event_index },
    { work: [], answer: answer.event_index },
  ]);
  assert.deepEqual(roles(events, claude), ['prompt', 'work', 'exchange', 'work', 'exchange', 'answer']);
});

test('in a Claude sub-session the parent speaks where a person would', () => {
  next = 0;
  // A document converted before the marks were read: the parent's request is a plain user message.
  const request = said('user', 'Read lexer.go and report.');
  const reminder = said('user', '<system-reminder>\nReport through SubagentHandback.\n</system-reminder>');
  const work = event({ kind: 'tool_call', tool_name: 'Read' });
  const answer = said('assistant', 'Reading.');
  const later = said('user', 'The coordinator sent a message while you were working:\nAlso check the parser.');
  const report = event({ kind: 'tool_call', tool_name: 'unknown:SubagentHandback', input: { message: 'Both are fine.' } });
  const events = [request, reminder, work, answer, later, report];
  const items = conversationItems(events, sub);
  assert.deepEqual(roles(events, sub), ['exchange', 'work', 'work', 'answer', 'exchange', 'exchange']);
  assert.equal(items.get(request.event_index!)?.exchange?.label, 'requestFromParent');
  assert.equal(items.get(later.event_index!)?.exchange?.label, 'messageFromParent');
  assert.deepEqual(conversationTurns(events, items).map(turn => turn.prompt?.event_index), [request.event_index, later.event_index]);
  assert.equal(conversationEventIsPrompt(request, sub), false);
  // A document with the marks: the request names the sub-agent it is for.
  next = 0;
  const marked = said('user', 'Read lexer.go.', { agent_message: true, agent_author: 'lead', agent_recipient: 'a1' });
  const markedItems = conversationItems([marked, said('assistant', 'Reading.')], sub);
  assert.equal(markedItems.get(marked.event_index!)?.exchange?.label, 'requestFromParent');
  assert.deepEqual(conversationTurns([marked], markedItems).map(turn => turn.prompt?.event_index), [marked.event_index]);
});

test('a workflow\'s sub-session: the person\'s relayed request, then the task as the parent\'s request', () => {
  next = 0;
  const relayed = said('user', '[Workflow harness — user request] The harness relays the request below.\n  Fix the parser.');
  const task = said('user', '[Workflow harness — computed task] The task below.\n  Review the parser change.');
  const result = event({ kind: 'tool_call', tool_name: 'unknown:StructuredOutput', input: { ok: true } });
  const items = conversationItems([relayed, task, result], { ...sub, workflow: true });
  assert.deepEqual([...items.values()].map(item => item.exchange?.label), ['relayedRequest', 'requestFromParent', 'resultToWorkflow']);
  const continued = conversationItems([{ ...task, event_index: 7 }], sub);
  assert.equal(continued.get(7)?.exchange?.label, 'messageFromParent', 'events that do not begin the conversation hold no request');
});

test('prompts mode lists no exchange of the parent among the prompts', () => {
  const prompt = said('user', 'Ask a sub-agent.');
  const delegate = event({ kind: 'tool_call', tool_name: 'unknown:Agent', input: { prompt: 'Go.' } });
  const handBack = said('user', 'x', { agent_message: true, agent_author: 'a1' });
  const answer = said('assistant', 'Done.');
  const events = [prompt, delegate, handBack, answer];
  const turns = conversationTurns(events, conversationItems(events, claude));
  assert.deepEqual(turns.map(turn => ({ prompt: turn.prompt?.event_index, rest: indexes(turn.rest) })),
    [{ prompt: prompt.event_index, rest: [delegate.event_index, handBack.event_index, answer.event_index] }]);
});

test('a user message too large for its page starts no turn until it is read', () => {
  const prompt = said('user', 'Paste the log.');
  const large = event({ role: 'user', deferred: true, event_bytes: 300_000 });
  const answer = said('assistant', 'Read it.');
  const events = [prompt, large, answer];
  const items = conversationItems(events, claude);
  assert.equal(items.get(large.event_index!)?.role, 'large');
  const turns = conversationTurns(events, items);
  assert.deepEqual(turns.map(turn => turn.prompt?.event_index), [prompt.event_index]);
  assert.deepEqual(conversationAnswers(turns[0].rest, items).map(found => found.answer?.event_index), [large.event_index, answer.event_index], 'it shows, as an answer would');
  assert.equal(conversationItemOf(event({ role: 'assistant', deferred: true }), claude).role, 'answer', 'a large answer stays an answer');
});

test('a message of the person\'s without text starts no turn, and joins the prompt it came with', () => {
  next = 0;
  const at = (second: number) => `2031-01-02T03:04:${String(second).padStart(2, '0')}.000Z`;
  const first = said('user', 'Fix the parser.', { ts: at(1) });
  const answer = said('assistant', 'Fixed.', { ts: at(2) });
  // One record held an image and words: the image became a message without text, from the same moment.
  const image = said('user', '', { ts: at(3) });
  const words = said('user', 'Why is this red?', { ts: at(3) });
  const reply = said('assistant', 'A lint error.', { ts: at(4) });
  // Two of them from one record, with no words after them from that moment, then a prompt a moment later: one message,
  // so one row.
  const lone = said('user', ' \n\t', { ts: at(5) });
  const second = event({ role: 'user', blocks: [], ts: at(5) });
  const later = said('user', 'And this one?', { ts: at(6) });
  const events = [first, answer, image, words, reply, lone, second, later];
  const items = conversationItems(events, claude);
  assert.deepEqual(events.map(shown => items.get(shown.event_index!)?.role), ['prompt', 'answer', 'attachment', 'prompt', 'answer', 'attachment', 'attachment', 'prompt']);
  assert.deepEqual(events.filter(shown => items.get(shown.event_index!)?.merged).map(shown => shown.event_index), [second.event_index]);
  assert.equal(conversationEventIsPrompt(image, claude), false);
  const turns = conversationTurns(events, items);
  assert.deepEqual(turns.map(turn => ({ prompt: turn.prompt?.event_index, attachments: turn.attachments?.map(shown => shown.event_index), rest: indexes(turn.rest) })), [
    { prompt: first.event_index, attachments: undefined, rest: [answer.event_index] },
    { prompt: words.event_index, attachments: [image.event_index], rest: [reply.event_index, lone.event_index] },
    { prompt: later.event_index, attachments: undefined, rest: [] },
  ]);
  assert.deepEqual(conversationAnswers(turns[1].rest, items).map(found => found.answer?.event_index), [reply.event_index, lone.event_index],
    'one that joins no prompt is a row of its own');
  // Before the first prompt, and in a sub-session, where an unmarked user message is otherwise the parent's.
  next = 0;
  const leading = said('user', '', { ts: at(1) });
  const prompt = said('user', 'Go on.', { ts: at(2) });
  assert.deepEqual(conversationTurns([leading, prompt], conversationItems([leading, prompt], claude)).map(turn => [turn.prompt?.event_index ?? null, indexes(turn.rest)]),
    [[null, [leading.event_index]], [prompt.event_index, []]]);
  assert.equal(conversationItemOf(said('user', ''), sub).role, 'attachment');
  assert.equal(conversationItemOf(said('user', '', { agent_message: true, agent_author: 'a1' }), claude).role, 'exchange', 'an agent\'s message is not the person\'s');
  assert.equal(conversationItemOf(said('assistant', ''), claude).role, 'answer');
});

test('the messages without text of one moment are one row, whatever follows them', () => {
  next = 0;
  const at = (second: number) => `2031-01-02T03:04:${String(second).padStart(2, '0')}.000Z`;
  const ask = said('assistant', 'Send a screenshot.', { ts: at(1) });
  // One record held an image and an empty text: two messages without text, from one moment, and no words.
  const image = said('user', '', { ts: at(2) });
  const empty = said('user', '', { ts: at(2) });
  const work = event({ kind: 'tool_call', tool_name: 'Read', call_id: 'c1', ts: at(3) });
  const reply = said('assistant', 'The button is red.', { ts: at(4) });
  // Others a moment apart stay apart; a later pair before words of its own moment joins them once.
  const apart = said('user', '', { ts: at(5) });
  const pair = [said('user', '', { ts: at(6) }), said('user', '', { ts: at(6) })];
  const words = said('user', 'And these?', { ts: at(6) });
  const events = [ask, image, empty, work, reply, apart, ...pair, words];
  const items = conversationItems(events, claude);
  assert.deepEqual(events.filter(shown => items.get(shown.event_index!)?.merged).map(shown => shown.event_index), [empty.event_index, pair[1].event_index]);
  const turns = conversationTurns(events, items);
  assert.deepEqual(turns.map(turn => ({ prompt: turn.prompt?.event_index ?? null, attachments: turn.attachments?.map(shown => shown.event_index), rest: indexes(turn.rest) })), [
    { prompt: null, attachments: undefined, rest: [ask.event_index, image.event_index, work.event_index, reply.event_index, apart.event_index] },
    { prompt: words.event_index, attachments: [pair[0].event_index], rest: [] },
  ]);
  assert.deepEqual(conversationAnswers(turns[0].rest, items).map(found => [indexes(found.work), found.answer?.event_index]),
    [[[], ask.event_index], [[], image.event_index], [[work.event_index], reply.event_index], [[], apart.event_index]]);
  // Without a moment of their own, they stay apart.
  next = 0;
  const untimed = [said('user', ''), said('user', '')];
  assert.deepEqual([...conversationItems(untimed, claude).values()].map(item => item.merged ?? false), [false, false]);
});
