import assert from 'node:assert/strict';
import { test } from 'node:test';
import { holdInteractions, runAnalytics, type AnalyticsSdk } from '../src/telemetry/analytics';
import { collectionStart } from '../src/telemetry/collectionStart';
import { CONSENT_KEY, setConsent } from '../src/telemetry/consent';
import { UNTOLD } from '../src/telemetry/routeTemplate';

// The interactions as the page asked for them, last: a form about the person holds them off (holdInteractions).
const settled = () => new Promise((resolve) => { setTimeout(resolve, 0); });

test('while a form about the person is open no click, heatmap or recording runs, whenever the SDK or the consent comes', async (t) => {
  const items = new Map<string, string>();
  const before = Object.getOwnPropertyDescriptor(globalThis, 'localStorage'), now = Date.now;
  Object.defineProperty(globalThis, 'localStorage', { value: { getItem: (k: string) => items.get(k) ?? null, setItem: (k: string, v: string) => { items.set(k, v); } }, configurable: true, writable: true });
  Date.now = () => collectionStart() + 86_400_000;
  t.after(() => { Date.now = now; if (before) Object.defineProperty(globalThis, 'localStorage', before); else Reflect.deleteProperty(globalThis, 'localStorage'); });

  let on: boolean | undefined;
  let stored: boolean | undefined;
  const sdk: AnalyticsSdk = {
    initPostHog: (_config, stores, _vitals, clicks) => { stored = stores; on = clicks; },
    setInteractions: (next) => { on = next; }, setStoresId: (next) => { stored = next; }, setSending: () => undefined, captureEvent: () => undefined, capturePageView: () => undefined,
  };
  let loaded = () => {};
  const start = () => runAnalytics({ key: 'k', host: 'https://ph.invalid' }, () => new Promise((resolve) => { loaded = () => resolve(sdk); }), { at: () => ({ pathname: '/settings/billing', search: '' }), onMove: () => undefined });

  // Open before the SDK has loaded.
  items.set(CONSENT_KEY, 'granted');
  const release = holdInteractions();
  start();
  loaded();
  await settled();
  assert.deepEqual([stored, on], [true, false], 'consent alone does not switch them on');
  release();
  assert.equal(on, true, 'closed: they come back');

  // Two at once: the last one that closes lets them on.
  const first = holdInteractions(), second = holdInteractions();
  assert.equal(on, false);
  first();
  assert.equal(on, false);
  second();
  assert.equal(on, true);

  // Consent withdrawn while it is open: they stay off.
  const withdrawn = holdInteractions();
  setConsent('denied');
  withdrawn();
  assert.equal(on, false);

  // Consent given beside the open form: off until it is closed.
  const given = holdInteractions();
  setConsent('granted');
  assert.deepEqual([stored, on], [true, false]);
  given();
  assert.equal(on, true);
});

test('a page of the guide that was chosen by an answer has no page view, and the pages after it have theirs', async (t) => {
  const items = new Map<string, string>();
  const before = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', { value: { getItem: (k: string) => items.get(k) ?? null, setItem: (k: string, v: string) => { items.set(k, v); } }, configurable: true, writable: true });
  t.after(() => { if (before) Object.defineProperty(globalThis, 'localStorage', before); else Reflect.deleteProperty(globalThis, 'localStorage'); });
  const views: string[] = [];
  let move = () => {};
  let at = { pathname: '/settings/billing', search: '' };
  const sdk: AnalyticsSdk = {
    initPostHog: () => undefined, setInteractions: () => undefined, setStoresId: () => undefined, setSending: () => undefined, captureEvent: () => undefined, capturePageView: (template) => { views.push(template); },
  };
  runAnalytics({ key: 'k', host: 'https://ph.invalid' }, async () => sdk, { at: () => at, onMove: (listener) => { move = listener; } });
  await settled();
  for (const [pathname, search] of [['/guide/secrets', `?${UNTOLD}`], ['/guide/secrets', ''], ['/guide/habits', '']]) {
    at = { pathname: pathname!, search: search! };
    move();
  }
  assert.deepEqual(views, ['/settings/billing', '/guide/habits']);
});
