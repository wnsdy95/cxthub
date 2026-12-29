import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture, type ApiResponse } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { ko } from '../src/i18n/locales/ko';

const sha = (letter: string) => letter.repeat(40);
const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;
const hash = `sha256:${'0'.repeat(64)}`;
const commit = (letter: string, minute: number, subject: string) => ({ sha: sha(letter), rule: 'printed-number', subject, created_at: at(minute) });
const parser = commit('a', 10, 'Add the parser'), report = commit('b', 20, 'Report what the parser misses');

// A session of two segments, of 40 and 3 events: the first is longer than a page of the conversation.
const segments = [
  { first: 'm1', last: 'm2', first_ordinal: 0, last_ordinal: 1, commands: 6, events: 40, started_at: at(0), ended_at: at(10), commits: [parser] },
  { first: 'm3', last: 'm4', first_ordinal: 2, last_ordinal: 3, commands: 2, first_event: 40, events: 3, started_at: at(11), ended_at: at(20), commits: [report] },
];
const summary = {
  provider: 'claude', session_id: 'session-1', sub: false, revision: 1, body_hash: hash, records: 4, commands: 8, segments: 2, machine: 'laptop', uploader: 'member',
  started_at: at(0), ended_at: at(20), content: true, updated_at: at(30),
  commits: [parser, report].map(({ sha: made, rule, subject, created_at }, index) => ({ sha: made, segment_no: index + 1, rule, subject, created_at })),
};
const commits = [report, parser].map(({ sha: made, subject, created_at }, index) => (
  { sha: made, parents: index ? [] : [sha('a')], author_name: 'Alice', authored_at: created_at, committed_at: created_at, subject }));

type Tools = (offset: number, end: number) => ApiResponse;
/** A repository with that session. `tools` answers what its events used; `asked` collects the ranges it was asked for. */
function openRepository(page: Page, tools: Tools, asked: string[] = [], held: object[] = segments, total = 43) {
  return installApiFixture(page, ({ method, pathname, searchParams }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { body: { id: 'member', username: 'alice', locale: 'en' } };
    if (pathname === '/api/v1/repositories') return { body: [{ id: 'repository', name: 'app', slug: 'app', owner_username: 'alice', visibility: 'private', effective_role: 'member' }] };
    if (pathname === '/api/v1/repositories/repository/members') return { body: [{ repository_id: 'repository', user_id: 'member', role: 'member' }] };
    if (pathname === '/api/v1/repos') return { body: [{ id: 'repo', default_branch: 'main', remote_url: 'https://example.test/alice/app' }] };
    const resource = pathname.match(/^\/api\/v1\/repos\/repo\/(.+)$/)?.[1];
    if (!resource) return undefined;
    if (resource.startsWith('settings/') || resource === 'secrets') return { body: null };
    if (resource === 'anchored-sessions') return { body: [summary] };
    if (resource === 'remote-git') return { body: { default_branch: 'main', synced_at: at(30), commits, branches: [{ name: 'main', sha: sha('b') }], pulls: [] } };
    const made = resource.match(/^anchored-commits\/([ab])\1{39}(\/summaries)?$/);
    if (made) {
      const no = made[1] === 'a' ? 1 : 2;
      return { body: made[2] ? [] : [{ provider: 'claude', session_id: 'session-1', segment_no: no, rule: 'printed-number', segment: { no, ...segments[no - 1] } }] };
    }
    if (resource === 'anchored-sessions/claude/session-1') {
      return { body: { repo_id: 'repo', provider: 'claude', session_id: 'session-1', uploader: 'member', revision: 1, body_hash: hash, created_at: at(30), updated_at: at(30),
        body: { rule_version: 1, sub: false, scope: 'working-folder', machine: 'laptop', started_at: at(0), ended_at: at(20), records: 4, commands: 8, copied_records: 0, segments: held,
          content: { events: total } } } };
    }
    if (resource === 'anchored-sessions/claude/session-1/calls') return { body: [] };
    if (resource === 'anchored-sessions/claude/session-1/events') {
      const offset = Number(searchParams.get('offset')), end = Math.min(total, offset + 20);
      return { body: { offset, next: end === total ? -1 : end, events: Array.from({ length: end - offset }, (_, index) => (
        { kind: 'message', role: (offset + index) % 2 ? 'assistant' : 'user', seq: offset + index, event_index: offset + index, blocks: [{ type: 'text', text: `Message ${offset + index}` }] })) } };
    }
    if (resource === 'anchored-sessions/claude/session-1/tools') {
      asked.push(`${searchParams.get('offset')}-${searchParams.get('end')}`);
      return tools(Number(searchParams.get('offset')), Number(searchParams.get('end')));
    }
    return undefined;
  });
}
/** The first segment is counted in two answers; the second used nothing but one server. */
const counted: Tools = offset => ({ body: offset === 0
  ? { mcp: [{ name: 'plugin_review_slack', calls: 5 }, { name: 'issue-tracker', calls: 3 }], skills: [{ name: 'review:security', calls: 2 }], next: 25 }
  : offset === 25 ? { mcp: [{ name: 'issue-tracker', calls: 9 }, { name: 'claude_ai_Google_Drive', calls: 1 }, { name: 'docs', calls: 1 }],
    skills: [{ name: 'pdf', calls: 1 }, { name: 'house-style:commits', calls: 1 }], next: -1 }
  : { mcp: [{ name: 'issue-tracker', calls: 1 }], skills: [], next: -1 } });
const line = (page: Page) => page.locator('.anchor-conversation details').filter({ has: page.locator('summary', { hasText: 'Used here' }) });

test('a commit\'s conversation says at its head what all of its segment used, and opens to the names', async ({ page }) => {
  const errors = capturePageErrors(page);
  const asked: string[] = [];
  const unexpected = await openRepository(page, counted, asked);
  await page.goto(`/alice/app?tab=sessions&commit=${sha('a')}`);
  // The page has read 20 of the 40 events; the line stands for all of them.
  await expect(page.getByText('Message 19', { exact: true })).toBeAttached();
  await expect(line(page).locator('summary')).toHaveText('Used here: MCP 4 · Skills 3 · Plugins 2');
  expect(asked).toEqual(['0-40', '25-40']);
  expect(await line(page).evaluate(node => Boolean(node.compareDocumentPosition(document.querySelector('.anchor-conversation .msg')!) & Node.DOCUMENT_POSITION_FOLLOWING))).toBe(true);
  await expect(line(page).getByRole('listitem')).toHaveCount(0);
  await line(page).locator('summary').click();
  await expect(line(page).getByRole('listitem')).toHaveText([
    'issue-tracker 12 calls', 'slack 5 calls', 'claude_ai_Google_Drive 1 call', 'docs 1 call',
    'review:security 2 calls', 'house-style:commits 1 call', 'pdf 1 call', 'review 7 calls', 'house-style 1 call']);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('each segment of a session has the line of its own', async ({ page }) => {
  const asked: string[] = [];
  const unexpected = await openRepository(page, counted, asked);
  await page.goto('/alice/app?tab=sessions&session=claude%3Asession-1&segment=2');
  await expect(line(page).locator('summary')).toHaveText('Used here: MCP 1');
  expect(asked).toEqual(['40-43']);
  await page.goto('/alice/app?tab=sessions&session=claude%3Asession-1');
  await expect(line(page).locator('summary')).toHaveText(['Used here: MCP 4 · Skills 3 · Plugins 2']);
  await page.getByText('Message 19', { exact: true }).scrollIntoViewIfNeeded();
  await page.getByText('Message 39', { exact: true }).scrollIntoViewIfNeeded();
  await expect(line(page).locator('summary')).toHaveText(['Used here: MCP 4 · Skills 3 · Plugins 2', 'Used here: MCP 1']);
  expect(unexpected).toEqual([]);
});

test('the conversation never waits for a count, and only what comes on screen is counted', async ({ page }) => {
  // Twenty segments of eight events, and a server whose counts take as long as they like.
  const many = Array.from({ length: 20 }, (_, no) => ({ ...segments[1], first_event: no * 8, events: 8, commits: [] }));
  const asked: string[] = [];
  let answer = () => {};
  const slow = new Promise<void>(resolve => { answer = resolve; });
  await openRepository(page, () => ({ body: { mcp: [{ name: 'docs', calls: 1 }], skills: [], next: -1 } }), [], many, 160);
  await page.route('**/tools?*', async route => {
    const { searchParams } = new URL(route.request().url());
    asked.push(`${searchParams.get('offset')}-${searchParams.get('end')}`);
    await slow;
    await route.fallback();
  });
  await page.goto('/alice/app?tab=sessions&session=claude%3Asession-1&event=70');
  await expect(page.getByText('Message 70', { exact: true })).toBeInViewport();
  const place = (await page.getByText('Message 72', { exact: true }).boundingBox())!.y;
  expect(asked.length).toBeLessThanOrEqual(1);
  answer();
  // The next segment begins below the event, on screen: its line comes and moves nothing.
  await expect.poll(() => asked).toContain('72-80');
  await expect(page.locator('[data-part="10"] + .anchor-used summary')).toHaveText('Used here: MCP 1');
  expect((await page.getByText('Message 72', { exact: true }).boundingBox())!.y).toBe(place);
  await page.waitForLoadState('networkidle');
  expect(asked).not.toContain('24-32');
});

for (const [name, tools] of Object.entries<Tools>({
  'nothing was used': () => ({ body: { mcp: [], skills: [], next: -1 } }),
  'the server does not count yet': () => ({ status: 404, contentType: 'text/plain', body: '404 page not found' }),
  'only the first events could be counted': offset => (offset ? { status: 422, body: { error: { message: 'no', code: 'validation' } } } : counted(offset, 40)),
})) {
  test(`there is no line where ${name}, and the conversation is read as ever`, async ({ page }) => {
    const errors = capturePageErrors(page);
    const asked: string[] = [];
    await openRepository(page, tools, asked);
    await page.goto(`/alice/app?tab=sessions&commit=${sha('a')}`);
    await expect(page.getByText('Message 19', { exact: true })).toBeAttached();
    await page.waitForLoadState('networkidle');
    expect(asked).not.toEqual([]);
    await expect(line(page)).toHaveCount(0);
    await expect(page.locator('.anchor-conversation [role="alert"]')).toHaveCount(0);
    expect(errors).toEqual([]);
  });
}

for (const [locale, scheme, width] of [['en', 'light', 1440], ['ko', 'dark', 1440], ['en', 'dark', 390], ['ko', 'light', 390]] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    test(`the open line breaks no accessibility rule and never scrolls sideways (${locale}, ${scheme}, ${width}px)`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
      // A name as long as a connector's can be.
      await openRepository(page, () => ({ body: { mcp: [{ name: `connector_${'0123456789abcdef'.repeat(6)}`, calls: 1200 }], skills: [{ name: 'review:security', calls: 1 }], next: -1 } }));
      for (const search of [`commit=${sha('a')}`, 'session=claude%3Asession-1']) {
        await page.goto(`/alice/app?tab=sessions&${search}`);
        const used = page.locator('.anchor-conversation details').first();
        await expect(used.locator('summary')).toHaveText(locale === 'ko' ? `${ko.anchored.used} MCP 1 · ${ko.anchored.used_skills} 1 · ${ko.anchored.used_plugins} 1` : 'Used here: MCP 1 · Skills 1 · Plugins 1');
        await expectNoAxeViolations(page, `${search}, closed`);
        await used.locator('summary').click();
        await expect(used.getByRole('listitem')).toHaveCount(3);
        await expectNoAxeViolations(page, `${search}, open`);
        expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), search).toBeLessThanOrEqual(0);
      }
    });
  });
}
