import assert from 'node:assert/strict';
import { appendFileSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { problems, writeCopies } from './design-system.mjs';

const commit = 'a'.repeat(40);

function copies(t) {
  const dir = mkdtempSync(path.join(tmpdir(), 'cxt-design-test-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeCopies(dir, commit, (source) => Buffer.from(`contents of ${source}\n`));
  return dir;
}

test('copies as they were written have no problem', (t) => {
  assert.deepEqual(problems(copies(t)), []);
});

test('a copy edited by hand is named with its source and commit', (t) => {
  const dir = copies(t);
  appendFileSync(path.join(dir, 'tokens.css'), ' ');
  assert.deepEqual(problems(dir), [`tokens.css differs from tokens/tokens.css at ${commit}`]);
});

test('a missing copy, a file that is no copy and an unreadable pin are found', (t) => {
  const dir = copies(t);
  rmSync(path.join(dir, 'SPEC.md'));
  writeFileSync(path.join(dir, 'extra.css'), '');
  assert.deepEqual(problems(dir), ['SPEC.md is missing', 'extra.css is not a file of the design system\'s copy']);
  writeFileSync(path.join(dir, 'pin.json'), '{');
  assert.match(problems(dir)[0], /pin\.json cannot be read/);
});
