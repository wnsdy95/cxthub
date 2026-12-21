// A person's computer's name reaches other readers only while that person shows it (Settings → "Show my computer's
// name on my sessions", off by default). Otherwise the server tells them a hidden computer, which the web shows as
// "<name>'s computer" or "<name>'s computer 2": the setting, and what a session's page shows.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider } from '../src/i18n/index.tsx';
import { en } from '../src/i18n/locales/en.ts';
import { ko } from '../src/i18n/locales/ko.ts';
import { ComputerNamePreference } from '../src/components/Settings.tsx';
import { AnchoredView } from '../src/components/AnchoredView.tsx';
import { computerText, hiddenComputerNumber } from '../src/computerName.ts';
import { collectorLabel } from '../src/pushOrigins.ts';
import { anchoredPath, type AnchoredSelection } from '../src/route';
import type { AnchoredSession, AnchoredSessionSummary, Repo, User } from '../src/types';

const hidden = 'computer-1-3f9a2b1c0d4e';
const second = 'computer-2-0b1c2d3e4f5a';
const translate = (key: 'anchored.hiddenComputer' | 'anchored.hiddenComputerNumbered', vars: { name: string; number?: string }) =>
  key === 'anchored.hiddenComputer' ? `${vars.name}'s computer` : `${vars.name}'s computer ${vars.number}`;

test("a hidden computer is shown as whose computer it is, numbered from the second on, a name as it is", () => {
  assert.equal(hiddenComputerNumber(hidden), 1);
  assert.equal(hiddenComputerNumber(second), 2);
  assert.equal(hiddenComputerNumber('computer-3f9a2b1c0d4e'), 1, 'a computer the server has not numbered');
  for (const name of ['laptop', 'Alex-Kims-MacBook-Pro', 'computer-3f9a', 'computer-0-3f9a2b1c0d4e', 'computer-3F9A2B1C0D4E', `${hidden}0`, '']) {
    assert.equal(hiddenComputerNumber(name), null, name);
  }
  assert.equal(computerText(hidden, 'alex', 'a member', translate), "alex's computer");
  assert.equal(computerText(second, 'alex', 'a member', translate), "alex's computer 2");
  assert.equal(computerText(hidden, undefined, 'a member', translate), "a member's computer");
  assert.equal(computerText('laptop', 'alex', 'a member', translate), 'laptop');
  assert.equal(en.anchored.hiddenComputer, "{name}'s computer");
  assert.equal(en.anchored.hiddenComputerNumbered, "{name}'s computer {number}");
  assert.equal(ko.anchored.hiddenComputer, '{name}\uC758 \uCEF4\uD4E8\uD130');
  assert.equal(ko.anchored.hiddenComputerNumbered, '{name}\uC758 \uCEF4\uD4E8\uD130 {number}');
  assert.deepEqual(collectorLabel({ machine: second, by: 'alex', by_name: 'Alex', heard_at: '', failing: false, own: false }, () => undefined), { kind: 'computer', by: 'Alex', number: 2 });
  assert.deepEqual(collectorLabel({ machine: 'laptop', by: 'alex', heard_at: '', failing: false, own: true }, () => undefined), { kind: 'machine', text: 'laptop' });
  assert.deepEqual(collectorLabel({ name: 'Build box', machine: hidden, heard_at: '', failing: false, own: false }, () => undefined), { kind: 'name', text: 'Build box' },
    'a name a member gave a collector is shown');
});

function renderPreference(user: User): string {
  const client = new QueryClient();
  const stored: Record<string, string> = { 'cxt.locale': 'en' };
  const globals = globalThis as { localStorage?: unknown };
  globals.localStorage = { getItem: (key: string) => stored[key] ?? null, setItem: () => {}, removeItem: () => {} };
  try {
    return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, createElement(ComputerNamePreference, { user }))));
  } finally {
    delete globals.localStorage;
  }
}

test('the account setting is a switch, off by default, and absent on a server without it', () => {
  const user: User = { id: 'alex-id', username: 'alex', name: 'Alex', email: 'alex@example.test' };
  const off = renderPreference({ ...user, show_computer_name: false });
  assert.match(off, /<label class="account-field-label" for="account-computer-name">Show my computer&#x27;s name on my sessions<\/label>/);
  assert.match(off, /<input id="account-computer-name" type="checkbox" role="switch" class="account-switch" aria-describedby="account-computer-name-hint"\/>/);
  assert.match(off, /alex&#x27;s computer 2/, 'the hint shows what others see instead');
  assert.match(off, /including the computer recorded for each part of a session/);
  assert.match(renderPreference({ ...user, show_computer_name: true }), /role="switch"[^>]*checked=""/);
  assert.equal(renderPreference(user), '', 'a server that does not send the setting has none to change');
  for (const key of ['computerNameLabel', 'computerNameHint', 'computerNameError'] as const) assert.ok(ko.accountUI[key], key);
});

const repo = { id: `sha256:${'9'.repeat(64)}`, remote_url: 'https://example.test/alex/app', default_branch: 'main' } as Repo;
const repository = { id: 'repository-1', owner_username: 'alex', slug: 'app' };
const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;

function renderSession(machine: string, shared: boolean): string {
  const summary: AnchoredSessionSummary = {
    provider: 'claude', session_id: 'their-session', sub: false, revision: 1, body_hash: `sha256:${'0'.repeat(64)}`, records: 2, commands: 1, segments: 1,
    machine, started_at: at(0), content: false, updated_at: at(5), uploader: 'blake-id', shared, ...(shared ? { uploader_name: 'blake', uploader_display_name: 'Blake' } : {}),
    commits: [{ sha: 'a'.repeat(40), segment_no: 1, rule: 'printed-number', subject: 'Add the parser', created_at: at(1) }],
  };
  const session: AnchoredSession = {
    repo_id: repo.id, provider: 'claude', session_id: 'their-session', uploader: 'blake-id', revision: 1, body_hash: `sha256:${'0'.repeat(64)}`, created_at: at(5), updated_at: at(5),
    body: { rule_version: 1, sub: false, scope: 'working-folder', machine, started_at: at(0), records: 2, commands: 1, copied_records: 0,
      segments: [{ first: 'm1', last: 'm2', first_ordinal: 0, last_ordinal: 1, commands: 1, events: 2, closes_turn: true, commits: [{ sha: 'a'.repeat(40), rule: 'printed-number', subject: 'Add the parser' }] }] },
  };
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['anchored-sessions', repo.id], [summary]);
  client.setQueryData(['branch-lifetimes', repo.id], []);
  client.setQueryData(['anchored-session', repo.id, 'claude', 'their-session', 1], session);
  const href = (target?: AnchoredSelection) => anchoredPath(repository, target);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, selection: { kind: 'session', provider: 'claude', id: 'their-session' }, href }))));
}

test("a session's page shows another person's hidden computer by the name their profile shows, and a shown name as it is", () => {
  const theirs = renderSession(second, true);
  assert.match(theirs, /<em>Blake&#x27;s computer 2<\/em>/);
  assert.doesNotMatch(theirs, /computer-2-|0b1c2d3e4f5a/, 'the identifier itself is not shown');
  assert.match(renderSession(hidden, true), /<em>Blake&#x27;s computer<\/em>/);
  const shown = renderSession('Blakes-Desktop', true);
  assert.match(shown, /<em>Blakes-Desktop<\/em>/);
  const own = renderSession('laptop', false);
  assert.match(own, /<em>laptop<\/em>/, 'the uploader sees the name');
});
