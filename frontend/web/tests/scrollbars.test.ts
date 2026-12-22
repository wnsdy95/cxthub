import assert from 'node:assert/strict';
import { amount, thumbPlace } from '../src/scrollbars';

// The thumb is as long however long the content is, so its place alone says how far down the reader is.
const size = { inset: 2, length: 48 };
assert.equal(thumbPlace(0, 1000, 500, size), 2, 'at the start it stands at the inset');
assert.equal(thumbPlace(1000, 1000, 500, size), 500 - 48 - 2, 'and at the end as far from the other corner');
assert.equal(thumbPlace(500, 1000, 500, size), 2 + (500 - 48 - 4) / 2);
assert.equal(thumbPlace(-80, 1000, 500, size), 2, 'pulled past the start, as Safari allows, it stays');
assert.equal(thumbPlace(1080, 1000, 500, size), 450);
assert.equal(thumbPlace(0, 0, 500, size), 2, 'content that fits');

// A time is the same number however the style sheet writes it: the build shortens it to seconds.
assert.deepEqual(['800ms', ' 800ms', '.8s', '0.8s ', '1s', '1.5s'].map(amount), [800, 800, 800, 800, 1000, 1500]);
assert.deepEqual(['0s', '0ms', '', 'auto'].map(amount), [0, 0, 0, 0]);
assert.deepEqual(['4px', '-2px', '10', '1.5rem'].map(amount), [4, -2, 10, 1.5], 'only times are converted');
console.log('scrollbars: ok');
