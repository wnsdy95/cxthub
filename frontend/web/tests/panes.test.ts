import assert from 'node:assert/strict';
import { SPLIT_DEFAULT, clampShare, clampSplit, onPixel, splitAfterKey, splitFromStored, splitLimits } from '../src/panes';

const width = 1180;
const { min, max } = splitLimits(width);
assert.ok(min < SPLIT_DEFAULT && SPLIT_DEFAULT < max);
assert.equal(clampSplit(0, width), min);
assert.equal(clampSplit(100, width), max);
// The keys of a window splitter: arrows by a little, with Shift by more, the ends, and Enter back to the usual place.
assert.equal(splitAfterKey('ArrowLeft', false, 50, width), 48);
assert.equal(splitAfterKey('ArrowRight', false, 50, width), 52);
assert.equal(splitAfterKey('ArrowLeft', true, 50, width), 40);
assert.equal(splitAfterKey('ArrowRight', true, max - 1, width), max, 'never past the end');
assert.equal(splitAfterKey('Home', false, 50, width), min);
assert.equal(splitAfterKey('End', false, 50, width), max);
assert.equal(splitAfterKey('Enter', false, max, width), SPLIT_DEFAULT);
assert.equal(splitAfterKey('Tab', false, 50, width), undefined);
// Too little room for both, or a width not measured yet: one place, never an upside-down range.
for (const small of [0, 300, 700]) { const limits = splitLimits(small); assert.ok(limits.min <= limits.max && limits.max <= 100, String(small)); }
// What is stored is a share of the width; anything else is the usual place.
assert.equal(splitFromStored('38'), 38);
for (const bad of [null, '', ' ', 'abc', '-1', '101', 'NaN']) assert.equal(splitFromStored(bad), SPLIT_DEFAULT, String(bad));
console.log('panes: the divider stays inside its limits and follows the keys');

// The pointer moves the line by whole pixels, the reader is told whole percent, and neither leaves the limits.
assert.equal(clampShare(50.4, width), 50.4);
assert.equal(clampShare(-5, width), min);
assert.ok(Math.abs((onPixel(47.123, 1373) / 100) * 1373 - Math.round((47.123 / 100) * 1373)) < 1e-9, 'on a whole pixel');
assert.equal(onPixel(47, 0), 47, 'before the width is known');
