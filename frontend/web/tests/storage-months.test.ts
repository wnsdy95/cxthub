import assert from 'node:assert/strict';
import { storageMonths } from '../src/storageMonths';

const now = new Date('2027-02-28T23:30:00Z');

// From the month the server began to measure in to this one, the newest first, also over the end of a year.
assert.deepEqual(storageMonths('2026-11-30T23:59:59Z', '2027-02', now), ['2027-02', '2027-01', '2026-12', '2026-11']);
assert.deepEqual(storageMonths('2027-02-01T00:00:00Z', '2027-02', now), ['2027-02']);
// A server that does not say since when: a year.
const year = storageMonths(null, '2027-02', now);
assert.equal(year.length, 12);
assert.equal(year.at(-1), '2026-03');
// The month that is shown is always in the list, or the field would show another one than the page.
assert.deepEqual(storageMonths('2027-01-05T00:00:00Z', '2027-03', now), ['2027-03', '2027-02', '2027-01']);
// The list ends, however long the server has measured.
assert.equal(storageMonths('2001-01-01T00:00:00Z', '2027-02', now).length, 60);
