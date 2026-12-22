import assert from 'node:assert/strict';
import { thumbPlace } from '../src/scrollbars';

// The thumb is as long however long the content is, so its place alone says how far down the reader is.
const size = { inset: 2, length: 48 };
assert.equal(thumbPlace(0, 1000, 500, size), 2, 'at the start it stands at the inset');
assert.equal(thumbPlace(1000, 1000, 500, size), 500 - 48 - 2, 'and at the end as far from the other corner');
assert.equal(thumbPlace(500, 1000, 500, size), 2 + (500 - 48 - 4) / 2);
assert.equal(thumbPlace(-80, 1000, 500, size), 2, 'pulled past the start, as Safari allows, it stays');
assert.equal(thumbPlace(1080, 1000, 500, size), 450);
assert.equal(thumbPlace(0, 0, 500, size), 2, 'content that fits');
console.log('scrollbars: ok');
