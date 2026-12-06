import assert from 'node:assert/strict';
import { redactText } from '../src/telemetry/redactText';

const origin = 'https://cxthub.io';
const redact = (text: string) => redactText(text, origin);

// Token-shaped fixtures are written in pieces, so that no whole token appears in the source for a secret scanner to find.
// None is a real credential.
const fakeJwt = 'eyJhbGci' + 'OiJSUzI1NiJ9.eyJzdWIi' + 'OiJhbGljZSJ9.c2lnbmF0' + 'dXJl';
const fakeGitHubToken = 'gh' + 'p_0123456789abcdefghij' + 'ABCDEFGHIJ012345';

// Each sample carries a canary that must not survive. The values are synthetic; none is a real credential.
const masked: Array<[string, string[]]> = [
  [`verify ${fakeJwt} failed`, ['eyJhbGci', 'c2lnbmF0']],
  ['sent Authorization: Bearer abcdef0123456789abcdef', ['abcdef0123456789abcdef']],
  ['token sess_cli_AbCdEf123456789xyz revoked', ['AbCdEf123456789xyz']],
  [`clone with ${fakeGitHubToken} failed`, ['0123456789abcdefghij']],
  ['key AIzaSyA1234567890abcdefghijklmnopqrstuvw rejected', ['AIzaSyA1234567890']],
  ['invite ci_0123456789abcdef0123456789abcdef not found', ['0123456789abcdef0123456789abcdef']],
  ['repo 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08 gone', ['9f86d081884c7d65']],
  ['secret AbCdEfGhIjKlMnOpQrStUvWxYz0123456789AbCdEf rejected', ['AbCdEfGhIjKlMnOpQrStUvWxYz0123456789']],
  ['request failed: password=hunter2hunter2 refused', ['hunter2hunter2']],
  ['bad -----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEF\n-----END PRIVATE KEY-----', ['MIIEvQIBADANBgkqhkiG9w0BAQEF']],
  ['load https://cxthub.io/alice/private-repo?tab=sessions failed', ['alice', 'private-repo', 'tab=sessions']],
  ['load https://github.com/alice/private-repo.git failed', ['alice', 'private-repo']],
  ['fetch https://user:pass@example.com/x failed', ['user:pass']],
  ['no repository at alice/private-repo', ['alice', 'private-repo']],
  ['no repository at alice/private-repo/sessions/sess-4f3a9c', ['alice', 'private-repo', 'sess-4f3a9c']],
  ['GET /alice/private-repo returned 404', ['alice', 'private-repo']],
  ['GET /api/v1/repos/0123abc/anchored-sessions/claude/sess-4f3a9c failed', ['0123abc', 'sess-4f3a9c']],
  ['invite alice@example.com failed', ['alice@example.com']],
];
for (const [input, canaries] of masked) {
  const out = redact(input);
  for (const canary of canaries) assert.ok(!out.includes(canary), `${canary} survived in: ${out} (from ${input})`);
}

// What a developer needs stays readable.
assert.equal(redact("Cannot read properties of undefined (reading 'map')"), "Cannot read properties of undefined (reading 'map')");
assert.equal(redact('Failed to fetch'), 'Failed to fetch');
assert.equal(redact('requires VITE_SOME_SETTING=bounded-documents-v1 or other-setting-v2'), 'requires VITE_SOME_SETTING=bounded-documents-v1 or other-setting-v2');
assert.equal(redact('Unexpected token < in JSON at position 0'), 'Unexpected token < in JSON at position 0');
assert.equal(redact('expected application/json but got text/html'), 'expected application/json but got text/html');
assert.ok(redact('Failed to fetch dynamically imported module: https://cxthub.io/assets/Foo-abc123.js').includes('[url]'));
assert.ok(redact('chunk /assets/Foo-abc123.js?x=1 failed').includes('/assets/Foo-abc123.js'));
assert.ok(!redact('chunk /assets/Foo-abc123.js?x=1 failed').includes('x=1'));
// An address of the app itself is reduced to its template.
assert.ok(redact('went to https://cxthub.io/alice/private-repo?tab=sessions').includes('/:owner/:repo'));

assert.equal(redact(''), '');
assert.ok(redact('x'.repeat(5000)).length <= 1025);
console.log('redact text: ok');
