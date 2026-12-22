// After GitHub sends the browser back, the connections page says why a connection did not complete, one
// message for each reason the server gives (backend/internal/domain/github_failure.go), in both languages.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { githubResultKey } from '../src/github.ts';
import { en } from '../src/i18n/locales/en.ts';
import { ko } from '../src/i18n/locales/ko.ts';

const reasons = ['state', 'code_refused', 'app_auth', 'github_unavailable', 'installation', 'permission', 'changed', 'account_taken', 'another_account'];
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

// GitHub sends the browser back after the installation's settings were saved ("Redirect on update").
test('a return after the installation settings were saved is told in both languages', () => {
  assert.equal(githubResultKey('updated', null), 'github.updated');
  for (const key of ['updated', 'savedTitle', 'savedClose', 'savedElsewhere', 'addRepository', 'pickerEmpty', 'installChoiceHint', 'suggestedTitle', 'suggestedHint', 'pair', 'pairOne', 'toAddTitle', 'toAddHint', 'addOnGitHub'] as const) {
    assert.ok(en.github[key] && ko.github[key], key);
  }
  assert.match(en.github.installChoiceHint, /All repositories/);
  assert.match(en.github.toAddHint, /\{account\}/);
  assert.match(ko.github.toAddHint, /\{account\}/);
});

test('a GitHub remote is read in its HTTPS, SSH and scp forms, and other hosts are not GitHub', async () => {
  const { githubRemoteName } = await import('../src/github.ts');
  for (const remote of ['https://github.com/Alex/Tools.git', 'https://alex:secret@github.com/alex/tools', 'git@github.com:alex/tools.git', 'ssh://git@github.com/alex/tools.git', 'github.com:alex/tools', 'https://github.com/alex/tools/']) {
    assert.equal(githubRemoteName(remote), 'alex/tools', remote);
  }
  for (const remote of ['https://gitlab.com/alex/tools.git', 'https://github.com.evil.test/alex/tools', 'https://github.com/alex', '', null, undefined, 'https://github.com/alex/tools/tree/main']) {
    assert.equal(githubRemoteName(remote), null, String(remote));
  }
});

test('only repositories in the installation account that it does not reach yet are offered to add on GitHub', async () => {
  const { repositoriesToAdd } = await import('../src/github.ts');
  const connection = { installation: { login: 'Alex' }, repositories: [{ full_name: 'alex/reached' }] };
  const repos = [
    { id: 'r1', git_remote_url: 'git@github.com:alex/reached.git' },
    { id: 'r2', git_remote_url: 'https://github.com/alex/new-one.git' },
    { id: 'r3', git_remote_url: 'https://github.com/someone-else/tools.git' },
    { id: 'r4', git_remote_url: 'https://gitlab.com/alex/new-two.git' },
    { id: 'r5', git_remote_url: 'https://github.com/alex/paired-elsewhere.git' },
    { id: 'r6' },
  ];
  assert.deepEqual(repositoriesToAdd(connection, repos, new Set(['r5'])).map((r) => r.id), ['r2']);
  assert.deepEqual(repositoriesToAdd({ installation: { login: '' }, repositories: [] }, repos, new Set()), []);
});

test('a pairing is suggested only where exactly one unpaired repository has that Git remote', async () => {
  const { suggestedPairings } = await import('../src/github.ts');
  const remaining = [{ id: 1, full_name: 'alex/one' }, { id: 2, full_name: 'alex/two' }, { id: 3, full_name: 'alex/three' }];
  const repos = [
    { id: 'a', git_remote_url: 'https://github.com/alex/one.git' },
    { id: 'b', git_remote_url: 'git@github.com:alex/two.git' },
    { id: 'c', git_remote_url: 'https://github.com/alex/two' },
    { id: 'd', git_remote_url: 'https://github.com/alex/three' },
  ];
  assert.deepEqual(suggestedPairings(remaining, repos, new Set(['d'])).map((p) => [p.remote.id, p.repo.id]), [[1, 'a']]);
});

test('the page reads every 5 seconds for 2 minutes after a return, then as before', async () => {
  const { connectionsPollInterval } = await import('../src/github.ts');
  assert.equal(connectionsPollInterval(1_000, 1_000, false), 5_000);
  assert.equal(connectionsPollInterval(1_000, 120_999, false), 5_000);
  assert.equal(connectionsPollInterval(1_000, 121_000, false), false);
  assert.equal(connectionsPollInterval(1_000, 121_000, true), 30_000);
  assert.equal(connectionsPollInterval(null, 0, true), 30_000);
  assert.equal(connectionsPollInterval(null, 0, false), false);
});
