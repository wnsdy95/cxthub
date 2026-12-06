// Upload tokens: the web tells a cloud environment the header and host cxt sends the token to, and a setup
// script line that sets up the repository's checkout. That it names the header and variable cxt reads is
// checked in the monorepo (cli/internal/adapters/backendclient/upload_token_parity_test.go).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { cloudSetupScript, repositoryAddress, uploadTokenHost } from '../src/uploadTokens.ts';

test('the secret goes on the host cxt uploads to: the repository address’s own', () => {
  assert.equal(uploadTokenHost('https://cxthub.io'), 'cxthub.io');
  assert.equal(uploadTokenHost('http://localhost:5173'), 'localhost:5173');
  assert.equal(repositoryAddress('https://cxthub.io/', 'acme', 'tool'), 'https://cxthub.io/acme/tool');
});

test('the setup script line installs cxt and sets up the checkout', () => {
  const line = cloudSetupScript('https://cxthub.io', 'acme', 'tool');
  assert.match(line, /^curl -fsSL https:\/\/raw\.githubusercontent\.com\/wnsdy95\/cxthub\/main\/distrib\/install \| sh && cd tool && cxt setup https:\/\/cxthub\.io\/acme\/tool$/);
  assert.match(cloudSetupScript('https://cxthub.io', 'acme', 'tool', "my folder's"), /cd 'my folder'\\''s' &&/);
});
