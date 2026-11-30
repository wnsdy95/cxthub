import assert from 'node:assert/strict';
import { test } from 'node:test';
import { promptLead } from '../src/components/AnchoredSessionView';

test('a session is titled by the first line of its first prompt, cut short', () => {
  assert.equal(promptLead('\n# **Fix** the `webhook` retry\nmore'), 'Fix the webhook retry');
  assert.equal(promptLead('   \n  '), undefined);
  const long = promptLead('word '.repeat(40));
  assert.equal(long?.length, 80);
  assert.equal(long?.endsWith('…'), true);
});
