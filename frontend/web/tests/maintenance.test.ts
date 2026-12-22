import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { endText } from '../src/components/Maintenance';
import { countdown, isHealthy, isServerAnswer, isServerError, nextCheck, outageAt, plannedWindows, windowAt } from '../src/maintenance';

const at = (text: string) => Date.parse(text);
const file = { windows: [{ start: '2031-01-02T13:00:00Z', end: '2031-01-02T13:30:00Z' }] };
const windows = plannedWindows(file);
const MINUTE = 60_000;

test('the published file holds only windows that can be read', () => {
  const published = JSON.parse(readFileSync('public/maintenance.json', 'utf8')) as { windows: unknown[] };
  assert.ok(Array.isArray(published.windows));
  assert.equal(plannedWindows(published).length, published.windows.length);
});

test('what is not a window is left out', () => {
  assert.deepEqual(windows, [{ start: at('2031-01-02T13:00:00Z'), end: at('2031-01-02T13:30:00Z') }]);
  const one = (start: unknown, end: unknown) => plannedWindows({ windows: [{ start, end }] }).length;
  assert.equal(one('2031-01-02T13:30:00Z', '2031-01-02T13:00:00Z'), 0, 'an end before its start');
  assert.equal(one('2031-01-02T13:00:00Z', '2031-01-04T13:00:00Z'), 0, 'more than a day');
  assert.equal(one('2031-01-02T13:00:00', '2031-01-02T13:30:00'), 0, 'no zone');
  assert.equal(one('2031-01-02T13:00:00+09:00', '2031-01-02T13:30:00+09:00'), 0, 'not UTC');
  assert.equal(one('2031-13-02T13:00:00Z', '2031-13-02T13:30:00Z'), 0, 'no such month');
  for (const wrong of [undefined, null, '<!doctype html>', [], {}, { windows: 'soon' }, { windows: [null, 1, {}] }]) assert.deepEqual(plannedWindows(wrong), []);
});

test('an outage is planned with time left, planned and late, or not planned', () => {
  const kind = (text: string) => outageAt(windows, at(text)).kind;
  assert.equal(kind('2031-01-02T12:49:59Z'), 'unplanned');
  assert.equal(kind('2031-01-02T12:50:00Z'), 'planned', 'stopped a little early');
  assert.deepEqual(outageAt(windows, at('2031-01-02T13:10:00Z')), { kind: 'planned', end: windows[0].end, left: 20 * MINUTE });
  assert.equal(kind('2031-01-02T13:29:59Z'), 'planned');
  assert.equal(kind('2031-01-02T13:30:00Z'), 'late');
  assert.equal(kind('2031-01-02T19:29:59Z'), 'late');
  assert.equal(kind('2031-01-02T19:30:00Z'), 'unplanned', 'a file nobody cleared');
  assert.equal(outageAt([], at('2031-01-02T13:10:00Z')).kind, 'unplanned');
});

test('of several windows the one that is on counts, before one that ended', () => {
  const two = plannedWindows({ windows: [...file.windows, { start: '2031-01-02T15:00:00Z', end: '2031-01-02T15:20:00Z' }] });
  assert.equal(windowAt(two, at('2031-01-02T15:05:00Z')), two[1]);
  assert.equal(windowAt(two, at('2031-01-02T14:00:00Z')), two[0]);
  assert.equal(windowAt(two, at('2031-01-02T16:00:00Z')), two[1], 'the one that ended last');
});

test('the time left counts whole seconds and never goes below zero', () => {
  assert.deepEqual([20 * MINUTE, 545_000, 544_001, 1, 0, -5_000, 69 * MINUTE + 5_000].map(countdown), ['20:00', '9:05', '9:05', '0:01', '0:00', '0:00', '1:09:05']);
});

test('the planned end is shown in the reader\'s zone, which is named', () => {
  assert.match(endText(windows[0].end, 'en', 'America/New_York'), /Jan 2.*8:30.*EST/);
  assert.match(endText(windows[0].end, 'ko', 'Asia/Seoul'), /10:30/);
  assert.match(endText(windows[0].end, 'en', 'Asia/Seoul'), /GMT\+9/);
});

test('an error in our own form is an answer; a proxy\'s page is not', () => {
  assert.ok(isServerError({ error: { code: 'billing_unavailable', message: 'billing is not available on this server' } }));
  assert.ok(isServerError({ error: { message: 'internal server error' } }));
  for (const other of [undefined, null, '', 'Service Suspended', {}, { error: 'bad gateway' }, { error: {} }, { status: 502 }]) assert.equal(isServerError(other), false);
});

test('an error of the web host is no answer of ours, also when it has the form of one', () => {
  const answer = (status: number, headers: Record<string, string> = {}) => ({ status, headers: new Headers(headers) });
  const error = { error: { code: '502', message: 'An error occurred with your deployment' } };
  const host = { 'x-vercel-error': 'ROUTER_EXTERNAL_TARGET_ERROR' };
  assert.equal(isServerAnswer(answer(502, host), error), false);
  assert.equal(isServerAnswer(answer(404, host), error), false);
  assert.equal(isHealthy(answer(502, host), error), false);
  assert.equal(isHealthy(answer(200, host), { status: 'ok' }), false);
  // The same without the header is our server's.
  assert.ok(isServerAnswer(answer(502), error));
  assert.ok(isHealthy(answer(401), error));
  assert.ok(isHealthy(answer(200), { status: 'ok' }));
  assert.ok(isServerAnswer(answer(404), undefined));
  assert.equal(isServerAnswer(answer(503), undefined), false);
  assert.equal(isHealthy(answer(200), undefined), false, 'a page of somebody else');
});

test('readers ask at different times, less often in a hidden tab, and once soon after the planned end', () => {
  const ask = (text: string, over: Partial<Parameters<typeof nextCheck>[0]> = {}) => {
    const now = at(text);
    return [0, 1].map((random) => nextCheck({ now, since: now, windows, hidden: false, random, ...over }) / 1000);
  };
  assert.deepEqual(ask('2031-01-02T13:05:00Z'), [120, 180], 'planned, with time left');
  assert.deepEqual(ask('2031-01-02T13:26:00Z'), [20, 40], 'near the end');
  assert.deepEqual(ask('2031-01-02T13:29:50Z'), [11, 30], 'the end itself');
  assert.deepEqual(ask('2031-01-02T13:29:00Z', { hidden: true }), [61, 80], 'the end also counts for a hidden tab');
  assert.deepEqual(ask('2031-01-02T13:31:00Z'), [20, 40], 'late');
  assert.deepEqual(ask('2031-01-05T00:00:00Z'), [20, 40], 'not planned');
  assert.deepEqual(ask('2031-01-05T00:00:00Z', { since: at('2031-01-04T23:49:00Z') }), [60, 120], 'for long');
  assert.deepEqual(ask('2031-01-05T00:00:00Z', { hidden: true }), [270, 330]);
});
