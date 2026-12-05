import assert from 'node:assert/strict';
import { test } from 'node:test';
import { anchoredCommitWorkedIn, anchoredParts, buildAnchoredIndex } from '../src/anchoredSessions';
import type { AnchoredSessionBody, AnchoredSessionSummary } from '../src/types';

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
