// The connections page reads the connections again when the person comes back from GitHub's settings, also when
// those opened in a background tab or a window side by side, which never hide the page; a click on a link to GitHub
// starts the 5-second reads at once. Right after the GitHub account is verified, the page says to install the App.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { connectionsPollInterval, githubInstalled, githubResultKey, updatedPollFor, updatedPollMs, watchConnectionsPage } from '../src/github.ts';
import { en } from '../src/i18n/locales/en.ts';
import { ko } from '../src/i18n/locales/ko.ts';

function page() {
  const doc = Object.assign(new EventTarget(), { visibilityState: 'visible' as DocumentVisibilityState });
  const win = new EventTarget();
  let reads = 0, now = 1_000;
  const started: number[] = [];
  const watch = watchConnectionsPage({ doc: doc as never, win: win as never }, () => { reads++; }, at => { started.push(at); }, () => now);
  return { doc, win, watch, started, reads: () => reads, at: (t: number) => { now = t; } };
}

test('the window taking the focus reads the connections, as the tab being shown does', () => {
  const p = page();
  p.win.dispatchEvent(new Event('focus'));
  assert.equal(p.reads(), 1);
  p.doc.dispatchEvent(new Event('visibilitychange'));
  assert.equal(p.reads(), 2);
  p.doc.visibilityState = 'hidden';
  p.doc.dispatchEvent(new Event('visibilitychange'));
  assert.equal(p.reads(), 2, 'a hidden page does not read');
  assert.deepEqual(p.started, [], 'nothing polls before GitHub was opened');
  p.watch.stop();
  p.doc.visibilityState = 'visible';
  p.win.dispatchEvent(new Event('focus'));
  assert.equal(p.reads(), 2, 'no listener is left');
});

test('a click on a link to GitHub starts the 5-second reads at once, and they start again when the page is seen', () => {
  const p = page();
  p.watch.openedGitHub();
  assert.deepEqual(p.started, [1_000]);
  assert.equal(connectionsPollInterval(p.started[0], 1_000 + updatedPollFor - 1, false), updatedPollMs);
  assert.equal(connectionsPollInterval(p.started[0], 1_000 + updatedPollFor, false), false, 'two minutes, then as before');
  p.at(9_000);
  p.win.dispatchEvent(new Event('focus'));
  assert.deepEqual(p.started, [1_000, 9_000]);
  assert.equal(p.reads(), 1);
  p.win.dispatchEvent(new Event('focus'));
  assert.deepEqual(p.started, [1_000, 9_000], 'only the first return after the click starts them again');
  assert.equal(p.reads(), 2);
});

test('the page uses the watcher for each of its three links to GitHub', async () => {
  const { readFileSync } = await import('node:fs');
  const { resolve } = await import('node:path');
  const source = readFileSync(resolve(process.cwd(), 'src/components/GitHubConnections.tsx'), 'utf8');
  assert.match(source, /watchConnectionsPage\(\{ doc: document, win: window \}/);
  for (const key of ['github.addRepository', 'github.addOnGitHub', 'github.missingRepository']) {
    const at = source.indexOf(`t('${key}')`);
    assert.ok(at > 0, key);
    // The link's click handler, or the picker's `onOpen`, is on the same line as its label.
    const line = source.slice(source.lastIndexOf('\n', at), source.indexOf('\n', at));
    assert.match(line, /onClick=\{onOpenGitHub\}|onOpen: onOpenGitHub/, key);
  }
});

test('after the GitHub account is verified without an installation, the next step is to install the App', () => {
  assert.equal(githubResultKey('connected', null, false), 'github.callbackInstallNext');
  assert.equal(githubResultKey('connected', null, true), 'github.callbackSuccess');
  assert.equal(githubResultKey('connected', null), 'github.callbackSuccess');
  assert.equal(githubInstalled({ owners: [] }), false);
  assert.equal(githubInstalled({ owners: [{ connection: null } as never] }), false);
  assert.equal(githubInstalled({ owners: [{ connection: null } as never, { connection: { enabled: true } } as never] }), true);
  assert.match(en.github.callbackInstallNext, /install the GitHub App/);
  assert.doesNotMatch(en.github.callbackInstallNext, /^GitHub authorization verified\. Choose/);
  assert.match(ko.github.callbackInstallNext, /GitHub App/);
  assert.ok(ko.github.callbackInstallNext.includes(ko.github.connect));
  assert.ok(en.github.callbackInstallNext.includes(en.github.connect));
});
