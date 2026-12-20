import assert from 'node:assert/strict';
import { CONSENT_KEY, closeConsent, consentChoice, consentShown, onConsentChange, privacySignal, readConsent, reopenConsent, setConsent, storesAnonymousId } from '../src/telemetry/consent';

// A Storage double: the tests run in Node, which has no localStorage of its own here.
class MemoryStorage {
  private items = new Map<string, string>();
  get length() { return this.items.size; }
  key(index: number) { return [...this.items.keys()][index] ?? null; }
  getItem(key: string) { return this.items.get(key) ?? null; }
  setItem(key: string, value: string) { this.items.set(key, String(value)); }
  removeItem(key: string) { this.items.delete(key); }
  clear() { this.items.clear(); }
}
const store = new MemoryStorage() as unknown as Storage;
(globalThis as { localStorage?: Storage }).localStorage = store;

// Privacy signals: Do Not Track in each of its spellings, and Global Privacy Control.
assert.equal(privacySignal({}, {}), false);
assert.equal(privacySignal({ doNotTrack: '1' }, {}), true);
assert.equal(privacySignal({ doNotTrack: 'yes' }, {}), true);
assert.equal(privacySignal({ doNotTrack: '0' }, {}), false);
assert.equal(privacySignal({ msDoNotTrack: '1' }, {}), true);
assert.equal(privacySignal({}, { doNotTrack: '1' }), true);
assert.equal(privacySignal({ globalPrivacyControl: true }, {}), true);
assert.equal(privacySignal({ globalPrivacyControl: false }, {}), false);

// The ID is stored only with consent, and never with a privacy signal.
assert.equal(storesAnonymousId(null, false), false);
assert.equal(storesAnonymousId('denied', false), false);
assert.equal(storesAnonymousId('granted', false), true);
assert.equal(storesAnonymousId('granted', true), false);

// No choice yet: none is read, and the choice is shown.
assert.equal(readConsent(store), null);
assert.equal(consentChoice(), null);
assert.equal(consentShown(), true);

// A choice is kept under its own key, tells its listeners, and closes the banner.
let heard = 0;
const stop = onConsentChange(() => { heard += 1; });
setConsent('granted');
assert.equal(store.getItem(CONSENT_KEY), 'granted');
assert.equal(consentChoice(), 'granted');
assert.equal(consentShown(), false);
assert.equal(heard, 1);

// The footer link shows it again; closing it changes nothing.
reopenConsent();
assert.equal(consentShown(), true);
closeConsent();
assert.equal(consentShown(), false);
assert.equal(consentChoice(), 'granted');

// Withdrawing is a choice like any other.
setConsent('denied');
assert.equal(store.getItem(CONSENT_KEY), 'denied');
assert.equal(storesAnonymousId(), false);
stop();
setConsent('granted');
assert.equal(heard, 4, 'a listener that stopped is not called');

// Anything else in the key is no choice.
store.setItem(CONSENT_KEY, 'alice');
assert.equal(readConsent(store), null);

// Blocked storage: reading gives no choice and writing does not throw.
const blocked = { getItem() { throw new Error('blocked'); }, setItem() { throw new Error('blocked'); } } as unknown as Storage;
assert.equal(readConsent(blocked), null);
assert.doesNotThrow(() => setConsent('denied', blocked));
console.log('analytics consent: ok');
