import assert from 'node:assert/strict';
import { test } from 'node:test';
import { githubAccessEnds, restoreAll, undoState, type GroupChange, type GroupRestored } from '../src/enterpriseGroups';

const change = (over: Partial<GroupChange> = {}): GroupChange => ({ id: 'c', group_name: 'g', cause: 'members', created_at: '', given: 0, ended: 3, pending: false, undo_total: 0, undo_left: 0, ...over });
const answer = (over: Partial<GroupRestored> = {}): GroupRestored => ({ organizations: 2, teams: 1, already: 0, deactivated: 1, gone: 0, not_owned: 0, total: 8, left: 4, more: true, ...over });

test('a change can be undone once it has taken effect, and a started undo goes on', () => {
  assert.equal(undoState(change({ ended: 0, given: 5 })), 'none');
  assert.equal(undoState(change({ pending: true })), 'waiting');
  assert.equal(undoState(change()), 'ready');
  assert.equal(undoState(change({ undo_started_at: 'x', undo_total: 8, undo_left: 4 })), 'started');
  assert.equal(undoState(change({ undo_started_at: 'x', undone_at: 'y' })), 'done');
});

test('an undo repeats its request until nothing is left, and adds up what it did', async () => {
  const answers = [answer(), answer({ left: 0, more: false, not_owned: 0, already: 1 })];
  const seen: number[] = [];
  const sum = await restoreAll(async () => answers.shift()!, (step) => seen.push(step.left));
  assert.deepEqual(seen, [4, 0]);
  assert.deepEqual(sum, { organizations: 4, teams: 2, already: 1, deactivated: 2, gone: 0, not_owned: 0, total: 8, left: 0, more: false });
  assert.equal(answers.length, 0);
});

test('an undo that fails halfway stops there', async () => {
  let calls = 0;
  await assert.rejects(restoreAll(async () => { calls++; if (calls === 2) throw new Error('lost'); return answer(); }, () => {}), /lost/);
  assert.equal(calls, 2);
});

test('what lost GitHub teams gave ends seven days after they were lost', () => {
  assert.equal(githubAccessEnds({ organization_id: 'o', read_at: '2026-12-20T00:00:00Z' }), null);
  assert.equal(githubAccessEnds({ organization_id: 'o', read_at: '2026-12-20T00:00:00Z', lost_at: '2026-12-28T10:00:00Z', lost_reason: 'refused' }), '2027-01-04T10:00:00.000Z');
});
