import assert from 'node:assert/strict';
import { test } from 'node:test';
import { anchoredEarlier, buildAnchoredIndex, type AnchoredIndex, type AnchoredRemote } from '../src/anchoredSessions';
import { layoutGitGraph, rowLanes } from '../src/anchoredGraph';
import { foldLanes, leftByPush, oldLanes } from '../src/branchFolds';
import type { AnchoredSessionSummary, RemoteCommit } from '../src/types';

// Commits are named by one letter or digit. A commit with `copies` has the same change as those.
const sha = (name: string) => name.repeat(40);
const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;
const commit = (name: string, minute: number, parents: string, copies = ''): RemoteCommit => ({
  sha: sha(name), parents: [...parents].map(sha), author_name: 'Dev', authored_at: at(minute), committed_at: at(minute), subject: name, ...(copies ? { copies: [...copies].map(sha) } : {}) });
const pull = (number: number, state: 'open' | 'closed' | 'merged', commits: string, merged = '') => ({
  number, title: `pull ${number}`, state, head_ref: `b${number}`, head_sha: sha(commits.at(-1)!), base_ref: 'main', commits: [...commits].map(sha), updated_at: at(58), ...(merged ? { merge_sha: sha(merged) } : {}) });
/** `pushes` are the pushes seen, each as the branch and the commit it put there, oldest first. */
interface Given { branches: Record<string, string>; commits: RemoteCommit[]; pulls?: ReturnType<typeof pull>[]; complete?: boolean; pushes?: string[] }
const remoteOf = ({ branches, commits, pulls = [], complete = true, pushes = [] }: Given): AnchoredRemote => ({
  read: true, defaultBranch: 'main', complete, branches: Object.entries(branches).map(([name, head]) => ({ name, sha: sha(head) })), commits, pulls,
  pushes: pushes.map((each, minute) => ({ branch: each.split(' ')[0], sha: sha(each.split(' ')[1]), at: at(minute) })) });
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

test('a branch keeps one fold when it was changed and rebased in turn', () => {
  // 2 was amended to 3 before 1 - 3 was rebased onto b as 4 - 5: the older version has 1, the newer one starts from it.
  const amended = build({ branches: { main: 'b', topic: '5' }, pushes: ['topic 2', 'topic 3', 'topic 5'],
    commits: [commit('5', 9, '4', '3'), commit('4', 8, 'b', '1'), commit('b', 6, 'a'), commit('3', 5, '1', '5'), commit('2', 3, '1'), commit('1', 2, 'a', '4'), commit('a', 1, '')] });
  assert.deepEqual([folds(amended), rows(amended)], [['4: 3<1 21<a'], '54ba']);
  // 1 - 2 was rebased as 3 - 4, then the first of them reworded, which made 5 - 6.
  const reworded = build({ branches: { main: 'b', topic: '6' }, pushes: ['topic 2', 'topic 4', 'topic 6'],
    commits: [commit('6', 10, '5', '24'), commit('5', 9, 'b'), commit('4', 8, '3', '26'), commit('3', 7, 'b', '1'), commit('b', 6, 'a'), commit('2', 3, '1', '46'), commit('1', 2, 'a', '3'), commit('a', 1, '')] });
  assert.deepEqual([folds(reworded), rows(reworded)], [['6: 43<b 21<a'], '65ba']);
});

test('what was merged into an old version is folded with it, and only what nothing else holds', () => {
  // topic (1, m merging e's older d, 3) was rebased onto e, which develop still has.
  const develop = build({ branches: { main: 'b', develop: 'e', topic: '5' },
    commits: [commit('5', 12, '4', '3'), commit('4', 11, 'e', '1'), commit('3', 9, 'm', '5'), commit('m', 8, '1d'), commit('e', 7, 'd'), commit('d', 6, 'a'), commit('1', 3, 'a', '4'), commit('b', 2, 'a'), commit('a', 1, '')] });
  assert.deepEqual([folds(develop), rows(develop)], [['4: 3m1<a'], '54edba']);
  // Pull request 5 (7, 8) was squashed into topic as s, and then topic was rebased.
  const squashed = build({ branches: { main: 'b', topic: 't' }, pulls: [{ ...pull(5, 'merged', '78', 's'), base_ref: 'topic' }],
    commits: [commit('t', 12, '4', 's'), commit('4', 11, 'b', '1'), commit('b', 10, 'a'), commit('s', 8, '1', 't'), commit('8', 6, '7'), commit('7', 5, '1'), commit('1', 3, 'a', '4'), commit('a', 1, '')] }, [session('one', '7')]);
  assert.deepEqual([folds(squashed), rows(squashed)], [['4: s871<a'], 't4ba']);
  // A pull request of its own that was squashed into main stays, though the merge that took it into topic is folded.
  const own = build({ branches: { main: 's', topic: '5' }, pulls: [pull(3, 'merged', '7', 's')],
    commits: [commit('5', 12, '4', '3'), commit('4', 11, 's', '1'), commit('s', 10, 'a'), commit('3', 9, 'm', '5'), commit('m', 8, '17'), commit('7', 4, 'a'), commit('1', 3, 'a', '4'), commit('a', 1, '')] });
  assert.deepEqual([folds(own), rows(own)], [['4: 3m1<a'], '54s7a']);
});

test('a fold stays where it is when its pull request is merged, and two pull requests keep one each', () => {
  // 2 went in a rebase that kept 1 and 3. Merged by a merge commit, m, nothing moves.
  const commits = [commit('6', 10, '5', '3'), commit('5', 9, '4'), commit('4', 8, 'b', '1'), commit('b', 7, 'a'), commit('3', 4, '2', '6'), commit('2', 3, '1'), commit('1', 2, 'a', '4'), commit('a', 1, '')];
  assert.deepEqual(folds(build({ branches: { main: 'b', topic: '6' }, pulls: [pull(7, 'open', '456')], commits })), ['4: 321<a']);
  assert.deepEqual(folds(build({ branches: { main: 'm' }, pulls: [pull(7, 'merged', '456', 'm')], commits: [commit('m', 12, 'b6'), ...commits] })), ['4: 321<a']);
  // Pull request 1 (1, 2) was merged by rebase as 5, 6. 3, made on 2, was then rebased onto that as 7.
  const stacked = build({ branches: { main: '6', next: '7' }, pulls: [pull(1, 'merged', '12', '6')],
    commits: [commit('7', 12, '6', '3'), commit('6', 10, '5', '2'), commit('5', 9, 'b', '1'), commit('b', 7, 'a'), commit('3', 4, '2', '7'), commit('2', 3, '1', '6'), commit('1', 2, 'a', '5'), commit('a', 1, '')] });
  assert.deepEqual([folds(stacked), rows(stacked)], [['5: 21<a', '7: 3<2'], '765ba']);
});

test('a version that starts from the commit the new one starts from was left by a force-push', () => {
  // 2 was amended to 3: both stand on 1. Then all of it was rebased onto b as 4 - 5.
  const push = { commits: [commit('3', 5, '1'), commit('2', 3, '1'), commit('1', 2, 'a'), commit('a', 1, '')], pushes: ['topic 2', 'topic 3'] };
  const amended = build({ ...push, branches: { main: 'a', topic: '3' } });
  assert.deepEqual([folds(amended), amended.folds.get(sha('3'))!.pushed, leftByPush(amended, [sha('2')])], [['3: 2<1'], true, true]);
  // The same change on the same commit, reworded, is no rebase either.
  const reworded = build({ branches: { main: 'b', topic: '3' }, pushes: ['topic 2', 'topic 3'], commits: [commit('3', 5, '1', '2'), commit('b', 4, 'a'), commit('2', 3, '1', '3'), commit('1', 2, 'a'), commit('a', 1, '')] });
  assert.deepEqual([folds(reworded), reworded.folds.get(sha('3'))!.pushed], [['3: 2<1'], true]);
  assert.deepEqual([build(REBASED).folds.get(sha('3'))!.pushed, leftByPush(build(REBASED), [sha('2')]), leftByPush(build(REBASED), [])], [false, false, false]);
});

test('a rebase onto a newer commit is no force-push, whatever became of the first commits', () => {
  const version = (given: Given) => { const index = build(given); return [folds(index), [...index.folds.values()].map(fold => fold.pushed)]; };
  const old = [commit('2', 3, '1', '5'), commit('1', 2, 'a'), commit('a', 1, '')];
  // 1 - 2 on a became one new commit on c, two above a.
  assert.deepEqual(version({ branches: { main: 'c', topic: '5' }, pushes: ['topic 2', 'topic 5'], commits: [commit('5', 9, 'c'), commit('c', 8, 'b'), commit('b', 7, 'a'), commit('2', 3, '1'), ...old.slice(1)] }), [['5: 21<a'], [false]]);
  // 1 was dropped on the way to b.
  assert.deepEqual(version({ branches: { main: 'b', topic: '5' }, pushes: ['topic 2', 'topic 5'], commits: [commit('5', 9, 'b', '2'), commit('b', 7, 'a'), ...old] }), [['5: 21<a'], [false]]);
  // 1 had been picked onto main as b before.
  assert.deepEqual(version({ branches: { main: 'b', topic: '5' }, pushes: ['topic 2', 'topic 5'], commits: [commit('5', 9, 'b', '2'), commit('b', 7, 'a', '1'), old[0], commit('1', 2, 'a', 'b'), old[2]] }), [['5: 21<a'], [false]]);
  // The branch still stands on a: 1 was cut in two, and then a commit was put before it.
  assert.deepEqual(version({ branches: { main: 'a', topic: '5' }, pushes: ['topic 2', 'topic 5'], commits: [commit('5', 9, '4', '2'), commit('4', 8, '3'), commit('3', 7, 'a'), ...old] }), [['5: 21<a'], [true]]);
  assert.deepEqual(version({ branches: { main: 'a', topic: '5' }, pushes: ['topic 2', 'topic 5'], commits: [commit('5', 9, '4', '2'), commit('4', 8, '3', '1'), commit('3', 7, 'a'), old[0], commit('1', 2, 'a', '4'), old[2]] }), [['4: 21<a'], [true]]);
});

test('a commit picked onto another branch takes nothing out of the fold of its own', () => {
  // 1 - 2 - 3 was rebased onto b as 4 - 5 - 6, and 5 was then picked onto main, or onto a release branch, as c.
  const with5 = (parent: string, minute: number): RemoteCommit[] => [commit('c', minute, parent, '25'), commit('6', 10, '5', '3'), commit('5', 9, '4', '2c'), commit('4', 8, 'b', '1'), commit('b', 7, 'a'), commit('3', 4, '2', '6'), commit('2', 3, '1', '5c'), commit('1', 2, 'a', '4'), commit('a', 1, '')];
  for (const [branches, parent] of [[{ main: 'c', topic: '6' }, 'b'], [{ main: 'b', topic: '6', release: 'c' }, 'a']] as const) for (const pulls of [[], [pull(7, 'open', '456')]]) {
    const index = build({ branches, pulls, commits: with5(parent, 12) }, [session('two', '2')]);
    assert.deepEqual([folds(index), index.folds.get(sha('4'))!.pushed], [['4: 321<a'], false]);
    assert.deepEqual([index.commitBySha.get(sha('2'))!.rebasedAs, index.commitBySha.get(sha('5'))!.earlierSessions], [sha('5'), ['claude:two']], 'the branch has the newer version, not the pick');
  }
  // Pull request 7 (3, 4 for 1, 2) was merged by m, and both of its commits picked onto the release branch as 5 - 6.
  const release = build({ branches: { main: 'm', release: '6' }, pulls: [pull(7, 'merged', '34', 'm')], commits: [commit('6', 14, '5', '24'), commit('5', 13, 'a', '13'), commit('m', 12, 'b4'), commit('4', 9, '3', '26'), commit('3', 8, 'b', '15'), commit('b', 7, 'a'), commit('2', 3, '1', '46'), commit('1', 2, 'a', '35'), commit('a', 1, '')] }, [session('one', '1')]);
  assert.deepEqual([folds(release), release.commitBySha.get(sha('m'))!.mergedSessions], [['3: 21<a'], ['claude:one']]);
});

test('without pull requests a branch still has one fold, and two branches have one each', () => {
  // 1 was rebased onto b as 3; 4, made on it, was amended to 5.
  const amended = build({ branches: { main: 'b', topic: '5' }, pushes: ['topic 1', 'topic 3', 'topic 4', 'topic 5'], commits: [commit('5', 7, '3'), commit('4', 6, '3'), commit('3', 5, 'b', '1'), commit('b', 4, 'a'), commit('1', 2, 'a', '3'), commit('a', 1, '')] });
  assert.deepEqual(folds(amended), ['3: 4<3 1<a']);
  // 1 - 2 and 5 - 6 on a were rebased as 3 - 4 and 7 - 8, and main was moved to each in turn.
  const moved = build({ branches: { main: '8' }, commits: [commit('8', 12, '7', '6'), commit('7', 11, '4', '5'), commit('4', 9, '3', '2'), commit('3', 8, 'b', '1'), commit('b', 7, 'a'), commit('6', 6, '5', '8'), commit('5', 5, 'a', '7'), commit('2', 3, '1', '4'), commit('1', 2, 'a', '3'), commit('a', 1, '')] });
  assert.deepEqual(folds(moved), ['3: 21<a', '7: 65<a']);
  // Long work on one branch: 1 was amended to 2, and much later 6 to 7. Each stands where its new version begins.
  const long = { branches: { main: 'a', topic: '8' }, pushes: ['topic 1', 'topic 2', 'topic 6', 'topic 7'],
    commits: [commit('8', 12, '7'), commit('7', 11, '5'), commit('6', 10, '5'), commit('5', 9, '4'), commit('4', 8, '3'), commit('3', 7, '2'), commit('2', 3, 'a'), commit('1', 2, 'a'), commit('a', 1, '')] };
  assert.deepEqual(folds(build(long)), ['2: 1<a', '7: 6<5']);
  // In one pull request they are the versions of one branch.
  assert.deepEqual(folds(build({ ...long, pulls: [pull(7, 'open', '234578')] })), ['2: 6<5 1<a']);
});

test('pull requests into another branch than the default one keep one fold each', () => {
  // Three pull requests, each merged by rebase into develop.
  const into = (number: number, commits: string, merged: string) => ({ ...pull(number, 'merged', commits, merged), base_ref: 'develop' });
  const develop = build({ branches: { main: 'a', develop: '6' }, pulls: [into(1, '1', '2'), into(2, '3', '4'), into(3, '5', '6')],
    commits: [commit('6', 7, '4', '5'), commit('5', 6, '4', '6'), commit('4', 5, '2', '3'), commit('3', 4, '2', '4'), commit('2', 3, 'a', '1'), commit('1', 2, 'a', '2'), commit('a', 1, '')] },
  [session('one', '1'), session('two', '3'), session('three', '5')]);
  assert.deepEqual(folds(develop), ['2: 1<a', '4: 3<2', '6: 5<4']);
  assert.deepEqual(['2', '4', '6'].map(name => develop.commitBySha.get(sha(name))!.mergedSessions), [['claude:one'], ['claude:two'], ['claude:three']]);
  // 1 was rebased onto develop, at d. That develop went on makes it no force-push, with a pull request or without.
  const rebased = [commit('e', 6, 'd'), commit('2', 5, 'd', '1'), commit('d', 4, 'a'), commit('1', 2, 'a', '2'), commit('a', 1, '')];
  for (const pulls of [[], [{ ...pull(1, 'open', '2'), base_ref: 'develop' }]]) for (const tip of ['d', 'e']) {
    const index = build({ branches: { main: 'a', develop: tip, b1: '2' }, pulls, pushes: ['b1 1', 'b1 2'], commits: rebased.slice(tip === 'd' ? 1 : 0) });
    assert.deepEqual([folds(index), index.folds.get(sha('2'))!.pushed], [['2: 1<a'], false]);
  }
});

test('pull requests made on one another keep one fold each, also before the upper one is put on the new commits', () => {
  // b1 was amended from 1 to 2, and b2, made on 2, from 3 to 4.
  const upper = { ...pull(2, 'open', '4'), base_ref: 'b1' }, pushes = ['b1 1', 'b1 2', 'b2 3', 'b2 4'];
  const commits = [commit('4', 5, '2'), commit('3', 4, '2'), commit('2', 3, 'a'), commit('1', 2, 'a'), commit('a', 1, '')];
  assert.deepEqual(folds(build({ branches: { main: 'a', b1: '2', b2: '4' }, pushes, pulls: [pull(1, 'open', '2'), upper], commits })), ['2: 1<a', '4: 3<2']);
  assert.deepEqual(folds(build({ branches: { main: 'a', b1: '5', b2: '4' }, pushes: [...pushes, 'b1 5'], pulls: [pull(1, 'open', '25'), upper], commits: [commit('5', 6, '2'), ...commits] })), ['2: 1<a', '4: 3<2']);
  // b1 was amended once more, to 5. Until b2 is rebased its pull request also lists 2, which is still a version of b1.
  const amended = build({ branches: { main: 'a', b1: '5', b2: '4' }, pushes: [...pushes, 'b1 5'], pulls: [pull(1, 'open', '5'), { ...upper, commits: ['2', '4'].map(sha) }], commits: [commit('5', 6, 'a'), ...commits] });
  assert.deepEqual([folds(amended), rows(amended)], [['2: 1<a', '4: 3<2'], '542a']);
});

test('a commit of a branch that also went elsewhere leaves the branch its fold', () => {
  // Pull request 7 (2, for 1) was merged by m. Pull request 9 then brought the same change to a release branch as p.
  const merged = [commit('m', 6, 'b2'), commit('2', 5, 'b', '1p'), commit('b', 4, 'a'), commit('1', 2, 'a', '2p'), commit('a', 1, '')];
  const pushes = ['b7 1', 'b7 2', 'b9 p'], back = (state: 'open' | 'merged', into = '') => ({ ...pull(9, state, 'p', into), base_ref: 'release' });
  for (const [branches, second, above] of [[{ release: 'a', b9: 'p' }, back('open'), []], [{ release: 'r' }, back('merged', 'r'), [commit('r', 9, 'ap')]]] as const) {
    const index = build({ branches: { main: 'm', ...branches }, pushes, pulls: [pull(7, 'merged', '2', 'm'), second], commits: [...above, commit('p', 8, 'a', '12'), ...merged] }, [session('one', '1')]);
    assert.deepEqual([folds(index), index.commitBySha.get(sha('m'))!.mergedSessions], [['2: 1<a'], ['claude:one']]);
  }
  // 2, the middle one of 1 - 2 - 3, became a pull request of its own, p, squashed as s. The rest was rebased onto that as 4 - 5.
  const split = build({ branches: { main: 's', b7: '5' }, pushes: ['b7 3', 'b8 p', 'b7 5'], pulls: [pull(7, 'open', '45'), pull(8, 'merged', 'p', 's')],
    commits: [commit('5', 9, '4', '3'), commit('4', 8, 's', '1'), commit('s', 7, 'a'), commit('p', 6, 'a', '2'), commit('3', 4, '2', '5'), commit('2', 3, '1', 'p'), commit('1', 2, 'a', '4'), commit('a', 1, '')] });
  assert.deepEqual(folds(split), ['4: 321<a']);
});

test('a branch name that is used again for other work brings no version to the pull request that had it', () => {
  // dev was amended from 1 to 2 and squashed as s by pull request 1. It began anew there, with 3, amended to 4.
  const again = build({ branches: { main: 's', dev: '4' }, pushes: ['dev 1', 'dev 2', 'dev 3', 'dev 4'], pulls: [{ ...pull(1, 'merged', '2', 's'), head_ref: 'dev' }],
    commits: [commit('4', 9, 's', '3'), commit('3', 8, 's', '4'), commit('s', 7, 'a'), commit('2', 3, 'a', '1'), commit('1', 2, 'a', '2'), commit('a', 1, '')] }, [session('one', '1'), session('two', '3')]);
  assert.deepEqual([folds(again), again.commitBySha.get(sha('s'))!.mergedSessions], [['2: 1<a', '4: 3<s'], ['claude:one']]);
  // Pull request 1 of a bot was closed, and 2 opened from the same name later.
  const closed = build({ branches: { main: 'b', bot: '4' }, pushes: ['bot 1', 'bot 2', 'bot 3', 'bot 4'], pulls: [{ ...pull(2, 'open', '4'), head_ref: 'bot' }, { ...pull(1, 'closed', '2'), head_ref: 'bot' }],
    commits: [commit('4', 9, 'b', '3'), commit('b', 8, 'a'), commit('3', 7, 'a', '4'), commit('2', 3, 'a', '1'), commit('1', 2, 'a', '2'), commit('a', 1, '')] });
  assert.equal(folds(closed).filter(each => each.startsWith('4: 3<')).length, 1);
});

test('branches merged by hand keep one fold each, also where what they were merged into has a pull request', () => {
  // x was rebased from 1 to 2 and y from 3 to 4, each onto develop, and merged there as m and n. Pull request 9 releases develop.
  const commits = [commit('n', 12, 'm4'), commit('4', 11, 'm', '3'), commit('m', 9, 'd2'), commit('2', 8, 'd', '1'), commit('d', 7, 'c'), commit('3', 4, 'c', '4'), commit('1', 3, 'c', '2'), commit('c', 2, 'a'), commit('a', 1, '')];
  const release = { ...pull(9, 'open', 'c12d34mn'), head_ref: 'develop', head_sha: sha('n'), commits: ['c', 'd', '2', 'm', '4', 'n'].map(sha) };
  for (const pulls of [[], [release]]) {
    const index = build({ branches: { main: 'a', develop: 'n' }, pushes: ['x 1', 'x 2', 'y 3', 'y 4'], pulls, commits });
    assert.deepEqual([folds(index), [...index.folds.values()].map(fold => fold.pushed)], [['2: 1<c', '4: 3<c'], [false, false]]);
  }
});

test('a stack keeps the sessions of each branch with it when the lower one is reworded, rebased or has the only pull request', () => {
  // b1 was reworded from 1 to 2, which nothing but the push tells, and b2 put on it: 3 became 4. s and t are the squashes.
  const reworded = build({ branches: { main: 't' }, pushes: ['b1 1', 'b2 3', 'b1 2', 'b2 4'], pulls: [pull(1, 'merged', '2', 's'), pull(2, 'merged', '4', 't')],
    commits: [commit('t', 9, 's'), commit('s', 8, 'a'), commit('4', 7, '2', '3'), commit('2', 6, 'a'), commit('3', 3, '1', '4'), commit('1', 2, 'a'), commit('a', 1, '')] }, [session('lower', '1'), session('upper', '3')]);
  assert.deepEqual([folds(reworded), ['s', 't'].map(name => reworded.commitBySha.get(sha(name))!.mergedSessions)], [['2: 1<a', '4: 3<1'], [['claude:lower'], ['claude:upper']]]);
  // b1 was amended from 1 to 2 and rebased as 5. b2, still on 2 and without a pull request, was amended from 3 to 4.
  const above = build({ branches: { main: 'b', b1: '5', b2: '4' }, pushes: ['b1 1', 'b1 2', 'b2 3', 'b1 5', 'b2 4'], pulls: [pull(1, 'open', '5')],
    commits: [commit('4', 9, '2', '3'), commit('5', 8, 'b', '12'), commit('b', 7, 'a'), commit('3', 4, '2', '4'), commit('2', 3, 'a', '15'), commit('1', 2, 'a', '25'), commit('a', 1, '')] });
  assert.deepEqual([folds(above), above.folds.get(sha('4'))!.pushed], [['4: 3<2', '5: 1<a'], true]);
});

test('a pull request merged by rebase takes nothing of those merged before it', () => {
  // 3 and 4 were merged by rebase as c and d. 5 - u - v - 6 had main merged in after each, and became e - f.
  const index = build({ branches: { main: 'f' }, pulls: [pull(3, 'merged', '3', 'c'), pull(4, 'merged', '4', 'd'), { ...pull(5, 'merged', '5uv6', 'f') }],
    commits: [commit('f', 14, 'e', '6'), commit('e', 13, 'd', '5'), commit('6', 12, 'v', 'f'), commit('v', 11, 'ud'), commit('d', 10, 'c', '4'), commit('u', 9, '5c'), commit('c', 8, 'a', '3'), commit('5', 4, 'a', 'e'), commit('4', 3, 'a', 'd'), commit('3', 2, 'a', 'c'), commit('a', 1, '')] },
  [session('three', '3'), session('four', '4')]);
  assert.deepEqual(['c: 3<a', 'd: 4<a'].map(each => folds(index).includes(each)), [true, true]);
  assert.deepEqual(['c', 'd'].map(name => index.commitBySha.get(sha(name))!.mergedSessions), [['claude:three'], ['claude:four']]);
});

test('a pull request that was merged into a branch before its rebase cuts no version in two', () => {
  // 7 - 8, made on 1, went into topic by a rebase as 2 - 3. Then 1 - 2 - 3 was rebased onto b as 4 - 5 - 6.
  const rebased = build({ branches: { main: 'b', topic: '6' }, pulls: [{ ...pull(5, 'merged', '78', '3'), base_ref: 'topic' }],
    commits: [commit('6', 12, '5', '38'), commit('5', 11, '4', '27'), commit('4', 10, 'b', '1'), commit('b', 9, 'a'), commit('3', 7, '2', '68'), commit('2', 6, '1', '57'), commit('8', 4, '7', '36'), commit('7', 3, '1', '25'), commit('1', 2, 'a', '4'), commit('a', 1, '')] });
  assert.deepEqual(folds(rebased), ['4: 321<a 87<1']);
  // It went in by a merge commit, m, that began the branch: the rebase made copies of 7 and 8 too, and the fold is under the first.
  const merged = build({ branches: { main: 'b', topic: '6' }, pushes: ['topic m', 'topic 3', 'topic 6'], pulls: [{ ...pull(5, 'merged', '78', 'm'), base_ref: 'topic' }],
    commits: [commit('6', 12, '5', '3'), commit('5', 11, '4', '8'), commit('4', 10, 'b', '7'), commit('b', 9, 'a'), commit('3', 7, 'm', '6'), commit('m', 6, 'a8'), commit('8', 4, '7', '5'), commit('7', 3, 'a', '4'), commit('a', 1, '')] }, [session('seven', '7')]);
  assert.deepEqual([folds(merged), merged.commitBySha.get(sha('4'))!.earlierSessions], [['4: 3m87<a'], ['claude:seven']]);
});

test('the session of a commit no other stands for is named by the commit its fold is under', () => {
  // 1 - 2 - 3 became 4 - 5, and 2 has no copy.
  const commits = [commit('5', 9, '4', '3'), commit('4', 8, 'b', '1'), commit('b', 7, 'a'), commit('3', 4, '2', '5'), commit('2', 3, '1'), commit('1', 2, 'a', '4'), commit('a', 1, '')];
  const index = build({ branches: { main: 'b', topic: '5' }, commits }, [session('two', '2')]);
  const row = (name: string) => index.commitBySha.get(sha(name))!;
  assert.deepEqual([names(index.folds.get(sha('4'))!.rest), row('4').earlierSessions, row('5').earlierSessions], ['2', ['claude:two'], undefined]);
  assert.deepEqual([names(anchoredEarlier(index, row('4'))), names(anchoredEarlier(index, row('5')))], ['2', '']);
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

test('while a push is read no fold moves and no commit of a live branch is folded', () => {
  // 1 was rebased as 3, which another branch still has, and again as 5. While a push of 6 on 5 is read, the fold stays.
  const twice: Given = { branches: { main: 'c', topic: '5', stacked: '4' },
    commits: [commit('5', 12, 'c', '13'), commit('c', 11, 'b'), commit('4', 9, '3'), commit('3', 8, 'b', '15'), commit('b', 7, 'a'), commit('1', 2, 'a', '35'), commit('a', 1, '')] };
  const before = build(twice), unread = build({ ...twice, branches: { ...twice.branches, topic: '6' }, complete: false }, [], before.before);
  assert.deepEqual([folds(before), folds(unread), rows(unread)], [['5: 1<a'], ['5: 1<a'], rows(before)]);
  assert.deepEqual(folds(build({ ...twice, branches: { ...twice.branches, topic: '6' }, commits: [commit('6', 14, '5'), ...twice.commits] }, [], unread.before)), ['5: 1<a']);
  // 1 - 2 was amended to 3 - 4. The pull request already lists 5, which is not read yet.
  const grown: Given = { branches: { main: 'a', b7: '4' }, pushes: ['b7 2', 'b7 4'], pulls: [pull(7, 'open', '34')],
    commits: [commit('4', 7, '3', '2'), commit('3', 6, 'a'), commit('2', 3, '1', '4'), commit('1', 2, 'a'), commit('a', 1, '')] };
  const known7 = build(grown), more: Given = { ...grown, branches: { main: 'a', b7: '5' }, pushes: [...grown.pushes!, 'b7 5'], pulls: [pull(7, 'open', '345')], complete: false };
  assert.deepEqual([folds(known7), folds(build(more, [], known7.before))], [['4: 21<a'], ['4: 21<a']]);
  // 3 on 2 was dropped by a force-push. While a push on 2 is read, 1 and 2 belong to a branch still.
  const live: Given = { branches: { main: 'a', live: '2', other: '4' }, pushes: ['live 2', 'other 3', 'other 4'],
    commits: [commit('4', 7, 'a'), commit('3', 5, '2'), commit('2', 3, '1'), commit('1', 2, 'a'), commit('a', 1, '')] };
  const known = build(live), reading = build({ ...live, branches: { ...live.branches, live: '5' }, complete: false }, [], known.before);
  assert.deepEqual([folds(known), folds(reading), rows(reading)], [['4: 3<2'], ['4: 3<2'], '421a']);
  // The newest commit of the push is read before the one under it: what lies below is not known yet either.
  const half = build({ ...live, branches: { ...live.branches, live: '6' }, commits: [commit('6', 10, '5'), ...live.commits], complete: false }, [], known.before);
  assert.deepEqual([folds(half), rows(half)], [['4: 3<2'], '6421a']);
});

test('the line of an open fold goes down to the commit its oldest version started from, right of all it passes', () => {
  const given: Given = { branches: { main: 'c', topic: '4', side: '9' }, commits: [commit('9', 10, 'a'), ...REBASED.commits.filter(each => each.sha[0] !== 'c'), commit('c', 7, 'b')] };
  const index = build(given);
  const { rows: laid } = layoutGitGraph(index.listed, sha('c'));
  const row = (name: string) => laid.findIndex(each => each.node.sha === sha(name));
  const closed = foldLanes(laid, index.folds, new Set()), open = foldLanes(laid, index.folds, new Set([sha('3')]));
  assert.equal(closed.rows.every(each => each.lines.length === 0), true);
  assert.equal(closed.lanes, open.lanes, 'opening a fold changes no lane');
  assert.deepEqual(closed.rows.map(each => each.used), laid.map(rowLanes), 'a closed fold moves no text: its dot stands in the room before the words');
  assert.equal(open.rows[row('3')].used, closed.rows[row('3')].used, 'and neither its line nor its commit moves when it opens');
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
