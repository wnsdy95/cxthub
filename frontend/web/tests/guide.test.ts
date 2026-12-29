import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import test from 'node:test';
import type { GuideBlock, GuideScreen, GuideShot, GuideStep } from '../src/guide.ts';
import { en } from '../src/i18n/locales/en.ts';
import { guide as english } from '../src/i18n/locales/guide.en.ts';
import { guide as korean } from '../src/i18n/locales/guide.ko.ts';
import { ko } from '../src/i18n/locales/ko.ts';

const commands = (step: GuideStep) => (typeof step.run === 'string' ? [step.run] : (step.run ?? []).map(([, command]) => command));

/** What a block is made of, without its words: the kind, how much there is of it, and what is typed. */
function made(block: GuideBlock): unknown {
  if (typeof block === 'string') return 'text';
  if ('list' in block) return ['list', block.list.length];
  if ('steps' in block) return ['steps', block.steps.map((step) => [commands(step), Boolean(step.see), (step.look ?? []).map(made)])];
  if ('shot' in block) return ['shot', block.shot, (block.points ?? []).length];
  if ('screen' in block) return ['screen', block.text.split('\n').filter((line) => line.startsWith('$ ')), block.text.split('\n').length];
  if ('run' in block) return ['run', block.run];
  if ('table' in block) return ['table', block.table.head.length, block.table.rows.map((row) => row.length)];
  if ('ask' in block) return ['ask', block.ask.length];
  if ('note' in block) return ['note', block.text.length];
  if ('articles' in block) return 'articles';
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

/** Every picture of the app and every terminal of a guide, in its order. */
const looks = (guide: typeof english): (GuideShot | GuideScreen)[] => guide.sections.flatMap(({ blocks }) => blocks.flatMap((block) => (
  typeof block !== 'string' && 'steps' in block ? block.steps.flatMap((step) => step.look ?? []) : typeof block !== 'string' && ('shot' in block || 'screen' in block) ? [block] : [])));

test('every picture of the guide is there in both languages, themes and widths, and says what it shows', () => {
  for (const [language, guide] of [['en', english], ['ko', korean]] as const) {
    const size = JSON.parse(readFileSync(`src/assets/guide/${language}.json`, 'utf8')) as Record<string, Record<string, number[]>>;
    const shots = looks(guide).filter((look): look is GuideShot => 'shot' in look);
    assert.deepEqual([...new Set(shots.map(({ shot }) => shot))].sort(), Object.keys(size).sort());
    for (const { shot, alt } of shots) {
      assert.ok(alt.length > 20, shot);
      for (const width of ['phone', 'wide']) {
        assert.equal(size[shot]?.[width]?.length, 2, `${shot} ${width}`);
        for (const theme of ['light', 'dark']) assert.ok(existsSync(`src/assets/guide/${language}/${shot}-${theme}-${width}.webp`), `${language} ${shot} ${theme} ${width}`);
      }
    }
  }
});

test('the terminals of the guide name nobody but the invented people, and no computer', () => {
  for (const look of [...looks(english), ...looks(korean)]) if ('screen' in look) {
    assert.doesNotMatch(look.text, /\/(home|Users|root|tmp)\/|127\.0\.0\.1|sk-[a-z]|ghp_/);
    for (const [, owner] of look.text.matchAll(/(?:cxthub\.io|github\.com)\/([a-z-]+)\/[a-z]+/g)) assert.match(owner!, /^(acme-labs|login|connect)$/);
  }
});
