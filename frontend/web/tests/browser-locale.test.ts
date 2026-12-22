import assert from 'node:assert/strict';
import { browserLocale, startLanguage } from '../src/i18n';

// The browser's first preferred language decides: Korean for Korean, English for every other language.
const browser = (language: string | undefined, languages?: string[]) =>
  Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { language, languages } });
for (const [first, rest, shown] of [
  ['ko-KR', ['ko-KR', 'ko', 'en'], 'ko'],
  ['ko', ['ko'], 'ko'],
  ['en-US', ['en-US', 'en'], 'en'],
  ['ja-JP', ['ja-JP', 'ja'], 'en'],
  ['en', ['en', 'ko'], 'en'],
  // Konkani and a list that is not there.
  ['kok-IN', ['kok-IN'], 'en'],
  ['ko-KR', undefined, 'ko'],
  ['ko-KR', [], 'ko'],
  [undefined, undefined, 'en'],
] as const) {
  browser(first, rest && [...rest]);
  assert.equal(browserLocale(), shown, `${first} of ${rest?.join(', ')}`);
}

// A choice saved by an earlier version does not count, and is removed once at the start.
const store = new Map([['cxt.locale', 'ko'], ['cxt.theme', 'dark']]);
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: (k: string) => store.get(k) ?? null, removeItem: (k: string) => void store.delete(k) } });
const root = { lang: 'en' };
Object.defineProperty(globalThis, 'document', { configurable: true, value: { documentElement: root } });
browser('en-US', ['en-US']);
startLanguage();
assert.equal(root.lang, 'en');
assert.deepEqual([...store.keys()], ['cxt.theme']);

// Storage that throws (blocked site data) changes nothing.
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { removeItem: () => { throw new Error('blocked'); } } });
browser('ko-KR', ['ko-KR']);
startLanguage();
assert.equal(root.lang, 'ko');
// The runner loads every test into one process.
delete (globalThis as { document?: unknown }).document;
delete (globalThis as { localStorage?: unknown }).localStorage;
console.log('browser locale: ok');
