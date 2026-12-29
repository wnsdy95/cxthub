import assert from 'node:assert/strict';
import { anchoredHeld, anchoredKey } from '../src/anchoredSessions';
import { lastCommit, onlyReader, restNotice } from '../src/restNotice';
import type { AnchoredSessionBody, AnchoredSessionSummary } from '../src/types';

const NOW = Date.parse('2031-01-20T12:00:00Z');
const ago = (minutes: number) => new Date(NOW - minutes * 60_000).toISOString();
const DAY = 24 * 60;
type Rest = NonNullable<AnchoredSessionSummary['uncommitted']>;

function own(id: string, ended: number, rest: Partial<Rest>, more: Partial<AnchoredSessionSummary> = {}): AnchoredSessionSummary {
  return { provider: 'claude', session_id: id, sub: false, revision: 1, body_hash: 'sha256:1', records: 4, commands: 2, segments: 0, content: true, commits: [], updated_at: ago(ended),
    uncommitted: { commands: 2, started_at: ago(ended + 5), ended_at: ago(ended), unplaced: true, places: [], ...rest }, ...more };
}
const turns = (count: number) => Array.from({ length: count }, (_, at) => ({ first_ordinal: at }));
const report = (commands = 2, marks: number | null = 3): AnchoredSessionBody['uncommitted'] =>
  ({ first: 'a', last: 'b', first_ordinal: 0, last_ordinal: 3, commands, places: [], unplaced: true, ...(marks === null ? {} : { turns: turns(marks) }) });
function notice(sessions: AnchoredSessionSummary[], id: string, rest = report()) {
  return restNotice(anchoredHeld(new Map(sessions.map(session => [anchoredKey(session.provider, session.session_id), session])), NOW), anchoredKey('claude', id), rest);
}

const WHOLE = { onlyYou: true, held: true };
const MARK = { onlyYou: true, held: false };

// What waits to be committed and pushed, and what was set aside: marked, and said.
assert.deepEqual(notice([own('one', 2 * 60, { open: 'none' })], 'one'), WHOLE, 'waiting');
assert.deepEqual(notice([own('one', 20 * DAY, { open: 'none' })], 'one'), WHOLE, 'set aside for 14 days');
// Still being worked on: marked, and not said.
assert.deepEqual(notice([own('one', 59, { open: 'none' })], 'one'), MARK, 'under an hour old');
assert.deepEqual(notice([own('one', 60, { open: 'none' })], 'one'), WHOLE, 'an hour old');

// A sub-session that opens with the place in its parent: no commit in it opens it.
const parent = own('parent', 2 * 60, { open: 'none' });
const child = (open: boolean, rest: Partial<Rest> = { open: 'none' }) => own('child', 3 * 60, rest, { sub: true, parent: 'parent', spawned_in: { uncommitted: true, rule: 'tool-call', open } });
assert.deepEqual(notice([parent, child(false)], 'child'), MARK, 'opens with its parent');
assert.deepEqual(notice([parent, child(false)], 'parent'), WHOLE, 'the parent itself');
assert.equal(notice([own('parent', 2 * 60, { open: 'whole' }), child(true, { open: 'whole' })], 'child'), undefined, 'opened with its parent');

// Open in part: others read its beginning, so it is not the reader's alone, and how far it is open is said.
assert.deepEqual(notice([own('one', 2 * 60, { open: 'partial', held_turns: 2 })], 'one'), { onlyYou: false, held: false, partial: { turns: 2 } });
assert.deepEqual(notice([own('one', 2 * 60, { open: 'none', opens_unstored: 'partial' })], 'one'), { onlyYou: false, held: false, partial: { unstored: true } });

// Nothing is said of a part that is open, or that the server opens on its next read.
assert.equal(notice([own('one', 2 * 60, { open: 'whole' })], 'one'), undefined, 'open');
assert.equal(notice([own('one', 2 * 60, { open: 'none', opens_unstored: 'whole' })], 'one'), undefined, 'opened by the rule, not stored yet');
// Nor of another member's session, even if it had a mark, beside one of the reader's own that has them.
assert.equal(notice([parent, own('theirs', 2 * 60, { open: 'none' }, { shared: true })], 'theirs'), undefined, 'another member\'s');
// An archived session is in no list but the one of archived sessions.
assert.equal(notice([parent], 'archived'), undefined, 'archived');
// Nor when the server does not say what is open.
assert.equal(notice([own('one', 2 * 60, {})], 'one'), undefined, 'a server without the marks');
// Nor of a session that ends at its last commit.
assert.equal(restNotice(anchoredHeld(new Map([['claude:parent', parent]]), NOW), 'claude:parent', undefined), undefined, 'no such part');

// A single turn that ran no command is marked and not said.
const waiting = [own('one', 2 * 60, { open: 'none' })];
assert.deepEqual(notice(waiting, 'one', report(0, 1)), MARK, 'one turn without a command');
assert.deepEqual(notice(waiting, 'one', report(1, 1)), WHOLE, 'one turn with a command');
assert.deepEqual(notice(waiting, 'one', report(0, 2)), WHOLE, 'two turns without a command');
assert.deepEqual(notice(waiting, 'one', report(0, null)), WHOLE, 'a report without turn marks');

// The commit a note about what followed can be written at: the last one the session made, or its copy on the remote.
{
  type Segments = AnchoredSessionBody['segments'];
  const segment = (...shas: string[]) => ({ commits: shas.map(sha => ({ sha, rule: 'printed-number' })) }) as unknown as Segments[number];
  const listed = (more: Partial<AnchoredSessionSummary['commits'][number]>) => ({ commits: [{ sha: 'c', segment_no: 2, rule: 'printed-number' as const, ...more }] });
  const segments = [segment('a'), segment('b', 'c')];
  assert.equal(lastCommit(segments, listed({})), 'c', 'the server has not read the remote');
  assert.equal(lastCommit(segments, listed({ on_remote: true })), 'c');
  assert.equal(lastCommit(segments, listed({ on_remote: false })), 'c', 'not pushed yet');
  assert.equal(lastCommit(segments, listed({ on_remote: false, copies: ['d'] })), 'd', 'replaced by a rebase');
  assert.equal(lastCommit(segments, undefined), 'c', 'not listed yet');
  assert.equal(lastCommit([], undefined), undefined, 'no commit');
}

// Nobody else can read the repository: private, in the reader's own space, and no other member.
const alex = { id: 'alex-id', username: 'alex' };
const home = { visibility: 'private' as const, owner_username: 'alex' };
const me = { user_id: 'alex-id' };
assert.equal(onlyReader(home, alex, [me]), true);
assert.equal(onlyReader({ owner_username: 'alex' }, alex, [me]), true, 'an empty visibility is private');
assert.equal(onlyReader({ ...home, visibility: 'public' }, alex, [me]), false, 'public');
assert.equal(onlyReader({ ...home, owner_username: 'acme' }, alex, [me]), false, 'an organization and its teams give roles that no member list names');
assert.equal(onlyReader(home, alex, [me, { user_id: 'mina-id' }]), false, 'a second member');
assert.equal(onlyReader(home, alex, undefined), false, 'the member list was not read');
assert.equal(onlyReader(home, undefined, [me]), false, 'the reader is not known');
