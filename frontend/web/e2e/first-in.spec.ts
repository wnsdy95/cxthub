// The repository page shows what comes in first, whichever that is, and what comes later moves nothing the reader is at.
import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture, type ApiRequest, type ApiResponse } from './api-fixture';
import { expectAccessible } from './axe';

const sha = (n: number) => n.toString(16).padStart(8, '0').repeat(5);
const at = (hoursAgo: number) => new Date(Date.UTC(2031, 0, 20) - hoursAgo * 3_600_000).toISOString();
const hash = `sha256:${'0'.repeat(64)}`;
const COMMITS = 120;
const remote = {
  default_branch: 'main', synced_at: at(0), branches: [{ name: 'main', sha: sha(1) }], pulls: [],
  commits: Array.from({ length: COMMITS }, (_, i) => ({ sha: sha(i + 1), parents: [sha(i + 2)], author_name: 'Dev', authored_at: at(i), committed_at: at(i), subject: `Pushed change ${i + 1}` })),
};
const summary = (id: string, commits: { sha: string; subject: string; hoursAgo: number; pushed: boolean }[], over: object = {}) => ({
  provider: 'claude', session_id: id, sub: false, revision: 4, body_hash: hash, records: 6, commands: 3, segments: commits.length, machine: 'laptop', started_at: at(9), ended_at: at(1),
  content: true, updated_at: at(0), uploader: 'member',
  commits: commits.map((commit, i) => ({ sha: commit.sha, segment_no: i + 1, rule: 'printed-number', subject: commit.subject, created_at: at(commit.hoursAgo), on_remote: commit.pushed })), ...over,
});
/** Two commits that are not pushed above everything, five between the pushed ones, and one that is pushed. */
const sessions = [
  summary('session-one', [{ sha: sha(1), subject: 'Pushed change 1', hoursAgo: 0, pushed: true }]),
  summary('session-two', [-2, -1, 3.5, 5.5, 7.5, 9.5, 11.5].map((hoursAgo, i) => ({ sha: sha(900 + i), subject: `Kept change ${i + 1}`, hoursAgo, pushed: false }))),
];
const report = (commit: string, subject: string) => ({
  repo_id: 'repo', provider: 'claude', session_id: 'session-one', uploader: 'member', revision: 4, body_hash: hash, created_at: at(1), updated_at: at(0),
  body: { rule_version: 1, sub: false, scope: 'working-folder', machine: 'laptop', started_at: at(9), ended_at: at(1), records: 2, commands: 1, copied_records: 0,
    segments: [{ first: 'm1', last: 'm2', first_ordinal: 0, last_ordinal: 1, commands: 1, events: 2, closes_turn: true, commits: [{ sha: commit, rule: 'printed-number', subject }] }],
    content: { doc: `sha256:${'2'.repeat(64)}`, events: 2 } },
});
const events = ['Write the parser, please.', 'The parser is written.'].map((text, i) => ({ kind: 'message', role: i ? 'assistant' : 'user', seq: i, event_index: i, blocks: [{ type: 'text', text }] }));

function answers({ method, pathname }: ApiRequest): ApiResponse | undefined {
  if (method !== 'GET') return undefined;
  if (pathname === '/api/v1/me') return { body: { id: 'member', username: 'alex', locale: 'en' } };
  if (pathname === '/api/v1/repositories') return { body: [{ id: 'repository', name: 'app', slug: 'app', owner_username: 'alex', visibility: 'private', effective_role: 'member' }] };
  if (pathname === '/api/v1/repositories/repository/members') return { body: [{ repository_id: 'repository', user_id: 'member', role: 'member' }] };
  if (pathname === '/api/v1/repos') return { body: [{ id: 'repo', default_branch: 'main', remote_url: 'https://example.test/alex/app' }] };
  if (pathname === '/api/v1/repos/repo/remote-git') return { body: remote };
  if (pathname === '/api/v1/repos/repo/anchored-sessions') return { body: sessions };
  if (pathname === '/api/v1/repos/repo/anchored-sessions/claude/session-one') return { body: report(sha(1), 'Pushed change 1') };
  if (pathname === '/api/v1/repos/repo/anchored-sessions/claude/session-two') return { body: report(sha(900), 'Kept change 1') };
  if (/\/anchored-sessions\/claude\/session-(one|two)\/calls$/.test(pathname)) return { body: [] };
  if (/\/anchored-sessions\/claude\/session-(one|two)\/events$/.test(pathname)) return { body: { offset: 0, next: -1, events } };
  if (/\/anchored-commits\/[0-9a-f]{40}\/summaries$/.test(pathname)) return { body: [] };
  if (/\/anchored-commits\/[0-9a-f]{40}$/.test(pathname)) return { body: [] };
  return undefined;
}

type Late = 'remote-git' | 'anchored-sessions' | 'repos';
/** Holds the named answers until they are let go, each on its own. */
async function hold(page: Page, late: Late[], responder: (request: ApiRequest) => ApiResponse | undefined = answers) {
  const asked: string[] = [];
  const unexpected = await installApiFixture(page, (request) => { asked.push(request.pathname); return responder(request); });
  const go = new Map<Late, () => void>();
  for (const name of late) {
    const held = new Promise<void>((resolve) => go.set(name, resolve));
    await page.route((url) => url.pathname === (name === 'repos' ? '/api/v1/repos' : `/api/v1/repos/repo/${name}`), async (route) => { await held; await route.fallback(); });
  }
  return { asked, unexpected, release: (name: Late) => go.get(name)!() };
}
const failing = (name: Late, state: { failed: boolean }) => (request: ApiRequest) =>
  state.failed && request.pathname === `/api/v1/repos/repo/${name}` ? { status: 500, body: { error: { code: 'internal', message: 'no answer' } } } : answers(request);

const rows = (page: Page) => page.locator('a.anchor-commit');
const row = (page: Page, n: number) => page.locator(`[data-commit="${sha(n)}"]`);
const pane = (page: Page) => page.getByRole('region', { name: 'Selected item' });
const menu = (page: Page) => page.locator('.app-side');
const status = (page: Page) => page.locator('#reading');
/** What may be said only once it is known. */
const EMPTY = /No session|No context|Nothing has been uploaded|No commits|Commits appear once|No worktree holds|No branches|No pushed sessions|not on GitHub/i;

test.use({ viewport: { width: 1440, height: 900 } });

test('the commits come first: they show at once, nothing is said to be missing, and the sessions fill in', async ({ page }) => {
  const errors = capturePageErrors(page);
  const { release, unexpected } = await hold(page, ['anchored-sessions']);
  await page.goto('/alex/app');
  await expect(rows(page)).toHaveCount(100);
  // Which commit is the newest is not known yet, so none is open: another one would take its place under the reader.
  await expect(page.locator('.anchor-commit.on')).toHaveCount(0);
  await expect(page.locator('.app-stage .ds-sk').first()).toBeVisible();
  await expect(page.locator('body')).not.toContainText(EMPTY);
  await expect(menu(page).getByRole('link', { name: 'All sessions' })).toHaveText('All sessions');
  await expect(page.locator('.anchor-commits-head .ds-count')).toHaveText('');
  await expect(status(page)).toHaveText(/^Loading/);
  await expectAccessible(page, 'the commits without the sessions');

  release('anchored-sessions');
  await expect(row(page, 1)).toContainText('1 segment');
  await expect(row(page, 3)).toContainText('No session');
  await expect(menu(page).getByRole('link', { name: /^All sessions/ })).toHaveText('All sessions2');
  await expect(page.locator('.anchor-commits-head .ds-count')).toHaveText(String(COMMITS + 7));
  await expect(status(page)).toHaveText('');
  // The newest of both answers is open, with its conversation.
  await expect(rows(page).first()).toContainText('Kept change 1');
  await expect(page.locator('.anchor-commit.on')).toHaveAttribute('data-commit', sha(900));
  await expect(pane(page).getByText('The parser is written.')).toBeVisible();
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('the sessions come first: what they give shows, and the same commit is open as when the commits come first', async ({ page }) => {
  const { release } = await hold(page, ['remote-git']);
  await page.goto('/alex/app');
  await expect(rows(page)).toHaveCount(8);
  await expect(page.locator('.anchor-commit.on')).toHaveCount(0);
  await expect(page.locator('body')).not.toContainText(/not on the remote|has not been read|No branches|Commits appear once/);
  await expect(status(page)).toHaveText(/^Loading/);
  release('remote-git');
  await expect(row(page, 50)).toBeAttached();
  await expect(page.locator('.anchor-commit.on')).toHaveAttribute('data-commit', sha(900));
  await expect(status(page)).toHaveText('');
});

test('the sessions cannot be read: the commits stay, it is said once, and a retry fills them in', async ({ page }) => {
  const state = { failed: true };
  await hold(page, [], failing('anchored-sessions', state));
  await page.goto('/alex/app');
  await expect(rows(page)).toHaveCount(100);
  const failure = page.getByRole('alert');
  await expect(failure).toHaveCount(1);
  await expect(page.locator('body')).not.toContainText(EMPTY);
  await expect(page.locator('.app-stage .ds-sk')).toHaveCount(0);
  await expect(menu(page).getByRole('link', { name: 'All sessions' })).toHaveText('All sessions');
  // The commit's pane keeps no empty strip where its sessions would stand.
  await expect(pane(page).getByRole('heading', { level: 2 })).toHaveText('Pushed change 1');
  await expect(pane(page).locator('.anchor-block:empty')).toHaveCount(0);
  // The list of the reader's own work is not said to be empty either.
  await menu(page).getByRole('link', { name: /^On Hold/ }).click();
  await expect(page.locator('.app-stage')).not.toContainText('Nothing of yours');
  await page.goBack();
  state.failed = false;
  await failure.getByRole('button').first().click();
  await expect(row(page, 1)).toContainText('1 segment');
  await expect(failure).toHaveCount(0);
  // Newer work stands above now; the commit that was open before the retry is still open.
  await expect(rows(page).first()).toContainText('Kept change 1');
  await expect(page.locator('.anchor-commit.on')).toHaveAttribute('data-commit', sha(1));
});

test('the commits cannot be read: the sessions show what they know', async ({ page }) => {
  await hold(page, [], failing('remote-git', { failed: true }));
  await page.goto('/alex/app');
  await expect(rows(page)).toHaveCount(8);
  await expect(page.locator('.anchor-commits-head')).toContainText('could not');
});

test('a repository with nothing on GitHub waits for its sessions before it says how to begin', async ({ page }) => {
  const { release } = await hold(page, ['repos', 'anchored-sessions'], (request) => (
    request.pathname.endsWith('/remote-git') ? { body: { commits: [] } } : request.pathname.endsWith('/anchored-sessions') ? { body: [] } : answers(request)));
  await page.goto('/alex/app');
  await expect(page.locator('.ds-sk').first()).toBeVisible();
  await expect(page.locator('main')).not.toContainText(/cxt|No session|appear/);
  await expect(page.locator('.app-tabs').getByRole('link', { name: /^Code repositories/ })).toHaveText('Code repositories');
  const read = page.waitForResponse((response) => response.url().endsWith('/remote-git'));
  release('repos');
  await read;
  await expect(status(page)).toHaveText(/^Loading/);
  await expect(page.locator('.app-stage .ds-sk').first()).toBeVisible();
  await expect(page.locator('.app-stage')).not.toContainText(/cxt|No commits|appear/);
  release('anchored-sessions');
  await expect(page.locator('.anchor-setup')).toBeVisible();
  await expect(page.locator('.app-stage .ds-sk')).toHaveCount(0);
});

test('a visitor of a public repository is not told that nothing is pushed while it is read', async ({ page }) => {
  const { release } = await hold(page, ['repos', 'anchored-sessions'], (request) => (
    request.pathname === '/api/v1/me' ? { status: 401, body: { error: { code: 'unauthorized', message: 'signed out' } } }
      : request.pathname === '/api/v1/public/repositories/alex/app' ? { body: { id: 'repository', name: 'app', slug: 'app', owner_username: 'alex', visibility: 'public', created_at: at(99) } }
        : answers(request)));
  await page.goto('/alex/app');
  await expect(page.getByRole('heading', { level: 1, name: 'app' })).toBeVisible();
  await expect(page.locator('main')).not.toContainText(EMPTY);
  release('repos');
  await expect(rows(page)).toHaveCount(100);
  await expect(page.locator('body')).not.toContainText(EMPTY);
  release('anchored-sessions');
  await expect(row(page, 1)).toContainText('1 segment');
});

// Safari has no scroll anchoring of its own; with it, the page must not move things twice.
for (const width of [1440, 375]) for (const anchoring of ['auto', 'none']) {
  test(`at ${width} px what the reader scrolled to, focused or picked stays where it is (overflow-anchor: ${anchoring})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await page.addInitScript((value) => {
      document.addEventListener('DOMContentLoaded', () => { document.head.append(Object.assign(document.createElement('style'), { textContent: `* { overflow-anchor: ${value} !important; }` })); });
    }, anchoring);
    const top = (n: number) => row(page, n).evaluate((element) => element.getBoundingClientRect().top);
    const settled = () => page.evaluate(() => new Promise((done) => { requestAnimationFrame(() => requestAnimationFrame(done)); }));

    // Scrolled to the last rows that are drawn: they stay drawn as well.
    let { release } = await hold(page, ['anchored-sessions']);
    await page.goto('/alex/app');
    await expect(rows(page)).toHaveCount(100);
    await row(page, 97).evaluate((element) => { element.scrollIntoView({ block: 'center' }); });
    await settled();
    let before = await top(97);
    release('anchored-sessions');
    await expect(row(page, 1)).toContainText('1 segment');
    await expect(row(page, 100)).toBeAttached();
    await settled();
    expect(Math.abs(await top(97) - before)).toBeLessThan(2);

    // The row the keyboard is at.
    await page.unrouteAll();
    ({ release } = await hold(page, ['anchored-sessions']));
    await page.goto('/alex/app');
    await row(page, 4).focus();
    await settled();
    before = await top(4);
    release('anchored-sessions');
    await expect(row(page, 1)).toContainText('1 segment');
    await settled();
    await expect(row(page, 4)).toBeFocused();
    expect(Math.abs(await top(4) - before)).toBeLessThan(2);

    // At the top nothing was scrolled to: the newest work is seen there.
    await page.unrouteAll();
    ({ release } = await hold(page, ['anchored-sessions']));
    await page.goto('/alex/app');
    await expect(rows(page)).toHaveCount(100);
    release('anchored-sessions');
    await expect(rows(page).first()).toContainText('Kept change 1');
    await expect(rows(page).first()).toBeInViewport();

    if (width < 961) return;
    // The commit that was picked.
    await page.unrouteAll();
    ({ release } = await hold(page, ['anchored-sessions']));
    await page.goto('/alex/app');
    await row(page, 3).click();
    await row(page, 3).evaluate((element) => { (element as HTMLElement).blur(); });
    before = await top(3);
    release('anchored-sessions');
    await expect(row(page, 1)).toContainText('1 segment');
    await settled();
    expect(Math.abs(await top(3) - before)).toBeLessThan(2);
    await expect(page.locator('.anchor-commit.on')).toHaveAttribute('data-commit', sha(3));
  });
}

test('a link to a session opens its conversation before the list, reads it once, and Back leads to the commits', async ({ page }) => {
  const { asked, release } = await hold(page, ['anchored-sessions', 'remote-git']);
  await page.goto('/alex/app');
  await page.goto('/alex/app?tab=sessions&session=claude%3Asession-one');
  await expect(page.getByText('The parser is written.')).toBeVisible();
  await expect(page.locator('body')).not.toContainText(EMPTY);
  await expect(page.getByRole('button', { name: 'Archive' })).toHaveCount(0);
  // The side menu is still read, and the page says so in one place.
  await expect(status(page)).toHaveText(/^Loading/);
  await expect(page.getByRole('status').filter({ hasText: /\S/ })).toHaveCount(1);
  release('anchored-sessions');
  release('remote-git');
  await expect(status(page)).toHaveText('');
  await expect(page.getByRole('heading', { level: 2, name: 'Pushed change 1' })).toBeVisible();
  await expect(page.getByText('The parser is written.')).toBeVisible();
  await expect.poll(() => asked.filter((path) => path.endsWith('/session-one/calls')).length).toBe(1);
  expect(asked.filter((path) => path.endsWith('/anchored-sessions/claude/session-one'))).toHaveLength(1);
  expect(asked.filter((path) => path.endsWith('/session-one/events'))).toHaveLength(1);
  await page.goBack();
  await expect(rows(page).first()).toBeVisible();
});

for (const [view, words] of [['commit=' + sha(900), 'Kept change 1'], ['branch=main', 'main'], ['pull=77', 'has not been read yet'], ['show=held', 'Kept change 1']] as const) {
  test(`a link to ${view.split('=')[0]} ${view.split('=')[1].slice(0, 8)} says nothing is missing before it knows`, async ({ page }) => {
    const { release } = await hold(page, ['anchored-sessions', 'remote-git']);
    await page.goto(`/alex/app?tab=sessions&${view}`);
    await expect(page.locator('.app-stage .ds-sk').first()).toBeVisible();
    await expect(page.locator('body')).not.toContainText(EMPTY);
    release('remote-git');
    if (!view.startsWith('show')) await expect(rows(page).first()).toBeVisible();
    await expect(page.locator('body')).not.toContainText(EMPTY);
    await expect(page.locator('body')).not.toContainText(/\(no subject\)|Nothing of yours/);
    release('anchored-sessions');
    await expect(page.locator('.app-stage')).toContainText(words);
  });
}

/** What the Sessions tab reads first of the repository's content. */
const FIRST_READS = ['remote-git', 'anchored-sessions', 'branch-lifetimes', 'worktrees', 'anchored-notes', 'push-origins'].map((name) => `/api/v1/repos/repo/${name}`);
const reads = (asked: string[]) => asked.filter((path) => FIRST_READS.includes(path)).sort();
/** Answers as a server that tells the id of the content with the repository. */
const telling = (request: ApiRequest): ApiResponse | undefined => {
  const answer = answers(request);
  return request.pathname === '/api/v1/repositories' ? { body: [{ ...(answer!.body as object[])[0], context_repo_id: 'repo' }] } : answer;
};

test('with the id of the content in the list, everything is read before repos answers, and only once', async ({ page }) => {
  const { asked, release } = await hold(page, ['repos'], telling);
  await page.goto('/alex/app');
  await expect.poll(() => reads(asked)).toEqual([...FIRST_READS].sort());
  await expect(page.locator('main')).not.toContainText(EMPTY);
  release('repos');
  await expect(row(page, 1)).toContainText('1 segment');
  expect(reads(asked)).toEqual([...FIRST_READS].sort());
});

test('reads that are under way when the tab opens are neither cancelled nor repeated', async ({ page }) => {
  const sent: string[] = [];
  const cancelled: string[] = [];
  page.on('request', (request) => sent.push(new URL(request.url()).pathname));
  page.on('requestfailed', (request) => cancelled.push(new URL(request.url()).pathname));
  const { release } = await hold(page, ['repos', 'remote-git', 'anchored-sessions'], telling);
  await page.goto('/alex/app');
  await expect.poll(() => reads(sent)).toEqual([...FIRST_READS].sort());
  release('repos');
  await expect(page.locator('.app-stage')).toBeVisible();
  release('remote-git');
  await expect(rows(page)).toHaveCount(100);
  release('anchored-sessions');
  await expect(row(page, 1)).toContainText('1 segment');
  expect(reads(sent)).toEqual([...FIRST_READS].sort());
  expect(reads(cancelled)).toEqual([]);
});

test('without the id, from a server before it or for a repository without content, the page waits for repos as before', async ({ page }) => {
  const { asked, release } = await hold(page, ['repos']);
  await page.goto('/alex/app');
  await expect.poll(() => asked).toContain('/api/v1/repositories/repository/members');
  expect(reads(asked)).toEqual([]);
  release('repos');
  await expect(row(page, 1)).toContainText('1 segment');
  expect(reads(asked)).toEqual([...FIRST_READS].sort());
});

test('another tab than the sessions starts none of their reads', async ({ page }) => {
  const { asked } = await hold(page, [], telling);
  await page.goto('/alex/app?tab=members');
  await expect.poll(() => asked).toContain('/api/v1/repos');
  await expect(page.locator('main')).toContainText('member');
  expect(reads(asked)).toEqual([]);
});

test('an early read that fails is read again by the tab, and the rest shows', async ({ page }) => {
  let failed = 0;
  const { release } = await hold(page, ['repos'], (request) => (request.pathname === '/api/v1/repos/repo/anchored-sessions' && failed++ === 0
    ? { status: 500, body: { error: { code: 'internal', message: 'no answer' } } } : telling(request)));
  await page.goto('/alex/app');
  await expect.poll(() => failed).toBe(1);
  release('repos');
  await expect(row(page, 1)).toContainText('1 segment');
});

test('a visitor of a public repository gets the same early start', async ({ page }) => {
  const { asked, release } = await hold(page, ['repos'], (request) => (
    request.pathname === '/api/v1/me' ? { status: 401, body: { error: { code: 'unauthorized', message: 'signed out' } } }
      : request.pathname === '/api/v1/public/repositories/alex/app' ? { body: { id: 'repository', name: 'app', slug: 'app', owner_username: 'alex', visibility: 'public', created_at: at(99), context_repo_id: 'repo' } }
        : answers(request)));
  await page.goto('/alex/app');
  await expect.poll(() => reads(asked)).toEqual([...FIRST_READS].sort());
  release('repos');
  await expect(row(page, 1)).toContainText('1 segment');
  expect(reads(asked)).toEqual([...FIRST_READS].sort());
});

/** Where the parts of the page stand and how high a row is, whether their words are there or still read. */
const room = (page: Page) => page.evaluate(() => {
  const box = (selector: string) => [...document.querySelectorAll(selector)].find((each) => !each.closest('.is-done') && each.getClientRects().length > 0)?.getBoundingClientRect();
  const top = (selector: string) => Math.round(box(selector)?.top ?? -1);
  return {
    list: top('.anchor-commit-list'), row: [2, 3, 4].map((n) => Math.round(box(`.anchor-commit-list > li:nth-child(${n}) > .anchor-commit-row`)?.height ?? -1)),
    commit: top('.anchor-commit-title'), actions: top('.anchor-actions'), bar: top('.anchor-conversation-bar'), stream: top('.anchor-stream'),
    menu: [...document.querySelectorAll<HTMLElement>('.app-side h2')].filter((each) => each.offsetParent).map((each) => Math.round(each.getBoundingClientRect().top)),
  };
});
/** Every pushed commit has a session, and there is a pull request: the shapes hold the place of what comes, whatever that says. */
const full = (request: ApiRequest): ApiResponse | undefined => (request.method !== 'GET' ? undefined
  : request.pathname.endsWith('/remote-git') ? { body: { ...remote, commits: remote.commits.slice(0, 12), branches: ['main', 'parser', 'docs'].map((name, i) => ({ name, sha: sha(i + 1) })) } }
  : request.pathname.endsWith('/anchored-sessions') ? { body: [summary('session-one', [1, 2, 3, 4].map((n) => ({ sha: sha(n), subject: `Pushed change ${n}`, hoursAgo: n, pushed: true })))] }
  : answers(request));

for (const locale of ['en', 'ko']) for (const width of [1440, 390]) {
  test(`at ${width} px in ${locale} the commits, and then their sessions, take the place that was held for them`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const own = (request: ApiRequest) => (request.pathname === '/api/v1/me' ? { body: { id: 'member', username: 'alex', locale } } : full(request));
    const { release } = await hold(page, ['repos', 'remote-git', 'anchored-sessions'], own);
    await page.goto('/alex/app');
    await expect(page.locator('.app-stage .ds-sk').first()).toBeVisible();
    const waiting = await room(page);
    expect(waiting.list).toBeGreaterThan(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    release('repos');
    await expect(page.locator('.app-stage .ds-sk').first()).toBeVisible();
    expect(await room(page)).toEqual(waiting);
    release('remote-git');
    await expect(rows(page)).toHaveCount(12);
    const commits = await room(page);
    expect(commits.list).toBe(waiting.list);
    // The first commit of the shape has a label; the others are rows of two lines.
    expect(commits.row.slice(2)).toEqual(waiting.row.slice(2));
    release('anchored-sessions');
    await expect(row(page, 4).locator('.anchor-commit-held')).toHaveText(/1/);
    await expect(status(page)).toHaveText('');
    const all = await room(page);
    expect(all.list).toBe(commits.list);
    expect(all.row).toEqual(commits.row);
    expect({ commit: all.commit, actions: all.actions }).toEqual({ commit: commits.commit, actions: commits.actions });
    if (width > 960) {
      expect(Math.abs(all.bar - commits.bar)).toBeLessThanOrEqual(1);
      expect(all.menu.slice(0, 2)).toEqual(waiting.menu.slice(0, 2));
    }
  });
}

test('a group of the side menu that was closed is closed in the first paint, moves nothing, and says no number before it was read', async ({ page }) => {
  const group = (name: string) => menu(page).locator('details').filter({ has: page.getByRole('heading', { level: 2, name, exact: true }) });
  await installApiFixture(page, full);
  await page.goto('/alex/app?tab=sessions&show=all');
  for (const name of ['Worktrees', 'Branches']) await group(name).locator('summary').click();
  await expect(group('Branches').locator('.ds-count [aria-hidden]')).toHaveText('3');
  await page.unrouteAll();
  // Every heading whose group was open at any moment while the page was built.
  await page.addInitScript(() => {
    const seen = new Set<string>();
    Object.assign(window, { seen });
    new MutationObserver(() => { for (const heading of document.querySelectorAll('.app-side details[open] h2')) seen.add(heading.textContent!); }).observe(document, { subtree: true, childList: true, attributes: true });
  });
  const { release } = await hold(page, ['repos', 'remote-git', 'anchored-sessions'], full);
  await page.goto('/alex/app?tab=sessions&show=all');
  await expect(menu(page).locator('.ds-sk').first()).toBeAttached();
  const waiting = (await room(page)).menu;
  expect(waiting).toHaveLength(4);
  await expect(menu(page).locator('summary .ds-count')).toHaveCount(0);
  release('repos');
  release('anchored-sessions');
  await expect(menu(page).getByRole('link', { name: /^All sessions/ })).toContainText('1');
  // The sessions name branches, but not all of them.
  await expect(group('Branches').locator('.ds-count')).toHaveCount(0);
  release('remote-git');
  await expect(group('Branches').locator('.ds-count [aria-hidden]')).toHaveText('3');
  await expect(group('Worktrees').locator('.ds-count [aria-hidden]')).toHaveText('0');
  // Pull requests, of which there are none, go; what stands above them stays where it was.
  expect((await room(page)).menu.slice(0, 2)).toEqual(waiting.slice(0, 2));
  expect((await page.evaluate(() => [...(window as unknown as { seen: Set<string> }).seen])).sort()).toEqual(['Pull requests', 'Setup address']);
  // A group that holds nothing says so when it is open, as before.
  await group('Worktrees').locator('summary').click();
  await expect(group('Worktrees')).toContainText('No worktree holds an uncommitted conversation.');
});

test('the sessions of a commit row stay on one line, and have their own at 600 px and below', async ({ page }) => {
  const name = 'A session with a very long name that no row of the list has the room for, however wide the pane is made by its reader';
  await installApiFixture(page, (request) => (request.pathname.endsWith('/anchored-sessions') ? { body: [{ ...sessions[0], summary: name, origin: { kind: 'cloud' },
    commits: [{ ...sessions[0]!.commits[0]!, origin: { kind: 'cloud', session: 'https://example.test/s' } }] }] } : full(request)));
  await page.goto('/alex/app');
  const held = row(page, 1).locator('.anchor-commit-held');
  await expect(held).toContainText('1 segment');
  const lines = () => held.evaluate((element) => ({ height: element.getBoundingClientRect().height, line: parseFloat(getComputedStyle(element).lineHeight),
    below: element.getBoundingClientRect().top >= element.previousElementSibling!.parentElement!.firstElementChild!.getBoundingClientRect().bottom - 1 }));
  let at = await lines();
  expect(at.height).toBeLessThanOrEqual(at.line + 2);
  expect(at.below).toBe(false);
  await page.setViewportSize({ width: 600, height: 900 });
  at = await lines();
  expect(at.height).toBeLessThanOrEqual(at.line + 2);
  expect(at.below).toBe(true);
});

test('members and code repositories are not counted, nor said to be none, before they are read', async ({ page }) => {
  const { release } = await hold(page, ['repos']);
  let go = () => {};
  const held = new Promise<void>((resolve) => { go = resolve; });
  await page.route('**/repositories/repository/members', async (route) => { await held; await route.fallback(); });
  for (const [tab, heading] of [['members', /^Members/], ['connections', /repositories/i]] as const) {
    await page.goto(`/alex/app?tab=${tab}`);
    await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible();
    await expect(page.locator('main .ds-sk').first()).toBeVisible();
    await expect(page.locator('main h1')).not.toContainText(/\d/);
    await expect(page.locator('.app-tabs')).not.toContainText(/\d/);
    await expect(page.locator('main')).not.toContainText(EMPTY);
  }
  release('repos');
  await expect(page.locator('main h1')).toContainText('1');
  await page.goto('/alex/app?tab=members');
  go();
  await expect(page.locator('main h1')).toHaveText('Members 1');
});

test('the page of a session keeps its room when the session, and then the list, are there', async ({ page }) => {
  const { release } = await hold(page, ['anchored-sessions']);
  let go = () => {};
  const held = new Promise<void>((resolve) => { go = resolve; });
  await page.route('**/anchored-sessions/claude/session-one', async (route) => { await held; await route.fallback(); });
  await page.goto('/alex/app?tab=sessions&session=claude%3Asession-one');
  const parts = page.locator('.anchor-parts');
  await expect(parts).toBeVisible();
  const top = () => parts.evaluate((element) => Math.round(element.getBoundingClientRect().top));
  const before = await top();
  go();
  await expect(page.getByText('The parser is written.')).toBeVisible();
  release('anchored-sessions');
  await expect(page.getByRole('button', { name: 'Archive' })).toBeVisible();
  await expect(status(page)).toHaveText('');
  expect(Math.abs(await top() - before)).toBeLessThanOrEqual(1);
});

test('the page is not drawn anew when its repository is known: what has the focus keeps it', async ({ page }) => {
  let go = () => {};
  const held = new Promise<void>((resolve) => { go = resolve; });
  const { release } = await hold(page, ['repos']);
  await page.route((url) => url.pathname === '/api/v1/repositories', async (route) => { await held; await route.fallback(); });
  await page.goto('/alex/app');
  const divider = page.getByRole('separator', { name: /./ });
  await divider.focus();
  go();
  await expect(page.locator('.app-tabs').getByRole('link', { name: /^Members/ })).toBeVisible();
  release('repos');
  await expect(rows(page)).toHaveCount(100);
  await expect(divider).toBeFocused();
});
