import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { test } from 'node:test';

// CI runs the browser tests in parts that name the projects they run. A project no part names, or a part that is
// missing of one that is divided, would leave tests out without a word.

// The frontend's own export holds no .github of the monorepo: there this check is skipped.
const workflow = resolve(process.cwd(), '../../.github/workflows/ci.yml');
const noWorkflow = existsSync(workflow) ? false : 'the monorepo\'s workflow is not part of the component export';

test('the parts of the browser tests in CI hold every project, and every share of one', { skip: noWorkflow }, () => {
  const parts = [...readFileSync(workflow, 'utf8').matchAll(/\{ part: \d+, tests: "([^"]+)" \}/g)].map((found) => found[1]!);
  const shares = new Map<string, string[]>();
  for (const part of parts) {
    const share = part.match(/--shard=(\S+)/)?.[1] ?? '1/1';
    for (const [, project] of part.matchAll(/--project=(\S+)/g)) shares.set(project!, [...(shares.get(project!) ?? []), share]);
  }
  const projects = [...readFileSync(resolve(process.cwd(), 'playwright.config.ts'), 'utf8').matchAll(/^ {6}name: '([^']+)',\n {6}(?:test|grep)/gm)].map((found) => found[1]!);
  assert.ok(projects.length >= 3, `only ${projects.join(', ')} found in playwright.config.ts`);
  assert.deepEqual([...shares.keys()].sort(), [...projects].sort());
  for (const [project, held] of shares) {
    const of = held[0]!.split('/')[1]!;
    assert.deepEqual([...held].sort(), Array.from({ length: Number(of) }, (_, at) => `${at + 1}/${of}`), project);
  }
});
