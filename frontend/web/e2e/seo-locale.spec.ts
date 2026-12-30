import { expect, test } from '@playwright/test';
import { capturePageErrors, installApiFixture, type ApiRequest, type ApiResponse } from './api-fixture';
import { alex, spacePagesAnswer } from './space-pages-fixture';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';
import '../src/guideHeads';
import { ARTICLES, articlePath } from '../src/articles';
import { FIXED_PAGES, pageMeta, SITE_PICTURE, UNLISTED_PAGES } from '../src/pageMeta';
import { parseRoute } from '../src/route';

const anonymous: ApiResponse = { status: 401, body: { error: { message: 'anonymous fixture' } } };
/** What the API answers when nothing has the name an address holds. */
const nobody: ApiResponse = { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };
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
    const { title, canonical, type, picture } = pageMeta(parseRoute(address, ''))!;
    expect(html, address).toContain(`<title>${title}</title>`);
    expect(html, address).toContain(`<link rel="canonical" href="${canonical}" />`);
    expect(html, address).toContain(`<meta property="og:type" content="${type ?? 'website'}" />`);
    const drawn = /<meta property="og:image" content="([^"]+)" \/>/.exec(html)?.[1];
    expect(drawn, address).toBe((picture ?? SITE_PICTURE).address);
    const answer = await request.get(new URL(drawn!).pathname);
    expect([answer.status(), answer.headers()['content-type']], address).toEqual([200, 'image/png']);
  }
});

test('the file of a page that is not indexed says so without the app, and has its own title', async ({ request }) => {
  for (const address of UNLISTED_PAGES) {
    const html = await (await request.get(address)).text();
    expect(html, address).toContain(`<title>${pageMeta(parseRoute(address, ''))!.title}</title>`);
    expect(html, address).toContain('<meta name="robots" content="noindex" />');
    for (const own of ['rel="canonical"', 'property="og:url"']) expect(html, `${address}: ${own}`).not.toContain(own);
  }
});

test('any other address gets a file that names no page and holds none of its text', async ({ request }) => {
  for (const address of ['/alex', '/alex/notes?tab=sessions', '/no-such-page', '/settings/account', '/invite/abc', '/guide/no-such-article', '/legal/terms/none', '/legal/privacy/2026-12-31']) {
    const answer = await request.get(address);
    const html = await answer.text();
    expect(answer.status(), address).toBe(200);
    expect(html, address).toContain('<div id="root">');
    for (const own of ['rel="canonical"', 'property="og:url"', 'name="robots"', 'application/ld+json', en.landing.stepInstallTitle, en.landing.storyTitle, en.pricing.subtitle]) expect(html, `${address}: ${own}`).not.toContain(own);
  }
});

test('an address where the server knows nothing is not indexed, one it cannot answer now is, and so is the page after it', async ({ page }) => {
  let answer: ApiResponse = nobody;
  await installApiFixture(page, (request) => (request.pathname.startsWith('/api/v1/public/') ? answer : signedOut(request)));
  const canonical = page.locator('link[rel="canonical"]');
  const robots = page.locator('meta[name="robots"]');
  const nothing = async () => {
    await expect(page).toHaveTitle('Page not found \u00b7 CXTHub');
    await expect(robots).toHaveAttribute('content', 'noindex');
    await expect(canonical).toHaveCount(0);
    await expect(page.locator('meta[property="og:url"]')).toHaveCount(0);
  };
  for (const address of ['/no-such-page', '/Guide']) {
    await page.goto(address);
    await nothing();
  }
  // Its own link home: the landing page is indexed again.
  await page.getByRole('link', { name: 'CXTHub' }).first().click();
  await expect(page).toHaveTitle(pageMeta(null)!.title);
  await expect(robots).toHaveCount(0);
  await expect(canonical).toHaveAttribute('href', 'https://cxthub.io/');

  // The server cannot answer, or something before it says that it is not there: that says nothing of the address, and neither
  // does the page. Asked again, the server may know it.
  const failures: ApiResponse[] = [{ status: 503, body: { error: { code: 'internal', message: 'x' } } }, { status: 404, body: 'no server here' }];
  for (const failure of failures) for (const address of ['/alex', '/alex/notes']) {
    answer = failure;
    await page.goto(address);
    const again = page.getByRole('button', { name: en.context.retryRead });
    await expect(again).toBeVisible();
    await expect(page.getByText(en.profile.namespaceNotFound)).toHaveCount(0);
    await expect(canonical).toHaveAttribute('href', `https://cxthub.io${address}`);
    await expect(robots).toHaveCount(0);
    answer = nobody;
    await again.click();
    // A repository nobody knows may be a private one: who is not signed in is asked to.
    if (address === '/alex') await nothing(); else await expect(page).toHaveTitle('Sign in \u00b7 CXTHub');
    await expect(robots).toHaveAttribute('content', 'noindex');
  }
});

/** Whether robots.txt lets a crawler ask for an address: the longest line that fits decides, and `Allow` between two as long. */
function mayAsk(robots: string, address: string): boolean {
  const [first] = [...robots.matchAll(/^(Allow|Disallow): (\S+)$/gm)].map(([, word, path]) => ({ allow: word === 'Allow', path: path! }))
    .filter(({ path }) => address.startsWith(path)).sort((a, b) => b.path.length - a.path.length || Number(b.allow) - Number(a.allow));
  return first?.allow ?? true;
}

test('a crawler that asks robots.txt about the requests of a page too draws what is there, and no outage', async ({ page, request }) => {
  const rules = await (await request.get('/robots.txt')).text();
  expect(['/', '/alex', '/api/v1/public/namespaces/alex', '/api/v1/me', '/api/v1/repos/x/anchored-sessions', '/settings/account'].map((address) => mayAsk(rules, address))).toEqual([true, true, true, false, false, false]);
  await installApiFixture(page, ({ pathname }) => {
    if (pathname === '/api/v1/public/namespaces/alex') return { body: { kind: 'user', user: { username: 'alex', name: 'Alex Park' }, repositories: [] } };
    return pathname.startsWith('/api/v1/public/namespaces/') ? nobody : undefined;
  });
  await page.route('**/api/**', (route) => {
    const { pathname, search } = new URL(route.request().url());
    return mayAsk(rules, pathname + search) ? route.fallback() : route.abort('blockedbyclient');
  });
  for (const [address, title, heading] of [
    ['/', pageMeta(null)!.title, `${en.landing.heroTitle1} ${en.landing.heroTitle2}`], ['/pricing', 'Pricing \u00b7 CXTHub', en.pricing.title],
    ['/alex', 'alex \u00b7 CXTHub', 'Alex Park'], ['/no-such-page', 'Page not found \u00b7 CXTHub', en.profile.namespaceNotFound],
  ] as const) {
    // The page may not ask who is signed in, so it asks whether the server is up. Without an answer to that it says it is down.
    const answered = page.waitForResponse('**/api/v1/health');
    await page.goto(address);
    await answered;
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(heading);
    await expect(page).toHaveTitle(title);
    const known = address !== '/no-such-page';
    await expect(page.locator('meta[name="robots"]')).toHaveCount(known ? 0 : 1);
    await expect(page.locator('link[rel="canonical"]')).toHaveCount(known ? 1 : 0);
  }
});

test('for who is signed in, a repository or an enterprise the server does not know is not indexed either', async ({ page }) => {
  await installApiFixture(page, (request) => (request.pathname === '/api/v1/enterprises/nothing' || request.pathname.startsWith('/api/v1/public/repositories/') ? nobody : spacePagesAnswer(request)));
  for (const [address, words] of [['/alex/nothing', en.common.repositoryUnavailable], ['/enterprises/nothing', en.enterprise.unavailable]] as const) {
    await page.goto(address);
    await expect(page.getByText(words)).toBeVisible();
    await expect(page).toHaveTitle('Page not found \u00b7 CXTHub');
    await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', 'noindex');
    await expect(page.locator('link[rel="canonical"]')).toHaveCount(0);
  }
});

for (const [language, words] of [['en-US', en], ['ko-KR', ko]] as const) test.describe(`the landing page in ${language}`, () => {
  test.use({ locale: language });
  test('leads to four articles by the names of the list, beside its link to the guide', async ({ page }) => {
    await page.route('**/api/v1/billing/plans', (route) => route.fulfill({ status: 503, body: '{}' }));
    await installApiFixture(page, signedOut);
    await page.goto('/');
    const band = page.getByRole('region', { name: words.landing.guide });
    await expect(band.getByRole('link', { name: words.landing.guide })).toHaveAttribute('href', '/guide');
    // That line is about the articles, not about the guide, which is in both languages: it stands below their heading.
    await expect(band.getByRole('heading', { level: 3, name: words.article.more }).locator('xpath=following-sibling::*[1]')).toHaveText(words.article.about);
    const list = band.getByRole('list');
    await expect(list).toHaveAttribute('lang', 'en');
    const chosen = ['claude-code-shared-memory', 'share-claude-code-sessions', 'entire-cli-alternative', 'raw-context-vs-summary'].map((slug) => ARTICLES.find((article) => article.slug === slug)!);
    await expect(list.getByRole('link')).toHaveText(chosen.map(({ name }) => name));
    expect(await list.getByRole('link').evaluateAll((links) => links.map((link) => link.getAttribute('href')))).toEqual(chosen.map(({ slug }) => articlePath(slug)));
    await list.getByRole('link').last().click();
    await expect(page.getByRole('heading', { level: 1, name: 'Raw Agent Context vs Summarized Memory: An Experiment' })).toBeVisible();
    expect(new URL(page.url()).pathname).toBe('/guide/raw-context-vs-summary');
    expect(await page.evaluate(() => scrollY)).toBe(0);
    // The head of an article: its own picture, and that it is one.
    await expect(page.locator('meta[property="og:type"]')).toHaveAttribute('content', 'article');
    await expect(page.locator('meta[property="og:image"]')).toHaveAttribute('content', 'https://cxthub.io/guide/raw-context-vs-summary.png');
    await page.goBack();
    await expect(page.locator('meta[property="og:type"]')).toHaveAttribute('content', 'website');
    await expect(page.locator('meta[property="og:image"]')).toHaveAttribute('content', SITE_PICTURE.address);
  });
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

test('without JavaScript the landing page and the prices are there to read, and a line says what is missing', async ({ browser }) => {
  const context = await browser.newContext({ javaScriptEnabled: false });
  const page = await context.newPage();
  for (const [address, title, words] of [['/', `${en.landing.heroTitle1} ${en.landing.heroTitle2}`, en.landing.storyTitle], ['/pricing', en.pricing.title, en.pricing.faq_refund_a]] as const) for (const width of [390, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(address);
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
    await expect(page.getByText(words).first()).toBeVisible();
    // The line stands above the page, and nothing is drawn that only the app answers.
    const line = page.getByText('The CXTHub web app needs JavaScript.');
    expect((await line.boundingBox())!.y, address).toBeLessThan(20);
    await expect(page.locator('button:visible')).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth), `${address} at ${width} px`).toBeLessThanOrEqual(width);
  }
  await context.close();
});

test('without JavaScript any other page shows what CXTHub is, with links to sign up, pricing and docs', async ({ browser }) => {
  const context = await browser.newContext({ javaScriptEnabled: false });
  const page = await context.newPage();
  await page.goto('/alex/notes');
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
  for (const address of ['/', '/pricing', '/alex/notes']) {
    await page.goto(address);
    await expect(page.locator('.static-fallback')).toHaveCount(1);
    await expect(page.locator('.static-fallback')).toBeHidden();
  }
});
