import { expect, test, type Locator, type Page } from '@playwright/test';
import { expectNoAxeViolations } from './axe';
import { capturePageErrors, installApiFixture, type ApiRequest, type ApiResponse } from './api-fixture';
import { DEFAULT_CATALOG, type BillingCatalog, type BillingOverview, type BillingSpace, type BillingTier } from '../src/billing';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';

/** What a server with billing on answers: the price list, with a launch offer still running. */
const live: BillingCatalog = { ...DEFAULT_CATALOG, promotion_until: '2099-12-31T23:59:59Z' };
/** Basic waits for its PayPal plans: the server lists it as not available. */
const basicWaiting: BillingCatalog = { ...live, plans: live.plans.map((p) => (p.terms.tier === 'basic' ? { ...p, available: false } : p)) };
const billingOff: ApiResponse = { status: 503, body: { error: { code: 'billing_unavailable', message: 'billing is not available on this server' } } };
const anonymous: ApiResponse = { status: 401, body: { error: { message: 'anonymous fixture' } } };

const user = { id: 'pricing-user', username: 'alice', name: 'Alice', nickname: '', email: 'alice@example.test', locale: 'en', show_token_activity: true, created_at: '2026-01-01T00:00:00Z' };

function signedOutApi(plans: ApiResponse) {
  return ({ method, pathname }: ApiRequest): ApiResponse | undefined => {
    if (method === 'GET' && pathname === '/api/v1/me') return anonymous;
    if (method === 'GET' && pathname === '/api/v1/billing/plans') return plans;
    return undefined;
  };
}

const button = (page: Page, tier: string) => page.locator(`.pub-plan[data-tier="${tier}"]`).getByRole('button');

test('a server without billing shows the prices and offers nothing to buy', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, signedOutApi(billingOff));
  await page.goto('/pricing');
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="price"]')).toHaveText('$6/seat/mo');
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="price"]')).toHaveText('$8/seat/mo');
  await expect(page.locator('.pub-plan[data-tier="enterprise"] [data-part="price"]')).toContainText('$190');
  await expect(button(page, 'free')).toBeEnabled();
  await expect(button(page, 'free')).toHaveText('Start for free');
  for (const tier of ['basic', 'pro', 'enterprise']) {
    await expect(button(page, tier)).toBeDisabled();
    await expect(button(page, tier)).toHaveText('Not available yet');
  }
  // No launch offer is promised where nothing can be bought.
  await expect(page.locator('[data-part="offer"]')).toHaveCount(0);
  await expect(page.locator('[data-part="launch-offer"]')).toHaveCount(0);
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="first"]')).toHaveText('');
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('Basic stays "not available yet" until the server lists it, and the other plans can be chosen', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
  await page.goto('/pricing');
  await expect(button(page, 'basic')).toBeDisabled();
  await expect(button(page, 'basic')).toHaveText('Not available yet');
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="price"]')).toHaveText('$6/seat/mo');
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="offer"]')).toHaveCount(0);
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="first"]')).toHaveText('');
  for (const tier of ['free', 'pro', 'enterprise']) await expect(button(page, tier)).toBeEnabled();
  await expect(button(page, 'pro')).toHaveText('Sign up for Pro');
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="offer"]')).toHaveText('First month free');
  await expect(page.locator('[data-part="launch-offer"]')).toContainText('launch offer');
  // Annual does not open Basic either.
  await page.getByRole('radio', { name: /^Annual/ }).check();
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="price"]')).toHaveText('$5/seat/mo Monthly price: $6');
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="first"] p')).toHaveText(['Charged once a year: $60/seat/yr', 'Save $12 a year, against $72 at the monthly price']);
  await expect(button(page, 'basic')).toBeDisabled();
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

/** Presses Tab until the element has the focus. */
async function tabTo(page: Page, target: Locator, limit = 60): Promise<void> {
  for (let i = 0; i < limit; i++) {
    await page.keyboard.press('Tab');
    if (await target.evaluate((el) => el === document.activeElement)) return;
  }
  throw new Error('the keyboard never reached the element');
}

test('the price list works from the keyboard, and a disabled plan is skipped', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
  await page.goto('/pricing');
  await expect(page.locator('.pub-plan').first()).toBeVisible();

  const annual = page.getByRole('radio', { name: /^Annual/ });
  const monthly = page.getByRole('radio', { name: 'Monthly', exact: true });
  expect(await page.locator('.ds-seg label').filter({ has: annual }).innerText()).toBe('Annual \u00b7 Two months free');
  // One stop for the interval, and the arrow keys choose in it.
  await tabTo(page, monthly);
  await page.keyboard.press('ArrowRight');
  await expect(annual).toBeFocused();
  await expect(annual).toBeChecked();
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="price"]')).toHaveText('$4.67/seat/mo Monthly price: $8');
  await page.keyboard.press('ArrowLeft');
  await expect(monthly).toBeFocused();
  await expect(monthly).toBeChecked();
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="price"]')).toHaveText('$8/seat/mo');

  // From the interval: Free, then Pro (Basic is disabled, so Tab does not stop on it), then Enterprise.
  await page.keyboard.press('Tab');
  await expect(button(page, 'free')).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(button(page, 'pro')).toBeFocused();
  const ring = await button(page, 'pro').evaluate((el) => { const s = getComputedStyle(el); return { style: s.outlineStyle, width: parseFloat(s.outlineWidth) }; });
  expect(ring.style).not.toBe('none');
  expect(ring.width).toBeGreaterThan(0);
  await page.keyboard.press('Tab');
  await expect(button(page, 'enterprise')).toBeFocused();

  // Enter on a plan, signed out, opens the sign-in card.
  await page.keyboard.press('Shift+Tab');
  await expect(button(page, 'pro')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.locator('.ds-entry')).toBeVisible();
  await expect(page.locator('.ds-entry input[type="email"]')).toBeFocused();
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

const personal: BillingSpace = {
  subject: { kind: 'namespace', id: 'ns-user' }, kind: 'user', slug: 'alice', name: 'Alice',
  entitlement: { tier: 'free', quantity: 1, storage_bytes: 2 ** 30 }, subscription: null, next_billing_at: null, ends_at: null,
  pending_approval: false, payer_left: false, promotion_eligible: true,
  storage: { plan: '', current_bytes: 2 ** 28, limit_bytes: 0, state: 'metering' }, people: 1, required_quantity: 1,
};
const overview: BillingOverview = { spaces: [personal], promotion_until: '2099-12-31T23:59:59Z' };

/** A server where nobody is signed in until the sign-in card is submitted. */
async function signInFixture(page: Page, plans: BillingOverview = overview): Promise<{ signedIn: () => boolean; unexpected: string[] }> {
  let signedIn = false;
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (method === 'POST' && pathname === '/api/v1/auth/session') { signedIn = true; return { body: { user, expires_at: '2099-01-01T00:00:00Z' } }; }
    if (method === 'GET' && pathname === '/api/v1/me') return signedIn ? { body: user } : anonymous;
    if (method === 'GET' && pathname === '/api/v1/billing/plans') return { body: live };
    if (method === 'GET' && pathname === '/api/v1/billing') return { body: plans };
    if (method === 'GET' && (pathname === '/api/v1/me/invitations' || pathname === '/api/v1/organizations' || pathname === '/api/v1/enterprises')) return { body: [] };
    return undefined;
  });
  return { signedIn: () => signedIn, unexpected };
}

async function signInWithCard(page: Page): Promise<void> {
  await page.locator('.ds-entry input[type="email"]').fill('alice@example.test');
  await page.locator('.ds-entry button[type="submit"]').click();
}

test('a visitor who signs in after choosing a plan comes back to that plan\'s checkout', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const fixture = await signInFixture(page);
  await page.goto('/pricing');
  await page.getByRole('radio', { name: /^Annual/ }).check();
  await button(page, 'pro').click();
  await expect(page.locator('.ds-entry')).toBeVisible();
  await signInWithCard(page);
  // Billing settings opens the checkout of Pro for the personal space, on the annual price.
  await expect(page).toHaveURL(/\/settings\/billing$/);
  const checkout = page.getByRole('dialog', { name: 'Subscribe to Pro' });
  await expect(checkout.getByRole('radio', { name: 'Annual' })).toBeChecked();
  expect(fixture.signedIn()).toBe(true);
  expect(pageErrors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('Free, signed out, goes to sign-up and then stays on the price list', async ({ page }) => {
  const fixture = await signInFixture(page);
  await page.goto('/pricing');
  await button(page, 'free').click();
  await expect(page.locator('.ds-entry')).toBeVisible();
  await signInWithCard(page);
  await expect(page).toHaveURL(/\/pricing$/);
  await expect(button(page, 'free')).toHaveText('Go to my repositories');
  expect(fixture.unexpected).toEqual([]);
});

test('a plan chosen and then abandoned is not followed by a later sign-in', async ({ page }) => {
  const fixture = await signInFixture(page);
  await page.goto('/pricing');
  await button(page, 'pro').click();
  await expect(page.locator('.ds-entry')).toBeVisible();
  await page.locator('.ds-entry').getByRole('button', { name: /Back/ }).click();
  await expect(page.locator('.pub-plan').first()).toBeVisible();
  await page.locator('.pub-bar').getByRole('button', { name: 'Sign in', exact: true }).click();
  await signInWithCard(page);
  await expect(page).toHaveURL(/\/pricing$/);
  await expect(button(page, 'pro')).toHaveText('Choose Pro');
  await expect(button(page, 'pro')).toHaveAttribute('aria-expanded', 'false');
  expect(fixture.unexpected).toEqual([]);
});

/** A place of the reader's: with a plan, or without one. */
const place = (kind: BillingSpace['kind'], slug: string, tier: BillingTier = 'free', more: Partial<BillingSpace> = {}): BillingSpace => ({
  ...personal, subject: { kind: kind === 'enterprise' || kind === 'repository' ? kind : 'namespace', id: `id-${slug}` }, kind, slug, name: slug, entitlement: { tier, quantity: 1, storage_bytes: 2 ** 30 }, promotion_eligible: false, ...more,
});
const given = (slug: string, until: string): BillingSpace => place('enterprise', slug, 'enterprise', { subscription: {
  provider: 'operator', subscription_id: `grant-${slug}`, subject: { kind: 'enterprise', id: `id-${slug}` }, created_by: '', tier: 'enterprise', interval: 'monthly', quantity: 1, status: 'ACTIVE', current_period_end: until,
  promo: false, activated_at: '2026-12-01T00:00:00Z', shortfall_due_at: null, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' } });
const card = (page: Page, tier: string) => page.locator(`.pub-plan[data-tier="${tier}"]`);
/** The price list of somebody who is signed in and manages these places. */
async function pricesOf(page: Page, spaces: BillingSpace[]) {
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { body: user };
    if (pathname === '/api/v1/billing/plans') return { body: live };
    if (pathname === '/api/v1/billing') return { body: { ...overview, spaces } };
    if (['/api/v1/me/invitations', '/api/v1/organizations', '/api/v1/enterprises'].includes(pathname)) return { body: [] };
    return undefined;
  });
  await page.goto('/pricing');
  await expect(button(page, 'enterprise')).toBeEnabled();
  return unexpected;
}

for (const [locale, words] of [['en-US', en], ['ko-KR', ko]] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    test('a plan opens the list of the places it can be bought for, where one that has it is grey and says so', async ({ page }) => {
      const pageErrors = capturePageErrors(page);
      const unexpected = await pricesOf(page, [place('enterprise', 'acme', 'enterprise'), place('enterprise', 'globex'), given('initech', '2027-03-31T00:00:00Z'), place('enterprise', 'umbrella')]);
      const plan = words.pricing.name_enterprise;
      const list = card(page, 'enterprise').getByRole('navigation', { name: words.pricing.places.replace('{plan}', plan) });
      // One of four has the plan: the button does not say that it is subscribed.
      await expect(button(page, 'enterprise')).toHaveText(words.pricing.ctaChoose.replace('{plan}', plan));
      await expect(list).toHaveCount(0);
      await button(page, 'enterprise').click();
      await expect(list.getByRole('listitem').locator('code')).toHaveText(['globex', 'umbrella', 'acme', 'initech']);
      await expect(list.locator('.app-menu-off')).toHaveText([`acme${words.billing.status_ACTIVE}`, locale === 'ko-KR' ? 'initech2027. 3. 31.\uae4c\uc9c0' : 'initechUntil Mar 31, 2027']);
      await expect(list.getByRole('link')).toHaveText(['globex', 'umbrella', words.createMenu.enterprise, words.pricing.manage]);
      // It is as wide as the button, and what a place says of itself stands at the right.
      const box = async (of: Locator) => (await of.boundingBox())!;
      const [under, panel, off, says] = [await box(button(page, 'enterprise')), await box(list), await box(list.locator('.app-menu-off').first()), await box(list.locator('.app-menu-off small').first())];
      expect([panel.x, panel.width]).toEqual([under.x, under.width]);
      expect(off.x + off.width - says.x - says.width).toBeCloseTo(16, 0);
      for (const colorScheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
        await expectNoAxeViolations(page, `places, ${locale}, ${colorScheme}`);
      }
      await list.getByRole('link', { name: 'umbrella' }).click();
      const checkout = page.getByRole('dialog', { name: words.billing.chooseTier.replace('{plan}', plan) });
      await expect(checkout.locator('code')).toHaveText('umbrella');
      await expect(page).toHaveURL(/\/settings\/billing$/);
      expect(pageErrors).toEqual([]);
      expect(unexpected).toEqual([]);
    });
  });
}

test('the list of places works from the keyboard, passes over what cannot be chosen, and closes with Escape', async ({ page }) => {
  await pricesOf(page, [personal, place('organization', 'acme', 'enterprise', { covered_by: 'enterprise' }), place('organization', 'globex', 'pro')]);
  await button(page, 'pro').focus();
  await page.keyboard.press('ArrowDown');
  const list = card(page, 'pro').getByRole('navigation');
  await expect(list.locator('.app-menu-off')).toHaveText(['globex \u00b7 OrganizationSubscribed', 'acme \u00b7 OrganizationIn Enterprise']);
  await expect(list.getByRole('link', { name: 'alice' })).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(list.getByRole('link', { name: 'New organization' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(list).toHaveCount(0);
  await expect(button(page, 'pro')).toBeFocused();
  // Nothing to buy Basic for: the list says so, and leads to what is missing.
  await button(page, 'basic').click();
  await expect(card(page, 'basic').getByRole('navigation')).toContainText('You do not manage a repository yet.');
  await card(page, 'basic').getByRole('link', { name: 'New repository' }).click();
  await expect(page).toHaveURL(/\/new/);
});

test('a long list of places scrolls in its own box on a phone, and nothing scrolls sideways', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 700 });
  await pricesOf(page, Array.from({ length: 30 }, (_, no) => place('repository', `alice/a-rather-long-repository-name-number-${no}`, no < 3 ? 'basic' : 'free')));
  await button(page, 'basic').click();
  const list = card(page, 'basic').getByRole('navigation');
  await expect(list.getByRole('listitem')).toHaveCount(32);
  expect(await list.evaluate((node) => [node.scrollHeight > node.clientHeight, node.scrollWidth <= node.clientWidth, document.documentElement.scrollWidth])).toEqual([true, true, 375]);
  expect((await list.boundingBox())!.height).toBeLessThan(400);
});

test('a visitor with several places picks one after signing in, on the interval chosen before', async ({ page }) => {
  const fixture = await signInFixture(page, { ...overview, spaces: [personal, place('organization', 'globex')] });
  await page.goto('/pricing');
  await page.getByRole('radio', { name: /^Annual/ }).check();
  await button(page, 'pro').click();
  await signInWithCard(page);
  await expect(page).toHaveURL(/\/pricing$/);
  await expect(page.getByRole('radio', { name: /^Annual/ })).toBeChecked();
  await expect(button(page, 'pro')).toBeFocused();
  await card(page, 'pro').getByRole('link', { name: 'globex' }).click();
  const checkout = page.getByRole('dialog', { name: 'Subscribe to Pro' });
  await expect(checkout.locator('code')).toHaveText('globex');
  await expect(checkout.getByRole('radio', { name: 'Annual' })).toBeChecked();
  expect(fixture.unexpected).toEqual([]);
});

test('the annual price stands beside the monthly one it replaces, with what is charged and what it saves', async ({ page }) => {
  const unexpected = await installApiFixture(page, signedOutApi({ body: live }));
  await page.goto('/pricing');
  // The file of the page holds its text, hidden: the app has drawn it once a control answers.
  await expect(page.getByRole('radio', { name: /^Monthly/ })).toBeChecked();
  await expect(card(page, 'pro').locator('s')).toHaveCount(0);
  await page.getByRole('radio', { name: /^Annual/ }).check();
  for (const [tier, now, before, charged, saved] of [
    ['basic', '$3.50/seat/mo', '$6', 'First year $42, then $60/seat/yr', 'Save $30 the first year, against $72 at the monthly price'],
    ['pro', '$4.67/seat/mo', '$8', 'First year $56, then $80/seat/yr', 'Save $40 the first year, against $96 at the monthly price'],
    ['enterprise', '$95/10 people/mo', '$190', 'First year $1,140, then $1,900/10 people/yr', 'Save $1,140 the first year, against $2,280 at the monthly price'],
  ] as const) {
    await expect(card(page, tier).locator('[data-part="price"]')).toHaveText(`${now} Monthly price: ${before}`);
    await expect(card(page, tier).locator('s')).toHaveCSS('text-decoration-line', 'line-through');
    await expect(card(page, tier).locator('[data-part="first"] p')).toHaveText([charged, saved]);
  }
  await expect(card(page, 'free').locator('s')).toHaveCount(0);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expectNoAxeViolations(page, 'annual prices');
  expect(unexpected).toEqual([]);
});

test('the launch offer is not promised to somebody who had it: the annual price is the regular one', async ({ page }) => {
  await pricesOf(page, [place('user', 'alice'), place('organization', 'globex', 'pro')]);
  await page.getByRole('radio', { name: /^Annual/ }).check();
  await expect(card(page, 'pro').locator('[data-part="offer"]')).toHaveCount(0);
  await expect(card(page, 'pro').locator('[data-part="price"]')).toHaveText('$6.67/seat/mo Monthly price: $8');
  await expect(card(page, 'pro').locator('[data-part="first"] p')).toHaveText(['Charged once a year: $80/seat/yr', 'Save $16 a year, against $96 at the monthly price']);
});
