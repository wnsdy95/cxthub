// The signed-in pages that are not a repository's: each fits every width, names every control, meets contrast in
// light and dark, and works from the keyboard, in both languages.
import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { NOW, spacePagesAnswer } from './space-pages-fixture';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';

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

for (const locale of ['en', 'ko'] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    for (const signedOut of [true, false]) test(`the organization page fits and passes axe for ${signedOut ? 'a signed-out visitor' : 'someone signed in who is not a member'}`, async ({ page }) => {
      const unexpected = await open(page, { signedOut, outside: true });
      await settled(page, '/acme-labs');
      await expect(page.getByRole('main').getByRole('listitem')).toHaveCount(2);
      for (const width of [375, 768, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        expect(await page.evaluate(() => document.documentElement.scrollWidth), `${width}`).toBeLessThanOrEqual(width);
        for (const colorScheme of ['light', 'dark'] as const) {
          await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
          await expectNoAxeViolations(page, `${width}, ${colorScheme}`);
        }
      }
      expect(unexpected).toEqual([]);
    });
  });
}

test('on a phone the bar of a profile names whose it is', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 800 });
  await open(page);
  await page.goto('/alex');
  const name = page.locator('.app-bar').getByRole('link', { name: 'alex', exact: true });
  await expect(name).toBeVisible();
  expect((await name.boundingBox())!.width).toBeGreaterThan(20);
});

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

for (const [kind, path, name] of [['organization', organization('settings'), 'acme-labs'], ['enterprise', enterprise('settings'), 'acme-group']] as const) {
  test(`deleting an ${kind} on a small phone: the sheet opens at its title, with the focus on Keep it`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width: 375, height: 600 });
    // Seven of each, so that the list is as long as it gets.
    const names = Array.from({ length: 7 }, (_, index) => ({ id: `n${index}`, slug: `a-name-that-is-rather-long-${index}`, name: `n${index}` }));
    await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
    const unexpected = await installApiFixture(page, (request) => {
      if (request.pathname === '/api/v1/organizations/org-acme/repositories' || request.pathname === '/api/v1/enterprises/ent-group/organizations') return { body: names };
      const answer = spacePagesAnswer(request);
      return request.pathname === '/api/v1/organizations/org-acme' && answer ? { body: { ...answer.body as object, can_delete: true } } : answer;
    });
    await settled(page, path);
    await page.getByRole('listitem').filter({ hasText: `Delete this ${kind}` }).getByRole('button', { name: 'Delete', exact: true }).click();
    const sheet = page.getByRole('dialog', { name: `Delete ${name}?` });
    await expect(sheet.getByText('and 2 more')).toBeAttached();
    await expect(sheet.getByRole('button', { name: 'Keep it', exact: true })).toBeFocused();
    expect(await sheet.evaluate((el) => el.scrollHeight > el.clientHeight), 'taller than the screen').toBe(true);
    await page.screenshot({ path: testInfo.outputPath(`delete-${kind}-600.png`) });
    await expect(sheet.getByRole('heading', { name: `Delete ${name}?` })).toBeInViewport({ ratio: 1 });
    await expectNoAxeViolations(page, `the sheet that deletes an ${kind}`);
    await sheet.getByRole('button', { name: 'I agree' }).scrollIntoViewIfNeeded();
    await page.screenshot({ path: testInfo.outputPath(`delete-${kind}-600-end.png`) });
    expect(unexpected).toEqual([]);
  });
}

test('the settings name the plan and lead to its place on the billing page, which says why nothing can be cancelled', async ({ page }) => {
  const unexpected = await open(page);
  for (const [path, reason, anchor] of [
    [enterprise('settings'), en.billing.grantHow, 'billing-space-enterprise-ent-group'],
    [organization('settings'), `${en.billing.coveredBy_enterprise} ${en.billing.coveredHow}`, 'billing-space-namespace-ns-acme'],
  ] as const) {
    await settled(page, path);
    const plan = page.getByRole('region', { name: en.billing.planTitle, exact: true });
    await expect(plan).toContainText('Enterprise');
    await expect(plan.getByText(en.billing.status_ACTIVE, { exact: true })).toBeVisible();
    await expect(plan.getByText(reason)).toBeVisible();
    await expect(plan.getByRole('button')).toHaveCount(0);
    await plan.getByRole('link', { name: en.billing.planOpen }).click();
    await expect(page).toHaveURL(new RegExp(`/settings/billing#${anchor}$`));
    const card = page.locator('section.bill-space', { has: page.locator(`#${anchor}`) });
    await expect(card.getByText(reason)).toBeVisible();
    await expect(card.getByText(en.billing.status_ACTIVE, { exact: true })).toBeVisible();
    await expect(card.getByRole('button')).toHaveCount(0);
    await expect(page.locator(`#${anchor}`)).toBeInViewport();
  }
  expect(unexpected).toEqual([]);
});

test('who does not run the space sees no plan in its settings', async ({ page }) => {
  const asked: string[] = [];
  page.on('request', (request) => { if (request.url().includes('/api/v1/billing')) asked.push(request.url()); });
  await open(page, { role: 'member' });
  for (const path of [enterprise('settings'), organization('settings')]) {
    await settled(page, path);
    await expect(page.getByRole('region', { name: en.billing.planTitle, exact: true })).toHaveCount(0);
  }
  expect(asked).toEqual([]);
});

test('a shorter retention period is asked about with what it deletes, and nothing is sent when the content is kept', async ({ page }) => {
  await open(page);
  const saves: unknown[] = [];
  page.on('request', (request) => { if (request.method() === 'PUT') saves.push(request.postDataJSON()); });
  await settled(page, enterprise('settings'));
  const section = page.getByRole('region', { name: en.enterpriseRetention.title, exact: true });
  await section.getByLabel(en.enterpriseRetention.days).fill('90');
  await section.getByRole('button', { name: en.enterpriseRetention.save, exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('41');
  await dialog.getByRole('button', { name: en.enterpriseRetention.confirmKeep, exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(saves).toEqual([]);
  await section.getByRole('button', { name: en.enterpriseRetention.save, exact: true }).click();
  await dialog.getByRole('button', { name: en.enterpriseRetention.save, exact: true }).click();
  await expect.poll(() => saves).toEqual([{ days: 90, revision: 't1', confirm: true }]);
});

test('what only the other end needs is closed under the text for everybody, and fits a phone when opened', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await open(page);
  for (const [tab, title, detail] of [
    ['settings', en.enterpriseSCIM.details, en.enterpriseSCIM.detailsKept],
    ['settings', en.enterpriseAuditSink.details, en.enterpriseAuditSink.detailsSignature],
    ['identity', en.enterpriseSAML.details, en.enterpriseSAML.detailsProvider],
  ] as const) {
    await settled(page, enterprise(tab));
    if (tab === 'identity') await page.getByText(en.enterpriseSAML.configure, { exact: true }).click();
    await expect(page.getByText(detail, { exact: true })).toBeHidden();
    await page.getByText(title, { exact: true }).click();
    await expect(page.getByText(detail, { exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth), title).toBeLessThanOrEqual(375);
  }
});

for (const [locale, words] of [['en', en], ['ko', ko]] as const) {
  test.describe(`the head of a page on a phone, in ${locale}`, () => {
    test.use({ locale, viewport: { width: 375, height: 812 } });

    test('the account pages are listed beside the page; in a narrow window the account menu leads to them', async ({ page }) => {
      await open(page);
      await settled(page, '/settings/account');
      const list = page.getByRole('navigation', { name: words.accountNav.navigation, exact: true });
      const button = page.getByRole('button', { name: new RegExp(`, ${words.accountNav.menu}$`) });
      const menu = page.getByRole('navigation', { name: words.accountNav.menu, exact: true });
      await expect(list).toHaveCount(0);
      const names = [words.accountNav.profile, words.accountNav.organizations, words.accountNav.enterprises, words.github.title, words.billing.title, words.settings.account, words.deletions.title];
      // The title comes at once under the bar.
      expect((await page.getByRole('heading', { level: 1 }).boundingBox())!.y).toBeLessThan(220);
      await button.click();
      await expect(menu.getByRole('link')).toHaveText(names);
      // No other list stands here, so the menu says which page is open.
      await expect(menu.locator('[aria-current="page"]')).toHaveText(words.settings.account);
      await menu.getByRole('link', { name: words.github.title, exact: true }).click();
      await expect(page).toHaveURL(/\/connect\/github$/);
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.github.title);
      await expect(menu).toHaveCount(0);
      await expect(button).toBeFocused();
      await button.click();
      await expect(menu.locator('[aria-current="page"]')).toHaveText(words.github.title);
      await page.keyboard.press('Escape');
      await page.goBack();
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.settings.account);
      await page.setViewportSize({ width: 961, height: 900 });
      await expect(list.getByRole('link')).toHaveText(names);
      await expect(list.locator('[aria-current="page"]')).toHaveText(words.settings.account);
      // The connections with GitHub have an address of another kind, and the list and the focus stay all the same.
      const github = list.getByRole('link', { name: words.github.title, exact: true });
      await github.click();
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.github.title);
      await expect(github).toBeFocused();
      const billing = list.getByRole('link', { name: words.billing.title, exact: true });
      await billing.click();
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.billing.title);
      await expect(billing).toBeFocused();
      await page.setViewportSize({ width: 960, height: 900 });
      await expect(list).toHaveCount(0);
    });

    test('an organization shows its whole head on the first tab and one line on the others', async ({ page }) => {
      await open(page);
      await settled(page, '/acme-labs');
      const head = page.getByRole('complementary', { name: 'Acme Labs', exact: true });
      await expect(head.getByText('acme-labs', { exact: true })).toBeVisible();
      await page.getByRole('link', { name: words.teams.title, exact: true }).click();
      await expect(page.getByRole('link', { name: words.teams.title, exact: true })).toBeFocused();
      await expect(head.getByRole('heading', { level: 1 })).toHaveText('Acme Labs');
      await expect(head.getByText('acme-labs', { exact: true })).toBeHidden();
      await expect(head.getByText(words.accountRoles.owner, { exact: true })).toBeVisible();
      expect((await head.boundingBox())!.height).toBeLessThan(60);
      await page.setViewportSize({ width: 1440, height: 900 });
      await expect(head.getByText('acme-labs', { exact: true })).toBeVisible();
      await expect(head.getByText(words.accountRoles.owner, { exact: true })).toBeHidden();
    });

    test('the first section begins above 300 px on every page but the first tab', async ({ page }) => {
      await open(page);
      for (const path of ['/settings/account', '/connect/github', '/acme-labs?tab=people', '/acme-labs?tab=settings', enterprise('settings')]) {
        await settled(page, path);
        expect((await page.locator('main section').first().boundingBox())!.y, path).toBeLessThan(300);
      }
    });
  });
}

for (const [locale, role, words] of [['en', 'owner', en], ['ko', ko.accountRoles.owner, ko]] as const) {
  test.describe(`what a deactivated person still holds, in ${locale}`, () => {
    test.use({ locale });
    test('names the role in the language of the page', async ({ page }) => {
      await open(page);
      await settled(page, enterprise('settings'));
      await expect(page.getByText(words.enterpriseSCIM.remaining_organization.replace('{role}', role).replace('{name}', 'acme-labs'), { exact: true })).toBeVisible();
    });
  });
}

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

test('cancelling an invitation asks, says when the person was faster, and leaves no line about a link that is gone', async ({ page }) => {
  const invite = { id: 'ci_7', kind: 'organization', space_id: 'x', space_name: 'Acme', space_path: '/acme-labs', email: 'mina@example.test', role: 'member', created_at: '2031-01-01T00:00:00Z', expires_at: '2031-01-08T00:00:00Z', email_enabled: true, email_status: 'attention' };
  let status = 'pending';
  const answers: number[] = [];
  await installApiFixture(page, (request) => spacePagesAnswer(request));
  await page.route('**/api/v1/organizations/*/invitations', (route) => route.fulfill({ json: [{ ...invite, status }] }));
  await page.route('**/api/v1/invitations/ci_7/revoke', (route) => {
    // The person accepted a moment before; the second time nobody did.
    const first = answers.length === 0;
    status = first ? 'accepted' : 'revoked';
    answers.push(first ? 409 : 200);
    return first ? route.fulfill({ status: 409, json: { error: 'invitation conflict' } }) : route.fulfill({ json: { ...invite, status } });
  });
  await page.goto('/acme-labs?tab=people');
  const list = page.locator('section[aria-labelledby$="-invitations"]');
  await expect(list.locator('.invitation-email-status')).toHaveText('Email could not be sent. Copy the link instead.');
  const cancel = list.getByRole('button', { name: /^Cancel invitation/ });
  const sheet = page.getByRole('dialog', { name: 'Cancel the invitation of mina@example.test?', exact: true });
  await cancel.click();
  await sheet.getByRole('button', { name: 'Keep the invitation', exact: true }).click();
  expect(answers).toEqual([]);
  await cancel.click();
  await sheet.getByRole('button', { name: 'Cancel invitation', exact: true }).click();
  await expect(list.getByRole('alert')).toContainText('mina@example.test has already joined.');
  await expect(list.locator('.ds-rows')).toContainText('Accepted');
  await expect(list.locator('.invitation-email-status')).toHaveCount(0);
  status = 'pending';
  await page.reload();
  await cancel.click();
  await sheet.getByRole('button', { name: 'Cancel invitation', exact: true }).click();
  await expect(list.locator('.ds-rows')).toContainText('Cancelled');
  await expect(list.locator('.invitation-email-status')).toHaveCount(0);
  await expect(list.getByRole('alert')).toHaveCount(0);
});

test('a tab of an organization or an enterprise asks before it drops what was typed', async ({ page }) => {
  await open(page);
  for (const [path, other, field] of [[organization('settings'), 'Members', en.organization.displayName], [enterprise('settings'), 'Shared policies', en.enterprise.name]] as const) {
    await settled(page, path);
    const name = page.getByRole('main').getByLabel(field, { exact: true });
    await name.fill('Another name');
    await page.getByRole('link', { name: other, exact: true }).click();
    const sheet = page.getByRole('dialog', { name: 'Leave without saving?', exact: true });
    await sheet.getByRole('button', { name: 'Stay here', exact: true }).click();
    await expect(page).toHaveURL(/tab=settings/);
    await expect(name).toHaveValue('Another name');
    await page.getByRole('link', { name: other, exact: true }).click();
    await sheet.getByRole('button', { name: 'Leave without saving', exact: true }).click();
    await expect(page).not.toHaveURL(/tab=settings/);
    await expect(sheet).toHaveCount(0);
  }
});

test('a group is mapped only after the page has said who gets access', async ({ page }) => {
  const sent: unknown[] = [];
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => {
    if (request.method === 'POST' && request.pathname.endsWith('/groups/g2/mappings')) { sent.push(request.body); return { body: { id: 'gm9' } }; }
    return spacePagesAnswer(request);
  });
  await settled(page, enterprise('settings'));
  const groups = page.getByRole('form', { name: en.enterpriseGroups.mapTitle, exact: true });
  await page.getByText(en.enterpriseGroups.mapTitle, { exact: true }).click();
  await groups.getByLabel(en.enterpriseGroups.group, { exact: true }).selectOption('g2');
  // Only the organization this person owns is offered.
  await expect(groups.getByLabel(en.enterpriseGroups.organization, { exact: true }).locator('option')).toHaveCount(2);
  await groups.getByLabel(en.enterpriseGroups.organization, { exact: true }).selectOption('org-acme');
  await groups.getByLabel(en.enterpriseGroups.teamField, { exact: true }).selectOption('team-2');
  await groups.getByRole('button', { name: en.enterpriseGroups.preview, exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('12 become members now; 3 already are.');
  await expectNoAxeViolations(page, 'mapping a group');
  expect(sent).toEqual([]);
  await dialog.getByRole('button', { name: en.enterpriseGroups.map, exact: true }).click();
  await expect.poll(() => sent).toEqual([{ organization_id: 'org-acme', team_id: 'team-2' }]);
});

test('an undo goes on by itself, shows how far it is, and can go on after a reload', async ({ page }) => {
  let left = 300;
  let hold = true;
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => {
    const answer = spacePagesAnswer(request);
    if (request.method !== 'GET' || !request.pathname.endsWith('/ent-group/groups') || left === 300) return answer;
    const body = structuredClone(answer!.body) as { changes: object[] };
    Object.assign(body.changes[0], { undo_started_at: NOW, undo_total: 300, undo_left: left, ...(left === 0 ? { undone_at: NOW } : {}) });
    return { body };
  });
  await page.route('**/group-changes/gc1/restore', async (route) => {
    // The second request is still running when the page is reloaded.
    if (hold && left === 200) return;
    left -= 100;
    await route.fulfill({ json: { organizations: 60, teams: 40, already: 0, deactivated: 0, gone: 0, not_owned: 0, total: 300, left, more: left > 0 } });
  });
  await settled(page, enterprise('settings'));
  const row = page.getByRole('region', { name: en.enterpriseGroups.title, exact: true }).getByRole('listitem').filter({ hasText: 'Who lost it: 41.' });
  await row.getByRole('button', { name: new RegExp(`^${en.enterpriseGroups.undo}`) }).click();
  await expect(row.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '100');
  await expect(row.getByRole('button')).toBeDisabled();
  await expectNoAxeViolations(page, 'an undo under way');
  await page.reload();
  hold = false;
  await expect(row.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '100');
  await expect(row.getByText(en.enterpriseGroups.stopped)).toBeVisible();
  await row.getByRole('button', { name: new RegExp(`^${en.enterpriseGroups.goOn}`) }).click();
  await expect(row.getByText(en.enterpriseGroups.undone, { exact: true })).toBeVisible();
  await expect(row.getByRole('status')).toContainText('120 organization and 80 team memberships');
  await expect(row.getByRole('button')).toHaveCount(0);
});

/** The enterprise's settings with another answer about its groups. */
async function openGroups(page: Page, change: (body: Record<string, unknown>) => object, { role, owns = true }: { role?: 'admin'; owns?: boolean } = {}) {
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => {
    const answer = spacePagesAnswer(request);
    if (request.method !== 'GET' || !answer) return answer;
    if (request.pathname.endsWith('/ent-group/groups')) return { body: change(structuredClone(answer.body) as Record<string, unknown>) };
    if (!owns && request.pathname === '/api/v1/organizations') return { body: (answer.body as object[]).map((organization) => ({ ...organization, effective_role: 'member' })) };
    if (role && request.pathname.endsWith('/ent-group/members')) return { body: (answer.body as { user_id: string }[]).map((member) => (member.user_id === 'alex' ? { ...member, role } : member)) };
    return answer;
  });
  return page.getByRole('region', { name: en.enterpriseGroups.title, exact: true });
}

test('the link of the e-mail about lost access leads to the changes, however late the rest of the page loads', async ({ page }) => {
  await openGroups(page, (body) => body);
  let release = () => {};
  const held = new Promise<void>((resolve) => { release = resolve; });
  await page.route('**/ent-group/retention', async (route) => { await held; await route.fallback(); });
  await page.goto(`${enterprise('settings')}#group-changes`);
  const changes = page.getByRole('group', { name: en.enterpriseGroups.changes, exact: true });
  // The heading takes the focus, without a frame that would look like an error.
  const heading = changes.getByRole('heading', { name: en.enterpriseGroups.changes, exact: true });
  await expect(heading).toBeFocused();
  await expect(heading).toHaveCSS('outline-style', 'none');
  const top = async () => (await changes.boundingBox())!.y;
  await expect.poll(top).toBeLessThan(200);
  release();
  await expect(page.getByText('mobile-app-with-a-long-repository-name-that-wraps').first()).toBeAttached();
  await page.waitForLoadState('networkidle');
  await expect.poll(top).toBeLessThan(200);
  expect(await top()).toBeGreaterThanOrEqual(0);
  await expect(changes.getByRole('button', { name: new RegExp(`^${en.enterpriseGroups.undo}`) })).toBeInViewport();
});

test('an admin sees what groups do, and who can change it', async ({ page }) => {
  const groups = await openGroups(page, (body) => body, { role: 'admin' });
  await settled(page, enterprise('settings'));
  await expect(groups.getByText(en.enterpriseGroups.ownerOnly)).toBeVisible();
  await expect(groups.getByRole('listitem').first()).toBeVisible();
  await expect(groups.getByRole('button')).toHaveCount(0);
  await expect(groups.getByRole('combobox')).toHaveCount(0);
  await expect(groups.getByText(/can change this/)).toHaveCount(0);
});

test('an owner of the enterprise is told in each row whose organization it is, and what is missing', async ({ page }) => {
  const others = (name: string) => en.enterpriseGroups.otherOwner.replace('{organization}', name);
  const groups = await openGroups(page, (body) => body);
  await settled(page, enterprise('settings'));
  // One of the two organizations is the reader's: only the rows of the other one say who can change them.
  await expect(groups.getByText(others('\ud604\uc7a5 \uae30\ub85d \uc5f0\uad6c\uc18c'))).toHaveCount(2);
  await expect(groups.getByText(others('Acme Labs'))).toHaveCount(0);
  await expect(groups.getByRole('button', { name: new RegExp(`^${en.enterpriseGroups.unmap}`) })).toHaveCount(2);
});

test('an owner of the enterprise who owns none of its organizations sees everything and changes nothing', async ({ page }) => {
  const groups = await openGroups(page, (body) => body, { owns: false });
  await settled(page, enterprise('settings'));
  await expect(groups.getByText(en.enterpriseGroups.ownNone)).toBeVisible();
  await expect(groups.getByText(/can change this/)).toHaveCount(5);
  await expect(groups.getByRole('button')).toHaveCount(0);
  await expect(groups.getByRole('combobox')).toHaveCount(0);
  await expectNoAxeViolations(page, 'groups, owner of no organization');
});

test('an undo says how many it skipped and how many another owner must restore', async ({ page }) => {
  const groups = await openGroups(page, (body) => body);
  await page.route('**/group-changes/gc1/restore', (route) => route.fulfill({ json: { organizations: 30, teams: 5, already: 3, deactivated: 2, gone: 1, not_owned: 7, total: 48, left: 0, more: false } }));
  await settled(page, enterprise('settings'));
  const row = groups.getByRole('listitem').filter({ hasText: 'Who lost it: 41.' });
  await row.getByRole('button', { name: new RegExp(`^${en.enterpriseGroups.undo}`) }).click();
  await expect(row.getByRole('status')).toHaveText([en.enterpriseGroups.restored.replace('{organizations}', '30').replace('{teams}', '5'), en.enterpriseGroups.skipped.replace('{count}', '6'), en.enterpriseGroups.notOwned.replace('{count}', '7')].join(' '));
});

test('without groups the page says where they come from', async ({ page }) => {
  const groups = await openGroups(page, (body) => ({ ...body, groups: [], changes: [], stays: [] }));
  await settled(page, enterprise('settings'));
  await expect(groups.getByText(en.enterpriseGroups.noGroups)).toBeVisible();
  await expect(groups.getByText(en.enterpriseGroups.noChanges)).toBeVisible();
  await expect(groups.getByRole('form', { name: en.enterpriseGroups.mapTitle, exact: true })).toHaveCount(0);
});

test('an undo that fails part way says so and goes on when asked', async ({ page }) => {
  let calls = 0;
  const groups = await openGroups(page, (body) => {
    const changes = body.changes as object[];
    if (calls > 0) Object.assign(changes[0], { undo_started_at: NOW, undo_total: 300, undo_left: calls > 2 ? 0 : 200, ...(calls > 2 ? { undone_at: NOW } : {}) });
    return body;
  });
  await page.route('**/group-changes/gc1/restore', async (route) => {
    calls += 1;
    if (calls === 2) return route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'internal error' } } });
    await route.fulfill({ json: { organizations: 100, teams: 0, already: 0, deactivated: 0, gone: 0, not_owned: 0, total: 300, left: calls === 1 ? 200 : 0, more: calls === 1 } });
  });
  await settled(page, enterprise('settings'));
  const row = groups.getByRole('listitem').filter({ hasText: 'Who lost it: 41.' });
  await row.getByRole('button', { name: new RegExp(`^${en.enterpriseGroups.undo}`) }).click();
  await expect(row.getByRole('alert')).toBeVisible();
  await expect(row.getByText(en.enterpriseGroups.stopped)).toBeVisible();
  await row.getByRole('button', { name: new RegExp(`^${en.enterpriseGroups.goOn}`) }).click();
  await expect(row.getByText(en.enterpriseGroups.undone, { exact: true })).toBeVisible();
  await expect(row.getByRole('alert')).toHaveCount(0);
});

test('an enterprise page asks before it takes something away, and before typed networks are dropped', async ({ page }) => {
  const writes: string[] = [];
  await open(page);
  page.on('request', (request) => { if (request.method() !== 'GET' && request.url().includes('/api/v1/')) writes.push(request.url()); });
  const asks = async (button: string | RegExp, question: RegExp, keep: string) => {
    await page.getByRole('main').getByRole('button', { name: button }).first().click();
    const sheet = page.getByRole('dialog', { name: question });
    await sheet.getByRole('button', { name: keep, exact: true }).click();
    await expect(sheet).toHaveCount(0);
  };
  await settled(page, enterprise('members'));
  await asks(/^Remove Mina/, /^Remove .* from this enterprise\?$/, 'Keep the member');
  await settled(page, enterprise('identity'));
  await asks('Disable identity connection', /^Disable this identity connection\?$/, 'Keep the connection');
  // The same button stands under OpenID Connect and under SAML: the question says which connection it is about.
  for (const [title, issuer] of [[en.enterpriseIdentity.title, 'https://id.acme.example/oauth2/default'], [en.enterpriseSAML.title, 'https://id.acme.example/saml']]) {
    await page.getByRole('region', { name: title, exact: true }).getByRole('button', { name: 'Disable identity connection', exact: true }).click();
    const question = page.getByRole('dialog', { name: 'Disable this identity connection?', exact: true });
    await expect(question.locator('.ds-sheet-head + p')).toHaveText(`${title} \u00b7 ${issuer}`);
    await question.getByRole('button', { name: 'Keep the connection', exact: true }).click();
  }
  await settled(page, enterprise('settings'));
  await asks('Release domain claim', /^Release acme\.example\?$/, 'Keep the domain');
  const networks = page.getByRole('region', { name: en.enterpriseIPAllowlist.title, exact: true }).getByRole('textbox');
  await networks.fill('203.0.113.0/24 Office');
  await page.getByRole('link', { name: 'Shared policies', exact: true }).click();
  await page.getByRole('dialog', { name: 'Leave without saving?', exact: true }).getByRole('button', { name: 'Stay here', exact: true }).click();
  await expect(networks).toHaveValue('203.0.113.0/24 Office');
  await settled(page, organization('teams'));
  await asks(/^Remove /, /^Remove .* from this team\?$/, 'Keep in the team');
  // A row that asks in place names what stays too.
  const inPlace = async (path: string, button: RegExp, keep: string) => {
    await settled(page, path);
    const opener = page.getByRole('main').getByRole('button', { name: button }).first();
    await opener.click();
    const box = page.locator('.ds-box', { has: page.getByRole('button', { name: keep, exact: true }) });
    await expect(box).toBeVisible();
    await box.getByRole('button', { name: keep, exact: true }).click();
    await expect(box).toHaveCount(0);
  };
  await inPlace(organization('people'), /^Remove Mina/, 'Keep the member');
  await inPlace(enterprise('settings'), /^Remove @sam/, 'Decide later');
  await inPlace('/settings/account', /^Disconnect application Coding assistant$/, 'Keep it connected');
  expect(writes).toEqual([]);
});

for (const sso of ['on', 'off', 'unknown'] as const) {
  test(`with Require SSO ${sso}, a question says whether everybody loses access`, async ({ page }) => {
    const writes: string[] = [];
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.clock.setFixedTime(new Date(NOW));
    await installApiFixture(page, (request) => {
      const answer = spacePagesAnswer(request);
      if (request.method !== 'GET') { writes.push(request.pathname); return answer ?? { status: 409, body: { error: { code: 'conflict', message: 'conflict' } } }; }
      const body = answer?.body as Record<string, object> | undefined;
      if (request.pathname.endsWith('/access-policy')) return sso === 'unknown' ? { status: 503, body: { error: { code: 'unavailable', message: 'off' } } } : { body: { ...body, policy: { ...body!.policy, require_sso: sso === 'on' } } };
      // A key that was changed and tried, so that the previous one can be retired.
      if (request.pathname.endsWith('/saml')) return { body: { ...body, connection: { ...body!.connection, rotation: { id: 'rot', state: 'active', certificate: 'y', created_at: NOW, verified_at: NOW } } } };
      if (request.pathname.endsWith('/credential-assessment')) return { body: { state: 'verified', protocol: 'oidc', authenticated_at: NOW, verified_until: new Date(Date.parse(NOW) + 3_600_000).toISOString() } };
      return answer;
    });
    const loses = /While Require SSO is on, everybody who (?:has verified|verified with .*), you included, loses access/;
    const asks = async (part: string, button: string, question: string, more?: RegExp) => {
      await page.getByRole('region', { name: part, exact: true }).getByRole('button', { name: button, exact: true }).first().click();
      const sheet = page.getByRole('dialog', { name: question, exact: true });
      await expect(sheet).toBeVisible();
      if (more) await expect(sheet).toContainText(more);
      else if (sso === 'off') await expect(sheet).not.toContainText(loses);
      else await expect(sheet).toContainText(loses);
      // "Cancel" beside "Cancel preparation" could be misread; and what cannot be undone names what stays.
      const keeps: Record<string, string> = { 'Make everybody verify again?': 'Change nothing', 'Retire the previous key?': 'Keep the previous key', 'Revoke the recovery code?': 'Keep the code', 'Disable this identity connection?': 'Keep the connection', 'Release acme.example?': 'Keep the domain' };
      await sheet.getByRole('button', { name: keeps[question] ?? 'Cancel', exact: true }).click();
      await expect(sheet).toHaveCount(0);
    };
    await settled(page, enterprise('identity'));
    if (sso === 'unknown') await expect(page.getByRole('region', { name: en.enterpriseAccess.title, exact: true }).getByRole('alert')).toBeVisible({ timeout: 15_000 });
    await asks(en.enterpriseIdentity.title, 'Disable identity connection', 'Disable this identity connection?');
    await asks(en.enterpriseSAML.title, 'Disable identity connection', 'Disable this identity connection?');
    await asks(en.enterpriseSAML.title, 'Retire previous key', 'Retire the previous key?');
    if (sso !== 'off') {
      const again = 'Make everybody verify again?';
      await asks(en.enterpriseSAML.title, 'Restore previous certificate', again);
      const oidc = page.getByRole('region', { name: en.enterpriseIdentity.title, exact: true });
      await oidc.getByText('Configure OpenID Connect', { exact: true }).click();
      await oidc.getByLabel('Client secret', { exact: true }).fill('synthetic-browser-secret');
      await asks(en.enterpriseIdentity.title, 'Save identity connection', again);
      const saml = page.getByRole('region', { name: en.enterpriseSAML.title, exact: true });
      await saml.getByText('Configure SAML', { exact: true }).click();
      await saml.getByLabel(en.enterpriseSAML.metadata, { exact: true }).fill('<synthetic/>');
      await asks(en.enterpriseSAML.title, 'Save identity connection', again);
      const approvals = page.getByRole('region', { name: en.credentialAssurance.title, exact: true });
      await approvals.getByText('Maximum approval duration', { exact: true }).click();
      const saves = approvals.getByRole('button', { name: en.credentialAssurance.save, exact: true });
      await expect(saves).toBeDisabled(); // nothing has changed
      await approvals.getByLabel('Hours', { exact: true }).fill('4');
      await asks(en.credentialAssurance.title, en.credentialAssurance.save, again);
      // What was typed has been seen; it is left behind.
      await page.reload();
      await page.waitForLoadState('networkidle');
    }
    await asks(en.ownerRecovery.title, en.ownerRecovery.revoke, 'Revoke the recovery code?',
      { on: /the last saved code of an owner/, off: /You can prepare a new one/, unknown: /no other owner has a saved code/ }[sso]);
    await settled(page, enterprise('settings'));
    await asks(en.enterpriseDomains.title, 'Release domain claim', 'Release acme.example?');
    if (sso !== 'off') {
      await asks(en.enterpriseDomains.title, 'Generate new challenge', 'Generate a new challenge for acme.example?');
      await asks(en.enterpriseDomains.title, 'Verify DNS record', 'Verify the DNS record of acme.example again?');
    }
    expect(writes).toEqual([]);
    // Nobody has verified with a domain that no connection uses, so nothing is asked.
    const unused = page.getByRole('region', { name: en.enterpriseDomains.title, exact: true }).getByRole('article').filter({ hasText: 'field.example' });
    await unused.getByRole('button', { name: 'Generate new challenge', exact: true }).click();
    await expect.poll(() => writes).toHaveLength(1);
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });
}

test('with Require SSO on, preparing a signing certificate and cancelling that ask nothing, and activating it does', async ({ page }) => {
  const actions: string[] = [];
  let prepared = false;
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => {
    const answer = spacePagesAnswer(request);
    const body = answer?.body as Record<string, object> | undefined;
    if (request.pathname.endsWith('/access-policy')) return { body: { ...body, policy: { ...body!.policy, require_sso: true } } };
    if (request.pathname.endsWith('/saml/signing')) {
      const { action } = request.body as { action: string };
      actions.push(action);
      prepared = action === 'prepare';
      return { body: {} };
    }
    if (request.pathname.endsWith('/saml')) return { body: { ...body, connection: { ...body!.connection, rotation: prepared ? { id: 'rot', state: 'prepared', certificate: 'y', created_at: NOW } : undefined } } };
    return answer;
  });
  await settled(page, enterprise('identity'));
  const signing = page.getByRole('region', { name: en.enterpriseSAML.signing, exact: true });
  await signing.getByRole('button', { name: en.enterpriseSAML.prepare, exact: true }).click();
  await signing.getByRole('checkbox', { name: en.enterpriseSAML.confirmTrust }).check();
  await signing.getByRole('button', { name: en.enterpriseSAML.activate, exact: true }).click();
  const sheet = page.getByRole('dialog', { name: 'Make everybody verify again?', exact: true });
  await sheet.getByRole('button', { name: 'Change nothing', exact: true }).click();
  await expect(sheet).toHaveCount(0);
  expect(actions).toEqual(['prepare']);
  await signing.getByRole('button', { name: en.enterpriseSAML.cancel, exact: true }).click();
  await expect(signing.getByRole('button', { name: en.enterpriseSAML.prepare, exact: true })).toBeVisible();
  expect(actions).toEqual(['prepare', 'cancel']);
  await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('the only owner of an enterprise keeps the role and the place, and the row says why', async ({ page }) => {
  const errors = capturePageErrors(page);
  const unexpected = await open(page);
  await settled(page, enterprise('members'));
  const reason = 'An enterprise must always keep at least one owner.';
  const row = page.getByRole('listitem').filter({ hasText: reason });
  await expect(row).toHaveCount(1);
  const role = row.getByRole('combobox').first();
  await expect(role).toHaveValue('owner');
  await expect(role).toBeDisabled();
  await expect(role).toHaveAccessibleDescription(reason);
  await expect(row.getByRole('button', { name: /^Remove/ })).toBeDisabled();
  await expect(page.getByRole('listitem').filter({ hasText: 'Mina' }).getByRole('button', { name: /^Remove/ }).first()).toBeEnabled();
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('the settings of an account and of an enterprise begin with a list of the sections that are there', async ({ page }) => {
  const errors = capturePageErrors(page);
  const unexpected = await open(page);
  for (const path of ['/settings/account', enterprise('settings')]) {
    await settled(page, path);
    const links = page.getByRole('navigation', { name: 'On this page', exact: true }).getByRole('link');
    const listed = await links.allTextContents();
    expect(await page.locator('main .ds-sec-2 > header > h2').allTextContents(), path).toEqual(listed);
    await links.last().click();
    await expect(page.getByRole('region', { name: listed.at(-1)!, exact: true })).toBeInViewport();
  }
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a failed delivery of the audit log is told in a sentence, without the code of the server', async ({ page }) => {
  await open(page);
  await settled(page, enterprise('settings'));
  const delivery = page.getByRole('region', { name: 'Audit log delivery', exact: true });
  await expect(delivery).toContainText('The last attempt failed. The endpoint answered with HTTP 401.');
  await expect(delivery).toContainText('214 events waiting');
  await expect(delivery).not.toContainText('http_error');
});

test('the audit logs say what happened in words, not in the names of the server', async ({ page }) => {
  await open(page);
  for (const [path, last] of [[enterprise('audit'), 'Lost membership through SCIM'], [organization('audit'), 'Sent a session']]) {
    await settled(page, path);
    await expect(page.getByRole('main')).toContainText('Deleted a repository');
    await expect(page.getByRole('main')).toContainText(last);
    await expect(page.getByRole('main')).not.toContainText(/(repository|enterprise|organization|anchored_session)\.[a-z]/);
  }
});

test('a GitHub team is mapped only after the page has said how many it adds', async ({ page }) => {
  const sent: unknown[] = [];
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => {
    if (request.method === 'POST' && request.pathname.endsWith('/github-teams/mapping-preview')) return { body: { joining: 5, members: 1, waiting: 3, losing: 0, losing_team: 0, teams_by_hand: 0 } };
    if (request.method === 'POST' && request.pathname.endsWith('/github-teams/mappings')) { sent.push(request.body); return { body: { id: 'gm9' } }; }
    return spacePagesAnswer(request);
  });
  await settled(page, enterprise('settings'));
  const form = page.getByRole('form', { name: en.enterpriseGroups.githubTitle, exact: true });
  // Something is mapped already, so the forms are folded away.
  await expect(form).toBeHidden();
  await page.getByText(en.enterpriseGroups.githubTitle, { exact: true }).click();
  // The one connected organization this person owns is chosen already.
  await expect(form.getByLabel(en.enterpriseGroups.organization, { exact: true })).toHaveValue('org-acme');
  await form.getByLabel(en.enterpriseGroups.githubTeam, { exact: true }).selectOption('8');
  await form.getByLabel(en.enterpriseGroups.teamField, { exact: true }).selectOption('team-2');
  await form.getByRole('button', { name: en.enterpriseGroups.preview, exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('5 become members now; 1 already are.');
  await expect(dialog).toContainText('3 people in the team are not added');
  expect(sent).toEqual([]);
  await dialog.getByRole('button', { name: en.enterpriseGroups.githubMap, exact: true }).click();
  await expect.poll(() => sent).toEqual([{ organization_id: 'org-acme', github_team_id: 8, team_id: 'team-2' }]);
});

test('GitHub teams that cannot be read say why and when the access ends', async ({ page }) => {
  const lost = { organization_id: 'org-acme', read_at: '2026-12-20T09:00:00Z', lost_at: '2026-12-20T09:05:00Z', lost_reason: 'removed' };
  let source: object = lost;
  const groups = await openGroups(page, (body) => ({ ...body, sources: [source] }));
  await settled(page, enterprise('settings'));
  const note = groups.getByRole('status').filter({ hasText: 'Acme Labs' });
  await expect(note).toContainText(en.enterpriseGroups.lost_removed);
  await expect(note).toContainText('Nobody has lost access yet');
  await expect(note).toContainText('Dec 27, 2026');
  await expectNoAxeViolations(page, 'lost GitHub teams');
  source = { ...lost, ended_at: '2026-12-21T09:05:00Z' };
  await settled(page, enterprise('settings'));
  await expect(note).toContainText('ended on Dec 21, 2026');
});

test('before the first SCIM token the page says who keeps access through GitHub, afterwards it names them', async ({ page }) => {
  let tokens = true;
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => {
    const answer = spacePagesAnswer(request);
    return !tokens && answer && request.pathname.endsWith('/ent-group/scim') ? { body: { ...(answer.body as object), tokens: [] } } : answer;
  });
  await settled(page, enterprise('identity'));
  const before = page.getByText(en.enterpriseSCIM.beforeTokenPeople.replace('{count}', '2'));
  const named = page.getByRole('heading', { name: en.enterpriseGroups.unprovisioned.replace('{count}', '2') });
  const see = async (tab: string) => { await settled(page, enterprise(tab)); return { before: await before.count(), named: await named.count() }; };
  const both = async () => { const all = [await see('identity'), await see('settings')]; return { before: all[0].before + all[1].before, named: all[0].named + all[1].named }; };
  expect(await both()).toEqual({ before: 0, named: 1 });
  tokens = false;
  expect(await both()).toEqual({ before: 1, named: 0 });
});

test('a member leaves an organization from its page, and comes back from the list', async ({ page }) => {
  const sent: string[] = [];
  let member = true, refuse: { code: string; message: string } | null = { code: 'managed_by_group', message: 'no' };
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => {
    const answer = spacePagesAnswer(request, { role: 'member' });
    if (request.method === 'POST' && /\/organizations\/org-acme\/(leave|return)$/.test(request.pathname)) {
      if (refuse) return { status: 409, body: { error: refuse } };
      member = request.pathname.endsWith('return');
      sent.push(request.pathname.split('/').pop()!);
      return { body: { status: 'done' } };
    }
    if (request.pathname === '/api/v1/organizations') return { body: (answer!.body as { id: string }[]).filter((each) => member || each.id !== 'org-acme') };
    if (request.pathname === '/api/v1/organizations/left') return { body: member ? [] : [{ id: 'org-acme', name: 'Acme Labs', slug: 'acme-labs', left_at: NOW }] };
    return answer;
  });
  await settled(page, '/acme-labs');
  const leave = page.getByRole('button', { name: en.organization.leave, exact: true });
  await leave.click();
  const dialog = page.getByRole('dialog', { name: 'Leave Acme Labs?' });
  await expect(dialog).toContainText('What stays: access someone gave you directly to a repository');
  await expectNoAxeViolations(page, 'leaving an organization');
  await dialog.getByRole('button', { name: en.organization.leave, exact: true }).click();
  await expect(page.getByRole('alert')).toContainText(en.organization.leaveManaged);
  refuse = null;
  await leave.click();
  await dialog.getByRole('button', { name: en.organization.leave, exact: true }).click();
  await expect(page).toHaveURL(/\/settings\/organizations$/);
  await page.getByRole('button', { name: `${en.organization.comeBack} Acme Labs` }).click();
  await expect(page.getByRole('heading', { name: en.organization.leftTitle })).toHaveCount(0);
  await expect(page.getByRole('main').getByRole('link', { name: /Acme Labs/ })).toBeVisible();
  expect(sent).toEqual(['leave', 'return']);
});

test('the link of the e-mail to somebody a GitHub team added opens the question once', async ({ page }) => {
  await open(page);
  await settled(page, '/settings/organizations?leave=org-acme');
  const dialog = page.getByRole('dialog', { name: 'Leave Acme Labs?' });
  await expect(dialog).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/organizations$/);
  await dialog.getByRole('button', { name: en.organization.leaveKeep, exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole('main').getByRole('status')).toHaveCount(0);
});

test('that link says why there is nothing to leave: left before, or another account', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
  await page.clock.setFixedTime(new Date(NOW));
  let member = false;
  await installApiFixture(page, (request) => {
    const answer = spacePagesAnswer(request, { role: 'member' });
    if (request.method === 'POST' && request.pathname.endsWith('/org-acme/return')) { member = true; return { body: { status: 'done' } }; }
    if (request.pathname === '/api/v1/organizations') return { body: (answer!.body as { id: string }[]).filter((each) => member || each.id !== 'org-acme') };
    if (request.pathname === '/api/v1/organizations/left') return { body: member ? [] : [{ id: 'org-acme', name: 'Acme Labs', slug: 'acme-labs', left_at: NOW }] };
    return answer;
  });
  const said = page.getByRole('main').getByRole('status');
  await settled(page, '/settings/organizations?leave=org-acme');
  await expect(page).toHaveURL(/\/settings\/organizations$/);
  await expect(said).toContainText('You have already left Acme Labs.');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expectNoAxeViolations(page, 'a link about an organization the person left');
  await page.getByRole('button', { name: `${en.organization.comeBack} Acme Labs` }).click();
  await expect(said).toHaveCount(0);
  await settled(page, '/settings/organizations?leave=org-other');
  await expect(said).toContainText(/an organization that @\S+, the account you are signed in with, is not a member of/);
});

test('an owner leaves from the danger zone, and the last one is told what to do first', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => (request.method === 'POST' && request.pathname.endsWith('/org-acme/leave')
    ? { status: 409, body: { error: { code: 'conflict', message: 'last owner' } } } : spacePagesAnswer(request)));
  await settled(page, '/acme-labs');
  const leave = page.getByRole('button', { name: en.organization.leave, exact: true });
  await expect(leave).toHaveCount(0);
  await settled(page, organization('settings'));
  await leave.click();
  await page.getByRole('dialog', { name: 'Leave Acme Labs?' }).getByRole('button', { name: en.organization.leave, exact: true }).click();
  await expect(page.getByRole('region', { name: en.settings.dangerZone }).getByRole('alert')).toContainText(en.organization.leaveLastOwner);
  await expectNoAxeViolations(page, 'the last owner cannot leave');
});

test('the form for a first mapping is open only where there is one kind to make', async ({ page }) => {
  const github = page.getByRole('form', { name: en.enterpriseGroups.githubTitle, exact: true });
  const provider = page.getByRole('form', { name: en.enterpriseGroups.mapTitle, exact: true });
  let groups: object[] = [];
  await openGroups(page, (body) => ({ ...body, groups }));
  await settled(page, enterprise('settings'));
  await expect(github).toBeVisible();
  await expect(provider).toHaveCount(0);
  groups = [{ id: 'g2', display_name: 'Designers', source: 'scim', updated_at: NOW, mappings: [] }];
  await settled(page, enterprise('settings'));
  await expect(page.getByText(en.enterpriseGroups.mapTitle, { exact: true })).toBeVisible();
  await expect(github).toBeHidden();
  await expect(provider).toBeHidden();
});

test('with a server from before GitHub teams the pages show what it knows, and nothing it cannot do', async ({ page }) => {
  const errors = capturePageErrors(page);
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
  await page.clock.setFixedTime(new Date(NOW));
  await installApiFixture(page, (request) => {
    if (request.pathname === '/api/v1/organizations/left') return { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };
    const answer = spacePagesAnswer(request);
    if (!answer || !request.pathname.endsWith('/ent-group/groups')) return answer;
    const { available, groups, changes, stays } = answer.body as Record<string, unknown>;
    return { body: { available, groups, changes, stays } };
  });
  await settled(page, enterprise('settings'));
  const groups = page.getByRole('region', { name: en.enterpriseGroups.title, exact: true });
  await expect(groups.getByText(en.enterpriseGroups.mapTitle, { exact: true })).toBeVisible();
  await expect(groups.getByText(en.enterpriseGroups.githubTitle, { exact: true })).toHaveCount(0);
  await settled(page, enterprise('identity'));
  await settled(page, organization('settings'));
  await expect(page.getByRole('region', { name: en.settings.dangerZone })).toBeVisible();
  await expect(page.getByRole('button', { name: en.organization.leave, exact: true })).toHaveCount(0);
  await settled(page, '/settings/organizations');
  await expect(page.getByRole('main').getByRole('link', { name: /Acme Labs/ })).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(errors.filter((error) => !/404/.test(String(error)))).toEqual([]);
});
