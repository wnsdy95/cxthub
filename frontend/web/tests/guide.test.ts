import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { ARTICLES, articlePath } from '../src/articles.ts';
import { ARTICLE_HEADS } from '../src/guideHeads.ts';
import { GuidePage } from '../src/components/GuidePages';
import { guideHtml } from '../src/components/StaticPages';
import type { GuideBlock, GuideFigure, GuideHeading, GuideList, GuideScreen, GuideStep } from '../src/guide.ts';
import { GUIDE_PAGES, guidePath, type GuideSlug } from '../src/guidePages.ts';
import { LocaleScope } from '../src/i18n';
import { en } from '../src/i18n/locales/en.ts';
import { guide as english } from '../src/i18n/locales/guide.en.ts';
import { guide as korean, story as koreanStory } from '../src/i18n/locales/guide.ko.ts';
import { list as englishList } from '../src/i18n/locales/guideList.en.ts';
import { list as koreanList } from '../src/i18n/locales/guideList.ko.ts';
import { ko } from '../src/i18n/locales/ko.ts';
import { REST_SHARE_CXT } from '../src/restShare.ts';
import { loadLocale } from '../src/i18n/messages';
import { parseRoute } from '../src/route.ts';

const commands = (step: GuideStep) => (typeof step.run === 'string' ? [step.run] : (step.run ?? []).map(([, command]) => command));

/** What a block is made of, without its words: the kind, how much there is of it, and what is typed. */
function made(block: GuideBlock): unknown {
  if (typeof block === 'string') return 'text';
  if ('list' in block) return ['list', block.list.length];
  if ('steps' in block) return ['steps', block.steps.map((step) => [commands(step), Boolean(step.see), (step.look ?? []).map(made)])];
  if ('figure' in block) return ['figure', block.figure, (block.points ?? []).length];
  if ('screen' in block) return ['screen', block.text.split('\n').filter((line) => line.startsWith('$ ')), block.text.split('\n').length];
  if ('run' in block) return ['run', block.run];
  if ('table' in block) return ['table', block.table.head.length, block.table.rows.map((row) => row.length)];
  if ('ask' in block) return ['ask', block.ask.length];
  if ('note' in block) return ['note', block.text.length];
  return ['heading', block.id, block.under ? 3 : 2];
}
const isHeading = (block: GuideBlock): block is GuideHeading => typeof block !== 'string' && 'title' in block;
const slugs = GUIDE_PAGES.map(({ slug }) => slug);

test('the guide says the same in both languages: its pages, their headings and blocks, and the commands', () => {
  const shape = (guide: typeof english) => Object.entries(guide.pages).map(([slug, { blocks }]) => [slug, blocks.map(made)]);
  assert.deepEqual(shape(korean), shape(english));
  assert.deepEqual(Object.keys(english.pages), slugs);
  for (const list of [englishList, koreanList] as GuideList[]) assert.deepEqual(Object.keys(list.names), slugs);
});

test('every page has headings with addresses of their own, and one of the third level stands under one of the second', () => {
  for (const [slug, { blocks }] of Object.entries(english.pages)) {
    const headings = blocks.filter(isHeading), ids = headings.map(({ id }) => id);
    assert.ok(ids.length > 1 && !headings[0].under, slug);
    assert.ok(ids.every((id) => /^[a-z0-9-]+$/.test(id)), slug);
    assert.equal(new Set([...ids, 'guide-title', 'doc-outline-title', 'root']).size, ids.length + 3, slug);
  }
});

test('a link in the guide leads to another page of it, by its address', () => {
  for (const guide of [english, korean]) for (const [slug, page] of Object.entries(guide.pages)) {
    for (const [, words, address] of JSON.stringify(page).matchAll(/\[([^\]]+)\]\(([^)]+)\)/g)) {
      const [path, id] = address.split('#');
      const route = parseRoute(path, '');
      assert.ok(route?.kind === 'guide' && route.page && route.page !== slug, `${slug}: ${words} ${address}`);
      if (id) assert.ok(guide.pages[route.page].blocks.some((block) => isHeading(block) && block.id === id), address);
    }
  }
});

test('the guide names the buttons, tabs and lists as the app does', () => {
  for (const [guide, words] of [[english, en], [korean, ko]] as const) {
    const said = JSON.stringify(guide);
    const { anchored, createMenu, dashboard, github } = words;
    for (const label of [
      createMenu.repository, github.title, github.connect, github.pair, dashboard.members, dashboard.sessions, dashboard.createInvite,
      anchored.held, anchored.allSessions, anchored.branches, anchored.pulls, anchored.worktrees, anchored.summary, anchored.viewMode_prompts, anchored.fork,
      anchored.shareLabel, anchored.compareSet, anchored.writeNote, anchored.archiveSession, anchored.openOnGitHub.replace(/\s*\u2197\ufe0e?$/, ''),
      anchored.origin_cxt, anchored.origin_no_cxt, anchored.origin_unknown,
    ]) assert.ok(said.includes(`**${label}**`), label);
  }
});

test('the guide names the first cxt that can show teammates what is not pushed, as the app does', () => {
  for (const guide of [english, korean]) {
    const named = JSON.stringify(guide.pages['what-cxthub-keeps'].blocks).match(/cxt \d+\.\d+\.\d+/g);
    assert.deepEqual(named, [`cxt ${REST_SHARE_CXT}`]);
  }
});

test('the guide installs cxt as the app says it, and names the tools the MCP server has', () => {
  const said = JSON.stringify(english);
  for (const [, command] of readFileSync('src/components/SetupSteps.tsx', 'utf8').matchAll(/= '((?:curl|irm) [^']+)'/g)) assert.ok(said.includes(command), command);
  // The tools of docs/MCP.md, by name: the web app is also tested in a repository of its own, without that file.
  for (const tool of ['repository_list', 'session_list', 'session_read', 'session_commit', 'session_summaries', 'session_search']) assert.ok(said.includes(`\`${tool}\``), tool);
});

/** Every screen of the app and every terminal of a page, in its order. */
const looks = (blocks: readonly GuideBlock[]): (GuideFigure | GuideScreen)[] => blocks.flatMap((block) => (
  typeof block !== 'string' && 'steps' in block ? block.steps.flatMap((step) => step.look ?? []) : typeof block !== 'string' && ('figure' in block || 'screen' in block) ? [block] : []));

const read = (markup: string) => markup.replace(/<[^>]+>/g, ' ').replaceAll('&#x27;', "'").replaceAll('&quot;', '"').replaceAll('&lt;', '<').replaceAll('&gt;', '>').replaceAll('&amp;', '&').replace(/\s+/g, '');
/** The words of a text without its marks: `code`, **bold** and links. */
const plain = (text: string) => text.replace(/\[([^\]]+)\]\([^)]+\)/g, '$1').replace(/[`*]/g, '').replace(/\s+/g, '');

/** Each screen: its name for those who do not see it, its text, and the numbers its list explains, each once. */
function checkFigures(html: string, blocks: readonly GuideBlock[]): void {
  const figures = [...html.matchAll(/<figure class="doc-shot" aria-label="([^"]+)">(.*?)<\/figure>/gs)];
  const drawn = looks(blocks).filter((look): look is GuideFigure => 'figure' in look);
  assert.equal(figures.length, drawn.length);
  drawn.forEach(({ figure, alt, points = [] }, at) => {
    assert.equal(read(figures[at][1]), alt.replace(/\s+/g, ''), figure);
    assert.ok(alt.length > 20, figure);
    const [screen, legend] = figures[at][2].split('<figcaption>');
    assert.ok(read(screen).length > 60, `${figure} is text`);
    const numbers = (part = '') => [...part.matchAll(/<b class="doc-point">(\d)<\/b>/g)].map(([, number]) => Number(number)).sort();
    assert.deepEqual([numbers(screen), numbers(legend)], [points.map((_, nth) => nth + 1), points.map((_, nth) => nth + 1)], figure);
  });
}

for (const slug of slugs) test(`/guide/${slug}: the file of its address holds all of it, its screens too, as text`, async () => {
  const html = await guideHtml(slug), words = read(html);
  const { title, lead, blocks } = english.pages[slug];
  const said = (text: string) => assert.ok(words.includes(plain(text)), text);
  said(title); said(lead);
  const walk = (block: GuideBlock): void => {
    if (typeof block === 'string') return said(block);
    if (isHeading(block)) return assert.ok(html.includes(`<a href="#${block.id}">`) && html.includes(`<h${block.under ? 3 : 2} id="${block.id}">`), block.id);
    if ('list' in block) return block.list.forEach(said);
    if ('steps' in block) return block.steps.forEach((step) => { said(step.do); if (step.see) said(step.see); commands(step).forEach(said); step.look?.forEach(walk); });
    if ('run' in block) return [block.use, block.run].forEach(said);
    if ('table' in block) return [...block.table.head, ...block.table.rows.flat()].forEach(said);
    if ('ask' in block) return block.ask.flat().forEach(said);
    if ('note' in block) return block.text.forEach(said);
    if ('screen' in block) return block.text.split('\n').forEach((line) => said(line.replace(/^\s*\S?\s/, '')));
    block.points?.forEach(said);
  };
  blocks.forEach(walk);
  assert.equal(html.split('<h1').length, 2);
  assert.doesNotMatch(html, /\.webp|\.png|<button(?![^>]*(?:copy-btn|ds-theme))[^>]*>/, 'no picture, and nothing to press that does nothing');
  // Whoever comes from a search is told on the page itself that its people are invented.
  if (looks(blocks).length) said(english.about);
  await loadLocale('ko');
  checkFigures(html, blocks);
  checkFigures(renderToStaticMarkup(createElement(LocaleScope, { locale: 'ko', children: createElement(GuidePage, { slug, texts: { guide: korean, story: koreanStory, list: koreanList } }) })), korean.pages[slug].blocks);
  for (const other of slugs) assert.ok(html.includes(`href="${guidePath(other)}"`), other);
  // The way on: the pages before and after it.
  const at = slugs.indexOf(slug), turn = (rel: string) => new RegExp(`<a[^>]*rel="${rel}"[^>]*href="([^"]+)"|<a[^>]*href="([^"]+)"[^>]*rel="${rel}"`).exec(html)?.slice(1).find(Boolean);
  assert.deepEqual([turn('prev'), turn('next')], [slugs[at - 1], slugs[at + 1]].map((next?: GuideSlug) => next && guidePath(next)));
});

test('/guide leads to every page and article, and to the page each of its former sections has become', async () => {
  const html = await guideHtml(), words = read(html);
  for (const slug of slugs) assert.ok(html.includes(`<a href="${guidePath(slug)}">`) && words.includes(plain(english.pages[slug].line)), slug);
  for (const { slug } of ARTICLES) for (const { title, description } of [ARTICLE_HEADS[slug]]) assert.ok(html.includes(`<a href="${articlePath(slug)}">`) && words.includes(plain(title)) && words.includes(plain(description)), slug);
  for (const former of ['keeps', 'setup', 'team', 'day', 'week', 'agents', 'history', 'review', 'secrets', 'habits', 'articles']) assert.equal(html.split(` id="${former}"`).length, 2, former);
});

test('the terminals of the guide name nobody but the invented people, and no computer', () => {
  for (const look of [english, korean].flatMap(({ pages }) => Object.values(pages).flatMap(({ blocks }) => looks(blocks)))) if ('screen' in look) {
    assert.doesNotMatch(look.text, /\/(home|Users|root|tmp)\/|127\.0\.0\.1|sk-[a-z]|ghp_/);
    for (const [, owner] of look.text.matchAll(/(?:cxthub\.io|github\.com)\/([a-z-]+)\/[a-z]+/g)) assert.match(owner!, /^(acme-labs|login|connect)$/);
  }
});
