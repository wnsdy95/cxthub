import assert from 'node:assert/strict';
import { chooseOpener } from '../src/opener';

// What opened a sheet: the focused control, or the clicked one where the click gave it no focus (Safari).
const node = (...inside: unknown[]) => { const self = { contains: (other: unknown) => other === self || inside.includes(other) }; return self; };
const button = node(); const box = node(button); const other = node();
assert.equal(chooseOpener(button, null), button, 'the page has the focus: the clicked button');
assert.equal(chooseOpener(button, box), button, 'a box around the button has the focus: the clicked button');
assert.equal(chooseOpener(button, button), button);
assert.equal(chooseOpener(button, other), other, 'the keyboard went on to another control since');
assert.equal(chooseOpener(null, other), other);
assert.equal(chooseOpener(null, null), null);
console.log('ok - what opened a sheet');
