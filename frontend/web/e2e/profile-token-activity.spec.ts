import { devices, expect, test, type Locator, type Page, type TestInfo } from '@playwright/test';
import path from 'node:path';
import { capturePageErrors, daysBefore, installApiFixture, renderedAnswer, tokenActivityAnswer } from './api-fixture';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';

type Locale = 'en' | 'ko';
type Day = { date: string; tokens: number };

// The viewer's day decides where a token lands: the page asks in its own zone.
const TZ = 'Asia/Seoul';
test.use({ timezoneId: TZ });

// The year of activity ends on this day, whatever day the tests run. Counted from the real day, its first
// month held only a few active days in the last week of a month, and the keyboard test ran out of squares.
const TODAY = '2026-12-10';

const bob = { id: 'bob-id', username: 'bob', name: 'Bob', email: 'bob@example.test', locale: 'en', show_token_activity: true as boolean | undefined };
const carol = { id: 'carol-id', username: 'carol', name: 'Carol', email: 'carol@example.test', locale: 'en', show_token_activity: true };

/** A year of output tokens ending today: weekday work, quiet Sundays, some heavy days, and the last four days in a row. */
function sampleDays(to: string): Day[] {
  const days: Day[] = [];
  for (let i = 364; i >= 0; i--) {
    const date = daysBefore(to, i);
    const sunday = new Date(`${date}T00:00:00Z`).getUTCDay() === 0;
    const active = i < 4 || (!sunday && i % 9 !== 5 && (i * 7) % 13 < 9);
    if (active) days.push({ date, tokens: (i % 23 === 7 ? 30 : 1) * 1_000 * (((i * 37) % 97) + 3) });
  }
  return days;
}

function expectedStats(days: Day[], to: string) {
  const active = new Set(days.map((day) => day.date));
  let longest = 0;
  let run = 0;
  for (let i = 364; i >= 0; i--) {
    run = active.has(daysBefore(to, i)) ? run + 1 : 0;
    longest = Math.max(longest, run);
  }
  let current = 0;
  for (let i = active.has(to) ? 0 : 1; active.has(daysBefore(to, i)); i++) current++;
  return { total: days.reduce((sum, day) => sum + day.tokens, 0), active: days.length, longest, current };
}

const longDate = (locale: Locale, date: string) => new Intl.DateTimeFormat(locale, { dateStyle: 'full', timeZone: 'UTC' }).format(new Date(`${date}T00:00:00Z`));
const compact = (locale: Locale, value: number) => new Intl.NumberFormat(locale, { notation: 'compact', maximumFractionDigits: 1 }).format(value);
const messages = { en, ko };
/** A "{count} day|{count} days" message for a count, as the app's i18n picks it. */
const plural = (message: string, count: number) => {
  const [one, other] = message.split('|');
  return (count === 1 ? one : other ?? one).replace(/\{count\}/g, String(count));
};

/** A picture of the page (full length), of the viewport, or of one element. */
async function shot(page: Page, testInfo: TestInfo, name: string, target: Locator | 'page' | 'viewport' = 'page') {
  // CXT_E2E_SHOTS_DIR keeps the pictures for a person to look at; otherwise they go with the test's output.
  const dir = process.env.CXT_E2E_SHOTS_DIR;
  const file = dir ? path.join(dir, name) : testInfo.outputPath(name);
  // Transitions are run to their end, so a picture never catches a fade halfway.
  if (typeof target === 'string') await page.screenshot({ path: file, fullPage: target === 'page', animations: 'disabled' });
  else await target.screenshot({ path: file, animations: 'disabled' });
}

interface FixtureOptions {
  viewer?: 'self' | 'other' | 'anonymous';
  days?: Day[];
  hidden?: boolean;
  status?: number;
  me?: Partial<typeof bob>;
  /** Milliseconds GET /me waits before it is answered. */
  meDelay?: number;
}

const isActivity = (url: string | URL) => new URL(url).pathname === '/api/v1/public/users/bob/token-activity';

async function tokenFixture(page: Page, options: FixtureOptions = {}) {
  const viewer = options.viewer ?? 'self';
  const state = {
    status: options.status ?? 200,
    hidden: options.hidden ?? false,
    days: options.days ?? sampleDays(TODAY),
    me: { ...bob, ...options.me },
    failPatch: false,
    patches: [] as unknown[],
    /** What happened, in order: 'me answered', and 'activity asked' for each token activity request the page sent. */
    order: [] as string[],
    /** The query of each token activity request that was answered and read to its end (an aborted one is not). */
    finished: [] as string[],
  };
  page.on('request', (request) => {
    if (isActivity(request.url())) state.order.push('activity asked');
  });
  page.on('requestfinished', (request) => {
    if (isActivity(request.url())) state.finished.push(new URL(request.url()).searchParams.toString());
  });
  const unexpected = await installApiFixture(page, (request) => {
    const { method, pathname } = request;
    if (pathname === '/api/v1/me' && method === 'PATCH') {
      state.patches.push(request.body);
      if (state.failPatch) return { status: 500, body: { error: { message: 'internal server error' } } };
      state.me = { ...state.me, ...(request.body as object) };
      return { body: state.me };
    }
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') {
      if (viewer === 'anonymous') return { status: 401, body: { error: { message: 'anonymous fixture' } } };
      return { body: viewer === 'other' ? carol : state.me };
    }
    if (pathname === '/api/v1/public/namespaces/bob') return { body: { kind: 'user', user: { name: 'Bob', username: 'bob', created_at: '2026-01-01T00:00:00Z' }, repositories: [] } };
    if (pathname === '/api/v1/public/users/bob/token-activity') {
      if (state.status !== 200) return { status: state.status, body: { error: { message: state.status === 404 ? 'not found' : 'unavailable' } } };
      return tokenActivityAnswer(request, { view: viewer === 'self' ? 'uploader' : 'open', days: state.days, hidden: state.hidden, today: TODAY });
    }
    if (pathname === '/api/v1/github/connections') return { body: { enabled: false, identity: null, owners: [] } };
    if (['/api/v1/repositories', '/api/v1/me/cli-tokens', '/api/v1/me/sessions', '/api/v1/me/mcp-applications', '/api/v1/me/audit', '/api/v1/me/upload-tokens'].includes(pathname)) return { body: [] };
    return undefined;
  });
  // Registered last, so it sees GET /me first; it holds the answer, then lets the fixture give it.
  await page.route('**/api/v1/me', async (route) => {
    if (route.request().method() === 'GET') {
      if (options.meDelay) await new Promise((resolve) => setTimeout(resolve, options.meDelay));
      state.order.push('me answered');
    }
    await route.fallback();
  });
  return { state, unexpected };
}

const section = (page: Page) => page.locator('section.heatmap-section');
const grid = (page: Page) => page.getByRole('grid');
const focusedCell = (page: Page) => page.locator('.heatmap-cell:focus');
const tooltip = (page: Page) => page.locator('.heatmap-tip');

async function expectNoOverflow(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
}

type Rgb = [number, number, number];
type Box = { x: number; y: number; width: number; height: number };

/**
 * The average color drawn in a box of the viewport, as it appears on the screen:
 * masks, opacity and whatever covers it included. Reading attributes or styles says
 * what should happen; this says what did.
 */
async function drawnColorIn(page: Page, clip: Box): Promise<Rgb> {
  const png = await page.screenshot({ clip, animations: 'disabled' });
  return page.evaluate(async (base64) => {
    const bytes = Uint8Array.from(atob(base64), (char) => char.charCodeAt(0));
    const image = await createImageBitmap(new Blob([bytes], { type: 'image/png' }), { colorSpaceConversion: 'none', premultiplyAlpha: 'none' });
    const context = new OffscreenCanvas(image.width, image.height).getContext('2d')!;
    context.drawImage(image, 0, 0);
    const { data } = context.getImageData(0, 0, image.width, image.height);
    const sum = [0, 0, 0];
    for (let i = 0; i < data.length; i += 4) for (let c = 0; c < 3; c++) sum[c] += data[i + c];
    return sum.map((value) => Math.round(value / (data.length / 4))) as Rgb;
  }, png.toString('base64'));
}

/** The average color drawn in the middle of an element, away from its edge. */
async function drawnColor(page: Page, target: Locator, inset = 3): Promise<Rgb> {
  const box = (await target.boundingBox())!;
  return drawnColorIn(page, { x: box.x + inset, y: box.y + inset, width: box.width - 2 * inset, height: box.height - 2 * inset });
}

/** Two drawn colors that a person could not tell apart. */
function expectSameColor(actual: Rgb, expected: Rgb, what: string) {
  expect(Math.max(...actual.map((value, i) => Math.abs(value - expected[i]))), `${what}: drawn ${actual}, expected ${expected}`).toBeLessThanOrEqual(6);
}

/** The color a computed `rgb(...)` value names. */
const rgbOf = (value: string): Rgb => value.match(/\d+/g)!.slice(0, 3).map(Number) as Rgb;

for (const locale of ['en', 'ko'] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    test(`the owner reads a year of tokens with the keyboard and the tooltip (1280px, ${locale})`, async ({ page }, testInfo) => {
      const errors = capturePageErrors(page);
      // The account answers late, as over a slow network: the page asks without waiting for it, and keeps
      // the answer under the account /me then names.
      const fixture = await tokenFixture(page, { meDelay: 400 });
      const t = messages[locale];
      await page.setViewportSize({ width: 1280, height: 900 });
      await page.goto('/bob');
      await expect(grid(page)).toBeVisible();
      const to = TODAY;
      const from = daysBefore(to, 364);
      // The page asks in its own zone for a year, once, before it knows who is asking: a second request
      // after /me answered, or an answer kept under the wrong viewer (the owner's copy below would be the
      // visitor's), would show here. (Development's StrictMode may abort the first request and send it
      // again; an aborted request is never read.)
      expect(fixture.state.order[0]).toBe('activity asked');
      expect(fixture.state.order.slice(fixture.state.order.indexOf('me answered'))).not.toContain('activity asked');
      expect(fixture.state.finished).toEqual([new URLSearchParams({ tz: TZ, days: '365' }).toString()]);
      await expect(section(page).locator('.heatmap-note')).toContainText(t.profile.tokens.scopeSelf);

      await expect(section(page).getByRole('heading', { level: 2 })).toHaveText(t.profile.tokens.heading);
      const expected = expectedStats(fixture.state.days, to);
      const stats = section(page).locator('.heatmap-stats dd');
      await expect(stats).toHaveCount(4);
      await expect(stats.nth(0).locator('[aria-hidden="true"]')).toHaveText(compact(locale, expected.total));
      await expect(stats.nth(0)).toHaveAttribute('title', new Intl.NumberFormat(locale).format(expected.total));
      await expect(stats.nth(1)).toHaveText(String(expected.active));
      await expect(stats.nth(2)).toHaveText(plural(t.heatmap.days, expected.longest));
      await expect(stats.nth(3)).toHaveText(plural(t.heatmap.days, expected.current));
      await expect(grid(page).getByRole('gridcell')).toHaveCount(371);
      await expect(grid(page).locator('[tabindex="0"]')).toHaveCount(1);
      await expect(grid(page).locator('[tabindex="0"]')).toHaveAttribute('data-date', to);
      // The profile specs find these strictly; the section adds none of them.
      await expect(section(page).locator('[role="status"], [role="alert"], .count-badge')).toHaveCount(0);

      // Tab from the view switch into the grid: the stop is today.
      await page.locator('.heatmap-views input[value="calendar"]').focus();
      await page.keyboard.press('Tab');
      await expect(focusedCell(page)).toHaveAttribute('data-date', to);
      await expect(tooltip(page)).toHaveAttribute('data-open', 'true');
      await expect(tooltip(page)).toContainText(longDate(locale, to));
      await page.keyboard.press('ArrowLeft');
      await expect(focusedCell(page)).toHaveAttribute('data-date', daysBefore(to, 7));
      await expect(tooltip(page)).toContainText(longDate(locale, daysBefore(to, 7)));
      await page.keyboard.press('ArrowUp');
      await expect(focusedCell(page)).toHaveAttribute('data-date', daysBefore(to, 8));
      await page.keyboard.press('Home');
      const firstSameWeekday = [...Array(7).keys()].map((i) => daysBefore(from, -i)).find((date) => new Date(`${date}T00:00:00Z`).getUTCDay() === new Date(`${daysBefore(to, 8)}T00:00:00Z`).getUTCDay());
      await expect(focusedCell(page)).toHaveAttribute('data-date', firstSameWeekday!);
      await page.keyboard.press('End');
      await expect(focusedCell(page)).toHaveAttribute('data-date', daysBefore(to, 1));
      await page.keyboard.press('Control+Home');
      await expect(focusedCell(page)).toHaveAttribute('data-date', from);
      await page.keyboard.press('Control+End');
      await expect(focusedCell(page)).toHaveAttribute('data-date', to);
      await expect(grid(page).locator('[tabindex="0"]')).toHaveAttribute('data-date', to);
      const tip = await tooltip(page).boundingBox();
      expect(tip!.x).toBeGreaterThanOrEqual(8);
      expect(tip!.x + tip!.width).toBeLessThanOrEqual(1280 - 8);
      await shot(page, testInfo, `token-activity-1280-${locale}-tooltip.png`, page.locator('.acct-cols > main'));

      // Escape hides the tooltip until the next move; the pointer shows another day without taking focus.
      await page.keyboard.press('Escape');
      await expect(tooltip(page)).toHaveAttribute('data-open', 'false');
      const hovered = grid(page).locator(`[data-date="${daysBefore(to, 30)}"]`);
      await hovered.hover();
      await expect(tooltip(page)).toHaveAttribute('data-open', 'true');
      await expect(tooltip(page)).toContainText(longDate(locale, daysBefore(to, 30)));
      await expect(focusedCell(page)).toHaveAttribute('data-date', to);
      await page.mouse.move(5, 5);
      await expect(tooltip(page)).toContainText(longDate(locale, to), { timeout: 2_000 });

      // The legend stays inside the section, under the grid, at the right.
      const bounds = await section(page).evaluate((element) => {
        const legend = element.querySelector('.heatmap-legend')!.getBoundingClientRect();
        const box = element.getBoundingClientRect();
        const scroll = element.querySelector<HTMLElement>('.heatmap-scroll')!;
        return { legendRight: legend.right, sectionRight: box.right, overflow: scroll.scrollWidth - scroll.clientWidth, fade: scroll.dataset.fade };
      });
      expect(bounds.legendRight).toBeLessThanOrEqual(bounds.sectionRight + 0.5);
      expect(bounds.overflow).toBeLessThanOrEqual(0);
      expect(bounds.fade).toBe('none');
      await expectNoOverflow(page);
      await page.locator('body').click({ position: { x: 5, y: 300 } });
      await page.mouse.move(5, 5);
      await page.evaluate(() => window.scrollTo(0, 0));
      await shot(page, testInfo, `token-activity-1280-${locale}.png`);
      await shot(page, testInfo, `token-activity-1280-${locale}-section.png`, section(page));
      // Nothing asked again while the person read and moved about.
      expect(fixture.state.finished).toHaveLength(1);
      expect(errors).toEqual([]);
      expect(fixture.unexpected).toEqual([]);
    });
  });
}

test('the views switch with the radios and arrow keys, keep their own keys, and are remembered', async ({ page }, testInfo) => {
  const errors = capturePageErrors(page);
  const fixture = await tokenFixture(page);
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto('/bob');
  await expect(grid(page)).toBeVisible();
  await section(page).getByText(en.heatmap.viewWeekdays, { exact: true }).click();
  await expect(page.locator('.heatmap-views input[value="weekdays"]')).toBeChecked();
  await expect(grid(page).getByRole('rowheader')).toHaveCount(7);
  await expect(grid(page).getByRole('row')).toHaveCount(7);
  await expect(grid(page).getByRole('gridcell')).toHaveCount(365);
  await shot(page, testInfo, 'token-activity-1280-en-weekdays.png', section(page));

  // Native radios: the arrow keys move the choice.
  await page.locator('.heatmap-views input[value="weekdays"]').focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.locator('.heatmap-views input[value="months"]')).toBeChecked();
  const months = grid(page).getByRole('row');
  expect(await months.count()).toBeGreaterThanOrEqual(12);
  expect(await months.count()).toBeLessThanOrEqual(13);
  await expect(grid(page).getByRole('gridcell')).toHaveCount(fixture.state.days.length);
  await shot(page, testInfo, 'token-activity-1280-en-months.png', section(page));

  await page.keyboard.press('Tab');
  const first = await focusedCell(page).getAttribute('data-pos');
  expect(first).toBe('0:0');
  await page.keyboard.press('ArrowUp');
  await expect(focusedCell(page)).toHaveAttribute('data-pos', '0:2');
  await page.keyboard.press('ArrowRight');
  await expect(focusedCell(page)).toHaveAttribute('data-pos', '0:3');
  await page.keyboard.press('ArrowRight');
  await expect(focusedCell(page)).toHaveAttribute('data-pos', /^1:/);
  await page.keyboard.press('End');
  await expect(focusedCell(page)).toHaveAttribute('data-pos', new RegExp(`^${(await months.count()) - 1}:`));

  await page.reload();
  await expect(page.locator('.heatmap-views input[value="months"]')).toBeChecked();
  await section(page).getByText(en.heatmap.viewCalendar, { exact: true }).click();
  await expect(grid(page).getByRole('gridcell')).toHaveCount(371);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('reduced motion turns the tooltip fade off', async ({ page }) => {
  const fixture = await tokenFixture(page);
  await page.goto('/bob');
  await expect(grid(page)).toBeVisible();
  const duration = () => tooltip(page).evaluate((element) => getComputedStyle(element).transitionDuration);
  expect(await duration()).toContain('0.1s');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  expect((await duration()).split(', ').every((value) => value === '0s')).toBe(true);
  expect(await grid(page).evaluate((element) => getComputedStyle(element).animationName)).toBe('none');
  expect(fixture.unexpected).toEqual([]);
});

const { defaultBrowserType: _browser, ...iPhone13 } = devices['iPhone 13'];

test.describe('on an iPhone 13', () => {
  test.use({ ...iPhone13 });

  for (const locale of ['en', 'ko'] as const) {
    test.describe(`the browser is in ${locale}`, () => {
      test.use({ locale });
      test(`the newest weeks show first, only the hidden side fades, and a tap shows a day (${locale})`, async ({ page }, testInfo) => {
        const errors = capturePageErrors(page);
        const to = TODAY;
        const from = daysBefore(to, 364);
        // The first and the last day are the heaviest, so either edge would show a fade over it.
        const days = sampleDays(to).map((day) => (day.date === from || day.date === to ? { ...day, tokens: 9_000_000 } : day));
        if (!days.some((day) => day.date === from)) days.unshift({ date: from, tokens: 9_000_000 });
        const fixture = await tokenFixture(page, { days });
        const t = messages[locale];
        await page.goto('/bob');
        await expect(grid(page)).toBeVisible();
        await expectNoOverflow(page);
        const scrollBox = page.locator('.heatmap-scroll');
        const scroll = await scrollBox.evaluate((box) => ({ left: box.scrollLeft, width: box.clientWidth, content: box.scrollWidth, fade: (box as HTMLElement).dataset.fade }));
        expect(scroll.content).toBeGreaterThan(scroll.width);
        expect(scroll.left + scroll.width).toBeGreaterThanOrEqual(scroll.content - 1);
        expect(scroll.fade).toBe('left');
        expect(await page.locator('.heatmap-stats').evaluate((element) => getComputedStyle(element).gridTemplateColumns.split(' ').length)).toBe(2);
        await expect(section(page).getByRole('heading', { level: 2 })).toHaveText(t.profile.tokens.heading);
        await shot(page, testInfo, `token-activity-iphone13-${locale}.png`);
        await shot(page, testInfo, `token-activity-iphone13-${locale}-section.png`, section(page));
        // Bring the grid on screen by scrolling the page only: the box keeps its own scroll.
        await scrollBox.evaluate((box) => box.scrollIntoView({ block: 'center', inline: 'nearest' }));
        expect(await scrollBox.evaluate((box) => box.scrollLeft)).toBe(scroll.left);

        // As drawn: the newest day, at the right edge, looks like its legend swatch, which no fade covers;
        // the left edge, which hides older weeks, is faded.
        const newest = grid(page).locator(`[data-date="${to}"]`);
        const oldest = grid(page).locator(`[data-date="${from}"]`);
        await expect(newest).toHaveAttribute('data-level', '4');
        await expect(oldest).toHaveAttribute('data-level', '4');
        const swatch = await drawnColor(page, section(page).locator('.heatmap-legend .heatmap-cell[data-level="4"]'));
        expectSameColor(await drawnColor(page, newest), swatch, 'the newest day at the right end');
        expect(await scrollBox.evaluate((box) => getComputedStyle(box).maskImage)).not.toBe('none');

        const day = grid(page).locator(`[data-date="${daysBefore(to, 2)}"]`);
        await day.tap();
        await expect(focusedCell(page)).toHaveAttribute('data-date', daysBefore(to, 2));
        await expect(tooltip(page)).toHaveAttribute('data-open', 'true');
        await expect(tooltip(page)).toContainText(longDate(locale, daysBefore(to, 2)));
        const tip = await tooltip(page).boundingBox();
        const viewport = page.viewportSize()!;
        expect(tip!.x).toBeGreaterThanOrEqual(0);
        expect(tip!.x + tip!.width).toBeLessThanOrEqual(viewport.width);
        // The tooltip lies outside the scroll box, and nothing around it masks, filters or moves it
        // (a fixed box inside any of those is clipped by it, or placed by it instead of the viewport).
        const around = await tooltip(page).evaluate((element) => {
          const effects: string[] = [];
          for (let node = element.parentElement; node; node = node.parentElement) {
            const style = getComputedStyle(node);
            for (const name of ['mask-image', '-webkit-mask-image', 'filter', 'backdrop-filter', 'transform', 'perspective', 'clip-path']) {
              const value = style.getPropertyValue(name);
              if (value && value !== 'none') effects.push(`${node.className || node.tagName} ${name}: ${value}`);
            }
            if (/paint|layout|strict|content/.test(style.contain)) effects.push(`${node.className || node.tagName} contain: ${style.contain}`);
            if (/transform|filter|perspective/.test(style.willChange)) effects.push(`${node.className || node.tagName} will-change: ${style.willChange}`);
          }
          return { inScrollBox: element.closest('.heatmap-scroll') !== null, effects };
        });
        expect(around).toEqual({ inScrollBox: false, effects: [] });
        // And as drawn: its own color shows, in the padding left of its text.
        const tipColor = rgbOf(await tooltip(page).evaluate((element) => getComputedStyle(element).backgroundColor));
        expectSameColor(await drawnColorIn(page, { x: tip!.x + 2, y: tip!.y + tip!.height / 2 - 2, width: 5, height: 4 }), tipColor, 'the tooltip');
        await shot(page, testInfo, `token-activity-iphone13-${locale}-tap.png`, 'viewport');

        // Scrolling back shows the fade at the other side only: the oldest day, now at the left edge, is not faded.
        await scrollBox.evaluate((box) => { box.scrollLeft = 0; });
        await expect(scrollBox).toHaveAttribute('data-fade', 'right');
        expectSameColor(await drawnColor(page, oldest), swatch, 'the oldest day at the left end');
        await scrollBox.evaluate((box) => { box.scrollLeft = box.scrollWidth / 3; });
        await expect(scrollBox).toHaveAttribute('data-fade', 'both');

        await section(page).getByRole('heading', { level: 2 }).tap();
        await expect(tooltip(page)).toHaveAttribute('data-open', 'false');
        await expectNoOverflow(page);
        expect(errors).toEqual([]);
        expect(fixture.unexpected).toEqual([]);
      });
    });
  }
});

test('an error is quiet and can be retried; a server without the endpoint shows nothing', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await tokenFixture(page, { status: 500 });
  await page.goto('/bob');
  await expect(section(page).locator('.heatmap-error')).toHaveText(en.profile.tokens.loadError);
  await expect(section(page).locator('[role="status"], [role="alert"]')).toHaveCount(0);
  fixture.state.status = 200;
  await page.getByRole('button', { name: en.profile.tokens.retry, exact: true }).click();
  await expect(grid(page)).toBeVisible();
  await expect(section(page).locator('.heatmap-error')).toHaveCount(0);

  fixture.state.status = 404;
  const answered = renderedAnswer(page, isActivity);
  await page.reload();
  expect((await answered).status()).toBe(404);
  await expect(page.locator('.ds-cards:not(.ds-sk *), [aria-labelledby="first-repository-title"]')).toHaveCount(1);
  await expect(section(page)).toHaveCount(0);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('the owner sees how to start when there is nothing yet', async ({ page }, testInfo) => {
  const fixture = await tokenFixture(page, { days: [] });
  await page.goto('/bob');
  await expect(grid(page)).toBeVisible();
  await expect(section(page).locator('.heatmap-hint code')).toHaveText('cxt segments push --usage');
  await expect(section(page).locator('.heatmap-stats dd').first().locator('[aria-hidden="true"]')).toHaveText('0');
  await expect(grid(page).locator('[data-level="0"]')).toHaveCount(365);
  await expect(section(page).locator('.heatmap-note')).toContainText(en.profile.tokens.scopeSelf);
  await shot(page, testInfo, 'token-activity-1280-en-empty.png', section(page));
  expect(fixture.unexpected).toEqual([]);
});

for (const viewer of ['anonymous', 'other'] as const) {
  test(`a visitor (${viewer}) sees the open part, and nothing when there is none or it is not shown`, async ({ page }) => {
    const errors = capturePageErrors(page);
    const fixture = await tokenFixture(page, { viewer });
    await page.goto('/bob');
    await expect(grid(page)).toBeVisible();
    await expect(section(page).locator('.heatmap-note')).toHaveText(en.profile.tokens.scopeOther);
    await expect(section(page).getByRole('link', { name: en.profile.tokens.settings })).toHaveCount(0);
    await expect(section(page).locator('.heatmap-hint')).toHaveCount(0);

    for (const change of [{ hidden: true }, { days: [] as Day[] }]) {
      Object.assign(fixture.state, { hidden: false, days: sampleDays(TODAY) }, change);
      const answered = renderedAnswer(page, isActivity);
      await page.reload();
      expect(await (await answered).json()).toMatchObject({ view: 'open', days: [], total: 0 });
      await expect(page.locator('.acct-cols h1')).toHaveText('Bob');
      await expect(section(page)).toHaveCount(0);
    }
    expect(errors).toEqual([]);
    expect(fixture.unexpected).toEqual([]);
  });
}

test('the account setting shows token activity to others or to nobody else, at once', async ({ page }, testInfo) => {
  const errors = capturePageErrors(page);
  const fixture = await tokenFixture(page);
  await page.goto('/settings/account');
  const toggle = page.getByRole('switch', { name: en.accountUI.tokenActivityLabel, exact: true });
  await expect(toggle).toBeChecked();
  await expect(toggle).toHaveAccessibleDescription(en.accountUI.tokenActivityHint);
  await shot(page, testInfo, 'token-activity-setting-1280-en.png', page.getByRole('region', { name: en.accountUI.preferencesTitle, exact: true }));
  await toggle.click();
  await expect(toggle).not.toBeChecked();
  expect(fixture.state.patches).toEqual([{ show_token_activity: false }]);
  // The profile form is not touched: its save stays idle.
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();

  await page.goto('/bob');
  await expect(section(page).locator('.heatmap-note')).toContainText(en.profile.tokens.scopeHidden);
  await section(page).getByRole('link', { name: en.profile.tokens.settings }).click();
  await expect(page).toHaveURL(/\/settings\/account$/);

  // A failed change says so and leaves the switch as it was.
  fixture.state.failPatch = true;
  await toggle.click();
  await expect(page.getByRole('alert')).toHaveText(en.accountUI.tokenActivityError);
  await expect(toggle).not.toBeChecked();
  fixture.state.failPatch = false;
  await toggle.click();
  await expect(toggle).toBeChecked();
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(fixture.state.patches).toEqual([{ show_token_activity: false }, { show_token_activity: true }, { show_token_activity: true }]);
  await page.setViewportSize({ width: 390, height: 844 });
  await expectNoOverflow(page);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('a server without the setting shows no switch', async ({ page }) => {
  const fixture = await tokenFixture(page, { me: { show_token_activity: undefined } });
  await page.goto('/settings/account');
  await expect(page.getByRole('region', { name: en.accountUI.preferencesTitle, exact: true })).toBeVisible();
  await expect(page.getByRole('switch')).toHaveCount(0);
  expect(fixture.unexpected).toEqual([]);
});

test.describe('the browser is in Korean', () => {
  test.use({ locale: 'ko-KR' });
  test('Korean settings name the switch in Korean', async ({ page }) => {
    const fixture = await tokenFixture(page);
    await page.goto('/settings/account');
    await expect(page.getByRole('switch', { name: ko.accountUI.tokenActivityLabel, exact: true })).toBeChecked();
    expect(fixture.unexpected).toEqual([]);
  });
});
