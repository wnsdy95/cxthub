import assert from 'node:assert/strict';
import { initialLocale } from '../src/i18n';

// English is the default for everyone: the browser's language is not consulted, only a saved choice.
const store = new Map<string, string>();
Object.defineProperty(globalThis, 'localStorage', {
  configurable: true,
  value: { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v) },
});
Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { language: 'ko-KR', languages: ['ko-KR', 'ko'] } });

assert.equal(initialLocale(), 'en');
store.set('cxt.locale', 'ko');
assert.equal(initialLocale(), 'ko');
store.set('cxt.locale', 'en');
assert.equal(initialLocale(), 'en');
store.set('cxt.locale', 'fr');
assert.equal(initialLocale(), 'en');

// Storage that throws (blocked site data) falls back to English.
Object.defineProperty(globalThis, 'localStorage', {
  configurable: true,
  value: { getItem: () => { throw new Error('blocked'); } },
});
assert.equal(initialLocale(), 'en');
