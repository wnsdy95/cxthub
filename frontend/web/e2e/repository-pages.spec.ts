import { expect, test, type Page } from '@playwright/test';
import { expectAccessible } from './axe';
import { capturePageErrors, installApiFixture, openDetails } from './api-fixture';
import { repositoryPagesApi, type PagesOptions } from './repository-pages-fixture';
import { en } from '../src/i18n/locales/en';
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

/** Said only where going public can open what teammates were shown before a push. */
const QUOTED = 'If a pushed part of a session quotes something that is not pushed yet, that quote becomes public too.';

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

test('on a phone the bar gives the name of the repository its room in one row, and the theme is in the account menu', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const done = await open(page, PAGES.members);
  for (const path of [PAGES.members, PAGES.code, PAGES.settings]) {
    await page.goto(path);
    const name = page.locator('.app-crumb-name');
    await expect(name).toHaveText('checkout-service');
    expect(await name.evaluate((el) => el.scrollWidth - el.clientWidth), path).toBeLessThanOrEqual(0);
    await expect(page.locator('.app-bar-row > .ds-theme')).toBeHidden();
    const [crumb, account] = await Promise.all([name.boundingBox(), page.locator('.app-account').boundingBox()]);
    expect(account!.y).toBeLessThan(crumb!.y + crumb!.height);
  }
  await page.locator('.app-account > button').press('Enter');
  const themes = page.getByRole('group', { name: 'Theme' });
  await themes.getByRole('radio', { name: 'Light' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(themes.getByRole('radio', { name: 'Dark' })).toBeChecked();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await expectAccessible(page, 'the account menu with the theme');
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
  const name = 'Change URL (slug)';
  const button = page.getByRole('listitem').filter({ hasText: name }).getByRole('button', { name: 'Change', exact: true }).first();
  await button.focus();
  await page.keyboard.press('Enter');
  await expect(button).toHaveAttribute('aria-expanded', 'true');
  const box = page.getByRole('group', { name, exact: true });
  const confirm = box.getByRole('button', { name: 'Change', exact: true });
  await expect(confirm).toBeDisabled();
  await box.getByRole('textbox').fill('checkout');
  await expect(confirm).toBeEnabled();
  await expectAccessible(page, 'an open danger row');
  await box.getByRole('button', { name: 'Cancel', exact: true }).press('Enter');
  await expect(box).toHaveCount(0);
  await expect(button).toBeFocused();
  // What was typed is gone with the box.
  await button.press('Enter');
  await expect(box.getByRole('textbox')).toHaveValue('checkout-service');
  done();
});

for (const [width, locale, words] of [[1440, 'en-US', en], [375, 'ko-KR', ko]] as const) {
  test.describe(`deleting at ${width}px in ${locale}`, () => {
    test.use({ locale, viewport: { width, height: 812 } });
    test('asks in a sheet that says how long it can be restored, and deletes only what is agreed to', async ({ page }, testInfo) => {
      const done = await open(page, PAGES.settings);
      const sent: unknown[] = [];
      await page.route('**/api/v1/repositories/r1', async (route) => {
        if (route.request().method() !== 'DELETE') return route.fallback();
        sent.push(route.request().postDataJSON());
        return route.fulfill({ status: 204 });
      });
      await page.route('**/api/v1/deletions', (route) => route.fulfill({ json: { deletions: [] } }));
      const name = 'acme-labs/checkout-service';
      const button = page.getByRole('listitem').filter({ hasText: words.namespace.deleteTitle_repository }).getByRole('button', { name: words.common.delete, exact: true });
      await button.click();
      const sheet = page.getByRole('dialog', { name: words.namespace.deleteAsk.replace('{name}', name) });
      const keep = sheet.getByRole('button', { name: words.namespace.deleteKeep, exact: true });
      await expect(sheet.getByRole('textbox')).toHaveCount(0);
      const agree = sheet.getByRole('button', { name: words.namespace.deleteAgree, exact: true });
      await expect(keep).toBeFocused();
      await expect(sheet.getByText(words.deletions.wait)).toBeInViewport({ ratio: 1 });
      for (const colorScheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme });
        await expectNoSidewaysScroll(page, `the delete sheet ${width}`);
        await expectAccessible(page, `the delete sheet ${width} ${colorScheme}`);
        await page.screenshot({ path: testInfo.outputPath(`delete-${width}-${colorScheme}.png`) });
      }
      // Enter on what has the focus deletes nothing, and neither does Escape.
      await page.keyboard.press('Enter');
      await expect(sheet).toHaveCount(0);
      await button.click();
      await page.keyboard.press('Escape');
      await expect(sheet).toHaveCount(0);
      await expect(button).toBeFocused();
      await button.click();
      expect(sent).toEqual([]);
      await agree.click();
      // It ends where it can be restored, and says so; the address of what is gone does not stay in the history.
      await expect(page).toHaveURL('/settings/deletions');
      const said = page.getByRole('status').filter({ hasText: words.deletions.deleted.replace('{name}', name) });
      await expect(said).toBeInViewport({ ratio: 1 });
      expect(await said.evaluate((note) => document.activeElement?.contains(note) && document.activeElement !== document.body)).toBe(true);
      await expectAccessible(page, `after deleting ${width}`);
      expect(sent).toEqual([{ confirm: name }]);
      // Said once: not again when the page is opened later.
      await page.getByRole('button', { name: words.accountNav.menu }).click();
      await page.getByRole('navigation', { name: words.accountNav.menu }).getByRole('link', { name: words.accountNav.organizations, exact: true }).click();
      await expect(page).toHaveURL('/settings/organizations');
      await page.goBack();
      await expect(page).toHaveURL('/settings/deletions');
      await expect(said).toHaveCount(0);
      done();
    });
  });
}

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
  await expect(sheet).toContainText(QUOTED);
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

test('turning on the GitHub sync says first that the repository may become public', async ({ page }) => {
  const patches: unknown[] = [];
  const done = await open(page, PAGES.settings);
  await page.route('**/api/v1/repositories/r1', async (route) => {
    patches.push(route.request().postDataJSON());
    await route.fulfill({ contentType: 'application/json', body: '{}' });
  });
  const visibility = page.getByRole('region', { name: 'Visibility', exact: true });
  await visibility.getByRole('checkbox', { name: /^Sync with GitHub/ }).check();
  await visibility.getByRole('button', { name: 'Save', exact: true }).click();
  const sheet = page.getByRole('dialog', { name: 'Let GitHub decide who can read this repository?', exact: true });
  await expect(sheet).toContainText(QUOTED);
  await expect(sheet.getByRole('button', { name: 'Decide here', exact: true })).toBeFocused();
  expect(patches).toEqual([]);
  await sheet.getByRole('button', { name: 'Follow GitHub', exact: true }).click();
  await expect.poll(() => patches).toEqual([{ gh_visibility_sync: true }]);
  done();
});

test('a repository that is public already is not told of what teammates quoted before a push', async ({ page }) => {
  const done = await open(page, PAGES.settings, { repository: { visibility: 'public' } });
  const visibility = page.getByRole('region', { name: 'Visibility', exact: true });
  await visibility.getByRole('checkbox', { name: /^Sync with GitHub/ }).check();
  await visibility.getByRole('button', { name: 'Save', exact: true }).click();
  const sheet = page.getByRole('dialog', { name: 'Let GitHub decide who can read this repository?', exact: true });
  await expect(sheet).toContainText('cannot be taken back');
  await expect(sheet).not.toContainText(QUOTED);
  done();
});

test('a change that is not saved is not lost by a link, Back or Forward without a question', async ({ page }) => {
  const done = await open(page, PAGES.members);
  const tabs = page.locator('.app-tabs');
  const link = (name: RegExp) => tabs.getByRole('link', { name });
  const webhook = page.getByLabel('Notification webhook', { exact: true });
  const sheet = page.getByRole('dialog', { name: 'Leave without saving?', exact: true });
  const stay = sheet.getByRole('button', { name: 'Stay here', exact: true });
  await link(/^Settings/).click();
  // Nothing was changed, so nothing is asked.
  await link(/^Code repositories/).click();
  await expect(page).toHaveURL(/tab=connections/);
  await page.goBack();
  await expect(webhook).toBeVisible();
  await webhook.fill('https://hooks.example.com/1');
  // A link, then Forward, then Back: each asks, and staying keeps the address and what was typed.
  for (const move of [() => link(/^Members/).click(), () => page.goForward({ waitUntil: 'commit' }), () => page.goBack({ waitUntil: 'commit' })]) {
    await move();
    await expect(stay).toBeFocused();
    await stay.click();
    await expect(sheet).toHaveCount(0);
    await expect(page).toHaveURL(/tab=settings/);
    await expect(webhook).toHaveValue('https://hooks.example.com/1');
  }
  await expectAccessible(page, 'settings after staying');
  // Back again, and yes: the page that Back leads to, in one step.
  await page.goBack({ waitUntil: 'commit' });
  await sheet.getByRole('button', { name: 'Leave without saving', exact: true }).click();
  await expect(webhook).toHaveCount(0);
  await expect(page).not.toHaveURL(/tab=settings/);
  await expect(sheet).toHaveCount(0);
  done();
});

test('after a save nothing is asked', async ({ page }) => {
  const saved: Record<string, unknown> = {};
  const done = await open(page, PAGES.settings, { repository: saved as never });
  await page.route('**/api/v1/repositories/r1', async (route) => {
    Object.assign(saved, route.request().postDataJSON());
    await route.fulfill({ contentType: 'application/json', body: '{}' });
  });
  const permissions = page.getByRole('region', { name: 'Permissions', exact: true });
  await permissions.getByLabel('Notification webhook', { exact: true }).fill('https://hooks.example.com/1');
  await permissions.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(permissions.getByRole('status')).toHaveText('Saved');
  await page.locator('.app-tabs').getByRole('link', { name: /^Members/ }).click();
  await expect(page).toHaveURL(/tab=members/);
  await expect(page.getByRole('dialog')).toHaveCount(0);
  done();
});

test('removing a member and revoking an invite link each ask first', async ({ page }) => {
  const writes: string[] = [];
  const done = await open(page, PAGES.members);
  await page.route('**/api/v1/repositories/r1/**', async (route) => {
    if (route.request().method() === 'GET') return route.fallback();
    writes.push(`${route.request().method()} ${new URL(route.request().url()).pathname.split('/r1/')[1].split('/')[0]}`);
    await route.fulfill({ contentType: 'application/json', body: '{}' });
  });
  await page.locator('.members').getByRole('button', { name: /^Remove/ }).first().click();
  const remove = page.getByRole('dialog', { name: /^Remove .*\?$/ });
  await remove.getByRole('button', { name: 'Keep the member', exact: true }).click();
  await page.locator('.invites').getByRole('button', { name: /^Revoke/ }).first().click();
  // The question says whose link it is; its role and dates, right under it, tell it from another link of the same people.
  const revoke = page.getByRole('dialog', { name: 'Revoke this link that anyone can use?', exact: true });
  await expect(revoke.locator('h2 + p')).toHaveText(/^member \u2014 also uploads sessions \u00b7 Dec \d+, 2026 \u00b7 expires Dec 2\d, 2027, \d+:00 [AP]M$/);
  await expect(revoke).toContainText('It stops working for everybody who has it.');
  await revoke.getByRole('button', { name: 'Keep the link', exact: true }).click();
  expect(writes).toEqual([]);
  await page.locator('.members').getByRole('button', { name: /^Remove/ }).first().click();
  await remove.getByRole('button', { name: 'Remove', exact: true }).click();
  await expect.poll(() => writes.length).toBe(1);
  await page.locator('.invites').getByRole('button', { name: /^Revoke/ }).first().click();
  await revoke.getByRole('button', { name: 'Revoke', exact: true }).click();
  await expect.poll(() => writes.length).toBe(2);
  done();
});

test('a link that has expired can be revoked but not copied', async ({ page }) => {
  const done = await open(page, PAGES.members);
  const rows = page.locator('.invites').getByRole('listitem');
  const expired = rows.filter({ hasText: 'Expired' });
  await expect(expired).toHaveCount(1);
  await expect(expired.getByRole('button', { name: /^Copy/ })).toHaveCount(0);
  await expired.getByRole('button', { name: /^Revoke/ }).click();
  await expect(page.getByRole('dialog').locator('h2 + p')).toHaveText(/ \u00b7 expired$/);
  await page.getByRole('dialog').getByRole('button', { name: 'Keep the link', exact: true }).click();
  await expect(rows.getByRole('button', { name: /^Copy/ })).toHaveCount(1);
  done();
});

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
  const steps = page.getByRole('main').locator('.ds-steps');
  await expect(steps).toContainText('distrib/install | sh');
  await expect(steps).toContainText('distrib/install.ps1 | iex');
  await expect(steps).toContainText('cxt setup ');
  await page.setViewportSize({ width: 375, height: 812 });
  // Each command stands beside the number and not in its narrow column.
  for (const command of await steps.locator('code').all()) expect((await command.boundingBox())!.width).toBeGreaterThan(150);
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

test('the section list of the settings leads to a section and asks nothing; the search and signing out ask', async ({ page }) => {
  const done = await open(page, PAGES.settings);
  await page.route('**/api/v1/repos/repo/anchored-search**', (route) => route.fulfill({ json: { hits: [] } }));
  const webhook = page.getByLabel('Notification webhook', { exact: true });
  const sheet = page.getByRole('dialog', { name: 'Leave without saving?', exact: true });
  await webhook.fill('https://hooks.example.com/1');
  const list = page.getByRole('navigation', { name: 'On this page', exact: true });
  await expect(list.getByRole('link')).toHaveCount(7);
  await list.getByRole('link', { name: 'Danger zone', exact: true }).click();
  await expect(page.getByRole('region', { name: 'Danger zone', exact: true })).toBeInViewport();
  await expect(sheet).toHaveCount(0);
  await expect(webhook).toHaveValue('https://hooks.example.com/1');
  // Back to where the page was before the link: still the same page, so still no question.
  await page.goBack({ waitUntil: 'commit' });
  await expect(page).toHaveURL(/tab=settings$/);
  await expect(sheet).toHaveCount(0);
  const search = page.getByRole('search').getByRole('searchbox');
  await search.press('Enter');
  await expect(sheet).toHaveCount(0);
  await expect(page).toHaveURL(/tab=settings$/);
  await search.fill('ledger');
  await search.press('Enter');
  await sheet.getByRole('button', { name: 'Stay here', exact: true }).click();
  await expect(webhook).toHaveValue('https://hooks.example.com/1');
  await page.locator('.app-account > button').click();
  await page.getByRole('button', { name: 'Sign out', exact: true }).click();
  await sheet.getByRole('button', { name: 'Stay here', exact: true }).click();
  await expect(webhook).toHaveValue('https://hooks.example.com/1');
  await search.press('Enter');
  await sheet.getByRole('button', { name: 'Leave without saving', exact: true }).click();
  await expect(page).toHaveURL(/tab=sessions.*ledger/);
  done();
});

test('a new invitation link ends after a day unless another time is chosen', async ({ page }) => {
  const asked: unknown[] = [];
  const link = { token: 'new', repository_id: 'r1', role: 'member', created_by: 'u-alex', created_at: '2026-12-22T09:00:00Z', email: '', status: 'pending', expires_at: '2026-12-23T09:00:00Z' };
  await installApiFixture(page, (request) => {
    if (request.method === 'POST' && request.pathname.endsWith('/invites')) { asked.push(request.body); return { body: link }; }
    return repositoryPagesApi(request);
  });
  await page.goto('/acme-labs/checkout-service?tab=members');
  const expiry = page.getByLabel('Invite expiry', { exact: true });
  await expect(expiry).toHaveValue('1');
  await expect(expiry.locator('option')).toHaveText(['Expires in 1 day', 'Expires in 7 days', 'Expires in 30 days', 'Never expires']);
  const make = page.getByRole('button', { name: 'Create invite link', exact: true });
  await make.click();
  await expect.poll(() => asked).toEqual([{ email: '', role: 'member', expires_in_days: 1 }]);
  await expect(make).toBeEnabled();
  await expiry.selectOption('0');
  await make.click();
  await expect.poll(() => asked.at(-1)).toEqual({ email: '', role: 'member', expires_in_days: 0 });
});

test('an address with a section opens the settings there', async ({ page }) => {
  const done = await open(page, `${PAGES.settings}#danger`);
  await expect(page.getByRole('region', { name: 'Danger zone', exact: true })).toBeInViewport();
  done();
});

for (const width of [375, 960, 1280]) {
  test(`the search is in the bar from the first moment at ${width}px, so that nothing moves when it is known what there is`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await installApiFixture(page, (request) => repositoryPagesApi(request));
    const gate = () => { let open = () => {}; return { passed: new Promise<void>((resolve) => { open = resolve; }), open: () => open() }; };
    const list = gate(), clones = gate();
    await page.route(/\/api\/v1\/repositories$/, async (route) => { await list.passed; await route.fallback(); });
    await page.route(/\/api\/v1\/repos\?/, async (route) => { await clones.passed; await route.fallback(); });
    await page.goto(PAGES.settings);
    const search = page.getByRole('search').getByRole('searchbox');
    const height = () => page.locator('.app-bar').evaluate((bar) => bar.getBoundingClientRect().height);
    await expect(search).toBeVisible();
    await search.fill('ledger');
    const before = await height();
    list.open();
    await expect(page.getByRole('heading', { name: 'Repository settings', exact: true })).toBeVisible();
    expect(await height()).toBe(before);
    clones.open();
    await expect(page.getByRole('navigation', { name: 'Repository tabs', exact: true }).getByRole('link', { name: 'Code repositories 1', exact: true })).toBeVisible();
    expect(await height()).toBe(before);
    await expect(search).toHaveValue('ledger');
  });
}

for (const width of [375, 960]) {
  test(`Tab stops on nothing that cannot be seen at ${width}px, and the owner stands in the place of the name`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    const done = await open(page, PAGES.settings);
    const bar = page.locator('.app-bar'), owner = bar.getByRole('link', { name: 'acme-labs', exact: true }), name = bar.getByRole('button', { name: /^checkout-service/ });
    const rest = (await bar.boundingBox())!.height, place = (await name.boundingBox())!;
    expect((await owner.boundingBox())!.width).toBeLessThan(2);
    await page.getByRole('link', { name: 'CXTHub, Home', exact: true }).focus();
    await page.keyboard.press('Tab');
    await expect(owner).toBeFocused();
    const shown = (await owner.boundingBox())!;
    expect(shown.x).toBeLessThanOrEqual(place.x);
    expect(shown.x + shown.width).toBeGreaterThanOrEqual(place.x + place.width);
    expect(shown.height).toBeGreaterThanOrEqual(24);
    expect((await bar.boundingBox())!.height).toBe(rest);
    // The owner covers the name: what is seen in the middle of that place is the link.
    expect(await owner.evaluate((link, at) => document.elementFromPoint(at.x, at.y) === link, { x: place.x + place.width / 2, y: place.y + place.height / 2 })).toBe(true);
    await page.keyboard.press('Tab');
    await expect(name).toBeFocused();
    expect((await owner.boundingBox())!.width).toBeLessThan(2);
    for (let step = 0; step < 30; step += 1) {
      const seen = await page.evaluate(() => {
        const at = document.activeElement!, box = at.getBoundingClientRect();
        return at.matches('a, button') && (box.width < 8 || box.height < 8) ? at.outerHTML.slice(0, 200) : null;
      });
      expect(seen).toBeNull();
      await page.keyboard.press('Tab');
    }
    done();
  });
}
