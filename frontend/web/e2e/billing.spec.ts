import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { ko } from '../src/i18n/locales/ko';
import { DEFAULT_CATALOG, type BillingOverview, type BillingSpace, type BillingSubscription, type PausedPlan } from '../src/billing';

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

/** What the server says the next payment charges: these prices are of the default catalog. */
const next = { basic: 600, pro: 800 };

/** A space on Pro with as many seats as `quantity`: 10 GiB for each. */
const onPro = (space: BillingSpace, quantity: number, over: Partial<BillingSpace> = {}): BillingSpace => ({
  ...space, entitlement: { tier: 'pro', quantity, storage_bytes: quantity * 10 * GiB, subscription_id: 'I-TEST1' },
  subscription: subscription({ subject: space.subject, quantity, next_payment_cents: next.pro * quantity }), next_billing_at: '2099-01-02T00:00:00Z', promotion_eligible: false,
  storage: { plan: 'pro', current_bytes: 1.5 * GiB, limit_bytes: quantity * 10 * GiB, state: 'active' }, ...over,
});

const coveredApi: BillingSpace = { ...api, covered_by: 'pro', people: undefined, required_quantity: undefined, storage: metering };
const pro: BillingOverview = { ...free, spaces: [personal, notes, onPro(org, 3), coveredApi, enterprise] };

/** A repository on Basic with as many seats as `quantity`: 10 GiB for the repository, whatever its seats. */
const onBasic = (space: BillingSpace, quantity: number, over: Partial<BillingSpace> = {}): BillingSpace => ({
  ...space, entitlement: { tier: 'basic', quantity, storage_bytes: 10 * GiB, subscription_id: 'I-BASIC' },
  subscription: subscription({ subscription_id: 'I-BASIC', subject: space.subject, tier: 'basic', quantity, next_payment_cents: next.basic * quantity }), next_billing_at: '2099-01-02T00:00:00Z', promotion_eligible: false,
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

const card = (page: Page, space: BillingSpace) => page.locator('section.bill-space', { has: page.locator(`#billing-space-${space.subject.kind}-${space.subject.id}`) });
/** The checkout sheet, by its question. */
const sheet = (page: Page, name: string) => page.getByRole('dialog', { name });
const row = (page: Page, space: BillingSpace) => page.locator('li.bill-repo', { has: page.locator(`#billing-space-${space.subject.kind}-${space.subject.id}`) });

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
  await expect(card(page, org).getByText('Next payment Jan 2, 2099')).toBeVisible();
  await expect(card(page, org)).toContainText('People with write access: 3 · seats needed: 3 · seats subscribed: 3');
  await expect(card(page, org).locator('[role="meter"]')).toHaveAttribute('aria-valuemax', String(30 * GiB));
  await expect(card(page, org).getByRole('button', { name: 'Cancel subscription' }).first()).toBeVisible();
  // The personal space is not the organization's; it can buy Pro of its own.
  await expect(page.locator('#billing-space-namespace-ns-user')).toHaveText('Alice: Free');
  await expect(card(page, personal).getByRole('button', { name: 'Subscribe to Pro' })).toBeVisible();
  // The organization's Pro covers its repository; the personal one may buy Basic.
  await expect(row(page, coveredApi)).toContainText('Included in its space\'s Pro subscription.');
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
  await expect(page.locator('section.bill-space')).toHaveCount(3);
  // Each space lists its repositories.
  await expect(card(page, personal).locator('li.bill-repo')).toHaveCount(1);
  await expect(card(page, org).locator('li.bill-repo')).toHaveCount(1);
  // The plan chosen on the pricing page opens the checkout of the first space that can buy it: the personal space.
  const own = sheet(page, 'Subscribe to Pro');
  await expect(own).toContainText('Personal space \u00b7 alice');
  await expect(own.getByRole('radio', { name: 'Annual' })).toBeChecked();
  // What stops a payment stands before anything is chosen.
  await expect(own.getByRole('note').first()).toContainText('PayPal account registered in South Korea cannot pay');
  await expect(own.getByRole('spinbutton', { name: 'Seats' })).toHaveValue('1');
  await expect(own.getByText('People with write access: 1. You need at least 1 seat, and you may buy more.')).toBeVisible();
  await own.getByText('Who counts as having write access?').click();
  await expect(own.getByText('Writers are you, the creators of this space')).toBeVisible();
  await expect(own.locator('.bill-charges')).toHaveText('Charged today$56After the first year$80/yrLaunch offer1 seat × $80/yr');
  await expect(own.getByText('Includes 10 GiB of storage (10 GiB for each seat)')).toBeVisible();
  await expect(own.getByText('Checkout opens once the terms of service and the refund policy are published.')).toBeVisible();
  await expect(own.getByRole('button', { name: 'Pay with PayPal' })).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(own).toHaveCount(0);
  await expect(card(page, personal).locator('.bill-row', { hasText: 'Storage' }).first()).toContainText('0.3 GiB in all. Each private repository has its own limit.');

  // An organization buys a seat for each of its writers, at least.
  await card(page, org).getByRole('button', { name: 'Subscribe to Pro' }).click();
  const team = sheet(page, 'Subscribe to Pro');
  const seats = team.getByRole('spinbutton', { name: 'Seats' });
  await expect(seats).toHaveValue('3');
  await expect(seats).toHaveAttribute('min', '3');
  await team.getByText('Who counts as having write access?').click();
  await expect(team.getByText('base repository permission is member or above')).toBeVisible();
  await expect(team.locator('.bill-charges')).toHaveText('Charged today$0After the first month$24/moLaunch offer3 seats × $8/mo');
  await expect(team.getByText('Includes 30 GiB of storage (10 GiB for each seat)')).toBeVisible();
  // Fewer seats than its writers cannot be chosen.
  await seats.fill('1');
  await expect(team.locator('.bill-charges')).toContainText('$24/mo');
  await seats.blur();
  await expect(seats).toHaveValue('3');
  // More can.
  await seats.fill('5');
  await expect(team.locator('.bill-charges')).toContainText('After the first month$40/mo');
  await expect(team.getByText('Includes 50 GiB of storage (10 GiB for each seat)')).toBeVisible();
  await team.getByRole('radio', { name: 'Annual' }).check();
  await expect(team.locator('.bill-charges')).toContainText('Charged today$280After the first year$400/yr');
  await team.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(card(page, org).getByRole('button', { name: 'Subscribe to Pro' })).toBeFocused();

  // An enterprise buys Enterprise in bundles for its people, with no storage limit.
  await card(page, enterprise).getByRole('button', { name: 'Subscribe to Enterprise' }).click();
  const bundles = sheet(page, 'Subscribe to Enterprise');
  await expect(bundles.getByRole('spinbutton', { name: 'Bundles of 10 people' })).toHaveValue('3');
  await expect(bundles.getByText('23 people with write access need 3 bundles')).toBeVisible();
  await expect(bundles.locator('.bill-charges')).toHaveText('Charged today$0After the first month$570/moLaunch offer3 bundles × $190/mo');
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
  const mine = row(page, notes);
  await expect(mine.locator('code')).toHaveText('alice/notes');
  await expect(mine.locator('[role="meter"]')).toHaveAttribute('aria-valuemax', String(GiB));
  const checkout = sheet(page, 'Subscribe to Basic');
  await expect(page.locator('dialog')).toHaveCount(1);
  await expect(checkout).toContainText('Repository \u00b7 alice/notes');
  const seats = checkout.getByRole('spinbutton', { name: 'Seats' });
  await expect(seats).toHaveValue('2');
  await expect(seats).toHaveAttribute('min', '2');
  await expect(checkout.getByText('People with write access: 2. You need at least 2 seats, and you may buy more.')).toBeVisible();
  await checkout.getByText('Who counts as having write access?').click();
  await expect(checkout.getByText('Writers of this repository are')).toBeVisible();
  await expect(checkout.locator('.bill-charges')).toHaveText('Charged today$0After the first month$12/moLaunch offer2 seats × $6/mo');
  await expect(checkout.getByText('Includes 10 GiB of storage for this repository, whatever its seats')).toBeVisible();
  await seats.fill('4');
  await expect(checkout.locator('.bill-charges')).toContainText('$24/mo');
  await expect(checkout.getByText('Includes 10 GiB of storage for this repository, whatever its seats')).toBeVisible();
  await checkout.getByRole('radio', { name: 'Annual' }).check();
  await expect(checkout.locator('.bill-charges')).toContainText('Charged today$168After the first year$240/yr');
  await expect(checkout.getByRole('button', { name: 'Pay with PayPal' })).toBeDisabled();
  await page.keyboard.press('Escape');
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
  await expect(mine.locator('.bill-repo-head')).toContainText('Basic');
  await expectNoAxeViolations(page, 'the billing settings');
  await expect(mine.locator('[role="meter"]')).toHaveAttribute('aria-valuemax', String(10 * GiB));
  await expect(mine).toContainText('People with write access: 3 · seats needed: 3 · seats subscribed: 2');
  await expect(mine.getByRole('status')).toContainText('Approve 3 seats at PayPal before the next payment');
  await expect(mine.getByRole('status')).toContainText('Nothing is locked meanwhile');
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
  await expect(mine).toContainText('People with write access: 1 · seats needed: 1 · seats subscribed: 1');
  await expect(mine.getByText('Nothing is locked meanwhile')).toHaveCount(0);
  const seats = mine.getByRole('spinbutton', { name: 'Seats' });
  const apply = mine.getByRole('button', { name: 'Change seats at PayPal' });
  // Nothing is offered while nothing has changed, and nothing below what the people need.
  await expect(seats).toHaveValue('1');
  await expect(apply).toHaveCount(0);
  await expect(mine.getByRole('button', { name: 'One seat fewer' })).toHaveAttribute('aria-disabled', 'true');
  await seats.fill('0');
  await seats.blur();
  await expect(seats).toHaveValue('1');
  await expect(apply).toHaveCount(0);
  // The next payment is shown before anything is sent, and the change can be taken back.
  await mine.getByRole('button', { name: 'One seat more' }).click();
  await mine.getByRole('button', { name: 'One seat more' }).click();
  await expect(seats).toHaveValue('3');
  await expect(mine.getByText('From the next payment: $24/mo, in place of $8. Nothing is charged today.')).toBeVisible();
  await mine.getByRole('button', { name: 'Keep 1 seat' }).click();
  await expect(seats).toHaveValue('1');
  await expect(apply).toHaveCount(0);
  // The arrow keys change it too.
  await seats.focus();
  await page.keyboard.press('ArrowUp');
  await expect(seats).toHaveValue('2');
  await expect(mine.getByText('From the next payment: $16/mo')).toBeVisible();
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
  await expect(team).toContainText('People with write access: 5 · seats needed: 5 · seats subscribed: 3');
  await expect(team.getByRole('status')).toContainText('Approve 5 seats at PayPal before the next payment');
  await expect(team.getByRole('status')).toContainText('Nothing is locked meanwhile');
  await expect(team.getByRole('status')).not.toContainText('settings');
  await expect(team.getByRole('spinbutton', { name: 'Seats' })).toHaveValue('5');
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
  await expect(ent).toContainText('23 people with write access · 3 bundles needed · 2 bundles subscribed');
  await expect(ent.getByRole('status')).toContainText('only the enterprise\'s settings stop changing');
  await expect(ent.locator('.bill-row', { hasText: 'Storage' })).toContainText('no limit');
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
  await orgCard.getByRole('button', { name: 'Cancel subscription' }).click();
  // The sheet says what happens and when; the way out has the focus, and nothing is sent by it.
  const question = sheet(page, 'Cancel the subscription?');
  // Its title is the same for every plan: the address right under it says which one.
  await expect(question.locator('.ds-sheet-head + p')).toHaveText('acme');
  await expect(question).toContainText('Until Jan 2, 2099Nothing changes: 3 seats and 30 GiB of storage. Nothing more is charged.');
  await expect(question).toContainText('Acme is on Free, with 1 GiB for each private repository.');
  await expect(question).toContainText('Nothing stored is deleted, and everything stays readable.');
  await expect(question.getByRole('button', { name: 'Keep Pro' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(question).toHaveCount(0);
  await expect(orgCard.getByRole('button', { name: 'Cancel subscription' })).toBeFocused();
  expect(fixture.calls).toEqual([]);
  await orgCard.getByRole('button', { name: 'Cancel subscription' }).click();
  await question.getByRole('button', { name: 'Cancel subscription' }).click();
  await expect.poll(() => fixture.calls.length).toBe(1);
  expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/cancel', body: { subject: org.subject } }]);
  expect(fixture.unexpected).toEqual([]);
});

test('after a cancellation the focus goes to the name of what the plan was for, unless the reader is elsewhere', async ({ page }) => {
  const before: BillingOverview = { ...free, spaces: [personal, onBasic(notes, 2), onPro(org, 3), coveredApi] };
  const cancelled = (space: BillingSpace): BillingSpace => ({ ...space, subscription: { ...space.subscription!, status: 'CANCELLED' }, next_billing_at: null, ends_at: '2099-01-02T00:00:00Z' });
  let overview = before;
  const fixture = await billingFixture(page, before, ({ pathname, body }) => {
    if (pathname !== '/api/v1/billing/cancel') return undefined;
    const { subject } = body as { subject: BillingSpace['subject'] };
    overview = { ...overview, spaces: overview.spaces.map((space) => space.subject.id === subject.id ? cancelled(space) : space) };
    return overview;
  });
  await page.goto('/settings/billing');
  const question = sheet(page, 'Cancel the subscription?');
  // Several plans stand on one page: each button says which one it cancels.
  await card(page, org).getByRole('button', { name: 'Cancel subscription (acme)', exact: true }).click();
  await question.getByRole('button', { name: 'Cancel subscription', exact: true }).click();
  const title = card(page, org).getByRole('heading', { name: 'Acme: Pro' });
  await expect(title).toBeFocused();
  await expect(title).toHaveCSS('outline-style', 'none');
  await expect(card(page, org).getByRole('button', { name: /^Cancel subscription/ })).toHaveCount(0);
  await row(page, notes).getByRole('button', { name: 'Cancel subscription (alice/notes)', exact: true }).click();
  await expect(question.locator('.ds-sheet-head + p')).toHaveText('alice/notes');
  await question.getByRole('button', { name: 'Cancel subscription', exact: true }).click();
  await expect(row(page, notes).locator('.bill-repo-head code')).toBeFocused();

  // An answer that comes late does not take the focus from where the reader has gone.
  overview = before;
  await page.reload();
  let release = () => {};
  const waited = new Promise<void>((resolve) => { release = resolve; });
  await page.route('**/api/v1/billing/cancel', async (route) => { await waited; await route.fallback(); });
  await card(page, org).getByRole('button', { name: 'Cancel subscription (acme)', exact: true }).click();
  await question.getByRole('button', { name: 'Cancel subscription', exact: true }).click();
  await expect(card(page, org).getByRole('button', { name: 'Cancelling' })).toBeFocused();
  const compare = page.getByText('Compare the plans');
  await compare.focus();
  release();
  await expect(card(page, org).getByRole('button', { name: /^Cancel/ })).toHaveCount(0);
  await expect(compare).toBeFocused();
  expect(fixture.unexpected).toEqual([]);
});

test('a cancellation that went through although its answer was an error gives the focus to the name too', async ({ page }) => {
  let overview: BillingOverview = { ...free, spaces: [onPro(org, 3)] };
  await billingFixture(page, overview);
  await page.route('**/api/v1/billing', (route) => route.fulfill({ json: overview }));
  await page.route('**/api/v1/billing/cancel', async (route) => {
    overview = { ...overview, spaces: overview.spaces.map((space) => ({ ...space, subscription: { ...space.subscription!, status: 'CANCELLED' }, next_billing_at: null, ends_at: '2099-01-02T00:00:00Z' })) };
    await route.fulfill({ status: 502, json: { error: { code: 'billing_provider_unavailable', message: 'PayPal did not answer' } } });
  });
  await page.goto('/settings/billing');
  await card(page, org).getByRole('button', { name: 'Cancel subscription (acme)', exact: true }).click();
  await sheet(page, 'Cancel the subscription?').getByRole('button', { name: 'Cancel subscription', exact: true }).click();
  await expect(card(page, org).getByRole('alert')).toContainText('The cancellation is not confirmed');
  await card(page, org).getByRole('alert').getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(card(page, org).getByRole('heading', { name: 'Acme: Pro' })).toBeFocused();
  await expect(card(page, org).getByRole('button', { name: /^Cancel subscription/ })).toHaveCount(0);
});

/** A repository on Basic that was deleted: its payments stopped, and nobody manages it. */
const deletedNotes: PausedPlan = {
  subject: { kind: 'repository', id: 'ws-gone' }, kind: 'repository', name: 'alice/gone', tier: 'basic', interval: 'monthly', quantity: 1, until: '2099-01-02T12:30:00Z', renews: true, suspended_before: false,
};
const deletedOrg: PausedPlan = { ...deletedNotes, subject: { kind: 'namespace', id: 'ns-gone' }, kind: 'organization', name: 'gone-org', tier: 'pro', interval: 'annual', quantity: 4, renews: false };

test.describe('plans stopped because of a deletion', () => {
  test.use({ timezoneId: 'UTC' });

  test('who pays for what was deleted sees that its payments stopped, and cancels the subscription', async ({ page }) => {
    const errors = capturePageErrors(page);
    const before: BillingOverview = { ...free, paused: [deletedNotes, deletedOrg] };
    const fixture = await billingFixture(page, before, ({ pathname }) => pathname === '/api/v1/billing/cancel' ? { ...before, paused: [{ ...deletedNotes, renews: false }, deletedOrg] } : undefined);
    await page.goto('/settings/billing');
    const stopped = page.getByRole('region', { name: 'Plans stopped because of a deletion' });
    const repository = stopped.getByRole('listitem', { name: 'alice/gone' }), organization = stopped.getByRole('listitem', { name: 'gone-org' });
    await expect(repository).toContainText('alice/gone Basic');
    await expect(repository).toContainText('Payments stopped');
    await expect(repository).toContainText('If it is restored before Jan 2, 2099, 12:30 PM, the plan comes back, and the payments go on from then if you have access to it.');
    // One that is cancelled already has nothing to cancel.
    await expect(organization).toContainText('Not renewed');
    await expect(organization).toContainText('Nothing more is charged. If it is restored before Jan 2, 2099, 12:30 PM, the plan comes back until then.');
    await expect(organization.getByRole('button')).toHaveCount(0);
    await repository.getByRole('button', { name: 'Cancel subscription (alice/gone)' }).click();
    const question = sheet(page, 'Cancel the subscription?');
    await expect(question).toContainText('alice/gone');
    await expect(question).toContainText('NowThe subscription ends at PayPal, and nothing more is charged.');
    await expect(question).toContainText('If it is restored before Jan 2, 2099, 12:30 PMThe plan comes back until then and is not renewed.');
    await expect(question.getByRole('button', { name: 'Keep Basic' })).toBeFocused();
    await question.getByRole('button', { name: 'Cancel subscription' }).click();
    await expect(repository.getByRole('status')).toContainText('Not renewed');
    await expect(repository.getByRole('button')).toHaveCount(0);
    await expect(repository.locator('.bill-repo-head code')).toBeFocused();
    expect(fixture.calls).toEqual([{ method: 'POST', pathname: '/api/v1/billing/cancel', body: { subject: deletedNotes.subject } }]);
    expect(fixture.unexpected).toEqual([]);
    expect(errors).toEqual([]);
  });

  test('one PayPal had stopped before the deletion does not promise the plan, and can be cancelled', async ({ page }) => {
    await billingFixture(page, { ...free, paused: [{ ...deletedNotes, renews: false, suspended_before: true }] });
    await page.goto('/settings/billing');
    const repository = page.getByRole('region', { name: 'Plans stopped because of a deletion' }).getByRole('listitem', { name: 'alice/gone' });
    await expect(repository).toContainText('PayPal had already stopped this subscription before the deletion. If it is restored before Jan 2, 2099, 12:30 PM, it comes back like that.');
    await expect(repository).toContainText('Payments stopped');
    await expect(repository.getByRole('button', { name: 'Cancel subscription' })).toBeVisible();
  });
});

test('the next payment stands first: when, how much and for what, with the arithmetic in its section', async ({ page }) => {
  const later = onBasic(notes, 2, { next_billing_at: '2099-03-04T00:00:00Z' });
  const fixture = await billingFixture(page, { ...free, spaces: [personal, later, onPro(org, 6), coveredApi] });
  await page.goto('/settings/billing');
  const next = page.getByRole('region', { name: 'Next payment' });
  await expect(next).toContainText('$48Jan 2, 20991 more subscription is below, with its own date.');
  await expect(next).toContainText('Acme: Pro');
  await expect(card(page, org).locator('.bill-sum').first()).toHaveText('Next payment Jan 2, 20996 seats \u00d7 $8/mo = $48/mo');
  await expect(row(page, later).locator('.bill-sum')).toHaveText('Next payment Mar 4, 20992 seats \u00d7 $6/mo = $12/mo');
  // The plans are compared without leaving the page.
  await page.getByText('Compare the plans').click();
  await expect(page.getByRole('table', { name: 'Table of what each plan includes' })).toBeVisible();
  expect(fixture.unexpected).toEqual([]);
});

test('without the server\'s price list nothing can be bought, and only the server\'s own amount is shown', async ({ page }) => {
  await billingFixture(page, { ...free, spaces: [personal, onPro(org, 6)] });
  await page.route((url) => url.pathname === '/api/v1/billing/plans', (route) => route.fulfill({ status: 503, json: { error: { code: 'internal', message: 'database is locked' } } }));
  await page.goto('/settings/billing');
  const due = page.getByRole('region', { name: 'Next payment' });
  await expect(due).toContainText('Jan 2, 2099');
  await expect(due).toContainText('$48');
  await card(page, personal).getByRole('button', { name: 'Subscribe to Pro' }).click();
  const checkout = sheet(page, 'Subscribe to Pro');
  await expect(checkout).toContainText('The prices could not be read, so nothing can be bought right now. The problem is at CXTHub, not at PayPal.');
  await expect(checkout.getByRole('button', { name: 'Pay with PayPal' })).toBeDisabled();
  await expect(checkout).not.toContainText(/\$\d/);
});

test('a subscription whose next payment the server does not say shows its date and its seats, and no amount', async ({ page }) => {
  await billingFixture(page, { ...free, spaces: [onPro(org, 6, { subscription: subscription({ quantity: 6 }) })] });
  await page.goto('/settings/billing');
  const due = page.getByRole('region', { name: 'Next payment' });
  await expect(due).toContainText('Jan 2, 2099');
  await expect(due).toContainText('6 seats');
  await card(page, org).getByRole('button', { name: 'One seat more' }).click();
  await expect(page.locator('.bill-due')).not.toContainText('$');
  await expect(page.locator('main')).not.toContainText(/\$(48|56)/);
});

test('a change PayPal does not take says whose problem it is, what stays, and what to do, and never leads with the server\'s words', async ({ page }) => {
  await billingFixture(page, { ...free, spaces: [onPro(personal, 2)] });
  let answer = { code: 'billing_provider_unavailable', message: 'the payment provider did not answer; try again shortly', status: 502 };
  await page.route((url) => url.pathname === '/api/v1/billing/quantity' || url.pathname === '/api/v1/billing/cancel', (route) => route.fulfill({ status: answer.status, json: { error: answer } }));
  await page.goto('/settings/billing');
  const mine = card(page, personal);
  await mine.getByRole('button', { name: 'One seat more' }).click();
  await mine.getByRole('button', { name: 'Change seats at PayPal' }).click();
  const failed = mine.getByRole('alert');
  await expect(failed.locator('p').first()).toHaveText('PayPal did not answer, or refused the request. The problem is at PayPal, not at CXTHub. Nothing was charged, and the count is as before until PayPal confirms another. Try again in a few minutes.');
  await expect(failed.getByText(answer.message)).toBeHidden();
  answer = { code: 'internal', message: 'pq: deadlock detected', status: 500 };
  await mine.getByRole('button', { name: 'Cancel subscription' }).click();
  await sheet(page, 'Cancel the subscription?').getByRole('button', { name: 'Cancel subscription' }).click();
  await expect(mine.getByRole('alert').last()).toContainText('The problem is at CXTHub, not at PayPal. The cancellation is not confirmed, and nothing was charged.');
  await expect(mine.getByText(answer.message)).toBeHidden();
});

for (const scheme of ['light', 'dark'] as const) {
  test(`billing, its checkout and its cancel sheet pass axe and fit each width in the ${scheme} colour scheme`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
    await billingFixture(page, { ...free, spaces: [personal, notes, onPro({ ...org, name: 'Acme With A Very Long Organization Name', slug: 'acme-with-a-very-long-organization-name' }, 3, { people: 5, required_quantity: 5 }), coveredApi, enterprise],
      paused: [{ ...deletedNotes, name: 'alice/a-deleted-repository-with-a-very-long-name-that-has-to-wrap' }, deletedOrg] });
    for (const [width, height] of [[1440, 900], [768, 1024], [375, 812]] as const) {
      await page.setViewportSize({ width, height });
      await page.goto('/settings/billing');
      await expect(page.getByRole('region', { name: 'Next payment' })).toBeVisible();
      await page.getByText('Compare the plans').click();
      await expectNoAxeViolations(page, `billing, ${scheme}, ${width}`);
      expect(await page.evaluate(() => document.documentElement.scrollWidth), `billing at ${width}`).toBeLessThanOrEqual(width);
      await card(page, personal).getByRole('button', { name: 'Subscribe to Pro' }).click();
      await expectNoAxeViolations(page, `the checkout, ${scheme}, ${width}`);
      await page.keyboard.press('Escape');
      await card(page, org).getByRole('button', { name: 'Cancel subscription' }).click();
      await expectNoAxeViolations(page, `the cancel sheet, ${scheme}, ${width}`);
      await page.keyboard.press('Escape');
      await page.getByRole('region', { name: 'Plans stopped because of a deletion' }).getByRole('button', { name: 'Cancel subscription' }).click();
      await expectNoAxeViolations(page, `the cancel sheet of a deleted repository, ${scheme}, ${width}`);
      await page.keyboard.press('Escape');
      await expect(page.locator('dialog')).toHaveCount(0);
    }
  });
}

test.describe('the browser is in Korean', () => {
  test.use({ locale: 'ko-KR' });
  test('billing is in Korean, with the note on Korean PayPal accounts first in the checkout', async ({ page }) => {
    await billingFixture(page, free);
    await page.setViewportSize({ width: 375, height: 812 });
    await page.goto('/settings/billing?tier=pro');
    const checkout = page.getByRole('dialog');
    await expect(checkout.getByRole('note').first()).toContainText(ko.billing.paypalRegion);
    await expect(checkout.getByText(ko.billing.chargedToday)).toBeVisible();
    await expect(checkout.getByRole('button', { name: ko.billing.subscribe })).toBeAttached();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
  });

  test('the plans of what was deleted are in Korean', async ({ page }) => {
    await billingFixture(page, { ...free, paused: [deletedNotes, deletedOrg] });
    await page.setViewportSize({ width: 375, height: 812 });
    await page.goto('/settings/billing');
    const stopped = page.getByRole('region', { name: ko.billing.pausedTitle });
    await expect(stopped.getByText(ko.billing.pausedStopped)).toBeVisible();
    await expect(stopped.getByText(ko.billing.pausedEnded)).toBeVisible();
    await stopped.getByRole('button', { name: ko.billing.cancel }).click();
    await expect(page.getByRole('dialog', { name: ko.billing.cancelTitle })).toContainText(ko.billing.pausedCancelNow);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
  });
});
