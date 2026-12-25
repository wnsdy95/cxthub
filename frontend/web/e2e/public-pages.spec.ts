import { expect, test } from '@playwright/test';
import { installApiFixture } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { en } from '../src/i18n/locales/en';
import { guide as guideEn } from '../src/i18n/locales/guide.en';
import { guide as guideKo } from '../src/i18n/locales/guide.ko';
import { ko } from '../src/i18n/locales/ko';

const TITLE = { terms: 'legalTerms', refund: 'legalRefund', privacy: 'legalPrivacy' } as const;

const signedOut = ({ pathname }: { pathname: string }) =>
  pathname === '/api/v1/me' ? { status: 401, body: { error: { message: 'anonymous fixture' } } }
    : pathname === '/api/v1/billing/plans' ? { status: 503, body: { error: { code: 'billing_unavailable', message: 'off' } } } : undefined;

for (const locale of ['en', 'ko'] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    for (const [width, height] of [[1440, 900], [768, 1024], [375, 812]] as const) test(`the public pages fit ${width} px in ${locale}, and the guide and the legal pages pass axe in both colour schemes`, async ({ page }) => {
      const words = locale === 'en' ? en : ko;
      const unexpected = await installApiFixture(page, signedOut);
      await page.setViewportSize({ width, height });
      for (const [path, title] of [['/', words.landing.heroTitle1], ['/pricing', words.pricing.title], ['/guide', (locale === 'en' ? guideEn : guideKo).title], ['/legal/terms', words.pricing.legalTerms], ['/legal/refund', words.pricing.legalRefund], ['/legal/privacy', words.pricing.legalPrivacy]] as const) {
        await page.goto(path);
        await expect(page.locator('h1')).toContainText(title);
        expect(await page.evaluate(() => document.documentElement.scrollWidth), `${path} at ${width}`).toBeLessThanOrEqual(width);
        if (path === '/' || path === '/pricing') continue;
        for (const colorScheme of ['light', 'dark'] as const) {
          await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
          await expectNoAxeViolations(page, `${path}, ${colorScheme}, ${width}`);
        }
      }
      expect(unexpected).toEqual([]);
    });
  });
}

test('the guide opens from the footer, its contents lead to its sections, and a command is copied as it is written', async ({ page, context, baseURL }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: baseURL });
  const unexpected = await installApiFixture(page, signedOut);
  await page.goto('/pricing');
  await page.getByRole('contentinfo').getByRole('link', { name: en.landing.guide }).click();
  await expect(page).toHaveURL(/\/guide$/);
  await expect(page.locator('h1')).toHaveText(guideEn.title);
  await expect(page.getByRole('contentinfo').getByRole('link', { name: en.landing.guide })).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('.doc h2')).toHaveText(guideEn.sections.map(({ title }) => title));
  await page.getByRole('navigation', { name: guideEn.contents }).getByRole('link', { name: 'Secrets, and taking a session out' }).click();
  await expect(page.locator('#secrets')).toBeInViewport();
  await page.getByRole('button', { name: 'Copy: cxt doctor' }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('cxt doctor');
  await page.goto('/guide#habits');
  await expect(page.locator('#habits')).toBeInViewport();
  expect(unexpected).toEqual([]);
});

for (const width of [320, 375, 390]) test(`at ${width} px no command inside a sentence of the guide is cut in two`, async ({ page }) => {
  await installApiFixture(page, signedOut);
  await page.setViewportSize({ width, height: 812 });
  await page.goto('/guide');
  await expect(page.locator('h1')).toHaveText(guideEn.title);
  // The lines each one takes, by the boxes of its text.
  const cut = await page.locator('.doc :is(p, li) > code').evaluateAll((codes) => codes.filter((code) => {
    const range = document.createRange();
    range.selectNodeContents(code);
    return new Set([...range.getClientRects()].map((box) => Math.round(box.top))).size > 1;
  }).map((code) => code.textContent));
  expect(cut).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
});

test('the contents of a legal page lead to its sections, from the keyboard and from an address', async ({ page }) => {
  await installApiFixture(page, signedOut);
  await page.goto('/legal/terms');
  const third = page.locator('.doc-toc a[href="#s3"]');
  await third.focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/#s3$/);
  await expect(page.locator('#s3')).toBeInViewport();
  await page.goto('/legal/refund#operator');
  await expect(page.locator('#operator')).toBeInViewport();
});

// The Korean version of a legal document governs, so whoever reads the site in English must be able to open it, and back.
for (const [language, first] of [['en-US', 'en'], ['ko-KR', 'ko']] as const) {
  test.describe(`a browser set to ${language}`, () => {
    test.use({ locale: language });
    for (const doc of ['terms', 'refund', 'privacy'] as const) {
      test(`the ${doc} open in the other language and back, and only that page changes`, async ({ page }) => {
        const words = { en, ko };
        const second = first === 'en' ? 'ko' : 'en';
        const unexpected = await installApiFixture(page, signedOut);
        const main = page.getByRole('main');
        const shows = async (shown: 'en' | 'ko') => {
          await expect(main.getByRole('heading', { level: 1 })).toHaveText(words[shown].pricing[TITLE[doc]]);
          await expect(page.locator('html')).toHaveAttribute('lang', shown);
          // The bar names the document in the document's language. The rest of it and the footer stay in the browser's, and say so where the document is in another one.
          await expect(page.getByRole('banner').getByRole('button', { name: words[first].common.signIn })).toBeVisible();
          await expect(page.locator('.app-crumb-name')).toHaveText(words[shown].pricing[TITLE[doc]]);
          await expect(page.locator('.app-crumb-name')).toHaveAttribute('lang', shown);
          await expect(page.getByRole('contentinfo')).toContainText(words[first].landing.footerTagline);
          await expect(page.locator('.doc-page')).toHaveAttribute('lang', first);
          await expect(page.locator('.doc-body')).toHaveAttribute('lang', shown);
          await expect(page.locator('link[rel="canonical"]')).toHaveAttribute('href', `https://cxthub.io/legal/${doc}`);
        };
        const link = (from: 'en' | 'ko') => main.getByRole('note').getByRole('link', { name: from === 'en' ? 'Read the Korean original' : 'Read the English translation' });
        await page.goto(`/legal/${doc}`);
        await shows(first);
        await expect(link(first)).toHaveAttribute('hreflang', second);
        await link(first).click();
        await expect(page).toHaveURL(new RegExp(`/legal/${doc}\\?lang=${second}$`));
        await shows(second);
        await expectNoAxeViolations(page, `${doc} in ${second}`);
        await page.reload();
        await shows(second);
        await link(second).click();
        await expect(page).toHaveURL(new RegExp(`/legal/${doc}\\?lang=${first}$`));
        await shows(first);
        await page.goBack();
        await shows(second);
        expect(await page.evaluate(() => Object.keys(localStorage).filter((key) => /lang|locale/i.test(key)))).toEqual([]);
        // Any other page is in the browser's language again, without a reload in between.
        await page.getByRole('contentinfo').getByRole('link', { name: words[first].landing.navPricing }).click();
        await expect(page.locator('h1')).toContainText(words[first].pricing.title);
        await expect(page.locator('html')).toHaveAttribute('lang', first);
        await page.goto(`/legal/${doc}?lang=ja`);
        await shows(first);
        expect(unexpected).toEqual([]);
      });
    }
  });
}

for (const locale of ['en', 'ko'] as const) {
  test.describe(`the landing page in ${locale}`, () => {
    test.use({ locale });
    test('its headline stays inside the window between a tablet and a desktop', async ({ page }) => {
      await installApiFixture(page, signedOut);
      await page.goto('/');
      await expect(page.locator('h1')).toBeVisible();
      for (const width of [1333, 1199, 1100, 1000, 960, 801]) {
        await page.setViewportSize({ width, height: 800 });
        const right = await page.locator('h1').evaluate((el) => { const range = document.createRange(); range.selectNodeContents(el); return Math.max(...[...range.getClientRects()].map((rect) => rect.right)); });
        expect(right, `${width}`).toBeLessThanOrEqual(width);
        expect(await page.evaluate(() => document.documentElement.scrollWidth), `${width}`).toBeLessThanOrEqual(width);
      }
    });
  });
}

for (const [width, size] of [[320, 'phone'], [375, 'phone'], [1440, 'wide']] as const) test(`at ${width} px the guide loads a picture only near the screen, in the colours of the page, and nothing moves for it`, async ({ page }) => {
  await installApiFixture(page, signedOut);
  await page.setViewportSize({ width, height: 800 });
  await page.emulateMedia({ colorScheme: 'light' });
  const asked: string[] = [];
  page.on('request', (request) => { if (request.url().endsWith('.webp') || request.url().includes('.webp?')) asked.push(request.url()); });
  await page.goto('/guide');
  await expect(page.locator('h1')).toHaveText(guideEn.title);
  const pictures = page.locator('.doc-shot img'), count = await pictures.count();
  expect(count).toBeGreaterThan(10);
  await page.waitForLoadState('networkidle');
  expect(asked.length).toBeLessThan(count);
  const height = () => page.evaluate(() => document.documentElement.scrollHeight);
  const before = await height();
  for (let at = 0; at < count; at++) {
    await pictures.nth(at).scrollIntoViewIfNeeded();
    await expect.poll(() => pictures.nth(at).evaluate((image: HTMLImageElement) => image.complete && image.naturalWidth > 0)).toBe(true);
    // Shown as large as it was taken, at two pixels each: smaller, its small words are hard to read. 320 px has less room.
    if (width === 375) expect(await pictures.nth(at).evaluate((image: HTMLImageElement) => image.currentSrc && image.getBoundingClientRect().width * 2 / image.naturalWidth)).toBeCloseTo(1, 2);
  }
  expect(await height()).toBe(before);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  // One of the two sizes, one of the two themes, and no picture twice.
  expect(asked.every((url) => url.includes(`-light-${size}`))).toBe(true);
  expect(new Set(asked).size).toBe(asked.length);
  await page.emulateMedia({ colorScheme: 'dark' });
  await expect.poll(() => pictures.last().evaluate((image: HTMLImageElement) => image.currentSrc)).toContain(`-dark-${size}`);
});
