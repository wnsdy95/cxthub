// The pages that are read when they are opened: nothing moves while they are read, a link reads them early, and a page
// that began before a deployment, or in the middle of one, recovers by itself.
import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { NOW, spacePagesAnswer } from './space-pages-fixture';

const FILE = /\/assets\/EnterpriseProfile-[^/]+\.js$/;
const ENTERPRISE = '/enterprises/acme-group';

async function open(page: Page) {
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => spacePagesAnswer(request));
}

/** As open(), without its clock: that one keeps no record of what the page asked for. */
const openLive = (page: Page) => installApiFixture(page, (request) => spacePagesAnswer(request));

/** How often the browser loaded a page of the app. */
function loads(page: Page): () => number {
  let count = 0;
  page.on('request', (request) => { if (request.isNavigationRequest() && request.frame() === page.mainFrame()) count++; });
  return () => count;
}

for (const width of [375, 1440]) test(`at ${width} px a link reads the page it leads to when it is focused, and the bar stays while the page opens`, async ({ page }) => {
  const errors = capturePageErrors(page);
  await page.setViewportSize({ width, height: 900 });
  await open(page);
  let release = () => {};
  const held = new Promise<void>((resolve) => { release = resolve; });
  let asked = 0;
  await page.route(FILE, async (route) => { asked++; await held; await route.continue(); });
  await page.goto('/settings/enterprises');
  const link = page.locator(`main a[href="${ENTERPRISE}"]`);
  await expect(link).toBeVisible();
  expect(asked).toBe(0);
  await link.focus();
  await expect.poll(() => asked).toBe(1);

  await link.press('Enter');
  await expect(page.getByRole('status')).toHaveText('Loading');
  const bar = page.locator('.app-bar');
  await bar.evaluate((element) => { element.setAttribute('data-kept', ''); });
  const before = await bar.boundingBox();
  release();
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(bar).toHaveAttribute('data-kept', '');
  expect(await bar.boundingBox()).toEqual(before);
  expect(asked).toBe(1);
  expect(errors).toEqual([]);
});

for (const width of [375, 1440]) test(`at ${width} px nothing moves when the file of Billing is there and its data is not`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  await open(page);
  let file = () => {}, data = () => {};
  const fileHeld = new Promise<void>((resolve) => { file = resolve; });
  const dataHeld = new Promise<void>((resolve) => { data = resolve; });
  await page.route(/\/assets\/BillingSettings-[^/]+\.js$/, async (route) => { await fileHeld; await route.continue(); });
  await page.route((url) => url.pathname === '/api/v1/billing', async (route) => { await dataHeld; await route.fulfill({ status: 503, json: { error: { code: 'billing_unavailable', message: 'off' } } }); });
  await page.goto('/settings/billing');
  const places = () => page.locator('main, main h1, main .ds-sk, main .ds-sk .bill-space').evaluateAll((all) => all.map((each) => { const { x, y, width: w, height } = each.getBoundingClientRect(); return [x, y, w, height]; }));
  await expect(page.getByRole('status')).toHaveText('Loading');
  await expect(page.locator('main .ds-sk')).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  const before = await places();
  expect(before).toHaveLength(4);
  const asked = page.waitForRequest((request) => new URL(request.url()).pathname === '/api/v1/billing');
  file();
  await asked;
  expect(await places()).toEqual(before);
  data();
  await expect(page.locator('main .ds-empty')).toBeVisible();
});

// What the web host serves now names another build.
async function deployed(page: Page) {
  await page.route((url) => url.pathname === '/', (route) => route.fulfill({ contentType: 'text/html', body: '<div id="root"></div><script src="/assets/index-later.js"></script>' }));
}

test('a tab left open over a deployment loads the page again by itself and shows it', async ({ page }) => {
  await open(page);
  await deployed(page);
  await page.goto('/settings/enterprises');
  const count = loads(page);
  // Gone for the page that is open; the page loaded again has its file.
  await page.route(FILE, (route) => (count() ? route.continue() : route.fulfill({ status: 404, body: '' })));
  await page.locator(`main a[href="${ENTERPRISE}"]`).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Acme Group' })).toBeVisible();
  expect(new URL(page.url()).pathname).toBe(ENTERPRISE);
  expect(count()).toBe(1);
});

test('a file that stays gone after a deployment loads the page again twice, then leaves it to the reader', async ({ page }) => {
  await open(page);
  await page.route(FILE, (route) => route.fulfill({ status: 404, body: '' }));
  await deployed(page);
  const count = loads(page);
  await page.goto(ENTERPRISE);
  const reload = page.getByRole('alert').getByRole('button', { name: 'Reload the page' });
  await expect(reload).toBeVisible();
  await page.waitForLoadState('networkidle');
  expect(count()).toBe(3);
  await page.unroute(FILE);
  await reload.click();
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  expect(count()).toBe(4);
});

test('the file of a page comes some seconds after a deployment: the page waits, and opens by itself', async ({ page }) => {
  await openLive(page);
  let asked = 0;
  await page.route(FILE, (route) => (++asked > 3 ? route.continue() : route.fulfill({ status: 404, body: '' })));
  const count = loads(page);
  await page.goto(ENTERPRISE);
  await expect(page.getByRole('heading', { level: 1, name: 'Acme Group' })).toBeVisible();
  expect(count()).toBe(2);
});

test('a file that the network lost does not load the page again by itself', async ({ page }) => {
  await openLive(page);
  await page.route(FILE, (route) => route.abort());
  const count = loads(page);
  await page.goto(ENTERPRISE);
  await expect(page.getByRole('alert')).toContainText('This part of CXTHub could not be loaded.');
  await page.waitForLoadState('networkidle');
  expect(count()).toBe(1);
});
