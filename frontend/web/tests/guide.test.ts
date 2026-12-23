import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import type { GuideBlock, GuideStep } from '../src/guide.ts';
import { en } from '../src/i18n/locales/en.ts';
import { guide as english } from '../src/i18n/locales/guide.en.ts';
import { guide as korean } from '../src/i18n/locales/guide.ko.ts';
import { ko } from '../src/i18n/locales/ko.ts';

const commands = (step: GuideStep) => (typeof step.run === 'string' ? [step.run] : (step.run ?? []).map(([, command]) => command));

/** What a block is made of, without its words: the kind, how much there is of it, and what is typed. */
function made(block: GuideBlock): unknown {
  if (typeof block === 'string') return 'text';
  if ('list' in block) return ['list', block.list.length];
  if ('steps' in block) return ['steps', block.steps.map((step) => [commands(step), Boolean(step.see)])];
  if ('run' in block) return ['run', block.run];
  if ('table' in block) return ['table', block.table.head.length, block.table.rows.map((row) => row.length)];
  if ('ask' in block) return ['ask', block.ask.length];
  if ('note' in block) return ['note', block.text.length];
  return 'to' in block ? ['link', block.to] : 'title';
}

test('the guide says the same in both languages: its sections, their blocks and the commands', () => {
  const shape = (guide: typeof english) => guide.sections.map(({ id, blocks }) => [id, blocks.map(made)]);
  assert.deepEqual(shape(korean), shape(english));
  assert.equal(new Set(english.sections.map(({ id }) => id)).size, english.sections.length);
});

test('the guide names the buttons, tabs and lists as the app does', () => {
  for (const [guide, words] of [[english, en], [korean, ko]] as const) {
    const said = JSON.stringify(guide);
    const { anchored, createMenu, dashboard, github } = words;
    for (const label of [
      createMenu.repository, github.title, github.connect, github.pair, dashboard.members, dashboard.sessions, dashboard.createInvite,
      anchored.held, anchored.allSessions, anchored.branches, anchored.pulls, anchored.worktrees, anchored.summary, anchored.viewMode_prompts, anchored.fork,
      anchored.compareSet, anchored.writeNote, anchored.archiveSession, anchored.openOnGitHub.replace(/\s*\u2197\ufe0e?$/, ''),
      anchored.origin_cxt, anchored.origin_no_cxt, anchored.origin_unknown,
    ]) assert.ok(said.includes(`**${label}**`), label);
  }
});

test('the guide installs cxt as the app says it, and names the tools the MCP server has', () => {
  const said = JSON.stringify(english);
  for (const [, command] of readFileSync('src/components/SetupSteps.tsx', 'utf8').matchAll(/= '((?:curl|irm) [^']+)'/g)) assert.ok(said.includes(command), command);
  // The tools of docs/MCP.md, by name: the web app is also tested in a repository of its own, without that file.
  for (const tool of ['repository_list', 'session_list', 'session_read', 'session_commit', 'session_summaries', 'session_search']) assert.ok(said.includes(`\`${tool}\``), tool);
});
