import { expect, test } from '@playwright/test';
import { installApiFixture } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { en } from '../src/i18n/locales/en';
import { enPrivacy } from '../src/i18n/locales/en.privacy-2027-01-01';
import { guide as guideEn } from '../src/i18n/locales/guide.en';
import { guide as guideKo } from '../src/i18n/locales/guide.ko';
import { ko } from '../src/i18n/locales/ko';
import { koPrivacy } from '../src/i18n/locales/ko.privacy-2027-01-01';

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
      for (const [path, title] of [['/', words.landing.heroTitle1], ['/pricing', words.pricing.title], ['/guide', (locale === 'en' ? guideEn : guideKo).title], ['/legal/terms', words.pricing.legalTerms], ['/legal/refund', words.pricing.legalRefund], ['/legal/privacy', words.pricing.legalPrivacy], ['/legal/privacy/2027-01-01', words.pricing.legalPrivacy]] as const) {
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

test('an earlier version of the privacy policy is read on its own page alone, says what it is, and leads to the present one', async ({ page }) => {
  const unexpected = await installApiFixture(page, signedOut);
  const read: string[] = [];
  page.on('request', (request) => { const [, name] = /\/assets\/(\w+\.(?:legal|privacy-2027-01-01))-[^/]+\.js$/.exec(request.url()) ?? []; if (name) read.push(name); });
  const main = page.getByRole('main');
  const earlier = main.getByRole('note').filter({ hasText: en.legal.earlierVersion });
  const robots = page.locator('meta[name="robots"]');
  const canonical = page.locator('link[rel="canonical"]');
  const first = (text: { privacy: { s12Body: string } }) => main.getByText(text.privacy.s12Body.split('\n')[0]!, { exact: true });

  await page.goto('/legal/privacy');
  await expect(page.locator('#s12')).toBeVisible();
  await page.waitForLoadState('networkidle');
  expect(read).toEqual(['en.legal']);
  await expect(earlier).toHaveCount(0);
  await expect(first(enPrivacy)).toHaveCount(0);
  await main.getByRole('link', { name: en.legal.readEarlierVersion.replace('{date}', 'January 1, 2027') }).click();
  await expect(page).toHaveURL(/\/legal\/privacy\/2027-01-01$/);
  await expect(earlier).toContainText(en.legal.earlierVersionNote);
  await expect(first(enPrivacy)).toBeVisible();
  await expect(robots).toHaveAttribute('content', 'noindex');
  await expect(canonical).toHaveCount(0);

  // Its original too, and back to the present policy.
  await main.getByRole('link', { name: en.legal.otherVersion }).click();
  await expect(page).toHaveURL(/\/legal\/privacy\/2027-01-01\?lang=ko$/);
  await expect(first(koPrivacy)).toBeVisible();
  await expect(page.locator('html')).toHaveAttribute('lang', 'ko');
  await main.getByRole('link', { name: ko.legal.presentVersion }).click();
  await expect(page).toHaveURL(/\/legal\/privacy$/);
  await expect(page.locator('#s12')).toHaveText(/^12\./);
  await expect(robots).toHaveCount(0);
  await expect(canonical).toHaveAttribute('href', 'https://cxthub.io/legal/privacy');

  // Opened by its address, it does not read the present documents. A day without a version is no page.
  read.length = 0;
  await page.goto('/legal/privacy/2027-01-01');
  await expect(first(enPrivacy)).toBeVisible();
  await page.waitForLoadState('networkidle');
  expect(read).toEqual(['en.privacy-2027-01-01']);
  await page.goto('/legal/privacy/2026-12-31');
  await expect(page).toHaveTitle('Page not found \u00b7 CXTHub');
  expect(unexpected).toEqual([]);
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
