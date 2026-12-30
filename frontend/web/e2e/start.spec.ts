// How the app begins: a file that is missing never leaves a blank page, and the reader sees one language from the first
// word on.
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, changeLanguage, installApiFixture } from './api-fixture';
import { en } from '../src/i18n/locales/en';
import { enLegal } from '../src/i18n/locales/en.legal';
import { ko } from '../src/i18n/locales/ko';

const START = /\/assets\/index-[^/]+\.js$/;
const APP = /\/assets\/app-[^/]+\.js$/;
const ENGLISH = /\/assets\/en-[^/]+\.js$/;
const KOREAN = /\/assets\/ko-[^/]+\.js$/;

const STYLES = /\/assets\/index-[^/]+\.css$/;

const signedOut = (page: Page) => installApiFixture(page, ({ method, pathname }) =>
  method === 'GET' && pathname === '/api/v1/me' ? { status: 401, body: { error: { message: 'signed out' } } } : undefined);

/** How often the browser loaded a page of the app. */
function loads(page: Page): () => number {
  let count = 0;
  page.on('request', (request) => { if (request.isNavigationRequest() && request.frame() === page.mainFrame()) count++; });
  return () => count;
}

/** What the web host serves now names another build. */
async function deployed(page: Page) {
  await page.route((url) => url.pathname === '/', (route) => route.fulfill({ contentType: 'text/html', body: '<div id="root"></div><script src="/assets/index-later.js"></script>' }));
}

for (const [name, file] of [['start script', START], ['app', APP], ['texts', ENGLISH]] as const) {
  test(`the ${name} is gone after a deployment: two reloads, then a line in both languages with a button`, async ({ page }) => {
    await signedOut(page);
    await deployed(page);
    await page.route(file, (route) => route.fulfill({ status: 404, body: '' }));
    const count = loads(page);
    await page.goto('/pricing');
    const alert = page.getByRole('alert');
    await expect(alert).toContainText('CXTHub could not be loaded.');
    await expect(alert).toContainText('\uBD88\uB7EC\uC624\uC9C0 \uBABB\uD588\uC2B5\uB2C8\uB2E4');
    await page.waitForLoadState('networkidle');
    expect(count()).toBe(3);
    await page.unroute(file);
    await alert.getByRole('button', { name: 'Reload the page' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toContainText(en.pricing.title);
    expect(count()).toBe(4);
  });

  test(`the ${name} is lost by the network: the line at once, no reload`, async ({ page }) => {
    await signedOut(page);
    await page.route(file, (route) => route.abort());
    const count = loads(page);
    await page.goto('/pricing');
    // As the page itself: what the file holds for those who run no scripts is not shown.
    await expect(page.getByRole('main').getByRole('alert')).toContainText('CXTHub could not be loaded.');
    await page.waitForLoadState('networkidle');
    expect(count()).toBe(1);
  });
}

test('a file that is gone once: the page comes by itself', async ({ page }) => {
  await signedOut(page);
  await deployed(page);
  const count = loads(page);
  await page.route(APP, (route) => (count() > 1 ? route.continue() : route.fulfill({ status: 404, body: '' })));
  await page.goto('/pricing');
  await expect(page.getByRole('heading', { level: 1 })).toContainText(en.pricing.title);
  expect(count()).toBe(2);
});

// A deployment reaches the servers of the web host one after the other: this one has the new page and not yet a file of it.
for (const [name, file, status] of [['start script', START, 404], ['app', APP, 503], ['texts', ENGLISH, 404]] as const) {
  test(`the ${name} comes some seconds after the page: the page is loaded again by itself, and no line says otherwise`, async ({ page }) => {
    await signedOut(page);
    await page.addInitScript(() => {
      new MutationObserver(() => { if (document.querySelector('#root [role="alert"]')) sessionStorage.setItem('said', 'yes'); }).observe(document, { subtree: true, childList: true });
    });
    const count = loads(page);
    let there = false;
    await page.route(file, (route) => (there ? route.continue() : route.fulfill({ status, body: '' })));
    const twice = new Promise<void>((resolve) => {
      let answers = 0;
      page.on('response', (response) => { if (file.test(response.url()) && ++answers === 3) resolve(); });
    });
    await page.goto('/pricing');
    await twice;
    expect(count()).toBe(1);
    there = true;
    const title = page.getByRole('heading', { level: 1 });
    await expect.poll(count).toBe(2);
    await expect(title).toContainText(en.pricing.title);
    await page.waitForLoadState('networkidle');
    expect(await page.evaluate(() => sessionStorage.getItem('said'))).toBeNull();
    expect(count()).toBe(2);
  });
}

test('the start script comes while the page looks for it: the page is loaded again at once', async ({ page }) => {
  await signedOut(page);
  let answers = 0;
  await page.route(START, (route) => (answers++ ? route.continue() : route.fulfill({ status: 404, body: '' })));
  const count = loads(page);
  await page.goto('/pricing');
  await expect(page.getByRole('heading', { level: 1 })).toContainText(en.pricing.title);
  await page.waitForLoadState('networkidle');
  expect(count()).toBe(2);
});

// Its app works, and may be confirming an address or a payment, or hold what the reader has typed.
for (const [name, comes] of [['comes some seconds after the page', true], ['is gone after a deployment', false]] as const) {
  test(`the stylesheet ${name}: the page gets ${comes ? 'it' : 'the one that is served now'}, and is not loaded again`, async ({ page }) => {
    await signedOut(page);
    let answers = 0;
    let own = '';
    await page.route(STYLES, async (route) => {
      own ||= route.request().url();
      if (comes && ++answers > 3) await route.continue();
      else await route.fulfill({ status: 404, body: '' });
    });
    if (!comes) {
      // The page served now names a stylesheet of its own.
      await page.route((url) => url.pathname === '/', async (route) => {
        const answer = await route.fetch();
        await route.fulfill({ response: answer, body: (await answer.text()).replace(/index-[^/]+\.css/, 'styles-later.css') });
      });
      await page.route('**/assets/styles-later.css', async (route) => { await route.fulfill({ response: await route.fetch({ url: own }) }); });
    }
    const count = loads(page);
    await page.goto('/pricing');
    const title = page.getByRole('heading', { level: 1 });
    await expect(title).toContainText(en.pricing.title);
    await expect.poll(() => title.evaluate((node) => getComputedStyle(node).fontFamily), { timeout: 15_000 }).toContain('Arimo');
    await expect(page.locator('link[rel="stylesheet"]:not([href*="/hangul-"])')).toHaveCount(1);
    await expect(page.getByRole('alert')).toHaveCount(0);
    expect(count()).toBe(1);
  });
}

test('a file that never comes: after some seconds the line, without a reload', async ({ page }) => {
  await signedOut(page);
  await page.route(APP, (route) => route.fulfill({ status: 404, body: '' }));
  const count = loads(page);
  await page.goto('/pricing');
  await expect(page.getByRole('alert')).toContainText('CXTHub could not be loaded.', { timeout: 15_000 });
  expect(count()).toBe(1);
});

test('the network loses the stylesheet: the page gets it when the network is back, without a reload', async ({ page }) => {
  await signedOut(page);
  await page.route(STYLES, (route) => route.abort());
  const count = loads(page);
  await page.goto('/pricing');
  const title = page.getByRole('heading', { level: 1 });
  await expect(title).toContainText(en.pricing.title);
  await page.waitForLoadState('networkidle');
  await expect(page.getByRole('alert')).toHaveCount(0);
  await page.unroute(STYLES);
  await expect.poll(() => title.evaluate((node) => getComputedStyle(node).fontFamily)).toContain('Arimo');
  expect(count()).toBe(1);
});

test('a page that has all its files asks for none of them again', async ({ page }) => {
  await signedOut(page);
  const asked: string[] = [];
  page.on('request', (request) => { asked.push(new URL(request.url()).pathname); });
  await page.goto('/pricing');
  await expect(page.getByRole('heading', { level: 1 })).toContainText(en.pricing.title);
  await page.waitForLoadState('networkidle');
  expect(asked).not.toContain('/');
  for (const file of [START, APP, STYLES]) expect(asked.filter((path) => file.test(path)), String(file)).toHaveLength(1);
});

test('no script comes at all: the page itself says so after a while', async ({ page }) => {
  await page.route(/\.js$/, (route) => route.abort());
  await page.goto('/pricing');
  const line = () => page.locator('#root').evaluate((root) => { const style = getComputedStyle(root, '::after'); return [style.visibility, style.content]; });
  expect((await line())[0]).toBe('hidden');
  await page.evaluate(() => { for (const animation of document.getAnimations()) animation.finish(); });
  const [visibility, content] = await line();
  expect(visibility).toBe('visible');
  expect(content).toContain('CXTHub is still loading.');
  expect(content).toContain('CXTHub\uB97C \uC544\uC9C1 \uBD88\uB7EC\uC624\uB294 \uC911\uC785\uB2C8\uB2E4.');
});

/** Every text of the page and every language it declared, from the first moment on. */
async function watchWords(page: Page) {
  await page.addInitScript(() => {
    const seen = { words: new Set<string>(), langs: [] as string[] };
    Object.assign(window, { seen });
    new MutationObserver((changes) => {
      for (const change of changes) if (change.type === 'attributes') seen.langs.push(document.documentElement.lang);
      const root = document.getElementById('root');
      if (!root || root.querySelector('.static-fallback')) return;
      const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
      while (walk.nextNode()) seen.words.add(walk.currentNode.textContent!.trim());
    }).observe(document, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ['lang'] });
  });
  return () => page.evaluate(() => {
    const { words, langs } = (window as unknown as { seen: { words: Set<string>; langs: string[] } }).seen;
    return { words: [...words], langs: [...new Set(langs)] };
  });
}

/** The texts that only one of the languages has. */
function only(texts: object, others: object): Set<string> {
  const leaves = (value: unknown): string[] => (typeof value === 'string' ? [value.trim()] : Object.values(value as object).flatMap(leaves));
  const other = new Set(leaves(others));
  return new Set(leaves(texts).filter((text) => text && !other.has(text)));
}

for (const [language, own, foreign, foreignFile] of [['ko-KR', ko, en, ENGLISH], ['en-US', en, ko, KOREAN]] as const) {
  test.describe(`a browser set to ${language}`, () => {
    test.use({ locale: language });
    test('never sees a word of the other language, nor reads its texts', async ({ page }) => {
      const errors = capturePageErrors(page);
      await signedOut(page);
      const seen = await watchWords(page);
      const asked: string[] = [];
      page.on('request', (request) => { if (foreignFile.test(request.url())) asked.push(request.url()); });
      const strange = only(foreign, own), usual = only(own, foreign);
      for (const path of ['/', '/pricing', '/settings/account']) {
        await page.goto(path);
        await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
        await page.waitForLoadState('networkidle');
        const { words, langs } = await seen();
        expect(words.filter((word) => usual.has(word)).length, path).toBeGreaterThan(5);
        expect(words.filter((word) => strange.has(word)), path).toEqual([]);
        expect(langs.filter((lang) => lang !== language.slice(0, 2)), path).toEqual([]);
        await expect(page.locator('html')).toHaveAttribute('lang', language.slice(0, 2));
      }
      expect(asked).toEqual([]);
      expect(errors).toEqual([]);
    });
  });
}

test('a change of the browser\'s language waits for the texts, and keeps the page as it is if they do not come', async ({ page }) => {
  await signedOut(page);
  let fail = true;
  await page.route(KOREAN, (route) => (fail ? route.abort() : route.continue()));
  await page.goto('/pricing');
  const title = page.getByRole('heading', { level: 1 });
  await expect(title).toContainText(en.pricing.title);
  const lost = page.waitForEvent('requestfailed', (request) => KOREAN.test(request.url()));
  await changeLanguage(page, 'ko-KR');
  await lost;
  await expect(title).toContainText(en.pricing.title);
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  fail = false;
  await changeLanguage(page, 'ko-KR');
  await expect(title).toContainText(ko.pricing.title);
  await expect(page.locator('html')).toHaveAttribute('lang', 'ko');
});

test('the other version of a legal page is read when it is asked for: the page waits as it is, and says when it fails', async ({ page }) => {
  await signedOut(page);
  let answer = (_: 'continue' | 'abort') => {};
  const next = () => new Promise<'continue' | 'abort'>((resolve) => { answer = resolve; });
  let held = next();
  await page.route(KOREAN, async (route) => { if (await held === 'abort') await route.abort(); else await route.continue(); });
  await page.goto('/legal/terms');
  const title = page.getByRole('main').getByRole('heading', { level: 1 });
  await page.getByRole('link', { name: 'Read the Korean original' }).click();
  await expect(page.getByRole('main').getByRole('status')).toHaveText(en.common.loadingLabel);
  await expect(title).toHaveText(en.pricing.legalTerms);
  answer('abort');
  await expect(page.getByRole('alert')).toContainText(en.common.partFailed);
  await expect(title).toHaveText(en.pricing.legalTerms);
  held = next();
  await page.getByRole('alert').getByRole('button').click();
  answer('continue');
  await expect(title).toHaveText(ko.pricing.legalTerms);
  await expect(page.locator('html')).toHaveAttribute('lang', 'ko');
});

const DOCUMENTS = /\/assets\/en\.legal-[^/]+\.js$/;

test('the landing page does not read the legal documents: a legal page does, and says when it cannot', async ({ page }) => {
  await signedOut(page);
  const count = asks(page, DOCUMENTS);
  let fail = true;
  await page.route(DOCUMENTS, async (route) => { if (fail) await route.abort(); else await route.continue(); });
  await page.goto('/');
  await expect(page.getByText(en.landing.heroTitle1)).toBeVisible();
  await page.waitForLoadState('networkidle');
  expect(count()).toBe(0);
  // As a link of the app goes there. This build publishes no terms, so its landing page has none.
  await page.evaluate(() => { history.pushState(null, '', '/legal/privacy'); window.dispatchEvent(new PopStateEvent('popstate')); });
  await expect(page.getByRole('main').getByRole('heading', { level: 1 })).toHaveText(en.pricing.legalPrivacy);
  await expect(page.getByRole('alert')).toContainText(en.common.partFailed);
  expect(count()).toBeGreaterThan(0);
  fail = false;
  await page.getByRole('alert').getByRole('button').click();
  await expect(page.locator('#s8')).toHaveText(enLegal.privacy.s8Title);
  await expect(page.getByRole('alert')).toHaveCount(0);
  // From here a link to another document has it at once, without a file.
  const before = count();
  await page.locator('.doc-other').getByRole('link', { name: en.pricing.legalTerms, exact: true }).click();
  await expect(page.locator('#s16')).toHaveText(enLegal.terms.s16Title);
  expect(count()).toBe(before);
});

test('a section of a legal page is there as soon as its document is read', async ({ page }) => {
  await signedOut(page);
  let arrive = () => {};
  const waits = new Promise<void>((resolve) => { arrive = resolve; });
  await page.route(DOCUMENTS, async (route) => { await waits; await route.continue(); });
  await page.goto('/');
  await expect(page.getByText(en.landing.heroTitle1)).toBeVisible();
  await page.evaluate(() => { history.pushState(null, '', '/legal/privacy#s8'); window.dispatchEvent(new PopStateEvent('popstate')); });
  await expect(page.getByRole('main').getByRole('status')).toHaveText(en.common.loadingLabel);
  arrive();
  const section = page.locator('#s8');
  await expect(section).toHaveText(enLegal.privacy.s8Title);
  await expect.poll(() => section.evaluate((node) => Math.abs(Math.round(node.getBoundingClientRect().top - parseFloat(getComputedStyle(node).scrollMarginTop))))).toBe(0);
});

const WORKSPACE = /\/assets\/workspace-[^/]+\.js$/;
function asks(page: Page, file: RegExp): () => number {
  let count = 0;
  page.on('request', (request) => { if (file.test(request.url())) count++; });
  return () => count;
}

test('the landing page needs no other file, and reads the workspace ahead when the browser is idle', async ({ page }) => {
  await signedOut(page);
  const count = asks(page, WORKSPACE);
  await page.route(WORKSPACE, async (route) => {
    // Not before the page is drawn.
    expect(await page.getByText(en.landing.heroTitle1).count()).toBe(1);
    await route.continue();
  });
  await page.goto('/');
  await expect.poll(count).toBe(1);
});

test('a reader who saves data reads the workspace only when a page of it is opened', async ({ page }) => {
  await page.addInitScript(() => { Object.defineProperty(navigator, 'connection', { configurable: true, value: { saveData: true } }); });
  await signedOut(page);
  const count = asks(page, WORKSPACE);
  await page.goto('/');
  await expect(page.getByText(en.landing.heroTitle1)).toBeVisible();
  await page.waitForLoadState('networkidle');
  await page.evaluate(() => new Promise((resolve) => { requestIdleCallback(() => setTimeout(resolve, 300)); }));
  expect(count()).toBe(0);
  await page.goto('/alex');
  await expect.poll(count).toBe(1);
});

test('reading ahead that fails is no error and is not tried again; opening the page asks again', async ({ page }) => {
  const errors = capturePageErrors(page);
  await signedOut(page);
  const count = asks(page, WORKSPACE);
  await page.route(WORKSPACE, (route) => route.abort());
  await page.goto('/');
  await expect.poll(count).toBe(1);
  await page.waitForLoadState('networkidle');
  await page.waitForTimeout(500);
  expect(count()).toBe(1);
  await expect(page.getByRole('alert')).toHaveCount(0);
  await page.unroute(WORKSPACE);
  await page.evaluate(() => { history.pushState(null, '', '/alex'); window.dispatchEvent(new PopStateEvent('popstate')); });
  await expect.poll(count).toBe(2);
  expect(errors).toEqual([]);
});

test('signing in and the maintenance page do without the workspace', async ({ page }) => {
  await page.route(WORKSPACE, (route) => route.abort());
  await signedOut(page);
  await page.goto('/settings/account');
  await expect(page.getByRole('heading', { level: 1, name: en.auth.tagline })).toBeVisible();
  await page.route('**/api/v1/**', (route) => route.fulfill({ status: 503, contentType: 'text/html', body: 'down' }));
  await page.route('**/maintenance.json', (route) => route.fulfill({ json: { windows: [] } }));
  await page.goto('/alice/app');
  await expect(page.getByRole('heading', { level: 1, name: en.maintenance.unplannedTitle })).toBeVisible({ timeout: 15_000 });
});

// The web host's rule for /assets/ covers a missing file too, so the browser keeps the 404. Playwright's own routes turn
// the browser's cache off: a small server stands in front of the build here instead.
for (const [name, file, path, title] of [['app', APP, '/pricing', en.pricing.title], ['workspace', WORKSPACE, '/alice', 'Alice']] as const) {
  for (const button of [true, false]) test(`the ${name} was missing and the browser keeps that for a year: ${button ? 'the button gets it' : 'the page opened anew comes by itself'} once it is there`, async ({ page, baseURL }) => {
    let gone = true;
    const server = createServer((request, response) => {
      void (async () => {
        const url = request.url!;
        if (url.startsWith('/api/')) {
          const found = url === '/api/v1/public/namespaces/alice';
          response.writeHead(found ? 200 : 401, { 'content-type': 'application/json' });
          return response.end(JSON.stringify(found ? { kind: 'user', user: { name: 'Alice', username: 'alice', created_at: '2026-01-01T00:00:00Z' }, repositories: [] } : { error: { message: 'signed out' } }));
        }
        const built = await fetch(new URL(url, baseURL));
        const body = Buffer.from(await built.arrayBuffer());
        const missing = gone && file.test(url);
        response.writeHead(missing ? 404 : 200, {
          'content-type': built.headers.get('content-type') ?? 'text/plain',
          'cache-control': url.startsWith('/assets/') ? 'public, max-age=31536000, immutable' : 'no-cache',
        });
        response.end(missing ? '' : body);
      })();
    });
    await new Promise<void>((resolve) => { server.listen(0, '127.0.0.1', resolve); });
    try {
      const address = `http://127.0.0.1:${(server.address() as AddressInfo).port}${path}`;
      await page.goto(address);
      await expect(page.getByRole('alert')).toBeVisible({ timeout: 15_000 });
      gone = false;
      const count = loads(page);
      if (button) await page.getByRole('alert').getByRole('button', { name: 'Reload the page' }).click();
      else await page.goto(address); // The browser does not ask for the file, only the page does.
      await expect(page.getByRole('heading', { level: 1 })).toContainText(title);
      expect(count()).toBe(button ? 1 : 2);
    } finally {
      server.closeAllConnections();
      server.close();
    }
  });
}
