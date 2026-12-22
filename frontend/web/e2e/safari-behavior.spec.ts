// What Safari and an iPhone do differently, made to happen in Chromium: a name is as wide as its longest part, a
// clicked button gets no focus, and a field with small text zooms the page.
import { expect, test, type Page } from '@playwright/test';
import { installApiFixture, type ApiRequest, type ApiResponder } from './api-fixture';
import { repositoryPagesApi } from './repository-pages-fixture';
import { spacePagesAnswer } from './space-pages-fixture';
import { en } from '../src/i18n/locales/en';

const SETTINGS = '/acme-labs/checkout-service?tab=settings';
const NAMES = ['ledger-core', 'field-survey', 'website', 'checkout-service', 'field-notes', 'acme-labs', 'notes'];
const LONG = 'withalongnamethathasnohyphenandisputontogetherwithanother';

/** The fixture's answers with every repository, organization and address made long, and asked for by the long one. */
function longNames(answer: ApiResponder): ApiResponder {
  return (request: ApiRequest) => {
    const response = answer({ ...request, pathname: request.pathname.split(LONG).join('') });
    if (!response) return undefined;
    const text = NAMES.reduce((all, name) => all.replace(new RegExp(`(?<![\\w-])${name}(?![\\w-])`, 'g'), name + LONG), JSON.stringify(response.body) ?? 'null');
    return { ...response, body: JSON.parse(text) as unknown };
  };
}

async function settled(page: Page, path: string) {
  await page.goto(path);
  await expect(page.locator('main, .ds-entry').first()).toBeVisible();
  await page.waitForLoadState('networkidle');
}

for (const locale of ['en', 'ko']) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    test(`a name longer than a phone stays inside every page in ${locale}, also where only its parts may break`, async ({ page }) => {
      test.slow();
      await page.setViewportSize({ width: 375, height: 812 });
      // WebKit takes no notice of "anywhere" for the least width of a name written from several parts; this is that rule.
      await page.addInitScript(() => document.addEventListener('DOMContentLoaded', () => {
        document.head.append(Object.assign(document.createElement('style'), { textContent: '.ds *:not(#as-webkit) { overflow-wrap: break-word !important; }' }));
      }));
      const sets: [ApiResponder, string[]][] = [
        [(request) => spacePagesAnswer(request), ['/alex', `/acme-labs${LONG}`, `/acme-labs${LONG}?tab=settings`, `/acme-labs${LONG}?tab=storage`, '/enterprises/acme-group', '/settings/organizations', '/connect/github', '/settings/requests/scr_1']],
        [(request) => repositoryPagesApi(request), ['connections', 'members', 'settings'].map((tab) => `/acme-labs${LONG}/checkout-service${LONG}?tab=${tab}`)],
      ];
      for (const [answer, paths] of sets) {
        await page.unrouteAll();
        await installApiFixture(page, longNames(answer));
        for (const path of paths) {
          await settled(page, path);
          await expect(page.getByText(LONG).first(), path).toBeAttached();
          expect.soft(await page.evaluate(() => document.documentElement.scrollWidth), path).toBeLessThanOrEqual(375);
        }
      }
    });
  });
}

/** Safari: pressing a button, a link or a checkbox with the mouse moves the focus to the nearest box that takes it, or to the page. */
async function clicksGiveNoFocus(page: Page) {
  await page.addInitScript(() => document.addEventListener('mousedown', (event) => {
    const control = (event.target as Element).closest('button, a, summary, input[type="checkbox"], input[type="radio"]');
    if (!control) return;
    event.preventDefault();
    const around = control.parentElement?.closest<HTMLElement>('[tabindex]');
    if (around) around.focus(); else (document.activeElement as HTMLElement | null)?.blur();
  }, true));
}

test('a sheet opened with the mouse gives the focus back where a click gives none', async ({ page }) => {
  await clicksGiveNoFocus(page);
  await installApiFixture(page, (request) => repositoryPagesApi(request, { repository: { visibility: 'public' } }));
  await page.goto(SETTINGS);
  const visibility = page.getByRole('region', { name: 'Visibility', exact: true });
  await visibility.getByRole('radio', { name: /^Private/ }).check();
  const save = visibility.getByRole('button', { name: 'Save', exact: true });
  const sheet = page.getByRole('dialog', { name: 'Make this repository private?', exact: true });
  await save.click();
  await expect(sheet).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(sheet).toHaveCount(0);
  await expect(save).toBeFocused();
  await save.click();
  await sheet.getByRole('button', { name: 'Keep it public', exact: true }).click();
  await expect(sheet).toHaveCount(0);
  await expect(save).toBeFocused();
});

test('Escape closes a menu of the bar opened with the mouse where a click gives no focus', async ({ page }) => {
  await clicksGiveNoFocus(page);
  await installApiFixture(page, (request) => repositoryPagesApi(request));
  await page.goto(SETTINGS);
  const button = page.locator('.app-menu-btn').last();
  await button.click();
  await expect(button).toHaveAttribute('aria-expanded', 'true');
  await page.keyboard.press('Escape');
  await expect(button).toHaveAttribute('aria-expanded', 'false');
  await expect(button).toBeFocused();
});

for (const safari of [false, true]) {
  test(`Escape folds every box of the danger zone and forgets what was typed${safari ? ', where a click gives no focus' : ''}`, async ({ page }) => {
    if (safari) await clicksGiveNoFocus(page);
    await installApiFixture(page, (request) => repositoryPagesApi(request));
    await page.goto(SETTINGS);
    const buttons = page.locator('.ds-rows > li > .ds-acts > button[aria-expanded]');
    await expect(buttons.first()).toBeVisible();
    // This row comes once the server has said where the repository may go.
    await expect(page.locator('.ds-rows .ds-name').getByText(en.namespace.transfer, { exact: true })).toBeVisible();
    const names = await page.locator('.ds-rows > li:has(> .ds-acts > button[aria-expanded]) .ds-name').allTextContents();
    expect(names).toEqual(expect.arrayContaining([en.settings.slugChange, en.namespace.transfer]));
    for (const name of names) {
      const row = page.locator('.ds-rows > li').filter({ has: page.getByText(name, { exact: true }) });
      const button = row.locator('> .ds-acts > button[aria-expanded]');
      const box = page.getByRole('group', { name, exact: true });
      // From the button that opened it.
      await button.click();
      await expect(box).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(box, name).toHaveCount(0);
      await expect(button, name).toBeFocused();
      // From a field in it.
      await button.click();
      const field = box.getByRole('textbox').or(box.getByRole('combobox')).last();
      const before = await field.inputValue();
      await field.fill('typed-and-left');
      await field.press('Escape');
      await expect(box, name).toHaveCount(0);
      await expect(button, name).toBeFocused();
      if (name === en.settings.slugChange) {
        await button.click();
        await expect(field).toHaveValue(before);
        await page.keyboard.press('Escape');
      }
    }
  });
}

test.describe('on a touch screen', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 375, height: 812 } });

  test('no field has text small enough for iOS to zoom in, and none makes its page wider', async ({ page }) => {
    test.slow();
    const sets: [ApiResponder, string[]][] = [
      [(request) => spacePagesAnswer(request), ['/settings/account', '/settings/organizations/new', '/settings/repositories/new', '/connect/github', '/acme-labs?tab=people', '/acme-labs?tab=teams', '/acme-labs?tab=policies', '/acme-labs?tab=settings', '/enterprises/acme-group?tab=identity', '/enterprises/acme-group?tab=settings']],
      [(request) => spacePagesAnswer(request, { signedOut: true }), ['/', '/pricing', '/login/device']],
      [(request) => repositoryPagesApi(request), ['members', 'settings', 'connections'].map((tab) => `/acme-labs/checkout-service?tab=${tab}`)],
    ];
    let fields = 0;
    for (const [answer, paths] of sets) {
      await page.unrouteAll();
      await installApiFixture(page, answer);
      for (const path of paths) {
        await settled(page, path);
        await page.locator('.ds-acts > button[aria-expanded="false"]:enabled').evaluateAll((all) => { for (const each of all) (each as HTMLButtonElement).click(); });
        const sizes = await page.locator('textarea, select, input:not([type="checkbox"], [type="radio"], [type="range"], [type="file"], [type="hidden"])')
          .evaluateAll((all) => all.map((field) => ({ field: field.outerHTML.slice(0, 120), size: Number.parseFloat(getComputedStyle(field).fontSize) })));
        fields += sizes.length;
        expect.soft(sizes.filter(({ size }) => size < 16), path).toEqual([]);
        expect.soft(await page.evaluate(() => document.documentElement.scrollWidth), path).toBeLessThanOrEqual(375);
      }
    }
    expect(fields).toBeGreaterThan(20);
    expect(await page.locator('meta[name="viewport"]').getAttribute('content')).not.toMatch(/maximum-scale|user-scalable/);
  });

  test('an arrow out of the site asks for the letter, not the emoji', async ({ page }) => {
    await installApiFixture(page, (request) => spacePagesAnswer(request, { signedOut: true }));
    await settled(page, '/');
    const text = await page.locator('body').innerText();
    expect(text).toContain('\u2197\ufe0e');
    expect(text).not.toMatch(/\u2197(?!\ufe0e)/);
  });
});
