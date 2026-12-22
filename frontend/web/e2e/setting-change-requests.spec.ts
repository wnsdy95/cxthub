import { expect, test } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { en } from '../src/i18n/locales/en';

// A member who may not change an organization's policies asks those who may. The page sends what was chosen, says
// it was sent, and tells the limit in words. An owner, who may change every policy, is offered no request.

const member = { id: 'member-id', username: 'mia', name: 'Mia', email: 'mia@example.test', locale: 'en' };
const organization = { id: 'ent_0123456789abcdef0123456789abcdef', namespace_id: 'ns-acme', name: 'Acme Corporation', slug: 'acme', created_by: 'owner-id', created_at: '2026-01-01T00:00:00Z' };
const policy = { organization_id: organization.id, repository_creation: 'admins', default_repository_visibility: 'private', default_repository_role: '', allow_public_repositories: false };

for (const role of ['member', 'owner'] as const) {
  test(`an organization ${role} ${role === 'member' ? 'asks for a policy change by e-mail' : 'is offered no request'}`, async ({ page }) => {
    const errors = capturePageErrors(page);
    const sent: unknown[] = [];
    let answer: { status: number; body: unknown } | null = null;
    const unexpected = await installApiFixture(page, (request) => {
      const { method, pathname } = request;
      if (pathname === '/api/v1/me') return { body: member };
      if (pathname === `/api/v1/public/namespaces/${organization.slug}`) return { body: { kind: 'organization', ...organization, repositories: [] } };
      if (pathname === '/api/v1/organizations' && method === 'GET') return { body: [{ ...organization, effective_role: role }] };
      if (pathname === `/api/v1/organizations/${organization.id}`) return { body: organization };
      if (pathname === `/api/v1/organizations/${organization.id}/members`) return { body: [{ organization_id: organization.id, user_id: member.id, role, user: member, created_at: organization.created_at }] };
      if (pathname === `/api/v1/organizations/${organization.id}/policy`) return { body: policy };
      if (pathname === `/api/v1/organizations/${organization.id}/effective-policy`) return { body: policy };
      if (pathname === `/api/v1/organizations/${organization.id}/repositories` || pathname === '/api/v1/repositories') return { body: [] };
      if (pathname === `/api/v1/organizations/${organization.id}/setting-requests` && method === 'POST') {
        sent.push(request.body);
        return answer ?? { body: { id: 'scr_0123456789abcdef0123456789abcdef', kind: 'organization', target_id: organization.id, ...(request.body as object), created_at: '2026-12-05T00:00:00Z' } };
      }
      return undefined;
    });
    await page.goto(`/${organization.slug}?tab=policies`);
    await expect(page.locator('main .ds-form .ds-field').first()).toBeVisible();
    const form = page.locator('form.setting-change-request');
    if (role === 'owner') {
      await expect(page.getByRole('button', { name: en.common.save, exact: true })).toBeVisible();
      await expect(form).toHaveCount(0);
      expect(unexpected).toEqual([]);
      return;
    }
    await expect(form.getByRole('heading', { name: en.settingRequest.title })).toBeVisible();
    await form.getByLabel(en.settingRequest.setting).selectOption('allow_public_repositories');
    await form.getByLabel(en.settingRequest.value).selectOption('true');
    await form.getByLabel(en.settingRequest.message).fill('We want to publish the docs.');
    await form.getByRole('button', { name: en.settingRequest.send }).click();
    await expect(form.getByRole('status')).toHaveText(en.settingRequest.sent);
    expect(sent).toEqual([{ setting: 'allow_public_repositories', value: 'true', message: 'We want to publish the docs.' }]);
    await expect(form.getByLabel(en.settingRequest.message)).toHaveValue('');

    // The limit, and a note past 500 characters, which is not sent.
    answer = { status: 429, body: { error: { code: 'rate_limited', message: 'Too many requests' } } };
    await form.getByRole('button', { name: en.settingRequest.send }).click();
    await expect(form.getByRole('alert').getByText(en.settingRequest.rateLimited, { exact: true })).toBeVisible();
    await form.getByLabel(en.settingRequest.message).fill('x'.repeat(501));
    await expect(form.getByRole('button', { name: en.settingRequest.send })).toBeDisabled();
    expect(sent).toHaveLength(2);
    expect(errors).toEqual([]);
    expect(unexpected).toEqual([]);
  });
}

// The e-mail carries no note: its link opens the request in the app, where a recipient reads it after signing in.
test('a recipient reads the request, with its note, from the e-mail\'s link', async ({ page }) => {
  const errors = capturePageErrors(page);
  const id = 'scr_0123456789abcdef0123456789abcdef';
  let found = true;
  const unexpected = await installApiFixture(page, (request) => {
    if (request.pathname === '/api/v1/me') return { body: member };
    if (request.pathname === `/api/v1/setting-requests/${id}`) {
      return found
        ? { body: { id, kind: 'organization', target_id: organization.id, target_name: 'acme', target_path: '/acme?tab=policies', setting: 'allow_public_repositories', value: 'true', message: 'We want to <b>publish</b> the docs.\nThanks', requester_username: 'mia', created_at: '2026-12-05T10:00:00Z' } }
        : { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };
    }
    return undefined;
  });
  await page.goto(`/settings/requests/${id}`);
  await expect(page.getByRole('heading', { name: en.settingRequest.pageTitle })).toBeVisible();
  await expect(page.locator('main')).toContainText('@mia asked to change “Allow public repositories” of acme to “Yes”.');
  // The note is text, shown as written.
  await expect(page.locator('.setting-change-note')).toHaveText('We want to <b>publish</b> the docs.\nThanks');
  await expect(page.getByRole('link', { name: en.settingRequest.pageOpen })).toHaveAttribute('href', '/acme?tab=policies');

  found = false;
  await page.reload();
  await expect(page.getByRole('alert')).toContainText(en.settingRequest.pageMissing);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});
