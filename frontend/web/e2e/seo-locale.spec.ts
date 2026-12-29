import { expect, test } from '@playwright/test';
import { capturePageErrors, installApiFixture, type ApiRequest, type ApiResponse } from './api-fixture';
import { alex, spacePagesAnswer } from './space-pages-fixture';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';
import '../src/guideHeads';
import { FIXED_PAGES, pageMeta } from '../src/pageMeta';
import { parseRoute } from '../src/route';

const anonymous: ApiResponse = { status: 401, body: { error: { message: 'anonymous fixture' } } };
const signedOut = ({ method, pathname }: ApiRequest): ApiResponse | undefined =>
  method === 'GET' && pathname === '/api/v1/me' ? anonymous : undefined;

// The browser's first preference decides; what an earlier version saved, or the account holds, does not.
for (const [language, shown] of [['ko-KR', 'ko'], ['en-US', 'en'], ['ja-JP', 'en']] as const) {
  test.describe(`a browser set to ${language}`, () => {
    test.use({ locale: language });

    test(`sees the app in ${shown}, whatever was chosen before`, async ({ page }) => {
      const other = shown === 'ko' ? 'en' : 'ko';
      const words = shown === 'ko' ? ko : en;
      const pageErrors = capturePageErrors(page);
      let signedIn = false;
      const sent: string[] = [];
      const unexpected = await installApiFixture(page, (request) => {
        if (request.method !== 'GET') sent.push(`${request.method} ${request.pathname}`);
        if (request.pathname !== '/api/v1/me') return spacePagesAnswer(request);
        return signedIn ? { body: { ...alex, locale: other } } : anonymous;
      });
      await page.goto('/');
      await page.evaluate((value) => localStorage.setItem('cxt.locale', value), other);
      await page.reload();
      await expect(page.getByText(words.landing.heroTitle1)).toBeVisible();
      await expect(page.locator('html')).toHaveAttribute('lang', shown);
      expect(await page.evaluate(() => localStorage.getItem('cxt.locale'))).toBeNull();
      signedIn = true;
      await page.goto('/settings/account');
      await expect(page.getByRole('heading', { level: 1, name: words.settings.account })).toBeVisible();
      await expect(page.getByRole('switch').first()).toBeVisible();
      await expect(page.locator('html')).toHaveAttribute('lang', shown);
      expect(sent).toEqual([]);
      expect(pageErrors).toEqual([]);
      expect(unexpected).toEqual([]);
    });
  });
}

// As a chat or a network reads a page to show a preview of its link: the file alone, without the app.
test('the file of each public page has its own title and address, and a picture that is there', async ({ request }) => {
  for (const address of ['/', ...FIXED_PAGES]) {
    const html = await (await request.get(address)).text();
    const { title, canonical } = pageMeta(parseRoute(address, ''))!;
    expect(html, address).toContain(`<title>${title}</title>`);
    expect(html.includes(`<link rel="canonical" href="${canonical}" />`), address).toBe(address !== '/');
    const picture = /<meta property="og:image" content="https:\/\/cxthub\.io(\/[^"]+)" \/>/.exec(html)?.[1];
    const answer = await request.get(picture ?? '');
    expect([answer.status(), answer.headers()['content-type']], address).toEqual([200, 'image/png']);
  }
});

test('each public page names its title, description and canonical address; private screens are noindex', async ({ page }) => {
  const unexpected = await installApiFixture(page, (request) => {
    if (request.method === 'GET' && request.pathname === '/api/v1/billing/plans') return { status: 503, body: { error: { code: 'billing_unavailable', message: 'off' } } };
    return signedOut(request);
  });
  const canonical = page.locator('link[rel="canonical"]');
  const robots = page.locator('meta[name="robots"]');

  await page.goto('/');
  await expect(page).toHaveTitle('CXTHub — Coding-agent sessions beside your Git commits');
  await expect(canonical).toHaveAttribute('href', 'https://cxthub.io/');
  await expect(robots).toHaveCount(0);
  // React replaced the static page for readers without JavaScript.
  await expect(page.locator('.static-fallback')).toHaveCount(0);

  await page.goto('/pricing');
  await expect(page).toHaveTitle('Pricing · CXTHub');
  await expect(canonical).toHaveAttribute('href', 'https://cxthub.io/pricing');
  await expect(page.locator('meta[name="description"]')).toHaveAttribute('content', /pay only for the people with write access/);
  await expect(page.locator('meta[property="og:url"]')).toHaveAttribute('content', 'https://cxthub.io/pricing');

  await page.goto('/guide');
  await expect(page).toHaveTitle('Guide: Claude Code and Codex in a team · CXTHub');
  await expect(canonical).toHaveAttribute('href', 'https://cxthub.io/guide');
  await expect(robots).toHaveCount(0);

  await page.goto('/guide/setup');
  await expect(page).toHaveTitle('Set Up CXTHub for Claude Code and Codex');
  await expect(canonical).toHaveAttribute('href', 'https://cxthub.io/guide/setup');
  await expect(robots).toHaveCount(0);

  await page.goto('/legal/terms');
  await expect(page).toHaveTitle('Terms of Service · CXTHub');
  await expect(canonical).toHaveAttribute('href', 'https://cxthub.io/legal/terms');

  // Signed out, a settings screen shows the sign-in card: not indexed, no canonical address.
  await page.goto('/settings/account');
  await expect(robots).toHaveAttribute('content', 'noindex');
  await expect(canonical).toHaveCount(0);
  expect(unexpected).toEqual([]);
});

test('without JavaScript the page shows what CXTHub is, with links to sign up, pricing and docs', async ({ browser }) => {
  const context = await browser.newContext({ javaScriptEnabled: false });
  const page = await context.newPage();
  await page.goto('/pricing');
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  await expect(page.getByRole('heading', { level: 1 })).toContainText('CXTHub');
  await expect(page.getByRole('link', { name: 'Sign up' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Pricing' })).toHaveAttribute('href', '/pricing');
  await expect(page.getByRole('link', { name: 'Guide for teams' })).toHaveAttribute('href', '/guide');
  await expect(page.getByRole('link', { name: 'Documentation' })).toBeVisible();
  await context.close();
});

test('with JavaScript on, the static page never shows, even before the app has loaded', async ({ page }) => {
  // Hold the app's script back: the page is what a reader sees while it downloads.
  await page.route('**/assets/*.js', (route) => route.abort());
  await page.goto('/pricing');
  await expect(page.locator('.static-fallback')).toHaveCount(1);
  await expect(page.locator('.static-fallback')).toBeHidden();
});
