import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { askBeforeLeaving, unsaved } from '../src/leaving.ts';
import { ahead } from '../src/ahead.ts';
import { onPartsRead, part, partsRead, waitForPart, warm } from '../src/onDemand.ts';
import { mayReload, type Deployed } from '../src/reload.ts';

function browser(over: Partial<Deployed> = {}): Deployed {
  const kept = new Map<string, string>();
  return {
    build: '/assets/index-old.js',
    page: async () => '<div id="root"></div><script src="/assets/index-new.js"></script>',
    away: async () => [],
    wait: async () => undefined,
    store: () => ({ getItem: (key) => kept.get(key) ?? null, setItem: (key, value) => { kept.set(key, value); } }),
    unsaved: () => false,
    ...over,
  };
}

test('a page of an older build may be loaded again: at once, once more after a second, and no more for that build', async () => {
  let waited = 0;
  const old = browser({ wait: async () => { waited++; } });
  assert.equal(await mayReload(old), true);
  assert.equal(waited, 0);
  assert.equal(await mayReload(old), true);
  assert.equal(waited, 1);
  assert.equal(await mayReload(old), false);
  assert.equal(waited, 1);
  assert.equal(await mayReload({ ...old, build: '/assets/index-later.js' }), true);
  assert.equal(await mayReload(old), false, 'two builds that take turns end it too');
});

test('files on their way are asked for each second, only those that were missing, and the page is loaded again when they are there', async () => {
  const asked: (string[] | undefined)[] = [];
  const left = [['a.js', 'b.css'], ['b.css'], []];
  let waited = 0;
  const now = browser({ build: '/assets/index-new.js', away: async (files) => { asked.push(files); return left.shift()!; }, wait: async () => { waited++; } });
  assert.equal(await mayReload(now), true);
  assert.deepEqual(asked, [undefined, ['a.js', 'b.css'], ['b.css']]);
  assert.equal(waited, 2);
});

test('files that do not come are left to the reader after five seconds, and so is a page whose files the network lost', async () => {
  let waited = 0;
  const wait = async () => { waited++; };
  assert.equal(await mayReload(browser({ build: '/assets/index-new.js', away: async () => ['a.js'], wait })), false);
  assert.equal(waited, 5);
  assert.equal(await mayReload(browser({ build: '/assets/index-new.js', away: async () => { throw new TypeError('offline'); }, wait })), false);
  assert.equal(waited, 5);
});

test('a server that is behind serves the build before: the page waits for the files of its own', async () => {
  const pages = ['old', 'old', 'new', 'new'].map((name) => `<div id="root"></div><script src="/assets/index-${name}.js"></script>`);
  const left = [['a.js'], []];
  const now = browser({ build: '/assets/index-new.js', page: async () => pages.shift()!, away: async () => left.shift()! });
  assert.equal(await mayReload(now), true, 'another build is served');
  assert.equal(await mayReload(now), true, 'its own files came');
  assert.equal(pages.length, 0);
  assert.equal(await mayReload(now), false);
});

test('a file that came while the page looked for it: the page is loaded again at once', async () => {
  assert.equal(await mayReload(browser({ build: '/assets/index-new.js', wait: () => assert.fail('waited') })), true);
});

test('a page is not loaded again without an answer, or where that cannot be remembered', async () => {
  assert.equal(await mayReload(browser({ page: async () => 'Bad gateway' })), false);
  assert.equal(await mayReload(browser({ page: async () => { throw new TypeError('offline'); } })), false);
  assert.equal(await mayReload(browser({ store: () => { throw new Error('denied'); } })), false);
});

test('a page with changes that are not saved is not loaded again', async () => {
  Object.assign(globalThis, { window: { addEventListener() {}, removeEventListener() {} }, location: { pathname: '/', search: '' } });
  try {
    const old = browser({ unsaved });
    const end = askBeforeLeaving(() => undefined);
    assert.equal(await mayReload(old), false);
    end();
    assert.equal(await mayReload(old), true);
  } finally {
    Reflect.deleteProperty(globalThis, 'window');
    Reflect.deleteProperty(globalThis, 'location');
  }
});

test('a file is read once, early for the addresses that show it, and again after a failure', async () => {
  let read = 0;
  let gone = true;
  const billing = part((route) => route?.kind === 'account' && route.section === 'billing', async () => {
    read++;
    if (gone) throw new Error('gone');
    return 'page';
  });
  warm('/settings/account');
  warm('https://example.com/settings/billing');
  assert.equal(read, 0);
  warm('/settings/billing?tier=pro#plans');
  assert.equal(read, 1);
  await assert.rejects(billing.load());
  gone = false;
  warm('/settings/billing');
  assert.equal(read, 1, 'after a failure in the background only the page asks');
  assert.equal(await billing.load(), 'page');
  assert.equal(billing.now, 'page');
  await billing.load();
  assert.equal(read, 2);
});

test('a file is read ahead when the browser is idle, once, not for a reader who saves data, and its failure is no error', async () => {
  let read = 0;
  const lost = async () => { read++; throw new TypeError('left the page'); };
  const waits: (() => void)[] = [];
  const idle = (then: () => void) => { waits.push(then); };
  ahead(lost, { saveData: true, idle });
  assert.equal(waits.length, 0);
  ahead(lost, { saveData: false, idle });
  assert.equal(read, 0);
  waits[0]();
  await new Promise((resolve) => { setImmediate(resolve); }); // An unhandled rejection would end the run here.
  assert.equal(read, 1);
});

test('a page that waits for its file does not count as read', () => {
  const said: boolean[] = [];
  const end = onPartsRead(() => said.push(partsRead()));
  const first = waitForPart(), second = waitForPart();
  first();
  second();
  end();
  assert.deepEqual(said, [false, false, false, true]);
});

test('the file that speaks when the app cannot begin has no syntax newer than ES2019: nothing builds it, and old browsers read it', () => {
  const code = readFileSync('public/start-watch.js', 'utf8').replace(/^\s*\/\/.*$/gm, '');
  assert.doesNotMatch(code, /\?\?|\?\.[^\d]|\|\|=|&&=|\bawait using\b|#\w+\s*[(=;]/);
});
