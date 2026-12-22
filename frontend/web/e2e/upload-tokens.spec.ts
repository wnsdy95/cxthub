import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';

type Token = { id: string; user_id: string; name: string; hint: string; created_at: string; last_used_at?: string; last_machine?: string };

async function uploadTokenFixture(page: Page) {
  const user = { id: 'account-user', username: 'alice', name: 'Alice', nickname: '', email: 'alice@example.test', locale: 'en', show_token_activity: true, created_at: '2026-01-01T00:00:00Z' };
  const repository = { id: 'ws_1', name: 'tool', slug: 'tool', owner_id: user.id, owner_username: 'alice', visibility: 'private', created_at: user.created_at };
  const tokens: Token[] = [{ id: 'upt_' + 'a'.repeat(32), user_id: user.id, name: 'CI: main', hint: 'deadbeef', created_at: '2026-11-01T00:00:00Z', last_used_at: '2026-12-01T09:30:00Z', last_machine: 'runner-7' }];
  const made: string[] = [];
  const revoked: string[] = [];
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (pathname === '/api/v1/me') return { body: user };
    if (pathname === '/api/v1/repositories') return { body: [repository] };
    if (pathname === '/api/v1/me/upload-tokens' && method === 'GET') return { body: tokens };
    if (pathname === '/api/v1/github/connections') return { body: { enabled: false, identity: null, owners: [] } };
    if (['/api/v1/organizations', '/api/v1/enterprises', '/api/v1/me/cli-tokens', '/api/v1/me/sessions', '/api/v1/me/mcp-applications', '/api/v1/me/audit'].includes(pathname)) return { body: [] };
    if (pathname === '/api/v1/me/enterprise-join-requests') return { body: { incoming: [], sent: [] } };
    return undefined;
  });
  await page.route('**/api/v1/me/upload-tokens**', async (route) => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    if (request.method() === 'POST') {
      const { name } = request.postDataJSON();
      made.push(name);
      const token = { id: 'upt_' + 'b'.repeat(32), user_id: user.id, name, hint: '0123abcd', created_at: '2026-12-06T00:00:00Z' };
      tokens.unshift(token);
      await route.fulfill({ json: { ...token, token: 'cxt_up_' + '5'.repeat(56) + '0123abcd' } });
      return;
    }
    if (request.method() === 'DELETE') {
      const id = decodeURIComponent(pathname.split('/').at(-1)!);
      revoked.push(id);
      tokens.splice(tokens.findIndex((token) => token.id === id), 1);
      await route.fulfill({ json: { status: 'revoked' } });
      return;
    }
    await route.fallback();
  });
  return { unexpected, made, revoked };
}

test('account settings make an upload token, show it once with how to use it, and revoke one', async ({ page }, testInfo) => {
  const errors = capturePageErrors(page);
  const fixture = await uploadTokenFixture(page);
  await page.goto('/settings/account');
  const section = page.getByRole('region', { name: 'Upload tokens', exact: true });
  await expect(section).toBeVisible();
  await expect(section).toContainText('CI: main');
  await expect(section).toContainText('runner-7');
  const make = section.getByRole('button', { name: 'Make token', exact: true });
  await expect(make).toBeDisabled();
  await section.getByLabel('Name', { exact: true }).fill('Claude cloud: tool');
  await make.click();
  await expect(section.getByText('This token is shown only now.', { exact: false })).toBeVisible();
  await expect(section).toContainText('cxt_up_' + '5'.repeat(56) + '0123abcd');
  await expect(section.locator('.ds-steps .ds-dl')).toContainText(new URL(page.url()).host);
  await expect(section.locator('.ds-steps .ds-dl')).toContainText('Cxt-Upload-Token');
  await expect(section).toContainText(`cd tool && cxt setup ${new URL(page.url()).origin}/alice/tool`);
  await expect(section).toContainText('CXT_UPLOAD_TOKEN=cxt_up_');
  expect(fixture.made).toEqual(['Claude cloud: tool']);
  await page.screenshot({ path: testInfo.outputPath('upload-token-made.png'), fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await section.locator('.ds-rows > li', { hasText: 'CI: main' }).getByRole('button', { name: 'Revoke CI: main', exact: true }).click();
  expect(fixture.revoked).toEqual([]);
  await section.getByRole('group').getByRole('button', { name: 'Revoke', exact: true }).click();
  await expect(section).not.toContainText('runner-7');
  expect(fixture.revoked).toEqual(['upt_' + 'a'.repeat(32)]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});
