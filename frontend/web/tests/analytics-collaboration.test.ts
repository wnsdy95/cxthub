import assert from 'node:assert/strict';
import { test } from 'node:test';
import { allowedValue, countedRun, setAnalyticsSink, trackedOutcome } from '../src/telemetry/events';

const sent: [string, Record<string, unknown>][] = [];
setAnalyticsSink((event, properties) => sent.push([event, properties]));

// An `onSettled` handler counts success and failure, with the error's category and never its text.
const deleted = trackedOutcome('space_deleted', { kind: 'organization' });
deleted.onSettled(undefined, null, undefined);
deleted.onSettled(undefined, Object.assign(new Error('alice/private-repo'), { status: 409 }), undefined);
assert.deepEqual(sent.splice(0), [
  ['space_deleted', { kind: 'organization', result: 'success', locale: 'en' }],
  ['space_deleted', { kind: 'organization', result: 'failure', error_category: 'client', locale: 'en' }],
]);

// Properties may follow the variables and the result; null leaves the change uncounted, and the mutation's own
// `onSettled` still runs after.
let refreshed = 0;
const answered = trackedOutcome('repository_transferred', ({ action }: { action: 'accept' | 'cancel' }) =>
  action === 'cancel' ? null : { to: 'organization', action: 'accepted' }, () => { refreshed += 1; });
answered.onSettled(undefined, null, { action: 'cancel' });
answered.onSettled(undefined, null, { action: 'accept' });
assert.equal(refreshed, 2);
assert.deepEqual(sent.splice(0), [['repository_transferred', { to: 'organization', action: 'accepted', result: 'success', locale: 'en' }]]);

const confirmed = trackedOutcome('enterprise_setting_changed', (_days: number, saved) => (saved === null ? null : { setting: 'retention', action: 'configured' }));
confirmed.onSettled(null, null, 30);
assert.equal(sent.length, 0, 'a change the owner did not confirm is not counted');
setAnalyticsSink(null);

test('a wrapped run counts its outcome and keeps its result and error', async () => {
  setAnalyticsSink((event, properties) => sent.push([event, properties]));
  assert.equal(await countedRun('team_changed', { action: 'created' }, async () => 7)(), 7);
  await assert.rejects(countedRun('team_changed', { action: 'deleted' }, async () => { throw new TypeError('Failed to fetch'); })(), TypeError);
  assert.deepEqual(sent.splice(0), [
    ['team_changed', { action: 'created', result: 'success', locale: 'en' }],
    ['team_changed', { action: 'deleted', result: 'failure', error_category: 'network', locale: 'en' }],
  ]);
  setAnalyticsSink(null);
});

// A member's new role and a repository setting's value are sent only where they apply, and only listed values pass.
assert.equal(allowedValue('member_changed', 'role', 'maintainer'), true);
assert.equal(allowedValue('member_changed', 'role', 'alice'), false);
assert.equal(allowedValue('repository_setting_changed', 'value', 'public'), true);
assert.equal(allowedValue('repository_setting_changed', 'value', 'https://example.com/hook'), false);
