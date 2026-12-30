// The server is down: what is shown, what counts as down, and how the page goes on.
import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture, openDetails, type ApiRequest, type ApiResponse } from './api-fixture';
import { expectAccessible } from './axe';

const WINDOW = { windows: [{ start: '2031-01-02T13:00:00Z', end: '2031-01-02T13:30:00Z' }] };
const SUSPENDED = '<!doctype html><title>Service Suspended</title><p>This service has been suspended by its owner.</p>';

/** `stopsAtWrite`: the server goes down with the next write, which nothing the page asks by itself can then come before. */
interface State { down: boolean; stopsAtWrite: boolean; network: boolean; now: string; dated: boolean; planned: { origin?: string; windows: { start: string; end: string }[] }; health: number; files: number; writes: string[]; fail?: (request: ApiRequest) => ApiResponse | undefined }

function answers({ method, pathname }: ApiRequest): ApiResponse | undefined {
  if (method !== 'GET') return undefined;
  if (pathname === '/api/v1/me') return { body: { id: 'member', username: 'alice', name: 'Alice', email: 'alice@example.test', locale: 'en' } };
  if (pathname === '/api/v1/repositories') return { body: [{ id: 'repository', name: 'app', slug: 'app', owner_username: 'alice', visibility: 'private', effective_role: 'owner' }] };
  if (pathname === '/api/v1/repositories/repository/members') return { body: [{ repository_id: 'repository', user_id: 'member', username: 'alice', role: 'owner' }] };
  if (pathname === '/api/v1/repositories/repository/invites') return { body: [] };
  if (pathname === '/api/v1/repos') return { body: [{ id: 'repo', default_branch: 'main', remote_url: 'https://example.test/alice/app', description: 'Before' }] };
  if (pathname === '/api/v1/billing/plans') return { status: 503, body: { error: { code: 'billing_unavailable', message: 'billing is not available on this server' } } };
  if (pathname.startsWith('/api/v1/repos/repo/settings/') || pathname.endsWith('/secrets')) return { body: null };
  if (pathname === '/api/v1/public/namespaces/alice') return { body: { kind: 'user', user: { name: 'Alice', username: 'alice', created_at: '2026-01-01T00:00:00Z' }, repositories: [] } };
  return undefined;
}

/** Everything goes through `state`: the API as the web host's proxy hands it on, and the file with the planned times. */
async function setUp(page: Page, over: Partial<State> = {}): Promise<State> {
  const state: State = { down: false, stopsAtWrite: false, network: true, now: '2031-01-02T13:10:00Z', dated: true, planned: WINDOW, health: 0, files: 0, writes: [], ...over };
  const date = (): Record<string, string> => (state.dated ? { date: new Date(state.now).toUTCString() } : {});
  // The reader's own clock is a year off on purpose: nothing may follow it.
  await page.clock.install({ time: '2030-01-02T01:00:00Z' });
  await installApiFixture(page, (request) => state.fail?.(request) ?? answers(request));
  await page.route('**/api/v1/**', async (route) => {
    const request = route.request();
    if (new URL(request.url()).pathname === '/api/v1/health') state.health++;
    if (request.method() !== 'GET') {
      state.writes.push(`${request.method()} ${new URL(request.url()).pathname}`);
      if (state.stopsAtWrite) state.down = true;
    }
    if (!state.network) return route.abort('internetdisconnected');
    if (state.down) return route.fulfill({ status: 503, contentType: 'text/html', body: SUSPENDED, headers: date() });
    return route.fallback();
  });
  await page.route('**/maintenance.json', async (route) => {
    state.files++;
    if (!state.network) return route.abort('internetdisconnected');
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ origin: new URL(route.request().url()).origin, ...state.planned }), headers: date() });
  });
  return state;
}

/** Lets time pass in small steps, so that answers come in between. */
async function pass(page: Page, seconds: number) {
  for (let left = seconds; left > 0; left -= 1) { await page.clock.runFor(1000); await page.evaluate(() => 0); }
}
/** Until the page has settled that the server is down. */
async function untilDown(page: Page, shown: string) {
  await expect(async () => { await page.clock.runFor(1000); await expect(page.locator(shown)).toBeVisible({ timeout: 100 }); }).toPass({ timeout: 15_000 });
}
/** Jumps past the next check (at most three minutes away). Running there step by step would also run out its time limit. */
async function nextAsk(page: Page) {
  await page.clock.fastForward('03:10');
}
const PAGE = 'main.not-found';
const BAND = '.maintenance-band';
const signedOut = ({ pathname }: ApiRequest) => (pathname === '/api/v1/me' ? { status: 401, body: { error: { code: 'unauthorized', message: 'signed out' } } } : undefined);

for (const width of [1440, 375]) {
  test(`planned: at ${width} px the page counts down to the planned end, and the address opens by itself afterwards`, async ({ page }) => {
    const errors = capturePageErrors(page);
    await page.setViewportSize({ width, height: 800 });
    const state = await setUp(page, { down: true });
    await page.goto('/alice/app?tab=members');
    await untilDown(page, PAGE);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('CXTHub is down for maintenance');
    // The browser's tab says it too, without the time.
    await expect(page).toHaveTitle('CXTHub is down for maintenance');
    const timer = page.getByRole('timer');
    await expect(timer).toHaveText(/^(20: min 00|19: min 5\d) s ?$/);
    await expect(page.locator(PAGE)).toMatchAriaSnapshot('- text: Time left\n- timer: /^\\d+ min \\d+ s$/');
    const before = await timer.textContent();
    state.now = '2031-01-02T13:10:05Z';
    await pass(page, 5);
    expect(await timer.textContent()).not.toBe(before);
    await expect(page.locator(PAGE)).toContainText('cxt sends it the next time it runs after the server is back');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await expectAccessible(page, 'the maintenance page');
    state.down = false;
    await nextAsk(page);
    await expect(page.getByRole('heading', { name: 'Members' }).first()).toBeVisible();
    await expect(page.locator(`${PAGE}, ${BAND}`)).toHaveCount(0);
    await expect(page).toHaveTitle('alice/app \u00b7 CXTHub');
    expect(new URL(page.url()).search).toBe('?tab=members');
    expect(errors).toEqual([]);
  });
}

for (const [language, back] of [['en', 'CXTHub is back.'], ['ko', 'CXTHub\uac00 \ub2e4\uc2dc \uc5f4\ub838\uc2b5\ub2c8\ub2e4.']] as const) {
  test.describe(() => {
    test.use({ locale: language });
    test(`${language}: a screen reader hears once that the server is back, in a status that was there before its words`, async ({ page }) => {
      const state = await setUp(page, { fail: signedOut });
      const status = page.locator('#root > [role="status"].ds-vh:not(#reading)');
      // An ordinary start says nothing.
      await page.goto('/pricing');
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
      await expect(status).toHaveCount(0);
      state.down = true;
      await page.reload();
      await untilDown(page, BAND);
      await expect(status).toHaveText('');
      await expect(status).toHaveCount(1);
      await status.evaluate((element) => { element.setAttribute('data-same', ''); });
      state.down = false;
      await nextAsk(page);
      await expect(status).toHaveText(back);
      await expect(status, 'the element that was there').toHaveAttribute('data-same', '');
      await pass(page, 11);
      await expect(status).toHaveCount(0);
    });
  });
}

test('the countdown shows every second when each step of the clock comes late, and 0:01 is the last', async ({ page }) => {
  const state = await setUp(page, { down: true, now: '2031-01-02T13:29:20Z' });
  // Every timer of the page wakes 60 ms late, as in a busy tab.
  await page.addInitScript(() => {
    const { setTimeout: later, setInterval: often } = window;
    window.setTimeout = ((run: () => void, ms = 0) => later(run, ms + 60)) as typeof window.setTimeout;
    window.setInterval = ((run: () => void, ms = 0) => often(run, ms + 60)) as typeof window.setInterval;
  });
  await page.goto('/alice/app');
  await expect(page.getByRole('timer')).toBeVisible();
  const seen = new Set<number>();
  // From here on no answer sets the page's clock again.
  state.dated = false;
  for (let step = 0; step < 450; step++) {
    const text = await page.evaluate(() => document.querySelector('time[role="timer"]')?.getAttribute('datetime'));
    if (text) seen.add(Number(/(\d+)S$/.exec(text)![1])); else if (seen.size) break;
    await page.clock.runFor(100);
  }
  const shown = [...seen];
  expect(shown).toEqual(Array.from({ length: shown[0] }, (_, at) => shown[0] - at));
  expect(shown.length).toBeGreaterThan(30);
  await expect(page.locator(PAGE)).toContainText('taking a little longer than planned');
});

for (const width of [1440, 390]) {
  test(`at ${width} px nothing beside the band's countdown moves when the hours go`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await setUp(page, { down: true, now: '2031-01-02T12:29:57Z', planned: { windows: [{ start: '2031-01-02T12:00:00Z', end: '2031-01-02T13:30:00Z' }] } });
    await page.goto('/pricing');
    await untilDown(page, BAND);
    const timer = page.locator(BAND).getByRole('timer');
    await expect(timer).toHaveAttribute('datetime', /^PT1H0M\dS$/);
    const places = () => page.locator(BAND).evaluate((band) => [band, band.querySelector('[role="status"]')!, band.querySelector('.ds-cd-label')!, band.querySelector('time')!]
      .map((element) => { const { x, y } = element.getBoundingClientRect(); return [x, y, element.tagName === 'TIME' ? 0 : element.getBoundingClientRect().width].map(Math.round); }));
    const before = await places();
    await pass(page, 5);
    await expect(timer).toHaveAttribute('datetime', /^PT59M5\dS$/);
    expect(await places()).toEqual(before);
    if (width === 1440) expect(await page.locator(BAND).evaluate((band) => band.getBoundingClientRect().height), 'one line').toBeLessThan(50);
  });
}

test('the planned time runs out: no countdown and no number below zero, and one check soon after the end', async ({ page }) => {
  const state = await setUp(page, { down: true, now: '2031-01-02T13:29:50Z' });
  await page.goto('/alice/app');
  await untilDown(page, PAGE);
  const asked = state.health;
  state.now = '2031-01-02T13:30:31Z';
  await pass(page, 32);
  await expect(page.locator(PAGE)).toContainText('taking a little longer than planned');
  await expect(page.getByRole('timer')).toHaveCount(0);
  expect(state.health).toBeGreaterThan(asked);
  expect(await page.locator(PAGE).textContent()).not.toMatch(/-\d/);
});

test('not planned: it says so, without a time', async ({ page }) => {
  await setUp(page, { down: true, now: '2031-03-01T00:00:00Z' });
  await page.goto('/alice');
  await untilDown(page, PAGE);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('CXTHub cannot be reached right now');
  await expect(page.getByRole('timer')).toHaveCount(0);
});

test('a planned window alone brings up neither the page nor the band while the server answers, and its file is not even read', async ({ page }) => {
  const state = await setUp(page);
  await page.goto('/alice/app?tab=members');
  await expect(page.getByRole('heading', { name: 'Members' }).first()).toBeVisible();
  await pass(page, 20);
  await expect(page.locator(`${PAGE}, ${BAND}`)).toHaveCount(0);
  expect([state.files, state.health]).toEqual([0, 0]);
});

const NOTICE = '.maintenance-notice';

/**
 * Opens an address and lets time pass until the page reads the planned times again. A build begins with those of its own
 * file, which name another site.
 */
async function openLater(page: Page, address: string) {
  await page.goto(address);
  await expect(page.locator('main, .app-shell').first()).toBeVisible();
  const read = page.waitForResponse('**/maintenance.json');
  await page.clock.fastForward('01:20:00');
  await read;
  await pass(page, 1);
}

for (const width of [1440, 375]) {
  test(`at ${width} px every page tells of a planned maintenance beforehand, until the reader closes it`, async ({ page }) => {
    const errors = capturePageErrors(page);
    await page.setViewportSize({ width, height: 800 });
    const state = await setUp(page, { now: '2030-12-28T09:00:00Z', fail: signedOut });
    const notice = page.locator(NOTICE);
    for (const address of ['/', '/pricing', '/alice']) {
      await openLater(page, address);
      await expect(notice).toHaveText(/^Planned maintenance: Thu, Jan 2, .+ CXTHub cannot be reached meanwhile\.Close$/);
      expect((await notice.boundingBox())!.y, address).toBe(0);
    }
    // Who is signed in reads what only helps beforehand, and the page fits the window below the notice.
    state.fail = undefined;
    await openLater(page, '/alice/app');
    await expect(notice).toHaveText(/ CXTHub cannot be reached meanwhile\. A cloud session that ends meanwhile may not be sent\.Close$/);
    if (width === 1440) expect((await notice.locator('p').boundingBox())!.height, 'one line').toBeLessThan(30);
    await expect(page.locator('.app-shell')).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
    if (width > 960) expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBe(800);
    await expectAccessible(page, NOTICE);

    await notice.getByRole('button', { name: 'Close' }).click();
    await expect(notice).toHaveCount(0);
    await openLater(page, '/alice/app?tab=members');
    await expect(notice).toHaveCount(0);
    // It was put off: that is another notice.
    state.planned = { windows: [{ start: '2031-01-03T13:00:00Z', end: '2031-01-03T13:30:00Z' }] };
    await openLater(page, '/alice/app?tab=members');
    await expect(notice).toContainText('Fri, Jan 3');
    expect(errors).toEqual([]);
  });
}

test('nothing is told more than a week before, after the end, or of another site\'s maintenance', async ({ page }) => {
  const state = await setUp(page, { fail: signedOut });
  const shown = async (now: string) => {
    state.now = now;
    await openLater(page, '/pricing');
    return page.locator(NOTICE).count();
  };
  expect(await shown('2031-01-02T12:00:00Z')).toBe(1);
  expect(await shown('2030-12-26T12:59:00Z')).toBe(0);
  expect(await shown('2031-01-02T13:31:00Z')).toBe(0);
  state.planned = { origin: 'https://other.example.test', ...WINDOW };
  expect(await shown('2031-01-02T12:00:00Z')).toBe(0);
});

test('an open page learns of a maintenance that is planned meanwhile, and once back does not tell of the one that was', async ({ page }) => {
  const state = await setUp(page, { now: '2031-01-02T09:00:00Z', planned: { windows: [] } });
  await page.goto('/alice/app?tab=members');
  await expect(page.getByRole('heading', { name: 'Members' }).first()).toBeVisible();
  await expect(page.locator(NOTICE)).toHaveCount(0);
  state.planned = WINDOW;
  state.now = '2031-01-02T10:20:00Z';
  await page.clock.fastForward('01:20:00');
  await expect(page.locator(NOTICE)).toBeVisible();
  expect(state.files).toBe(1);
  // It goes down, and is back before the planned end.
  state.down = true;
  state.now = '2031-01-02T13:01:00Z';
  await page.getByRole('link', { name: 'Settings', exact: true }).first().click();
  await untilDown(page, PAGE);
  await expect(page.locator(NOTICE)).toHaveCount(0);
  state.down = false;
  state.now = '2031-01-02T13:12:00Z';
  await nextAsk(page);
  await expect(page.locator(PAGE)).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'Settings' }).first()).toBeVisible();
  await expect(page.locator(NOTICE)).toHaveCount(0);
});

test('one failed request, an error of the server\'s own and the reader\'s own network are no outage', async ({ page }) => {
  const state = await setUp(page);
  // A proxy's page for one read, while the health endpoint answers.
  state.fail = ({ pathname }) => (pathname === '/api/v1/repositories/repository/invites' ? { status: 502, contentType: 'text/html', body: 'Bad Gateway' } : undefined);
  await page.goto('/alice/app?tab=members');
  await expect.poll(() => state.health).toBeGreaterThan(0);
  await pass(page, 15);
  await expect(page.locator(`${PAGE}, ${BAND}`)).toHaveCount(0);
  // Errors in our own form, a 503 too, do not even raise the question.
  state.fail = ({ pathname }) => (pathname === '/api/v1/repos' ? { status: 503, body: { error: { code: 'unavailable', message: 'try again' } } } : undefined);
  const asked = state.health;
  await page.goto('/pricing');
  await page.goto('/alice/app?tab=members');
  await pass(page, 15);
  expect(state.health).toBe(asked);
  await expect(page.locator(`${PAGE}, ${BAND}`)).toHaveCount(0);
  // The reader is offline: the web host does not answer either.
  state.fail = undefined;
  await page.goto('/alice/app?tab=members');
  await expect(page.getByRole('heading', { name: 'Members' }).first()).toBeVisible();
  await pass(page, 6);
  state.network = false;
  await page.getByRole('link', { name: 'Settings', exact: true }).first().click();
  await expect(async () => { await page.clock.runFor(1000); expect(state.files).toBeGreaterThan(0); }).toPass({ timeout: 15_000 });
  await pass(page, 3);
  await expect(page.locator(`${PAGE}, ${BAND}`)).toHaveCount(0);
});

test('a browser that wrongly says it is offline still shows that the server is down', async ({ page }) => {
  await page.addInitScript(() => { Object.defineProperty(navigator, 'onLine', { get: () => false }); });
  await setUp(page, { down: true, now: '2031-03-01T00:00:00Z' });
  await page.goto('/alice/app?tab=members');
  await untilDown(page, PAGE);
});

test('in a planned window the page comes after the first failed try, and the next tries follow soon', async ({ page }) => {
  const state = await setUp(page, { down: true });
  await page.goto('/alice/app?tab=members');
  // No time passes on the page's clock.
  await expect(page.locator(PAGE)).toBeVisible();
  expect(state.health).toBe(1);
  // It was only a restart: the page goes within seconds, not at the slower pace of a window.
  state.down = false;
  await pass(page, 4);
  await expect(page.getByRole('heading', { name: 'Members' }).first()).toBeVisible();
  await expect(page.locator(`${PAGE}, ${BAND}`)).toHaveCount(0);
});

test('without a window the page says that it tries again until that is settled', async ({ page }) => {
  await setUp(page, { down: true, now: '2031-03-01T00:00:00Z' });
  await page.goto('/alice/app?tab=members');
  await expect(page.locator('.app-checking[role="status"]')).toHaveText('CXTHub is not answering. Trying again\u2026');
  await expect(page.locator(PAGE)).toHaveCount(0);
  await untilDown(page, PAGE);
});

test('nobody is asked about analytics while the server is down, and the footer link still opens the choice', { tag: '@source' }, async ({ page }) => {
  const state = await setUp(page, { down: true });
  // The test build has no analytics key: this one page gets one, and sends nothing.
  await page.route('https://ph.e2e.invalid/**', (route) => route.abort());
  await page.route('**/src/telemetry/analytics.ts*', async (route) => {
    const response = await route.fetch();
    const code = (await response.text()).replace('"VITE_POSTHOG_KEY": ""', '"VITE_POSTHOG_KEY": "phc_test"').replace('"VITE_POSTHOG_HOST": ""', '"VITE_POSTHOG_HOST": "https://ph.e2e.invalid"');
    await route.fulfill({ response, body: code });
  });
  const banner = page.locator('.consent-banner');
  await page.goto('/legal/terms');
  await untilDown(page, BAND);
  await expect(banner).toHaveCount(0);
  await page.getByRole('contentinfo').getByRole('button', { name: 'Analytics choice' }).click();
  await expect(banner).toBeVisible();
  await page.goto('/alice/app?tab=members');
  await expect(page.locator(PAGE)).toBeVisible();
  await expect(banner).toHaveCount(0);
  // Back again, the question that was never answered is asked.
  state.down = false;
  await pass(page, 4);
  await expect(banner).toBeVisible();
  await expect(page.locator(PAGE)).toHaveCount(0);
});

test('a restart that answers with errors for a few seconds is no outage', async ({ page }) => {
  const state = await setUp(page, { down: true, now: '2031-03-01T00:00:00Z' });
  await page.goto('/alice/app?tab=members');
  await expect.poll(() => state.health).toBe(1);
  state.down = false;
  await pass(page, 8);
  expect(state.health).toBe(2);
  await expect(page.locator(`${PAGE}, ${BAND}`)).toHaveCount(0);
});

test('signing out while it is down is refused, and says why', async ({ page }) => {
  const state = await setUp(page);
  await page.goto('/alice/app?tab=members');
  await expect(page.getByRole('heading', { name: 'Members' }).first()).toBeVisible();
  await pass(page, 6);
  state.stopsAtWrite = true;
  await page.getByRole('button', { name: 'Profile menu' }).click();
  await page.getByRole('button', { name: 'Sign out' }).click();
  await untilDown(page, BAND);
  await page.getByRole('button', { name: 'Sign out' }).click();
  await expect(page.locator('.app-menu-panel [role="alert"]')).toHaveText('CXTHub is down for maintenance. Nothing was sent.');
  expect(state.writes).toHaveLength(1);
});

for (const width of [1440, 375]) {
  test(`at ${width} px the pages the web holds itself open without the server, and say that it is down`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await setUp(page, { down: true });
    for (const address of ['/', '/pricing', '/guide', '/guide/setup', '/legal/terms']) {
      await page.goto(address);
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
      await untilDown(page, BAND);
      await expect(page.locator(BAND)).toContainText('You can read this page meanwhile.');
      await expect(page.locator(BAND).getByRole('timer')).toBeVisible();
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
      await expect(page.locator(PAGE)).toHaveCount(0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      // The band stays in sight.
      await page.mouse.wheel(0, 500);
      await expect.poll(() => page.locator(BAND).evaluate((band) => band.getBoundingClientRect().top)).toBe(0);
    }
    await expectAccessible(page, 'the band above a legal page');
  });
}

test('the front page of somebody signed in says that the server is down, and knows them again when it is back', async ({ page }) => {
  const errors = capturePageErrors(page);
  const state = await setUp(page, { down: true });
  await page.goto('/');
  await untilDown(page, BAND);
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  // To sign in needs the server.
  await page.getByRole('button', { name: 'Sign in', exact: true }).first().click();
  await expect(page.locator(PAGE)).toBeVisible();
  await page.goto('/');
  await untilDown(page, BAND);
  state.down = false;
  await nextAsk(page);
  // The front page is the same for everybody; signed in, it has the reader's menu.
  await expect(page.getByRole('button', { name: 'Profile menu' })).toBeVisible();
  await expect(page.locator(`${PAGE}, ${BAND}`)).toHaveCount(0);
  expect(errors).toEqual([]);
});

for (const shown of [true, false]) {
  test(`the server goes down while a repository still reads its sessions: ${shown ? 'the commits that show stay under the band' : 'with nothing to show yet it is the page'}`, async ({ page }) => {
    const commits = [{ sha: 'a'.repeat(40), parents: [], author_name: 'Dev', authored_at: '2031-01-01T00:00:00Z', committed_at: '2031-01-01T00:00:00Z', subject: 'Add the parser' }];
    const state = await setUp(page, { fail: ({ pathname }) => (pathname.endsWith('/remote-git') ? { body: { default_branch: 'main', synced_at: '2031-01-02T00:00:00Z', commits } } : undefined) });
    // The sessions never answer before the server stops; the commits do, or do not either.
    const held = new Set(['anchored-sessions', ...(shown ? [] : ['remote-git'])]);
    let answering = false;
    await page.route((url) => held.has(url.pathname.split('/').pop()!), (route) => (answering ? route.fallback() : new Promise((stop) => {
      const timer = setInterval(() => { if (state.down) { clearInterval(timer); stop(route.fallback()); } }, 20);
    })));
    await page.goto('/alice/app');
    await expect(page.locator(shown ? '.anchor-commit' : '.app-stage .ds-sk').first()).toBeVisible();
    await page.clock.runFor(1000);
    answering = true;
    state.down = true;
    await untilDown(page, shown ? BAND : PAGE);
    await expect(page.locator(shown ? PAGE : BAND)).toHaveCount(0);
    await expect(page.locator('.anchor-commit')).toHaveCount(shown ? 1 : 0);
    if (shown) await expect(page.locator('.app-stage')).not.toContainText('No session');
    state.down = false;
    await nextAsk(page);
    await expect(page.locator(`${PAGE}, ${BAND}`)).toHaveCount(0);
    await expect(page.locator('.anchor-commit')).toHaveCount(1);
    await expect(page.locator('#reading')).toHaveText('');
  });
}

test('an open page stays under a band: what is typed stays, nothing is sent, another screen is the page, and back shows what was open', async ({ page }) => {
  const errors = capturePageErrors(page);
  const state = await setUp(page);
  await page.goto('/alice/app');
  await openDetails(page);
  await page.getByRole('button', { name: 'Edit repository details' }).click();
  const dialog = page.getByRole('dialog', { name: 'Edit repository details' });
  const text = dialog.getByLabel('Description');
  await text.fill('A sentence I do not want to type twice');
  await pass(page, 6);
  state.stopsAtWrite = true;
  await dialog.getByRole('button', { name: 'Save changes' }).click();
  // The first request that is cut off: nobody can say whether it arrived.
  await untilDown(page, BAND);
  await expect(dialog.getByRole('alert')).toContainText('CXTHub stopped answering while this was sent.');
  await expect(text).toHaveValue('A sentence I do not want to type twice');
  expect(state.writes).toHaveLength(1);
  // From here on nothing leaves the page.
  await dialog.getByRole('button', { name: 'Save changes' }).click();
  await expect(dialog.getByRole('alert')).toContainText('CXTHub is down for maintenance. Nothing was sent.');
  await pass(page, 5);
  expect(state.writes).toHaveLength(1);
  // The server comes back while the dialog is open.
  state.stopsAtWrite = false;
  state.down = false;
  await nextAsk(page);
  await expect(page.locator(BAND)).toHaveCount(0);
  await expect(dialog).toBeVisible();
  await expect(text).toHaveValue('A sentence I do not want to type twice');
  expect(state.writes, 'nothing is sent again by itself').toHaveLength(1);
  await page.keyboard.press('Escape');
  await page.getByRole('link', { name: /^Members/ }).click();
  await expect(page.getByRole('heading', { name: 'Members' }).first()).toBeVisible();

  // Down again, noticed on the way to another screen, for longer than what was read is usually kept.
  await pass(page, 6);
  state.down = true;
  state.now = '2031-01-02T13:12:00Z';
  await page.locator('.app-bar-logo').click();
  await untilDown(page, PAGE);
  await pass(page, 3);
  await page.clock.fastForward('08:00');
  await page.goBack();
  await expect(page.locator(BAND)).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Members' }).first()).toBeVisible();
  await expect(page.getByRole('main')).toContainText('Members 1');
  await expect(page.locator('[role="alert"]')).toHaveCount(0);
  await expectAccessible(page, 'the band');
  expect(errors).toEqual([]);
});
