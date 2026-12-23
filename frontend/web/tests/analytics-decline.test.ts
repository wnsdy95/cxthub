import assert from 'node:assert/strict';
import { test } from 'node:test';
import { runAnalytics, type AnalyticsSdk } from '../src/telemetry/analytics';
import { CONSENT_KEY, analyticsDeclined, followOtherTabs, setConsent } from '../src/telemetry/consent';
import { track } from '../src/telemetry/events';

// A page double: the choice in localStorage, an address, and the events other tabs send. Nothing else is global: the
// tests share one process.
const items = new Map<string, string>();
const store = { getItem: (k: string) => items.get(k) ?? null, setItem: (k: string, v: string) => { items.set(k, v); } } as unknown as Storage;
let pathname = '/pricing';
let moved = () => {};
const page = { at: () => ({ pathname, search: '' }), onMove: (listener: () => void) => { moved = listener; } };
const go = (path: string) => { pathname = path; moved(); };
let otherTab = (_event: { key: string | null }) => {};
const tabs = { addEventListener: (_kind: string, listener: unknown) => { otherTab = listener as typeof otherTab; } } as Pick<Window, 'addEventListener'>;
const settled = () => new Promise((resolve) => { setTimeout(resolve, 0); });

let calls: string[] = [];
let loads = 0;
const sdk: AnalyticsSdk = {
  initPostHog: (_config, stores) => { calls.push(`init ${stores}`); },
  setInteractions: (on) => { calls.push(`interactions ${on}`); },
  setStoresId: (on) => { calls.push(`stores ${on}`); },
  setSending: (on) => { calls.push(`sending ${on}`); },
  captureEvent: (event) => { calls.push(event); },
  capturePageView: (template) => { calls.push(`view ${template}`); },
};
const load = async () => { loads += 1; return sdk; };
const taken = () => { const now = calls; calls = []; return now; };
const click = () => track('auth_opened', { mode: 'signup', source: 'gate' });

assert.equal(analyticsDeclined(null), false, 'no answer is not a refusal');
assert.equal(analyticsDeclined('granted'), false);
assert.equal(analyticsDeclined('denied'), true);

test('nothing goes to PostHog while the choice is Decline', async (t) => {
  const before = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', { value: store, configurable: true, writable: true });
  t.after(() => { if (before) Object.defineProperty(globalThis, 'localStorage', before); else Reflect.deleteProperty(globalThis, 'localStorage'); });
  // Declined on an earlier visit: the SDK is not even loaded, and no event is kept for later.
  items.set(CONSENT_KEY, 'denied');
  followOtherTabs(tabs);
  runAnalytics({ key: 'k', host: 'https://ph.invalid' }, load, page);
  click();
  go('/legal/terms');
  await settled();
  assert.equal(loads, 0);
  assert.deepEqual(taken(), []);

  // Accepting loads it once and counts the page the visitor is on, not what came before.
  setConsent('granted');
  await settled();
  assert.equal(loads, 1);
  assert.deepEqual(taken(), ['init true', 'view /legal/terms']);
  click();
  go('/pricing');
  assert.deepEqual(taken(), ['auth_opened', 'view /pricing']);

  // Declining stops everything: clicks and the recording, the stored ID, and last every request.
  setConsent('denied');
  assert.deepEqual(taken(), ['interactions false', 'stores false', 'sending false']);
  click();
  go('/legal/refund');
  setConsent('denied');
  assert.deepEqual(taken(), []);

  // Accepting again resumes in the same page, without a second SDK.
  setConsent('granted');
  const resumed = taken();
  assert.equal(resumed[0], 'sending true');
  assert.equal(resumed[1], 'stores true');
  assert.equal(resumed.at(-1), 'view /legal/refund');
  assert.equal(loads, 1);

  // A refusal in another tab counts here too.
  items.set(CONSENT_KEY, 'denied');
  otherTab({ key: CONSENT_KEY });
  assert.ok(taken().includes('sending false'));
  click();
  assert.deepEqual(taken(), []);
});
