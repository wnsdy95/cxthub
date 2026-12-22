import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const source = (path: string) => readFileSync(resolve(process.cwd(), path), 'utf8');

// One set of style sheets, the ones in src/ui: nothing beside it but the typefaces.
assert.deepEqual(readdirSync(resolve(process.cwd(), 'src')).filter((name) => name.endsWith('.css')), ['fonts.css']);
const sheets = readdirSync(resolve(process.cwd(), 'src/ui')).filter((name) => name.endsWith('.css'));
for (const name of sheets.filter((name) => name !== 'index.css')) assert.ok(source('src/ui/index.css').includes(`@import './${name}';`), `${name} is imported`);
// Every rule is in the one order of index.css: no layer puts some of them under the others.
assert.doesNotMatch(source('src/ui/index.css'), /@layer|layer\(/);
for (const name of sheets) {
  assert.doesNotMatch(source(`src/ui/${name}`), /(^|\n)\.side(?=[\s,{])/, 'generic .side layout selectors can collide with row state classes');
}
assert.doesNotMatch(source('src/components/Dashboard.tsx'), /<aside/);
