// Upload tokens: the web tells a cloud environment the header and host cxt sends the token to, and a setup
// script line that sets up the repository's checkout; it names the header and variable cxt reads.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { cloudSetupScript, repositoryAddress, UPLOAD_TOKEN_ENV, UPLOAD_TOKEN_HEADER, uploadTokenHost } from '../src/uploadTokens.ts';

test('the header and variable are the ones cxt and the server read', () => {
  const server = readFileSync(path.join(process.cwd(), '../../backend/internal/adapters/delivery/http/upload_token.go'), 'utf8');
  const cli = readFileSync(path.join(process.cwd(), '../../cli/internal/adapters/authcfg/upload.go'), 'utf8');
  assert.match(server, new RegExp(`UploadTokenHeader = "${UPLOAD_TOKEN_HEADER}"`));
  assert.match(cli, new RegExp(`UploadTokenEnv = "${UPLOAD_TOKEN_ENV}"`));
});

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
