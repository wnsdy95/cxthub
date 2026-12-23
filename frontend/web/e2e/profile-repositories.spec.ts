import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import type { PublicRepository } from '../src/types';

const user = { id: 'profile-member', username: 'bob', name: 'Bob', email: 'bob@example.test', locale: 'en' };
const own: PublicRepository = { id: 'own', owner_username: 'bob', name: 'project', slug: 'project', visibility: 'private', created_at: '2026-10-01T00:00:00Z' };
const invited: PublicRepository = { ...own, id: 'invited', owner_username: 'alice' };
const team: PublicRepository = { ...own, id: 'team', owner_username: 'acme' };
const publicRepo: PublicRepository = { ...own, id: 'public', owner_username: 'alice', name: 'public-project', slug: 'public-project', visibility: 'public' };

async function profileFixture(page: Page, options: { anonymous?: boolean; failList?: boolean; repositories?: PublicRepository[] } = {}) {
  const state = { failList: options.failList ?? false, repositories: options.repositories ?? [own, invited, team] };
  const reads: string[] = [];
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (method !== 'GET') return undefined;
    reads.push(pathname);
    if (pathname === '/api/v1/me') return options.anonymous ? { status: 401, body: {} } : { body: user };
    if (pathname === '/api/v1/repositories') return state.failList
      ? { status: 403, body: { error: { message: 'Cannot load repositories' } } }
      : { body: state.repositories };
    if (pathname === '/api/v1/public/namespaces/bob') return { body: { kind: 'user', user, repositories: state.repositories.filter(repository => repository.id === own.id) } };
    if (pathname === '/api/v1/public/namespaces/alice') return { body: { kind: 'user', user: { ...user, id: 'alice', username: 'alice', name: 'Alice' }, repositories: [publicRepo] } };
    return undefined;
  });
  return { state, reads, unexpected };
}

test('own profile lists owned, invited and team repositories with owner-qualified names', async ({ page }, testInfo) => {
  const errors = capturePageErrors(page);
  const fixture = await profileFixture(page);
  await page.goto('/bob');
  await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText(['bob/project', 'alice/project', 'acme/project']);
  await expect(page.locator('#profile-repositories .ds-count')).toHaveText('3');
  await page.screenshot({ path: testInfo.outputPath('profile-repositories-desktop.png'), fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText(['bob/project', 'alice/project', 'acme/project']);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await page.screenshot({ path: testInfo.outputPath('profile-repositories-mobile.png'), fullPage: true });
  expect(fixture.reads.filter(pathname => pathname === '/api/v1/repositories')).toHaveLength(1);
  expect(fixture.unexpected).toEqual([]);
  expect(errors).toEqual([]);
});

test('a member with no owned repositories still sees invited repositories and the canonical destination', async ({ page }) => {
  const fixture = await profileFixture(page, { repositories: [invited] });
  await page.goto('/bob');
  await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText('alice/project');
  await expect(page.getByText('No repositories yet.', { exact: true })).toHaveCount(0);
  await page.route('**/api/v1/repos?**', route => route.fulfill({ json: [] }));
  await page.route('**/api/v1/repositories/invited/members', route => route.fulfill({ json: [] }));
  await page.locator('.ds-card:not(.ds-sk *)').getByRole('link').click();
  await expect(page).toHaveURL(/\/alice\/project$/);
  expect(fixture.unexpected).toEqual([]);
});

for (const anonymous of [false, true]) {
  test(`${anonymous ? 'anonymous' : 'signed-in'} visitors only see the public profile repositories`, async ({ page }) => {
    const fixture = await profileFixture(page, { anonymous });
    await page.goto('/alice');
    await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText('alice/public-project');
    expect(fixture.reads).not.toContain('/api/v1/repositories');
    expect(fixture.unexpected).toEqual([]);
  });
}

test('switching to another profile never renders the cached private membership list', async ({ page }) => {
  const fixture = await profileFixture(page);
  await page.goto('/bob');
  await expect(page.locator('.ds-card:not(.ds-sk *)')).toHaveCount(3);
  await page.evaluate(() => {
    history.pushState({}, '', '/alice');
    window.dispatchEvent(new PopStateEvent('popstate'));
  });
  await expect(page.locator('.acct-cols > aside .ds-mono')).toHaveText('alice');
  await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText('alice/public-project');
  expect(fixture.unexpected).toEqual([]);
});

test('accepting an invitation replaces an in-flight pre-membership repository list', async ({ page }) => {
  const fixture = await profileFixture(page, { repositories: [] });
  let releaseInitial!: () => void;
  const initialResponse = new Promise<void>(resolve => { releaseInitial = resolve; });
  let requestedInitial!: () => void;
  const initialRequest = new Promise<void>(resolve => { requestedInitial = resolve; });
  let repositoryReads = 0;
  await page.route('**/api/v1/repositories', async route => {
    repositoryReads++;
    if (repositoryReads === 1) {
      requestedInitial();
      await initialResponse;
      await route.fulfill({ json: [] });
      return;
    }
    await route.fulfill({ json: [invited] });
  });
  await page.route('**/api/v1/invites/member-invitation/accept', async route => {
    await initialRequest;
    fixture.state.repositories = [invited];
    await route.fulfill({ json: invited });
  });
  await page.route('**/api/v1/repos?**', route => route.fulfill({ json: [] }));
  await page.route('**/api/v1/repositories/invited/members', route => route.fulfill({ json: [] }));
  const accepted = page.waitForResponse(response => response.url().endsWith('/invites/member-invitation/accept'));
  try {
    await page.goto('/invite/member-invitation');
    // Leaving the card while it is joining asks for the repositories before the membership is there.
    await page.locator('.app-bar-logo').click();
    await (await accepted).finished();
    await expect.poll(() => repositoryReads).toBe(2);
    await expect(page).toHaveURL(/\/alice\/project$/);
    const staleResponse = page.waitForResponse(response => response.url().endsWith('/api/v1/repositories'));
    releaseInitial();
    await (await staleResponse).finished();
    await page.getByRole('button', { name: /, Profile menu$/ }).click();
    await page.getByRole('link', { name: 'My profile', exact: true }).click();
    await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText('alice/project');
    expect(repositoryReads).toBe(2);
    expect(fixture.unexpected).toEqual([]);
  } finally {
    releaseInitial();
  }
});

test('repository loading is not displayed as an empty membership list', async ({ page }) => {
  await profileFixture(page, { repositories: [invited] });
  let release!: () => void;
  const pending = new Promise<void>(resolve => { release = resolve; });
  await page.route('**/api/v1/repositories', async route => {
    await pending;
    await route.fulfill({ json: [invited] });
  });
  try {
    await page.goto('/bob');
    await expect(page.locator('main .ds-sk .ds-cards')).toBeVisible();
    await expect(page.getByRole('status')).toHaveText('Loading');
    await expect(page.getByText('No repositories yet.', { exact: true })).toHaveCount(0);
    await expect(page.locator('#profile-repositories .ds-count')).toHaveText('');
  } finally {
    release();
  }
  await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText('alice/project');
});

test('repository lookup failures are explicit and retryable rather than silently showing only owned repositories', async ({ page }) => {
  const fixture = await profileFixture(page, { failList: true });
  await page.goto('/bob');
  await expect(page.getByRole('alert')).toContainText('Could not load your repositories.', { timeout: 15_000 });
  await expect(page.locator('.ds-card:not(.ds-sk *)')).toHaveCount(0);
  await expect(page.locator('#profile-repositories .ds-count')).toHaveCount(0);
  fixture.state.failList = false;
  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText(['bob/project', 'alice/project', 'acme/project']);
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(fixture.unexpected).toEqual([]);
});
