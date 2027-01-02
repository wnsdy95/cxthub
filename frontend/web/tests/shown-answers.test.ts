import assert from 'node:assert/strict';
import { test } from 'node:test';
import { anchoredParts, type AnchoredPart } from '../src/anchoredSessions';
import { closedAnswer, closedHit, commitReports, conversationHash, holdsShown, openMark, shownNow } from '../src/shownAnswers';
import type { AnchoredSearchHit, AnchoredSession, AnchoredSessionBody, AnchoredSessionSummary } from '../src/types';

const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00.5Z`;
const sha = 'a'.repeat(40);
const listed = (id: string, more: Partial<AnchoredSessionSummary> = {}): AnchoredSessionSummary => ({ provider: 'claude', session_id: id, sub: false, revision: 1, body_hash: '', records: 1, commands: 1,
  segments: 1, content: true, commits: [], updated_at: at(50), shared: true, ...more });
const shown = (minute: number) => ({ since: at(minute), first_event: 4 });

const range = (first_event: number, events: number) => ({ first: '', last: '', first_ordinal: 0, last_ordinal: 0, commands: 0, first_event, events });
const body = (more: Partial<AnchoredSessionBody>): AnchoredSessionBody => ({ rule_version: 1, sub: false, scope: 'working-folder', records: 1, commands: 1, copied_records: 0, segments: [], content: { events: 20 }, ...more });
const segment = { ...range(0, 6), closes_turn: false, commits: [] };
const rest = { ...range(6, 14), unplaced: false, places: [] };

test('the key of a conversation names what can be read of it', () => {
  const mark = (value: AnchoredSessionBody) => openMark(anchoredParts(value), value.shown);
  assert.equal(mark(body({ segments: [segment], uncommitted: rest })), '', 'all of it: the reader\'s own, or pushed');
  assert.equal(mark(body({ segments: [segment], uncommitted: rest, shown: shown(5) })), '', 'the reader\'s own, shown to teammates');
  assert.equal(mark(body({ segments: [segment], uncommitted: { ...rest, events: 2, partial: true } })), ';0-6,6-8', 'open in part');
  const piece = body({ segments: [segment], uncommitted: { ...rest, members_only: true }, shown: { ...shown(5), open: [[6, 10], [12, 20]] } });
  assert.equal(mark(piece), `${at(5)};0-6,6-10,12-20`);
  // Turned off and on again, or a push that opened the beginning: another key.
  assert.notEqual(mark({ ...piece, shown: { ...piece.shown!, since: at(6) } }), mark(piece));
  assert.notEqual(mark({ ...piece, shown: { ...piece.shown!, open: [[8, 10], [12, 20]] } }), mark(piece));
  assert.equal(conversationHash('claude', 'one', 3, ''), 'anchored:claude/one@3');
  assert.equal(conversationHash('claude', 'one', 3, ';0-2'), 'anchored:claude/one@3#;0-2');
});

test('the key of what a commit\'s page reads names since when its sessions are shown', () => {
  assert.equal(commitReports([listed('one', { revision: 2 })]), 'claude:one@2');
  assert.equal(commitReports([listed('one'), listed('two', { shown: shown(5) })]), `claude:one@1,claude:two@1#${at(5)}`);
});

const REPO = 'repo';
const data = (since?: string) => ({ body: { ...(since ? { shown: { since, first_event: 4 } } : {}) } }) as unknown as AnchoredSession;
const key = {
  session: (since?: string) => ['anchored-session', REPO, 'claude', 'one', 1, ...(since ? [since] : [])],
  events: (mark: string) => ['anchored-events', REPO, 'claude', 'one', 1, 0, ...(mark ? [mark] : [])],
  tools: (mark: string) => ['anchored-tools', REPO, 'claude', 'one', 1, 6, 14, ...(mark ? [mark] : [])],
  long: (mark: string) => ['anchored-events', REPO, conversationHash('claude', 'one', 1, mark), 0, 'body', 'event', 7],
  commit: (since?: string) => ['anchored-commit-summaries', REPO, sha, commitReports([listed('other'), listed('one', since ? { shown: { since, first_event: 4 } } : {})])],
};

test('what an author stopped showing is taken out of every kept answer', () => {
  const now = (sessions: AnchoredSessionSummary[]) => shownNow(sessions).since;
  const closed = (sessions: AnchoredSessionSummary[]) => [
    closedAnswer(REPO, now(sessions), key.session(at(5)), data(at(5))), closedAnswer(REPO, now(sessions), key.events(`${at(5)};0-6`)),
    closedAnswer(REPO, now(sessions), key.tools(`${at(5)};0-6`)), closedAnswer(REPO, now(sessions), key.long(`${at(5)};0-6`)),
    closedAnswer(REPO, now(sessions), key.commit(at(5))),
  ];
  assert.deepEqual(closed([listed('one', { shown: shown(5) })]), [false, false, false, false, false], 'still shown');
  assert.deepEqual(closed([listed('one')]), [true, true, true, true, true], 'turned off');
  assert.deepEqual(closed([listed('one', { shown: shown(6) })]), [true, true, true, true, true], 'turned on again, or its beginning was pushed');
  assert.deepEqual(closed([]), [true, true, true, true, true], 'the session is not listed any more');
  // The reader's own session is the reader's to read, whoever else does.
  assert.deepEqual(closed([listed('one', { shared: false })]), [false, false, false, false, false]);
  assert.equal(closedAnswer('another', now([]), key.events(`${at(5)};0-6`)), false, 'another repository');
});

test('what everybody reads is kept', () => {
  const none = shownNow([listed('one'), listed('other')]).since;
  for (const kept of [key.session(), key.events(''), key.events(';0-6'), key.tools(''), key.tools(';0-6'), key.long(''), key.long(';0-6'), key.commit(), ['anchored-notes', REPO], ['anchored-sessions', REPO]]) {
    assert.equal(closedAnswer(REPO, none, kept, data()), false, JSON.stringify(kept));
    assert.equal(holdsShown(kept, data()), false);
  }
  assert.equal(holdsShown(key.commit(at(5))), true);
  assert.equal(closedAnswer(REPO, none, key.session(), data(at(5))), true, 'a report read before the list, under a key that names nothing');
});

test('what a freshly read session says counts for it alone', () => {
  const read = (tool: string, id: string) => (tool === 'claude' && id === 'one' ? '' : undefined);
  assert.equal(closedAnswer(REPO, read, key.events(`${at(5)};0-6`)), true);
  assert.equal(closedAnswer(REPO, read, ['anchored-events', REPO, 'claude', 'two', 1, 0, `${at(5)};0-6`]), false);
});

test('a search hit in what is not shown any more is not drawn', () => {
  const hit = (more: Partial<AnchoredSearchHit>): AnchoredSearchHit => ({ kind: 'segment', title: 'user', provider: 'claude', session_id: 'one', ...more });
  const on = shownNow([listed('one', { shown: shown(5), commits: [{ sha, segment_no: 1, rule: 'printed-number', members_only: true }] })]), off = shownNow([listed('one')]);
  assert.deepEqual([closedHit(hit({ shown: shown(5) }), on), closedHit(hit({ shown: shown(5) }), off)], [false, true]);
  assert.equal(closedHit(hit({}), off), false, 'a hit in what is pushed');
  assert.equal(closedHit(hit({ shown: shown(5) }), shownNow([listed('one', { shown: shown(6) })])), true);
  const commit: AnchoredSearchHit = { kind: 'commit', title: 'Not pushed', commit: sha, shown: shown(5) };
  assert.deepEqual([closedHit(commit, on), closedHit(commit, off)], [false, true]);
});
