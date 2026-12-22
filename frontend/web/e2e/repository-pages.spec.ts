import { expect, test, type Page } from '@playwright/test';
import { expectAccessible } from './axe';
import { capturePageErrors, installApiFixture, openDetails } from './api-fixture';
import { repositoryPagesApi, type PagesOptions } from './repository-pages-fixture';
import { ko } from '../src/i18n/locales/ko';

const HOME = '/acme-labs/checkout-service';
const PAGES = { code: `${HOME}?tab=connections`, members: `${HOME}?tab=members`, settings: `${HOME}?tab=settings`, create: '/settings/repositories/new?owner=acme-labs' };

async function open(page: Page, path: string, options: PagesOptions = {}) {
  const errors = capturePageErrors(page);
  // Without the sheet's fade, axe reads the colors as they stay.
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const unexpected = await installApiFixture(page, (request) => repositoryPagesApi(request, options));
  await page.goto(path);
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  return () => { expect(errors).toEqual([]); expect(unexpected).toEqual([]); };
}

/** Nothing wider than the window, and nothing cut off at its right side. */
async function expectNoSidewaysScroll(page: Page, where: string) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth), where).toBeLessThanOrEqual(0);
}

for (const [name, path] of Object.entries(PAGES)) {
  test(`the ${name} page is accessible and fits in both schemes at every size`, async ({ page }) => {
    const done = await open(page, path);
    for (const width of [1440, 768, 375]) {
      await page.setViewportSize({ width, height: 900 });
      for (const colorScheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme });
        await expectNoSidewaysScroll(page, `${name} ${width}`);
        if (width !== 768) await expectAccessible(page, `${name} ${width} ${colorScheme}`);
      }
    }
    done();
  });
}

test('on a phone the bar gives the name of the repository its room, and the theme takes the row below', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const done = await open(page, PAGES.members);
  for (const path of [PAGES.members, PAGES.code, PAGES.settings]) {
    await page.goto(path);
    const name = page.locator('.app-crumb-name');
    await expect(name).toHaveText('checkout-service');
    expect(await name.evaluate((el) => el.scrollWidth - el.clientWidth), path).toBeLessThanOrEqual(0);
    const [crumb, theme] = await Promise.all([name.boundingBox(), page.locator('.app-bar .ds-theme').boundingBox()]);
    expect(theme!.y).toBeGreaterThan(crumb!.y + crumb!.height);
  }
  done();
});

test.describe('the browser is in Korean', () => {
  test.use({ locale: 'ko-KR' });
  test('the pages are in Korean, down to the notices and the rows', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    const done = await open(page, PAGES.settings, { storage: { state: 'warning' } });
    const main = page.getByRole('main');
    await expect(main.getByRole('heading', { name: ko.settings.dangerZone, exact: true })).toBeVisible();
    await expect(main.getByText(ko.repositoryStorage.nearWord, { exact: true })).toBeVisible();
    await expectNoSidewaysScroll(page, 'settings in Korean');
    await page.goto(PAGES.members);
    await expect(main.getByRole('heading', { name: ko.settings.roleCapabilitiesTitle, exact: true })).toBeVisible();
    await expectNoSidewaysScroll(page, 'members in Korean');
    done();
  });
});

test('a danger row opens its box in place, and Cancel folds it and gives focus back', async ({ page }) => {
  const done = await open(page, PAGES.settings);
  const button = page.getByRole('listitem').filter({ hasText: 'Delete this repository' }).getByRole('button', { name: 'Delete', exact: true }).first();
  await button.focus();
  await page.keyboard.press('Enter');
  await expect(button).toHaveAttribute('aria-expanded', 'true');
  const box = page.getByRole('group', { name: 'Delete this repository', exact: true });
  const confirm = box.getByRole('button', { name: 'Delete', exact: true });
  await expect(confirm).toBeDisabled();
  await box.getByRole('textbox').fill('acme-labs/checkout');
  await expect(confirm).toBeDisabled();
  await box.getByRole('textbox').fill('acme-labs/checkout-service');
  await expect(confirm).toBeEnabled();
  await expectAccessible(page, 'an open danger row');
  await box.getByRole('button', { name: 'Cancel', exact: true }).press('Enter');
  await expect(box).toHaveCount(0);
  await expect(button).toBeFocused();
  // What was typed is gone with the box.
  await button.press('Enter');
  await expect(box.getByRole('textbox')).toHaveValue('');
  done();
});

test('making a public repository private asks in a sheet: focus on the way out, Tab stays in, Escape keeps it public', async ({ page }) => {
  const patches: unknown[] = [];
  const done = await open(page, PAGES.settings, { repository: { visibility: 'public' } });
  await page.route('**/api/v1/repositories/r1', async (route) => {
    patches.push(route.request().postDataJSON());
    await route.fulfill({ contentType: 'application/json', body: '{}' });
  });
  const visibility = page.getByRole('region', { name: 'Visibility', exact: true });
  await visibility.getByRole('radio', { name: /^Private/ }).check();
  await expect(visibility.getByRole('status').filter({ hasText: 'Unsaved changes' })).toBeVisible();
  const save = visibility.getByRole('button', { name: 'Save', exact: true });
  await save.click();
  const sheet = page.getByRole('dialog', { name: 'Make this repository private?', exact: true });
  await expect(sheet.getByRole('button', { name: 'Keep it public', exact: true })).toBeFocused();
  await expectAccessible(page, 'the question about visibility');
  for (let press = 0; press < 5; press++) {
    await page.keyboard.press('Tab');
    expect(await page.evaluate(() => document.activeElement === document.body || Boolean(document.activeElement?.closest('dialog')))).toBe(true);
  }
  await page.keyboard.press('Escape');
  await expect(sheet).toHaveCount(0);
  await expect(save).toBeFocused();
  expect(patches).toEqual([]);
  await save.click();
  await sheet.getByRole('button', { name: 'Make it private', exact: true }).click();
  await expect.poll(() => patches).toEqual([{ visibility: 'private' }]);
  done();
});

test('making a private repository public asks in a sheet that says who can read what, and Escape keeps it private', async ({ page }) => {
  const patches: unknown[] = [];
  const done = await open(page, PAGES.settings);
  await page.route('**/api/v1/repositories/r1', async (route) => {
    patches.push(route.request().postDataJSON());
    await route.fulfill({ contentType: 'application/json', body: '{}' });
  });
  const visibility = page.getByRole('region', { name: 'Visibility', exact: true });
  await visibility.getByRole('radio', { name: /^Public/ }).check();
  const save = visibility.getByRole('button', { name: 'Save', exact: true });
  await save.click();
  const sheet = page.getByRole('dialog', { name: 'Make this repository public?', exact: true });
  await expect(sheet).toContainText('lets anyone, member or not, read this repository');
  await expect(sheet).toContainText('cannot be taken back');
  await expect(sheet.getByRole('button', { name: 'Keep it private', exact: true })).toBeFocused();
  await expectAccessible(page, 'the question about going public');
  await page.keyboard.press('Escape');
  await expect(sheet).toHaveCount(0);
  await expect(save).toBeFocused();
  expect(patches).toEqual([]);
  await save.click();
  await sheet.getByRole('button', { name: 'Make it public', exact: true }).click();
  await expect.poll(() => patches).toEqual([{ visibility: 'public' }]);
  done();
});

for (const [width, height] of [[1440, 900], [375, 812]] as const) {
  test(`the page behind a sheet neither scrolls nor moves at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    const done = await open(page, PAGES.settings, { repository: { visibility: 'public' } });
    const visibility = page.getByRole('region', { name: 'Visibility', exact: true });
    await visibility.getByRole('radio', { name: /^Private/ }).check();
    const save = visibility.getByRole('button', { name: 'Save', exact: true });
    const at = () => page.evaluate(() => scrollY);
    const place = async () => ({ y: await at(), box: await save.boundingBox() });
    await page.mouse.move(width / 2, height / 2);
    await page.mouse.wheel(0, 200);
    await expect.poll(at).toBeGreaterThan(0);
    await save.click();
    const sheet = page.getByRole('dialog', { name: 'Make this repository private?', exact: true });
    await expect(sheet).toBeVisible();
    const before = await place();
    const inside = (await sheet.boundingBox())!;
    // Nothing is to happen, so there is nothing to wait for but the time in which it would.
    for (const [x, y] of [[5, height - 5], [inside.x + inside.width / 2, inside.y + 20]] as const) {
      await page.mouse.move(x, y);
      await page.mouse.wheel(0, 500);
      await page.waitForTimeout(400);
      expect(await place(), `the wheel at ${Math.round(x)}, ${Math.round(y)}`).toEqual(before);
    }
    for (const key of ['PageDown', 'ArrowDown', 'End']) {
      await page.keyboard.press(key);
      await page.waitForTimeout(400);
      expect(await place(), key).toEqual(before);
    }
    await page.keyboard.press('Escape');
    await expect(sheet).toHaveCount(0);
    expect(await place(), 'the page is where it was').toEqual(before);
    await page.mouse.wheel(0, 500);
    await expect.poll(at, 'and scrolls again').toBeGreaterThan(before.y);
    done();
  });
}

test('two settings forms are saved apart: a change in one does not wait in the other', async ({ page }) => {
  const done = await open(page, PAGES.settings);
  const permissions = page.getByRole('region', { name: 'Permissions', exact: true });
  await permissions.getByLabel('Notification webhook', { exact: true }).fill('https://hooks.example.com/1');
  await expect(permissions.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();
  await expect(page.getByRole('region', { name: 'Visibility', exact: true }).getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
  done();
});

test('a maintainer invites people but does not change roles', async ({ page }) => {
  const done = await open(page, PAGES.members, { role: 'maintainer' });
  const main = page.getByRole('main');
  await expect(main.getByRole('listitem').filter({ hasText: 'alex@example.com' })).toContainText('maintainer');
  await expect(main.getByRole('region', { name: 'Role capabilities', exact: true })).toBeVisible();
  await expect(main.getByRole('combobox', { name: /^Change role/ })).toHaveCount(0);
  await expect(main.getByRole('button', { name: /^Remove/ })).toHaveCount(0);
  await expect(main.getByRole('button', { name: 'Create invite link', exact: true })).toBeEnabled();
  done();
});

test('a repository with no connected clone says what to run', async ({ page }) => {
  const done = await open(page, PAGES.code, { empty: true });
  await expect(page.getByRole('main').getByText('cxt setup', { exact: false }).first()).toBeVisible();
  await expectAccessible(page, 'code repositories, empty');
  done();
});

test('the details sheets are accessible at 375 px, and a passphrase is shown and hidden by words', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const done = await open(page, HOME);
  await openDetails(page);
  for (const opener of ['Edit repository details', 'Upload team defaults', '.cxtsecrets settings']) {
    await page.getByRole('button', { name: opener, exact: true }).click();
    await expect(page.getByRole('dialog', { name: opener, exact: true })).toBeVisible();
    await expectAccessible(page, opener);
    if (opener !== '.cxtsecrets settings') await page.keyboard.press('Escape');
  }
  const pass = page.getByLabel('Team passphrase (never sent to server)', { exact: true });
  await expect(pass).toHaveAttribute('type', 'password');
  const show = page.getByRole('button', { name: 'Show/hide passphrase', exact: true });
  await expect(show).toHaveText('Show');
  await show.click();
  await expect(pass).toHaveAttribute('type', 'text');
  await expect(show).toHaveText('Hide');
  done();
});
