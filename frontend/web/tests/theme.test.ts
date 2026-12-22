import assert from 'node:assert/strict';
import { applyTheme, themeFromStored } from '../src/theme';

assert.equal(themeFromStored('dark'), 'dark');
assert.equal(themeFromStored('light'), 'light');
for (const other of [null, '', 'auto', 'blue', 'DARK']) assert.equal(themeFromStored(other), 'auto', String(other));
const attributes = new Map<string, string>();
const root = { setAttribute: (name: string, value: string) => attributes.set(name, value), removeAttribute: (name: string) => attributes.delete(name) } as unknown as HTMLElement;
applyTheme('dark', root);
assert.equal(attributes.get('data-theme'), 'dark');
applyTheme('auto', root);
assert.equal(attributes.has('data-theme'), false, 'Auto leaves the choice to the system');
console.log('theme: Auto, Light and Dark, and Auto for anything else');
