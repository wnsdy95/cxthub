import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  anchoredBranchCommits, anchoredCompare, anchoredKey, anchoredNotesFor, anchoredOpenStarts, anchoredPartIndex, anchoredPartners, anchoredParts, anchoredSegmentCommits, anchoredStart,
  anchoredCommitMakers, anchoredHeldClock, anchoredSessionName, anchoredSessionTitle, anchoredSnippet, anchoredStream, buildAnchoredIndex, anchoredNextStart, HELD_STALE_MS,
  type AnchoredCommitRow, type AnchoredHeld, type AnchoredIndex, type AnchoredRemote,
} from '../src/anchoredSessions';
import type { AnchoredNote, AnchoredSessionBody, AnchoredSessionSummary, BranchLifetime, RemoteCommit } from '../src/types';

const sha = (letter: string) => letter.repeat(40);
const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;
const summary = (id: string, extra: Partial<AnchoredSessionSummary> = {}): AnchoredSessionSummary => ({
  provider: 'claude', session_id: id, sub: false, revision: 1, body_hash: `sha256:${'0'.repeat(64)}`, records: 4, commands: 2, segments: 0,
  content: true, commits: [], updated_at: at(59), ...extra,
});
const lifetime = (id: string, name: string, opened: number, closed?: number): BranchLifetime => ({
  repo_id: `sha256:${'1'.repeat(64)}`, ledger_id: id.repeat(32), name, opened_at: at(opened), opened_by: { kind: 'registered', account: 'member' },
  ...(closed === undefined ? {} : { closed_at: at(closed), closed_by: { kind: 'hosting-push' as const } }), linked: [],
});

test('sessions are listed under the parent that is among the reports', () => {
  const index = buildAnchoredIndex([
    summary('older', { started_at: at(1) }),
    summary('parent', { started_at: at(5), segments: 1 }),
    summary('late-child', { sub: true, parent: 'parent', started_at: at(9) }),
    summary('early-child', { sub: true, parent: 'parent', started_at: at(6) }),
    summary('orphan', { sub: true, parent: 'not-uploaded', started_at: at(7) }),
    summary('parent', { provider: 'codex', started_at: at(2) }),
  ]);
  assert.deepEqual(index.roots.map(root => anchoredKey(root.provider, root.session_id)), ['claude:orphan', 'claude:parent', 'codex:parent', 'claude:older']);
  assert.deepEqual(index.children.get('claude:parent')?.map(child => child.session_id), ['early-child', 'late-child']);
  assert.equal(index.children.has('codex:parent'), false, 'the same identifier under another tool is another session');
  assert.equal(index.sessions.size, 6);
});

test('a commit lists every segment that ends at it, newest commit first', () => {
  const index = buildAnchoredIndex([
    summary('one', { segments: 2, commits: [
      { sha: sha('a'), segment_no: 1, rule: 'printed-number', subject: 'first', created_at: at(10) },
      { sha: sha('b'), segment_no: 2, rule: 'same-folder-and-time', created_at: at(20) },
      { sha: sha('c'), segment_no: 2, rule: 'same-folder-and-time' },
    ] }),
    summary('two', { segments: 1, commits: [{ sha: sha('a'), segment_no: 1, rule: 'printed-number', subject: 'ignored when the first one named it' }] }),
  ]);
  assert.deepEqual(index.commits.map(commit => commit.sha), [sha('b'), sha('a'), sha('c')], 'a commit without a time sorts last');
  const shared = index.commitBySha.get(sha('a'))!;
  assert.equal(shared.subject, 'first');
  assert.deepEqual(shared.links.map(link => `${link.session_id}#${link.segment_no}`), ['one#1', 'two#1']);
  assert.deepEqual(anchoredSegmentCommits(index.sessions.get('claude:one'), 2), [sha('b'), sha('c')], 'one command can make several commits');
  assert.deepEqual(anchoredSegmentCommits(undefined, 1), []);
});

test('the caller\'s work before a push is the commits the remote lacks and the parts not committed yet', () => {
  const part = (minute: number) => ({ commands: 1, ended_at: at(minute), unplaced: false, places: [] });
  const index = buildAnchoredIndex([
    summary('mine', { segments: 3, uncommitted: part(40), commits: [
      { sha: sha('a'), segment_no: 1, rule: 'printed-number', created_at: at(10), on_remote: true },
      { sha: sha('b'), segment_no: 2, rule: 'printed-number', created_at: at(20), on_remote: false },
      { sha: sha('c'), segment_no: 3, rule: 'printed-number', created_at: at(30), on_remote: false },
      { sha: sha('d'), segment_no: 3, rule: 'printed-number', created_at: at(31), on_remote: false, copies: [sha('e')] },
      { sha: sha('f'), segment_no: 3, rule: 'printed-number', created_at: at(32) },
    ] }),
    summary('idle', { started_at: at(1) }),
    summary('talk', { uncommitted: part(50) }),
    summary('theirs', { shared: true, uploader: 'bob', segments: 1, uncommitted: part(55),
      commits: [{ sha: sha('9'), segment_no: 1, rule: 'printed-number', created_at: at(56), on_remote: false }] }),
  ]);
  // A server that does not say what is open: every item waits, as before, folded by root session.
  assert.equal(index.held.marked, false);
  assert.equal(index.held.counted, 4);
  assert.deepEqual(index.held.groups.map(group => [group.root, group.entries.map(entry => entry.sha ?? entry.key)]), [
    ['claude:talk', ['claude:talk']],
    ['claude:mine', [sha('c'), sha('b'), 'claude:mine']],
  ], 'newest first; not one on the remote, copied there, or not yet checked; never another member\'s');
  assert.ok(index.held.groups.flatMap(group => group.entries).every(entry => entry.class === 'waiting'));
  assert.deepEqual([index.held.stale, index.held.stuck], [[], []]);
});

test('an archived session is held apart from everything the tab lists', () => {
  const part = (minute: number) => ({ commands: 1, ended_at: at(minute), unplaced: false, places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' as const }] });
  const index = buildAnchoredIndex([
    summary('kept', { segments: 1, commits: [{ sha: sha('a'), segment_no: 1, rule: 'printed-number', created_at: at(10), on_remote: false }] }),
    summary('old', { archived_at: at(50), segments: 1, uncommitted: part(40),
      commits: [{ sha: sha('a'), segment_no: 1, rule: 'printed-number', created_at: at(10), on_remote: false }, { sha: sha('b'), segment_no: 1, rule: 'printed-number', created_at: at(20), on_remote: false }] }),
    summary('older', { archived_at: at(45) }),
    summary('child', { parent: 'old', sub: true }),
  ]);
  assert.deepEqual([...index.archived.keys()], ['claude:old', 'claude:older'], 'the one archived last comes first');
  assert.deepEqual([...index.sessions.keys()], ['claude:kept', 'claude:child']);
  assert.deepEqual(index.roots.map(root => root.session_id).sort(), ['child', 'kept'], 'a session whose parent is archived is listed on its own');
  assert.deepEqual(index.commits.map(commit => commit.sha), [sha('a')], 'a commit only an archived session made is not listed');
  assert.deepEqual(index.commitBySha.get(sha('a'))!.links.map(link => link.session_id), ['kept']);
  assert.equal(index.held.counted, 1, 'what is archived does not wait for a push');
  assert.deepEqual(index.held.groups.map(group => [group.root, group.entries.map(entry => [entry.sha, entry.links])]),
    [['claude:kept', [[sha('a'), [{ key: 'claude:kept', segment: 1 }]]]]]);
  assert.deepEqual(index.worktrees, [], 'and makes no worktree row');
  assert.equal(buildAnchoredIndex([summary('one')]).archived.size, 0);
});

// The caller's own work as a server that tells what is open lists it, measured at a fixed time.
const NOW = Date.parse('2031-02-01T00:00:00Z');
const ago = (minutes: number) => new Date(NOW - minutes * 60_000).toISOString();
const DAY = 24 * 60;
type Summary = AnchoredSessionSummary;
const ownPart = (ended: number, extra: Partial<NonNullable<Summary['uncommitted']>> = {}): NonNullable<Summary['uncommitted']> =>
  ({ commands: 1, started_at: ago(ended + 5), ended_at: ago(ended), unplaced: false, places: [], open: 'none', ...extra });
const ownCommit = (letter: string, segment: number, minutes: number, extra: Partial<Summary['commits'][number]> = {}): Summary['commits'][number] =>
  ({ sha: sha(letter), segment_no: segment, rule: 'printed-number', created_at: ago(minutes), on_remote: false, open: false, ...extra });
const spawnedIn = (parent: string, started: number, place: NonNullable<Summary['spawned_in']>, uncommitted: NonNullable<Summary['uncommitted']>, id: string): Summary =>
  summary(id, { sub: true, parent, started_at: ago(started), spawned_in: place, uncommitted });
const marked: Summary[] = [
  summary('main', { started_at: ago(30 * DAY), segments: 7, commits: [
    ownCommit('a', 1, 25 * DAY, { on_remote: true, open: true }),
    ownCommit('b', 2, 2 * DAY),
    ownCommit('c', 3, 20 * DAY),
    // On the remote, and the rule opens its segment, but nothing stored that.
    ownCommit('d', 4, DAY, { on_remote: true, opens_unstored: true }),
    // Not on the remote, but its segment opened through the other commit of it.
    ownCommit('e', 5, DAY, { open: true }), ownCommit('5', 5, DAY, { on_remote: true, open: true }),
    // The remote's read is unfinished: the commit is not said to be missing, so its segment is not listed.
    ownCommit('f', 6, DAY, { on_remote: undefined }),
    ownCommit('g', 7, 3 * DAY),
  // The beginning of its part was open while the session was cut another way; two turns after it are not.
  ], uncommitted: ownPart(3 * 60, { open: 'partial', open_by: { kind: 'commit', commit: sha('7') }, held_turns: 2, held_from: ago(4 * 60),
    places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' }] }) }),
  spawnedIn('main', 29 * DAY, { segment_no: 1, rule: 'tool-call', open: true }, ownPart(2 * DAY, { open: 'whole', open_by: { kind: 'spawned', parent: 'main' } }), 'opened'),
  spawnedIn('main', 3 * DAY, { segment_no: 2, rule: 'tool-call', open: false }, ownPart(2 * DAY), 'nested'),
  spawnedIn('nested', 2.5 * DAY, { uncommitted: true, rule: 'tool-call', open: false }, ownPart(2 * DAY), 'nested-deep'),
  // Spawned where its parent waits, but the beginning of its own part, then all of it, was open while it was cut
  // another way. A part that passed through a branch does not stand on its own for it: a push of a branch opens nothing.
  spawnedIn('main', 3 * DAY, { segment_no: 2, rule: 'tool-call', open: false },
    ownPart(2 * DAY, { open: 'partial', open_by: { kind: 'commit', commit: sha('6') }, held_turns: 1, held_from: ago(2 * DAY + 2) }), 'cut-open'),
  spawnedIn('main', 3 * DAY, { segment_no: 2, rule: 'tool-call', open: false }, ownPart(2 * DAY, { open: 'whole', open_by: { kind: 'commit', commit: sha('6') } }), 'cut-open-whole'),
  spawnedIn('main', 3 * DAY, { segment_no: 2, rule: 'tool-call', open: false },
    ownPart(2 * DAY, { places: [{ worktree: 'agent', branch: 'worktree-agent', rule: 'head-log' }] }), 'on-a-branch'),
  // Spawned in the commit set aside 20 days ago: one went on until yesterday, one did not.
  spawnedIn('main', 21 * DAY, { segment_no: 3, rule: 'tool-call', open: false }, ownPart(DAY), 'fresh-under-stale'),
  spawnedIn('main', 21 * DAY, { segment_no: 3, rule: 'tool-call', open: false }, ownPart(20 * DAY), 'stale-under-stale'),
  spawnedIn('main', 3 * DAY, { segment_no: 6, rule: 'tool-call', open: false }, ownPart(2 * DAY), 'unlisted-parent'),
  spawnedIn('main', 28 * DAY, { segment_no: 1, rule: 'tool-call', open: true }, ownPart(2 * DAY, { opens_unstored: 'whole' }), 'stuck-child'),
  // Spawned in the part of main whose beginning is open: after what is open, and in it.
  spawnedIn('main', 6 * 60, { uncommitted: true, rule: 'tool-call', open: false }, ownPart(5 * 60), 'in-tail'),
  spawnedIn('main', 7 * 60, { uncommitted: true, rule: 'tool-call', open: true }, ownPart(5 * 60, { open: 'whole' }), 'in-head'),
  summary('live', { started_at: ago(30), uncommitted: ownPart(10) }),
  spawnedIn('live', 20, { uncommitted: true, rule: 'tool-call', open: false }, ownPart(5), 'live-child'),
  // The same commits from another session: one of its segments is open, the other is not.
  summary('second', { started_at: ago(4 * DAY), segments: 2, commits: [ownCommit('b', 1, 2 * DAY, { open: true }), ownCommit('g', 2, 3 * DAY)] }),
  summary('old', { started_at: ago(31 * DAY), uncommitted: ownPart(30 * DAY) }),
  summary('put-away', { archived_at: ago(DAY), uncommitted: ownPart(2 * DAY) }),
  summary('theirs', { shared: true, uploader: 'bob', segments: 1, uncommitted: ownPart(2 * DAY), commits: [ownCommit('9', 1, DAY)] }),
];
const shape = (groups: AnchoredHeld['groups']) => groups.map(group => [group.root, group.entries.map(entry => {
  const what = `${entry.class} ${entry.sha ? `${entry.sha.slice(0, 1)} ${entry.links.map(link => `${link.key.slice(7)}#${link.segment}`).join(',')}` : entry.key.slice(7)}`;
  return entry.subs.length ? `${what} < ${entry.subs.map(key => key.slice(7)).join(',')}` : what;
})]);

test('the caller\'s work before a push is classed by what of it is open, and only what the caller can open is counted', () => {
  const held = buildAnchoredIndex(marked, [], { now: NOW }).held;
  assert.equal(held.marked, true);
  assert.deepEqual(shape(held.groups), [
    // What is still being worked on is listed first, and what was spawned in it sits under it.
    ['claude:live', ['in-progress live < live-child']],
    ['claude:main', [
      // Commits first, newest first, each with the sub-sessions spawned in its segment, also those they spawned and the
      // one that passed through a branch of its own.
      'waiting b main#2 < nested,on-a-branch,nested-deep',
      'waiting g main#7',
      // The part open in part, with the sub-session spawned after what is open.
      'waiting main < in-tail',
      'waiting fresh-under-stale',
      // A sub-session open in part stands on its own, and so does one whose parent's segment is not listed.
      'waiting cut-open',
      'waiting unlisted-parent',
    ]],
    ['claude:second', ['waiting g second#2']],
  ]);
  assert.deepEqual(shape(held.stale), [['claude:main', ['stale c main#3 < stale-under-stale']], ['claude:old', ['stale old']]]);
  assert.deepEqual(shape(held.stuck), [['claude:main', ['stuck d main#4', 'stuck stuck-child']]]);
  // b and g once each, and the four parts.
  assert.equal(held.counted, 6);
  assert.equal(held.changesAt, NOW + 50 * 60_000, 'the list is classed again once the part of live is an hour old');
  const listed = [...held.groups, ...held.stale, ...held.stuck].flatMap(group => group.entries);
  for (const gone of ['opened', 'cut-open-whole', 'in-head', 'put-away', 'theirs']) {
    assert.ok(!listed.some(entry => entry.key === `claude:${gone}` || entry.subs.includes(`claude:${gone}`)), `${gone} is not listed`);
  }
  assert.ok(!listed.some(entry => ['a', 'e', '5', 'f', '9'].some(letter => entry.sha === sha(letter))), 'no open, unknown or other member\'s commit is listed');
  const main = held.groups[1].entries.find(entry => entry.key === 'claude:main' && entry.kind === 'part')!;
  assert.deepEqual(main.partial, { turns: 2, from: ago(4 * 60) });
  assert.deepEqual(held.groups[1].entries.find(entry => entry.key === 'claude:cut-open')!.partial, { turns: 1, from: ago(2 * DAY + 2) });
});

test('a sub-session waits with its spawn point whatever branch it passed through; a segment open in part and a part the rule opens in part still wait', () => {
  const branch = (name: string) => [{ worktree: 'app', branch: name, rule: 'recorded-by-tool' as const }];
  const listed: Summary[] = [
    summary('root', { started_at: ago(10 * DAY), segments: 3, commits: [
      // A commit set aside, on no branch, that nobody pushed.
      ownCommit('w', 1, 9 * DAY, { subject: 'wip: set aside' }),
      // A range stored while the session was cut another way opens the beginning of this segment: the team reads that
      // much. The same commit also ends the next segment, of which nothing is open.
      ownCommit('p', 2, 2 * DAY, { open_part: true }), ownCommit('p', 3, 2 * DAY),
    ],
    // The rule opens the beginning of the part; nothing stores it, and two turns after it wait.
    uncommitted: ownPart(3 * 60, { opens_unstored: 'partial', held_turns: 2, held_from: ago(4 * 60), places: branch('feature') }) }),
    // Spawned in the set-aside commit's segment: on a branch of its own, on none, and on the branch its parent went on
    // working on. A push of a branch opens none of them: each opens only with that commit, and waits with it.
    spawnedIn('root', 9.5 * DAY, { segment_no: 1, rule: 'tool-call', open: false }, ownPart(9 * DAY, { places: branch('claude/feature') }), 'own-branch'),
    spawnedIn('root', 9.5 * DAY, { segment_no: 1, rule: 'tool-call', open: false }, ownPart(9 * DAY), 'no-branch'),
    spawnedIn('root', 9.5 * DAY, { segment_no: 1, rule: 'tool-call', open: false }, ownPart(9 * DAY, { places: branch('feature') }), 'commit-same'),
    // A parent with no part after its last commit: a sub-session on a branch waits with its commit all the same.
    summary('bare', { started_at: ago(9 * DAY), segments: 1, commits: [ownCommit('x', 1, 8 * DAY)] }),
    spawnedIn('bare', 8.5 * DAY, { segment_no: 1, rule: 'tool-call', open: false }, ownPart(8.1 * DAY, { places: branch('feature') }), 'bare-sub'),
    // Spawned in the part after the last commit: on the part's own branch, on none, and on a branch the part is not on.
    spawnedIn('root', 2.5 * 60, { uncommitted: true, rule: 'tool-call', open: false }, ownPart(2 * 60, { places: branch('feature') }), 'tail-same'),
    spawnedIn('root', 2.2 * 60, { uncommitted: true, rule: 'tool-call', open: false }, ownPart(2 * 60), 'tail-after'),
    spawnedIn('root', 2.1 * 60, { uncommitted: true, rule: 'tool-call', open: false }, ownPart(2 * 60, { places: branch('other') }), 'tail-other'),
    // Open in part as stored, and the rule opens a little more that is not stored: the rest still waits.
    summary('more', { started_at: ago(6 * 60), uncommitted: ownPart(5 * 60, { open: 'partial', open_by: { kind: 'commit', commit: sha('6') },
      opens_unstored: 'partial', held_turns: 1, held_from: ago(5.5 * 60), places: branch('feature') }) }),
    // The rule opens all of it and nothing stores it: the server's problem, whatever the caller does.
    summary('all', { started_at: ago(3 * DAY), uncommitted: ownPart(2 * DAY, { open: 'partial', open_by: { kind: 'commit', commit: sha('6') },
      opens_unstored: 'whole', places: branch('feature') }) }),
  ];
  const held = buildAnchoredIndex(listed, [], { now: NOW }).held;
  assert.deepEqual(shape(held.groups), [
    ['claude:root', [
      'waiting p root#2',
      'waiting p root#3',
      'waiting w root#1 < commit-same,no-branch,own-branch',
      'waiting root < tail-same,tail-after,tail-other',
    ]],
    ['claude:more', ['waiting more']],
    ['claude:bare', ['waiting x bare#1 < bare-sub']],
  ]);
  assert.deepEqual(shape(held.stuck), [['claude:all', ['stuck all']]]);
  assert.deepEqual(held.stale, []);
  // p, w and x once each, the root's part and the part opened a little more; no sub-session counts apart.
  assert.equal(held.counted, 5);
  const entries = held.groups.flatMap(group => group.entries);
  const commitP = entries.filter(entry => entry.sha === sha('p'));
  assert.deepEqual(commitP.map(entry => [entry.links, entry.partial]), [
    [[{ key: 'claude:root', segment: 2 }], {}],
    [[{ key: 'claude:root', segment: 3 }], undefined],
  ], 'a commit is listed apart for the segment open in part');
  assert.deepEqual(entries.find(entry => entry.key === 'claude:root' && entry.kind === 'part')!.partial, { turns: 2, from: ago(4 * 60), unstored: true });
  assert.deepEqual(entries.find(entry => entry.key === 'claude:more')!.partial, { turns: 1, from: ago(5.5 * 60), unstored: true });
  assert.deepEqual(held.stuck[0].entries[0].partial, {}, 'what is stored of a part the rule opens all of');
});

// An earlier server stored what a branch push opened and named it; this one never gives it as what opened a part, and
// the list never names a branch as what opens one.
test('a part is never said to be opened by a push of its branch', () => {
  const held = buildAnchoredIndex([
    summary('stored', { started_at: ago(DAY), uncommitted: ownPart(5 * 60, { open: 'partial', open_by: { kind: 'branch-push', branch: 'feature' }, held_turns: 1,
      held_from: ago(5.5 * 60), places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' }] }) }),
  ], [], { now: NOW }).held;
  assert.deepEqual(shape(held.groups), [['claude:stored', ['waiting stored']]]);
  assert.deepEqual(held.groups[0].entries[0].partial, { turns: 1, from: ago(5.5 * 60) });
  assert.equal(held.counted, 1);
});

// No push of a branch opens a part after the last commit, so having no branch changes nothing: a part on no branch, or
// in a worktree on a detached HEAD, waits for its work to be committed and that commit pushed, as any part does, and a
// sub-session spawned in it opens with it.
test('a root part on no branch waits to be committed and pushed, with the sub-session spawned in it', () => {
  const detached = [{ worktree: 'agent-wt', rule: 'head-log' as const }];
  const held = buildAnchoredIndex([
    summary('unplaced', { started_at: ago(4 * 60), uncommitted: ownPart(3 * 60, { unplaced: true, places: [] }) }),
    spawnedIn('unplaced', 3.5 * 60, { uncommitted: true, rule: 'tool-call', open: false }, ownPart(3.2 * 60, { unplaced: true, places: [] }), 'unplaced-sub'),
    summary('detached', { started_at: ago(5 * 60), uncommitted: ownPart(4 * 60, { places: detached }) }),
    spawnedIn('detached', 4.5 * 60, { uncommitted: true, rule: 'tool-call', open: false }, ownPart(4.2 * 60, { places: detached }), 'detached-sub'),
  ], [], { now: NOW }).held;
  assert.deepEqual(shape(held.groups), [
    ['claude:unplaced', ['waiting unplaced < unplaced-sub']],
    ['claude:detached', ['waiting detached < detached-sub']],
  ]);
  assert.equal(held.counted, 2, 'each root part once; the sub-sessions do not count apart');
  assert.deepEqual([held.stale, held.stuck], [[], []]);
});

// The view classes the list at its clock's time and sets the clock again each time it moves; nothing new is read.
test('a part counts once its last record is an hour old, with no new data, and the list is classed again at most once a minute', t => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'], now: NOW });
  const MINUTE = 60_000;
  const listed = [
    summary('working', { started_at: ago(60), uncommitted: ownPart(30) }),
    summary('just-after', { started_at: ago(60), uncommitted: ownPart(29.5) }),
  ];
  let clock = Date.now();
  let held = buildAnchoredIndex(listed, [], { now: clock }).held;
  const ticks: number[] = [];
  let stop = () => {};
  const watch = () => {
    stop = anchoredHeldClock(held.changesAt, clock, now => {
      ticks.push(now - NOW);
      clock = now;
      held = buildAnchoredIndex(listed, [], { now: clock }).held;
      watch();
    });
  };
  watch();
  const classes = () => held.groups.flatMap(group => group.entries.map(entry => `${entry.class} ${entry.key.slice(7)}`)).sort();
  assert.equal(held.counted, 0);
  assert.deepEqual(classes(), ['in-progress just-after', 'in-progress working']);
  assert.equal(held.changesAt, NOW + 30 * MINUTE);

  t.mock.timers.tick(30 * MINUTE - 1);
  assert.deepEqual(ticks, []);
  assert.equal(held.counted, 0);
  t.mock.timers.tick(1);
  assert.deepEqual(ticks, [30 * MINUTE]);
  assert.equal(held.counted, 1, 'the badge counts the part that is no longer being worked on');
  assert.deepEqual(classes(), ['in-progress just-after', 'waiting working']);

  // The other part's last record was an hour old half a minute later; the list is classed again a minute after it last was.
  t.mock.timers.tick(MINUTE - 1);
  assert.deepEqual(ticks, [30 * MINUTE]);
  assert.equal(held.counted, 1);
  t.mock.timers.tick(1);
  assert.deepEqual(ticks, [30 * MINUTE, 31 * MINUTE]);
  assert.equal(held.counted, 2);
  assert.deepEqual(classes(), ['waiting just-after', 'waiting working']);

  // Nothing is in progress any more: the next change is the first part set aside, 14 days after its last record. A
  // view that goes away stops its clock.
  assert.equal(held.changesAt, NOW - 30 * MINUTE + HELD_STALE_MS);
  stop();
  t.mock.timers.tick(HELD_STALE_MS);
  assert.deepEqual(ticks, [30 * MINUTE, 31 * MINUTE]);

  // A list read again after its clock stood still for a while is classed again at once when what changed has come.
  const late: number[] = [];
  anchoredHeldClock(Date.now() - 1, Date.now() - 2 * MINUTE, now => late.push(now));
  t.mock.timers.tick(1);
  assert.deepEqual(late, [Date.now()]);
  // Without anything that changes with time no timer is set.
  assert.equal(typeof anchoredHeldClock(undefined, Date.now(), () => assert.fail('no tick')), 'function');
  t.mock.timers.tick(30 * 24 * 60 * MINUTE);
});

test('without the server\'s marks every item waits as before, folded by root session', () => {
  const unmarked = marked.map(({ spawned_in, uncommitted, commits, ...rest }) => ({
    ...rest, commits: commits.map(({ open, open_part, opens_unstored, ...commit }) => commit),
    ...(uncommitted ? { uncommitted: { commands: uncommitted.commands, started_at: uncommitted.started_at, ended_at: uncommitted.ended_at, places: uncommitted.places, unplaced: false } } : {}),
    ...(spawned_in ? { spawned_in: { ...(spawned_in.segment_no ? { segment_no: spawned_in.segment_no } : { uncommitted: true }), rule: spawned_in.rule } } : {}),
  } as Summary));
  const held = buildAnchoredIndex(unmarked, [], { now: NOW }).held;
  const own = unmarked.filter(one => !one.shared && !one.archived_at);
  const before = new Set(own.flatMap(one => one.commits).filter(commit => commit.on_remote === false && !commit.copies?.length).map(commit => commit.sha)).size
    + own.filter(one => one.uncommitted).length;
  assert.equal(held.marked, false);
  assert.equal(held.counted, before);
  assert.equal(held.counted, 20, 'b, c, e and g, and sixteen parts');
  assert.deepEqual(held.groups.map(group => group.root), ['claude:live', 'claude:main', 'claude:second', 'claude:old']);
  assert.ok(held.groups.flatMap(group => group.entries).every(entry => entry.class === 'waiting' && entry.subs.length === 0 && !entry.partial));
  assert.deepEqual([held.stale, held.stuck], [[], []]);
  assert.equal(held.changesAt, undefined, 'nothing of it changes with time');
});

test('hundreds of sub-sessions opened with their parent leave only the parent\'s commit that is not pushed', () => {
  const subs = Array.from({ length: 300 }, (_, at) => spawnedIn('big', 3 * DAY - at, { segment_no: (at % 3) + 1, rule: 'start-time', open: true },
    ownPart(2 * DAY, { open: 'whole', open_by: { kind: 'spawned', parent: 'big' } }), `sub-${at}`));
  const big = summary('big', { started_at: ago(4 * DAY), segments: 4, commits: [
    ownCommit('a', 1, 3 * DAY, { on_remote: true, open: true }), ownCommit('b', 2, 3 * DAY, { on_remote: true, open: true }),
    ownCommit('c', 3, 3 * DAY, { on_remote: false, copies: [sha('d')], open: true }), ownCommit('e', 4, DAY) ] });
  const held = buildAnchoredIndex([big, ...subs], [], { now: NOW }).held;
  assert.equal(held.counted, 1);
  assert.deepEqual(shape(held.groups), [['claude:big', ['waiting e big#4']]]);
  // As a server from before the marks lists them: all of them.
  const before = buildAnchoredIndex([big, ...subs].map(one => ({ ...one, commits: one.commits.map(({ open, ...commit }) => commit),
    ...(one.uncommitted ? { uncommitted: { ...one.uncommitted, open: undefined, open_by: undefined } } : {}) })), [], { now: NOW }).held;
  assert.equal(before.counted, 301);
});

test('uncommitted parts are listed by worktree and by the use of a branch name they fall in', () => {
  const index = buildAnchoredIndex([
    summary('now', { machine: 'laptop', uncommitted: { commands: 1, started_at: at(40), ended_at: at(45), unplaced: false,
      places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' }, { worktree: 'app-fix', rule: 'head-log' }] } }),
    summary('before', { machine: 'laptop', uncommitted: { commands: 1, started_at: at(12), ended_at: at(15), unplaced: false,
      places: [{ worktree: 'app', branch: 'feature', rule: 'head-log' }] } }),
    summary('elsewhere', { machine: 'desktop', uncommitted: { commands: 0, unplaced: false,
      places: [{ worktree: 'app', branch: 'local-only', removed: true, rule: 'folder-no-longer-a-worktree' }] } }),
    summary('lost', { uncommitted: { commands: 3, unplaced: true, places: [] } }),
  ], [lifetime('a', 'feature', 10, 20), lifetime('b', 'feature', 30), lifetime('c', 'remote-only', 5)]);

  assert.deepEqual(index.worktrees.map(row => [row.name, row.machine, row.removed, row.sessions, row.branches]), [
    ['app', 'desktop', true, ['claude:elsewhere'], ['local-only']],
    ['app', 'laptop', false, ['claude:now', 'claude:before'], ['feature']],
    ['app-fix', 'laptop', false, ['claude:now'], []],
  ], 'the same folder name on another machine is another worktree');
  assert.deepEqual(index.unplaced, ['claude:lost']);

  assert.deepEqual(index.branches.map(row => row.name), ['feature', 'local-only', 'remote-only']);
  const feature = index.branches[0];
  assert.equal(feature.current.lifetime?.ledger_id, 'b'.repeat(32));
  assert.deepEqual(feature.current.sessions, ['claude:now']);
  assert.deepEqual(feature.earlier.map(use => [use.lifetime?.ledger_id, use.sessions]), [['a'.repeat(32), ['claude:before']]]);
  const local = index.branches[1];
  assert.equal(local.current.lifetime, undefined, 'a name the remote never held has no lifetime');
  assert.deepEqual(local.current.sessions, ['claude:elsewhere'], 'a part without a time stays with the name as it is now');
  assert.deepEqual(index.branches[2].current.sessions, []);
});

const body: AnchoredSessionBody = {
  rule_version: 1, sub: false, scope: 'working-folder', records: 6, commands: 3, copied_records: 0,
  segments: [
    { first: 'm1', last: 'm2', first_ordinal: 0, last_ordinal: 1, commands: 1, events: 6, closes_turn: false, commits: [{ sha: sha('a'), rule: 'printed-number' }] },
    { first: 'm3', last: 'm4', first_ordinal: 2, last_ordinal: 3, commands: 1, first_event: 6, closes_turn: true, commits: [{ sha: sha('b'), rule: 'printed-number' }] },
  ],
  uncommitted: { first: 'm5', last: 'm6', first_ordinal: 4, last_ordinal: 5, commands: 1, first_event: 6, events: 4, unplaced: false,
    places: [{ worktree: 'app', branch: 'main', rule: 'recorded-by-tool' }] },
  content: { doc: `sha256:${'2'.repeat(64)}`, events: 10 },
};

test('parts default the range fields the wire leaves out when they are zero', () => {
  const parts = anchoredParts(body);
  assert.deepEqual(parts.map(part => [part.kind, part.no, part.firstEvent, part.events]), [['segment', 1, 0, 6], ['segment', 2, 6, 0], ['uncommitted', 0, 6, 4]]);
  assert.equal(anchoredPartIndex(parts, 2), 1);
  assert.equal(anchoredPartIndex(parts, undefined, true), 2);
  assert.equal(anchoredPartIndex(parts, 9), 0, 'a segment the session does not have opens the beginning');
  assert.equal(anchoredPartIndex(parts), 0);
  assert.deepEqual(anchoredParts({ ...body, segments: [], uncommitted: undefined }), []);
});

test('the conversation gets a divider where each part begins, also for a part with no event', () => {
  const parts = anchoredParts(body);
  const events = (from: number, count: number) => Array.from({ length: count }, (_, offset) => from + offset);
  const shape = (loaded: number[], first: number) => anchoredStream(loaded.length ? [{ offset: loaded[0], events: loaded }] : [], parts, first)
    .map(item => (item.kind === 'events' ? item.events.join(',') : `|${item.part.kind}${item.part.no}`));

  assert.deepEqual(shape([], 0), ['|segment1'], 'before anything is read only the first part is announced');
  assert.deepEqual(shape(events(0, 4), 0), ['|segment1', '0,1,2,3']);
  assert.deepEqual(shape(events(0, 6), 0), ['|segment1', '0,1,2,3,4,5', '|segment2', '|uncommitted0'], 'reading reached the next parts');
  assert.deepEqual(shape(events(0, 10), 0), ['|segment1', '0,1,2,3,4,5', '|segment2', '|uncommitted0', '6,7,8,9']);
  assert.deepEqual(shape(events(6, 2), 1), ['|segment2', '|uncommitted0', '6,7'], 'opened at the second segment');
  assert.deepEqual(shape(events(6, 4), 2), ['|uncommitted0', '6,7,8,9'], 'opened at the part after the last commit');
});

// Another member reads the first segment and the beginning of the uncommitted part; the second segment is not open.
const shared: AnchoredSessionBody = {
  ...body,
  segments: [
    body.segments[0],
    { first: '', last: '', first_ordinal: 0, last_ordinal: 0, commands: 0, closes_turn: false, commits: [], hidden: true },
    { first: 'm7', last: 'm8', first_ordinal: 6, last_ordinal: 7, commands: 1, first_event: 6, events: 2, closes_turn: false, commits: [{ sha: sha('c'), rule: 'printed-number' }] },
  ],
  uncommitted: { first_ordinal: 8, last_ordinal: 8, commands: 0, first_event: 12, events: 1, unplaced: false, partial: true, first: '', last: '',
    places: [{ worktree: '', branch: 'main', rule: 'recorded-by-tool' }] },
  content: { events: 16 },
};

test('a part that is not open keeps its place and holds no events', () => {
  const parts = anchoredParts(shared);
  assert.deepEqual(parts.map(part => [part.kind, part.no, part.hidden, part.partial]),
    [['segment', 1, false, false], ['segment', 2, true, false], ['segment', 3, false, false], ['uncommitted', 0, false, true]]);
  assert.equal(anchoredStart(parts, 0), 0);
  assert.equal(anchoredStart(parts, 1), 6, 'a link to a part that is not open starts at the next open one');
  assert.equal(anchoredStart(parts.slice(1, 2), 0), undefined);
  assert.deepEqual(anchoredOpenStarts(parts), [0, 6, 12]);
});

test('reading goes on past a part that is not open', () => {
  const parts = anchoredParts(shared);
  const run = (offset: number, count: number) => ({ offset, events: Array.from({ length: count }, (_, position) => offset + position) });
  const shape = (runs: { offset: number; events: number[] }[], first: number) => anchoredStream(runs, parts, first)
    .map(item => (item.kind === 'events' ? item.events.join(',') : `|${item.part.kind}${item.part.no}`));
  assert.deepEqual(shape([run(0, 6)], 0), ['|segment1', '0,1,2,3,4,5', '|segment2', '|segment3'], 'the closed part is announced once what is before it is read');
  assert.deepEqual(shape([run(0, 6), run(6, 2)], 0), ['|segment1', '0,1,2,3,4,5', '|segment2', '|segment3', '6,7']);
  assert.deepEqual(shape([run(0, 6), run(6, 2), run(12, 1)], 0), ['|segment1', '0,1,2,3,4,5', '|segment2', '|segment3', '6,7', '|uncommitted0', '12']);
  assert.deepEqual(shape([], 1), ['|segment2', '|segment3'], 'opened at the closed part');
});

// A teammate shows what is said from event 8 on. The first segment is pushed; of the second only the end is shown; the
// part after the last commit is shown, without what repeats the earlier conversation at 24.
const since = '2031-01-02T03:20:00Z';
const teammate: AnchoredSessionBody = {
  ...body,
  segments: [
    body.segments[0],
    { first: 'm3', last: 'm4', first_ordinal: 2, last_ordinal: 3, commands: 0, first_event: 8, events: 4, closes_turn: true, commits: [{ sha: sha('b'), rule: 'printed-number' }], members_only: true, before_hidden: true },
  ],
  uncommitted: { first: 'm5', last: 'm6', first_ordinal: 4, last_ordinal: 9, commands: 1, first_event: 12, events: 18, unplaced: false, places: [], members_only: true },
  content: { events: 30 },
  shown: { since, first_event: 8, last_turn_event: 26, open: [[8, 24], [26, 30]] },
};
// The beginning of the part after the last commit is pushed; what is said from event 20 on is shown.
const twice: AnchoredSessionBody = {
  ...body, segments: [body.segments[0]],
  uncommitted: { first: 'm3', last: 'm4', first_ordinal: 2, last_ordinal: 3, commands: 1, first_event: 6, events: 5, unplaced: false, places: [], partial: true, members_only: true },
  content: { events: 30 },
  shown: { since, first_event: 20, open: [[20, 30]] },
};
const layout = (session: AnchoredSessionBody, runs: { offset: number; events: number[] }[], first = 0, shownFrom?: number) => anchoredStream(runs, anchoredParts(session), first, shownFrom)
  .map(item => (item.kind === 'events' ? `${item.events[0]}-${item.events.at(-1)! + 1}` : item.kind === 'gap' ? `gap${item.at}` : item.kind === 'shown' ? 'shown' : `|${item.part.no || 'rest'}`));
const run = (from: number, to: number) => ({ offset: from, events: Array.from({ length: to - from }, (_, position) => from + position) });

test('what a teammate shows before it is pushed is read where it can be', () => {
  const parts = anchoredParts(teammate);
  assert.deepEqual(parts.map(part => [part.membersOnly, part.beforeHidden, part.spans]), [[false, false, [[0, 6]]], [true, true, [[8, 12]]], [true, false, [[12, 24], [26, 30]]]]);
  assert.deepEqual(anchoredOpenStarts(parts), [0, 8, 12, 26]);
  assert.equal(anchoredStart(parts, 2), 12);
  // A page ends where something is left out, and names no next one.
  assert.equal(anchoredNextStart({ ...run(0, 6), next: -1 }, [0, 8, 12, 26]), 8);
  assert.equal(anchoredNextStart({ ...run(12, 24), next: -1 }, [0, 8, 12, 26]), 26);
  assert.equal(anchoredNextStart({ ...run(26, 30), next: -1 }, [0, 8, 12, 26]), undefined);
  assert.equal(anchoredNextStart({ ...run(12, 20), next: 20 }, [0, 8, 12, 26]), 20);
  // Pushed in part, and shown from later on: both are read, and nothing between.
  assert.deepEqual(anchoredParts(twice)[1], { ...anchoredParts(twice)[1], partial: true, membersOnly: true, firstEvent: 6, events: 24, spans: [[6, 11], [20, 30]] });
  // Without a piece a part that is open in part ends where it is open.
  assert.deepEqual(anchoredParts({ ...twice, shown: undefined, uncommitted: { ...twice.uncommitted!, members_only: undefined } })[1].spans, [[6, 11]]);
  // What stands before the first event that is shown is read by everybody, unless the part's beginning is not shown.
  assert.deepEqual(anchoredParts({ ...twice, uncommitted: { ...twice.uncommitted!, partial: undefined, events: 24 } })[1].spans, [[6, 30]]);
});

test('what is left out of a teammate\'s conversation is one line where it stands', () => {
  assert.deepEqual(layout(teammate, [run(0, 6), run(8, 12), run(12, 24), run(26, 30)]), ['|1', '0-6', '|2', '8-12', '|rest', '12-24', 'gap24', '26-30']);
  assert.deepEqual(layout(teammate, [run(0, 6), run(8, 12), run(12, 20)]), ['|1', '0-6', '|2', '8-12', '|rest', '12-20'], 'nothing is said to be left out before reading reached it');
  assert.deepEqual(layout(teammate, [run(0, 6), run(8, 12), run(12, 24)]).slice(-1), ['gap24']);
  assert.deepEqual(layout(teammate, [run(26, 30)], 2), ['|rest', 'gap12', '26-30'], 'a page that begins later says so once, however much it is');
  assert.deepEqual(layout(twice, [run(0, 6), run(6, 11), run(20, 30)]), ['|1', '0-6', '|rest', '6-11', 'gap11', '20-30']);
});

test('the author sees from where on teammates read', () => {
  const mine: AnchoredSessionBody = { ...body, shown: { since, first_event: 3 } };
  assert.deepEqual(layout(mine, [run(0, 10)], 0, 3), ['|1', '0-3', 'shown', '3-6', '|2', '|rest', '6-10'], 'inside a segment');
  assert.deepEqual(layout(mine, [run(0, 10)], 0, 6), ['|1', '0-6', '|2', '|rest', 'shown', '6-10'], 'where a part begins');
  assert.deepEqual(layout(mine, [run(0, 3)], 0, 3), ['|1', '0-3'], 'not before it is read');
  assert.deepEqual(layout(mine, [run(6, 10)], 2, 3), ['|rest', '6-10'], 'a conversation opened after it says it in its marks');
});

test('another member\'s places name no worktree and make no worktree row', () => {
  const index = buildAnchoredIndex([{
    provider: 'claude', session_id: 'theirs', sub: false, revision: 1, body_hash: '', records: 2, commands: 1, segments: 0, content: true, commits: [],
    uncommitted: { commands: 1, places: [{ worktree: '', branch: 'main', rule: 'recorded-by-tool' }], unplaced: false }, updated_at: at(1),
    uploader: 'u_other', shared: true,
  }], []);
  assert.deepEqual(index.worktrees, []);
  assert.deepEqual(index.branches.find(branch => branch.name === 'main')?.current.sessions, [anchoredKey('claude', 'theirs')]);
});

test('agent calls are grouped by the other party they name', () => {
  const partners = anchoredPartners('lead', [
    { tool: 'send_input', from: 'lead', to: ['worker-b'], at: at(30) },
    { tool: 'spawn_agent', from: 'lead', to: ['worker-a', 'worker-b'], status: 'completed', at: at(10) },
    { tool: 'send_input', from: 'worker-a', to: ['lead'], at: at(20) },
    { tool: 'send_input', from: 'worker-a', to: ['worker-b'], at: at(25) },
    { tool: 'wait', from: 'lead', to: [] },
  ]);
  assert.deepEqual(partners.map(partner => [partner.id, partner.sent, partner.received, partner.calls.map(call => call.tool)]), [
    ['worker-a', 1, 1, ['spawn_agent', 'send_input']],
    ['worker-b', 2, 0, ['spawn_agent', 'send_input']],
  ], 'a call between two other agents belongs to neither list');
});

// main: a - b - m (merge commit of pull request 7: f1, f2); topic: b - t1 (no pull request); f3 was made locally and never pushed.
const remoteCommit = (letter: string, minute: number, ...parents: string[]): RemoteCommit =>
  ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(minute), committed_at: at(minute), subject: `commit ${letter}` });
const remote: AnchoredRemote = {
  read: true, defaultBranch: 'main',
  branches: [{ name: 'main', sha: sha('e') }, { name: 'topic', sha: sha('9') }, { name: 'feature', sha: sha('2') }],
  pulls: [
    { number: 7, title: 'Add the feature', state: 'merged', head_ref: 'feature', head_sha: sha('2'), base_ref: 'main', merge_sha: sha('e'), commits: [sha('1'), sha('2')], updated_at: at(30) },
    { number: 9, title: 'From a fork', state: 'open', head_ref: 'feature', head_sha: sha('8'), base_ref: 'main', fork: true, commits: [sha('8')], updated_at: at(40) },
  ],
  commits: [remoteCommit('a', 1), remoteCommit('b', 2, 'a'), remoteCommit('1', 3, 'b'), remoteCommit('2', 4, '1'), remoteCommit('e', 5, 'b', '2'), remoteCommit('9', 6, 'b')],
};

test('two commits are compared by what one descends from and the other does not', () => {
  const index = buildAnchoredIndex([summary('one', { segments: 2, commits: [
    { sha: sha('1'), segment_no: 1, rule: 'printed-number', on_remote: true },
    { sha: sha('f'), segment_no: 2, rule: 'printed-number', on_remote: false },
  ] })], [], { remote });
  assert.deepEqual(anchoredCompare(index, sha('a'), sha('e')), { shas: [sha('e'), sha('2'), sha('1'), sha('b')], complete: true, comparable: true }, 'newest first, through a merge');
  assert.deepEqual(anchoredCompare(index, sha('b'), sha('9')), { shas: [sha('9')], complete: true, comparable: true });
  assert.deepEqual(anchoredCompare(index, sha('9'), sha('e')).shas, [sha('e'), sha('2'), sha('1')], 'two branches: what the one has and the other does not');
  assert.deepEqual(anchoredCompare(index, sha('e'), sha('a')), { shas: [], complete: true, comparable: true }, 'nothing lies before the base');
  assert.deepEqual(anchoredCompare(index, sha('a'), sha('f')), { shas: [], complete: false, comparable: false }, 'a commit that is not on the remote has no parents to follow');
  assert.deepEqual(anchoredCompare(index, sha('7'), sha('e')).comparable, false, 'nor has a commit that was not read');
  // The commits read so far end before the range does.
  const window = buildAnchoredIndex([], [], { remote: { ...remote, commits: remote.commits.filter(commit => commit.sha !== sha('1')) } });
  assert.deepEqual(anchoredCompare(window, sha('a'), sha('e')), { shas: [sha('e'), sha('2'), sha('b')], complete: false, comparable: true });
});

test('the commit list holds what the remote lists and what only a report names', () => {
  const index = buildAnchoredIndex([
    summary('one', { segments: 3, commits: [
      { sha: sha('1'), segment_no: 1, rule: 'printed-number', on_remote: true },
      // Rebased before it was pushed: the remote holds a copy under another number.
      { sha: sha('c'), segment_no: 2, rule: 'printed-number', copies: [sha('2')] },
      // Never pushed.
      { sha: sha('3'), segment_no: 3, rule: 'printed-number', subject: 'local work', created_at: at(50) },
    ] }),
  ], [], { remote });
  assert.deepEqual(index.commits.map(commit => commit.sha[0]), ['3', '9', 'e', '2', '1', 'b', 'a']);
  const row = (letter: string) => index.commitBySha.get(sha(letter))!;
  assert.equal(index.commitBySha.has(sha('c')), false, 'a commit shown at its copy is not listed a second time');
  assert.deepEqual(row('2').links, [{ provider: 'claude', session_id: 'one', segment_no: 2, rule: 'printed-number', copyOf: sha('c') }]);
  assert.deepEqual([row('3').remote, row('3').parents, row('3').subject], [false, [], 'local work']);
  assert.deepEqual([row('1').remote, row('1').links.length, row('b').links.length], [true, 1, 0], 'a remote commit no segment ends at has no link');
  assert.deepEqual([row('e').heads, row('e').merged, row('2').heads, row('2').pulls, row('9').heads], [['main'], 7, ['feature'], [7], ['topic']]);
  assert.deepEqual(index.pulls.map(pull => pull.number), [9, 7], 'open pull requests first');
  assert.equal(index.defaultBranch, 'main');
  assert.equal(index.remoteRead, true);
  assert.equal(buildAnchoredIndex([], [], { remote: { ...remote, read: false } }).remoteRead, false, 'before the first read nothing is known to be missing');
  assert.equal(buildAnchoredIndex([]).remoteRead, false);
});

test('a branch shows its pull request\'s commits, or the commits its base does not have', () => {
  const index = buildAnchoredIndex([], [], { remote });
  const feature = anchoredBranchCommits(index, 'feature');
  assert.deepEqual([feature.shas, feature.complete, feature.pull?.number], [[sha('2'), sha('1')], true, 7], 'a pull request from a fork is not the branch\'s own');
  assert.deepEqual(anchoredBranchCommits(index, 'topic'), { shas: [sha('9')], complete: true });
  assert.deepEqual(anchoredBranchCommits(index, 'main'), { shas: [], complete: true }, 'the base branch has nothing of its own');
  assert.deepEqual(anchoredBranchCommits(index, 'never-pushed'), { shas: [], complete: true });
  assert.deepEqual(index.branches.map(branch => [branch.name, branch.head?.[0], branch.pulls.map(pull => pull.number)]), [['feature', '2', [7]], ['main', 'e', []], ['topic', '9', []]]);
  const truncated = buildAnchoredIndex([], [], { remote: { ...remote, pulls: [{ ...remote.pulls[0], truncated: true }] } });
  assert.equal(anchoredBranchCommits(truncated, 'feature').complete, false);
});

test('a machine\'s own list says which worktrees exist, also one no session worked in', () => {
  const index = buildAnchoredIndex([
    summary('worked', { machine: 'laptop', uncommitted: { commands: 1, unplaced: false, places: [
      { worktree: 'app', branch: 'main', rule: 'recorded-by-tool' },
      // The session saw the folder gone, but the machine lists it again: the list is newer.
      { worktree: 'app-back', removed: true, rule: 'folder-no-longer-a-worktree' },
      { worktree: 'unlisted', removed: true, rule: 'folder-no-longer-a-worktree' },
    ] } }),
  ], [], { worktrees: [
    { machine: 'laptop', name: 'app', branch: 'feature', removed: false, first_seen_at: at(1), last_seen_at: at(9) },
    { machine: 'laptop', name: 'app-back', removed: false, first_seen_at: at(1), last_seen_at: at(9) },
    { machine: 'laptop', name: 'app-gone', branch: 'old', removed: true, first_seen_at: at(1), last_seen_at: at(2) },
    { name: 'no-label', removed: false, first_seen_at: at(1), last_seen_at: at(9) },
  ] });
  assert.deepEqual(index.worktrees.map(row => [row.name, row.machine, row.removed, row.current ?? '', row.sessions.length]), [
    ['app', 'laptop', false, 'feature', 1], ['app-back', 'laptop', false, '', 1], ['app-gone', 'laptop', true, 'old', 0], ['no-label', '', false, '', 0], ['unlisted', 'laptop', true, '', 1],
  ]);
});

test('notes are found by exactly the target they were written about', () => {
  const note = (id: string, target: AnchoredNote['target']): AnchoredNote =>
    ({ repo_id: 'repo', id, target, author: 'member', body: id, created_at: at(1), updated_at: at(1) });
  const notes = [
    note('commit', { kind: 'commit', commit: sha('a') }), note('other-commit', { kind: 'commit', commit: sha('b') }),
    note('branch-now', { kind: 'branch', branch: 'feature' }), note('branch-earlier', { kind: 'branch', branch: 'feature', ledger_id: 'a'.repeat(32) }),
    note('worktree', { kind: 'worktree', worktree: 'app', machine: 'laptop' }), note('worktree-elsewhere', { kind: 'worktree', worktree: 'app' }),
  ];
  const found = (target: AnchoredNote['target']) => anchoredNotesFor(notes, target).map(entry => entry.id);
  assert.deepEqual(found({ kind: 'commit', commit: sha('a') }), ['commit']);
  assert.deepEqual(found({ kind: 'branch', branch: 'feature' }), ['branch-now']);
  assert.deepEqual(found({ kind: 'branch', branch: 'feature', ledger_id: 'a'.repeat(32) }), ['branch-earlier'], 'a note about an earlier use stays with that use');
  assert.deepEqual(found({ kind: 'worktree', worktree: 'app', machine: 'laptop' }), ['worktree']);
  assert.deepEqual(found({ kind: 'worktree', worktree: 'app' }), ['worktree-elsewhere']);
  assert.deepEqual(found({ kind: 'commit', commit: sha('f') }), []);
});

test('a pull request merged by squash is drawn merged into the commit it became; a merge commit needs nothing more', () => {
  const commit = (letter: string, minute: number, ...parents: string[]): RemoteCommit =>
    ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(minute), committed_at: at(minute), subject: letter });
  const pull = (number: number, head: string, merged: string, extra: Record<string, unknown> = {}) =>
    ({ number, title: `pull ${number}`, state: 'merged', head_ref: `b${number}`, head_sha: sha(head), base_ref: 'main', merge_sha: sha(merged), commits: [sha(head)], updated_at: at(50), ...extra });
  const remote = {
    default_branch: 'main', synced_at: at(58), branches: [{ name: 'main', sha: sha('m') }],
    commits: [commit('a', 1), commit('f', 2, 'a'), commit('s', 3, 'a'), commit('g', 4, 's'), commit('m', 5, 's', 'g'), commit('h', 6, 'a'), commit('o', 7, 'a')],
    pulls: [pull(1, 'f', 's'), pull(2, 'g', 'm'), pull(3, 'h', 'o', { fork: true }), pull(4, 'o', 'o'), pull(5, 'h', 'a', { state: 'closed' })],
  } as unknown as AnchoredRemote;
  const index = buildAnchoredIndex([], [], { remote });
  const row = (letter: string) => index.commits.find(entry => entry.sha === sha(letter))!;
  assert.deepEqual(row('s').mergedFrom, [sha('f')], 'the squash commit is merged from the branch it came from');
  assert.equal(row('s').joined, undefined, 'not by a dotted line');
  assert.deepEqual([row('s').merged, row('s').mergeKind, row('s').mergedCommits], [1, 'squash', 1]);
  assert.equal(row('m').mergedFrom, undefined, 'a merge commit already has the branch as a parent');
  assert.equal(row('m').mergeKind, undefined);
  assert.equal(row('o').mergedFrom, undefined, 'a fork lives in another repository, and a commit does not merge itself');
  assert.equal(row('a').mergedFrom, undefined, 'only a merged pull request is drawn merged');

  // A merge commit that only a session report names has no known parents yet: it is not joined.
  const report = summary('local-merge', { segments: 1, commits: [{ sha: sha('l'), segment_no: 1, rule: 'printed-number', subject: 'Merge feature', created_at: at(9), on_remote: true }] });
  const local = buildAnchoredIndex([report], [], { remote: { ...remote, pulls: [pull(6, 'f', 'l')] } as unknown as AnchoredRemote });
  const merge = local.commits.find(entry => entry.sha === sha('l'))!;
  assert.equal(merge.remote, false);
  assert.equal(merge.merged, 6);
  assert.equal(merge.mergedFrom, undefined, 'its parents are not known, so the branch could be one of them');
});

test('a commit a pull request was merged as is named with the sessions of the pull request\'s commits, each once', () => {
  const index = buildAnchoredIndex([
    summary('one', { segments: 2, commits: [
      { sha: sha('1'), segment_no: 1, rule: 'printed-number', on_remote: true },
      { sha: sha('2'), segment_no: 2, rule: 'printed-number', on_remote: true },
    ] }),
    summary('two', { segments: 1, commits: [{ sha: sha('2'), segment_no: 1, rule: 'same-folder-and-time', on_remote: true }] }),
    // The session that merged the pull request: the merge commit is its own.
    summary('merger', { segments: 1, commits: [{ sha: sha('e'), segment_no: 1, rule: 'printed-number', on_remote: true }] }),
    summary('archived', { archived_at: at(50), segments: 1, commits: [{ sha: sha('1'), segment_no: 1, rule: 'printed-number', on_remote: true }] }),
  ], [], { remote });
  const row = (letter: string) => index.commitBySha.get(sha(letter))!;
  assert.deepEqual(row('e').mergedSessions, ['claude:one', 'claude:two'], 'the newest commit\'s first; a session that made both commits is named once');
  assert.deepEqual(row('e').links.map(link => link.session_id), ['merger'], 'its own segment stays its own, so opening it shows what it did');
  assert.deepEqual([row('1').mergedSessions, row('2').mergedSessions, row('b').mergedSessions], [undefined, undefined, undefined],
    'only the commit the pull request became stands for its commits');
  assert.equal(buildAnchoredIndex([], [], { remote }).commitBySha.get(sha('e'))!.mergedSessions, undefined, 'none when no commit of it has a session');

  // The session that made a commit of the pull request and then merged it is named by its segment at the merge, once.
  const worked = buildAnchoredIndex([
    summary('worker', { segments: 2, commits: [
      { sha: sha('1'), segment_no: 1, rule: 'printed-number', on_remote: true },
      { sha: sha('e'), segment_no: 2, rule: 'printed-number', on_remote: true },
    ] }),
  ], [], { remote }).commitBySha.get(sha('e'))!;
  assert.deepEqual([worked.links.map(link => `${link.session_id}#${link.segment_no}`), worked.mergedSessions], [['worker#2'], undefined],
    'a session the commit has a segment of is not counted again as coming through the pull request');
  const joined = buildAnchoredIndex([
    summary('worker', { segments: 2, commits: [
      { sha: sha('1'), segment_no: 1, rule: 'printed-number', on_remote: true },
      { sha: sha('e'), segment_no: 2, rule: 'printed-number', on_remote: true },
    ] }),
    summary('helper', { segments: 1, commits: [{ sha: sha('2'), segment_no: 1, rule: 'printed-number', on_remote: true }] }),
  ], [], { remote }).commitBySha.get(sha('e'))!;
  assert.deepEqual(joined.mergedSessions, ['claude:helper'], 'only the sessions the commit has no segment of');

  // Merged by squash, and by fast-forward as its own newest commit. A commit of a report the remote list has not reached
  // yet counts, and so does a copy: a rebased commit is shown at its copy.
  const squashed: AnchoredRemote = { ...remote, pulls: [
    { number: 11, title: 'squashed', state: 'merged', head_ref: 's', head_sha: sha('2'), base_ref: 'main', merge_sha: sha('9'), commits: [sha('3'), sha('2')], updated_at: at(30) },
    { number: 12, title: 'fast-forward', state: 'merged', head_ref: 'f', head_sha: sha('b'), base_ref: 'main', merge_sha: sha('b'), commits: [sha('a'), sha('b')], updated_at: at(30) },
  ] };
  const merged = buildAnchoredIndex([
    summary('local', { segments: 1, commits: [{ sha: sha('3'), segment_no: 1, rule: 'printed-number', subject: 'not read yet', created_at: at(3) }] }),
    summary('rebased', { segments: 1, commits: [{ sha: sha('c'), segment_no: 1, rule: 'printed-number', on_remote: false, copies: [sha('2')] }] }),
    summary('first', { segments: 1, commits: [{ sha: sha('a'), segment_no: 1, rule: 'printed-number', on_remote: true }] }),
    summary('last', { segments: 1, commits: [{ sha: sha('b'), segment_no: 1, rule: 'printed-number', on_remote: true }] }),
  ], [], { remote: squashed });
  assert.deepEqual([merged.commitBySha.get(sha('9'))!.merged, merged.commitBySha.get(sha('9'))!.mergedSessions], [11, ['claude:rebased', 'claude:local']]);
  assert.deepEqual(merged.commitBySha.get(sha('b'))!.mergedSessions, ['claude:first'], 'the commit itself is not among the commits it stands for');
  assert.deepEqual(merged.commitBySha.get(sha('b'))!.links.map(link => link.session_id), ['last']);
});

test('a session is named by the newest commit it made, else by where its uncommitted work was done', () => {
  assert.deepEqual(anchoredSessionTitle(summary('s', { commits: [
    { sha: sha('a'), segment_no: 1, rule: 'printed-number', subject: 'Add the parser', created_at: at(10) },
    { sha: sha('b'), segment_no: 2, rule: 'printed-number', subject: '  Fix the parser  ', created_at: at(20) },
    { sha: sha('c'), segment_no: 3, rule: 'printed-number', created_at: at(30) },
  ] })), { subject: 'Fix the parser' }, 'a commit without a subject names nothing');
  assert.deepEqual(anchoredSessionTitle(summary('s', { commits: [
    { sha: sha('a'), segment_no: 1, rule: 'printed-number', subject: 'First' },
    { sha: sha('b'), segment_no: 2, rule: 'printed-number', subject: 'Second' },
  ] })), { subject: 'Second' }, 'without times the later segment is the newer');
  assert.deepEqual(anchoredSessionTitle(summary('s', { commits: [], uncommitted: { commands: 1, unplaced: false,
    places: [{ worktree: '', rule: 'recorded-by-tool' }, { worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' }] } })), { place: 'feature' });
  assert.deepEqual(anchoredSessionTitle(summary('s', { commits: [], uncommitted: { commands: 1, unplaced: false, places: [{ worktree: 'scratch', rule: 'recorded-by-tool' }] } })), { place: 'scratch' });
  assert.equal(anchoredSessionTitle(summary('s', { commits: [], uncommitted: { commands: 0, unplaced: true, places: [] } })), undefined, 'nothing is guessed');
});

test('a session goes by the title it has in its tool, before anything else its report says', () => {
  const words = { within: (segment: number, subject: string) => `in ${segment}: ${subject}`, notCommitted: (place: string) => `not committed on ${place}` };
  const title = { text: 'Main work session', by: 'person' as const };
  const commits = [{ sha: sha('a'), segment_no: 1, rule: 'printed-number' as const, subject: 'Add the parser', created_at: at(10) }];
  const titled = summary('one', { title, commits });
  const index = buildAnchoredIndex([titled, summary('two', { title: { ...title, by: 'tool' }, commits: [] }),
    summary('helper', { title, sub: true, parent: 'one', commits: [], spawned_in: { segment_no: 1, rule: 'tool-call' } })], []);
  assert.deepEqual(anchoredSessionTitle(titled), { title: 'Main work session' });
  for (const id of ['one', 'two', 'helper']) assert.equal(anchoredSessionName(index, index.sessions.get(`claude:${id}`), words), 'Main work session', id);
  assert.deepEqual(anchoredSessionTitle({ ...titled, title: undefined }), { subject: 'Add the parser' }, 'as before, where the report has none or the reader may not read it');
});

test('a sub-session without a commit of its own is named by the segment of its parent it worked in, never by a parent that is not listed', () => {
  const words = { within: (segment: number, subject: string) => `in ${segment}: ${subject}`, notCommitted: (place: string) => `not committed on ${place}` };
  const uncommitted = { commands: 1, unplaced: false, places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' as const }] };
  const parent = summary('parent', { commits: [
    { sha: sha('a'), segment_no: 1, rule: 'printed-number', subject: 'Add the parser', created_at: at(10) },
    { sha: sha('b'), segment_no: 2, rule: 'printed-number', created_at: at(20) },
  ] });
  const child = (id: string, over: Partial<Summary>) => summary(id, { sub: true, parent: 'parent', commits: [], uncommitted, ...over });
  const inFirst = child('first', { spawned_in: { segment_no: 1, rule: 'tool-call' } });
  const name = (sessions: Summary[], entry: Summary) => anchoredSessionName(buildAnchoredIndex(sessions, []), entry, words);
  assert.equal(name([parent, inFirst], inFirst), 'in 1: Add the parser');
  const inSecond = child('second', { spawned_in: { segment_no: 2, rule: 'tool-call' } });
  assert.equal(name([parent, inSecond], inSecond), `in 2: ${sha('b').slice(0, 10)}`, 'a commit without a subject goes by its number');
  const after = child('after', { spawned_in: { uncommitted: true, rule: 'start-time' } });
  assert.equal(name([parent, after], after), 'not committed on feature', 'spawned after the last commit');
  assert.equal(name([inFirst], inFirst), 'not committed on feature', 'the reader has no summary of the parent');
  const committed = child('own', { spawned_in: { segment_no: 1, rule: 'tool-call' }, commits: [{ sha: sha('c'), segment_no: 1, rule: 'printed-number', subject: 'Fix tabs' }] });
  assert.equal(name([parent, committed], committed), 'Fix tabs', 'a commit of its own comes first');
});

test('a search snippet is read as text, with each place the query was found set apart', () => {
  const parts = anchoredSnippet('Use **Retry** with `backoff`:\n```go\nretry()\n```\n## Next', 'retry');
  assert.equal(parts.map(part => part.text).join(''), 'Use Retry with backoff: retry() Next', 'the Markdown marks are left out');
  assert.deepEqual(parts.filter(part => part.found).map(part => part.text), ['Retry', 'retry'], 'every place is found, whatever its case');
  assert.equal(anchoredSnippet('Is 2**3 more than 3**2 in __init__? 2**3 is **less**', 'none').map(part => part.text).join(''), 'Is 2**3 more than 3**2 in __init__? 2**3 is less', 'as the conversation draws them');
  assert.deepEqual(anchoredSnippet('a b', 'x'), [{ text: 'a b', found: false }]);
  assert.deepEqual(anchoredSnippet('ab', 'a'), [{ text: 'ab', found: false }], 'a query too short to search marks nothing');
});

test('separate words are marked where a word begins with one, and inside words only when none does', () => {
  const marked = (snippet: string, words: string[]) => anchoredSnippet(snippet, 'not looked for', words).filter(part => part.found).map(part => part.text);
  const text = 'The decision was **David\'s**: he decided it, undecided no more.';
  assert.deepEqual(marked(text, ['david', 'deci']), ['deci', 'David', 'deci']);
  assert.equal(anchoredSnippet(text, 'x', ['david', 'deci']).map(part => part.text).join(''), 'The decision was David\'s: he decided it, undecided no more.');
  assert.deepEqual(marked('See tasks_authoritative.', ['authoritative']), ['authoritative']);
  assert.deepEqual(marked('Parsers parse.', ['pars', 'parse']), ['Parse', 'parse'], 'the longer of two that begin together');
  assert.deepEqual(marked('A plain text.', ['a', 'none']), [], 'one letter marks nothing');
});

test('a rebase merge is told from a squash by what the commit kept of the branch\'s newest commit', () => {
  const commit = (letter: string, minute: number, subject: string, authored: number, parents: string[], copies?: string[]): RemoteCommit =>
    ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(authored), committed_at: at(minute), subject,
      ...(copies ? { copies: copies.map(sha) } : {}) });
  const pull = (number: number, head: string, merged: string, commits: string[]) =>
    ({ number, title: `pull ${number}`, state: 'merged', head_ref: `b${number}`, head_sha: sha(head), base_ref: 'main', merge_sha: sha(merged), commits: commits.map(sha), updated_at: at(50) });
  // Pull request 1 (b1, b2) was merged by rebase as c1, c2; pull request 2 (d) by squash as s.
  const commits = [commit('a', 1, 'start', 1, []), commit('1', 2, 'one', 2, ['a']), commit('2', 3, 'two', 3, ['1']), commit('c', 4, 'one', 2, ['a']),
    commit('e', 5, 'two', 3, ['c']), commit('d', 6, 'fix', 6, ['a']), commit('f', 7, 'fix (#2)', 7, ['e'])];
  const remote = { default_branch: 'main', synced_at: at(58), branches: [{ name: 'main', sha: sha('f') }], commits,
    pulls: [pull(1, '2', 'e', ['1', '2']), pull(2, 'd', 'f', ['d'])] } as unknown as AnchoredRemote;
  const row = (index: AnchoredIndex, letter: string) => index.commitBySha.get(sha(letter))!;
  // A server from before the copies: the two commits are compared.
  const compared = buildAnchoredIndex([], [], { remote });
  assert.deepEqual([row(compared, 'e').mergeKind, row(compared, 'e').mergedCommits, row(compared, 'e').mergedFrom], ['rebase', 2, [sha('2')]]);
  assert.deepEqual([row(compared, 'f').mergeKind, row(compared, 'f').mergedFrom], ['squash', [sha('d')]]);
  // Each commit of the rebased pull request is named with its copy, in the pull request's order, also without the server's copies.
  const pairs = (index: AnchoredIndex) => ['1', '2', 'c', 'e'].map(letter => {
    const { rebasedAs, earlier, partOf, pickedAs, pickedFrom, joined } = row(index, letter);
    return [rebasedAs, earlier, partOf, pickedAs ?? pickedFrom ?? joined];
  });
  const paired = [[sha('c'), undefined, 1, undefined], [sha('e'), undefined, 1, undefined], [undefined, [sha('1')], 1, undefined], [undefined, [sha('2')], undefined, undefined]];
  assert.deepEqual(pairs(compared), paired, 'the copy it was merged as says so itself, the others that they are a part of it');
  // The branch's newest commit is not listed: the server's copies tell.
  const told = buildAnchoredIndex([], [], { remote: { ...remote, commits: commits.filter(entry => entry.sha !== sha('2')).map(entry => entry.sha === sha('e') ? { ...entry, copies: [sha('2')] } : entry) } as unknown as AnchoredRemote });
  assert.equal(row(told, 'e').mergeKind, 'rebase');
  assert.equal(row(told, '1').rebasedAs, undefined, 'where one of its commits is not listed none is paired');
  // With the copies the server sends it is the same: nothing is said to be cherry-picked.
  const withCopies = buildAnchoredIndex([], [], { remote: { ...remote, commits: commits.map(entry => ({ ...entry,
    copies: ({ [sha('1')]: [sha('c')], [sha('c')]: [sha('1')], [sha('2')]: [sha('e')], [sha('e')]: [sha('2')] } as Record<string, string[]>)[entry.sha] })) } as unknown as AnchoredRemote });
  assert.deepEqual(pairs(withCopies), paired);
});

test('copies the server names are told apart: an earlier version a rebase left, or a cherry-pick from a commit a branch still holds', () => {
  const commit = (letter: string, minute: number, parents: string[], copies: string[] = []): RemoteCommit =>
    ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(1), committed_at: at(minute), subject: letter,
      ...(copies.length ? { copies: copies.map(sha) } : {}) });
  // topic was a - 1 - 2 and was rebased onto b as 3 - 4 (3 copies 1, 4 copies 2). p of fix (a - p - r) was cherry-picked
  // onto main as e, and r was not.
  const remote = {
    default_branch: 'main', synced_at: at(58),
    branches: [{ name: 'main', sha: sha('q') }, { name: 'topic', sha: sha('4') }, { name: 'fix', sha: sha('r') }],
    commits: [commit('r', 10, ['p']), commit('a', 1, []), commit('1', 2, ['a'], ['3']), commit('2', 3, ['1'], ['4']), commit('p', 4, ['a'], ['e']), commit('b', 5, ['a']),
      commit('3', 6, ['b'], ['1']), commit('4', 7, ['3'], ['2']), commit('e', 8, ['b'], ['p']), commit('q', 9, ['e'])],
    pulls: [],
  } as unknown as AnchoredRemote;
  const index = buildAnchoredIndex([], [], { remote });
  const row = (letter: string) => index.commitBySha.get(sha(letter))!;
  assert.deepEqual([row('1').rebasedAs, row('2').rebasedAs], [sha('3'), sha('4')], 'each earlier commit names the copy that stands for it now');
  assert.deepEqual([row('3').earlier, row('4').earlier], [[sha('1')], [sha('2')]]);
  assert.deepEqual(row('4').joined, [sha('2')], 'only the newest earlier commit is joined, where its lane ends');
  assert.equal(row('3').joined, undefined, 'an earlier commit with a later one on top of it is not joined');
  assert.deepEqual(row('p').pickedAs, [sha('e')], 'fix still holds p: e was cherry-picked from it');
  assert.equal(row('e').pickedFrom, sha('p'));
  assert.deepEqual(row('e').joined, [sha('p')], 'the copy is joined to its original, and both lanes go on');
  assert.equal(row('p').rebasedAs, undefined);
  assert.equal(row('3').rebasedAs, undefined, 'the later copy is no earlier version');

  // Once the branch is gone, its commit and a copy elsewhere read as a rebase. A copy a branch holds stands for the
  // commit before a newer one no branch holds.
  const gone = buildAnchoredIndex([], [], { remote: { ...remote, branches: (remote.branches as { name: string; sha: string }[]).filter(branch => branch.name !== 'fix') } as unknown as AnchoredRemote });
  assert.deepEqual([gone.commitBySha.get(sha('p'))!.rebasedAs, gone.commitBySha.get(sha('p'))!.pickedAs], [sha('e'), undefined]);
  const twice = buildAnchoredIndex([], [], { remote: { ...remote, commits: [...(remote.commits as RemoteCommit[]).map(entry => entry.sha === sha('2') ? { ...entry, copies: [sha('4'), sha('5')] } : entry),
    commit('5', 11, ['1'], ['2'])] } as unknown as AnchoredRemote });
  assert.equal(twice.commitBySha.get(sha('2'))!.rebasedAs, sha('4'), 'the copy topic holds, not the newer one no branch holds');
});

test('where the commits read so far cannot tell whether a branch holds the original, no lane ends: both go on', () => {
  const commit = (letter: string, minute: number, parents: string[], copies: string[] = []): RemoteCommit =>
    ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(1), committed_at: at(minute), subject: letter,
      ...(copies.length ? { copies: copies.map(sha) } : {}) });
  // fix: a - p - x - h, cherry-picked p onto main as e. The page read so far holds h but not x, which is below it.
  const commits = [commit('a', 1, []), commit('p', 2, ['a'], ['e']), commit('x', 3, ['p']), commit('h', 4, ['x']), commit('b', 5, ['a']), commit('e', 6, ['b'], ['p'])];
  const branches = [{ name: 'main', sha: sha('e') }, { name: 'fix', sha: sha('h') }];
  const index = (listed: RemoteCommit[], heads = branches) => buildAnchoredIndex([], [], { remote: { default_branch: 'main', synced_at: at(58), branches: heads, pulls: [], commits: listed } as unknown as AnchoredRemote });
  const row = (built: AnchoredIndex, letter: string) => built.commitBySha.get(sha(letter))!;
  const whole = index(commits);
  assert.deepEqual([row(whole, 'p').pickedAs, row(whole, 'p').rebasedAs], [[sha('e')], undefined], 'fix holds p');

  const gap = index(commits.filter(entry => entry.sha !== sha('x')));
  assert.deepEqual([row(gap, 'p').pickedAs, row(gap, 'p').rebasedAs], [[sha('e')], undefined], 'fix may hold p beyond what was read: its lane does not end');
  assert.equal(row(gap, 'e').pickedFrom, sha('p'));
  assert.deepEqual(row(gap, 'e').joined, [sha('p')]);
  // The layout keeps the lane of p going on above it.
  assert.equal(row(gap, 'e').earlier, undefined);

  // A branch head that is not read yet may hold p too.
  const unread = index(commits.filter(entry => ![sha('x'), sha('h')].includes(entry.sha)));
  assert.deepEqual([row(unread, 'p').pickedAs, row(unread, 'p').rebasedAs], [[sha('e')], undefined]);

  // Once fix is gone and everything below the heads is read, p is an earlier version: rebased as e.
  const gone = index(commits, [branches[0]]);
  assert.deepEqual([row(gone, 'p').rebasedAs, row(gone, 'p').pickedAs], [sha('e'), undefined]);
  // A gap below a commit made before p cannot lead to p: what was read tells. A gap below one made after it can.
  const older = index([commit('a', 1, ['y']), ...commits.slice(1)], [branches[0]]);
  assert.deepEqual([row(older, 'p').rebasedAs, row(older, 'p').pickedAs], [sha('e'), undefined], 'the missing y is a parent of a, committed before p');
  const newer = index([commit('a', 1, []), commit('p', 2, ['a'], ['e']), commit('b', 5, ['a']), commit('e', 6, ['b', 'z'], ['p'])], [branches[0]]);
  assert.deepEqual([row(newer, 'p').rebasedAs, row(newer, 'p').pickedAs], [undefined, [sha('e')]], 'the missing z, a parent of e, may lead to p');
});

test('a branch whose work all went on elsewhere holds nothing: its lane ends at the copy of its newest commit', () => {
  const commit = (letter: string, minute: number, parents: string[], copies: string[] = []): RemoteCommit =>
    ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(1), committed_at: at(minute), subject: letter,
      ...(copies.length ? { copies: copies.map(sha) } : {}) });
  // old: a - 1 - 2. It was rebased onto b under another name as 3 - 4, and pull request 5 merged that by squash as s.
  const commits = [commit('a', 1, []), commit('1', 2, ['a'], ['3']), commit('2', 3, ['1'], ['4']), commit('b', 4, ['a']),
    commit('3', 5, ['b'], ['1']), commit('4', 6, ['3'], ['2']), commit('s', 7, ['b'])];
  const pull = { number: 5, title: 'Topic', state: 'merged', head_ref: 'topic', head_sha: sha('4'), base_ref: 'main', merge_sha: sha('s'), commits: [sha('3'), sha('4')], updated_at: at(8) };
  const build = (over: Partial<{ commits: RemoteCommit[]; branches: { name: string; sha: string }[]; pulls: unknown[] }> = {}) => buildAnchoredIndex([], [], { remote: { read: true, defaultBranch: 'main',
    branches: [{ name: 'main', sha: sha('s') }, { name: 'old', sha: sha('2') }], pulls: [pull], commits, ...over } as unknown as AnchoredRemote });
  const said = (index: AnchoredIndex, letter: string) => { const { rebasedAs, pickedAs, pickedFrom, joined } = index.commitBySha.get(sha(letter))!; return { rebasedAs, pickedAs, pickedFrom, joined }; };
  const none = { rebasedAs: undefined, pickedAs: undefined, pickedFrom: undefined, joined: undefined };
  const index = build();
  assert.deepEqual(index.commitBySha.get(sha('2'))!.heads, ['old'], 'the branch is still there');
  assert.deepEqual(said(index, '2'), { ...none, rebasedAs: sha('4') });
  assert.deepEqual(said(index, '1'), { ...none, rebasedAs: sha('3') });
  assert.deepEqual(said(index, '4'), { ...none, joined: [sha('2')] }, 'one dotted line, from the newest commit');
  assert.deepEqual(said(index, '3'), none);
  assert.deepEqual(index.commitBySha.get(sha('s'))!.mergedFrom, [sha('4')], 'and the copy meets the squash');

  // Rebased twice, the versions are one chain: each is joined to the next, and each says what stands for it now.
  const twice = build({ commits: [...commits.map(entry => ({ ...entry, copies: ({ 2: [sha('4'), sha('6')], 4: [sha('2'), sha('6')] } as Record<string, string[]>)[entry.subject] ?? entry.copies })),
    { ...commit('6', 5, ['b'], ['2', '4']), committed_at: '2031-01-02T03:05:30Z' }] });
  assert.deepEqual(['2', '6', '4'].map(letter => said(twice, letter)), [{ ...none, rebasedAs: sha('4') }, { ...none, rebasedAs: sha('4'), joined: [sha('2')] }, { ...none, joined: [sha('6')] }]);

  // While the other pull request is still open the work went on there all the same. Closed, it went nowhere.
  const other = (state: string) => build({ branches: [{ name: 'main', sha: sha('b') }, { name: 'old', sha: sha('2') }, { name: 'topic', sha: sha('4') }],
    pulls: [{ ...pull, state, merge_sha: undefined }], commits: commits.filter(entry => entry.sha !== sha('s')) });
  assert.deepEqual(said(other('open'), '2'), { ...none, rebasedAs: sha('4') });
  assert.deepEqual(said(other('closed'), '2'), { ...none, pickedAs: [sha('4')] }, 'both branches hold their own');
  assert.deepEqual([other('open'), other('closed')].map(built => built.commitBySha.get(sha('4'))!.pullHead), [{ number: 5, state: 'open' }, { number: 5, state: 'closed' }]);
  assert.equal(index.commitBySha.get(sha('4'))!.pullHead, undefined, 'a merged one is said at the commit it became');

  // A pull request that was closed and opened again under another number, or closed because its work was in main already.
  const again = (over: object) => build({ pulls: [{ ...pull, number: 9, state: 'closed', merge_sha: undefined, ...over }, pull] });
  assert.equal(again({}).commitBySha.get(sha('4'))!.pullHead, undefined, 'what a closed one left was merged by another');
  assert.equal(again({ head_sha: sha('b'), commits: [] }).commitBySha.get(sha('b'))!.pullHead, undefined, 'or is in the default branch');
  assert.deepEqual(again({ head_sha: sha('2'), commits: [sha('1'), sha('2')] }).commitBySha.get(sha('2'))!.pullHead, { number: 9, state: 'closed' });

  // The branch of an open pull request is never left behind, and neither is one with a commit that went nowhere.
  const own = { number: 6, title: 'Old', state: 'open', head_ref: 'old', head_sha: sha('2'), base_ref: 'main', commits: [sha('1'), sha('2')], updated_at: at(8) };
  assert.deepEqual(said(build({ pulls: [pull, own] }), '2'), { ...none, pickedAs: [sha('4')] });
  assert.deepEqual(said(build({ pulls: [pull, { ...own, fork: true }] }), '2'), { ...none, rebasedAs: sha('4') }, 'a fork has a branch of that name too');
  const more = build({ branches: [{ name: 'main', sha: sha('s') }, { name: 'old', sha: sha('9') }], commits: [...commits, commit('9', 9, ['2'])] });
  assert.deepEqual(said(more, '2'), { ...none, pickedAs: [sha('4')] });
  assert.deepEqual(said(more, '1'), { ...none, pickedAs: [sha('3')] });

  // A branch of backports from main goes on, also where another one took the same commit later.
  const ports = build({ pulls: [], branches: [{ name: 'main', sha: sha('b') }, { name: 'release-1', sha: sha('6') }, { name: 'release-2', sha: sha('7') }],
    commits: [commit('a', 1, []), commit('b', 4, ['a'], ['6', '7']), commit('6', 5, ['a'], ['b', '7']), commit('7', 6, ['a'], ['b', '6'])] });
  assert.deepEqual(['b', '6', '7'].map(letter => said(ports, letter).rebasedAs), [undefined, undefined, undefined]);
  assert.deepEqual(said(ports, '6'), { rebasedAs: undefined, pickedAs: [sha('7')], pickedFrom: sha('b'), joined: [sha('b')] });

  // Main merged into the branch brings nothing of its own; a merge of what landed nowhere does.
  const merging = (parent: string) => build({ branches: [{ name: 'main', sha: sha('s') }, { name: 'old', sha: sha('9') }], commits: [...commits, commit('9', 9, ['2', parent]), commit('8', 8, ['a'])] });
  assert.deepEqual(said(merging('b'), '2'), { ...none, rebasedAs: sha('4') });
  assert.deepEqual(said(merging('8'), '2'), { ...none, pickedAs: [sha('4')] });

  // Where the branch leaves the listed commits before it meets main, it may hold more.
  assert.deepEqual(said(build({ commits: commits.filter(entry => entry.sha !== sha('1')) }), '2'), { ...none, pickedAs: [sha('4')] });
});

test('once the server has read everything, what is not listed yet is older and holds none of the listed commits', () => {
  const commit = (letter: string, minute: number, parents: string[], copies: string[] = []): RemoteCommit =>
    ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(1), committed_at: at(minute), subject: letter,
      ...(copies.length ? { copies: copies.map(sha) } : {}) });
  // topic was rebased from 1 onto b as 2. The branch quiet ends at a commit further down than this page.
  const listed = [commit('2', 9, ['b'], ['1']), commit('b', 8, ['c']), commit('1', 7, ['c'], ['2']), commit('c', 6, ['z'])];
  const build = (complete: boolean | undefined, commits = listed) => buildAnchoredIndex([], [], { remote: { read: true, defaultBranch: 'main', complete, pulls: [], commits,
    branches: [{ name: 'main', sha: sha('b') }, { name: 'topic', sha: sha('2') }, { name: 'quiet', sha: sha('0') }] } as unknown as AnchoredRemote });
  const old = (index: AnchoredIndex) => [index.commitBySha.get(sha('1'))!.rebasedAs, index.commitBySha.get(sha('1'))!.pickedAs];
  assert.deepEqual(old(build(true)), [sha('2'), undefined], 'quiet is on a page further down');
  assert.deepEqual(old(build(undefined)), [undefined, [sha('2')]], 'quiet may be one the server has not read yet');
  assert.deepEqual(old(build(false)), [undefined, [sha('2')]]);
  // The oldest commit of the page is as old as what is further down can be.
  const last = [commit('2', 9, ['b'], ['1']), commit('b', 8, ['c']), commit('1', 7, ['c'], ['2'])];
  assert.deepEqual(old(build(true, last)), [undefined, [sha('2')]]);
});

test('a version a force-push replaced is joined to the one that came after it on the branch, though it is no copy', () => {
  const commit = (letter: string, minute: number, parents: string[]): RemoteCommit =>
    ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(minute), committed_at: at(minute), subject: letter });
  const push = (branch: string, letter: string, minute: number) => ({ branch, sha: sha(letter), at: at(minute), state: 'no_cxt' });
  // topic was pushed at a - 1 - 2, and then force-pushed twice: to b - 3 and to b - 4. Then 5 was pushed on top.
  const commits = [commit('a', 1, []), commit('1', 2, ['a']), commit('2', 3, ['1']), commit('b', 4, ['a']), commit('3', 5, ['b']), commit('4', 7, ['b']), commit('5', 9, ['4'])];
  const pushes = [push('topic', '5', 10), push('topic', '4', 8), push('topic', '3', 6), push('topic', '2', 3), push('main', 'b', 4)];
  const build = (over: object = {}, lifetimes: unknown[] = []) => buildAnchoredIndex([], lifetimes as never, { remote: { read: true, defaultBranch: 'main', complete: true, pulls: [], commits, pushes,
    branches: [{ name: 'main', sha: sha('b') }, { name: 'topic', sha: sha('5') }], ...over } as unknown as AnchoredRemote });
  const newer = (index: AnchoredIndex) => ['1', '2', '3', '4', '5', 'b'].map(letter => index.commitBySha.get(sha(letter))!.replacedBy);
  const index = build();
  assert.deepEqual(newer(index), [undefined, sha('3'), sha('4'), undefined, undefined, undefined], 'only the newest commit of a push that is gone says so');
  assert.deepEqual([index.commitBySha.get(sha('3'))!.joined, index.commitBySha.get(sha('3'))!.earlier], [[sha('2')], [sha('2')]]);
  assert.deepEqual(index.commitBySha.get(sha('4'))!.joined, [sha('3')]);
  assert.deepEqual(newer(build({ pushes: undefined })), Array(6).fill(undefined), 'without the pushes nothing is said');
  // A version that was never listed is passed over.
  assert.equal(build({ commits: commits.filter(entry => entry.sha !== sha('3')) }).commitBySha.get(sha('2'))!.replacedBy, sha('4'));
  // A push that went back to an older commit replaced nothing by something newer.
  assert.equal(build({ commits: commits.filter(entry => ![sha('4'), sha('5')].includes(entry.sha)), branches: [{ name: 'main', sha: sha('b') }, { name: 'topic', sha: sha('1') }],
    pushes: [push('topic', '3', 6), push('topic', '1', 8)] }).commitBySha.get(sha('3'))!.replacedBy, undefined);
  // Nor did one that took the last commit back, though both were made in the same second: a line there would lead back to where it came from.
  const back = build({ commits: [commit('a', 1, []), commit('9', 5, ['a']), commit('3', 5, ['9'])], branches: [{ name: 'main', sha: sha('a') }, { name: 'topic', sha: sha('9') }], pushes: [push('topic', '3', 5), push('topic', '9', 6)] });
  assert.deepEqual([back.commitBySha.get(sha('3'))!.replacedBy, back.commitBySha.get(sha('9'))!.joined], [undefined, undefined]);
  // Or one that put the branch on main again, unless a pull request of the branch took its commit there.
  const reset = (pulls: unknown[]) => build({ pulls, commits: commits.filter(entry => ![sha('3'), sha('4'), sha('5')].includes(entry.sha)), branches: [{ name: 'main', sha: sha('b') }, { name: 'topic', sha: sha('b') }], pushes: [push('topic', '2', 3), push('topic', 'b', 6)] });
  assert.deepEqual([reset([]).commitBySha.get(sha('2'))!.replacedBy, reset([]).commitBySha.get(sha('b'))!.joined], [undefined, undefined]);
  assert.equal(reset([{ number: 4, title: 'Fast-forward', state: 'merged', head_ref: 'topic', head_sha: sha('b'), base_ref: 'main', merge_sha: sha('b'), commits: [sha('b')], updated_at: at(8) }]).commitBySha.get(sha('2'))!.replacedBy, sha('b'));
  // What was pushed after the branch was put on main again is other work, also where main's commit is the older one.
  const anew = build({ branches: [{ name: 'main', sha: sha('a') }, { name: 'topic', sha: sha('5') }], pushes: [push('topic', '2', 3), push('topic', 'a', 6), push('topic', '5', 10)] });
  assert.equal(anew.commitBySha.get(sha('2'))!.replacedBy, undefined);
  // The default branch itself can be rewritten.
  assert.equal(build({ branches: [{ name: 'main', sha: sha('5') }], pushes: [push('main', '2', 3), push('main', '5', 10)] }).commitBySha.get(sha('2'))!.replacedBy, sha('5'));
  // The last commit of a pull request was not replaced in it: a later push used the name again. So it is for a branch the ledger closed in between.
  const ended = { number: 3, title: 'First', state: 'closed', head_ref: 'topic', head_sha: sha('2'), base_ref: 'main', commits: [sha('1'), sha('2')], updated_at: at(5) };
  assert.deepEqual([build({ pulls: [ended] }).commitBySha.get(sha('2'))!.replacedBy, build({ pulls: [ended] }).commitBySha.get(sha('3'))!.replacedBy], [undefined, sha('4')]);
  const lifetime = { repo_id: 'repo', ledger_id: 'one', name: 'topic', opened_at: at(1), opened_by: {}, closed_at: at(4), closed_by: {}, linked: [] };
  assert.deepEqual(['2', '3'].map(letter => build({}, [lifetime]).commitBySha.get(sha(letter))!.replacedBy), [undefined, sha('4')]);
  // Another branch still holds the old version: it was not lost.
  assert.equal(build({ branches: [{ name: 'main', sha: sha('b') }, { name: 'topic', sha: sha('5') }, { name: 'kept', sha: sha('2') }] }).commitBySha.get(sha('2'))!.replacedBy, undefined);
  // A copy says more than the order of the pushes.
  const copied = commits.map(entry => ({ ...entry, ...(entry.sha === sha('2') ? { copies: [sha('4')] } : entry.sha === sha('4') ? { copies: [sha('2')] } : {}) }));
  assert.deepEqual([build({ commits: copied }).commitBySha.get(sha('2'))!.rebasedAs, build({ commits: copied }).commitBySha.get(sha('2'))!.replacedBy], [sha('4'), undefined]);
});

test('a commit under a tool\'s name is made by its own sessions, else by those of the pull request squashed into it or of its earlier versions', () => {
  const link = (session_id: string) => ({ provider: 'claude' as const, session_id, segment_no: 1, rule: 'printed-number' as const });
  const row = (author: string, more: Partial<AnchoredCommitRow> = {}): AnchoredCommitRow => ({ sha: sha('a'), parents: [], at: '', subject: '', remote: true, heads: [], pulls: [], links: [], author, ...more });
  assert.deepEqual(anchoredCommitMakers(row('Claude', { links: [link('one'), link('one'), link('two')], mergedSessions: ['claude:three'] })), ['claude:one', 'claude:two']);
  assert.deepEqual(anchoredCommitMakers(row('claude ', { mergeKind: 'squash', mergedSessions: ['claude:three'], earlierSessions: ['claude:four'] })), ['claude:three']);
  assert.deepEqual(anchoredCommitMakers(row('Claude', { mergeKind: 'rebase', mergedSessions: ['claude:three', 'claude:four'], earlierSessions: ['claude:four'] })), ['claude:four'], 'the last commit of a rebased pull request holds none of the others');
  assert.deepEqual(anchoredCommitMakers(row('Claude', { mergedSessions: ['claude:three'] })), [], 'a merge commit was made by none of the sessions of its branch');
  assert.deepEqual(anchoredCommitMakers(row('Codex', { earlierSessions: ['codex:four'] })), ['codex:four']);
  assert.deepEqual(anchoredCommitMakers(row('Claude')), [], 'no session is known');
  assert.deepEqual(anchoredCommitMakers(row('Claude Bernard', { links: [link('one')] })), [], 'a person keeps their name');
});
