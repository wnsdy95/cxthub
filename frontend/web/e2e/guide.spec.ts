// The guide for teams: /guide lists its pages, and each has an address of its own (/guide/<slug>). At the left the list of all
// pages and, on its own, what the page holds stay in sight. The file of an address holds the English text.
import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { ARTICLES, articlePath } from '../src/articles';
import { ARTICLE_HEADS, GUIDE_HEADS } from '../src/guideHeads';
import { GUIDE_PAGES, guidePath, type GuideSlug } from '../src/guidePages';
import { en } from '../src/i18n/locales/en';
import { guide as guideEn } from '../src/i18n/locales/guide.en';
import { guide as guideKo } from '../src/i18n/locales/guide.ko';
import { list as listEn } from '../src/i18n/locales/guideList.en';
import { list as listKo } from '../src/i18n/locales/guideList.ko';
import { ko } from '../src/i18n/locales/ko';

const APP = /\/assets\/app-[^/]+\.js$/;
const signedOut = ({ pathname }: { pathname: string }) =>
  pathname === '/api/v1/me' ? { status: 401, body: { error: { message: 'anonymous fixture' } } }
    : pathname === '/api/v1/billing/plans' ? { status: 503, body: { error: { code: 'billing_unavailable', message: 'off' } } } : undefined;
const slugs = GUIDE_PAGES.map(({ slug }) => slug);
const drawn = (page: Page) => expect(page.getByRole('contentinfo')).toBeVisible();
const listOf = (page: Page, words = en) => page.getByRole('navigation', { name: words.landing.guide });
const outline = (page: Page, words = en) => page.getByRole('navigation', { name: words.article.contents });
const y = (page: Page) => page.evaluate(() => scrollY);

for (const [locale, width, height] of [['en', 1440, 900], ['ko', 1440, 900], ['en', 961, 700], ['ko', 768, 1024], ['en', 375, 812], ['ko', 320, 700]] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale, viewport: { width, height } });
    const [words, guide, list] = locale === 'en' ? [en, guideEn, listEn] : [ko, guideKo, listKo];
    test(`every page of the guide fits ${width} px, names itself in the list and passes axe in both colour schemes`, async ({ page }) => {
      const errors = capturePageErrors(page);
      const unexpected = await installApiFixture(page, signedOut);
      for (const slug of [undefined, ...slugs]) {
        await page.goto(guidePath(slug));
        await drawn(page);
        await expect(page.locator('h1')).toHaveText(slug ? guide.pages[slug].title : guide.title);
        await expect(page.locator('html')).toHaveAttribute('lang', locale);
        await expect(listOf(page, words)).toHaveCount(1);
        await expect(listOf(page, words).locator('[aria-current="page"]')).toHaveText(slug ? list.names[slug] : list.overview);
        await expect(outline(page, words)).toBeVisible();
        expect(await page.evaluate(() => document.documentElement.scrollWidth), `${slug} at ${width}`).toBe(width);
        // No screen of the app is wider than its frame, and no command in a sentence is cut in two.
        expect(await page.locator('.doc-figure').evaluateAll((figures) => figures.filter((figure) => figure.scrollWidth > figure.clientWidth).length), slug).toBe(0);
        expect(await page.locator('.doc :is(p, li) > code').evaluateAll((codes) => codes.filter((code) => {
          const range = document.createRange();
          range.selectNodeContents(code);
          return !code.closest('.doc-figure') && new Set([...range.getClientRects()].map((box) => Math.round(box.top))).size > 1;
        }).map((code) => code.textContent)), slug).toEqual([]);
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

test('the guide opens from the footer, leads to its pages, and from one to the next', async ({ page, context, baseURL }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: baseURL });
  const unexpected = await installApiFixture(page, signedOut);
  await page.goto('/pricing');
  await page.getByRole('contentinfo').getByRole('link', { name: en.landing.guide }).click();
  await expect(page).toHaveURL(/\/guide$/);
  await expect(page.locator('h1')).toHaveText(guideEn.title);
  await expect(page.getByRole('contentinfo').getByRole('link', { name: en.landing.guide })).toHaveAttribute('aria-current', 'page');
  const main = page.locator('.doc');
  for (const slug of slugs) await expect(main.getByRole('link', { name: guideEn.pages[slug].title, exact: true })).toHaveAttribute('href', guidePath(slug));
  for (const { slug } of ARTICLES) await expect(main.getByRole('link', { name: ARTICLE_HEADS[slug].title })).toHaveAttribute('href', articlePath(slug));
  await main.getByRole('link', { name: 'Set up', exact: true }).click();
  await expect(page).toHaveURL(/\/guide\/setup$/);
  await expect(page).toHaveTitle(GUIDE_HEADS.setup.head);
  await expect(page.getByRole('contentinfo').getByRole('link', { name: en.landing.guide })).not.toHaveAttribute('aria-current');
  await page.getByRole('button', { name: 'Copy: cxt doctor' }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('cxt doctor');
  await page.getByRole('link', { name: `${listEn.next} ${guideEn.pages['invite-your-team'].title}` }).click();
  await expect(page.locator('h1')).toHaveText(guideEn.pages['invite-your-team'].title);
  await expect.poll(() => y(page)).toBe(0);
  await page.goBack();
  await expect(page.locator('h1')).toHaveText('Set up');
  await page.getByRole('navigation', { name: en.common.currentLocation }).getByRole('link', { name: en.landing.guide }).click();
  await expect(page.locator('h1')).toHaveText(guideEn.title);
  expect(unexpected).toEqual([]);
});

test('an address from the time of one long page opens the page its section has become, at its top', async ({ page }) => {
  await installApiFixture(page, signedOut);
  for (const [former, slug] of [['setup', 'setup'], ['week', 'three-people-one-week'], ['review', 'hand-over-and-review'], ['secrets', 'secrets']] as const) {
    await page.goto('/pricing');
    await page.goto(`/guide#${former}`);
    await expect(page).toHaveURL(new RegExp(`/guide/${slug}$`));
    await expect(page.locator('h1')).toHaveText(guideEn.pages[slug].title);
    await drawn(page);
    await expect.poll(() => y(page)).toBe(0);
    await expect(page).toHaveTitle(GUIDE_HEADS[slug].head);
  }
  await page.goto('/guide/secrets#remove');
  await expect(page.locator('#remove')).toBeInViewport();
});

test('the list and what the page holds stay in sight, and the heading that is read is marked', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await installApiFixture(page, signedOut);
  await page.goto('/guide/setup');
  await drawn(page);
  const reads = (title: string) => expect(outline(page).locator('[aria-current="location"]')).toHaveText(title);
  await reads('Set up');
  // The page's own title, its sections, and the smaller headings in them, further in.
  await expect(outline(page).getByRole('listitem')).toHaveText(['Set up', 'Once for the repository', 'Once for each person', 'If you use Claude Code', 'If you use Codex', 'Sessions from before']);
  expect(await outline(page).getByRole('listitem').evaluateAll((items) => items.map((item) => item.getAttribute('data-level')))).toEqual(['1', '2', '2', '3', '3', '3']);
  await outline(page).getByRole('link', { name: 'If you use Codex' }).click();
  await expect(page).toHaveURL(/#codex$/);
  await reads('If you use Codex');
  for (const part of [listOf(page).getByRole('link', { name: 'Set up', exact: true }), outline(page).getByRole('link', { name: 'Sessions from before' })]) await expect(part).toBeInViewport({ ratio: 1 });
  await page.evaluate(() => { const heading = document.getElementById('each-person')!; scrollTo({ top: heading.getBoundingClientRect().top + scrollY + 200 }); });
  await reads('Once for each person');
  // At the end the last one, though it never reaches the upper edge of the window.
  await page.evaluate(() => scrollTo({ top: document.documentElement.scrollHeight }));
  await reads('Sessions from before');
  // Its title leads back to the top.
  await outline(page).getByRole('link', { name: 'Set up', exact: true }).click();
  await expect(page.locator('h1')).toBeInViewport({ ratio: 1 });
  await reads('Set up');
});

test('from the keyboard the focus stays in the list from page to page, and in a low window the open page is in sight there', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 560 });
  await installApiFixture(page, signedOut);
  await page.goto('/guide/habits');
  await drawn(page);
  const open = () => listOf(page).locator('[aria-current="page"]');
  await expect(open()).toHaveText(listEn.names.habits);
  await expect(open()).toBeInViewport({ ratio: 1 });
  expect(await y(page)).toBe(0);
  await expect(outline(page)).toBeInViewport({ ratio: 0.9 });
  await open().focus();
  await page.keyboard.press('Tab');
  // On to an article, which has the same list.
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(new RegExp(`${articlePath(ARTICLES[0].slug)}$`));
  await drawn(page);
  await expect(open()).toHaveText(ARTICLES[0].name);
  await expect(open()).toBeFocused();
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Enter');
  await expect(page.locator('h1')).toHaveText(guideEn.pages.habits.title);
  await expect(open()).toBeFocused();
  expect(await y(page)).toBe(0);
});

test('after a click in the list the keys scroll the page, and the page that is open leads to its own top', async ({ page }) => {
  await page.setViewportSize({ width: 1366, height: 650 });
  await installApiFixture(page, signedOut);
  await page.goto('/guide/setup');
  await drawn(page);
  await listOf(page).getByRole('link', { name: listEn.names['hand-over-and-review'], exact: true }).click();
  await expect(page.locator('h1')).toHaveText(guideEn.pages['hand-over-and-review'].title);
  await page.keyboard.press('PageDown');
  await expect.poll(() => y(page)).toBeGreaterThan(200);
  await outline(page).getByRole('link').last().click();
  await expect(page).toHaveURL(/\/guide\/hand-over-and-review#[a-z-]+$/);
  await expect.poll(() => y(page)).toBeGreaterThan(200);
  const pages = await page.evaluate(() => history.length);
  await listOf(page).locator('[aria-current="page"]').click();
  await expect.poll(() => y(page)).toBe(0);
  await expect(page).toHaveURL(/\/guide\/hand-over-and-review$/);
  expect(await page.evaluate(() => history.length)).toBe(pages);
});

test('where a band takes room at the edge of the window, the open page and the heading that is read are still in sight', async ({ page }) => {
  await page.setViewportSize({ width: 1366, height: 650 });
  await installApiFixture(page, signedOut);
  const { slug, name } = ARTICLES.at(-1)!;
  await page.goto(articlePath(slug));
  await drawn(page);
  const open = listOf(page).locator('[aria-current="page"]');
  await expect(open).toHaveText(name);
  await expect(open).toBeInViewport({ ratio: 1 });
  // As the question about analytics does it, once it knows its height.
  await page.evaluate(() => document.documentElement.style.setProperty('--consent-height', '200px'));
  await expect(open).toBeInViewport({ ratio: 1 });
  const bottom = async (part: ReturnType<typeof outline>) => { const box = (await part.boundingBox())!; return box.y + box.height; };
  expect(await bottom(outline(page))).toBeLessThanOrEqual(450);
  // Half of the room is for the pages.
  expect((await listOf(page).boundingBox())!.height).toBeGreaterThan(100);
  await page.evaluate(() => scrollTo({ top: document.documentElement.scrollHeight }));
  const read = outline(page).locator('[aria-current="location"]');
  await expect(read).not.toHaveText(ARTICLE_HEADS[ARTICLES.at(-1)!.slug].title);
  await expect(read).toBeInViewport({ ratio: 1 });
  expect(await bottom(read)).toBeLessThanOrEqual(await bottom(outline(page)) + 1);
});

test('a list at the left that goes on fades at that edge, says how many are further on, and goes there', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.setViewportSize({ width: 1440, height: 800 });
  await installApiFixture(page, signedOut);
  await page.goto('/guide');
  await drawn(page);
  const list = listOf(page), items = list.getByRole('listitem');
  const further = (part: typeof list) => part.locator('xpath=following-sibling::button');
  /** How many items the edge of the list shows less than half of. */
  const hidden = (part: typeof list, side: 'above' | 'below') => part.evaluate((box, side) => {
    const edge = box.getBoundingClientRect();
    return [...box.querySelectorAll('li')].map((item) => item.getBoundingClientRect()).filter(({ top, bottom }) => (side === 'below' ? (top + bottom) / 2 > edge.bottom : (top + bottom) / 2 < edge.top)).length;
  }, side);
  await expect(list).toHaveAttribute('data-fade', 'bottom');
  const below = await hidden(list, 'below');
  expect(below).toBeGreaterThan(0);
  await expect(further(list)).toHaveText(`${below} more below ↓`);
  await expect(items.last()).not.toBeInViewport();
  const place = await further(list).boundingBox();
  // Pressed, it goes on to the end, and there it says what is above. It stays where it is.
  await further(list).click();
  await expect(items.last()).toBeInViewport({ ratio: 1 });
  await expect(list).toHaveAttribute('data-fade', 'top');
  const above = await hidden(list, 'above');
  expect(above).toBeGreaterThan(0);
  await expect(further(list)).toHaveText(`${above} more above ↑`);
  // The app's own scrollbar stands between the list and the line while the list moves.
  await expect(list.locator('xpath=following-sibling::*[1]')).toHaveClass(/app-thumb/);
  const { x, y } = (await further(list).boundingBox())!;
  expect({ x, y }).toEqual({ x: place!.x, y: place!.y });
  await further(list).click();
  await expect(items.first()).toBeInViewport({ ratio: 1 });
  await expect(list).toHaveAttribute('data-fade', 'bottom');
  // What the keyboard comes to stands clear of the edge, and nothing fades while it is in the list: its ring would.
  await expect(list).not.toHaveCSS('mask-image', 'none');
  await items.first().getByRole('link').focus();
  for (let at = 1; at < await items.count(); at++) {
    await page.keyboard.press('Tab');
    const link = items.nth(at).getByRole('link');
    await expect(link).toBeFocused();
    await expect(list).toHaveCSS('mask-image', 'none');
    const clear = await link.evaluate((node) => {
      const box = node.closest('nav')!, edge = box.getBoundingClientRect(), item = node.getBoundingClientRect(), fade = parseFloat(getComputedStyle(box).scrollPaddingBottom);
      const goesOn = box.scrollTop + box.clientHeight < box.scrollHeight - 1;
      return { fade, under: item.bottom - (edge.bottom - (goesOn ? fade : 0)) };
    });
    expect(clear.fade).toBeGreaterThan(20);
    expect(clear.under, `item ${at}`).toBeLessThanOrEqual(1);
  }
  // What the page holds does the same where it is long and the window low.
  await page.setViewportSize({ width: 1280, height: 560 });
  await page.goto('/guide/entire-cli-alternative');
  await drawn(page);
  await expect(outline(page)).toHaveAttribute('data-fade', 'bottom');
  await expect(further(outline(page))).toHaveText(`${await hidden(outline(page), 'below')} more below ↓`);
  // Both sides of the page that is open are there to choose, and it is not faded itself.
  await expect(list).toHaveAttribute('data-fade', 'ends');
  await expect(list.locator('[aria-current="page"]')).toBeInViewport({ ratio: 1 });
  // Where all of it is in sight there is neither.
  await page.setViewportSize({ width: 1440, height: 2000 });
  for (const part of [list, outline(page)]) {
    await expect(part).not.toHaveAttribute('data-fade');
    await expect(further(part)).toHaveCount(0);
  }
  await page.setViewportSize({ width: 390, height: 800 });
  for (const part of [list, outline(page)]) await expect(further(part)).toHaveCount(0);
});

// The middle of the window, not of the room beside the list. Where the list leaves no room for that, the text stands right beside it.
for (const width of [390, 768, 1100, 1280, 1440, 1728, 2560]) test(`at ${width} px the text stands in the middle of the window`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  for (const address of ['/guide', '/guide/hand-over-and-review', '/guide/agent-memory-privacy']) {
    await page.goto(address);
    await drawn(page);
    const { side, blocks, wide } = await page.locator('main').evaluate((main) => {
      const box = (element: Element) => { const { left, right } = element.getBoundingClientRect(); return { left, right }; };
      return {
        side: box(main.querySelector('.doc-side')!),
        blocks: [...main.querySelectorAll('header.doc, div.doc, div.doc > section > p')].map(box),
        wide: [...main.querySelectorAll('.ds-wide-tbl:has(.is-wide)')].map(box),
      };
    });
    const off = ({ left, right }: { left: number; right: number }) => Math.abs(left + right - width);
    if (width === 1100) for (const { left } of blocks) expect(Math.round(left - side.right)).toBe(32);
    else for (const block of blocks) expect(off(block), address).toBeLessThanOrEqual(1);
    // The title, the text and each paragraph have the same two edges.
    expect(new Set(blocks.map(({ left, right }) => `${Math.round(left)}-${Math.round(right)}`)).size, address).toBe(1);
    // A wide table goes beyond them evenly, and never under the list.
    if (address.endsWith('privacy')) expect(wide.length).toBeGreaterThan(0);
    for (const table of wide) {
      expect(Math.abs(table.left + table.right - blocks[0]!.left - blocks[0]!.right)).toBeLessThanOrEqual(1);
      if (width > 960) expect(table.left).toBeGreaterThanOrEqual(side.right + 31);
      if (width >= 1440) expect(Math.round(table.right - table.left)).toBe(720);
    }
  }
});

test('on a phone what the page holds stands before the text, and the list of all pages after it', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await installApiFixture(page, signedOut);
  await page.goto('/guide/setup');
  await drawn(page);
  const top = async (part: ReturnType<typeof outline>) => (await part.boundingBox())!.y;
  const places = [await top(page.locator('h1')), await top(outline(page)), await top(page.locator('#repository')), await top(page.locator('.doc-turn')), await top(listOf(page)), await top(page.getByRole('contentinfo'))];
  expect(places).toEqual([...places].sort((one, other) => one - other));
  await listOf(page).getByRole('link', { name: listEn.names.secrets, exact: true }).click();
  await expect(page.locator('h1')).toHaveText(guideEn.pages.secrets.title);
  await expect.poll(() => y(page)).toBe(0);
});

test('a screen of the app in the guide is text, and nothing in it answers', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await installApiFixture(page, signedOut);
  let count = 0;
  for (const slug of slugs) {
    await page.goto(guidePath(slug));
    await drawn(page);
    const figures = page.locator('.doc-figure');
    count += await figures.count();
    expect(await figures.locator('a, button, input, select, textarea, summary, img[src$=".webp"], [tabindex]').count(), slug).toBe(0);
  }
  expect(count).toBeGreaterThanOrEqual(13);
  // A search in the page finds what a screen shows.
  await page.goto('/guide/read-the-history');
  await expect(page.locator('.doc-figure').getByText('Say how long to wait (#12)')).toBeVisible();
});

for (const width of [390, 1440]) test(`at ${width} px the text of a page stays where it is when the app is drawn, and so does its reader`, async ({ page }) => {
  await page.setViewportSize({ width, height: 844 });
  await installApiFixture(page, signedOut);
  let go = () => {};
  const held = new Promise<void>((resolve) => { go = resolve; });
  await page.route(APP, async (route) => { await held; await route.continue(); });
  await page.goto('/guide/what-cxthub-keeps', { waitUntil: 'commit' });
  const heading = page.getByRole('heading', { name: 'What others do not see' });
  await expect(heading).toBeVisible();
  const settled = () => page.evaluate(async () => {
    await new Promise((resolve) => { requestAnimationFrame(() => requestAnimationFrame(resolve)); });
    await document.fonts.ready;
  });
  await settled();
  await page.evaluate(() => scrollTo({ top: 600 }));
  const top = () => heading.evaluate((element) => Math.round(element.getBoundingClientRect().top + scrollY));
  const before = await top();
  await expect(page.getByRole('contentinfo')).toHaveCount(0);
  go();
  await expect(page.getByRole('contentinfo')).toBeAttached();
  await settled();
  expect(await top()).toBe(before);
  expect(await y(page)).toBe(600);
});

test.describe('a reader of Korean', () => {
  test.use({ locale: 'ko-KR' });
  test('is not shown the English of the file before the app draws the Korean, unless it does not come', async ({ page }) => {
    await installApiFixture(page, signedOut);
    let go = () => {};
    const held = new Promise<void>((resolve) => { go = resolve; });
    await page.route(APP, async (route) => { await held; await route.continue(); });
    await page.goto('/guide/setup', { waitUntil: 'commit' });
    await expect(page.locator('html')).toHaveClass(/reads-ko/);
    await expect(page.locator('h1')).toHaveText('Set up');
    await expect(page.locator('h1')).toBeHidden();
    // Four seconds later it is better than nothing.
    await expect(page.locator('h1')).toBeVisible({ timeout: 8_000 });
    go();
    await expect(page.locator('h1')).toHaveText(guideKo.pages.setup.title);
    await expect(page.locator('html')).toHaveAttribute('lang', 'ko');
    // An article is in English for everybody, and there at once.
    await page.goto(articlePath(ARTICLES[0].slug), { waitUntil: 'commit' });
    await expect(page.locator('h1')).toBeVisible();
  });
  test('an address of a short last section opens at it, though the browser came to the end of the English first', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await installApiFixture(page, signedOut);
    let go = () => {};
    const held = new Promise<void>((resolve) => { go = resolve; });
    await page.route(APP, async (route) => { await held; await route.continue(); });
    await page.goto('/guide/setup#earlier-sessions', { waitUntil: 'commit' });
    const heading = page.locator('#earlier-sessions');
    const top = () => heading.evaluate((element) => Math.round(element.getBoundingClientRect().top));
    await expect.poll(() => y(page)).toBeGreaterThan(0);
    // The end of the page came before the heading could reach the upper edge.
    await expect.poll(top).toBeGreaterThan(64);
    go();
    await drawn(page);
    await expect(page.locator('h1')).toHaveText(guideKo.pages.setup.title);
    // The Korean page has another height, and the heading is brought as far up as it goes.
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollHeight - innerHeight - scrollY)).toBeLessThanOrEqual(1);
    await expect(heading).toBeInViewport({ ratio: 1 });
  });
  test('who loads a page again goes on where they were', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await installApiFixture(page, signedOut);
    await page.goto('/guide/setup');
    await drawn(page);
    await expect.poll(() => y(page)).toBe(0);
    await page.evaluate(() => scrollTo({ top: 1500 }));
    await expect.poll(() => y(page)).toBe(1500);
    await page.reload();
    await drawn(page);
    await expect(page.locator('h1')).toHaveText(guideKo.pages.setup.title);
    // The text has changed its language under the reader, so not to the pixel.
    await expect.poll(() => y(page)).toBeGreaterThan(1000);
  });
});

test.describe('without JavaScript', () => {
  test.use({ javaScriptEnabled: false });
  for (const locale of ['en-US', 'ko-KR']) test.describe(locale, () => {
    test.use({ locale });
    test('the guide and its pages are there to read, their screens too', async ({ page }) => {
      await page.goto('/guide');
      await page.locator('.doc').getByRole('link', { name: 'Three people, one week' }).click();
      await expect(page).toHaveTitle(GUIDE_HEADS['three-people-one-week'].head);
      await expect(page.locator('h1')).toBeVisible();
      await expect(page.locator('.doc-figure').getByText('Count the pair of address and account')).toBeVisible();
      await expect(page.getByRole('button')).toHaveCount(0);
      const next: GuideSlug = 'agents-in-the-team';
      await listOf(page).getByRole('link', { name: listEn.names[next] }).click();
      await expect(page.locator('h1')).toHaveText(guideEn.pages[next].title);
      await outline(page).getByRole('link').last().click();
      await expect(page.locator('h2').last()).toBeInViewport();
    });
  });
});
