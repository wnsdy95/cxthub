import assert from 'node:assert/strict';
import { repositoryDetailsOpenByDefault } from '../src/store';

// The details panel stays as the person left it. Unless they chose, it is open on a wide screen and closed on a narrow
// one, where it would stand before the repository's sessions.
assert.equal(repositoryDetailsOpenByDefault(null, false), true);
assert.equal(repositoryDetailsOpenByDefault(null, true), false);
assert.equal(repositoryDetailsOpenByDefault('visible', true), true);
assert.equal(repositoryDetailsOpenByDefault('hidden', false), false);
assert.equal(repositoryDetailsOpenByDefault('something else', false), true);
console.log('repository details: open as left, else by the width of the screen');
