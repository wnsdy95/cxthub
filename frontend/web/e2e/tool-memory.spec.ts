import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture, type ApiResponse } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { ko } from '../src/i18n/locales/ko';

const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;
const hash = `sha256:${'0'.repeat(64)}`;
const TOTAL = 900, MEMORY = 700, WITHHELD = 3;
const opener = 'This session is being continued from a previous conversation that ran out of context.';
const text = `${opener}\n\n1. Key Technical Concepts:\n   - The limit stays at 30.\n\n2. Errors and fixes:\n   - The parser read a tab as two columns.`;

interface World { memory?: () => ApiResponse; text?: string; total?: number; revision?: () => number; asked?: string[] }
/** A repository with one session of 900 events, which the tool compacted at the 700th. */
function openRepository(page: Page, { memory = () => ({ body: { event: MEMORY, written_at: at(40) } }), text: written = text, total = TOTAL, revision = () => 1, asked = [] }: World = {}) {
  return installApiFixture(page, ({ method, pathname, searchParams }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { body: { id: 'member', username: 'alice', locale: 'en' } };
    if (pathname === '/api/v1/repositories') return { body: [{ id: 'repository', name: 'app', slug: 'app', owner_username: 'alice', visibility: 'private', effective_role: 'member' }] };
    if (pathname === '/api/v1/repositories/repository/members') return { body: [{ repository_id: 'repository', user_id: 'member', role: 'member' }] };
    if (pathname === '/api/v1/repos') return { body: [{ id: 'repo', default_branch: 'main', remote_url: 'https://example.test/alice/app' }] };
    const resource = pathname.match(/^\/api\/v1\/repos\/repo\/(.+)$/)?.[1];
    if (!resource) return undefined;
    if (resource === 'revision') return { body: { revision: `0.0.${revision()}` } };
    if (resource.startsWith('settings/') || resource === 'secrets') return { body: null };
    if (resource === 'remote-git') return { body: { default_branch: 'main', synced_at: at(50), commits: [], branches: [], pulls: [] } };
    const report = { provider: 'claude', session_id: 'session-1', uploader: 'member', revision: revision(), body_hash: hash, updated_at: at(50) };
    const uncommitted = { first: 'm1', last: 'm2', first_ordinal: 0, last_ordinal: 1, commands: 6, events: total, started_at: at(0), ended_at: at(50), places: [], unplaced: true };
    if (resource === 'anchored-sessions') return { body: [{ ...report, sub: false, records: 4, commands: 6, segments: 0, machine: 'laptop', started_at: at(0), ended_at: at(50), content: true, commits: [] }] };
    if (resource === 'anchored-sessions/claude/session-1') {
      return { body: { ...report, repo_id: 'repo', created_at: at(50), body: { rule_version: 1, sub: false, scope: 'working-folder', machine: 'laptop', started_at: at(0), ended_at: at(50),
        records: 4, commands: 6, copied_records: 0, segments: [], uncommitted, content: { events: total } } } };
    }
    if (resource === 'anchored-sessions/claude/session-1/calls') return { body: [] };
    if (resource === 'anchored-sessions/claude/session-1/tool-memory') return memory();
    if (resource === 'anchored-sessions/claude/session-1/event-fragments') {
      asked.push(`piece ${searchParams.get('index')}`);
      return { body: { event_index: Number(searchParams.get('index')), byte_offset: 0, next: -1, total_bytes: 20, json_fragment: '{"kind":"message"  }' } };
    }
    if (resource === 'anchored-sessions/claude/session-1/events') {
      const offset = Number(searchParams.get('offset')), one = searchParams.get('view') === 'raw', end = Math.min(total, offset + (one ? 1 : 20));
      asked.push(`${offset}${one ? ' whole' : ''}`);
      return { body: { offset, next: end === total ? -1 : end, events: Array.from({ length: end - offset }, (_, index) => {
        const place = offset + index;
        if (place === WITHHELD) return { kind: 'message', role: 'user', seq: place, event_index: place, compact_summary: true, withheld: true };
        if (place === MEMORY) {
          const event = { kind: 'message', role: 'user', seq: place, event_index: place, compact_summary: true };
          return written.length > 128 * 1024 ? { ...event, deferred: true, event_bytes: written.length } : { ...event, blocks: [{ type: 'text', text: written }] };
        }
        return { kind: 'message', role: place % 2 ? 'assistant' : 'user', seq: place, event_index: place, blocks: [{ type: 'text', text: `Message ${place}` }] };
      }) } };
    }
    return undefined;
  });
}
const SESSION = '/alice/app?tab=sessions&session=claude%3Asession-1';
const memoryFold = (page: Page) => page.locator('.anchor-memory details');

test('a session says that the coding tool wrote a memory of it, and opens it without reading as far', async ({ page }) => {
  const errors = capturePageErrors(page);
  const asked: string[] = [];
  let answer = () => {};
  const held = new Promise<void>(resolve => { answer = resolve; });
  const unexpected = await openRepository(page, { asked });
  await page.route('**/tool-memory', async route => { await held; await route.fallback(); });
  await page.goto(SESSION);
  const first = page.getByText('Message 1', { exact: true });
  await expect(first).toBeVisible();
  await expect(memoryFold(page)).toHaveCount(0);
  const before = (await first.boundingBox())!.y;
  answer();
  await expect(memoryFold(page).locator('summary')).toHaveText(/^Claude’s own memory of this session · .*2031/);
  expect((await first.boundingBox())!.y).toBe(before);
  // Its text is read when it is opened.
  expect(asked).not.toContain(`${MEMORY} whole`);
  await memoryFold(page).locator('summary').click();
  await expect(memoryFold(page)).toContainText('Claude wrote this when it compacted the conversation');
  await expect(memoryFold(page)).toContainText('The limit stays at 30.');
  await expect(memoryFold(page)).toContainText('The parser read a tab as two columns.');
  await expect(memoryFold(page).getByRole('button')).toHaveCount(0);
  expect(asked).toContain(`${MEMORY} whole`);
  expect(asked.filter(read => Number(read) >= 100)).toEqual([]);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a long memory is shown in part until all of it is asked for', async ({ page }) => {
  await openRepository(page, { text: `${text}\n\n${'A sentence of the memory. '.repeat(900)}\n\nThe last line.` });
  await page.goto(SESSION);
  await memoryFold(page).locator('summary').click();
  await expect(memoryFold(page)).toContainText('The limit stays at 30.');
  await expect(memoryFold(page)).not.toContainText('The last line.');
  await memoryFold(page).getByRole('button', { name: 'Show all' }).click();
  await expect(memoryFold(page)).toContainText('The last line.');
  await memoryFold(page).getByRole('button', { name: 'Show less' }).click();
  await expect(memoryFold(page)).not.toContainText('The last line.');
});

test('a memory too large to be read at once is read piece by piece', async ({ page }) => {
  const asked: string[] = [];
  await openRepository(page, { text: 'x'.repeat(200 * 1024), asked });
  await page.goto(SESSION);
  await memoryFold(page).locator('summary').click();
  await expect(memoryFold(page)).toContainText('Only this part is loaded.');
  expect(asked).toContain(`piece ${MEMORY}`);
});

test('an open memory stays open while its session goes on', async ({ page }) => {
  let revision = 1;
  await openRepository(page, { revision: () => revision, memory: () => ({ body: { event: MEMORY, written_at: at(40) } }) });
  await page.goto(SESSION);
  await memoryFold(page).locator('summary').click();
  await expect(memoryFold(page)).toContainText('The limit stays at 30.');
  await memoryFold(page).evaluate(node => { (node as HTMLElement & { kept?: boolean }).kept = true; });
  const again = page.waitForRequest('**/tool-memory');
  revision = 2;
  await again;
  await page.waitForLoadState('networkidle');
  await expect(memoryFold(page)).toContainText('The limit stays at 30.');
  expect(await memoryFold(page).evaluate(node => (node as HTMLElement & { kept?: boolean }).kept)).toBe(true);
});

for (const [name, memory] of Object.entries<() => ApiResponse>({
  'the tool wrote none': () => ({ body: null }),
  'the server does not find them yet': () => ({ status: 404, contentType: 'text/plain', body: '404 page not found' }),
  'they cannot be looked for': () => ({ status: 500, body: { error: { message: 'no', code: 'internal' } } }),
})) {
  test(`there is no line where ${name}, and the conversation is read as ever`, async ({ page }) => {
    await openRepository(page, { memory, total: 40 });
    const answered = page.waitForResponse('**/tool-memory');
    await page.goto(SESSION);
    await answered;
    await expect(page.getByText('Message 1', { exact: true })).toBeVisible();
    await expect(page.locator('.anchor-memory')).toHaveCount(0);
    await expect(page.locator('.anchor-conversation [role="alert"]')).toHaveCount(0);
  });
}

test('a summary that tells of parts not pushed yet stands in the conversation without its words', async ({ page }) => {
  await openRepository(page, { memory: () => ({ body: null }) });
  for (const view of ['', '&view=all']) {
    await page.goto(SESSION + view);
    await expect(page.locator(`[data-event-index="${WITHHELD}"]`)).toHaveText('◈ The coding tool summarised the conversation here. Its summary also tells of work that is not pushed yet, so it is not shown.');
    await expect(page.locator(`[data-event-index="${WITHHELD}"] details`)).toHaveCount(0);
  }
});

for (const [locale, scheme, width] of [['en', 'light', 1440], ['ko', 'dark', 1440], ['en', 'dark', 390], ['ko', 'light', 390]] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    test(`the memory breaks no accessibility rule and never scrolls sideways (${locale}, ${scheme}, ${width}px)`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
      await openRepository(page, { text: `${text}\n   - \`${'0123456789abcdef'.repeat(12)}\`\n\n## Files\n\n${'word '.repeat(4000)}` });
      await page.goto(SESSION);
      await expect(memoryFold(page).locator('summary')).toContainText(locale === 'ko' ? ko.anchored.memory.replace('{tool}', 'Claude') : 'Claude’s own memory of this session');
      await expectNoAxeViolations(page, 'closed');
      await memoryFold(page).locator('summary').click();
      await expect(memoryFold(page)).toContainText('The limit stays at 30.');
      await expectNoAxeViolations(page, 'open');
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
    });
  });
}
