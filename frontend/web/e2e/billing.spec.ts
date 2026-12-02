import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { DEFAULT_CATALOG, type BillingOverview, type BillingSpace, type BillingSubscription } from '../src/billing';

const user = { id: 'billing-user', username: 'alice', name: 'Alice', nickname: '', email: 'alice@example.test', locale: 'en', show_token_activity: true, created_at: '2026-01-01T00:00:00Z' };
const GiB = 2 ** 30;
const TiB = 2 ** 40;

const personal: BillingSpace = {
  subject: { kind: 'namespace', id: 'ns-user' }, kind: 'user', slug: 'alice', name: 'Alice',
  entitlement: { tier: 'free', quantity: 1, storage_bytes: GiB }, subscription: null, next_billing_at: null, ends_at: null,
  pending_approval: false, payer_left: false, promotion_eligible: true,
  storage: { plan: 'free', current_bytes: 1.5 * GiB, limit_bytes: GiB, state: 'read_only' },
};
const org: BillingSpace = {
  ...personal, subject: { kind: 'namespace', id: 'ns-org' }, kind: 'organization', slug: 'acme', name: 'Acme',
  storage: { plan: 'free', current_bytes: 0.25 * GiB, limit_bytes: GiB, state: 'active' },
};
const enterprise: BillingSpace = {
  ...personal, subject: { kind: 'enterprise', id: 'ep-1' }, kind: 'enterprise', slug: 'acme-group', name: 'Acme Group',
  storage: { plan: 'free', current_bytes: 0.25 * GiB, limit_bytes: GiB, state: 'active' },
  people: 23, required_bundles: 3, enterprise_settings: { open: false, grace_until: null, reason: 'no_subscription' },
};
const free: BillingOverview = { spaces: [personal, org, enterprise], promotion_until: '2099-12-31T23:59:59Z' };

const subscription = (over: Partial<BillingSubscription>): BillingSubscription => ({
  provider: 'paypal', subscription_id: 'I-TEST1', subject: personal.subject, created_by: 'billing-user', tier: 'pro', interval: 'monthly', quantity: 1, status: 'ACTIVE',
  current_period_end: '2099-01-02T00:00:00Z', promo: true, activated_at: '2026-12-02T00:00:00Z', shortfall_due_at: null, created_at: '2026-12-02T00:00:00Z', updated_at: '2026-12-02T00:00:00Z', ...over,
});

const pro: BillingOverview = {
  ...free,
  spaces: [
    { ...personal, entitlement: { tier: 'pro', quantity: 1, storage_bytes: 100 * GiB, subscription_id: 'I-TEST1' }, subscription: subscription({}), next_billing_at: '2099-01-02T00:00:00Z',
      promotion_eligible: false, storage: { plan: 'pro', current_bytes: 1.5 * GiB, limit_bytes: 100 * GiB, state: 'active' } },
    org, enterprise,
  ],
};

type Call = { method: string; pathname: string; body: unknown };

async function billingFixture(page: Page, overview: BillingOverview, answer: (call: Call) => unknown = () => undefined) {
  const calls: Call[] = [];
  let current = overview;
  const unexpected = await installApiFixture(page, ({ method, pathname, body }) => {
    if (pathname === '/api/v1/me') return { body: user };
    if (method === 'GET' && pathname === '/api/v1/billing') return { body: current };
    if (method === 'GET' && pathname === '/api/v1/billing/plans') return { body: { ...DEFAULT_CATALOG, promotion_until: '2099-12-31T23:59:59Z' } };
    if (method === 'POST' && pathname.startsWith('/api/v1/billing/')) {
      calls.push({ method, pathname, body });
      if (pathname === '/api/v1/billing/confirm') { current = pro; return { body: current }; }
      const out = answer({ method, pathname, body });
      return out === undefined ? undefined : { body: out };
    }
    if (method === 'GET' && (pathname === '/api/v1/me/invitations' || pathname === '/api/v1/organizations' || pathname === '/api/v1/enterprises')) return { body: [] };
    return undefined;
  });
  return { calls, unexpected };
}

const card = (page: Page, space: BillingSpace) => page.locator('section.billing-space-card', { has: page.locator(`#billing-space-${space.subject.kind}-${space.subject.id}`) });

test('coming back from PayPal confirms the subscription once and cleans the address', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?subscription_id=I-TEST1&ba_token=BA-1&token=EC-1&paypal=return');
  await expect(page.getByRole('status').filter({ hasText: 'Your subscription is confirmed.' })).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/billing$/);
  await expect(page.locator('#billing-space-namespace-ns-user')).toHaveText('Alice: Pro');
  await expect(card(page, personal).getByText('Next payment')).toBeVisible();
  await expect(card(page, personal).getByRole('button', { name: 'Cancel subscription' })).toBeVisible();
  // The organization keeps its own plan: the personal subscription is not its.
  await expect(page.locator('#billing-space-namespace-ns-org')).toHaveText('Acme: Free');
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/confirm', body: { subscription_id: 'I-TEST1' } }]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('each space has its own plan, storage and checkout, which waits for the legal pages', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?tier=pro&interval=annual');
  await expect(page).toHaveURL(/\/settings\/billing$/);
  await expect(page.locator('section.billing-space-card')).toHaveCount(3);
  await expect(card(page, personal).locator('.billing-space.read_only')).toContainText('takes no new uploads');
  await expect(card(page, personal).locator('[role="meter"]')).toHaveAttribute('aria-valuenow', String(GiB));
  // The plan chosen on the pricing page opens the checkout of the personal space.
  const checkout = card(page, personal).locator('form.billing-checkout');
  await expect(checkout.getByRole('radio', { name: 'Pro' })).toBeChecked();
  await expect(checkout.getByRole('button', { name: 'Annual' })).toHaveAttribute('aria-pressed', 'true');
  await expect(checkout.locator('.billing-total')).toContainText('First year $144, then $240/yr');
  await checkout.getByRole('button', { name: 'Monthly' }).click();
  await checkout.getByRole('radio', { name: 'Basic' }).check();
  await expect(checkout.locator('.billing-total')).toContainText('First month $0, then $12/mo');
  await expect(checkout.getByText('Includes 10 GiB of storage')).toBeVisible();
  await expect(checkout.getByText('Checkout opens once the terms of service and the refund policy are published.')).toBeVisible();
  await expect(checkout.getByRole('button', { name: 'Pay with PayPal' })).toBeDisabled();
  // Other spaces open their checkout on demand; an enterprise buys Enterprise only.
  await card(page, enterprise).getByRole('button', { name: 'Choose a plan' }).click();
  const bundles = card(page, enterprise).locator('form.billing-checkout');
  await expect(bundles.getByRole('radio')).toHaveCount(0);
  await expect(bundles.locator('input[type="number"]')).toHaveValue('3');
  await expect(bundles.getByText('23 people with write access need 3 bundles')).toBeVisible();
  await expect(bundles.locator('.billing-total')).toContainText('First month $0, then $570/mo');
  await expect(card(page, enterprise).getByText('Subscribe to Enterprise to create or change')).toBeVisible();
  expect(fixture.calls).toEqual([]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('a checkout cancelled at PayPal says nothing was charged', async ({ page }) => {
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?paypal=cancel&token=EC-1');
  await expect(page.getByText('You cancelled at PayPal. Nothing was charged.')).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/billing$/);
  expect(fixture.calls).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('an enterprise short of bundles is asked to approve them at PayPal before the next payment', async ({ page }) => {
  const errors = capturePageErrors(page);
  const short: BillingOverview = {
    ...free,
    spaces: [personal, {
      ...enterprise,
      entitlement: { tier: 'enterprise', quantity: 2, storage_bytes: 2 * TiB, subscription_id: 'I-ENT' },
      subscription: subscription({ subscription_id: 'I-ENT', subject: enterprise.subject, tier: 'enterprise', quantity: 2, shortfall_due_at: '2099-01-02T00:00:00Z' }),
      next_billing_at: '2099-01-02T00:00:00Z', promotion_eligible: false,
      storage: { plan: 'enterprise_pool', current_bytes: 0.5 * TiB, limit_bytes: 2 * TiB, state: 'active' },
      enterprise_settings: { open: true, grace_until: null },
    }],
  };
  const fixture = await billingFixture(page, short, ({ pathname }) => pathname === '/api/v1/billing/bundles'
    ? { subscription_id: 'I-ENT', approve_url: 'https://www.sandbox.paypal.com/webapps/billing/subscriptions/update?ba_token=BA-R-1' } : undefined);
  let paypal = '';
  await page.route('https://www.sandbox.paypal.com/**', async (route) => { paypal = route.request().url(); await route.fulfill({ status: 200, contentType: 'text/html', body: '<title>PayPal</title>' }); });
  await page.goto('/settings/billing');
  const ent = page.locator('section.billing-space-card', { has: page.locator('#billing-space-enterprise-ep-1') });
  await expect(ent.locator('.billing-bundles')).toContainText('23 people with write access · 3 bundles needed · 2 bundles subscribed');
  await expect(ent.locator('.billing-shortfall')).toContainText('only the enterprise\'s settings stop changing');
  await ent.getByRole('button', { name: 'Approve 3 bundles at PayPal' }).click();
  await expect.poll(() => paypal).toContain('ba_token=BA-R-1');
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/bundles', body: { subject: enterprise.subject, bundles: 0 } }]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('an organization whose payer left keeps its plan and asks another owner to take over', async ({ page }) => {
  const left: BillingOverview = {
    ...free,
    spaces: [personal, {
      ...org, entitlement: { tier: 'basic', quantity: 1, storage_bytes: 10 * GiB, subscription_id: 'I-ORG' }, payer_left: true,
      subscription: subscription({ subscription_id: 'I-ORG', subject: org.subject, tier: 'basic', created_by: 'someone-else' }), next_billing_at: '2099-01-02T00:00:00Z',
      storage: { plan: 'basic', current_bytes: GiB, limit_bytes: 10 * GiB, state: 'active' },
    }],
  };
  const fixture = await billingFixture(page, left, ({ pathname }) => pathname === '/api/v1/billing/cancel' ? left : undefined);
  await page.goto('/settings/billing');
  const card = page.locator('section.billing-space-card', { has: page.locator('#billing-space-namespace-ns-org') });
  await expect(card.locator('h2')).toHaveText('Acme: Basic');
  await expect(card.getByText('no longer an owner')).toBeVisible();
  page.once('dialog', (dialog) => void dialog.accept());
  await card.getByRole('button', { name: 'Cancel subscription' }).click();
  await expect.poll(() => fixture.calls.length).toBe(1);
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/cancel', body: { subject: org.subject } }]);
  expect(fixture.unexpected).toEqual([]);
});
