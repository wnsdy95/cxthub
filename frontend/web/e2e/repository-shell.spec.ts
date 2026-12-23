import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture, openDetails } from './api-fixture';

async function repositoryFixture(page: Page, anonymous = false) {
  const user = { id: 'owner', username: 'alice', name: 'Alice', locale: 'en' };
  const repositories = [
    { id: 'repo-main', owner_username: 'alice', name: 'cxthub', slug: 'cxthub', visibility: 'public', owner_id: user.id, effective_role: 'owner' },
    { id: 'repo-org', owner_username: 'acme', name: 'cxthub', slug: 'cxthub', visibility: 'private', owner_id: user.id, effective_role: 'owner' },
    { id: 'repo-other', owner_username: 'alice', name: 'design-system', slug: 'design-system', visibility: 'private', owner_id: user.id, effective_role: 'owner' },
  ];
  const reads: string[] = [];
  const unexpected = await installApiFixture(page, ({ method, pathname, searchParams }) => {
    if (method !== 'GET') return undefined;
    reads.push(pathname);
    if (pathname === '/api/v1/me') return anonymous ? { status: 401, body: {} } : { body: user };
    if (pathname === '/api/v1/repositories') return { body: repositories };
    if (pathname === '/api/v1/public/namespaces/alice') return { body: { kind: 'user', user, repositories: repositories.filter(entry => entry.owner_username === 'alice') } };
    if (pathname === '/api/v1/public/repositories/alice/cxthub') return { body: repositories[0] };
    if (pathname === '/api/v1/repos') return { body: [{
      id: searchParams.get('repository'), default_branch: 'main',
      description: 'Git for AI context. Keep conversations, memory and team defaults together.',
      topics: ['context', 'collaboration'], remote_url: '',
    }] };
    if (/\/repositories\/[^/]+\/members$/.test(pathname)) return { body: [{ user_id: user.id, role: 'owner', user }] };
    const match = pathname.match(/^\/api\/v1\/repos\/([^/]+)\/(.+)$/);
    if (!match) return undefined;
    const resource = match[2];
    if (resource.startsWith('settings/') || resource === 'secrets') return { body: null };
    return undefined;
  });
  return { repositories, reads, unexpected };
}

test('repository name opens searchable switching with keyboard, history and outside dismissal', async ({ page }, testInfo) => {
  const errors = capturePageErrors(page);
  const fixture = await repositoryFixture(page);
  await page.goto('/alice/cxthub');
  await expect(page.locator('.app-tabs [aria-current="page"]')).toHaveText('Sessions');
  await expect(page.locator('.app-side-left, .repository-list')).toHaveCount(0);
  const trigger = page.getByRole('button', { name: /, Switch repository$/ });
  await expect(trigger).toContainText('cxthub');
  await trigger.click();
  const search = page.getByRole('combobox', { name: 'Search repositories' });
  const menu = page.getByRole('dialog', { name: 'Switch repository' });
  await expect(search).toBeFocused();
  await expect(menu.getByRole('option', { selected: true })).toHaveAttribute('title', 'alice/cxthub · Public');
  await page.screenshot({ path: testInfo.outputPath('repository-switcher.png'), fullPage: true });
  await search.fill('missing');
  await expect(menu.getByRole('option')).toHaveCount(0);
  await search.press('ArrowDown');
  await search.press('Enter');
  await expect(page).toHaveURL(/\/alice\/cxthub$/);
  await search.fill('acme/cxt');
  await expect(menu.getByRole('option')).toHaveCount(1);
  await search.press('Enter');
  await expect(page).toHaveURL(/\/acme\/cxthub$/);
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await page.goBack();
  await expect(page).toHaveURL(/\/alice\/cxthub$/);
  await trigger.click();
  await search.press('ArrowDown');
  await search.press('ArrowDown');
  await search.press('ArrowUp');
  await search.press('Enter');
  await expect(page).toHaveURL(/\/acme\/cxthub$/);
  await trigger.click();
  await search.press('Escape');
  await expect(trigger).toBeFocused();
  await expect(trigger).toHaveAttribute('aria-expanded', 'false');
  await trigger.click();
  await page.mouse.click(1000, 600);
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await trigger.click();
  await page.getByRole('option', { name: /^design-system alice/ }).click();
  await expect(page).toHaveURL(/\/alice\/design-system$/);
  await page.reload();
  await expect(trigger).toContainText('design-system');
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('profile plus menu opens a dedicated repository page and preserves creation failures', async ({ page }, testInfo) => {
  const errors = capturePageErrors(page);
  const fixture = await repositoryFixture(page);
  await page.route('**/api/v1/repositories', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    const { name } = route.request().postDataJSON();
    if (name === 'taken') return route.fulfill({ status: 409, json: { error: { message: 'Repository name already taken' } } });
    const created = { ...fixture.repositories[0], id: 'created', name, slug: name };
    fixture.repositories.push(created);
    await route.fulfill({ json: created });
  });
  await page.goto('/alice');
  await page.getByRole('button', { name: 'Create new', exact: true }).click();
  await page.screenshot({ path: testInfo.outputPath('profile-create-menu.png'), fullPage: true });
  await page.getByRole('link', { name: 'New repository', exact: true }).click();
  await expect(page).toHaveURL(/\/settings\/repositories\/new$/);
  await expect(page.getByRole('heading', { name: 'New repository' })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  const input = page.getByRole('textbox', { name: 'New repository name', exact: true });
  const submit = page.getByRole('button', { name: 'Create', exact: true });
  await expect(input).toHaveAttribute('maxlength', '64');
  await expect(submit).toBeDisabled();
  await input.fill('bad/name');
  await expect(submit).toBeDisabled();
  await input.fill('taken');
  await submit.click();
  await expect(page.getByRole('alert')).toContainText('already taken');
  await expect(input).toHaveValue('taken');
  await input.fill('new-project');
  await submit.click();
  await expect(page).toHaveURL(/\/alice\/new-project$/);
  await expect(page.getByRole('button', { name: 'Switch repository' })).toContainText('new-project');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await page.getByRole('button', { name: 'Switch repository' }).click();
  await expect(page.locator('.app-switch form')).toHaveCount(0);
  await page.getByRole('combobox', { name: 'Search repositories' }).press('Escape');
  await page.getByRole('link', { name: 'alice', exact: true }).click();
  await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono').filter({ hasText: 'new-project' })).toBeVisible();
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('the details are a view of the side menu, in the address, opened without reading the sessions again', async ({ page }, testInfo) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  const errors = capturePageErrors(page);
  const fixture = await repositoryFixture(page);
  await page.goto('/alice/cxthub?tab=sessions&show=all');
  const sessionReads = () => fixture.reads.filter(path => path.endsWith('/anchored-sessions')).length;
  await expect.poll(sessionReads).toBeGreaterThan(0);
  await page.waitForLoadState('networkidle');
  const reads = sessionReads();
  const panel = page.getByRole('region', { name: 'Repository details' });
  await expect(panel).toHaveCount(0);
  await openDetails(page);
  await expect(page).toHaveURL(/\?tab=sessions&show=details$/);
  await expect(panel).toContainText('Team defaults');
  await expect(panel).toContainText('.cxtsecrets');
  // Nothing is set: the panel says what the secrets are for instead of offering to save them.
  await expect(panel).toContainText('Values listed here are masked before a conversation is uploaded.');
  await expect(panel.getByRole('button', { name: 'Save locally' })).toHaveCount(0);
  await expect(page.locator('.app-tabs [aria-current="page"]')).toHaveText('Sessions');
  await page.screenshot({ path: testInfo.outputPath('repository-details.png'), fullPage: true });
  expect(sessionReads()).toBe(reads);
  await page.reload();
  await expect(panel).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(/show=all$/);
  await expect(panel).toHaveCount(0);

  // The menu beside the content closes and stays closed on reload.
  const menu = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' });
  const button = page.getByRole('button', { name: 'Menu', exact: true });
  await expect(button).toHaveAttribute('aria-expanded', 'true');
  const before = (await page.locator('main').boundingBox())!;
  await button.click();
  await expect(menu).toBeHidden();
  await expect(button).toHaveAttribute('aria-expanded', 'false');
  expect((await page.locator('main').boundingBox())!.width).toBeGreaterThan(before.width + 200);
  await page.reload();
  await expect(page.locator('main')).toBeVisible();
  await expect(menu).toBeHidden();
  await button.click();
  await expect(menu).toBeVisible();
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('signed-in public nonmembers retain accessible mobile header controls', async ({ page }) => {
  const fixture = await repositoryFixture(page);
  fixture.repositories.splice(0, 1);
  await page.route('**/api/v1/public/repositories/alice/cxthub', route => route.fulfill({ json: {
    id: 'public-other', owner_username: 'alice', name: 'cxthub', slug: 'cxthub', visibility: 'public',
  } }));
  for (const width of [375, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await page.goto('/alice/cxthub');
    const header = page.locator('.app-bar');
    await expect(header).toBeVisible();
    const trigger = header.getByRole('button', { name: /, Switch repository$/ });
    expect((await trigger.boundingBox())!.width).toBeGreaterThan(40);
    await trigger.click();
    await expect(page.getByRole('combobox', { name: 'Search repositories' })).toBeFocused();
    await page.keyboard.press('Escape');
    await header.getByRole('button', { name: 'Create new', exact: true }).click();
    await expect(page.getByRole('link', { name: 'New repository', exact: true })).toBeVisible();
    await page.keyboard.press('Escape');
    await header.getByRole('button', { name: /, Profile menu$/ }).click();
    await expect(page.getByRole('link', { name: 'Account settings', exact: true })).toBeVisible();
    await page.keyboard.press('Escape');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
  expect(fixture.unexpected).toEqual([]);
});

test('public guests see only About and cannot list private repositories or team assets', async ({ page }) => {
  const fixture = await repositoryFixture(page, true);
  await page.goto('/alice/cxthub');
  await openDetails(page);
  const panel = page.getByRole('region', { name: 'Repository details' });
  await expect(panel).toContainText('About');
  await expect(panel).not.toContainText('Team defaults');
  await expect(panel).not.toContainText('.cxtsecrets');
  await expect(page.getByRole('button', { name: 'Switch repository' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Create new', exact: true })).toHaveCount(0);
  expect(fixture.reads).not.toContain('/api/v1/repositories');
  expect(fixture.reads.some(path => /\/(settings\/|secrets$)/.test(path))).toBe(false);
  expect(fixture.unexpected).toEqual([]);
});

for (const width of [390, 900]) {
  test(`repository switcher and details fit ${width}px without page overflow`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width, height: 844 });
    const fixture = await repositoryFixture(page);
    fixture.repositories[0].name = 'cxthub-repository-with-a-very-long-display-name';
    await page.goto('/alice/cxthub');
    await page.getByRole('button', { name: 'Switch repository' }).click();
    const bounds = await page.getByRole('dialog', { name: 'Switch repository' }).boundingBox();
    expect(bounds!.x).toBeGreaterThanOrEqual(0);
    expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(width);
    await page.screenshot({ path: testInfo.outputPath(`repository-menu-${width}.png`), fullPage: true });
    await page.getByRole('combobox', { name: 'Search repositories' }).press('Escape');
    // Here the menu is a drawer over the page. It takes the focus, and Escape gives it back to its button.
    const button = page.getByRole('button', { name: 'Menu', exact: true });
    const menu = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' });
    await expect(menu).toBeHidden();
    await button.click();
    await expect(menu).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
    await expect(button).toBeFocused();
    // Following a link closes it.
    await openDetails(page);
    await expect(menu).toBeHidden();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    expect(fixture.unexpected).toEqual([]);
  });
}
