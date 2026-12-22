import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { expectAccessible } from './axe';
import { DEFAULT_CATALOG, type BillingOverview, type BillingSpace, type BillingSubscription } from '../src/billing';

const user = { id: 'billing-user', username: 'alice', name: 'Alice', nickname: '', email: 'alice@example.test', locale: 'en', show_token_activity: true, created_at: '2026-01-01T00:00:00Z' };
const GiB = 2 ** 30;

const metering = { plan: '', current_bytes: 0.25 * GiB, limit_bytes: 0, state: 'metering' as const };
const personal: BillingSpace = {
  subject: { kind: 'namespace', id: 'ns-user' }, kind: 'user', slug: 'alice', name: 'Alice',
  entitlement: { tier: 'free', quantity: 1, storage_bytes: GiB }, subscription: null, next_billing_at: null, ends_at: null,
  pending_approval: false, payer_left: false, promotion_eligible: true, storage: metering, people: 1, required_quantity: 1,
};
const org: BillingSpace = {
  ...personal, subject: { kind: 'namespace', id: 'ns-org' }, kind: 'organization', slug: 'acme', name: 'Acme', people: 3, required_quantity: 3,
};
const enterprise: BillingSpace = {
  ...personal, subject: { kind: 'enterprise', id: 'ep-1' }, kind: 'enterprise', slug: 'acme-group', name: 'Acme Group',
  people: 23, required_quantity: 3, enterprise_settings: { open: false, grace_until: null, reason: 'no_subscription' },
};
/** A repository of the personal space, on Free: alice and one more writer. */
const notes: BillingSpace = {
  ...personal, subject: { kind: 'repository', id: 'ws-notes' }, kind: 'repository', slug: 'alice/notes', name: 'notes', parent: personal.subject,
  people: 2, required_quantity: 2, storage: { plan: 'free', current_bytes: 0.25 * GiB, limit_bytes: GiB, state: 'active' },
};
/** A repository of the organization: covered by its Pro once it has one. */
const api: BillingSpace = {
  ...notes, subject: { kind: 'repository', id: 'ws-api' }, slug: 'acme/api', name: 'api', parent: org.subject, people: 3, required_quantity: 3,
};
const free: BillingOverview = { spaces: [personal, notes, org, api, enterprise], promotion_until: '2099-12-31T23:59:59Z' };

const subscription = (over: Partial<BillingSubscription>): BillingSubscription => ({
  provider: 'paypal', subscription_id: 'I-TEST1', subject: org.subject, created_by: 'billing-user', tier: 'pro', interval: 'monthly', quantity: 3, status: 'ACTIVE',
  current_period_end: '2099-01-02T00:00:00Z', promo: true, activated_at: '2026-12-05T00:00:00Z', shortfall_due_at: null, created_at: '2026-12-05T00:00:00Z', updated_at: '2026-12-05T00:00:00Z', ...over,
});

/** A space on Pro with as many seats as `quantity`: 10 GiB for each. */
const onPro = (space: BillingSpace, quantity: number, over: Partial<BillingSpace> = {}): BillingSpace => ({
  ...space, entitlement: { tier: 'pro', quantity, storage_bytes: quantity * 10 * GiB, subscription_id: 'I-TEST1' },
  subscription: subscription({ subject: space.subject, quantity }), next_billing_at: '2099-01-02T00:00:00Z', promotion_eligible: false,
  storage: { plan: 'pro', current_bytes: 1.5 * GiB, limit_bytes: quantity * 10 * GiB, state: 'active' }, ...over,
});

const coveredApi: BillingSpace = { ...api, covered_by: 'pro', people: undefined, required_quantity: undefined, storage: metering };
const pro: BillingOverview = { ...free, spaces: [personal, notes, onPro(org, 3), coveredApi, enterprise] };

/** A repository on Basic with as many seats as `quantity`: 10 GiB for the repository, whatever its seats. */
const onBasic = (space: BillingSpace, quantity: number, over: Partial<BillingSpace> = {}): BillingSpace => ({
  ...space, entitlement: { tier: 'basic', quantity, storage_bytes: 10 * GiB, subscription_id: 'I-BASIC' },
  subscription: subscription({ subscription_id: 'I-BASIC', subject: space.subject, tier: 'basic', quantity }), next_billing_at: '2099-01-02T00:00:00Z', promotion_eligible: false,
  storage: { plan: 'basic', current_bytes: 2 * GiB, limit_bytes: 10 * GiB, state: 'active' }, ...over,
});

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

test('a list of plans asked for before the confirmation does not take its place when it comes later', async ({ page }) => {
  const errors = capturePageErrors(page);
  await billingFixture(page, free);
  // The lists asked for on opening the page are answered only once the confirmation is shown, with the plan of before.
  let release = () => {};
  const confirmed = new Promise<void>((resolve) => { release = resolve; });
  await page.route((url) => url.pathname === '/api/v1/billing', async (route) => {
    await confirmed;
    // A request the page gave up is not answered any more.
    await route.fulfill({ json: free }).catch(() => undefined);
  });
  const asked = page.waitForRequest((request) => new URL(request.url()).pathname === '/api/v1/billing');
  await page.goto('/settings/billing?subscription_id=I-TEST1&ba_token=BA-1&token=EC-1&paypal=return');
  await asked;
  await expect(page.getByRole('status').filter({ hasText: 'Your subscription is confirmed.' })).toBeVisible();
  await expect(page.locator('#billing-space-namespace-ns-org')).toHaveText('Acme: Pro');
  release();
  // Long enough for a late answer to be read and drawn.
  await page.waitForLoadState('networkidle');
  await page.waitForTimeout(300);
  await expect(page.locator('#billing-space-namespace-ns-org')).toHaveText('Acme: Pro');
  expect(errors).toEqual([]);
});

test('coming back from PayPal confirms the subscription once and cleans the address', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?subscription_id=I-TEST1&ba_token=BA-1&token=EC-1&paypal=return');
  await expect(page.getByRole('status').filter({ hasText: 'Your subscription is confirmed.' })).toBeVisible();
  await expect(page).toHaveURL(/\/settings\/billing$/);
  await expect(page.locator('#billing-space-namespace-ns-org')).toHaveText('Acme: Pro');
  await expect(card(page, org).getByText('Next payment')).toBeVisible();
  await expect(card(page, org).locator('.billing-quantity')).toContainText('People with write access: 3 · seats needed: 3 · seats subscribed: 3');
  await expect(card(page, org).locator('[role="meter"]')).toHaveAttribute('aria-valuemax', String(30 * GiB));
  await expect(card(page, org).getByRole('button', { name: 'Cancel subscription' }).first()).toBeVisible();
  // The personal space is not the organization's; it can buy Pro of its own.
  await expect(page.locator('#billing-space-namespace-ns-user')).toHaveText('Alice: Free');
  await expect(card(page, personal).getByRole('button', { name: 'Subscribe to Pro' })).toBeVisible();
  // The organization's Pro covers its repository; the personal one may buy Basic.
  await expect(row(page, coveredApi)).toContainText('Included in its space\'s Pro; nothing to buy.');
  await expect(row(page, coveredApi).locator('[role="meter"]')).toHaveCount(0);
  await expect(row(page, notes).getByRole('button', { name: 'Subscribe to Basic' })).toBeVisible();
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/confirm', body: { subscription_id: 'I-TEST1' } }]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('a personal space and an organization buy Pro per writer, and an enterprise buys Enterprise in bundles', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?tier=pro&interval=annual');
  await expect(page).toHaveURL(/\/settings\/billing$/);
  await expect(page.locator('section.billing-space-card')).toHaveCount(3);
  // Each space lists its repositories.
  await expect(card(page, personal).locator('li.billing-repository')).toHaveCount(1);
  await expect(card(page, org).locator('li.billing-repository')).toHaveCount(1);
  // The plan chosen on the pricing page opens the checkout of the first space that can buy it: the personal space.
  const own = card(page, personal).locator('form.billing-checkout');
  await expect(own.locator('h3')).toHaveText('Subscribe to Pro');
  await expect(own.getByRole('button', { name: 'Annual' })).toHaveAttribute('aria-pressed', 'true');
  await expect(own.getByLabel('Seats')).toHaveValue('1');
  await expect(own.getByText('People with write access: 1. You need at least 1 seat, and you may buy more.')).toBeVisible();
  await expect(own.getByText('Writers are you, the creators of this space')).toBeVisible();
  await expect(own.locator('.billing-total')).toContainText('First year $56, then $80/yr');
  await expect(own.locator('.billing-total')).toContainText('1 seat × $80/yr');
  await expect(own.getByText('Includes 10 GiB of storage (10 GiB for each seat)')).toBeVisible();
  await expect(own.getByText('Checkout opens once the terms of service and the refund policy are published.')).toBeVisible();
  await expect(own.getByRole('button', { name: 'Pay with PayPal' })).toBeDisabled();
  await expect(card(page, personal).locator(':scope > .billing-space')).toContainText('no limit');

  // An organization buys a seat for each of its writers, at least.
  await card(page, org).getByRole('button', { name: 'Subscribe to Pro' }).click();
  const team = card(page, org).locator('form.billing-checkout');
  const seats = team.getByLabel('Seats');
  await expect(seats).toHaveValue('3');
  await expect(seats).toHaveAttribute('min', '3');
  await expect(team.getByText('base repository permission is member or above')).toBeVisible();
  await expect(team.locator('.billing-total')).toContainText('First month $0, then $24/mo');
  await expect(team.locator('.billing-total')).toContainText('3 seats × $8/mo');
  await expect(team.getByText('Includes 30 GiB of storage (10 GiB for each seat)')).toBeVisible();
  // Fewer seats than its writers cannot be chosen.
  await seats.fill('1');
  await expect(team.locator('.billing-total')).toContainText('then $24/mo');
  await seats.blur();
  await expect(seats).toHaveValue('3');
  // More can.
  await seats.fill('5');
  await expect(team.locator('.billing-total')).toContainText('First month $0, then $40/mo');
  await expect(team.getByText('Includes 50 GiB of storage (10 GiB for each seat)')).toBeVisible();
  await team.getByRole('button', { name: 'Annual' }).click();
  await expect(team.locator('.billing-total')).toContainText('First year $280, then $400/yr');

  // An enterprise buys Enterprise in bundles for its people, with no storage limit.
  await card(page, enterprise).getByRole('button', { name: 'Subscribe to Enterprise' }).click();
  const bundles = card(page, enterprise).locator('form.billing-checkout');
  await expect(bundles.getByLabel('Bundles of 10 people')).toHaveValue('3');
  await expect(bundles.getByText('23 people with write access need 3 bundles')).toBeVisible();
  await expect(bundles.locator('.billing-total')).toContainText('First month $0, then $570/mo');
  await expect(bundles.getByText('No storage limit')).toBeVisible();
  await expect(card(page, enterprise).getByText('Subscribe to Enterprise to create or change')).toBeVisible();
  expect(fixture.calls).toEqual([]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('a link to Basic opens the checkout of the first repository that can buy it, a seat for each of its writers', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await billingFixture(page, free);
  await page.goto('/settings/billing?tier=basic&interval=monthly');
  await expect(page).toHaveURL(/\/settings\/billing$/);
  await expect(page.locator('form.billing-checkout')).toHaveCount(1);
  const mine = row(page, notes);
  await expect(mine.locator('code')).toHaveText('alice/notes');
  await expect(mine.locator('[role="meter"]')).toHaveAttribute('aria-valuemax', String(GiB));
  const checkout = mine.locator('form.billing-checkout');
  await expect(checkout.locator('h3')).toHaveText('Subscribe to Basic');
  const seats = checkout.getByLabel('Seats');
  await expect(seats).toHaveValue('2');
  await expect(seats).toHaveAttribute('min', '2');
  await expect(checkout.getByText('People with write access: 2. You need at least 2 seats, and you may buy more.')).toBeVisible();
  await expect(checkout.getByText('Writers of this repository are')).toBeVisible();
  await expect(checkout.locator('.billing-total')).toContainText('First month $0, then $12/mo');
  await expect(checkout.locator('.billing-total')).toContainText('2 seats × $6/mo');
  await expect(checkout.getByText('Includes 10 GiB of storage for this repository, whatever its seats')).toBeVisible();
  await seats.fill('4');
  await expect(checkout.locator('.billing-total')).toContainText('then $24/mo');
  await expect(checkout.getByText('Includes 10 GiB of storage for this repository, whatever its seats')).toBeVisible();
  await checkout.getByRole('button', { name: 'Annual' }).click();
  await expect(checkout.locator('.billing-total')).toContainText('First year $168, then $240/yr');
  await expect(checkout.getByRole('button', { name: 'Pay with PayPal' })).toBeDisabled();
  // The organization's repository buys Basic too while the organization has no Pro.
  await expect(row(page, api).getByRole('button', { name: 'Subscribe to Basic' })).toBeVisible();
  expect(fixture.calls).toEqual([]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('a repository on Basic with more writers than seats is asked to approve seats at PayPal', async ({ page }) => {
  const errors = capturePageErrors(page);
  const short: BillingOverview = {
    ...free,
    spaces: [personal, onBasic(notes, 2, { people: 3, required_quantity: 3,
      subscription: subscription({ subscription_id: 'I-BASIC', subject: notes.subject, tier: 'basic', quantity: 2, shortfall_due_at: '2099-01-02T00:00:00Z' }) }), org],
  };
  const fixture = await billingFixture(page, short, ({ pathname }) => pathname === '/api/v1/billing/quantity'
    ? { subscription_id: 'I-BASIC', approve_url: 'https://www.sandbox.paypal.com/webapps/billing/subscriptions/update?ba_token=BA-B-1' } : undefined);
  let paypal = '';
  await page.route('https://www.sandbox.paypal.com/**', async (route) => { paypal = route.request().url(); await route.fulfill({ status: 200, contentType: 'text/html', body: '<title>PayPal</title>' }); });
  await page.goto('/settings/billing');
  const mine = row(page, notes);
  await expect(mine.locator('.billing-repository-head')).toContainText('Basic');
  await expectAccessible(page, 'the billing settings');
  await expect(mine.locator('[role="meter"]')).toHaveAttribute('aria-valuemax', String(10 * GiB));
  await expect(mine.locator('.billing-quantity')).toContainText('People with write access: 3 · seats needed: 3 · seats subscribed: 2');
  await expect(mine.locator('.billing-shortfall')).toContainText('Approve 3 seats at PayPal before the next payment');
  await expect(mine.locator('.billing-shortfall')).toContainText('Nothing is locked meanwhile');
  await expect(mine.getByRole('button', { name: 'Subscribe to Basic' })).toHaveCount(0);
  await mine.getByRole('button', { name: 'Approve 3 seats at PayPal' }).click();
  await expect.poll(() => paypal).toContain('ba_token=BA-B-1');
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/quantity', body: { subject: notes.subject, quantity: 0 } }]);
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

test('a personal space on Pro changes its seats at PayPal, never below its writers', async ({ page }) => {
  const errors = capturePageErrors(page);
  const own: BillingOverview = { ...free, spaces: [onPro(personal, 1), org] };
  const fixture = await billingFixture(page, own, ({ pathname }) => pathname === '/api/v1/billing/quantity' ? { subscription_id: 'I-TEST1', approve_url: '' } : undefined);
  await page.goto('/settings/billing');
  const mine = card(page, personal);
  await expect(mine.locator('h2')).toHaveText('Alice: Pro');
  await expect(mine.locator('.billing-quantity')).toContainText('People with write access: 1 · seats needed: 1 · seats subscribed: 1');
  await expect(mine.locator('.billing-shortfall')).toHaveCount(0);
  const seats = mine.getByLabel('Seats');
  const apply = mine.getByRole('button', { name: 'Change seats at PayPal' });
  await expect(seats).toHaveValue('1');
  await expect(apply).toBeDisabled();
  await seats.fill('0');
  await seats.blur();
  await expect(seats).toHaveValue('1');
  await expect(apply).toBeDisabled();
  await seats.fill('2');
  await apply.click();
  await expect.poll(() => fixture.calls.length).toBe(1);
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/quantity', body: { subject: personal.subject, quantity: 2 } }]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('an organization with more writers than seats is asked to approve seats at PayPal, and nothing is locked', async ({ page }) => {
  const errors = capturePageErrors(page);
  const short: BillingOverview = {
    ...free,
    spaces: [personal, onPro(org, 3, { people: 5, required_quantity: 5, subscription: subscription({ quantity: 3, shortfall_due_at: '2099-01-02T00:00:00Z' }) })],
  };
  const fixture = await billingFixture(page, short, ({ pathname }) => pathname === '/api/v1/billing/quantity'
    ? { subscription_id: 'I-TEST1', approve_url: 'https://www.sandbox.paypal.com/webapps/billing/subscriptions/update?ba_token=BA-S-1' } : undefined);
  let paypal = '';
  await page.route('https://www.sandbox.paypal.com/**', async (route) => { paypal = route.request().url(); await route.fulfill({ status: 200, contentType: 'text/html', body: '<title>PayPal</title>' }); });
  await page.goto('/settings/billing');
  const team = card(page, org);
  await expect(team.locator('.billing-quantity')).toContainText('People with write access: 5 · seats needed: 5 · seats subscribed: 3');
  await expect(team.locator('.billing-shortfall')).toContainText('Approve 5 seats at PayPal before the next payment');
  await expect(team.locator('.billing-shortfall')).toContainText('Nothing is locked meanwhile');
  await expect(team.locator('.billing-shortfall')).not.toContainText('settings');
  await expect(team.getByLabel('Seats')).toHaveValue('5');
  await team.getByRole('button', { name: 'Approve 5 seats at PayPal' }).click();
  await expect.poll(() => paypal).toContain('ba_token=BA-S-1');
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/quantity', body: { subject: org.subject, quantity: 0 } }]);
  expect(errors).toEqual([]);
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
  const fixture = await billingFixture(page, short, ({ pathname }) => pathname === '/api/v1/billing/quantity'
    ? { subscription_id: 'I-ENT', approve_url: 'https://www.sandbox.paypal.com/webapps/billing/subscriptions/update?ba_token=BA-R-1' } : undefined);
  let paypal = '';
  await page.route('https://www.sandbox.paypal.com/**', async (route) => { paypal = route.request().url(); await route.fulfill({ status: 200, contentType: 'text/html', body: '<title>PayPal</title>' }); });
  await page.goto('/settings/billing');
  const ent = card(page, enterprise);
  await expect(ent.locator('.billing-quantity')).toContainText('23 people with write access · 3 bundles needed · 2 bundles subscribed');
  await expect(ent.locator('.billing-shortfall')).toContainText('only the enterprise\'s settings stop changing');
  await expect(ent.locator(':scope > .billing-space')).toContainText('no limit');
  await ent.getByRole('button', { name: 'Approve 3 bundles at PayPal' }).click();
  await expect.poll(() => paypal).toContain('ba_token=BA-R-1');
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/quantity', body: { subject: enterprise.subject, quantity: 0 } }]);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('an organization whose payer left keeps its plan and asks another owner to take over', async ({ page }) => {
  const left: BillingOverview = {
    ...free,
    spaces: [personal, onPro(org, 3, { payer_left: true, subscription: subscription({ subscription_id: 'I-ORG', created_by: 'someone-else' }) })],
  };
  const fixture = await billingFixture(page, left, ({ pathname }) => pathname === '/api/v1/billing/cancel' ? left : undefined);
  await page.goto('/settings/billing');
  const orgCard = card(page, org);
  await expect(orgCard.locator('h2')).toHaveText('Acme: Pro');
  await expect(orgCard.getByText('no longer an owner')).toBeVisible();
  await expect(orgCard.locator('[role="meter"]')).toHaveAttribute('aria-valuemax', String(30 * GiB));
  page.once('dialog', (dialog) => void dialog.accept());
  await orgCard.getByRole('button', { name: 'Cancel subscription' }).click();
  await expect.poll(() => fixture.calls.length).toBe(1);
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/cancel', body: { subject: org.subject } }]);
  expect(fixture.unexpected).toEqual([]);
});
