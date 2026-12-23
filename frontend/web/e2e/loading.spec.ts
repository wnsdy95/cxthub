// While something is read its shape stands in its place (SPEC.md section 28): the same room before and after the answer,
// nothing seen before the delay, one status for the page, and no 0 and no empty state before the answer is there.
import { expect, test, type Page } from '@playwright/test';
import { installApiFixture, type ApiRequest, type ApiResponse } from './api-fixture';
import { NOW, spacePagesAnswer } from './space-pages-fixture';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';

/** What says who is here and which space the address names: the parts of a page wait for more than this. */
const HEAD = /\/(me|health)$|\/public\/namespaces\/[^/]+$|\/enterprises\/[^/]+$/;
const DELAY = 300;

/** Holds every answer that `held` names until the returned function is called. */
async function slow(page: Page, held: (pathname: string) => boolean = (pathname) => !HEAD.test(pathname), answer?: (request: ApiRequest) => ApiResponse | undefined) {
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => {
    const own = answer?.(request) ?? spacePagesAnswer(request);
    // As the server answers: the reader's role comes with the organization's name, and an owner may delete the enterprise.
    if (/\/public\/namespaces\/acme-labs$/.test(request.pathname)) return { body: { ...(own!.body as object), viewer_role: 'owner' } };
    if (/\/enterprises\/acme-group$/.test(request.pathname)) return { body: { ...(own!.body as object), can_delete: true } };
    return own;
  });
  let release = () => {};
  const released = new Promise<void>((resolve) => { release = resolve; });
  await page.route('**/api/v1/**', async (route) => {
    if (held(new URL(route.request().url()).pathname)) await released;
    await route.fallback();
  });
  return release;
}

const status = (page: Page) => page.locator('#reading');
const shapes = (page: Page) => page.locator('main .ds-sk:not(.is-done)');

/** The tops of these headings, and the height of the first row of each list: of its shape if that stands there, or its own. */
async function room(page: Page, headings: readonly string[], rows: readonly string[]) {
  return page.evaluate(({ headings, rows }) => {
    const all = [...document.querySelectorAll<HTMLElement>('main :is(h1, h2, h3)')].filter((each) => !each.closest('.is-done'));
    return {
      tops: headings.map((text) => {
        const found = all.find((each) => each.textContent!.trim().startsWith(text));
        return [text, found ? Math.round(found.getBoundingClientRect().top + scrollY) : 'missing'];
      }),
      rows: rows.map((selector) => {
        const found = [...document.querySelectorAll(selector)].find((each) => !each.closest('.is-done'));
        return [selector, found ? Math.round(found.getBoundingClientRect().height) : 'missing'];
      }),
    };
  }, { headings, rows });
}

type Words = typeof en;
const PLACES: { path: string; headings?: (t: Words) => string[]; rows?: string[] }[] = [
  { path: '/settings/account', headings: (t) => [t.settings.webSessions, t.settings.cliTokens, t.uploadTokens.title, t.mcpApplications.title] },
  { path: '/settings/organizations', rows: ['main .ds-cards > li'] },
  { path: '/acme-labs', headings: (t) => [t.common.repositories] },
  { path: '/acme-labs?tab=teams', headings: (t) => [t.teams.title] },
  { path: '/acme-labs?tab=policies', headings: (t) => [t.organization.policies], rows: ['main .ds-form'] },
  { path: '/acme-labs?tab=audit', headings: (t) => [t.organization.audit], rows: ['main .ds-rows > li'] },
  { path: '/acme-labs?tab=storage', headings: (t) => [t.storage.title], rows: ['main .ds-stats'] },
  { path: '/enterprises/acme-group?tab=settings', headings: (t) => [t.enterpriseDomains.title], rows: ['#scim .ds-rows > li', '#domains article', '#groups .ds-rows > li'] },
];

for (const [locale, words] of [['en', en], ['ko', ko as unknown as Words]] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    for (const width of [1440, 390]) {
      for (const { path, headings, rows } of PLACES) {
        test(`${path} keeps its room at ${width} px when the answer comes`, async ({ page }) => {
          await page.setViewportSize({ width, height: 900 });
          const release = await slow(page);
          await page.goto(path);
          await expect(shapes(page).first()).toBeVisible();
          const before = await room(page, headings?.(words) ?? [], rows ?? []);
          expect(JSON.stringify(before)).not.toContain('missing');
          expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
          release();
          await expect(shapes(page)).toHaveCount(0);
          expect(await room(page, headings?.(words) ?? [], rows ?? [])).toEqual(before);
        });
      }
    }
  });
}

test('nothing of a shape is seen before the delay, and it does not move', async ({ page }) => {
  await slow(page);
  await page.goto('/settings/account');
  await shapes(page).first().waitFor({ state: 'attached' });
  const seen = await shapes(page).first().evaluate((shape, delay) => {
    const [appear, ...others] = shape.getAnimations({ subtree: true });
    appear!.pause();
    const at = (time: number) => { appear!.currentTime = time; return getComputedStyle(shape).visibility; };
    return { before: at(delay - 1), after: at(delay), others: others.length };
  }, DELAY);
  expect(seen).toEqual({ before: 'hidden', after: 'visible', others: 0 });
});

test('the page says once that it loads, after the delay, and is silent when all is there', async ({ page }) => {
  await page.addInitScript(() => {
    const said: { text: string; at: number }[] = [];
    let since = 0;
    Object.assign(window, { said });
    new MutationObserver(() => {
      if (!since && document.querySelector('[aria-busy="true"]')) since = performance.now();
      const text = document.querySelector('#reading')?.textContent ?? '';
      if (text !== (said.at(-1)?.text ?? '')) said.push({ text, at: performance.now() - since });
    }).observe(document, { subtree: true, childList: true, characterData: true });
  });
  // The lists are answered one after another: the page still says it once.
  const release = await slow(page, (pathname) => pathname.endsWith('/me/audit') || pathname.endsWith('/me/cli-tokens'));
  await page.goto('/settings/account');
  await expect(status(page)).toHaveText(en.common.loadingLabel);
  await expect(page.locator('#reading')).toHaveCount(1);
  await expect(page.getByRole('status').filter({ hasText: en.common.loadingLabel })).toHaveCount(1);
  await expect(page.locator('[aria-busy="true"]').first()).toBeVisible();
  release();
  await expect(status(page)).toHaveText('');
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  const said = await page.evaluate(() => (window as unknown as { said: { text: string; at: number }[] }).said);
  expect(said.map((each) => each.text)).toEqual([en.common.loadingLabel, '']);
  expect(said[0]!.at).toBeGreaterThanOrEqual(DELAY - 20); // The clock of the wait starts a frame before its first shape is in the page.
});

test('no number is 0 and no list is empty before it is read', async ({ page }) => {
  const release = await slow(page, undefined, (request) => (
    /\/(organizations|members|repositories|invitations|tokens|upload-tokens|sessions|cli-tokens|mcp-applications)$/.test(request.pathname) && request.method === 'GET' ? { body: [] } : undefined
  ));
  const empty: string[] = [en.organization.noRepositories, en.uploadTokens.empty, en.settings.noSessions];
  for (const path of ['/settings/account', '/settings/organizations', '/acme-labs', '/acme-labs?tab=people', '/acme-labs?tab=storage', '/enterprises/acme-group', '/enterprises/acme-group?tab=members', '/enterprises/acme-group?tab=settings']) {
    await page.goto(path);
    await expect(shapes(page).first()).toBeVisible();
    const text = await page.locator('main').last().innerText();
    for (const each of empty) expect(text, path).not.toContain(each);
    await expect(page.locator('main .ds-count').filter({ hasText: /\d/ }), path).toHaveCount(0);
    expect(text, path).not.toMatch(/\(0\)|(^|\s)0(\s|$)/);
  }
  release();
});

test('of a shape that is over nothing is seen, not even of a shape inside it', async ({ page }) => {
  const release = await slow(page);
  await page.goto('/enterprises/acme-group?tab=members'); // The organizations of a member are a shape in the shape of the member.
  await expect(shapes(page).first()).toBeVisible();
  release();
  await expect(page.locator('main .is-done').first()).toBeAttached();
  await page.waitForTimeout(DELAY * 2); // The one inside waited for itself.
  const seen = await page.evaluate(() => [...document.querySelectorAll('.is-done, .is-done *')].map((each) => [each.className, getComputedStyle(each).visibility]));
  expect(seen.length).toBeGreaterThan(0);
  expect(seen.filter(([, visibility]) => visibility !== 'hidden')).toEqual([]);
});

test('an answer that is an error takes the shape away and says so', async ({ page }) => {
  await slow(page, () => false, (request) => (request.pathname.endsWith('/me/upload-tokens') ? { status: 500, body: { error: { message: 'no' } } } : undefined));
  await page.goto('/settings/account');
  const section = page.locator('section').filter({ has: page.getByRole('heading', { name: en.uploadTokens.title }) });
  await expect(section.getByRole('alert')).toBeVisible({ timeout: 15_000 }); // After the last of the tries.
  await expect(section.locator('.ds-sk:not(.is-done)')).toHaveCount(0);
  await expect(section.getByText(en.uploadTokens.empty)).toHaveCount(0);
});

test('the page of a name in the address goes on with one wait from its file to its lists', async ({ page }) => {
  const release = await slow(page, () => true);
  await page.goto('/acme-labs');
  await expect(status(page)).toHaveText(en.common.loadingLabel);
  // The name of the address is known; what the server calls it is not.
  await expect(page.locator('.acct-cols.ds-sk')).toContainText('acme-labs');
  release();
  await expect(page.getByRole('heading', { level: 1, name: 'Acme Labs' })).toBeVisible();
  await expect(status(page)).toHaveText('');
});

test('a form that is only a shape does not ask to stay when the reader leaves', async ({ page }) => {
  await slow(page);
  await page.goto('/acme-labs?tab=policies');
  await expect(shapes(page).first()).toBeVisible();
  await page.getByRole('main').getByRole('link', { name: en.teams.title }).click();
  await expect(page).toHaveURL(/tab=teams/);
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await page.goto('/acme-labs?tab=policies');
  await expect(shapes(page).first()).toBeVisible();
  await page.locator('header').getByRole('link', { name: 'CXTHub' }).click();
  await expect(page).not.toHaveURL(/acme-labs/);
  await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('a shape says nothing that is not known: its likely dates, names and numbers cannot be read', async ({ page }) => {
  await slow(page);
  for (const path of [...PLACES.map((place) => place.path), '/alex', '/settings/billing', '/settings/deletions', '/acme-labs?tab=people', '/enterprises/acme-group?tab=identity']) {
    await page.goto(path);
    await expect(shapes(page).first()).toBeVisible();
    const readable = await page.evaluate(() => {
      const said: string[] = [];
      for (const shape of document.querySelectorAll('main .ds-sk:not(.is-done)')) {
        const texts = document.createTreeWalker(shape, NodeFilter.SHOW_TEXT);
        while (texts.nextNode()) {
          const style = getComputedStyle(texts.currentNode.parentElement!);
          if (style.visibility !== 'hidden' && style.color !== 'rgba(0, 0, 0, 0)') said.push(texts.currentNode.textContent!);
        }
      }
      return said.join('\n');
    });
    expect(readable, path).not.toMatch(/\b20\d\d\b|\bGiB\b(?!-)|acme\.example|Alex Park|Mina Lee|ledger-core/);
    expect(readable, path).not.toContain(en.enterpriseIdentity.secretAgain);
  }
});

for (const [late, path] of [['the organizations of the reader', /\/v1\/organizations$/], ['the organizations of the enterprise', /\/enterprises\/[^/]+\/organizations$/], ['GitHub', /\/github\/connections$/]] as const) {
  test(`the mapped groups wait for ${late}: a row has its name and its button from the start`, async ({ page }) => {
    const release = await slow(page, (pathname) => path.test(pathname));
    await page.goto('/enterprises/acme-group?tab=settings');
    const groups = page.locator('#groups');
    await expect(page.locator('#scim .ds-sk:not(.is-done)')).toHaveCount(0); // The others are read.
    await expect(groups.locator('.ds-sk').first()).toBeVisible();
    await expect(groups.getByRole('listitem')).toHaveCount(0);
    release();
    await expect(groups.getByRole('listitem').first()).toContainText('Acme Labs');
    await expect(groups.getByRole('listitem').first().getByRole('button')).toBeVisible();
  });
}

test('the button to leave an organization has its room before it is there, and nothing moves when it comes', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 900 }); // Here it stands above the rest of the page.
  let go = () => {};
  const held = new Promise<void>((resolve) => { go = resolve; });
  await installApiFixture(page, (request) => {
    const own = spacePagesAnswer(request);
    return /\/public\/namespaces\/acme-labs$/.test(request.pathname) ? { body: { ...(own!.body as object), viewer_role: 'member' } } : own;
  });
  await page.route('**/api/v1/organizations/left', async (route) => { await held; await route.fallback(); });
  await page.route('**/api/v1/organizations/*/members', () => {}); // The role is the one the name came with.
  await page.goto('/acme-labs');
  const tabs = page.getByRole('main').getByRole('link', { name: en.teams.title });
  const top = async () => Math.round((await tabs.boundingBox())!.y);
  await expect(page.getByRole('complementary').locator('.ds-sk-box')).toBeVisible();
  await expect(page.getByRole('button', { name: en.organization.leave })).toHaveCount(0);
  const before = await top();
  go();
  await expect(page.getByRole('button', { name: en.organization.leave })).toBeVisible();
  expect(await top()).toBe(before);
});
