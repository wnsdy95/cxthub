// The articles of the guide (/guide/<slug>): the file of the address holds the text, so it is read before the app is there and
// without it, and the app is drawn in its place without moving it.
import { readFileSync } from 'node:fs';
import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { siteCsp } from './csp';
import { spacePagesAnswer } from './space-pages-fixture';
import { ARTICLES as LIST, articlePath } from '../src/articles';
import { ARTICLE_HEADS } from '../src/guideHeads';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';

const APP = /\/assets\/app-[^/]+\.js$/;
const PART = /\/assets\/Article-[^/]+\.js$/;
const PHONE = { width: 390, height: 844 };
const signedOut = ({ pathname }: { pathname: string }) =>
  pathname === '/api/v1/me' ? { status: 401, body: { error: { message: 'anonymous fixture' } } } : undefined;
const pageWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);
const ARTICLES = LIST.map((article) => ({ ...article, ...ARTICLE_HEADS[article.slug] }));
const first = ARTICLES[0]!, commits = ARTICLES.find(({ slug }) => slug === 'claude-code-git-commits')!;

/** Holds the app's file back until the test lets it go. */
async function heldApp(page: Page): Promise<() => void> {
  let go = () => {};
  const held = new Promise<void>((resolve) => { go = resolve; });
  await page.route(APP, async (route) => { await held; await route.continue(); });
  return go;
}
/** Those of the text that is on the page: a font is asked for when the first text in it is laid out. */
const fontsRead = (page: Page) => page.evaluate(async () => {
  await new Promise((resolve) => { requestAnimationFrame(() => requestAnimationFrame(resolve)); });
  await document.fonts.ready;
});
const app = (page: Page) => page.getByRole('contentinfo');
// After a reload the browser puts the page back by itself, by the element at its upper edge: that may be a pixel off.
const backAt = (page: Page, top: number) => expect.poll(() => page.evaluate((was) => Math.abs(scrollY - was), top)).toBeLessThanOrEqual(1);

for (const [locale, width, height] of [['en', 1440, 900], ['ko', 768, 1024], ['en', 375, 812], ['ko', 320, 700]] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale, viewport: { width, height } });
    test(`the articles fit ${width} px and pass axe in both colour schemes`, async ({ page }) => {
      test.setTimeout(ARTICLES.length * 5_000);
      const errors = capturePageErrors(page);
      const unexpected = await installApiFixture(page, signedOut);
      for (const { slug, title } of ARTICLES) {
        await page.goto(articlePath(slug));
        await expect(app(page)).toBeVisible();
        await expect(page.locator('h1')).toHaveText(title);
        await expect(page.locator('html')).toHaveAttribute('lang', 'en');
        await expect(page.getByRole('navigation', { name: (locale === 'en' ? en : ko).article.contents })).toBeVisible();
        expect(await pageWidth(page), `${slug} at ${width}`).toBe(width);
        for (const colorScheme of ['light', 'dark'] as const) {
          await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
          await expectNoAxeViolations(page, `${slug}, ${colorScheme}, ${width}`);
        }
      }
      expect(errors).toEqual([]);
      expect(unexpected).toEqual([]);
    });
  });
}

test.describe('without JavaScript', () => {
  test.use({ javaScriptEnabled: false, viewport: PHONE });
  test('an article is there to read, and the guide leads to each', async ({ page }) => {
    await page.goto('/guide');
    for (const { slug, title } of ARTICLES) await expect(page.getByRole('link', { name: title, exact: true })).toHaveAttribute('href', articlePath(slug));
    await page.getByRole('link', { name: commits.title }).click();
    await expect(page).toHaveTitle(commits.head);
    await expect(page.locator('h1')).toHaveText(commits.title);
    await expect(page.getByRole('columnheader', { name: 'Entire CLI' })).toBeVisible();
    await expect(page.locator('pre').filter({ hasText: 'linked by printed-number' })).toBeVisible();
    // Only what works is offered.
    await expect(page.getByRole('button')).toHaveCount(0);
    await expect(page.getByRole('radio')).toHaveCount(0);
    await page.getByRole('link', { name: 'Attach automatically' }).click();
    await expect(page.getByRole('heading', { name: 'Attach automatically' })).toBeInViewport();
  });
});

for (const width of [390, 768, 1440]) test(`at ${width} px the text of an article stays where it is when the app is drawn, and so does its reader`, async ({ page }) => {
  await page.setViewportSize({ width, height: 844 });
  await installApiFixture(page, signedOut);
  let answer = () => {};
  const asked = new Promise<void>((resolve) => { answer = resolve; });
  await page.route('**/api/v1/me', async (route) => { await asked; await route.fallback(); });
  const go = await heldApp(page);
  await page.goto(articlePath(first.slug), { waitUntil: 'commit' });
  // Below both tables, one of them wider than a phone.
  const heading = page.getByRole('heading', { name: 'Which one to choose' });
  await expect(heading).toBeVisible();
  const top = () => heading.evaluate((element) => Math.round(element.getBoundingClientRect().top + scrollY));
  // The fonts may still come, and change where a line ends.
  await fontsRead(page);
  await page.evaluate(() => scrollTo({ top: 700 }));
  await expect(app(page)).toHaveCount(0);
  const before = await top();
  go();
  await expect(app(page)).toBeAttached();
  await fontsRead(page);
  const drawn = await top();
  expect(await page.evaluate(() => scrollY)).toBe(700);
  await expect(page.getByRole('banner').getByRole('button', { name: en.common.signIn })).toHaveCount(0);
  answer();
  await expect(page.getByRole('banner').getByRole('button', { name: en.common.signIn })).toBeAttached();
  expect([drawn, await top()]).toEqual([before, before]);
  expect(await page.evaluate(() => scrollY)).toBe(700);
});

test('an address that names a section opens there, but does not bring back who has read on before the app came', async ({ page }) => {
  await installApiFixture(page, signedOut);
  const go = await heldApp(page);
  await page.goto(`${articlePath(commits.slug)}#attach-by-hand`, { waitUntil: 'commit' });
  const top = () => page.getByRole('heading', { name: 'Attach by hand' }).evaluate((element) => Math.round(element.getBoundingClientRect().top));
  await expect.poll(top).toBeLessThan(64);
  await fontsRead(page);
  await page.evaluate(() => scrollBy({ top: 500 }));
  const was = await top();
  expect(was).toBeLessThan(-400);
  go();
  await expect(app(page)).toBeAttached();
  await page.waitForLoadState('networkidle');
  expect(Math.abs(await top() - was)).toBeLessThanOrEqual(1);
  // Without that, the section is where the page opens.
  await page.goto('/pricing');
  await page.goto(`${articlePath(commits.slug)}#attach-by-hand`);
  await expect(app(page)).toBeAttached();
  await expect.poll(async () => Math.abs(await top())).toBeLessThan(64);
});

test('a section of an article is brought into view for who comes to it from the landing page, whose file holds its text hidden', async ({ page }) => {
  await installApiFixture(page, signedOut);
  await page.goto('/');
  await expect(page.locator('.static-fallback')).toHaveCount(0);
  await page.evaluate((to) => { history.pushState(null, '', to); dispatchEvent(new PopStateEvent('popstate')); }, `${articlePath(commits.slug)}#attach-by-hand`);
  await expect.poll(() => page.getByRole('heading', { name: 'Attach by hand' }).evaluate((element) => Math.abs(element.getBoundingClientRect().top))).toBeLessThan(64);
});

for (const [name, file] of [['the app', APP], ['the part that draws it', PART]] as const) {
  test(`${name} is lost by the network: the text stays with its reader, and a line at the edge of the window says so`, async ({ page }) => {
    await installApiFixture(page, signedOut);
    let release = () => {};
    const held = new Promise<void>((resolve) => { release = resolve; });
    let lost = true;
    await page.route(file, async (route) => { await held; if (lost) await route.abort(); else await route.continue(); });
    await page.goto(articlePath(commits.slug), { waitUntil: 'commit' });
    await expect(page.getByRole('heading', { name: 'A habit that helps every tool' })).toBeVisible();
    await fontsRead(page);
    await page.evaluate(() => scrollTo({ top: 900 }));
    release();
    const alert = page.getByRole('alert');
    await expect(alert).toContainText('CXTHub could not be loaded.');
    await expect(alert).toBeInViewport({ ratio: 1 });
    await expect(page.getByRole('main')).toHaveCount(1);
    await expect(page.locator('h1')).toHaveText(commits.title);
    expect(await page.evaluate(() => scrollY)).toBe(900);
    // Nothing answers it.
    await expect(page.getByRole('button', { name: /^Copy/ })).toHaveCount(0);
    await expectNoAxeViolations(page, 'the text without the app');
    lost = false;
    await alert.getByRole('button', { name: 'Reload the page' }).click();
    await expect(app(page)).toBeAttached();
    await expect(alert).toHaveCount(0);
    await backAt(page, 900);
  });
}

test('a file that comes some seconds after the page: the page is loaded again where the reader was', async ({ page }) => {
  await installApiFixture(page, signedOut);
  let there = false, asked = 0;
  await page.route(PART, (route) => { asked++; return there ? route.continue() : route.fulfill({ status: 404, body: '' }); });
  await page.goto(articlePath(commits.slug), { waitUntil: 'commit' });
  await expect(page.getByRole('heading', { name: 'A habit that helps every tool' })).toBeVisible();
  await fontsRead(page);
  await page.evaluate(() => scrollTo({ top: 900 }));
  await expect.poll(() => asked).toBeGreaterThan(1);
  await expect(page.locator('h1')).toHaveText(commits.title);
  await expect(app(page)).toHaveCount(0);
  there = true;
  await expect(app(page)).toBeAttached({ timeout: 15_000 });
  await expect(page.getByRole('alert')).toHaveCount(0);
  await backAt(page, 900);
});

test('the browser\'s scrollbar takes no width from the text before the app, where the app draws its own', async ({ page }) => {
  await installApiFixture(page, signedOut);
  await heldApp(page);
  await page.goto(articlePath(first.slug), { waitUntil: 'commit' });
  await expect(page.locator('h1')).toBeVisible();
  await expect(page.locator('html')).toHaveClass(/own-bars/);
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).scrollbarWidth)).toBe('none');
});

test('the theme the reader holds is there before the app', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' });
  await installApiFixture(page, signedOut);
  await page.addInitScript(() => localStorage.setItem('cxt:theme', 'dark'));
  const go = await heldApp(page);
  await page.goto(articlePath(first.slug), { waitUntil: 'commit' });
  await expect(page.locator('h1')).toBeVisible();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  const ground = () => page.locator('.doc-page').evaluate((element) => getComputedStyle(element).backgroundColor);
  const before = await ground();
  go();
  await expect(app(page)).toBeVisible();
  expect(await ground()).toBe(before);
});

test('a Copy button is not there to press before the app answers it, and then stands where its room was', async ({ page, context, baseURL }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: baseURL });
  await installApiFixture(page, signedOut);
  const go = await heldApp(page);
  await page.goto(articlePath('agent-memory-privacy'), { waitUntil: 'commit' });
  const settings = page.locator('.copy-command').filter({ hasText: '"permissions"' });
  await expect(settings.locator('pre')).toBeVisible();
  await fontsRead(page);
  await expect(page.getByRole('button')).toHaveCount(0);
  const room = () => settings.locator('.copy-btn').evaluate((element) => { const { x, y, width, height } = element.getBoundingClientRect(); return [x, y + scrollY, width, height]; });
  const before = await room();
  go();
  // The first press counts, however early it comes.
  await page.getByRole('button', { name: /^Copy: \{/ }).click();
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toMatch(/^\{\s+"permissions"/);
  await expect(app(page)).toBeAttached();
  await fontsRead(page);
  await expect(settings.getByRole('button')).toHaveText(en.common.copy);
  expect(await room()).toEqual(before);
});

test('the site\'s own rules let an article say what it is to a search engine, and the next page takes that away', async ({ page }) => {
  const refused: string[] = [];
  page.on('console', (message) => { if (/content security policy/i.test(message.text())) refused.push(message.text()); });
  await installApiFixture(page, signedOut);
  const policy = siteCsp();
  await page.route((url) => url.pathname.startsWith('/guide/'), async (route) => {
    const answered = await route.fetch();
    await route.fulfill({ response: answered, headers: { ...answered.headers(), 'content-security-policy': policy } });
  });
  await page.goto(articlePath(first.slug));
  await expect(app(page)).toBeVisible();
  const data = page.locator('script[type="application/ld+json"]');
  await expect(data).toHaveCount(1);
  expect(JSON.parse((await data.textContent())!)['@graph'].map((each: { '@type': string }) => each['@type'])).toEqual(['Article', 'BreadcrumbList']);
  // To another article, in the same page.
  await page.getByRole('navigation', { name: en.landing.guide }).getByRole('link', { name: commits.name }).click();
  await expect(page).toHaveTitle(commits.head);
  await expect(page.locator('h1')).toHaveText(commits.title);
  await expect.poll(() => page.evaluate(() => scrollY)).toBe(0);
  expect(JSON.parse((await data.textContent())!)['@graph'][0].headline).toBe(commits.title);
  await page.getByRole('navigation', { name: en.common.currentLocation }).getByRole('link', { name: en.landing.guide }).click();
  await expect(page).toHaveURL(/\/guide$/);
  // The list of all pages is no article and stands under nothing.
  await expect(data).toHaveCount(0);
  await page.locator('.doc').getByRole('link', { name: 'Set up', exact: true }).click();
  await expect(data).toHaveCount(1);
  expect(JSON.parse((await data.textContent())!)['@graph'].map((each: { '@type': string }) => each['@type'])).toEqual(['BreadcrumbList']);
  expect(refused).toEqual([]);
});

test('the guide leads to the articles at its end, a command is copied whole, and an address no article has is not found', async ({ page, context, baseURL }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: baseURL });
  await installApiFixture(page, signedOut);
  await page.goto('/guide#articles');
  for (const { title } of ARTICLES) await expect(page.locator('#articles').locator('xpath=..').getByRole('link', { name: title })).toBeVisible();
  await page.getByRole('link', { name: commits.title }).click();
  await expect(page).toHaveURL(new RegExp(`${articlePath(commits.slug)}$`));
  await page.getByRole('button', { name: /^Copy: git commit/ }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toMatch(/^git commit -m "Do not retry rejected uploads" \\\n {2}--trailer "Session: [0-9a-f-]+"$/);
  // The settings of an agent go into a file: whole, and as they are.
  await page.goto(articlePath('agent-memory-privacy'));
  await page.getByRole('button', { name: /^Copy: \{/ }).click();
  expect(Object.keys(JSON.parse(await page.evaluate(() => navigator.clipboard.readText())))).toEqual(['permissions']);
  await page.goto('/guide/no-such-article');
  await expect(page.locator('h1')).toHaveText(en.common.pageNotFound);
  await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', /noindex/);
});

for (const drawn of [true, false]) test(`the data of an article is a file to keep, ${drawn ? 'from the app' : 'before the app is there'}`, async ({ page }) => {
  await installApiFixture(page, signedOut);
  if (!drawn) await heldApp(page);
  await page.goto(articlePath('raw-context-vs-summary'), { waitUntil: 'commit' });
  if (drawn) await expect(app(page)).toBeVisible();
  const kept = page.waitForEvent('download');
  await page.getByRole('link', { name: 'a zip file' }).click();
  const file = await kept;
  expect(new URL(file.url()).pathname).toBe('/data/raw-vs-summary-data.zip');
  expect(file.suggestedFilename()).toBe('raw-vs-summary-data.zip');
  expect(readFileSync(await file.path()).equals(readFileSync('public/data/raw-vs-summary-data.zip'))).toBe(true);
  await expect(page).toHaveURL(new RegExp(`${articlePath('raw-context-vs-summary')}$`));
});

test('a wide table scrolls by itself on a phone, and a signed-in reader has their own bar', async ({ page }) => {
  await page.setViewportSize(PHONE);
  await installApiFixture(page, (request) => spacePagesAnswer(request));
  await page.goto(articlePath(first.slug));
  await expect(page.locator('.app-bar .app-account')).toBeVisible();
  const table = page.getByRole('region', { name: 'Four ways to pass the reason on' });
  await table.scrollIntoViewIfNeeded();
  await expect(page.getByText(en.common.moreColumns)).toHaveCount(2);
  await table.evaluate((element) => { element.scrollLeft = element.scrollWidth; });
  await expect(page.getByRole('columnheader', { name: 'Where it falls short' })).toBeInViewport();
  expect(await pageWidth(page)).toBe(PHONE.width);
});
