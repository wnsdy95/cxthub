import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { DEFAULT_CATALOG, type BillingOverview } from '../src/billing';

const user = { id: 'billing-user', username: 'alice', name: 'Alice', nickname: '', email: 'alice@example.test', locale: 'en', show_token_activity: true, created_at: '2026-01-01T00:00:00Z' };
const GiB = 2 ** 30;

const free: BillingOverview = {
  entitlement: { tier: 'free', quantity: 1, seats: 0, unlimited_seats: true, storage_bytes: GiB },
  subscription: null,
  next_billing_at: null,
  ends_at: null,
  pending_approval: false,
  seats: { used: 8, limit: 0, unlimited: true },
  spaces: [
    { namespace_id: 'ns-user', slug: 'alice', kind: 'user', plan: 'free', current_bytes: 1.5 * GiB, limit_bytes: GiB, state: 'read_only' },
    { namespace_id: 'ns-org', slug: 'acme', kind: 'organization', plan: 'free', current_bytes: 0.25 * GiB, limit_bytes: GiB, state: 'active' },
  ],
  promotion_eligible: true,
  promotion_until: '2026-12-31T23:59:59Z',
};

const pro: BillingOverview = {
  ...free,
  entitlement: { tier: 'pro', quantity: 4, seats: 4, storage_bytes: 100 * GiB, subscription_id: 'I-TEST1' },
  subscription: { provider: 'paypal', subscription_id: 'I-TEST1', tier: 'pro', interval: 'monthly', quantity: 4, status: 'ACTIVE', current_period_end: '2027-01-02T00:00:00Z', promo: true, activated_at: '2026-12-02T00:00:00Z', promo_ends_at: '2027-01-02T00:00:00Z', created_at: '2026-12-02T00:00:00Z', updated_at: '2026-12-02T00:00:00Z' },
  next_billing_at: '2027-01-02T00:00:00Z',
  seats: { used: 2, limit: 4, unlimited: false },
  spaces: free.spaces.map((s) => ({ ...s, plan: 'pro', limit_bytes: 100 * GiB, state: 'active' as const })),
  promotion_eligible: false,
};

async function billingFixture(page: Page, overview: BillingOverview) {
  const confirmations: unknown[] = [];
  let current = overview;
  const unexpected = await installApiFixture(page, ({ method, pathname, body }) => {
    if (pathname === '/api/v1/me') return { body: user };
    if (method === 'GET' && pathname === '/api/v1/billing') return { body: current };
    if (method === 'GET' && pathname === '/api/v1/billing/plans') return { body: { ...DEFAULT_CATALOG, promotion_until: '2099-12-31T23:59:59Z' } };
    if (method === 'POST' && pathname === '/api/v1/billing/confirm') {
      confirmations.push(body);
      current = pro;
      return { body: current };
    }
    if (method === 'GET' && (pathname === '/api/v1/me/invitations' || pathname === '/api/v1/organizations' || pathname === '/api/v1/enterprises')) return { body: [] };
    return undefined;
  });
  return { confirmations, unexpected };
}

test('coming back from PayPal confirms the subscription once and cleans the address', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?subscription_id=I-TEST1&ba_token=BA-1&token=EC-1&paypal=return');
  await expect(page.getByRole('status').filter({ hasText: 'Your subscription is confirmed.' })).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/billing$/);
  await expect(page.locator('#billing-current')).toHaveText('Current plan: Pro');
  await expect(page.getByText('Next payment')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Cancel subscription' })).toBeVisible();
  expect(fixture.confirmations).toEqual([{ subscription_id: 'I-TEST1' }]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('a free account sees its storage, its people, and a checkout that waits for the legal pages', async ({ page }) => {
  // Eight writers on Free: Unlimited covers them, Basic (five at most) cannot.
  const errors = capturePageErrors(page);
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?tier=unlimited&interval=annual');
  await expect(page.locator('#billing-current')).toHaveText('Current plan: Free');
  // Free has no limit on people: eight writers, no warning.
  await expect(page.locator('.storage-totals')).toContainText('8 · no limit');
  await expect(page.getByText('More people have write access than your plan covers.')).toHaveCount(0);
  await expect(page.locator('.billing-space.read_only')).toContainText('Read-only');
  await expect(page.locator('.billing-space.read_only [role="meter"]')).toHaveAttribute('aria-valuenow', String(GiB));
  await expect(page.getByRole('radio', { name: 'Unlimited' })).toBeChecked();
  await expect(page.getByRole('button', { name: 'Annual' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.billing-total')).toContainText('$582 the first year, then $970/year');
  await page.getByRole('button', { name: 'Monthly' }).click();
  await page.getByRole('radio', { name: 'Basic' }).check();
  await expect(page.getByText('This plan covers at most 5 people.')).toBeVisible();
  await expect(page.getByText('Checkout opens once the terms of service and the refund policy are published.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Continue to PayPal' })).toBeDisabled();
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('a checkout cancelled at PayPal says nothing was charged', async ({ page }) => {
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?paypal=cancel&token=EC-1');
  await expect(page.getByText('Checkout was cancelled at PayPal. Nothing was charged.')).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/billing$/);
  expect(fixture.confirmations).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('adding people to a first-year offer shows the regular price from the renewal and asks first', async ({ page }) => {
  const errors = capturePageErrors(page);
  const firstYear: BillingOverview = {
    ...pro,
    entitlement: { tier: 'pro', quantity: 3, seats: 3, storage_bytes: 100 * GiB, subscription_id: 'I-FLAT' },
    subscription: { ...pro.subscription!, subscription_id: 'I-FLAT', interval: 'annual', quantity: 1, current_period_end: '2099-12-02T00:00:00Z', promo_ends_at: '2099-12-02T00:00:00Z' },
    next_billing_at: '2099-12-02T00:00:00Z',
    seats: { used: 3, limit: 3 },
  };
  const revisions: unknown[] = [];
  const unexpected = await installApiFixture(page, ({ method, pathname, body }) => {
    if (pathname === '/api/v1/me') return { body: user };
    if (method === 'GET' && pathname === '/api/v1/billing') return { body: firstYear };
    if (method === 'GET' && pathname === '/api/v1/billing/plans') return { body: { ...DEFAULT_CATALOG, promotion_until: '2099-12-31T23:59:59Z' } };
    if (method === 'POST' && pathname === '/api/v1/billing/seats') {
      revisions.push(body);
      return { body: { subscription_id: 'I-FLAT', approve_url: 'https://www.sandbox.paypal.com/webapps/billing/subscriptions/update?ba_token=BA-R-1' } };
    }
    if (method === 'GET' && (pathname === '/api/v1/me/invitations' || pathname === '/api/v1/organizations' || pathname === '/api/v1/enterprises')) return { body: [] };
    return undefined;
  });
  let paypal = '';
  await page.route('https://www.sandbox.paypal.com/**', async (route) => { paypal = route.request().url(); await route.fulfill({ status: 200, contentType: 'text/html', body: '<title>PayPal</title>' }); });
  await page.goto('/settings/billing');
  const people = page.locator('.billing-seats input[type="number"]');
  await expect(people).toHaveValue('3');
  await people.fill('11');
  await expect(page.getByText('During the launch offer this plan covers at most 10 people.')).toHaveClass(/warn-red/);
  await expect(page.getByRole('button', { name: 'Change at PayPal' })).toBeDisabled();
  await people.fill('4');
  await expect(page.locator('.billing-consent')).toContainText('the regular price of $360/year');
  await expect(page.getByRole('button', { name: 'Change at PayPal' })).toBeDisabled();
  await page.locator('.billing-consent input').check();
  await page.getByRole('button', { name: 'Change at PayPal' }).click();
  await expect.poll(() => paypal).toContain('ba_token=BA-R-1');
  expect(revisions).toEqual([{ seats: 4, accept_regular_price: true }]);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});
