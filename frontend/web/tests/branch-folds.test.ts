import assert from 'node:assert/strict';
import { test } from 'node:test';
import { buildAnchoredIndex, type AnchoredIndex, type AnchoredRemote } from '../src/anchoredSessions';
import { layoutGitGraph } from '../src/anchoredGraph';
import { foldLanes, oldLanes } from '../src/branchFolds';
import type { AnchoredSessionSummary, RemoteCommit } from '../src/types';

// Commits are named by one letter or digit. A commit with `copies` has the same change as those.
const sha = (name: string) => name.repeat(40);
const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;
const commit = (name: string, minute: number, parents: string, copies = ''): RemoteCommit => ({
  sha: sha(name), parents: [...parents].map(sha), author_name: 'Dev', authored_at: at(minute), committed_at: at(minute), subject: name, ...(copies ? { copies: [...copies].map(sha) } : {}) });
const pull = (number: number, state: 'open' | 'closed' | 'merged', commits: string, merged = '') => ({
  number, title: `pull ${number}`, state, head_ref: `b${number}`, head_sha: sha(commits.at(-1)!), base_ref: 'main', commits: [...commits].map(sha), updated_at: at(58), ...(merged ? { merge_sha: sha(merged) } : {}) });
interface Given { branches: Record<string, string>; commits: RemoteCommit[]; pulls?: ReturnType<typeof pull>[]; complete?: boolean }
const remoteOf = ({ branches, commits, pulls = [], complete = true }: Given): AnchoredRemote => ({
  read: true, defaultBranch: 'main', complete, branches: Object.entries(branches).map(([name, head]) => ({ name, sha: sha(head) })), commits, pulls });
const session = (id: string, ...commits: string[]): AnchoredSessionSummary => ({
  provider: 'claude', session_id: id, sub: false, revision: 1, body_hash: `sha256:${'0'.repeat(64)}`, records: 4, commands: 2, segments: commits.length, content: true, updated_at: at(59),
  commits: commits.map((name, no) => ({ sha: sha(name), segment_no: no + 1, rule: 'printed-number', subject: name, created_at: at(5) })) });
const build = (given: Given, sessions: AnchoredSessionSummary[] = [], before?: AnchoredIndex['before']) => buildAnchoredIndex(sessions, [], { remote: remoteOf(given), before });
const names = (shas: Iterable<string>) => [...shas].map(each => each[0]).join('');
/** Each fold as `host: versions from their start`, and the commits with a row. */
const folds = (index: AnchoredIndex) => [...index.folds.values()].map(fold => `${fold.at[0]}: ${fold.versions.map(({ shas, start }) => `${names(shas)}<${start?.[0] ?? ''}`).join(' ')}`).sort();
const rows = (index: AnchoredIndex) => names(index.listed.map(each => each.sha));

// main: a - b - c. topic: 1 - 2 on a, rebased onto b as 3 - 4.
const REBASED: Given = {
  branches: { main: 'c', topic: '4' },
  commits: [commit('4', 9, '3', '2'), commit('3', 8, 'b', '1'), commit('c', 7, 'b'), commit('b', 6, 'a'), commit('2', 3, '1', '4'), commit('1', 2, 'a', '3'), commit('a', 1, '')],
};

test('the old commits of a rebased branch are folded together under the oldest commit of the new version', () => {
  const index = build(REBASED);
  assert.deepEqual(folds(index), ['3: 21<a']);
  assert.equal(rows(index), '43cba');
  assert.deepEqual(names(index.foldOf.values()), '33');
  assert.equal(index.folds.get(sha('3'))!.pushed, false);
  assert.equal(index.commits.length, 7, 'every commit stays known');
  assert.equal(index.listed.find(each => each.sha === sha('4'))!.joined?.length, 0, 'no line leads to a commit without a row');
  assert.deepEqual(index.commitBySha.get(sha('4'))!.joined, [sha('2')], 'what is known of the commit stays as it is');
});

test('a branch rebased again and again has one fold, its newest version first', () => {
  const index = build({ branches: { main: 'c', topic: '6' }, commits: [commit('6', 12, '5', '42'), commit('5', 11, 'c', '31'), commit('c', 10, 'b'), ...REBASED.commits.filter(each => each.sha !== sha('c'))
    .map(each => ({ ...each, copies: ({ 4: '26', 3: '15', 2: '46', 1: '35' } as Record<string, string>)[each.sha[0]]?.split('').map(sha) })) as RemoteCommit[]] });
  assert.deepEqual(folds(index), ['5: 43<b 21<a']);
  assert.equal(rows(index), '65cba');
});

test('a commit that something else still holds keeps its row', () => {
  // Another branch goes on above 1: only 2 is folded, and 1 is drawn as an old commit.
  const held = build({ ...REBASED, branches: { ...REBASED.branches, other: '5' }, commits: [commit('5', 10, '1'), ...REBASED.commits] });
  assert.deepEqual(folds(held), ['4: 2<1']);
  assert.equal(rows(held), '543cb1a');
  // An open pull request, also one from a fork whose branch is not listed.
  const open = build({ ...REBASED, pulls: [pull(7, 'open', '12')] });
  assert.deepEqual([folds(open), rows(open)], [[], '43cb21a']);
  // Pull requests that were closed keep nothing: the fold names them.
  const closed = build({ ...REBASED, pulls: [pull(7, 'closed', '12')] });
  assert.deepEqual(folds(closed), ['3: 21<a']);
  assert.deepEqual(closed.folds.get(sha('3'))!.closed, [7]);
  // A branch still at the old commit does not hold it when all of it went on in a pull request: the fold names it.
  const left = build({ ...REBASED, branches: { ...REBASED.branches, stale: '2' }, pulls: [pull(9, 'open', '34')] });
  assert.deepEqual([folds(left), left.folds.get(sha('3'))!.heads], [['3: 21<a'], ['stale']]);
});

test('commits squashed by hand into one are folded with the one that names its copy', () => {
  // 1 - 2 - 3 became 4 - 5: 2 has no copy of its own, only 3 leads to it.
  const index = build({ branches: { main: 'b', topic: '5' }, commits: [commit('5', 9, '4', '3'), commit('4', 8, 'b', '1'), commit('b', 7, 'a'), commit('3', 4, '2', '5'), commit('2', 3, '1'), commit('1', 2, 'a', '4'), commit('a', 1, '')] });
  assert.deepEqual(folds(index), ['4: 321<a']);
  // A line nothing followed is no old version: it stays.
  const alone = build({ branches: { main: 'b', topic: '5' }, commits: [commit('6', 10, '3'), commit('5', 9, '4', '3'), commit('4', 8, 'b', '1'), commit('b', 7, 'a'), commit('3', 4, '2', '5'), commit('2', 3, '1'), commit('1', 2, 'a', '4'), commit('a', 1, '')] });
  assert.deepEqual(folds(alone), []);
});

test('the commits of a pull request merged by rebase are folded under the older copy, all or none', () => {
  // Pull request 7 (1, 2 on a) was merged as 3, 4 on top of b.
  const merged: Given = { branches: { main: '4' }, pulls: [pull(7, 'merged', '12', '4')], commits: [commit('4', 9, '3', '2'), commit('3', 8, 'b', '1'), commit('b', 6, 'a'), commit('2', 3, '1', '4'), commit('1', 2, 'a', '3'), commit('a', 1, '')] };
  const index = build(merged);
  assert.deepEqual([folds(index), rows(index)], [['3: 21<a'], '43ba']);
  assert.deepEqual([index.commitBySha.get(sha('4'))!.merged, index.commitBySha.get(sha('4'))!.mergeKind, index.commitBySha.get(sha('3'))!.partOf], [7, 'rebase', 7]);
  // Another branch goes on above 1: both commits keep their rows, so that the pull request is not cut in two.
  const held = build({ ...merged, branches: { main: '4', other: '5' }, commits: [commit('5', 10, '1'), ...merged.commits] });
  assert.deepEqual(folds(held), []);
  assert.equal(held.listed.length, 7);
  // The commits a squash stands for are the branch itself: they stay, and only what a rebase left before is folded.
  const squashed = build({ branches: { main: 's' }, pulls: [pull(8, 'merged', '34', 's')], commits: [commit('s', 10, 'c'), ...REBASED.commits] });
  assert.deepEqual([folds(squashed), rows(squashed)], [['3: 21<a'], 's43cba']);
});

test('a fold counts the sessions of its commits once, and the new version and the squash name them', () => {
  const sessions = [session('one', '1', '2'), session('two', '2'), session('new', '4')];
  const index = build({ branches: { main: 's' }, pulls: [pull(8, 'merged', '34', 's')], commits: [commit('s', 9, 'c'), ...REBASED.commits] }, sessions);
  assert.deepEqual(index.folds.get(sha('3'))!.sessions.sort(), ['claude:one', 'claude:two']);
  assert.equal(index.commitBySha.get(sha('3'))!.earlierSessions?.length, 1, 'the session that made 1');
  assert.equal(index.commitBySha.get(sha('s'))!.mergedSessions?.length, 3);
});

test('nothing is folded that cannot be told, and a push that is still being read takes no fold back', () => {
  const pushed: Given = { ...REBASED, branches: { main: 'd', topic: '4' }, complete: false };
  assert.deepEqual(folds(build(pushed)), [], 'the newest commit of main is not listed yet');
  const settled = build(REBASED);
  assert.deepEqual(folds(build(pushed, [], settled.before)), ['3: 21<a']);
  // An old commit that something was just pushed on top of is held again once that is read.
  const back = build({ ...REBASED, branches: { main: 'c', topic: '4', again: '5' }, commits: [commit('5', 12, '2'), ...REBASED.commits] }, [], settled.before);
  assert.deepEqual(folds(back), []);
  assert.deepEqual(folds(build({ ...REBASED, branches: { main: 'c' }, commits: [] })), []);
});

test('the line of an open fold goes down to the commit its oldest version started from, right of all it passes', () => {
  const given: Given = { branches: { main: 'c', topic: '4', side: '9' }, commits: [commit('9', 10, 'a'), ...REBASED.commits.filter(each => each.sha[0] !== 'c'), commit('c', 7, 'b')] };
  const index = build(given);
  const { rows: laid } = layoutGitGraph(index.listed, sha('c'));
  const row = (name: string) => laid.findIndex(each => each.node.sha === sha(name));
  const closed = foldLanes(laid, index.folds, new Set()), open = foldLanes(laid, index.folds, new Set([sha('3')]));
  assert.equal(closed.rows.every(each => each.lines.length === 0), true);
  assert.equal(closed.lanes, open.lanes, 'opening a fold changes no lane');
  assert.deepEqual(open.rows.map(each => each.lines.length), laid.map((_, place) => Number(place > row('3') && place <= row('a'))));
  assert.equal(open.rows[row('3')].goesOn, true);
  const last = open.rows[row('a')].lines[0];
  assert.equal(last.ends, true);
  for (let place = row('3') + 1; place <= row('a'); place++) {
    const { lines: [line], used } = open.rows[place];
    assert.equal(laid[place].incoming[line.lane] ?? null, null, 'no other line stands there');
    assert.ok(used > line.lane);
  }
  // Where the commit it started from has no row, the line is left out: the fold says it in words.
  const short = layoutGitGraph(index.listed.slice(0, -1), sha('c')).rows;
  assert.equal(foldLanes(short, index.folds, new Set([sha('3')])).rows.some(each => each.lines.length > 0 || each.goesOn), false);
});

test('an old commit that keeps its row is drawn on a thin line, and the line it shares with another commit is not', () => {
  // 5 was made on top of 1 and no branch has it now: 1 is an old commit with a row.
  const index = build({ ...REBASED, commits: [commit('5', 10, '1'), ...REBASED.commits] });
  assert.deepEqual([folds(index), index.commitBySha.get(sha('1'))!.rebasedAs], [['4: 2<1'], sha('3')]);
  const laid = layoutGitGraph(index.listed, sha('c')).rows;
  const old = oldLanes(laid);
  const one = laid.findIndex(each => each.node.sha === sha('1'));
  assert.equal(old[one].outgoing[laid[one].lane], true, 'below the old commit');
  assert.equal(old[one].incoming[laid[one].lane] ?? false, false, 'the branch above it is none');
  assert.deepEqual(laid.flatMap((each, place) => old[place].outgoing.flatMap((thin, lane) => (thin && place < one ? [each.node.sha[0]] : []))), [], 'and no line above it');
});
