import assert from 'node:assert/strict';
import { test } from 'node:test';
import { translate } from '../src/i18n';
import { readToolsUsed, toolsUsed, type ToolsCounted } from '../src/toolsUsed';

const NOTHING = { mcp: [], skills: [], plugins: [] };

test('Claude Code: servers and skills go by their names with their calls, and both kinds of name tell the plugins', () => {
  assert.deepEqual(toolsUsed([{
    mcp: [{ name: 'claude_ai_Gmail', calls: 1 }, { name: 'plugin_code-review_issue_tracker', calls: 4 }],
    skills: [{ name: 'pdf', calls: 6 }, { name: 'code-review:security', calls: 2 }, { name: 'docs:write', calls: 1 }],
  }]), {
    mcp: [{ name: 'issue_tracker', calls: 4 }, { name: 'claude_ai_Gmail', calls: 1 }],
    skills: [{ name: 'pdf', calls: 6 }, { name: 'code-review:security', calls: 2 }, { name: 'docs:write', calls: 1 }],
    plugins: [{ name: 'code-review', calls: 6 }, { name: 'docs', calls: 1 }],
  });
});

test('Codex: a server goes by its name, and nothing says a skill or a plugin', () => {
  assert.deepEqual(toolsUsed([{ mcp: [{ name: 'docs', calls: 2 }, { name: 'cxthub', calls: 2 }], skills: [] }]),
    { mcp: [{ name: 'cxthub', calls: 2 }, { name: 'docs', calls: 2 }], skills: [], plugins: [] });
});

test('a server is a plugin\'s only when its name says which plugin and which server', () => {
  for (const name of ['plugin', 'plugin_', 'plugin_review', 'plugin__review', 'my_plugin_review_slack']) {
    assert.deepEqual(toolsUsed([{ mcp: [{ name, calls: 1 }], skills: [] }]), { ...NOTHING, mcp: [{ name, calls: 1 }] }, name);
  }
});

test('a skill of a folder of the repository names no plugin', () => {
  const skills = [{ name: 'apps/web:deploy', calls: 2 }, { name: 'pdf', calls: 1 }];
  assert.deepEqual(toolsUsed([{ mcp: [], skills }]), { ...NOTHING, skills });
});

test('two servers that would go by one name stay two', () => {
  const { mcp, plugins } = toolsUsed([{ mcp: [{ name: 'slack', calls: 1 }, { name: 'plugin_chat_slack', calls: 2 }, { name: 'plugin_review_slack', calls: 3 }], skills: [] }]);
  assert.deepEqual(mcp.map(({ name }) => name), ['review:slack', 'chat:slack', 'slack']);
  assert.deepEqual(plugins, [{ name: 'review', calls: 3 }, { name: 'chat', calls: 2 }]);
});

test('the count of a long segment comes in several answers, which add up; nothing used is nothing', async () => {
  const answers: Record<number, ToolsCounted> = {
    20: { mcp: [{ name: 'docs', calls: 1 }], skills: [], next: 30 },
    30: { mcp: [], skills: [{ name: 'pdf', calls: 1 }], next: 45 },
    45: { mcp: [{ name: 'docs', calls: 2 }], skills: [{ name: 'pdf', calls: 1 }], next: -1 },
  };
  const asked: [number, number][] = [];
  const read = async (offset: number, end: number) => { asked.push([offset, end]); return answers[offset]; };
  assert.deepEqual(await readToolsUsed(read, [[20, 60]]), { mcp: [{ name: 'docs', calls: 3 }], skills: [{ name: 'pdf', calls: 2 }], plugins: [] });
  assert.deepEqual(asked, [[20, 60], [30, 60], [45, 60]]);
  assert.deepEqual(await readToolsUsed(async () => ({ mcp: [], skills: [], next: -1 }), [[0, 3]]), NOTHING);
});

test('a segment that is shown with something left out is counted stretch by stretch', async () => {
  const asked: [number, number][] = [];
  const read = async (offset: number, end: number): Promise<ToolsCounted> => {
    asked.push([offset, end]);
    return { mcp: [{ name: 'docs', calls: end - offset }], skills: [], next: offset === 20 ? 22 : -1 };
  };
  assert.deepEqual((await readToolsUsed(read, [[20, 25], [30, 34]])).mcp, [{ name: 'docs', calls: 5 + 3 + 4 }]);
  assert.deepEqual(asked, [[20, 25], [22, 25], [30, 34]], 'nothing is asked for what is left out');
  assert.deepEqual(await readToolsUsed(read, []), NOTHING);
});

test('a count that cannot be finished is no count', async () => {
  const good: ToolsCounted = { mcp: [{ name: 'docs', calls: 1 }], skills: [], next: 5 };
  await assert.rejects(readToolsUsed(async offset => { if (offset) throw new Error('refused'); return good; }, [[0, 9]]), /refused/);
  await assert.rejects(readToolsUsed(async () => good, [[5, 9]]), /Invalid count/, 'an answer that does not go on');
  for (const answer of [null, [], {}, { mcp: [], skills: [] }, { mcp: [], skills: null, next: -1 }]) {
    await assert.rejects(readToolsUsed(async () => answer as unknown as ToolsCounted, [[0, 9]]), /Invalid count/);
  }
});

test('calls are counted in both languages', () => {
  assert.deepEqual([1, 12].map(count => translate('en', 'anchored.usedCalls', { count })), ['1 call', '12 calls']);
  assert.match(translate('ko', 'anchored.usedCalls', { count: 12 }), /^12\S$/);
});
