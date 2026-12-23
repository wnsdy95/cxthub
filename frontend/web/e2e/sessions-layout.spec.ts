import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { ko } from '../src/i18n/locales/ko';

const sha = (letter: string) => letter.repeat(40);
const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;
const hash = `sha256:${'0'.repeat(64)}`;
const LONG = 'claude/a-branch-name-long-enough-to-wrap-more-than-once-on-any-phone-screen';
// A title in Hangul longer than a line, from words the app itself has.
const HANGUL = `${ko.anchored.emptyTitle} ${ko.anchored.emptySetupLead}`;

// Six sessions end at one commit: one more than the switcher shows before the rest are asked for.
const sessions = Array.from({ length: 6 }, (_, index) => ({
  provider: index % 2 ? 'codex' : 'claude', session_id: `session-${index}`, sub: false, revision: 1, body_hash: hash, records: 4, commands: 2, segments: 1, machine: 'laptop',
  uploader: 'member', started_at: at(index), ended_at: at(index + 5), content: true, updated_at: at(30),
  commits: [{ sha: sha('b'), segment_no: 1, rule: 'printed-number', subject: HANGUL, created_at: at(20) }],
}));
const range = { no: 1, first: 'r1', last: 'r2', first_ordinal: 0, last_ordinal: 1, commands: 2, events: 2, started_at: at(0), ended_at: at(5), commits: [{ sha: sha('b'), rule: 'printed-number', subject: HANGUL, created_at: at(20) }] };
const commits = [
  { sha: sha('b'), parents: [sha('a')], author_name: 'Alice', authored_at: at(20), committed_at: at(20), subject: HANGUL },
  { sha: sha('a'), parents: [], author_name: 'Alice', authored_at: at(10), committed_at: at(10), subject: 'Start the project' },
];

async function sessionsFixture(page: Page) {
  return installApiFixture(page, ({ method, pathname, searchParams }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { body: { id: 'member', username: 'alice', locale: 'en' } };
    if (pathname === '/api/v1/repositories') return { body: [{ id: 'repository', name: 'app', slug: 'app', owner_username: 'alice', visibility: 'private', effective_role: 'member' }] };
    if (pathname === '/api/v1/repositories/repository/members') return { body: [{ repository_id: 'repository', user_id: 'member', role: 'member' }] };
    if (pathname === '/api/v1/repos') return { body: [{ id: 'repo', default_branch: 'main', remote_url: 'https://example.test/alice/app' }] };
    const resource = decodeURIComponent(pathname).match(/^\/api\/v1\/repos\/repo\/(.+)$/)?.[1];
    if (!resource) return undefined;
    if (resource.startsWith('settings/') || resource === 'secrets') return { body: null };
    if (resource === 'anchored-sessions') return { body: sessions };
    if (['worktrees', 'anchored-notes', 'branch-lifetimes'].includes(resource)) return { body: [] };
    if (resource === 'remote-git') {
      return { body: { default_branch: 'main', synced_at: at(30), commits, branches: [{ name: 'main', sha: sha('b') }, { name: LONG, sha: sha('a') }],
        pulls: [{ number: 12, title: HANGUL, state: 'open', head_ref: LONG, head_sha: sha('b'), base_ref: 'main', commits: [sha('b')], updated_at: at(29) }] } };
    }
    if (/^anchored-commits\/[0-9a-f]{40}\/summaries$/.test(resource)) return { body: [] };
    if (/^anchored-commits\/[0-9a-f]{40}$/.test(resource)) {
      return { body: sessions.map(session => ({ provider: session.provider, session_id: session.session_id, segment_no: 1, rule: 'printed-number', segment: range })) };
    }
    const session = resource.match(/^anchored-sessions\/(claude|codex)\/(session-\d)(\/calls|\/events)?$/);
    if (session?.[3] === '/calls') return { body: [] };
    if (session?.[3] === '/events' && searchParams.get('offset') === '0') {
      return { body: { offset: 0, next: -1, events: [
        { kind: 'message', role: 'user', seq: 0, event_index: 0, blocks: [{ type: 'text', text: `Asked in ${session[2]}` }] },
        { kind: 'message', role: 'assistant', seq: 1, event_index: 1, blocks: [{ type: 'text', text: 'Done.\n\n| File | Change |\n|---|---|\n| `a.go` | new check |' }] },
      ] } };
    }
    if (session && !session[3]) {
      return { body: { repo_id: 'repo', provider: session[1], session_id: session[2], uploader: 'member', revision: 1, body_hash: hash, created_at: at(30), updated_at: at(30),
        body: { rule_version: 1, sub: false, scope: 'working-folder', machine: 'laptop', started_at: at(0), ended_at: at(5), records: 4, commands: 2, copied_records: 0, segments: [range],
          content: { doc: `sha256:${'2'.repeat(64)}`, events: 2 } } } };
    }
    return undefined;
  });
}
const sideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

test('the segments of a commit are picked with the keyboard, and the one that is open is in the address', async ({ page }) => {
  const errors = capturePageErrors(page);
  const unexpected = await sessionsFixture(page);
  await page.goto(`/alice/app?tab=sessions&commit=${sha('b')}`);
  const list = page.getByRole('tablist', { name: /Segments/ });
  const tabs = list.getByRole('tab');
  await expect(tabs).toHaveCount(5);
  const first = tabs.first();
  await expect(first).toHaveAttribute('aria-selected', 'true');
  const opened = await page.getByRole('tabpanel').getByText(/^Asked in session-\d$/).textContent();

  // The arrow keys move among the segments and open nothing; Enter opens the one that has the focus.
  await first.focus();
  await page.keyboard.press('ArrowDown');
  await expect(tabs.nth(1)).toBeFocused();
  await expect(first).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('End');
  await expect(tabs.nth(4)).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(first).toBeFocused();
  await page.keyboard.press('ArrowUp');
  await page.keyboard.press('Enter');
  await expect(tabs.nth(4)).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('tabpanel').getByText(/^Asked in session-\d$/)).not.toHaveText(opened!);
  const address = page.url();
  expect(address).toContain('segment=');

  // The rest are shown on request, and the first of them takes the focus.
  await page.getByRole('button', { name: 'Show 1 more' }).click();
  await expect(tabs).toHaveCount(6);
  await expect(tabs.nth(5)).toBeFocused();
  await page.goto(address);
  await expect(tabs.nth(4)).toHaveAttribute('aria-selected', 'true');
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('each command that starts work from a commit has its own copy button', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await sessionsFixture(page);
  await page.goto(`/alice/app?tab=sessions&commit=${sha('b')}`);
  await page.getByText('Fork from this commit').click();
  const command = `cxt fork codex session-1 --at ${sha('b')}`;
  await page.getByRole('button', { name: `Copy: ${command}`, exact: true }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(command);
  await expect(page.locator('.anchor-fork-command').getByRole('button')).toHaveCount(1 + sessions.length);
});

test('the divider moves with the arrow keys and stays where it was left', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await sessionsFixture(page);
  await page.goto('/alice/app?tab=sessions');
  const divider = page.getByRole('separator', { name: /./ });
  const list = page.locator('.app-pane-list');
  const before = (await list.boundingBox())!.width;
  const value = Number(await divider.getAttribute('aria-valuenow'));
  await divider.focus();
  await page.keyboard.press('Shift+ArrowRight');
  await expect(divider).toHaveAttribute('aria-valuenow', String(value + 10));
  const wider = (await list.boundingBox())!.width;
  expect(wider).toBeGreaterThan(before + 80);
  await page.reload();
  await expect(divider).toHaveAttribute('aria-valuenow', String(value + 10));
  await divider.focus();
  await page.keyboard.press('Enter');
  await expect(divider).toHaveAttribute('aria-valuenow', String(value));
});

test('the theme is Auto until one is picked, which is kept', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'dark' });
  await sessionsFixture(page);
  await page.goto('/alice/app?tab=sessions');
  const themes = page.getByRole('group', { name: 'Theme' });
  await expect(page.locator('.app-pane-list')).toBeVisible();
  const ground = () => page.evaluate(() => getComputedStyle(document.querySelector('.app-pane-list')!).backgroundColor);
  await expect(themes.getByRole('radio', { name: 'Auto' })).toBeChecked();
  const dark = await ground();
  await themes.getByRole('radio', { name: 'Auto' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(themes.getByRole('radio', { name: 'Light' })).toBeChecked();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await expect(page.locator('.app-pane-list')).toBeVisible();
  expect(await ground()).not.toBe(dark);
  await page.reload();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await expect(page.locator('.app-pane-list')).toBeVisible();
  expect(await ground()).not.toBe(dark);
  await themes.getByTitle('Auto').click();
  await expect(page.locator('html')).not.toHaveAttribute('data-theme', /./);
  expect(await ground()).toBe(dark);
});

test('on a phone the list and the commit are one page each, and the conversation starts on the first screen', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await sessionsFixture(page);
  await page.goto('/alice/app?tab=sessions');
  const row = page.locator(`[data-commit="${sha('b')}"]`);
  await expect(row).toBeVisible();
  await expect(page.getByRole('region', { name: 'Selected item' })).toBeHidden();
  await row.click();
  await expect(row).toBeHidden();
  const conversation = page.getByText(/^Asked in session-\d$/);
  await expect(conversation).toBeVisible();
  await expect(conversation).toBeInViewport();
  await page.getByRole('link', { name: 'Back to commits' }).click();
  await expect(row).toBeInViewport();
});

// Long names and Hangul titles, in both languages and both themes, at the three widths.
const VIEWS = {
  'the commits': ['', `&commit=${sha('b')}`, '&pull=12', `&branch=${LONG}`],
  'the lists': ['&show=all', '&show=held', '&show=waiting'],
  'a session and the details': ['&session=claude%3Asession-0', '&show=details'],
};
for (const [locale, scheme, width] of [['en', 'light', 1440], ['ko', 'dark', 1440], ['ko', 'light', 768], ['en', 'dark', 375], ['ko', 'light', 375]] as const) {
  for (const [name, searches] of Object.entries(VIEWS)) {
    test.describe(`the browser is in ${locale}`, () => {
      test.use({ locale });
      test(`${name} break no accessibility rule and never scroll sideways (${locale}, ${scheme}, ${width}px)`, async ({ page }) => {
        await page.setViewportSize({ width, height: 900 });
        await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
        const errors = capturePageErrors(page);
        const unexpected = await sessionsFixture(page);
        for (const search of searches) {
          await page.goto(`/alice/app?tab=sessions${search}`);
          await expect(page.locator('.app-stage :is(.app-page, .app-panes)')).toBeVisible();
          await page.waitForLoadState('networkidle');
          await expect(page.locator('#side-menu-button')).toBeVisible();
          await expectNoAxeViolations(page, search || 'the list');
          expect(await sideways(page), search).toBeLessThanOrEqual(0);
        }
        if (width < 1200 && name === 'the lists') {
          await page.locator('#side-menu-button').click();
          await expect(page.locator('#side-menu')).toBeFocused();
          await expectNoAxeViolations(page, 'the side menu');
          expect(await sideways(page)).toBeLessThanOrEqual(0);
        }
        expect(errors).toEqual([]);
        expect(unexpected).toEqual([]);
      });
    });
  }
}

// A squash merge makes the newest commit, and no session made it: only the pushed commits name it.
for (const late of ['remote-git', 'anchored-sessions'] as const) test(`the newest commit opens beside the list, also when ${late} answers last`, async ({ page }) => {
  await sessionsFixture(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  let answer = () => {};
  const held = new Promise<void>((resolve) => { answer = resolve; });
  await page.route(`**/api/v1/repos/repo/${late}*`, async (route) => {
    await held;
    await route.fallback();
  });
  const squash = { sha: sha('d'), parents: [sha('b')], author_name: 'Alice', authored_at: at(40), committed_at: at(40), subject: 'Squashed (#12)' };
  if (late === 'anchored-sessions') await page.route('**/api/v1/repos/repo/remote-git*', (route) => route.fulfill({ json: { default_branch: 'main', synced_at: at(41), commits: [squash, ...commits], branches: [{ name: 'main', sha: sha('d') }], pulls: [] } }));
  else await page.route('**/api/v1/repos/repo/remote-git*', async (route) => {
    await held;
    await route.fulfill({ json: { default_branch: 'main', synced_at: at(41), commits: [squash, ...commits], branches: [{ name: 'main', sha: sha('d') }], pulls: [] } });
  });
  await page.goto('/alice/app?tab=sessions');
  // What came first is listed; no commit is opened that would not stay.
  await expect(page.locator(`[data-commit="${sha('b')}"]`)).toBeVisible();
  await expect(page.locator('.anchor-commit-row.on')).toHaveCount(0);
  await expect(page.getByRole('heading', { name: /\S/, level: 2 }).and(page.locator('.anchor-commit-title'))).toHaveCount(0);
  answer();
  await expect(page.locator('.anchor-commit-title')).toHaveText('Squashed (#12)');
});

for (const width of [1440, 390]) test(`the box to start work from a commit opens under the actions, and none of them moves, at ${width} px`, async ({ page }) => {
  await sessionsFixture(page);
  await page.setViewportSize({ width, height: 900 });
  await page.goto(`/alice/app?tab=sessions&commit=${sha('b')}`);
  const fork = page.getByRole('button', { name: 'Fork from this commit' }), compare = page.getByRole('link', { name: 'Set as compare base' }), box = page.locator('.anchor-fork');
  const places = async () => [await fork.boundingBox(), await compare.boundingBox()];
  const before = await places();
  await expect(box).toBeHidden();
  await fork.click();
  await expect(fork).toHaveAttribute('aria-expanded', 'true');
  await expect(box).toBeVisible();
  expect(await places()).toEqual(before);
  expect((await box.boundingBox())!.y).toBeGreaterThanOrEqual(before[1]!.y + before[1]!.height);
  expect(await sideways(page)).toBe(0);
  await expectNoAxeViolations(page, `the box at ${width} px`);
  await fork.press('Enter');
  await expect(box).toBeHidden();
  await expect(fork).toBeFocused();
});
