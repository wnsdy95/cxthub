import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture, type ApiResponder, type ApiResponse } from './api-fixture';
import { repositoryPagesApi } from './repository-pages-fixture';
import { spacePagesAnswer } from './space-pages-fixture';

// A phone's browser widens the page itself when something in it is too wide, so every width here is compared with the
// device's own, never with window.innerWidth.
const WIDTH = 360;
test.use({ hasTouch: true, isMobile: true, viewport: { width: WIDTH, height: 740 } });

const NAMES = /^(name|nickname|display_name|title|label|subject|description|space_name|organization_name|enterprise_name|repository_name|user_name|group_name|domain|endpoint)$/;
const long = (value: string) => `${value}_${'a_name_without_a_place_to_break_'.repeat(3)}`;
/** The same answer with every name as long as people make them, in one word. */
function widened(value: unknown, key = ''): unknown {
  if (Array.isArray(value)) return value.map((each) => widened(each, key));
  if (value && typeof value === 'object') return Object.fromEntries(Object.entries(value).map(([name, each]) => [name, widened(each, name)]));
  return typeof value === 'string' && value && NAMES.test(key) ? long(value) : value;
}
const wide = (answer: ApiResponse | undefined) => (answer && 'body' in answer ? { ...answer, body: widened(answer.body) } : answer);

async function open(page: Page, path: string) {
  await page.goto(path);
  await page.waitForLoadState('networkidle');
}
const pageWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);

for (const path of ['/', '/pricing']) test(`signed in, the menus of ${path} open inside the screen`, async ({ page }) => {
  const errors = capturePageErrors(page);
  await installApiFixture(page, (request) => spacePagesAnswer(request));
  await open(page, path);
  const buttons = page.locator('.pub-bar .app-menu-btn');
  await expect(buttons).toHaveCount(2);
  for (const button of await buttons.all()) {
    await button.tap();
    const panel = page.locator('.pub-bar .app-menu-panel');
    await expect(panel).toBeVisible();
    const box = (await panel.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(WIDTH);
    for (const item of await panel.locator('a, button').all()) await item.tap({ trial: true });
    await page.keyboard.press('Escape');
    await expect(panel).toHaveCount(0);
  }
  // The theme is chosen in one place: the account's menu.
  await expect(page.locator('.pub-bar-row > .ds-theme')).toBeHidden();
  expect(await pageWidth(page)).toBe(WIDTH);
  expect(errors).toEqual([]);
});

test('a menu that would pass the left side of the screen opens to the right', async ({ page }) => {
  await installApiFixture(page, (request) => spacePagesAnswer(request));
  await open(page, '/');
  await page.addStyleTag({ content: '.pub-bar-row:has(.app-account) .pub-bar-do { justify-self: start; grid-row: 3; grid-column: 1; }' });
  await page.locator('.app-account > .app-menu-btn, .app-account .app-menu-btn').first().tap();
  const panel = page.locator('.pub-bar .app-menu-panel');
  await expect(panel).toHaveAttribute('data-from', 'start');
  const box = (await panel.boundingBox())!;
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(WIDTH);
});

const enterprise = (tab: string) => `/enterprises/acme-group?tab=${tab}`;
const sets: [string, ApiResponder, string[]][] = [
  ['an account', (request) => wide(spacePagesAnswer(request)), ['/settings/account', '/settings/organizations', '/settings/enterprises', '/settings/deletions', '/alex', '/invite/ci_1']],
  ['an organization', (request) => wide(spacePagesAnswer(request)), ['/acme-labs', ...['people', 'teams', 'policies', 'storage', 'settings'].map((tab) => `/acme-labs?tab=${tab}`)]],
  ['an enterprise', (request) => wide(spacePagesAnswer(request)), ['/enterprises/acme-group', ...['members', 'policies', 'identity', 'audit', 'settings'].map(enterprise)]],
  ['a repository', (request) => wide(repositoryPagesApi(request)), ['', '?tab=connections', '?tab=members', '?tab=settings'].map((tab) => `/acme-labs/checkout-service${tab}`)],
];
for (const [name, answer, paths] of sets) test(`long names keep the pages of ${name} as wide as the phone`, async ({ page }) => {
  await installApiFixture(page, answer);
  for (const path of paths) {
    await open(page, path);
    await expect(page.locator('body'), path).toContainText('a_name_without_a_place_to_break_');
    expect.soft(await pageWidth(page), path).toBe(WIDTH);
  }
});
