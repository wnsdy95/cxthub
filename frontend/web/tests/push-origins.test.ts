import assert from 'node:assert/strict';
import { test } from 'node:test';
import { clampWaitDays, collectorLabel, commitOrigin, mayRename, mayStopWaiting, namedCollectors, originNoteState, ownFailingCollectors, pushOriginsByHead, waitingPushes } from '../src/pushOrigins';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';
import { buildAnchoredIndex } from '../src/anchoredSessions';
import type { PushOriginView } from '../src/types';

const sha = (digit: string) => digit.repeat(40);
const at = '2026-11-24T10:00:00Z';

const view: PushOriginView = {
  collectors: [
    { by: 'alice', machine: 'laptop', heard_at: at, failing: true, run_error: 'the upload was refused', own: true },
    { by: 'bob', machine: 'desk', heard_at: at, failing: false, own: false },
    { by: 'alice', machine: 'old', heard_at: at, failing: true, own: true },
  ],
  pushes: [
    { branch: 'topic', sha: sha('d'), at, state: 'unknown', waiting: [1, 0, 9] },
    { branch: 'main', sha: sha('c'), at, state: 'no_cxt' },
    { branch: 'main', sha: sha('b'), at, state: 'cxt_error', collector: 0, claimed_at: at },
    // The same commit on two branches: first seen unclaimed, then claimed.
    { branch: 'release', sha: sha('a'), at, state: 'no_cxt' },
    { branch: 'main', sha: sha('a'), at, state: 'cxt', collector: 1, claimed_at: at },
    // Claimed first in the list, unclaimed later: the claim stays.
    { branch: 'main', sha: sha('e'), at, state: 'cxt', collector: 1, claimed_at: at },
    { branch: 'copy', sha: sha('e'), at, state: 'unknown', waiting: [0] },
    // Two pushes nobody claimed: the one listed first, the newer, is kept.
    { branch: 'one', sha: sha('f'), at, state: 'unknown', waiting: [0] },
    { branch: 'two', sha: sha('f'), at, state: 'no_cxt' },
  ],
};

test('each push is found by its newest commit, with the collectors it names', () => {
  const byHead = pushOriginsByHead(view);
  assert.equal(byHead.size, 6);
  const unknown = byHead.get(sha('d'));
  assert.equal(unknown?.push.state, 'unknown');
  assert.equal(unknown?.collector, undefined);
  // The collectors that are waited for, in the order the server named them; a position the list does not hold is left out.
  assert.deepEqual(unknown?.waiting.map(collector => collector.machine), ['desk', 'laptop']);
  const failed = byHead.get(sha('b'));
  assert.equal(failed?.push.state, 'cxt_error');
  assert.equal(failed?.collector?.machine, 'laptop');
  assert.deepEqual(failed?.waiting, []);
  assert.equal(byHead.get(sha('c'))?.push.state, 'no_cxt');
  // A push a collector claimed says more about a commit than one nobody claimed, whichever comes first.
  assert.equal(byHead.get(sha('a'))?.push.branch, 'main');
  assert.equal(byHead.get(sha('a'))?.collector?.by, 'bob');
  assert.equal(byHead.get(sha('e'))?.push.branch, 'main');
  assert.equal(byHead.get(sha('f'))?.push.branch, 'one');
  // No answer from the server: nothing is known, and nothing breaks.
  assert.equal(pushOriginsByHead(undefined).size, 0);
});

test('a commit came from where the push it came with came from', () => {
  const byHead = pushOriginsByHead(view);
  assert.equal(commitOrigin(byHead, sha('b'))?.push.state, 'cxt_error');
  // A commit that came with no push the server saw, or with one it no longer lists, has no origin.
  assert.equal(commitOrigin(byHead, undefined), undefined);
  assert.equal(commitOrigin(byHead, ''), undefined);
  assert.equal(commitOrigin(byHead, sha('9')), undefined);
});

test('the commit rows of the tab carry the push each commit came with', () => {
  const commit = (letter: string, head?: string) => ({ sha: sha(letter), parents: [], authored_at: at, committed_at: at, subject: letter, ...(head ? { head } : {}) });
  const index = buildAnchoredIndex([], [], { remote: { read: true, defaultBranch: 'main', branches: [], pulls: [], commits: [commit('1', sha('2')), commit('2', sha('2')), commit('3')] } });
  assert.equal(index.commitBySha.get(sha('1'))?.pushHead, sha('2'));
  assert.equal(index.commitBySha.get(sha('2'))?.pushHead, sha('2'));
  assert.equal(index.commitBySha.get(sha('3'))?.pushHead, undefined);
});

test('the owner of a failing collector is told, and nobody else', () => {
  assert.deepEqual(ownFailingCollectors(view).map(collector => collector.machine), ['laptop', 'old']);
  const others: PushOriginView = { collectors: [{ by: 'alice', machine: 'laptop', heard_at: at, failing: true, own: false }, { machine: 'mine', heard_at: at, failing: false, own: true }], pushes: [] };
  assert.deepEqual(ownFailingCollectors(others), []);
  assert.deepEqual(ownFailingCollectors(undefined), []);
});

test('a collector is named by its name, then its cloud session\'s title, then its machine or session', () => {
  const titles = new Map([['claude:session-1', 'Fix the slider']]);
  const title = (provider: string, sessionId: string) => titles.get(`${provider}:${sessionId}`);
  const cloud = { id: 'c'.repeat(20), heard_at: at, failing: false, own: false, cloud: '01Synthe', session: { provider: 'claude', session_id: 'session-1' } };
  assert.deepEqual(collectorLabel({ ...cloud, name: 'Build box' }, title), { kind: 'name', text: 'Build box' });
  assert.deepEqual(collectorLabel(cloud, title), { kind: 'title', text: 'Fix the slider' });
  // A session the reader's list does not have gives no title: the short identifier names it.
  assert.deepEqual(collectorLabel({ ...cloud, session: { provider: 'claude', session_id: 'unseen' } }, title), { kind: 'cloud', id: '01Synthe' });
  assert.deepEqual(collectorLabel({ ...cloud, session: undefined }, title), { kind: 'cloud', id: '01Synthe' });
  assert.deepEqual(collectorLabel({ heard_at: at, failing: false, own: false, machine: 'laptop' }, title), { kind: 'machine', text: 'laptop' });
  // A reader who is not signed in is told nothing that names it.
  assert.deepEqual(collectorLabel({ heard_at: at, failing: false, own: false }, title), { kind: 'none' });
  assert.deepEqual(collectorLabel(undefined, title), { kind: 'none' });
});

const waitView: PushOriginView = {
  wait_days: 3,
  collectors: [
    { id: 'a'.repeat(20), by: 'alice', machine: 'laptop', heard_at: at, failing: false, own: true },
    { id: 'b'.repeat(20), by: 'bob', cloud: '01Synthe', short_lived: true, heard_at: at, failing: false, own: false },
    { id: 'c'.repeat(20), by: 'carol', machine: 'old', heard_at: at, failing: false, own: false, stopped: true },
  ],
  pushes: [
    { branch: 'main', sha: sha('1'), at: '2026-11-24T10:00:00Z', state: 'unknown', waiting: [0, 1], wait_until: '2026-11-27T10:00:00Z' },
    { branch: 'topic', sha: sha('2'), at: '2026-11-25T10:00:00Z', state: 'unknown', waiting: [0], wait_until: '2026-11-28T10:00:00Z' },
    { branch: 'old', sha: sha('3'), at: '2026-11-20T10:00:00Z', state: 'no_cxt', silent: [2] },
    { branch: 'quiet', sha: sha('4'), at: '2026-11-20T10:00:00Z', state: 'no_cxt' },
  ],
};

test('the waiting section lists the pushes that wait and each computer they wait for once', () => {
  const waiting = waitingPushes(waitView);
  assert.deepEqual(waiting.pushes.map(push => push.sha), [sha('1'), sha('2')]);
  // The laptop is waited for by two pushes: its wait ends with the later one. It is listed first, as it ends last.
  assert.deepEqual(waiting.collectors.map(entry => [entry.collector.machine ?? entry.collector.cloud, entry.waitEnds, entry.pushes]),
    [['laptop', '2026-11-28T10:00:00Z', 2], ['01Synthe', '2026-11-27T10:00:00Z', 1]]);
  // Nothing waits: the section has nothing to show.
  assert.deepEqual(waitingPushes({ ...waitView, pushes: waitView.pushes.slice(2) }), { pushes: [], collectors: [] });
  assert.deepEqual(waitingPushes(undefined), { pushes: [], collectors: [] });
});

test('only the collector\'s own account and those who manage the repository may stop waiting for it', () => {
  const [own, other, stopped] = waitView.collectors;
  assert.equal(mayStopWaiting(own, true, false), true);
  assert.equal(mayStopWaiting(other, true, false), false);
  assert.equal(mayStopWaiting(other, true, true), true);
  // One already stopped, or one the reader is told no ID of, offers nothing.
  assert.equal(mayStopWaiting(stopped, true, true), false);
  assert.equal(mayStopWaiting({ ...other, id: undefined }, true, true), false);
  // A reader who may not write, a visitor, or anyone in an archived repository, is offered nothing.
  assert.equal(mayStopWaiting(own, false, false), false);
  assert.equal(mayStopWaiting(other, false, true), false);
});

test('only the collector\'s own account, as a member who may write, renames it', () => {
  const [own, other] = waitView.collectors;
  assert.equal(mayRename(own, true), true);
  assert.equal(mayRename(own, false), false);
  assert.equal(mayRename(other, true), false);
  assert.equal(mayRename({ ...own, id: undefined }, true), false);
});

test('a push no collector claimed is not said to come from a computer without cxt while one stayed silent', () => {
  const byHead = pushOriginsByHead(waitView);
  assert.equal(originNoteState(byHead.get(sha('3'))!), 'no_cxt_silent');
  assert.deepEqual(byHead.get(sha('3'))!.silent.map(collector => collector.machine), ['old']);
  assert.equal(originNoteState(byHead.get(sha('4'))!), 'no_cxt');
  assert.equal(originNoteState(byHead.get(sha('1'))!), 'unknown');
  // The words differ: the silent case never says the push was made without cxt.
  assert.match(en.anchored.originDetail_no_cxt_silent, /may have come from one of them/);
  assert.doesNotMatch(en.anchored.origin_no_cxt_silent, /without cxt/);
  assert.ok(ko.anchored.originDetail_no_cxt_silent.includes('{who}'));
});

test('of many computers the sentence names the two heard last, and of three all', () => {
  const computer = (machine: string, heard: string) => ({ machine, heard_at: `2026-11-${heard}T10:00:00Z`, failing: false, own: false });
  const silent = [computer('first', '18'), computer('last', '20'), computer('second', '19')];
  const origin = (collectors: typeof silent) => ({ push: { branch: 'main', sha: sha('1'), at, state: 'no_cxt' as const, silent: [0] }, waiting: [], silent: collectors });
  const named = (collectors: typeof silent) => Object.values(namedCollectors(origin(collectors))).map(list => list.map(collector => collector.machine));
  assert.deepEqual(named(silent), [['last', 'second', 'first'], ['last', 'second', 'first']]);
  assert.deepEqual(named([computer('oldest', '17'), ...silent]), [['last', 'second', 'first', 'oldest'], ['last', 'second']]);
  // What was given is not put in another order.
  assert.equal(silent[0].machine, 'first');
  // A push no computer is named for says so itself.
  assert.deepEqual(named([]), [[], []]);
});

test('the wait is a whole number of days from 0 to 30', () => {
  assert.equal(clampWaitDays(-3), 0);
  assert.equal(clampWaitDays(3.4), 3);
  assert.equal(clampWaitDays(31), 30);
  assert.equal(clampWaitDays(Number.NaN), 0);
});
