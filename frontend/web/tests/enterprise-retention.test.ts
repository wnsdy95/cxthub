import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parseEnterpriseRetentionDays, retentionDaysAt, retentionDeletesMore, retentionRepositoryName, type RetentionView } from '../src/enterpriseRetention';

const now = new Date('2026-12-12T10:00:00Z');
const view = (patch: Partial<RetentionView>): RetentionView => ({ available: true, configured: true, repositories: [], ...patch });

test('a retention period is a whole number of days from 30 to 3650', () => {
  assert.equal(parseEnterpriseRetentionDays(' 90 '), 90);
  assert.equal(parseEnterpriseRetentionDays('30'), 30);
  assert.equal(parseEnterpriseRetentionDays('3650'), 3650);
  for (const text of ['', '29', '3651', '1.5', '-30', 'ninety']) assert.equal(parseEnterpriseRetentionDays(text), null, text);
});

test('the period that applies is the previous one until the new one takes effect', () => {
  assert.equal(retentionDaysAt(undefined, now), 0);
  assert.equal(retentionDaysAt(view({ days: 90, effective_at: '2026-12-01T00:00:00Z' }), now), 90);
  assert.equal(retentionDaysAt(view({ days: 30, previous_days: 90, effective_at: '2026-12-19T00:00:00Z' }), now), 90);
  assert.equal(retentionDaysAt(view({ days: 30, effective_at: '2026-12-19T00:00:00Z' }), now), 0);
});

test('a first or shorter period deletes more and needs a confirmation; a longer one does not', () => {
  assert.equal(retentionDeletesMore(view({ configured: false }), 365, now), true);
  const inEffect = view({ days: 365, effective_at: '2026-12-01T00:00:00Z' });
  assert.equal(retentionDeletesMore(inEffect, 30, now), true);
  assert.equal(retentionDeletesMore(inEffect, 365, now), false);
  assert.equal(retentionDeletesMore(inEffect, 3650, now), false);
  // Within the grace, a period that deletes no more than the waiting one keeps its first deletion.
  const waiting = view({ days: 365, effective_at: '2026-12-19T00:00:00Z' });
  assert.equal(retentionDeletesMore(waiting, 400, now), false);
  assert.equal(retentionDeletesMore(waiting, 100, now), true);
});

test('a repository is named by its organization and slug', () => {
  assert.equal(retentionRepositoryName({ id: 'ws_1', organization: 'acme', slug: 'api' }), 'acme/api');
  assert.equal(retentionRepositoryName({ id: 'ws_1', organization: 'acme', slug: '' }), 'acme/ws_1');
});
