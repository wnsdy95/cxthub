import assert from 'node:assert/strict';
import { test } from 'node:test';
import { anchoredKey, anchoredParts, type AnchoredPart } from '../src/anchoredSessions';
import {
  anyShown, commandsCounted, commitMark, listedMark, olderComputers, onlyOwnCommits, partMark, readableFrom, REST_SHARE_CXT, restShareOffer, restShareSwitch, saidBefore, sessionMark, shownCommit, stillClosed, withoutTeammates,
} from '../src/restShare';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';
import type { AnchoredSessionSummary, AnchoredShown, PushCollector } from '../src/types';

const sha = (letter: string) => letter.repeat(40);
const at = (minute: number, seconds = '00') => `2031-01-02T03:${String(minute).padStart(2, '0')}:${seconds}Z`;

function own(shown?: AnchoredShown, more: Partial<AnchoredSessionSummary> = {}): AnchoredSessionSummary {
  return { provider: 'claude', session_id: 'mine', sub: false, revision: 1, body_hash: '', records: 6, commands: 3, segments: 2, content: true, updated_at: at(50),
    started_at: at(0), ended_at: at(50),
    commits: [{ sha: sha('a'), segment_no: 1, rule: 'printed-number', created_at: at(10) }, { sha: sha('b'), segment_no: 2, rule: 'printed-number', created_at: at(20) }],
    uncommitted: { commands: 1, started_at: at(21), ended_at: at(50), places: [], unplaced: false }, ...(shown ? { shown } : {}), ...more };
}
const theirs = (more: Partial<AnchoredSessionSummary> = {}) => own(undefined, { session_id: 'theirs', shared: true, uploader_name: 'mina', ...more });
const since = (minute: number, seconds?: string): AnchoredShown => ({ since: at(minute, seconds), first_event: 3 });

test('the switch is offered to a signed-in member of a repository that takes writes', () => {
  const repository = { visibility: 'private' as const, archived: false };
  for (const role of ['member', 'maintainer', 'owner'] as const) assert.equal(restShareOffer(repository, true, role), 'private', role);
  for (const role of ['viewer', 'puller', null] as const) assert.equal(restShareOffer(repository, true, role), undefined, `${role}`);
  assert.equal(restShareOffer(repository, false, 'member'), undefined, 'not signed in');
  assert.equal(restShareOffer(null, true, 'member'), undefined, 'a repository that is not read yet');
  assert.equal(restShareOffer({ ...repository, archived: true }, true, 'owner'), undefined);
  assert.equal(restShareOffer({ ...repository, visibility: 'public' }, true, 'owner'), 'public');
});

test('what stands at the switch', () => {
  const off = { on: false }, on = { on: true, since: at(5) }, ended = { on: false, ended_at: at(9) };
  assert.deepEqual(restShareSwitch('private', off, false), { says: 'off' });
  assert.deepEqual(restShareSwitch('private', on, false), { says: 'on', time: at(5) });
  assert.deepEqual(restShareSwitch('private', ended, false), { says: 'ended', time: at(9) });
  for (const state of [off, ended]) assert.deepEqual(restShareSwitch('public', state, false), { says: 'public' });
  // Nothing before the server answered, and nothing from one that cannot show it.
  assert.equal(restShareSwitch('private', undefined, false), undefined);
  assert.equal(restShareSwitch(undefined, on, false), undefined, 'not offered');
  // Nobody else has access: it is there only to be turned off.
  for (const state of [off, ended]) assert.equal(restShareSwitch('private', state, true), undefined);
  assert.deepEqual(restShareSwitch('private', on, true), { says: 'on', time: at(5) });
});

test('the sentence beside a switch that is off is a condition, and earlier talk stays closed only until a push', () => {
  assert.match(en.anchored.shareOff, /^If you turn this on, .+ stays closed until you push it\.$/);
  assert.match(ko.anchored.shareOff, /^\ucf1c\uba74 .+\ud478\uc2dc\ud560 \ub54c\uae4c\uc9c0/);
});

test('the reader\'s own computers with a cxt that shows nothing are named', () => {
  assert.equal(REST_SHARE_CXT, '0.8.0');
  const computer = (id: string, version: string | undefined, more: Partial<PushCollector> = {}) => ({ id, own: true, heard_at: at(1), ...(version ? { cxt_version: version } : {}), ...more }) as PushCollector;
  const older = (list: PushCollector[], on = at(5)) => olderComputers(list, on).map(collector => collector.id);
  assert.deepEqual(older([computer('a', '0.7.9'), computer('b', 'v0.7.0'), computer('c', '0.8.0'), computer('d', '0.10.0'), computer('e', '1.0.0')]), ['a', 'b']);
  assert.deepEqual(older([computer('a', undefined), computer('b', 'dev')]), [], 'a version that is not known is not said to be older');
  assert.deepEqual(older([computer('a', '0.7.0', { own: false }), computer('b', '0.7.0', { stopped: true })]), []);
  // One that comes and goes counts once it sent something since the switch was turned on.
  assert.deepEqual(older([computer('a', '0.7.0', { cloud: 'x' }), computer('b', '0.7.0', { cloud: 'y', heard_at: at(6) }), computer('c', '0.7.0', { short_lived: true })] as PushCollector[]), ['b']);
  assert.deepEqual(older(undefined as unknown as PushCollector[]), []);
});

const part = (more: Partial<AnchoredPart> = {}): AnchoredPart => ({ kind: 'segment', no: 2, range: { first: '', last: '', first_ordinal: 0, last_ordinal: 0, commands: 0 }, firstEvent: 10, events: 10,
  commits: [], places: [], unplaced: false, hidden: false, partial: false, membersOnly: false, beforeHidden: false, spans: [[10, 20]], ...more });

test('a segment only its author reads, while teammates read what came after it', () => {
  const from = (first_event: number) => ({ since: at(30), first_event });
  assert.equal(stillClosed(part(), from(20), own(from(20))), true, 'it ends where what is shown begins');
  assert.equal(stillClosed(part(), from(25), own(from(25))), true);
  assert.equal(stillClosed(part(), from(19), own(from(19))), false, 'its end is shown');
  assert.equal(stillClosed(part(), undefined, own()), false, 'nothing is shown');
  for (const more of [{ open: true }, { open_part: true }, { opens_unstored: true }]) {
    const listed = own(from(20)); Object.assign(listed.commits[1], more);
    assert.equal(stillClosed(part(), from(20), listed), false, `others read some of it, or soon do: ${Object.keys(more)}`);
    assert.equal(stillClosed(part({ no: 1, firstEvent: 0 }), from(20), listed), true, 'another segment stays closed');
  }
  assert.equal(stillClosed(part(), from(20), undefined), false, 'a session the list does not name');
  assert.equal(stillClosed(part({ kind: 'uncommitted', no: 0 }), from(20), own(from(20))), false, 'the last part has a mark of its own');
});

test('the commands of a teammate\'s session are not all counted while an end of it is shown', () => {
  assert.equal(commandsCounted(theirs({ shown: since(21) })), false);
  assert.equal(commandsCounted(theirs()), true);
  assert.equal(commandsCounted(own(since(21))), true);
});

test('a part of the reader\'s own session: teammates read it, or its end', () => {
  const from = (first_event: number) => ({ since: at(12), first_event });
  assert.equal(partMark(part(), from(10), undefined), 'read', 'from its first event on');
  assert.equal(partMark(part(), from(4), undefined), 'read', 'from an earlier part on');
  assert.equal(partMark(part(), from(11), undefined), 'readEnd');
  assert.equal(partMark(part(), from(19), undefined), 'readEnd', 'its last event');
  assert.equal(partMark(part(), from(20), undefined), undefined, 'it begins after the part');
  assert.equal(partMark(part(), undefined, undefined), undefined, 'nothing is shown');
  // What everybody reads needs no mark.
  const open = own(from(4)); open.commits[1].open = true;
  assert.equal(partMark(part(), from(4), open), undefined, 'a segment that is open');
  assert.equal(partMark(part({ no: 1 }), from(4), open), 'read', 'another segment is not');
  const rest = part({ kind: 'uncommitted', no: 0 });
  assert.equal(partMark(rest, from(4), { ...open, uncommitted: { ...open.uncommitted!, open: 'whole' } }), undefined);
  assert.equal(partMark(rest, from(12), { ...open, uncommitted: { ...open.uncommitted!, open: 'partial' } }), 'readEnd');
});

test('a part of a teammate\'s session: what it waits for', () => {
  assert.equal(partMark(part({ membersOnly: true }), undefined, theirs()), 'notPushed');
  assert.equal(partMark(part({ kind: 'uncommitted', no: 0, membersOnly: true }), undefined, theirs()), 'notCommitted');
  assert.equal(partMark(part(), undefined, theirs()), undefined);
});

test('the same marks in a list go by times', () => {
  assert.equal(listedMark(own()), undefined, 'nothing is shown');
  assert.equal(listedMark(own(since(20)), undefined), 'read', 'the part after the last commit began later');
  assert.equal(listedMark(own(since(30)), undefined), 'readEnd');
  assert.equal(listedMark(own(since(30)), 2), undefined, 'committed before it was turned on');
  assert.equal(listedMark(own(since(15)), 2), 'readEnd');
  assert.equal(listedMark(own(since(15)), 1), undefined);
  assert.equal(listedMark(own(since(10)), 2), 'read');
  assert.equal(listedMark(own(since(5)), 1), 'readEnd', 'the first segment begins with the session');
  assert.equal(listedMark(own(since(0)), 1), 'read');
  // Git keeps a commit's time in whole seconds: a message of the same second can come before the commit.
  assert.equal(listedMark(own(since(20, '00.400')), 2), 'readEnd');
  assert.equal(listedMark(own(since(20, '01')), 2), undefined);
  assert.equal(listedMark({ ...own(since(15)), uncommitted: undefined }), undefined, 'nothing after the last commit');
  const open = own(since(5)); open.commits[0].open = true; open.uncommitted!.open = 'whole';
  assert.deepEqual([listedMark(open, 1), listedMark(open, 2), listedMark(open)], [undefined, 'read', undefined], 'what everybody reads needs no mark');
  // Of a teammate's session the server says it.
  const shown = theirs({ shown: since(5) });
  assert.deepEqual([listedMark(shown, 1), listedMark(shown, 2), listedMark(shown)], [undefined, undefined, undefined], 'only what the server marks');
  shown.commits[1].members_only = true;
  shown.uncommitted!.members_only = true;
  assert.deepEqual([listedMark(shown, 1), listedMark(shown, 2), listedMark(shown)], [undefined, 'notPushed', 'notCommitted']);
});

test('a session and a commit have one mark each', () => {
  assert.equal(sessionMark(own()), undefined);
  assert.equal(sessionMark(own(since(0))), 'read');
  assert.equal(sessionMark(own(since(1))), 'readEnd');
  assert.equal(sessionMark(theirs({ shown: since(0) })), undefined, 'a teammate\'s has marks of its own');
  assert.equal(commitMark([]), undefined);
  assert.equal(commitMark([undefined, undefined]), undefined);
  assert.equal(commitMark(['read', 'read']), 'read');
  assert.equal(commitMark(['read', undefined]), 'readEnd', 'one of its segments is not read');
  assert.equal(commitMark(['read', 'readEnd']), 'readEnd');
  assert.equal(commitMark(['read', 'notPushed']), 'notPushed');
});

test('said before the switch was turned on, only when that is known', () => {
  assert.equal(saidBefore({ on: true, since: at(30) }, at(20)), true);
  assert.equal(saidBefore({ on: true, since: at(30) }, at(30)), false);
  assert.equal(saidBefore({ on: true, since: at(30) }, at(40)), false, 'some of it was said after');
  assert.equal(saidBefore({ on: false }, at(20)), false);
  assert.equal(saidBefore(undefined, at(20)), false);
  assert.equal(saidBefore({ on: true, since: at(30) }, undefined), false);
});

test('whether anything is shown, and whether only the reader reads the commits at the top of the graph', () => {
  assert.equal(anyShown([own(), theirs({ shown: since(0) })]), false);
  assert.equal(anyShown([own(since(0))]), true);
  assert.equal(anyShown([own(since(0))], true), false);
  assert.equal(anyShown([own(), theirs({ shown: since(0) })], true), true);
  const sessions = (list: AnchoredSessionSummary[]) => new Map(list.map(summary => [anchoredKey(summary.provider, summary.session_id), summary]));
  const link = (session_id: string, segment_no: number) => ({ provider: 'claude' as const, session_id, segment_no, rule: 'printed-number' as const });
  assert.equal(onlyOwnCommits([{ links: [link('mine', 1)] }, { links: [link('mine', 2)] }], sessions([own()])), true);
  assert.equal(onlyOwnCommits([{ links: [link('mine', 1)] }, { links: [link('mine', 2)] }], sessions([own(since(15))])), false, 'teammates read one');
  assert.equal(onlyOwnCommits([{ links: [link('mine', 1)] }], sessions([own(since(15))])), true, 'teammates read another one');
  assert.equal(onlyOwnCommits([{ links: [link('theirs', 1)] }], sessions([theirs()])), false, 'a teammate\'s commit');
});

test('where nobody else has access nothing is said to be read by teammates', () => {
  const shown = theirs({ shown: since(0) }), [mine, other, quiet] = withoutTeammates([own(since(0)), shown, own()]);
  assert.equal(mine.shown, undefined);
  assert.equal(other, shown);
  assert.equal(anyShown([mine, quiet]), false);
});

test('a commit that is known only because its author shows the session', () => {
  const link = { provider: 'claude' as const, session_id: 'theirs', segment_no: 1, rule: 'printed-number' as const };
  assert.equal(shownCommit({ links: [{ ...link, membersOnly: true }] }), true);
  assert.equal(shownCommit({ remote: true, links: [{ ...link, membersOnly: true }] } as Parameters<typeof shownCommit>[0]), false, 'the remote has it');
  assert.equal(shownCommit({ links: [{ ...link, membersOnly: true }, link] }), false, 'a session of the reader\'s names it too');
  assert.equal(shownCommit({ links: [] }), false);
  assert.equal(shownCommit(undefined), false);
});

test('a place in a session that is not shown leads to the next one that is', () => {
  const parts = anchoredParts({
    rule_version: 1, sub: false, scope: 'working-folder', records: 6, commands: 3, copied_records: 0,
    segments: [{ first: '', last: '', first_ordinal: 0, last_ordinal: 1, commands: 1, first_event: 0, events: 10, closes_turn: false, commits: [], members_only: true, before_hidden: false }],
    uncommitted: { first: '', last: '', first_ordinal: 2, last_ordinal: 5, commands: 1, first_event: 10, events: 10, unplaced: false, places: [], members_only: true },
    content: { events: 20 }, shown: { since: at(5), first_event: 4, open: [[4, 8], [12, 20]] },
  });
  assert.deepEqual(readableFrom(parts, 2), { part: 0, event: 2 });
  assert.deepEqual(readableFrom(parts, 8), { part: 1, event: 12 });
  assert.deepEqual(readableFrom(parts, 15), { part: 1, event: 15 });
  assert.equal(readableFrom(parts, 20), undefined);
});
