import assert from 'node:assert/strict';
import test from 'node:test';
import { firstLoadFaults } from './first-load.mjs';

const limit = { ceiling: 1000, modules: ['src/App.tsx', 'react'] };

test('a build at the ceiling passes, whatever modules it holds', () => {
  assert.deepEqual(firstLoadFaults({ app: 600, texts: { en: 300, ko: 400 }, modules: { 'src/App.tsx': 10, 'src/new.ts': 10 } }, limit), []);
});

test('over the ceiling the languages and the modules that came in are named, the largest first', () => {
  const said = firstLoadFaults({ app: 650, texts: { en: 300, ko: 400 }, modules: { react: 900, 'src/small.ts': 10, 'src/large.ts': 5000 } }, limit).join('\n');
  assert.match(said, /\(ko\)/);
  assert.doesNotMatch(said, /\(en\)/);
  assert.match(said, /5\.0 kB src\/large\.ts\n.*src\/small\.ts/);
  assert.doesNotMatch(said, / react/);
});

test('growth without a new module is said as such', () => {
  assert.match(firstLoadFaults({ app: 900, texts: { en: 300 }, modules: { react: 900 } }, limit).join('\n'), /No module came/);
});
