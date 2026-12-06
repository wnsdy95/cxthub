import { test, expect } from '@playwright/test';
import { installApiFixture, type ApiRequest, type ApiResponse } from './api-fixture';

const GiB = 2 ** 30;
const repository = { id: 'repository-storage', name: 'cxthub', slug: 'cxthub', owner_id: 'owner', effective_role: 'owner', owner_username: 'alice', visibility: 'private' };

function base({ method, pathname }: ApiRequest): ApiResponse | undefined {
  if (method !== 'GET') return undefined;
  if (pathname === '/api/v1/me') return { body: { id: 'owner', username: 'alice', locale: 'en', email: 'alice@example.test' } };
  if (pathname === '/api/v1/repositories') return { body: [repository] };
  if (pathname.endsWith('/members')) return { body: [{ repository_id: repository.id, user_id: 'owner', role: 'owner' }] };
  if (pathname.endsWith('/invites')) return { body: [] };
  if (pathname === '/api/v1/repos') return { body: [{ id: 'repo-storage', remote_url: 'https://cxthub.io/alice/cxthub', default_branch: 'main' }] };
  // The settings tab's team settings and secrets: none stored.
  if (pathname.includes('/settings/') || pathname.endsWith('/secrets')) return { body: null };
  return undefined;
}

test('the settings tab says how much of its own Free limit the repository uses', async ({ page }) => {
  const reads: string[] = [];
  const unexpected = await installApiFixture(page, (request) => {
    if (request.pathname === `/api/v1/repositories/${repository.id}/storage`) {
      reads.push(request.pathname);
      return { body: { scope: 'repository', plan: 'free', current_bytes: 0.4 * GiB, limit_bytes: GiB, state: 'active', repository_bytes: 0.4 * GiB } };
    }
    return base(request);
  });
  await page.goto('/alice/cxthub?tab=settings');
  const storage = page.getByRole('region', { name: 'Storage', exact: true });
  await expect(storage).toContainText('0.4 GiB of 1 GiB used · Free plan');
  await expect(storage).toContainText("This limit is this repository's own");
  await expect(storage.getByRole('meter')).toHaveAttribute('aria-valuemax', String(GiB));
  await expect(storage.getByRole('link', { name: 'Billing' })).toHaveAttribute('href', '/settings/billing');
  expect(reads.length).toBeGreaterThan(0);
  expect(unexpected).toEqual([]);
});

test('a repository of a space on Pro says its limit is shared by the space', async ({ page }) => {
  const unexpected = await installApiFixture(page, (request) => {
    if (request.pathname === `/api/v1/repositories/${repository.id}/storage`) {
      return { body: { scope: 'space', plan: 'pro', current_bytes: 12 * GiB, limit_bytes: 30 * GiB, state: 'active', repository_bytes: 2 * GiB } };
    }
    return base(request);
  });
  await page.goto('/alice/cxthub?tab=settings');
  const storage = page.getByRole('region', { name: 'Storage', exact: true });
  await expect(storage).toContainText('12 GiB of 30 GiB used · Pro plan');
  await expect(storage).toContainText('shared by all repositories in this repository\'s space');
  await expect(storage).toContainText('This repository holds 2 GiB of it.');
  expect(unexpected).toEqual([]);
});

test('the repository page tells its owners that the repository is past its limit, and until when it takes uploads', async ({ page }) => {
  const unexpected = await installApiFixture(page, (request) => {
    if (request.pathname === `/api/v1/repositories/${repository.id}/storage`) {
      return { body: { scope: 'repository', plan: 'free', current_bytes: 3 * GiB, limit_bytes: GiB, state: 'grace', repository_bytes: 3 * GiB,
        grace_until: '2026-12-13T00:00:00Z', grace_limit_bytes: 10 * GiB } };
    }
    return base(request);
  });
  await page.goto('/alice/cxthub');
  const notice = page.locator('.storage-notice');
  await expect(notice).toContainText('This repository holds 3 GiB, more than the 1 GiB of its Free plan.');
  await expect(notice).toContainText('up to 10 GiB in all');
  await expect(notice.getByRole('link', { name: 'Billing' })).toHaveAttribute('href', '/settings/billing');
  await page.goto('/alice/cxthub?tab=settings');
  await expect(page.getByRole('region', { name: 'Storage', exact: true })).toContainText('Past its limit, with a grace');
  expect(unexpected).toEqual([]);
});
