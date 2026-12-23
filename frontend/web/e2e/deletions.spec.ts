import { spawnSync } from 'node:child_process';
import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import type { Deletion } from '../src/deletions';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';

const days = (count: number) => new Date(Date.now() + count * 86_400_000).toISOString();
const user = { id: 'u1', username: 'alice', name: 'Alice', nickname: '', email: 'alice@example.test', locale: 'en', show_token_activity: true, created_at: '2026-01-01T00:00:00Z' };
const base: Deletion = {
  id: '', kind: 'repository', subject_id: '', name: '', deleted_by: 'u1', deleted_at: days(-10), state: 'waiting', bare: false, parent_deleted: false,
  names: [], people: [], holds: [], final_from: days(80), final_by: days(355), storage_counted: false, can_delete_for_good: true, access_refused: false,
  can_release_holds: false, email_refused: false, plans: [],
};
const people = [
  { user_id: 'u1', username: 'alice', name: 'Alice', role: 'owner' },
  { user_id: 'u2', username: 'bob', name: 'Bob Lee', role: 'admin' },
  { user_id: 'u3', username: 'carol', name: 'Carol', role: 'member' },
];
const organization: Deletion = { ...base, id: 'del_org', kind: 'organization', subject_id: 'org', name: 'acme', people,
  plans: [{ kind: 'organization', name: 'acme', tier: 'pro', until: '2099-03-03T12:00:00Z', renews: true, renews_with: 'u3' }, { kind: 'repository', name: 'acme/app', tier: 'basic', until: '2099-04-03T12:00:00Z', renews: false, payer_gone: true }],
  names: [{ id: 'org', kind: 'organization', name: 'acme', taken: false }, { id: 'ws', kind: 'repository', name: 'app', taken: false }, { id: 'ws2', kind: 'repository', name: 'website', taken: false }] };
const old: Deletion = { ...base, id: 'del_old', subject_id: 'ws3', name: 'alice/prototype', deleted_at: days(-120), final_from: days(-30), final_by: days(245), storage_counted: true,
  people: [people[0]], names: [{ id: 'ws3', kind: 'repository', name: 'prototype', taken: false }] };
const held: Deletion = { ...base, id: 'del_held', subject_id: 'ws4', name: 'bigco/ledger', people, holds: [{ repository_id: 'ws4', enterprise_id: 'ep' }], can_release_holds: true };

async function fixture(page: Page, list: Deletion[], locale = 'en') {
  const state = { list, writes: [] as { method: string; pathname: string; body: unknown }[], nameTaken: false };
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (pathname === '/api/v1/me') return { body: { ...user, locale } };
    if (method === 'GET' && pathname === '/api/v1/deletions') return { body: { deletions: state.list } };
    return undefined;
  });
  await page.route('**/api/v1/deletions/**', async (route) => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    const id = pathname.split('/')[4];
    state.writes.push({ method: request.method(), pathname, body: request.postDataJSON() });
    if (state.nameTaken) {
      state.nameTaken = false;
      state.list = state.list.map((deletion) => ({ ...deletion, names: deletion.names.map((name) => ({ ...name, taken: name.id === deletion.subject_id })) }));
      return route.fulfill({ status: 409, json: { error: { code: 'deletion_name_taken', message: 'taken' } } });
    }
    if (pathname.endsWith('/legal-holds')) {
      state.list = state.list.map((deletion) => (deletion.id === id ? { ...deletion, holds: [] } : deletion));
      return route.fulfill({ json: { released: 1 } });
    }
    if (request.method() === 'DELETE') {
      state.list = state.list.map((deletion) => (deletion.id === id ? { ...deletion, state: 'finalizing' as const } : deletion));
      return route.fulfill({ status: 202 });
    }
    state.list = state.list.filter((deletion) => deletion.id !== id);
    return route.fulfill({ json: { kind: 'organization', subject_id: 'org', left_out: {} } });
  });
  return { state, unexpected };
}
/** The words over the list that say what was done, with the focus on them. */
async function expectSaid(page: Page, words: string) {
  const note = page.getByRole('status').filter({ hasText: words });
  await expect(note).toBeVisible();
  await expect.poll(() => note.evaluate((element) => document.activeElement !== document.body && Boolean(document.activeElement?.contains(element)))).toBe(true);
}
const card = (page: Page, name: string) => page.locator('main .ds-rows > li').filter({ has: page.getByRole('heading', { name, exact: true }) });

test('the page the e-mails link to restores an organization without one person, and asks for a new name when it is taken', async ({ page }) => {
  const errors = capturePageErrors(page);
  const { state, unexpected } = await fixture(page, [organization, old, held]);
  await page.goto('/settings/deletions');
  await expect(page.getByRole('heading', { name: 'Deleted', exact: true })).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Personal navigation' }).getByRole('link', { name: 'Deleted', exact: true })).toHaveAttribute('aria-current', 'page');
  await expect(card(page, 'acme').getByRole('button', { name: 'Delete for good' })).toBeDisabled();
  await card(page, 'acme').getByText('3 people get access back').click();

  await card(page, 'acme').getByRole('button', { name: 'Restore acme' }).click();
  const dialog = page.getByRole('dialog', { name: 'Restore acme' });
  const submit = dialog.getByRole('button', { name: 'Restore', exact: true });
  await dialog.getByRole('checkbox', { name: /Alice/ }).uncheck();
  await expect(dialog.getByRole('alert')).toHaveText('At least one owner has to come back.');
  await expect(submit).toBeDisabled();
  await dialog.getByRole('checkbox', { name: /Alice/ }).check();
  await expect(dialog).toContainText('Its plan goes on: Pro until Mar 3, 2099, then it renews automatically by PayPal.');
  await expect(dialog).toContainText('The plan of acme/app goes on: Basic until Apr 3, 2099. It is not renewed, because the person who pays no longer has access.');
  await expect(dialog.getByRole('checkbox', { name: /Carol/ })).toHaveAccessibleDescription(/Pays for the plan\. Without this person it is not renewed\./);
  await dialog.getByRole('checkbox', { name: /Carol/ }).uncheck();
  await expect(dialog).toContainText('Its plan goes on: Pro until Mar 3, 2099. It is not renewed, because Carol pays for it and does not get access back.');
  state.nameTaken = true;
  await submit.click();
  const name = dialog.getByLabel('“acme” is taken. Enter a new name.');
  await expect(name).toHaveAccessibleDescription('A name is taken. Enter another.');
  await expect(name).toBeFocused();
  await expect(submit).toBeDisabled();
  await name.fill('acme-2');
  await submit.click();
  await expectSaid(page, 'acme is restored.');
  await expect(card(page, 'acme')).toHaveCount(0);
  expect(state.writes.at(-1)).toEqual({ method: 'POST', pathname: '/api/v1/deletions/del_org/restore', body: { names: { org: 'acme-2' }, without: ['u3'] } });
  expect(errors.filter((error) => !error.message.includes('409'))).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('deleting for good waits for the typed name, and a released hold leaves the date', async ({ page }) => {
  const { state } = await fixture(page, [old, held]);
  await page.goto('/settings/deletions');
  await expect(card(page, 'bigco/ledger')).toContainText('Kept by a legal hold');
  await card(page, 'bigco/ledger').getByRole('button', { name: 'Release the legal hold' }).click();
  const asked = page.getByRole('dialog', { name: 'Release the legal hold on bigco/ledger?' });
  await expect(asked.getByRole('button', { name: 'Keep the legal hold', exact: true })).toBeFocused();
  // Refused: the button is there again, and so is the focus.
  await page.route('**/legal-holds', (route) => route.fulfill({ status: 409, json: { error: { code: 'deletion_decided', message: 'decided' } } }), { times: 1 });
  await asked.getByRole('button', { name: 'Release the legal hold' }).click();
  await expect(card(page, 'bigco/ledger')).toContainText('It was restored or is being deleted for good already.');
  await expect(card(page, 'bigco/ledger').getByRole('button', { name: 'Release the legal hold' })).toBeFocused();
  // Released: its button is gone, and the focus goes on in the same row.
  await page.keyboard.press('Enter');
  await asked.getByRole('button', { name: 'Release the legal hold' }).click();
  await expect(card(page, 'bigco/ledger')).toContainText('Can be deleted for good from');
  await expect(card(page, 'bigco/ledger').getByRole('button', { name: 'Release the legal hold' })).toHaveCount(0);
  await expect(card(page, 'bigco/ledger').getByRole('button', { name: 'Restore bigco/ledger' })).toBeFocused();

  await card(page, 'alice/prototype').getByRole('button', { name: 'Delete for good' }).click();
  const dialog = page.getByRole('dialog', { name: 'Delete alice/prototype for good' });
  const submit = dialog.getByRole('button', { name: 'Delete for good' });
  await expect(dialog.getByRole('button', { name: 'Keep it', exact: true })).toBeEnabled();
  await dialog.getByRole('textbox').fill('alice/prototyp');
  await expect(submit).toBeDisabled();
  await dialog.getByRole('textbox').fill('alice/prototype');
  await submit.click();
  await expectSaid(page, 'alice/prototype is being deleted for good');
  await expect(card(page, 'alice/prototype').getByRole('button')).toHaveCount(0);
  expect(state.writes.map((write) => [write.method, write.pathname, write.body])).toEqual([
    ['DELETE', '/api/v1/deletions/del_held/legal-holds', null], ['DELETE', '/api/v1/deletions/del_old', { confirm: 'alice/prototype' }]]);
});

test('of several new names only what the server says is marked, and the buttons of a row stay when a part opens', async ({ page }) => {
  const enterprise: Deletion = { ...organization, id: 'del_ep', kind: 'enterprise', subject_id: 'ep', name: 'holding', names: [
    { id: 'ep', kind: 'enterprise', name: 'holding', taken: true }, { id: 'org', kind: 'organization', name: 'acme', taken: true }, { id: 'org2', kind: 'organization', name: 'labs', taken: false }] };
  const { state } = await fixture(page, [enterprise]);
  await page.goto('/settings/deletions');
  const restore = card(page, 'holding').getByRole('button', { name: 'Restore holding' });
  const before = await restore.boundingBox();
  await card(page, 'holding').getByText('3 people get access back').click();
  await expect(card(page, 'holding').getByText('Bob Lee')).toBeVisible();
  expect(await restore.boundingBox()).toEqual(before);

  await restore.click();
  const dialog = page.getByRole('dialog', { name: 'Restore holding' });
  const field = (name: string) => dialog.getByLabel(`\u201c${name}\u201d is taken. Enter a new name.`);
  await field('holding').fill('holding-2');
  await field('acme').fill('acme-2');
  const refuse = async (taken: string[]) => page.route('**/restore', (route) => {
    state.list = state.list.map((deletion) => ({ ...deletion, names: deletion.names.map((name) => ({ ...name, taken: taken.includes(name.id) })) }));
    return route.fulfill({ status: 409, json: { error: { code: 'deletion_name_taken', message: 'taken' } } });
  }, { times: 1 });
  // One of the two new names is taken, and the server does not say which: neither is marked, one line says it.
  await refuse(['ep', 'org']);
  await dialog.getByRole('button', { name: 'Restore', exact: true }).click();
  await expect(dialog.getByRole('alert')).toContainText('A name is taken. Enter another.');
  await expect(dialog.locator('[aria-invalid="true"]')).toHaveCount(0);
  // A third name was taken on the way: only its field is new, marked and in focus.
  await refuse(['ep', 'org', 'org2']);
  await dialog.getByRole('button', { name: 'Restore', exact: true }).click();
  await expect(field('labs')).toBeFocused();
  await expect(field('labs')).toHaveAccessibleDescription('A name is taken. Enter another.');
  await expect(dialog.locator('[aria-invalid="true"]')).toHaveCount(1);
  await expect(field('acme')).toHaveValue('acme-2');
});

for (const [width, locale, words] of [[1280, 'en-US', en], [375, 'ko-KR', ko]] as const) {
  test.describe(`at ${width}px in ${locale}`, () => {
    test.use({ locale, viewport: { width, height: 812 } });
    test('the list and its sheets fit and are accessible, light and dark', async ({ page }, testInfo) => {
      await fixture(page, [organization, old, held], locale.slice(0, 2));
      await page.goto('/settings/deletions');
      await expect(page.getByRole('heading', { name: words.deletions.title, exact: true })).toBeVisible();
      const look = async (what: string) => {
        for (const colorScheme of ['light', 'dark'] as const) {
          await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
          expect(await page.evaluate(() => document.documentElement.scrollWidth), what).toBeLessThanOrEqual(width);
          await expectNoAxeViolations(page, `${what}, ${colorScheme}`);
          await page.screenshot({ path: testInfo.outputPath(`${what}-${width}-${colorScheme}.png`), fullPage: what === 'list' });
        }
      };
      await look('list');
      for (const [what, name, action] of [['restore', 'acme', words.deletions.restore], ['final', 'alice/prototype', words.deletions.forGood], ['release', 'bigco/ledger', words.deletions.release]] as const) {
        await card(page, name).getByRole('button', { name: `${action} ${name}` }).click();
        await expect(page.getByRole('dialog')).toBeVisible();
        await look(what);
        await page.keyboard.press('Escape');
        await expect(page.getByRole('dialog')).toHaveCount(0);
      }
    });
  });
}

test('the real server: a deleted organization is listed with its people and comes back with its repository', async ({ page }, testInfo) => {
  test.skip(!process.env.CXT_E2E_FULLSTACK, 'requires the real development backend');
  const headers = { Origin: 'http://127.0.0.1:4174', 'X-Cxt-CSRF': '1' };
  const slug = `restore-${Date.now()}-${testInfo.retry}`;
  const request = page.context().request;
  expect((await request.post('/api/v1/auth/session', { headers: { ...headers, Authorization: `Bearer dev:owner-${slug}@example.test:Restoring Owner` } })).ok()).toBeTruthy();
  expect((await request.patch('/api/v1/me', { headers, data: { locale: 'en' } })).ok()).toBeTruthy();
  await page.goto('/settings/deletions');
  await expect(page.getByText('Nothing is deleted.')).toBeVisible();
  const created = await request.post('/api/v1/organizations', { headers, data: { name: 'Restore', slug } });
  expect(created.ok(), await created.text()).toBeTruthy();
  const organization = await created.json();
  const added = await request.post(`/api/v1/organizations/${organization.id}/repositories`, { headers, data: { name: 'app' } });
  expect(added.ok(), await added.text()).toBeTruthy();
  await page.goto(`/${slug}?tab=settings`);
  await page.getByRole('listitem').filter({ hasText: 'Delete this organization' }).getByRole('button', { name: 'Delete', exact: true }).click();
  const sheet = page.getByRole('dialog', { name: `Delete ${slug}?` });
  await expect(sheet).toContainText('Repositories deleted with it: 1');
  await sheet.getByRole('button', { name: 'I agree' }).click();
  await expect(page).toHaveURL('/settings/deletions');
  await expectSaid(page, `${slug} is deleted. You can restore it here.`);
  await expect(card(page, slug)).toContainText('1 person gets access back');
  await expect(card(page, slug)).toContainText('Comes back with it: 1 item');
  await expect(card(page, slug).getByRole('button', { name: 'Delete for good' })).toBeDisabled();
  await card(page, slug).getByRole('button', { name: `Restore ${slug}` }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Restore', exact: true }).click();
  await expectSaid(page, `${slug} is restored.`);
  await expect(page.getByText('Nothing is deleted.')).toBeVisible();
  expect((await (await request.get(`/api/v1/organizations/${organization.id}/repositories`)).json()).map((repository: { slug: string }) => repository.slug)).toEqual(['app']);
});

test('the real server: a hold is released and a deletion older than three months is deleted for good', async ({ page }, testInfo) => {
  test.skip(!process.env.CXT_E2E_FULLSTACK, 'requires the real development backend');
  const headers = { Origin: 'http://127.0.0.1:4174', 'X-Cxt-CSRF': '1' };
  const slug = `final-${Date.now()}-${testInfo.retry}`;
  const request = page.context().request;
  const send = async (method: 'POST' | 'PUT', path: string, data: unknown) => {
    const answer = await request.fetch(`/api/v1${path}`, { method, headers, data });
    expect(answer.ok(), `${path}: ${await answer.text()}`).toBeTruthy();
    return answer.json();
  };
  expect((await request.post('/api/v1/auth/session', { headers: { ...headers, Authorization: `Bearer dev:owner-${slug}@example.test:Final Owner` } })).ok()).toBeTruthy();
  expect((await request.patch('/api/v1/me', { headers, data: { locale: 'en' } })).ok()).toBeTruthy();
  const organization = await send('POST', '/organizations', { name: 'Final', slug });
  const repository = await send('POST', `/organizations/${organization.id}/repositories`, { name: 'app' });
  const enterprise = await send('POST', '/enterprises', { name: 'Holding', slug: `${slug}-group` });
  await send('PUT', `/enterprises/${enterprise.id}/organizations/${organization.id}`, {});
  await send('POST', `/enterprises/${enterprise.id}/retention/holds`, { repository_id: repository.id, held: true });
  expect((await request.delete(`/api/v1/repositories/${repository.id}`, { headers, data: { confirm: `${slug}/app` } })).status()).toBe(204);
  // Nothing in the product makes a deletion older, so this run's disposable database is told that it is.
  const older = spawnSync('psql', [process.env.CXT_E2E_DSN ?? '', '-v', 'ON_ERROR_STOP=1', '-v', `subject=${repository.id}`],
    { input: "UPDATE deletions SET deleted_at = deleted_at - interval '4 months' WHERE subject_id = :'subject';\n", encoding: 'utf8' });
  expect(older.stdout, older.stderr || String(older.error)).toContain('UPDATE 1');

  const name = `${slug}/app`;
  await page.goto('/settings/deletions');
  await expect(card(page, name)).toContainText('Kept by a legal hold');
  await expect(card(page, name).getByRole('button', { name: 'Delete for good' })).toBeDisabled();
  await card(page, name).getByRole('button', { name: 'Release the legal hold' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Release the legal hold' }).click();
  await card(page, name).getByRole('button', { name: 'Delete for good' }).click();
  await page.getByRole('dialog').getByRole('textbox').fill(name);
  await page.getByRole('dialog').getByRole('button', { name: 'Delete for good' }).click();
  await expect(page.getByRole('main').getByRole('status')).toContainText(`${name} is being deleted for good.`);
  // The content goes in the background: until then it is listed without a button, afterwards not at all.
  await expect(card(page, name).getByRole('button')).toHaveCount(0);
});
