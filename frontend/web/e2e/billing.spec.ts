import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { DEFAULT_CATALOG, type BillingOverview, type BillingSpace, type BillingSubscription } from '../src/billing';

const user = { id: 'billing-user', username: 'alice', name: 'Alice', nickname: '', email: 'alice@example.test', locale: 'en', show_token_activity: true, created_at: '2026-01-01T00:00:00Z' };
const GiB = 2 ** 30;

const metering = { plan: '', current_bytes: 0.25 * GiB, limit_bytes: 0, state: 'metering' as const };
const personal: BillingSpace = {
  subject: { kind: 'namespace', id: 'ns-user' }, kind: 'user', slug: 'alice', name: 'Alice',
  entitlement: { tier: 'free', quantity: 1, storage_bytes: GiB }, subscription: null, next_billing_at: null, ends_at: null,
  pending_approval: false, payer_left: false, promotion_eligible: true, storage: metering,
};
const personalRepo: BillingSpace = {
  ...personal, subject: { kind: 'repository', id: 'ws-personal' }, kind: 'repository', slug: 'alice/notes', name: 'notes', parent: personal.subject,
  storage: { plan: '', current_bytes: 0, limit_bytes: 0, state: 'metering' },
};
const org: BillingSpace = {
  ...personal, subject: { kind: 'namespace', id: 'ns-org' }, kind: 'organization', slug: 'acme', name: 'Acme', storage: metering,
};
const orgRepo: BillingSpace = { ...personalRepo, subject: { kind: 'repository', id: 'ws-org' }, slug: 'acme/app', name: 'app', parent: org.subject };
const enterprise: BillingSpace = {
  ...personal, subject: { kind: 'enterprise', id: 'ep-1' }, kind: 'enterprise', slug: 'acme-group', name: 'Acme Group', storage: metering,
  people: 23, required_bundles: 3, enterprise_settings: { open: false, grace_until: null, reason: 'no_subscription' },
};
const free: BillingOverview = { spaces: [personal, personalRepo, org, orgRepo, enterprise], promotion_until: '2099-12-31T23:59:59Z' };

const subscription = (over: Partial<BillingSubscription>): BillingSubscription => ({
  provider: 'paypal', subscription_id: 'I-TEST1', subject: org.subject, created_by: 'billing-user', tier: 'pro', interval: 'monthly', quantity: 1, status: 'ACTIVE',
  current_period_end: '2099-01-02T00:00:00Z', promo: true, activated_at: '2026-12-02T00:00:00Z', shortfall_due_at: null, created_at: '2026-12-02T00:00:00Z', updated_at: '2026-12-02T00:00:00Z', ...over,
});

const pro: BillingOverview = {
  ...free,
  spaces: [
    personal, personalRepo,
    { ...org, entitlement: { tier: 'pro', quantity: 1, storage_bytes: 100 * GiB, subscription_id: 'I-TEST1' }, subscription: subscription({}), next_billing_at: '2099-01-02T00:00:00Z',
      promotion_eligible: false, storage: { plan: 'pro', current_bytes: 1.5 * GiB, limit_bytes: 100 * GiB, state: 'active' } },
    { ...orgRepo, covered_by: 'pro' },
    enterprise,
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
const row = (page: Page, space: BillingSpace) => page.locator('li.billing-repository', { has: page.locator(`#billing-space-${space.subject.kind}-${space.subject.id}`) });

test('coming back from PayPal confirms the subscription once and cleans the address', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?subscription_id=I-TEST1&ba_token=BA-1&token=EC-1&paypal=return');
  await expect(page.getByRole('status').filter({ hasText: 'Your subscription is confirmed.' })).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/billing$/);
  await expect(page.locator('#billing-space-namespace-ns-org')).toHaveText('Acme: Pro');
  await expect(card(page, org).getByText('Next payment')).toBeVisible();
  await expect(card(page, org).getByRole('button', { name: 'Cancel subscription' }).first()).toBeVisible();
  // Pro covers the organization's repositories; the personal space is not the organization's.
  await expect(row(page, orgRepo)).toContainText("Included in the organization's Pro");
  await expect(row(page, orgRepo).getByRole('button', { name: 'Subscribe to Basic' })).toHaveCount(0);
  await expect(page.locator('#billing-space-namespace-ns-user')).toHaveText('Alice: Free');
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/confirm', body: { subscription_id: 'I-TEST1' } }]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('each unit buys its own plan: Basic for a repository, Pro for an organization, Enterprise for an enterprise', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?tier=pro&interval=annual');
  await expect(page).toHaveURL(/\/settings\/billing$/);
  await expect(page.locator('section.billing-space-card')).toHaveCount(3);
  // A personal space buys no plan of its own.
  await expect(card(page, personal)).toContainText('A personal space buys no plan of its own');
  await expect(card(page, personal).getByRole('button', { name: 'Subscribe to Pro' })).toHaveCount(0);
  await expect(card(page, personal).locator(':scope > .billing-space')).toContainText('no limit');
  // The plan chosen on the pricing page opens the organization's checkout.
  const proCheckout = card(page, org).locator('form.billing-checkout').first();
  await expect(proCheckout.locator('h3')).toHaveText('Subscribe to Pro');
  await expect(proCheckout.getByRole('button', { name: 'Annual' })).toHaveAttribute('aria-pressed', 'true');
  await expect(proCheckout.locator('.billing-total')).toContainText('First year $144, then $240/yr');
  await expect(proCheckout.getByText("Includes 100 GiB of storage shared by the organization's repositories")).toBeVisible();
  await expect(proCheckout.getByText('Checkout opens once the terms of service and the refund policy are published.')).toBeVisible();
  await expect(proCheckout.getByRole('button', { name: 'Pay with PayPal' })).toBeDisabled();
  // A repository buys Basic.
  await row(page, personalRepo).getByRole('button', { name: 'Subscribe to Basic' }).click();
  const basicCheckout = row(page, personalRepo).locator('form.billing-checkout');
  await expect(basicCheckout.locator('.billing-total')).toContainText('First month $0, then $12/mo');
  await expect(basicCheckout.getByText('Includes 10 GiB of storage for this repository')).toBeVisible();
  // An enterprise buys Enterprise in bundles for its people, with no storage limit.
  await card(page, enterprise).getByRole('button', { name: 'Subscribe to Enterprise' }).click();
  const bundles = card(page, enterprise).locator('form.billing-checkout');
  await expect(bundles.locator('input[type="number"]')).toHaveValue('3');
  await expect(bundles.getByText('23 people with write access need 3 bundles')).toBeVisible();
  await expect(bundles.locator('.billing-total')).toContainText('First month $0, then $570/mo');
  await expect(bundles.getByText('No storage limit')).toBeVisible();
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
      entitlement: { tier: 'enterprise', quantity: 2, storage_bytes: 0, subscription_id: 'I-ENT' },
      subscription: subscription({ subscription_id: 'I-ENT', subject: enterprise.subject, tier: 'enterprise', quantity: 2, shortfall_due_at: '2099-01-02T00:00:00Z' }),
      next_billing_at: '2099-01-02T00:00:00Z', promotion_eligible: false,
      storage: { plan: '', current_bytes: 0.5 * 2 ** 40, limit_bytes: 0, state: 'metering' },
      enterprise_settings: { open: true, grace_until: null },
    }],
  };
  const fixture = await billingFixture(page, short, ({ pathname }) => pathname === '/api/v1/billing/bundles'
    ? { subscription_id: 'I-ENT', approve_url: 'https://www.sandbox.paypal.com/webapps/billing/subscriptions/update?ba_token=BA-R-1' } : undefined);
  let paypal = '';
  await page.route('https://www.sandbox.paypal.com/**', async (route) => { paypal = route.request().url(); await route.fulfill({ status: 200, contentType: 'text/html', body: '<title>PayPal</title>' }); });
  await page.goto('/settings/billing');
  const ent = card(page, enterprise);
  await expect(ent.locator('.billing-bundles')).toContainText('23 people with write access · 3 bundles needed · 2 bundles subscribed');
  await expect(ent.locator('.billing-shortfall')).toContainText('only the enterprise\'s settings stop changing');
  await expect(ent.locator(':scope > .billing-space')).toContainText('no limit');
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
      ...org, entitlement: { tier: 'pro', quantity: 1, storage_bytes: 100 * GiB, subscription_id: 'I-ORG' }, payer_left: true,
      subscription: subscription({ subscription_id: 'I-ORG', created_by: 'someone-else' }), next_billing_at: '2099-01-02T00:00:00Z',
      storage: { plan: 'pro', current_bytes: GiB, limit_bytes: 100 * GiB, state: 'active' },
    }],
  };
  const fixture = await billingFixture(page, left, ({ pathname }) => pathname === '/api/v1/billing/cancel' ? left : undefined);
  await page.goto('/settings/billing');
  const orgCard = card(page, org);
  await expect(orgCard.locator('h2')).toHaveText('Acme: Pro');
  await expect(orgCard.getByText('no longer an owner')).toBeVisible();
  await expect(orgCard.locator('[role="meter"]')).toHaveAttribute('aria-valuemax', String(100 * GiB));
  page.once('dialog', (dialog) => void dialog.accept());
  await orgCard.getByRole('button', { name: 'Cancel subscription' }).click();
  await expect.poll(() => fixture.calls.length).toBe(1);
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/cancel', body: { subject: org.subject } }]);
  expect(fixture.unexpected).toEqual([]);
});
