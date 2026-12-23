import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { repositoryPagesApi } from './repository-pages-fixture';
import { spacePagesAnswer } from './space-pages-fixture';

const FACES = /^(Arimo|Roboto Mono|CXTHub Hangul|CXTHub Signs)/;
/** A word of common syllables and one of rare ones that the app itself never writes. */
const COMMON = '\ub2ed\uac08\ube44', RARE = '\ubdc1\ubdc1';

/** The typefaces the browser really draws the page's visible text with; a system's own is marked. */
async function facesOf(page: Page): Promise<string[]> {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('DOM.enable');
  await cdp.send('CSS.enable');
  const { root } = await cdp.send('DOM.getDocument');
  const { nodeIds } = await cdp.send('DOM.querySelectorAll', { nodeId: root.nodeId, selector: 'body *:not(input[type="file"])' });
  const faces = new Set<string>();
  for (const nodeId of nodeIds) for (const font of (await cdp.send('CSS.getPlatformFontsForNode', { nodeId })).fonts) faces.add(font.isCustomFont ? font.familyName : `system: ${font.familyName}`);
  return [...faces];
}
const strangers = async (page: Page) => (await facesOf(page)).filter((face) => !FACES.test(face));

function hangulFiles(page: Page): string[] {
  const read: string[] = [];
  page.on('request', (request) => { const file = /\/(hangul-(?:app|rare)?-?\d*-?\d*)-?[\w-]*\.woff2$/.exec(new URL(request.url()).pathname); if (file) read.push(request.url().split('/').pop()!.split('.')[0]); });
  return read;
}

test.describe('in Korean', () => {
  test.use({ locale: 'ko-KR' });

  test('every page is drawn with the typefaces of the site, and reads one file of Hangul for each weight', async ({ page }) => {
    const errors = capturePageErrors(page);
    const read = hangulFiles(page);
    await installApiFixture(page, (request) => spacePagesAnswer(request));
    for (const path of ['/', '/pricing', '/acme-labs', '/enterprises/acme-group?tab=identity', '/settings/account']) {
      await page.goto(path);
      await page.waitForLoadState('networkidle');
      await expect.poll(() => strangers(page), { message: path }).toEqual([]);
    }
    expect([...new Set(read.map((name) => name.slice(0, 14)))].sort()).toEqual(['hangul-app-400', 'hangul-app-700']);
    expect(errors).toEqual([]);
  });
});

test('Korean that people write is drawn the same for a reader in English', async ({ page }) => {
  const read = hangulFiles(page);
  await installApiFixture(page, (request) => {
    const answer = repositoryPagesApi(request);
    return request.pathname === '/api/v1/me' && answer ? { ...answer, body: { ...(answer.body as object), name: `${COMMON} ${RARE}`, nickname: `${COMMON} ${RARE}` } } : answer;
  });
  await page.goto('/acme-labs/checkout-service');
  await page.waitForLoadState('networkidle');
  await expect(page.locator('.app-account')).toContainText(RARE);
  await expect.poll(() => facesOf(page)).toContain('CXTHub Hangul');
  await expect.poll(() => strangers(page)).toEqual([]);
  expect(read.some((name) => name.startsWith('hangul-rare'))).toBe(true);
});

test('a fold has the triangle of the app, and a phone gets no links it was not given', async ({ page }) => {
  await installApiFixture(page, (request) => spacePagesAnswer(request));
  await page.goto('/acme-labs?tab=storage');
  const fold = page.locator('details > summary').first();
  await expect(fold).toHaveCSS('list-style-type', 'none');
  const turn = () => fold.evaluate((element) => getComputedStyle(element, '::before').rotate);
  expect(await turn()).toBe('none');
  await fold.click();
  await expect.poll(turn).toBe('90deg');
  await expect(page.locator('meta[name="format-detection"]')).toHaveAttribute('content', /telephone=no/);
  // The month is a list of the months that were measured, in every browser.
  const month = page.getByRole('combobox');
  await expect(month).toHaveValue(/^\d{4}-\d{2}$/);
  const asked = page.waitForRequest((request) => new URL(request.url()).search.includes(`2026-09`));
  await month.selectOption('2026-09');
  await asked;
});

for (const [locale, path, heading] of [['ko-KR', '/legal/terms#s13', '#s13'], ['en-US', '/legal/terms#s13', '#s13'], ['ko-KR', '/legal/privacy#s8', '#s8'], ['en-US', '/legal/privacy#s8', '#s8'], ['ko-KR', '/#workflow', '#workflow']] as const) {
  test.describe(`${path} in ${locale}`, () => {
    test.use({ locale, viewport: { width: 375, height: 700 } });

    test('a section that the address names keeps its place while the typefaces arrive, until the reader moves', async ({ page }) => {
      await installApiFixture(page, () => undefined);
      let arrive = () => {};
      const waits = new Promise<void>((resolve) => { arrive = resolve; });
      await page.route(/\.woff2/, async (route) => { await waits; await route.continue(); });
      await page.goto(path, { waitUntil: 'domcontentloaded' });
      const top = () => page.locator(heading).evaluate((node) => Math.round(node.getBoundingClientRect().top - parseFloat(getComputedStyle(node).scrollMarginTop)) + 0);
      const height = () => page.evaluate(() => document.body.scrollHeight);
      await expect.poll(top).toBe(0);
      const before = await height();
      arrive();
      await page.evaluate(() => document.fonts.ready.then(() => undefined));
      await expect.poll(height).not.toBe(before);
      await expect.poll(top).toBe(0);

      await page.mouse.move(100, 300);
      await page.mouse.wheel(0, -400);
      await expect.poll(top).toBeGreaterThan(300);
      await page.setViewportSize({ width: 360, height: 700 });
      await page.evaluate(() => new Promise((resolve) => { requestAnimationFrame(() => requestAnimationFrame(resolve)); }));
      expect(await top()).toBeGreaterThan(200);
    });
  });
}
