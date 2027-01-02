import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { WorkedIn } from '../src/components/WorkedIn';
import { I18nProvider } from '../src/i18n';
import { anchoredCommitWorkedIn, anchoredMainPlace, anchoredParts, buildAnchoredIndex } from '../src/anchoredSessions';
import type { AnchoredOrigin, AnchoredSessionBody, AnchoredSessionSummary } from '../src/types';

const sha = (letter: string) => letter.repeat(40);
const link = 'https://claude.ai/code/session_01Synthetic';

test('each part keeps where it was worked, and a report from before origins names none', () => {
  const body: AnchoredSessionBody = {
    rule_version: 1, sub: false, scope: 'working-folder', records: 3, commands: 0, copied_records: 0,
    segments: [
      { first: 'a', last: 'a', first_ordinal: 0, last_ordinal: 0, commands: 0, closes_turn: false, commits: [{ sha: sha('a'), rule: 'printed-number', session: link }],
        origin: { kind: 'cloud', session: link } },
      { first: 'b', last: 'b', first_ordinal: 1, last_ordinal: 1, commands: 0, closes_turn: false, commits: [{ sha: sha('b'), rule: 'printed-number' }] },
    ],
    uncommitted: { first: 'c', last: 'c', first_ordinal: 2, last_ordinal: 2, commands: 0, places: [], unplaced: true, origin: { kind: 'local', computer: 'workstation' } },
  };
  const parts = anchoredParts(body);
  assert.deepEqual(parts.map(part => part.origin), [{ kind: 'cloud', session: link }, undefined, { kind: 'local', computer: 'workstation' }]);
  assert.equal('origin' in parts[1], false);
});

test('a commit row knows where its segments were worked and which session made it', () => {
  const summary = (id: string, extra: Partial<AnchoredSessionSummary>): AnchoredSessionSummary => ({
    provider: 'claude', session_id: id, sub: false, revision: 1, body_hash: `sha256:${'0'.repeat(64)}`, records: 1, commands: 0, segments: 1,
    content: true, commits: [], updated_at: '2031-01-02T03:00:00Z', ...extra,
  });
  const index = buildAnchoredIndex([
    summary('cloud', { commits: [{ sha: sha('a'), segment_no: 1, rule: 'printed-number', session: link, origin: { kind: 'cloud', session: link } }] }),
    summary('local', { commits: [{ sha: sha('a'), segment_no: 1, rule: 'printed-number', origin: { kind: 'local' } }] }),
    summary('again', { commits: [{ sha: sha('a'), segment_no: 1, rule: 'printed-number', origin: { kind: 'cloud' } }] }),
    summary('older', { commits: [{ sha: sha('b'), segment_no: 1, rule: 'printed-number' }] }),
  ]);
  const row = index.commitBySha.get(sha('a'))!;
  assert.deepEqual(anchoredCommitWorkedIn(row.links), { kinds: ['cloud', 'local'], madeBy: link });
  assert.deepEqual(anchoredCommitWorkedIn(index.commitBySha.get(sha('b'))!.links), { kinds: [] });
});

test('a cloud session goes by its name, which is the link where the address is known', () => {
  const shown = (origin: AnchoredOrigin, title?: string, linked = true) => renderToStaticMarkup(createElement(I18nProvider, null, createElement(WorkedIn, { origin, title, link: linked })));
  const cloud: AnchoredOrigin = { kind: 'cloud', session: link };
  assert.match(shown(cloud, 'Add the parser'), new RegExp(`^<span class="anchor-origin" data-origin="cloud" title="Add the parser"><a class="anchor-external" href="${link}" target="_blank" rel="noopener noreferrer" title="Opens the cloud session on claude.ai\\. It opens only for the session&#x27;s owner\\.">Add the parser</a></span>$`));
  assert.doesNotMatch(shown(cloud, 'Add the parser'), />link</);
  assert.equal(shown({ kind: 'cloud' }, 'Add the parser'), '<span class="anchor-origin" data-origin="cloud" title="Add the parser">Add the parser</span>', 'no address, no link');
  assert.doesNotMatch(shown(cloud, 'Add the parser', false), /<a /, 'inside another link');
  // Nothing names it, or the reader may not read the session: the words for any cloud session.
  assert.match(shown(cloud), />Cloud session<\/a>/);
  assert.equal(shown({ kind: 'cloud' }), '<span class="anchor-origin" data-origin="cloud">Cloud session</span>');
  // Every other place keeps its own words.
  assert.equal(shown({ kind: 'local', computer: "alex's computer 2" }, 'Add the parser'), '<span class="anchor-origin" data-origin="local">Claude Code on a computer · <em>alex&#x27;s computer 2</em></span>');
});

test('the place of a session is said once, and again only for a part worked elsewhere', () => {
  const part = (no: number, origin?: AnchoredOrigin, hidden = false) => ({ kind: 'segment' as const, no, range: { first: '', last: '', first_ordinal: 0, last_ordinal: 0, commands: 0 },
    firstEvent: 0, events: 0, commits: [], places: [], unplaced: false, hidden, partial: false, ...(origin ? { origin } : {}) });
  const cloud: AnchoredOrigin = { kind: 'cloud', session: link }, local: AnchoredOrigin = { kind: 'local' };
  const parts = [part(1, local), part(2, cloud), part(3, { ...cloud }), part(4), part(5, undefined, true)];
  const place = anchoredMainPlace(parts);
  assert.deepEqual(place.origin, cloud, 'the place most parts name');
  assert.deepEqual(parts.filter(place.elsewhere).map(({ no }) => no), [1, 4], 'one elsewhere, one that does not say; a part that is not open says nothing');
  assert.equal(place.elsewhere({ ...part(6), beforeHidden: true }), false, 'the server leaves out the place with the beginning of a part');
  assert.deepEqual(anchoredMainPlace([part(1, local), part(2, cloud)]).origin, local, 'the first of two');
  const none = anchoredMainPlace([part(1), part(2)]);
  assert.deepEqual([none.origin, none.elsewhere(part(1))], [undefined, false], 'a report from before origins');
});
