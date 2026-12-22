import { test, expect } from '@playwright/test';
import { installApiFixture, type ApiRequest, type ApiResponse } from './api-fixture';
import { expectAccessible } from './axe';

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
      return { body: { scope: 'repository', plan: 'free', current_bytes: 0.4 * GiB, limit_bytes: GiB, state: 'active', repository_bytes: 0.4 * GiB, space_visible: false, can_upgrade: true } };
    }
    return base(request);
  });
  await page.goto('/alice/cxthub?tab=settings');
  const storage = page.getByRole('region', { name: 'Storage', exact: true });
  await expect(storage).toContainText('0.4 GiB of 1 GiB used · Free plan');
  await expect(storage).toContainText("This limit is this repository's own");
  await expect(storage.getByRole('meter')).toHaveAttribute('aria-valuemax', String(GiB));
  await expect(storage.getByRole('link', { name: 'Billing' })).toHaveAttribute('href', '/settings/billing');
  // The settings tab names every control: the slug, the webhook and each policy have a visible label.
  await page.getByRole('listitem').filter({ hasText: 'Change URL (slug)' }).getByRole('button', { name: 'Change', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Change URL (slug)', exact: true })).toHaveValue('cxthub');
  await expect(page.getByLabel('Notification webhook', { exact: true })).toBeVisible();
  await expectAccessible(page, 'the repository settings tab');
  expect(reads.length).toBeGreaterThan(0);
  expect(unexpected).toEqual([]);
});

test('a repository of a space on Pro says its limit is shared by the space', async ({ page }) => {
  const unexpected = await installApiFixture(page, (request) => {
    if (request.pathname === `/api/v1/repositories/${repository.id}/storage`) {
      return { body: { scope: 'space', plan: 'pro', current_bytes: 12 * GiB, limit_bytes: 30 * GiB, state: 'active', repository_bytes: 2 * GiB, space_visible: true, can_upgrade: true } };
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
        grace_until: '2026-12-13T00:00:00Z', grace_limit_bytes: 10 * GiB, space_visible: false, can_upgrade: true } };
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

test('an owner who may not read the space learns only that the limit is shared, and what the repository holds', async ({ page }) => {
  const unexpected = await installApiFixture(page, (request) => {
    if (request.pathname === `/api/v1/repositories/${repository.id}/storage`) {
      return { body: { scope: 'space', plan: 'pro', current_bytes: 0, limit_bytes: 0, state: 'active', repository_bytes: 4 * 2 ** 20, space_visible: false, can_upgrade: false } };
    }
    return base(request);
  });
  await page.goto('/alice/cxthub?tab=settings');
  const storage = page.getByRole('region', { name: 'Storage', exact: true });
  await expect(storage).toContainText('This repository holds 4 MiB · Pro plan');
  await expect(storage).toContainText("Only the space's user, or the organization's owners and admins, see how much they hold together.");
  await expect(storage.getByRole('meter')).toHaveCount(0);
  await expect(storage.getByRole('link', { name: 'Billing' })).toHaveCount(0);
  expect(unexpected).toEqual([]);
});
