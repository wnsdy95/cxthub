// After GitHub sends the browser back, the connections page says why a connection did not complete, one
// message for each reason the server gives (backend/internal/domain/github_failure.go), in both languages.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { githubResultKey } from '../src/github.ts';
import { en } from '../src/i18n/locales/en.ts';
import { ko } from '../src/i18n/locales/ko.ts';

const reasons = ['state', 'code_refused', 'app_auth', 'github_unavailable', 'installation', 'permission', 'changed'];
const text = (locale: typeof en, key: string) => key.split('.').reduce<any>((at, part) => at?.[part], locale) as string | undefined;

test('each failure reason has its own message in English and Korean', () => {
  const keys = reasons.map((reason) => githubResultKey('failed', reason));
  assert.equal(new Set(keys).size, reasons.length);
  for (const key of [...keys, githubResultKey('cancelled', null), githubResultKey('failed', 'other'), githubResultKey('failed', null)]) {
    assert.ok(key && text(en, key) && text(ko, key), String(key));
  }
  assert.equal(githubResultKey('failed', 'something-new'), 'github.callbackFailed');
  assert.equal(githubResultKey(null, null), null);
  assert.equal(githubResultKey('connected', null), 'github.callbackSuccess');
});

test('a problem on CXTHub’s or GitHub’s side does not send the person to another account', () => {
  for (const reason of ['app_auth', 'github_unavailable']) {
    const key = githubResultKey('failed', reason)!;
    assert.doesNotMatch(text(en, key)!, /account that|sign(ed)? in/i);
    assert.match(text(en, key)!, /try again/i);
  }
  assert.match(text(en, githubResultKey('failed', 'app_auth')!)!, /CXTHub’s side/);
  assert.match(text(ko, githubResultKey('failed', 'app_auth')!)!, /CXTHub \uCABD/);
});

// An installation on selected repositories only reaches a new repository once it is added in the installation's
// settings on GitHub; the page links there, under the account the App is installed on.
test('the installation settings on GitHub are linked under the account the App is installed on', async () => {
  const { installationSettingsURL } = await import('../src/github.ts');
  assert.equal(installationSettingsURL({ id: 17, login: 'acme', kind: 'Organization' }), 'https://github.com/organizations/acme/settings/installations/17');
  assert.equal(installationSettingsURL({ id: 18, login: 'alex', kind: 'User' }), 'https://github.com/settings/installations/18');
  assert.equal(installationSettingsURL({ id: 19, login: 'acme', kind: '' }), 'https://github.com/settings/installations');
  for (const key of ['noRemoteRepositories', 'installationSettings', 'missingRepository', 'pendingLists'] as const) {
    assert.ok(en.github[key] && ko.github[key], key);
  }
});
