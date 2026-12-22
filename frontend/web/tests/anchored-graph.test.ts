import assert from 'node:assert/strict';
import { test } from 'node:test';
import { commitsNotOn, layoutGitGraph, orderGitNodes, type GitNode } from '../src/anchoredGraph';

const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;
const node = (sha: string, minute: number, ...parents: string[]): GitNode => ({ sha, parents, at: at(minute) });

// main: a - b - d - m (merge of f2), feature: b - f1 - f2, topic: d - t1 (not merged)
const history = [node('a', 1), node('b', 2, 'a'), node('f1', 3, 'b'), node('d', 4, 'b'), node('f2', 5, 'f1'), node('m', 6, 'd', 'f2'), node('t1', 7, 'd')];
const byId = new Map(history.map(entry => [entry.sha, entry]));

test('commits are ordered children first, the newest ready commit first', () => {
  assert.deepEqual(orderGitNodes(history).map(entry => entry.sha), ['t1', 'm', 'f2', 'd', 'f1', 'b', 'a']);
  // A child whose clock is behind its parent still comes before it.
  assert.deepEqual(orderGitNodes([node('parent', 9), node('child', 1, 'parent')]).map(entry => entry.sha), ['child', 'parent']);
  assert.deepEqual(orderGitNodes([]), []);
});

test('lanes follow first parents, open for a merged line and close where lines meet', () => {
  const { rows, laneCount } = layoutGitGraph(history, 'm');
  assert.equal(laneCount, 3);
  const shape = Object.fromEntries(rows.map(row => [row.node.sha, [row.lane, row.mergesIn, row.branchesOut, row.cut]]));
  assert.deepEqual(shape, {
    t1: [1, [], [], false],
    m: [0, [], [2], false],
    f2: [2, [], [], false],
    d: [0, [1], [], false],
    f1: [2, [], [], false],
    b: [0, [2], [], false],
    a: [0, [], [], false],
  });
  assert.deepEqual(rows[0].incoming, ['m'], 'the pinned line holds the first lane before its commit is reached');
  assert.deepEqual(rows.at(-1)!.outgoing, [], 'the root ends its lane');
});

test('a parent outside the window is not drawn and the row says history goes on', () => {
  const window = history.filter(entry => !['a', 'b'].includes(entry.sha));
  const { rows } = layoutGitGraph(window);
  assert.deepEqual(rows.filter(row => row.cut).map(row => row.node.sha), ['d', 'f1']);
  assert.deepEqual(rows.find(row => row.node.sha === 'd')!.outgoing.filter(Boolean), ['f1'], 'no lane waits for a commit that will not come');
});

test('a branch holds the commits its base does not have yet', () => {
  assert.deepEqual(commitsNotOn(byId, 't1', 'm'), { shas: ['t1'], complete: true });
  assert.deepEqual(commitsNotOn(byId, 'f2', 'd'), { shas: ['f2', 'f1'], complete: true });
  assert.deepEqual(commitsNotOn(byId, 'f2', 'm'), { shas: [], complete: true }, 'a merged branch holds nothing of its own');
  assert.deepEqual(commitsNotOn(byId, 'm', 'm'), { shas: [], complete: true });
  assert.deepEqual(commitsNotOn(byId, 'unknown', 'm'), { shas: [], complete: false });
  assert.deepEqual(commitsNotOn(byId, 't1', 'unknown'), { shas: [], complete: false });
  // The window ends before the place where the branch left its base.
  const window = new Map(history.filter(entry => !['a', 'b'].includes(entry.sha)).map(entry => [entry.sha, entry]));
  assert.deepEqual(commitsNotOn(window, 'f2', 'd'), { shas: ['f2', 'f1'], complete: false });
});

test('a squash merge is drawn as a merge: the branch meets the commit it became on a solid line and ends there', () => {
  // main: a - s (pull request of f1 - f2, merged by squash as s); the branch keeps f2 as its newest commit.
  const squashed = [node('a', 1), node('f1', 2, 'a'), node('f2', 3, 'f1'), { ...node('s', 4, 'a'), mergedFrom: ['f2'] }];
  const { rows, laneCount } = layoutGitGraph(squashed, 's');
  assert.equal(laneCount, 2);
  const shape = Object.fromEntries(rows.map(row => [row.node.sha, { lane: row.lane, out: row.branchesOut, merged: row.mergedOut, soft: row.softOut, merges: row.mergesIn }]));
  assert.deepEqual(shape, {
    s: { lane: 0, out: [1], merged: [1], soft: [], merges: [] },
    f2: { lane: 1, out: [], merged: [], soft: [], merges: [] },
    f1: { lane: 1, out: [], merged: [], soft: [], merges: [] },
    a: { lane: 0, out: [], merged: [], soft: [], merges: [1] },
  });
  const [s, f2] = rows;
  assert.deepEqual(s.incoming, ['s'], 'nothing of the branch is drawn above the commit it became');
  assert.deepEqual(s.outgoingSoft, [false, false], 'the line from the squash commit down to the branch is solid');
  assert.deepEqual(f2.incoming, ['a', 'f2']);
  assert.equal(rows.some(row => row.cut || row.incomingSoft.some(Boolean)), false);
  const byId = new Map(squashed.map(entry => [entry.sha, entry]));
  assert.deepEqual(commitsNotOn(byId, 'f2', 's'), { shas: ['f2', 'f1'], complete: true }, 'Git reachability ignores the squash: the branch is not reachable from main');
});

test('a rebase merge is drawn the same way: the copied commits on main, the branch meeting the last of them', () => {
  // main: a - b1' - b2' (pull request of b1 - b2, merged by rebase; b2' is what it was merged as).
  const history = [node('a', 1), node('b1', 2, 'a'), node('b2', 3, 'b1'), node('c1', 4, 'a'), { ...node('c2', 5, 'c1'), mergedFrom: ['b2'] }];
  const { rows } = layoutGitGraph(history, 'c2');
  const shape = Object.fromEntries(rows.map(row => [row.node.sha, [row.lane, row.mergedOut, row.mergesIn]]));
  assert.deepEqual(shape, { c2: [0, [1], []], c1: [0, [], []], b2: [1, [], []], b1: [1, [], []], a: [0, [], [1]] });
  assert.deepEqual(rows[0].incoming, ['c2'], 'the branch does not go on above the merge');
});

test('a branch that merged main into itself before it was squashed meets main twice, and its lane ends at the squash', () => {
  // main: a - m1 - s; the branch: a - f1 - fm (merge of m1) ; the pull request was squashed as s.
  const history = [node('a', 1), node('f1', 2, 'a'), node('m1', 3, 'a'), node('fm', 4, 'f1', 'm1'), { ...node('s', 5, 'm1'), mergedFrom: ['fm'] }];
  const { rows } = layoutGitGraph(history, 's');
  const shape = Object.fromEntries(rows.map(row => [row.node.sha, [row.lane, row.branchesOut, row.mergedOut, row.mergesIn]]));
  assert.deepEqual(shape, {
    s: [0, [1], [1], []],
    fm: [1, [0], [], []],
    m1: [0, [], [], []],
    f1: [1, [], [], []],
    a: [0, [], [], [1]],
  }, 'the branch reaches main\'s lane at m1 by its own merge, and ends at s by the squash');
  assert.deepEqual(rows[0].incoming, ['s']);
});

test('an open branch keeps its lane up to its newest commit', () => {
  const history = [node('a', 1), node('t1', 2, 'a'), node('t2', 3, 't1'), node('b', 4, 'a')];
  const { rows } = layoutGitGraph(history, 'b');
  const shape = Object.fromEntries(rows.map(row => [row.node.sha, [row.lane, row.mergesIn, row.mergedOut]]));
  assert.deepEqual(shape, { b: [0, [], []], t2: [1, [], []], t1: [1, [], []], a: [0, [1], []] });
  assert.deepEqual(rows[1].incoming, ['a'], 'the open branch begins at its newest commit');
});

test('a rebased branch keeps its earlier version on a lane that ends at the copy on a dotted line', () => {
  // The branch was a - e1 - e2; it was rebased onto b as b - r1 - r2. r2 joined e2, the newest earlier commit.
  const history = [node('a', 1), node('e1', 2, 'a'), node('e2', 3, 'e1'), node('b', 4, 'a'), node('r1', 5, 'b'), { ...node('r2', 6, 'r1'), joined: ['e2'] }];
  const { rows } = layoutGitGraph(history, 'b');
  const shape = Object.fromEntries(rows.map(row => [row.node.sha, [row.lane, row.softOut, row.mergedOut]]));
  assert.deepEqual(shape, { r2: [1, [2], []], r1: [1, [], []], b: [0, [], []], e2: [2, [], []], e1: [2, [], []], a: [0, [], []] });
  assert.deepEqual(rows.find(row => row.node.sha === 'a')!.mergesIn, [2], 'the earlier version began at a');
  const r2 = rows[0];
  assert.deepEqual(r2.incoming, ['b'], 'nothing of the earlier version is drawn above its copy');
  assert.equal(r2.outgoingSoft[2], true, 'the earlier lane leaves the copy dotted');
  const e2 = rows.find(row => row.node.sha === 'e2')!;
  assert.equal(e2.incomingSoft[2], true);
  assert.equal(e2.outgoingSoft[2], false, 'below the newest earlier commit its own history is solid');
  const byId = new Map(history.map(entry => [entry.sha, entry]));
  assert.deepEqual(commitsNotOn(byId, 'r2', 'b'), { shas: ['r2', 'r1'], complete: true }, 'reachability ignores the dotted line');
});

test('a cherry-picked commit is joined to its original on a dotted line, and both lanes go on', () => {
  // fix: a - p - q (still a branch); main: a - b - p' - c, p' cherry-picked from p.
  const history = [node('a', 1), node('p', 2, 'a'), node('b', 3, 'a'), node('q', 4, 'p'), { ...node('pc', 5, 'b'), joined: ['p'] }, node('c', 6, 'pc')];
  const { rows } = layoutGitGraph(history, 'c');
  const shape = Object.fromEntries(rows.map(row => [row.node.sha, [row.lane, row.softOut, row.mergesIn]]));
  assert.deepEqual(shape, { c: [0, [], []], pc: [0, [1], []], q: [2, [], []], b: [0, [], []], p: [2, [], [1]], a: [0, [], [2]] });
  const pc = rows.find(row => row.node.sha === 'pc')!;
  assert.deepEqual(pc.outgoing, ['b', 'p'], 'main goes on below the copy, and a dotted line leaves it for the original');
  assert.deepEqual(pc.outgoingSoft, [false, true]);
  const q = rows.find(row => row.node.sha === 'q')!;
  assert.deepEqual(q.outgoing, ['b', 'p', 'p'], 'the original\'s branch goes on above it, on a solid lane of its own');
  assert.deepEqual(q.outgoingSoft, [false, true, false]);
  const p = rows.find(row => row.node.sha === 'p')!;
  assert.deepEqual(p.mergesIn, [1], 'the dotted line ends at the original');
});

test('a merge that would close a loop is left out; a dotted join is dropped first', () => {
  // s was merged from f2, and joined x; x was made on top of s, so the join loops, but the merge does not.
  const history = [node('a', 1), node('f2', 2, 'a'), { ...node('s', 3, 'a'), mergedFrom: ['f2'], joined: ['x'] }, node('x', 4, 's')];
  const { rows } = layoutGitGraph(history, 's');
  assert.equal(rows.length, history.length);
  assert.equal(rows.some(row => row.softOut.length > 0), false, 'the looping join is left out');
  assert.deepEqual(rows.find(row => row.node.sha === 's')!.mergedOut.length, 1, 'the merge is still drawn');
  // A merge that itself loops leaves the plain graph.
  const looped = [node('a', 1), { ...node('s', 2, 'a'), mergedFrom: ['f2'] }, node('f2', 3, 's')];
  const plain = layoutGitGraph(looped);
  assert.equal(plain.rows.length, looped.length);
  assert.equal(plain.rows.some(row => row.mergedOut.length > 0), false);
});

test('a joined commit that a real line already reaches only adds a dotted curve', () => {
  // s joined f2 (a copy of it); c is a child of f2 above s: the lane to f2 is a line of its own, and stays solid.
  const history = [node('a', 1), node('f2', 2, 'a'), { ...node('s', 3, 'a'), joined: ['f2'] }, node('c', 4, 'f2')];
  const { rows } = layoutGitGraph(history, 's');
  const s = rows.find(row => row.node.sha === 's')!;
  assert.deepEqual(s.softOut, s.branchesOut);
  assert.equal(s.outgoingSoft[s.branchesOut[0]], false);
});

test('joins that would close a loop are left out and the graph is the plain one', () => {
  // s joined f2, but f2 was made on top of s: drawing the join would loop.
  const looped = [node('a', 1), { ...node('s', 2, 'a'), joined: ['f2'] }, node('f2', 3, 's')];
  const { rows } = layoutGitGraph(looped);
  assert.equal(rows.length, looped.length, 'no commit is lost');
  assert.equal(rows.some(row => row.softOut.length > 0 || row.incomingSoft.some(Boolean) || row.outgoingSoft.some(Boolean)), false);
  assert.deepEqual(rows.map(row => row.node.sha), ['f2', 's', 'a']);
});

test('a dotted lane turns solid where a merge commit below reaches the same commit by a real parent', () => {
  // s (newest, on main) joined f2; m, older, merged f2 for real: from m down the lane to f2 is a Git line.
  const history = [node('a', 1), node('f2', 2, 'a'), node('x', 3, 'a'), node('m', 4, 'x', 'f2'), { ...node('s', 5, 'a'), joined: ['f2'] }];
  const { rows } = layoutGitGraph(history, 's');
  const s = rows.find(row => row.node.sha === 's')!;
  const m = rows.find(row => row.node.sha === 'm')!;
  const lane = s.softOut[0];
  assert.equal(s.outgoingSoft[lane], true);
  assert.deepEqual(m.branchesOut, [lane], 'the merge commit reaches f2 on the same lane');
  assert.deepEqual(m.softOut, []);
  assert.equal(m.incomingSoft[lane], true, 'above the merge commit the lane is still the dotted join');
  assert.equal(m.outgoingSoft[lane], false, 'below it the lane is the merge commit\'s own line');
});

test('a joined commit never takes the lane of a commit whose parent is outside the window', () => {
  // s squashed f1 - f2, which were made after p; the window ends before p.
  const window = [node('f1', 2, 'z'), node('f2', 3, 'f1'), { ...node('s', 4, 'p'), joined: ['f2'] }];
  const { rows } = layoutGitGraph(window, 's');
  const s = rows.find(row => row.node.sha === 's')!;
  assert.equal(s.lane, 0);
  assert.equal(s.cut, true);
  assert.equal(s.outgoing[0] ?? null, null, 'main\'s lane ends, so the row draws that history goes on below');
  assert.deepEqual(s.softOut, s.branchesOut);
  assert.notEqual(s.softOut[0], 0, 'the dotted line leaves for a lane of its own');
  for (const sha of ['f2', 'f1']) assert.notEqual(rows.find(row => row.node.sha === sha)!.lane, 0, `${sha} is not drawn as main's own history`);
});

test('a merge whose first parent is outside the window keeps the merged line on a lane of its own', () => {
  // main: root - m (merge of f2), feature: root - f1 - f2; the window ends above root.
  const { rows } = layoutGitGraph([node('f1', 3, 'root'), node('f2', 5, 'f1'), node('m', 6, 'root', 'f2')], 'm');
  const shape = Object.fromEntries(rows.map(row => [row.node.sha, [row.lane, row.branchesOut, row.cut]]));
  assert.deepEqual(shape, {
    m: [0, [1], true],
    f2: [1, [], false],
    f1: [1, [], true],
  }, 'the merged commits do not take the line of main, which goes on below the window');
  assert.equal(rows[0].outgoing[0], null, 'main\'s lane ends at the merge, where its first parent is cut off');
  // Loaded down to the root, the same commits stay on the same lane.
  const whole = layoutGitGraph([node('root', 1), node('f1', 3, 'root'), node('f2', 5, 'f1'), node('m', 6, 'root', 'f2')], 'm');
  assert.deepEqual(whole.rows.map(row => [row.node.sha, row.lane]), [['m', 0], ['f2', 1], ['f1', 1], ['root', 0]]);
});

test('below the place where main goes on past the window, no other commit takes main\'s lane', () => {
  // main: root - m (merge of f2), feature: root - f1 - f2, and d, a branch from root not merged yet; the window ends above root.
  const window = [node('f1', 3, 'root'), node('f2', 4, 'f1'), node('d', 5, 'root'), node('m', 6, 'root', 'f2')];
  const { rows } = layoutGitGraph(window, 'm');
  const shape = Object.fromEntries(rows.map(row => [row.node.sha, [row.lane, row.branchesOut, row.cut]]));
  assert.deepEqual(shape, {
    m: [0, [1], true],
    d: [2, [], true],
    f2: [1, [], false],
    f1: [1, [], true],
  }, 'the unmerged branch is not drawn as main\'s history');
  for (const row of rows.slice(1)) assert.equal(row.incoming[0] ?? null, null, `nothing is drawn on main's lane at ${row.node.sha}`);
  // Loaded down to the root, every commit keeps its lane.
  const whole = layoutGitGraph([node('root', 1), ...window], 'm');
  assert.deepEqual(whole.rows.map(row => [row.node.sha, row.lane]), [['m', 0], ['d', 2], ['f2', 1], ['f1', 1], ['root', 0]]);
  // Without a pinned line, a lane that ends is free again.
  assert.equal(layoutGitGraph(window).rows.find(row => row.node.sha === 'd')!.lane, 0);
});
