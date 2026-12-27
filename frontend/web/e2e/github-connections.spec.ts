import { expect, test } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';

test('GitHub repository and optional team mapping keep separate choices and generation', async ({ page }, testInfo) => {
 const errors = capturePageErrors(page), mutations: unknown[] = [];
 const connection = { namespace_id: 'ns_org', generation: 4, enabled: true, status: 'connected', checked_at: '2026-09-25T00:00:00Z', next_sync: '2099-01-01T00:00:00Z', installation: { id: 17, account_id: 21, login: 'acme', kind: 'Organization', suspended: false }, repositories: [{ id: 25, account_id: 21, full_name: 'acme/api', private: true }], bindings: [], teams: [{ id: 8, slug: 'backend', name: 'Backend' }], mappings: [], unresolved_members: 0 };
 const unexpected = await installApiFixture(page, ({ method, pathname }) => {
  if (pathname === '/api/v1/me') return { body: { id: 'owner', email: 'owner@example.test', name: 'Owner', username: 'owner', locale: 'en' } };
  if (pathname === '/api/v1/github/connections') return { body: { enabled: true, identity: { external_id: 99, login: 'operator' }, owners: [{ namespace: { id: 'ns_org', slug: 'acme', kind: 'organization' }, connection, repositories: [{ id: 'local-api', slug: 'api' }, { id: 'local-side', slug: 'side', owner_username: 'jane' }], context_repos: [{ id: 'context-id', repository_id: 'local-api', git_remote_url: 'https://github.com/acme/api' }, { id: 'side-id', repository_id: 'local-side', git_remote_url: 'https://github.com/acme/side' }], teams: [{ id: 'team-backend', name: 'Platform' }] }] } };
  if (method === 'POST' && pathname === '/api/v1/github/connections/ns_org') return { body: { saved: true } };
 });
 page.on('request', r => { if (r.method() === 'POST' && r.url().endsWith('/github/connections/ns_org')) mutations.push(r.postDataJSON()); });
 await page.goto('/connect/github');
 await expect(page.getByRole('heading', { name: 'GitHub connections', exact: true })).toBeVisible();
 await expect(page.getByLabel('Synchronize team members')).not.toBeChecked();
 await expect(page.getByRole('link', { name: 'Missing a repository?' })).toHaveAttribute('href', 'https://github.com/organizations/acme/settings/installations/17');
 // The GitHub repository menu ends with a link to the installation's settings on GitHub, in a new tab.
 const picker = page.getByRole('button', { name: /^GitHub repository/ });
 await picker.click();
 await expect(page.getByRole('menuitem', { name: 'Add repository…' })).toHaveAttribute('href', 'https://github.com/organizations/acme/settings/installations/17');
 await expect(page.getByRole('menuitem', { name: 'Add repository…' })).toHaveAttribute('target', '_blank');
 await page.getByRole('menuitemradio', { name: 'acme/api' }).click();
 await expect(picker).toHaveText(/acme\/api/);
 // The CXTHub repository with the same Git remote is chosen with it.
 await expect(page.getByRole('combobox', { name: 'CXTHub repository', exact: true })).toHaveValue('context-id');
 // A repository the person maintains in another owner's space is offered with that owner's name.
 await expect(page.getByRole('combobox', { name: 'CXTHub repository', exact: true }).locator('option')).toHaveText(['Choose…', 'api · https://github.com/acme/api', 'jane/side · https://github.com/acme/side']);
 await page.getByRole('combobox', { name: 'CXTHub repository', exact: true }).selectOption('context-id');
 await page.getByRole('button', { name: 'Save connection', exact: true }).first().click();
 await expect.poll(() => mutations.length).toBe(1);
 expect(mutations[0]).toEqual({ generation: 4, action: 'bind', binding: { repository_id: 'local-api', context_repo_id: 'context-id', external_id: 25 } });
 await page.getByRole('combobox', { name: 'GitHub team', exact: true }).selectOption('8');
 await page.getByRole('combobox', { name: 'CXTHub team', exact: true }).selectOption('team-backend');
 await page.getByRole('button', { name: 'Save connection', exact: true }).last().click();
 await expect.poll(() => mutations.length).toBe(2);
 expect(mutations[1]).toMatchObject({ generation: 4, action: 'map-team', mapping: { sync_members: false } });
 await page.evaluate(() => window.scrollTo(0, 0));
 await page.screenshot({ path: testInfo.outputPath('github-connections.png'), fullPage: true });
 await page.setViewportSize({ width: 390, height: 844 });
 expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy();
 expect(unexpected).toEqual([]); expect(errors).toEqual([]);
});
for (const [locale, sync] of [['en', true], ['en', false], ['ko', true]] as const) {
 test.describe(`${locale}, member sync ${sync ? 'on' : 'off'}`, () => {
  test.use({ locale });
  test('a GitHub team\'s link is removed only after the question', async ({ page }, testInfo) => {
   const words = locale === 'ko' ? ko : en, writes: unknown[] = [];
   const connection = { namespace_id: 'ns_org', generation: 4, enabled: true, status: 'connected', checked_at: '2026-09-25T00:00:00Z', next_sync: '2099-01-01T00:00:00Z', installation: { id: 17, account_id: 21, login: 'acme', kind: 'Organization', suspended: false }, repositories: [], bindings: [], teams: [{ id: 8, slug: 'backend', name: 'Backend' }], mappings: [{ team_id: 'team-backend', external_id: 8, sync_members: sync }], unresolved_members: 0 };
   await installApiFixture(page, ({ method, pathname }) => {
    if (pathname === '/api/v1/me') return { body: { id: 'owner', email: 'owner@example.test', name: 'Owner', username: 'owner', locale } };
    if (pathname === '/api/v1/github/connections') return { body: { enabled: true, identity: { external_id: 99, login: 'operator' }, owners: [{ namespace: { id: 'ns_org', slug: 'acme', kind: 'organization' }, connection, repositories: [], context_repos: [], teams: [{ id: 'team-backend', name: 'Platform' }] }] } };
    if (method === 'POST' && pathname === '/api/v1/github/connections/ns_org') return { body: { saved: true } };
   });
   page.on('request', (request) => { if (request.method() === 'POST' && request.url().endsWith('/github/connections/ns_org')) writes.push(request.postDataJSON()); });
   await page.goto('/connect/github');
   const remove = page.getByRole('main').getByRole('button', { name: new RegExp(`^${words.github.unlink}`) });
   // The first sentence is the question, with both names; what follows it says who leaves the team.
   const asked = (sync ? words.github.unmapSyncedConfirm : words.github.unmapConfirm).replace('{github}', 'Backend').replace('{own}', 'Platform'), end = asked.indexOf('?') + 1;
   const question = page.getByRole('dialog', { name: asked.slice(0, end), exact: true });
   await remove.click();
   await expect(question.getByText(asked.slice(end + 1), { exact: true })).toBeVisible();
   await page.screenshot({ path: testInfo.outputPath('question.png') });
   await question.getByRole('button', { name: words.github.keepConnected, exact: true }).click();
   await expect(question).toHaveCount(0);
   expect(writes).toEqual([]);
   await remove.click();
   await question.getByRole('button', { name: words.github.unlink, exact: true }).click();
   await expect.poll(() => writes).toEqual([{ generation: 4, action: 'unmap-team', mapping: connection.mappings[0] }]);
  });
 });
}
for (const locale of ['en', 'ko'] as const) {
 test.describe(`${locale}, long names on a phone`, () => {
  test.use({ locale, viewport: { width: 375, height: 812 } });
  test('the question before a link or the whole connection ends names both sides', async ({ page }, testInfo) => {
   const words = (locale === 'ko' ? ko : en).github, writes: unknown[] = [];
   const pair = (n: number, name: string) => ({ remote: { id: n, account_id: 21, full_name: `acme/${name}`, private: true }, local: { id: `local-${n}`, slug: name }, binding: { repository_id: `local-${n}`, context_repo_id: `context-${n}`, external_id: n } });
   const pairs = [pair(25, 'api'), pair(26, 'a-repository-with-a-very-long-name-and-no-place-to-break-it.js')];
   const connection = { namespace_id: 'ns_org', generation: 4, enabled: true, status: 'connected', checked_at: '2026-09-25T00:00:00Z', next_sync: '2099-01-01T00:00:00Z', installation: { id: 17, account_id: 21, login: 'acme', kind: 'Organization', suspended: false }, repositories: pairs.map((p) => p.remote), bindings: pairs.map((p) => p.binding), teams: [], mappings: [], unresolved_members: 0 };
   await installApiFixture(page, ({ method, pathname }) => {
    if (pathname === '/api/v1/me') return { body: { id: 'owner', email: 'owner@example.test', name: 'Owner', username: 'owner', locale } };
    if (pathname === '/api/v1/github/connections') return { body: { enabled: true, identity: { external_id: 99, login: 'operator' }, owners: [{ namespace: { id: 'ns_org', slug: 'acme', kind: 'organization' }, connection, repositories: pairs.map((p) => p.local), context_repos: pairs.map((p) => ({ id: p.binding.context_repo_id, repository_id: p.local.id, git_remote_url: `https://github.com/${p.remote.full_name}` })), teams: [] }] } };
    if (method === 'POST' && pathname === '/api/v1/github/connections/ns_org') return { body: { saved: true } };
   });
   page.on('request', (request) => { if (request.method() === 'POST' && request.url().endsWith('/github/connections/ns_org')) writes.push(request.postDataJSON()); });
   await page.goto('/connect/github');
   for (const { remote, local, binding } of pairs) {
    const asked = words.unbindConfirm.replace('{github}', remote.full_name).replace('{own}', local.slug), end = asked.indexOf('?') + 1;
    await page.getByRole('main').getByRole('button', { name: `${words.unlink} ${remote.full_name}`, exact: true }).click();
    const question = page.getByRole('dialog', { name: asked.slice(0, end), exact: true });
    await expect(question.getByText(asked.slice(end + 1), { exact: true })).toBeVisible();
    expect(await question.evaluate((sheet) => sheet.scrollWidth <= sheet.clientWidth)).toBeTruthy();
    await page.screenshot({ path: testInfo.outputPath(`question-${binding.external_id}.png`) });
    await question.getByRole('button', { name: words.unlink, exact: true }).click();
    await expect.poll(() => writes.at(-1)).toEqual({ generation: 4, action: 'unbind', binding });
   }
   const asked = words.disconnectConfirm.replace('{github}', 'acme').replace('{own}', 'acme'), end = asked.indexOf('?') + 1;
   await page.getByRole('button', { name: `${words.disconnect} acme`, exact: true }).click();
   const question = page.getByRole('dialog', { name: asked.slice(0, end), exact: true });
   await expect(question.getByText(asked.slice(end + 1), { exact: true })).toBeVisible();
   await page.screenshot({ path: testInfo.outputPath('question-disconnect.png') });
   await question.getByRole('button', { name: words.keepConnected, exact: true }).click();
   expect(writes).toHaveLength(pairs.length);
  });
 });
}
test('unconfigured GitHub App reports configuration status instead of a dead install button', async ({ page }) => {
 await installApiFixture(page, ({ pathname }) => {
  if (pathname === '/api/v1/me') return { body: { id: 'owner', username: 'owner', locale: 'en' } };
  if (pathname === '/api/v1/github/connections') return { body: { enabled: false, identity: null, owners: [] } };
 });
 await page.goto('/connect/github');
 await expect(page.getByText('GitHub App connections are not enabled on this server yet.')).toBeVisible();
 await expect(page.getByRole('button', { name: 'Connect GitHub App', exact: true })).toHaveCount(0);
});

const personalConnection = { namespace_id: 'ns_alex', generation: 2, enabled: true, status: 'connected', checked_at: '2026-09-25T00:00:00Z', next_sync: '2099-01-01T00:00:00Z', installation: { id: 18, account_id: 22, login: 'alex', kind: 'User', suspended: false }, repositories: [{ id: 31, account_id: 22, full_name: 'alex/demo', private: false }], bindings: [], teams: [], mappings: [], unresolved_members: 0 };

test('an empty pairing list shows the steps, and an organization without an installation points to the person\'s own connection', async ({ page }, testInfo) => {
 const errors = capturePageErrors(page);
 const unexpected = await installApiFixture(page, ({ pathname }) => {
  if (pathname === '/api/v1/me') return { body: { id: 'alex', email: 'alex@example.test', name: 'Alex', username: 'alex', locale: 'en' } };
  if (pathname === '/api/v1/github/connections') return { body: { enabled: true, identity: null, owners: [
   { namespace: { id: 'ns_alex', slug: 'alex', kind: 'user' }, connection: personalConnection, repositories: [], context_repos: [], teams: [] },
   { namespace: { id: 'ns_dlyks', slug: 'dlyks', kind: 'organization' }, connection: null, repositories: [], context_repos: [], teams: [] },
  ] } };
 });
 await page.goto('/connect/github?repository=dlyks/demo');
 const personal = page.getByRole('region', { name: 'alex', exact: true });
 await expect(personal.getByText('No CXTHub repository is waiting to be paired.')).toBeVisible();
 await expect(personal.getByRole('heading', { name: 'How to pair a repository with GitHub' })).toBeVisible();
 await expect(personal.getByText('Repository: dlyks/demo')).toBeVisible();
 await expect(personal.locator('.copy-command code').first()).toHaveText(/^cxt setup http:\/\/127\.0\.0\.1:\d+\/dlyks\/demo$/);
 await expect(personal.locator('.copy-command code').last()).toHaveText('cxt setup');
 // A person's own connection brings no team memberships: its question does not say that any are lost.
 await personal.getByRole('button', { name: 'Disconnect alex', exact: true }).click();
 const question = page.getByRole('dialog', { name: 'Disconnect alex on GitHub from alex on CXTHub?', exact: true });
 await expect(question).toContainText('Uploaded sessions stay.');
 await expect(question).not.toContainText('team');
 await question.getByRole('button', { name: 'Keep it connected', exact: true }).click();
 const organization = page.getByRole('region', { name: 'dlyks', exact: true });
 await expect(organization.getByText('No installation for this organization')).toBeVisible();
 await expect(organization.getByText('Not connected', { exact: true })).toHaveCount(0);
 await expect(organization.getByText('You don’t need to install the GitHub App for /dlyks')).toBeVisible();
 await expect(organization.getByRole('button', { name: 'Install for this organization' })).toBeVisible();
 for (const scheme of ['light', 'dark'] as const) {
  await page.emulateMedia({ colorScheme: scheme });
  for (const [name, width, height] of [['desktop', 1280, 900], ['phone', 390, 844]] as const) {
   await page.setViewportSize({ width, height });
   expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy();
   await page.screenshot({ path: testInfo.outputPath(`github-steps-${name}-${scheme}.png`), fullPage: true });
  }
 }
 await organization.getByRole('button', { name: 'Go to your connection (/alex)' }).click();
 await expect(page).toHaveURL(/\/connect\/github\?namespace=ns_alex&repository=dlyks%2Fdemo$/);
 await expect(page.getByRole('region', { name: 'dlyks', exact: true })).toHaveCount(0);
 expect(unexpected).toEqual([]); expect(errors).toEqual([]);
});

test('repository Settings say which GitHub repository it is paired with, or how to pair it', async ({ page }, testInfo) => {
 const errors = capturePageErrors(page);
 const repository = { id: 'repository-demo', name: 'demo', slug: 'demo', owner_id: 'alex', effective_role: 'owner', owner_username: 'alex', visibility: 'private' };
 let paired = false;
 const unexpected = await installApiFixture(page, ({ method, pathname }) => {
  if (method !== 'GET') return undefined;
  if (pathname === '/api/v1/me') return { body: { id: 'alex', username: 'alex', locale: 'en', email: 'alex@example.test' } };
  if (pathname === '/api/v1/repositories') return { body: [repository] };
  if (pathname.endsWith('/members')) return { body: [{ repository_id: repository.id, user_id: 'alex', role: 'owner' }] };
  if (pathname.endsWith('/invites')) return { body: [] };
  if (pathname === '/api/v1/repos') return { body: [{ id: 'repo-demo', remote_url: 'https://cxthub.example/alex/demo', git_remote_url: 'https://github.com/alex/demo', default_branch: 'main' }] };
  if (pathname === '/api/v1/repos/repo-demo/github-connection') return { body: paired
   ? { state: 'connected', connect_url: 'https://cxthub.example/connect/github', github_repository: 'alex/demo', connected_through: 'alex' }
   : { state: 'not_connected', connect_url: 'https://cxthub.example/connect/github' } };
  if (pathname === `/api/v1/repositories/${repository.id}/storage`) return { body: { scope: 'repository', plan: 'free', current_bytes: 0, limit_bytes: 2 ** 30, state: 'active', repository_bytes: 0, space_visible: false, can_upgrade: true } };
  if (pathname.includes('/settings/') || pathname.endsWith('/secrets')) return { body: null };
  if (pathname === '/api/v1/github/connections') return { body: { enabled: true, identity: null, owners: [] } };
  return undefined;
 });
 await page.goto('/alex/demo?tab=settings');
 const section = page.getByRole('region', { name: 'GitHub', exact: true });
 await expect(section.getByText('Not paired with a GitHub repository yet.')).toBeVisible();
 await expect(section.getByRole('heading', { name: 'How to pair a repository with GitHub' })).toBeVisible();
 for (const scheme of ['light', 'dark'] as const) {
  await page.emulateMedia({ colorScheme: scheme });
  for (const [name, width, height] of [['desktop', 1280, 900], ['phone', 390, 844]] as const) {
   await page.setViewportSize({ width, height });
   expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy();
   await section.screenshot({ path: testInfo.outputPath(`settings-github-${name}-${scheme}.png`) });
  }
 }
 paired = true;
 await page.reload();
 await expect(section.getByText('Paired with alex/demo · Connected by /alex')).toBeVisible();
 await section.screenshot({ path: testInfo.outputPath('settings-github-paired.png') });
 await page.emulateMedia({ colorScheme: 'light' });
 await page.setViewportSize({ width: 1280, height: 900 });
 paired = false;
 await page.reload();
 await section.getByRole('link', { name: 'Open GitHub connections' }).click();
 await expect(page).toHaveURL(/\/connect\/github\?repository=alex%2Fdemo$/);
 expect(unexpected).toEqual([]); expect(errors).toEqual([]);
});

test('an empty GitHub list says how to add the repository to the installation, and the select always links there', async ({ page }) => {
 const errors = capturePageErrors(page);
 let status = 'connected', repositories = [{ id: 31, account_id: 22, full_name: 'alex/demo', private: false }];
 const unexpected = await installApiFixture(page, ({ pathname }) => {
  if (pathname === '/api/v1/me') return { body: { id: 'alex', email: 'alex@example.test', name: 'Alex', username: 'alex', locale: 'en' } };
  if (pathname === '/api/v1/github/connections') return { body: { enabled: true, identity: null, owners: [
   { namespace: { id: 'ns_alex', slug: 'alex', kind: 'user' }, connection: { ...personalConnection, status, repositories },
     repositories: [{ id: 'local-demo', slug: 'demo', owner_username: 'alex' }], context_repos: [{ id: 'context-demo', repository_id: 'local-demo', git_remote_url: 'https://github.com/alex/new' }], teams: [] },
  ] } };
 });
 const settings = 'https://github.com/settings/installations/18';
 await page.goto('/connect/github');
 const personal = page.getByRole('region', { name: 'alex', exact: true });
 // A list that is not empty can still lack the repository wanted.
 await expect(personal.getByRole('link', { name: 'Missing a repository?' })).toHaveAttribute('href', settings);
 await expect(personal.getByText('No GitHub repository is left to pair.')).toHaveCount(0);
 repositories = [];
 await page.reload();
 await expect(personal.getByText('No GitHub repository is left to pair.')).toBeVisible();
 await expect(personal.getByRole('link', { name: 'Open the installation settings on GitHub' })).toHaveAttribute('href', settings);
 // With nothing left to pair, the menu still offers to add a repository on GitHub.
 await personal.getByRole('button', { name: /^GitHub repository/ }).click();
 await expect(personal.getByRole('menuitem', { name: 'Add repository…' })).toHaveAttribute('href', settings);
 await page.keyboard.press('Escape');
 status = 'pending';
 await page.reload();
 await expect(personal.getByText('The repository lists come back when the check finishes')).toBeVisible();
 await expect(personal.getByRole('button', { name: /^GitHub repository/ })).toHaveCount(0);
 expect(unexpected).toEqual([]); expect(errors).toEqual([]);
});

test('a repository added on GitHub in a new tab is offered for pairing when this tab is seen again', async ({ page, context }) => {
 const errors = capturePageErrors(page);
 let reads = 0, repositories = [{ id: 31, account_id: 22, full_name: 'alex/demo', private: false }];
 const mutations: unknown[] = [];
 const unexpected = await installApiFixture(page, ({ method, pathname }) => {
  if (pathname === '/api/v1/me') return { body: { id: 'alex', email: 'alex@example.test', name: 'Alex', username: 'alex', locale: 'en' } };
  if (pathname === '/api/v1/github/connections') { reads++; return { body: { enabled: true, identity: null, owners: [
   { namespace: { id: 'ns_alex', slug: 'alex', kind: 'user' }, connection: { ...personalConnection, repositories, bindings: [{ repository_id: 'local-demo', context_repo_id: 'context-demo', external_id: 31 }] },
     repositories: [{ id: 'local-demo', slug: 'demo', owner_username: 'alex' }, { id: 'local-new', slug: 'new', owner_username: 'alex' }],
     context_repos: [{ id: 'context-demo', repository_id: 'local-demo', git_remote_url: 'https://github.com/alex/demo' }, { id: 'context-new', repository_id: 'local-new', git_remote_url: 'https://github.com/alex/new.git' }], teams: [] },
  ] } }; }
  if (method === 'POST' && pathname === '/api/v1/github/connections/ns_alex') return { body: { saved: true } };
 });
 page.on('request', r => { if (r.method() === 'POST' && r.url().endsWith('/github/connections/ns_alex')) mutations.push(r.postDataJSON()); });
 await context.route('https://github.com/**', route => route.fulfill({ status: 200, contentType: 'text/html', body: '<title>GitHub</title>' }));
 await page.goto('/connect/github');
 const personal = page.getByRole('region', { name: 'alex', exact: true });
 // The CXTHub repository whose remote the installation cannot read yet is listed by name.
 const toAdd = personal.locator('.ds-box-dash');
 await expect(toAdd.getByText('alex/new · https://github.com/alex/new.git')).toBeVisible();
 await expect(personal.getByRole('heading', { name: 'Ready to pair' })).toHaveCount(0);
 // The keyboard reaches the last item of the menu, which opens GitHub in a new tab and keeps the choice.
 const picker = personal.getByRole('button', { name: /^GitHub repository/ });
 await picker.focus();
 await page.keyboard.press('ArrowUp');
 await expect(personal.getByRole('menuitem', { name: 'Add repository…' })).toBeFocused();
 const opened = context.waitForEvent('page');
 await page.keyboard.press('Enter');
 const github = await opened;
 await expect(picker).toHaveText(/Choose…/);
 // Saved on GitHub; this tab is seen again and reads the connections at once.
 repositories = [...repositories, { id: 32, account_id: 22, full_name: 'alex/new', private: true }];
 const before = reads;
 await github.close();
 await page.bringToFront();
 await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
 await expect.poll(() => reads).toBeGreaterThan(before);
 await expect(personal.getByRole('heading', { name: 'Ready to pair' })).toBeVisible();
 await expect(toAdd).toHaveCount(0);
 await personal.getByRole('button', { name: 'Pair alex/new' }).click();
 await expect.poll(() => mutations.length).toBe(1);
 expect(mutations[0]).toEqual({ generation: personalConnection.generation, action: 'bind', binding: { repository_id: 'local-new', context_repo_id: 'context-new', external_id: 32 } });
 expect(unexpected).toEqual([]); expect(errors).toEqual([]);
});

test('the tab GitHub sends back after saving says it can be closed, signed in or not', async ({ page }) => {
 const errors = capturePageErrors(page);
 let signedIn = false;
 const unexpected = await installApiFixture(page, ({ pathname }) => {
  if (pathname === '/api/v1/me') return signedIn ? { body: { id: 'alex', username: 'alex', locale: 'en' } } : { status: 401, body: { error: { code: 'unauthenticated', message: 'missing' } } };
 });
 await page.goto('/connect/github?result=updated');
 await expect(page.getByRole('heading', { name: 'Saved on GitHub' })).toBeVisible();
 await expect(page.getByText('You can close this tab.', { exact: false })).toBeVisible();
 await expect(page.getByRole('heading', { name: 'GitHub connections', exact: true })).toHaveCount(0);
 signedIn = true;
 await page.reload();
 await expect(page.getByRole('heading', { name: 'Saved on GitHub' })).toBeVisible();
 expect(unexpected).toEqual([]); expect(errors).toEqual([]);
});

test('a person agrees to what GitHub teams may give, and unlinks after being told what they lose', async ({ page }, testInfo) => {
 const errors = capturePageErrors(page), calls: { method: string; pathname: string; body?: unknown }[] = [];
 let identity: { external_id: number; login: string; team_access_at?: string } | null = { external_id: 99, login: 'jane-gh' };
 let teams = [{ organization_id: 'org', organization_name: 'Acme', team_id: 'team', team_name: 'Platform' }];
 const unexpected = await installApiFixture(page, ({ method, pathname, body }) => {
  if (pathname === '/api/v1/me') return { body: { id: 'jane', email: 'jane@example.test', name: 'Jane', username: 'jane', locale: 'en' } };
  if (pathname === '/api/v1/github/connections') return { body: { enabled: true, identity, identity_teams: teams, owners: [] } };
  if (!pathname.startsWith('/api/v1/github/')) return undefined;
  calls.push({ method, pathname, body });
  if (pathname === '/api/v1/github/identity/team-access') { identity = { ...identity!, team_access_at: '2026-12-22T00:00:00Z' }; return { body: { saved: true } }; }
  if (pathname === '/api/v1/github/identity' && method === 'DELETE') { identity = null; teams = []; return { body: { unlinked: true } }; }
  if (pathname === '/api/v1/github/requests') return { body: { url: '/connect/github?result=cancelled' } };
  return undefined;
 });
 await page.goto('/connect/github');
 const section = page.getByRole('region', { name: 'GitHub identity for collaboration' });
 await expect(section.getByText('This applies to you only if you agree.')).toBeVisible();
 await section.screenshot({ path: testInfo.outputPath('identity-verified-before.png') });
 await section.getByRole('button', { name: 'Agree' }).click();
 await expect(section.getByText('Saved. You agreed.')).toBeFocused();
 await expect(section.getByRole('button', { name: 'Agree' })).toHaveCount(0);

 // What is lost is said before anything is sent, and "Keep it connected" sends nothing.
 await section.getByRole('button', { name: 'Unlink @jane-gh' }).click();
 const sheet = page.getByRole('dialog', { name: 'Unlink @jane-gh?' });
 await expect(sheet).toContainText('you leave the teams you are in only through GitHub, and lose the repositories they gave you: Platform (Acme).');
 await expect(sheet).toContainText('your organizations, your sessions, your GitHub connections and signing in with GitHub stay.');
 for (const [name, width, height] of [['desktop', 1280, 900], ['phone', 390, 844]] as const) {
  await page.setViewportSize({ width, height });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy();
  await page.screenshot({ path: testInfo.outputPath(`unlink-${name}.png`) });
 }
 await sheet.getByRole('button', { name: 'Keep it connected' }).click();
 expect(calls.map(c => c.method)).toEqual(['POST']);
 await section.getByRole('button', { name: 'Unlink @jane-gh' }).click();
 await sheet.getByRole('button', { name: 'Unlink' }).click();
 await expect(section.getByText('The GitHub account is unlinked.')).toBeFocused();
 await expect(section.getByText('By verifying, you also agree to this')).toBeVisible();
 await section.screenshot({ path: testInfo.outputPath('identity-unlinked.png') });
 await section.getByRole('button', { name: 'Verify GitHub account' }).click();
 await expect(page).toHaveURL(/result=cancelled/);
 expect(calls).toMatchObject([{ method: 'POST', pathname: '/api/v1/github/identity/team-access' }, { method: 'DELETE', pathname: '/api/v1/github/identity' }, { method: 'POST', pathname: '/api/v1/github/requests', body: { team_access: true } }]);
 expect(unexpected).toEqual([]); expect(errors).toEqual([]);
});

test('a server from before unlinking verifies the account as before', async ({ page }) => {
 const started: unknown[] = [];
 let identity: { external_id: number; login: string } | null = null;
 await installApiFixture(page, ({ pathname, body }) => {
  if (pathname === '/api/v1/me') return { body: { id: 'jane', email: 'jane@example.test', name: 'Jane', username: 'jane', locale: 'en' } };
  if (pathname === '/api/v1/github/connections') return { body: { enabled: true, identity, owners: [] } };
  if (pathname === '/api/v1/github/requests') { started.push(body); identity = { external_id: 99, login: 'jane-gh' }; return { body: { url: '/connect/github?result=connected' } }; }
  return undefined;
 });
 await page.goto('/connect/github');
 const section = page.getByRole('region', { name: 'GitHub identity for collaboration' });
 await expect(section.getByText('By verifying, you also agree')).toHaveCount(0);
 await section.getByRole('button', { name: 'Verify GitHub account' }).click();
 await expect(section.getByText('@jane-gh')).toBeVisible();
 await expect(section.getByRole('button')).toHaveCount(0);
 expect(started).toEqual([{ namespace_id: '', installation_id: 0 }]);
});

test('coming back from GitHub signed in to another account names the verified one', async ({ page }) => {
 let identity: { external_id: number; login: string } | null = { external_id: 99, login: 'jane-gh' };
 await installApiFixture(page, ({ pathname }) => {
  if (pathname === '/api/v1/me') return { body: { id: 'jane', email: 'jane@example.test', name: 'Jane', username: 'jane', locale: 'en' } };
  if (pathname === '/api/v1/github/connections') return { body: { enabled: true, identity, identity_teams: [], owners: [] } };
  return undefined;
 });
 await page.goto('/connect/github?result=failed&reason=another_account');
 await expect(page.getByText('Your verified GitHub account here is @jane-gh, but you came back from GitHub signed in to another one. Sign in to GitHub as @jane-gh and start again, or unlink @jane-gh below first.')).toBeVisible();
 // Unlinked meanwhile, there is no account to name.
 identity = null;
 await page.reload();
 await expect(page.getByRole('button', { name: 'Verify GitHub account' })).toBeVisible();
 await expect(page.getByText('Your verified GitHub account here is')).toHaveCount(0);
});
