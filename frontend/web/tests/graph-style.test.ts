import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { layoutGitGraph, rowLanes } from '../src/anchoredGraph';
import { GRAPH_STYLE, laneColor, laneX, lanesWidth } from '../src/anchoredGraphStyle';
import { splitLimits } from '../src/panes';

// SVG geometry and the divider are computed in code, so their numbers are written out there. Here they are held to the
// design system's tokens: a new version of the tokens that moves one fails until the code follows.
const tokens = readFileSync('design-system/tokens.css', 'utf8');
function pixels(name: string): number {
  const value = tokens.match(new RegExp(`\\s${name}:\\s*([^;]+);`))?.[1].trim();
  assert.ok(value, `${name} is a token`);
  const inner = value.match(/^var\((--[a-z0-9-]+)\)$/)?.[1];
  return inner ? pixels(inner) : Number(value.replace(/px$/, ''));
}
const { node, arrow } = GRAPH_STYLE;
assert.equal(GRAPH_STYLE.lane, pixels('--graph-lane-width'));
assert.equal(GRAPH_STYLE.nodeY, pixels('--graph-node-offset-y'));
assert.equal(GRAPH_STYLE.near.pitch, pixels('--graph-lane-min-width'));
assert.equal(GRAPH_STYLE.maxWidth, pixels('--graph-lanes-max-width'));
assert.equal(node.radius * 2, pixels('--graph-node-commit-size'));
assert.equal(node.radius * 2, pixels('--graph-node-pending-size'));
assert.equal(node.mergeRadius * 2, pixels('--graph-node-merge-size'));
assert.equal(node.mergeRing, pixels('--graph-node-merge-ring-width'));
assert.equal(node.mergeDot * 2, pixels('--graph-node-merge-dot-size'));
assert.equal(node.ringOffset, pixels('--graph-ring-offset'));
assert.equal(node.squashRadius * 2, pixels('--graph-node-squash-size'));
assert.equal(node.oldRadius * 2, pixels('--graph-node-old-size'));
assert.equal(node.openRadius * 2, pixels('--graph-node-open-size'));
assert.equal(node.crossReach * 2, pixels('--graph-node-closed-size'));
assert.deepEqual([arrow.length, arrow.half * 2, arrow.gap], ['length', 'width', 'gap'].map(name => pixels(`--graph-arrow-${name}`)));
assert.equal(GRAPH_STYLE.foldY, pixels('--graph-fold-node-offset-y'));
const wide = 1180;
assert.equal(splitLimits(wide).min, Math.ceil((pixels('--graph-column-min-width') / wide) * 100));
assert.equal(splitLimits(wide).max, Math.floor(((wide - pixels('--layout-pane-min-width') - 1) / wide) * 100));

// Every lane has a color of the design system, the default branch its own.
assert.equal(laneColor(0), 'var(--lane-main)');
for (let lane = 0; lane < 20; lane++) assert.match(tokens, new RegExp(`\\s${laneColor(lane).slice(4, -1)}:`), `lane ${lane}`);
assert.notEqual(laneColor(1), laneColor(2));
// A few lanes stand one lane width apart. More than fit stand closer together instead of pushing the text away, but the
// first ones, the only ones most rows use, never closer than the eye can tell apart.
const { lane: full, maxWidth, near } = GRAPH_STYLE;
for (let lane = 0; lane < 5; lane++) assert.equal(laneX(lane, 5), (lane + 1) * full);
for (let lanes = 1; lanes <= 60; lanes++) {
  const stands = Array.from({ length: lanes }, (_, lane) => laneX(lane, lanes));
  const gaps = stands.map((x, lane) => x - (stands[lane - 1] ?? 0));
  assert.ok(gaps.every((gap, lane) => gap > 0 && gap <= full && (lane >= near.lanes || gap >= near.pitch)), `${lanes} lanes: ${gaps}`);
  assert.ok(stands[lanes - 1] <= maxWidth + 1e-9, `${lanes} lanes end at ${stands[lanes - 1]}`);
}
// The line of an open fold stands past the last lane where it must, and moves none of the others.
assert.equal(laneX(5, 5), laneX(4, 5) + near.pitch);
assert.equal(laneX(12, 10), laneX(9, 10) + 3 * near.pitch);
// A row's text starts beside the lanes the row draws, however many the busiest stretch of the history has.
assert.equal(lanesWidth(2, 3), 3 * full);
assert.equal(lanesWidth(4, 28), 5 * near.pitch);
assert.equal(lanesWidth(28, 28), maxWidth + near.pitch);
const { rows, laneCount } = layoutGitGraph([
  { sha: 'd', parents: ['a'], at: '2026-12-22T04:00:00Z' }, { sha: 'c', parents: ['b'], at: '2026-12-22T03:00:00Z' },
  { sha: 'b', parents: ['a'], at: '2026-12-22T02:00:00Z' }, { sha: 'a', parents: [], at: '2026-12-22T01:00:00Z' },
], 'c');
assert.equal(laneCount, 2);
assert.deepEqual(rows.map(row => row.node.sha + rowLanes(row)), ['d2', 'c2', 'b2', 'a2']);
const alone = layoutGitGraph([{ sha: 'f', parents: ['e'], at: '2026-12-22T02:00:00Z' }, { sha: 'e', parents: [], at: '2026-12-22T01:00:00Z' }], 'f');
assert.deepEqual(alone.rows.map(rowLanes), [1, 1]);
console.log('graph style: the numbers in the code are the design system\'s');
