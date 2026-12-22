import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { GRAPH_STYLE, laneColor, lanePitch } from '../src/anchoredGraphStyle';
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
const { node, squashMark } = GRAPH_STYLE;
assert.equal(GRAPH_STYLE.lane, pixels('--graph-lane-width'));
assert.equal(GRAPH_STYLE.nodeY, pixels('--graph-node-offset-y'));
assert.equal(node.radius * 2, pixels('--graph-node-commit-size'));
assert.equal(node.radius * 2, pixels('--graph-node-pending-size'));
assert.equal(node.mergeRadius * 2, pixels('--graph-node-merge-size'));
assert.equal(node.mergeRing, pixels('--graph-node-merge-ring-width'));
assert.equal(node.mergeDot * 2, pixels('--graph-node-merge-dot-size'));
assert.equal(node.ringOffset, pixels('--graph-ring-offset'));
assert.equal(squashMark.size * 2, pixels('--graph-squash-mark-size'));
assert.equal(squashMark.offset, pixels('--graph-squash-mark-offset'));
const wide = 1180;
assert.equal(splitLimits(wide).min, Math.ceil((pixels('--graph-column-min-width') / wide) * 100));
assert.equal(splitLimits(wide).max, Math.floor(((wide - pixels('--layout-pane-min-width') - 1) / wide) * 100));

// Every lane has a color of the design system, the default branch its own.
assert.equal(laneColor(0), 'var(--lane-main)');
for (let lane = 0; lane < 20; lane++) assert.match(tokens, new RegExp(`\\s${laneColor(lane).slice(4, -1)}:`), `lane ${lane}`);
assert.notEqual(laneColor(1), laneColor(2));
// More lanes than fit stand closer together instead of pushing the text away.
assert.equal(lanePitch(3), GRAPH_STYLE.lane);
assert.ok(lanePitch(30) * 30 <= GRAPH_STYLE.maxWidth);
console.log('graph style: the numbers in the code are the design system\'s');
