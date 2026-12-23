import test from 'node:test';
import assert from 'node:assert/strict';
import { summaryParts } from '../src/summaryDigest.ts';

const FALLBACK = 'Conversation digest (extractive fallback; provider compaction summary unavailable):';
const DIGEST = '\n\n\nRecent user intent:\n- Limit sign-in.\n- Commit this.\n\n\nRecent assistant outcomes:\n- Sign-in is limited.';

test('the digest that stands for a summary shows its two lists, and never the line that says so', () => {
  assert.deepEqual(summaryParts(FALLBACK + DIGEST), [
    { heading: 'asked' }, { text: '- Limit sign-in.\n- Commit this.' }, { heading: 'answered' }, { text: '- Sign-in is limited.' }]);
  assert.deepEqual(summaryParts(`${FALLBACK}\n\n\nRecent assistant outcomes:\n- Done.`), [{ heading: 'answered' }, { text: '- Done.' }]);
});

test('the digest after a summary of the tool follows it, under either header, without the private mark', () => {
  for (const header of ['Conversation after the summary above:', FALLBACK]) {
    assert.deepEqual(summaryParts(`1. Work:\n   - The parser.\n\n[cxt conversation delta v1]\n${header}${DIGEST}`), [
      { text: '1. Work:\n   - The parser.' }, { heading: 'after' }, { heading: 'asked' }, { text: '- Limit sign-in.\n- Commit this.' }, { heading: 'answered' }, { text: '- Sign-in is limited.' }]);
  }
});

test('the same words in what somebody wrote stay as they are', () => {
  const quoted = `The page showed this:\n\n${FALLBACK}\n\nRecent user intent:\n- nothing\n\n[cxt conversation delta v1]\nand no more.`;
  assert.deepEqual(summaryParts(quoted), [{ text: quoted }]);
  assert.deepEqual(summaryParts(`${FALLBACK}\n\n\nRecent user intent:\n- Recent assistant outcomes:\n- ${FALLBACK}\n- Recent user intent: is a bad name`), [
    { heading: 'asked' }, { text: `- Recent assistant outcomes:\n- ${FALLBACK}\n- Recent user intent: is a bad name` }]);
  // A summary that quotes a whole digest, with the real one after it.
  const summary = `Notes:\n[cxt conversation delta v1]\n${FALLBACK}\n\nRecent user intent:\n- quoted`;
  assert.deepEqual(summaryParts(`${summary}\n\n[cxt conversation delta v1]\nConversation after the summary above:\n\n\nRecent user intent:\n- real`), [
    { text: summary }, { heading: 'after' }, { heading: 'asked' }, { text: '- real' }]);
});

test('a digest without a line, and an empty summary, show nothing', () => {
  assert.deepEqual(summaryParts(''), []);
  assert.deepEqual(summaryParts(FALLBACK), []);
  assert.deepEqual(summaryParts(`${FALLBACK}\n\nRecent user intent:\n\nRecent assistant outcomes:`), []);
  assert.deepEqual(summaryParts('Fixed the **parser**.'), [{ text: 'Fixed the **parser**.' }]);
});
