// The signed-in pages that are not a repository's: each fits every width, names every control, meets contrast in
// light and dark, and works from the keyboard, in both languages.
import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { NOW, spacePagesAnswer } from './space-pages-fixture';
import { en } from '../src/i18n/locales/en';

const enterprise = (tab: string) => `/enterprises/acme-group?tab=${tab}`;
const organization = (tab: string) => `/acme-labs?tab=${tab}`;
const PAGES = {
  account: ['/settings/account', '/settings/organizations', '/settings/enterprises', '/settings/organizations/new', '/settings/repositories/new', '/connect/github', '/alex', '/mina'],
  organization: ['/acme-labs', ...['teams', 'people', 'policies', 'audit', 'storage', 'settings'].map(organization)],
  enterprise: ['/enterprises/acme-group', ...['members', 'policies', 'identity', 'audit', 'settings'].map(enterprise)],
  answers: ['/invite/ci_1', '/invite/ci_done', '/settings/requests/scr_1', '/enterprises/acme-group/join', '/nobody-here'],
};

async function open(page: Page, options: Parameters<typeof spacePagesAnswer>[1] = {}) {
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
  await page.clock.setFixedTime(new Date(NOW));
  return installApiFixture(page, (request) => spacePagesAnswer(request, options));
}

async function settled(page: Page, path: string) {
  await page.goto(path);
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await page.waitForLoadState('networkidle');
}

for (const [group, paths] of Object.entries(PAGES)) {
  test(`the ${group} pages have no axe violations in light and dark`, async ({ page }) => {
    test.slow();
    const errors = capturePageErrors(page);
    const unexpected = await open(page);
    for (const path of paths) {
      await settled(page, path);
      await page.locator('details').evaluateAll((all) => { for (const each of all) (each as HTMLDetailsElement).open = true; });
      for (const colorScheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
        await expectNoAxeViolations(page, `${path} (${colorScheme})`);
      }
    }
    expect(unexpected).toEqual([]);
    expect(errors).toEqual([]);
  });

  for (const locale of ['en', 'ko']) {
    test.describe(`the browser is in ${locale}`, () => {
      test.use({ locale });
      test(`the ${group} pages fit 375, 768 and 1440 px`, async ({ page }) => {
        test.slow();
        await open(page);
        for (const path of paths) {
          await settled(page, path);
          await expect(page.locator('html')).toHaveAttribute('lang', locale);
          for (const width of [375, 768, 1440]) {
            await page.setViewportSize({ width, height: 900 });
            expect(await page.evaluate(() => document.documentElement.scrollWidth), `${path} at ${width}`).toBeLessThanOrEqual(width);
          }
        }
      });
    });
  }
}

test('the empty account, profile and lists say what to do next', async ({ page }) => {
  const errors = capturePageErrors(page);
  await open(page, { empty: true });
  for (const path of ['/settings/account', '/settings/organizations', '/settings/enterprises', '/connect/github', '/alex']) {
    await settled(page, path);
    await expectNoAxeViolations(page, `${path} (empty)`);
  }
  await expect(page.getByRole('link', { name: en.createMenu.repository })).toHaveAttribute('href', '/settings/repositories/new');
  expect(errors).toEqual([]);
});

test('a row asks in place, and the keyboard goes there and back', async ({ page }) => {
  await open(page);
  await settled(page, '/settings/account');
  const revoke = page.getByRole('button', { name: `${en.uploadTokens.revoke} CI: ledger-core`, exact: true });
  await revoke.focus();
  await page.keyboard.press('Enter');
  const box = page.getByRole('group').filter({ hasText: 'CI: ledger-core' });
  await expect(box).toBeVisible();
  // The answer that changes nothing has the focus.
  await expect(box.locator('.ds-btn-1')).toBeFocused();
  await expectNoAxeViolations(page, 'a row that asks');
  await page.keyboard.press('Escape');
  await expect(box).toHaveCount(0);
  await expect(revoke).toBeFocused();
});

test('a shorter retention period is asked about with what it deletes, and nothing is sent on Cancel', async ({ page }) => {
  await open(page);
  const saves: unknown[] = [];
  page.on('request', (request) => { if (request.method() === 'PUT') saves.push(request.postDataJSON()); });
  await settled(page, enterprise('settings'));
  const section = page.getByRole('region', { name: en.enterpriseRetention.title, exact: true });
  await section.getByLabel(en.enterpriseRetention.days).fill('90');
  await section.getByRole('button', { name: en.enterpriseRetention.save, exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('41');
  await dialog.getByRole('button', { name: en.common.cancel, exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(saves).toEqual([]);
  await section.getByRole('button', { name: en.enterpriseRetention.save, exact: true }).click();
  await dialog.getByRole('button', { name: en.enterpriseRetention.save, exact: true }).click();
  await expect.poll(() => saves).toEqual([{ days: 90, revision: 't1', confirm: true }]);
});

test('a new token is shown once, and its heading takes the focus', async ({ page }) => {
  await open(page);
  await settled(page, enterprise('settings'));
  const scim = page.getByRole('region', { name: en.enterpriseSCIM.title, exact: true });
  await scim.getByLabel(en.enterpriseSCIM.tokenName).fill('Entra');
  await scim.getByRole('button', { name: en.enterpriseSCIM.create, exact: true }).click();
  await expect(scim.getByRole('heading', { name: en.enterpriseSCIM.secret })).toBeFocused();
  const token = `cxt_scim_${'4'.repeat(40)}`;
  await expect(scim.getByRole('textbox', { name: en.enterpriseSCIM.secret })).toHaveValue(token);
  await expectNoAxeViolations(page, 'a token shown once');
  await scim.getByRole('button', { name: en.enterpriseSCIM.secretSaved, exact: true }).click();
  await expect(scim.getByRole('textbox', { name: en.enterpriseSCIM.secret })).toHaveCount(0);
});
