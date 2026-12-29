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
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="price"]')).toHaveText('$60/seat/yr');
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
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="price"]')).toHaveText('$80/seat/yr');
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
  expect(fixture.unexpected).toEqual([]);
});

/** A space that is on a plan. */
const onPlan = (kind: BillingSpace['kind'], id: string, tier: BillingTier): BillingSpace => ({
  ...personal, subject: { kind: kind === 'enterprise' ? 'enterprise' : 'namespace', id }, kind, slug: id, name: id, entitlement: { tier, quantity: 1, storage_bytes: 2 ** 30 }, promotion_eligible: false,
});

for (const [locale, words] of [['en-US', en], ['ko-KR', ko]] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    test('a plan that is subscribed already says so, cannot be chosen again, and leads to where it is managed', async ({ page }) => {
      const pageErrors = capturePageErrors(page);
      const fixture = await signInFixture(page, { ...overview, spaces: [onPlan('user', 'alice', 'pro'), onPlan('enterprise', 'acme-group', 'enterprise')] });
      await page.goto('/pricing');
      await button(page, 'free').click();
      await signInWithCard(page);
      for (const tier of ['pro', 'enterprise']) {
        await expect(button(page, tier)).toHaveText(words.billing.status_ACTIVE);
        await expect(button(page, tier)).toBeDisabled();
      }
      // It has no repository of its own to buy Basic for, but may make one.
      await expect(button(page, 'basic')).toBeEnabled();
      for (const colorScheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
        await expectNoAxeViolations(page, `prices with a subscription, ${locale}, ${colorScheme}`);
      }
      await page.locator('.pub-plan[data-tier="pro"]').getByRole('link', { name: words.pricing.manage }).click();
      await expect(page).toHaveURL(/\/settings\/billing$/);
      expect(pageErrors).toEqual([]);
      expect(fixture.unexpected).toEqual([]);
    });
  });
}

test('a plan stays open while another space can still buy it', async ({ page }) => {
  await signInFixture(page, { ...overview, spaces: [onPlan('user', 'alice', 'pro'), { ...personal, subject: { kind: 'namespace', id: 'ns-org' }, kind: 'organization', slug: 'acme', name: 'Acme' }] });
  await page.goto('/pricing');
  await button(page, 'free').click();
  await signInWithCard(page);
  await expect(button(page, 'pro')).toHaveText('Choose Pro');
  await button(page, 'pro').click();
  // The checkout is the one of the space that has no plan.
  await expect(page.getByRole('dialog', { name: 'Subscribe to Pro' })).toContainText('acme');
});

test('signed in, a plan goes straight to its checkout', async ({ page }) => {
  const fixture = await signInFixture(page);
  await page.goto('/pricing');
  await button(page, 'free').click();
  await signInWithCard(page);
  await expect(button(page, 'pro')).toHaveText('Choose Pro');
  await button(page, 'pro').click();
  await expect(page).toHaveURL(/\/settings\/billing$/);
  await expect(page.getByRole('dialog', { name: 'Subscribe to Pro' }).getByRole('radio', { name: 'Monthly' })).toBeChecked();
  expect(fixture.unexpected).toEqual([]);
});

for (const width of [390, 320]) {
  test(`the price list fits a ${width}px phone: one column, no sideways scroll, buttons a thumb can hit`, async ({ page }) => {
    const pageErrors = capturePageErrors(page);
    const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
    await page.setViewportSize({ width, height: 800 });
    await page.goto('/pricing');
    await expect(page.locator('.pub-plan').first()).toBeVisible();
    const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(await overflow()).toBeLessThanOrEqual(0);
    const cards = await page.locator('.pub-plan').evaluateAll((els) => els.map((el) => { const r = el.getBoundingClientRect(); return { x: r.x, width: r.width, right: r.right }; }));
    expect(cards).toHaveLength(4);
    for (const card of cards) {
      expect(card.x).toBeCloseTo(cards[0]!.x, 0);
      expect(card.width).toBeCloseTo(cards[0]!.width, 0);
      expect(card.right).toBeLessThanOrEqual(width);
    }
    for (const tier of ['free', 'basic', 'pro', 'enterprise']) {
      const box = await button(page, tier).boundingBox();
      expect(box!.height).toBeGreaterThanOrEqual(40);
      expect(box!.x + box!.width).toBeLessThanOrEqual(width);
    }
    // Annual prices and the longest Enterprise line still fit.
    await page.getByRole('radio', { name: /^Annual/ }).check();
    expect(await overflow()).toBeLessThanOrEqual(0);
    expect(pageErrors).toEqual([]);
    expect(unexpected).toEqual([]);
  });
}

test.describe('the browser is in Korean', () => {
  test.use({ locale: 'ko-KR' });
  test('the price list is in Korean, with seats and the not-yet label', async ({ page }) => {
    const pageErrors = capturePageErrors(page);
    const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
    await page.goto('/pricing');
    await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="price"]')).toHaveText(`$8${ko.pricing.perSeatMonth}`);
    await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="price"]')).toHaveText(`$6${ko.pricing.perSeatMonth}`);
    await expect(button(page, 'basic')).toHaveText(ko.pricing.unavailable);
    await expect(button(page, 'basic')).toBeDisabled();
    await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="includes"]')).toContainText(ko.pricing.seatMeans);
    await expect(button(page, 'free')).toHaveText(ko.pricing.ctaGuest);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    expect(pageErrors).toEqual([]);
    expect(unexpected).toEqual([]);
  });
});

for (const scheme of ['light', 'dark'] as const) {
  test(`the price list and the landing page pass axe in the ${scheme} colour scheme`, async ({ page }) => {
    const unexpected = await installApiFixture(page, signedOutApi({ body: live }));
    await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
    for (const [width, height] of [[1440, 900], [375, 812]] as const) {
      await page.setViewportSize({ width, height });
      await page.goto('/pricing');
      // The cards draw before the price list arrives; the launch notice needs the list.
      await expect(page.locator('[data-part="launch-offer"]')).toBeVisible();
      await expectNoAxeViolations(page, `the price list, ${scheme}, ${width}`);
      await page.goto('/');
      await expect(page.locator('.pub-hero')).toBeVisible();
      await expectNoAxeViolations(page, `the landing page, ${scheme}, ${width}`);
    }
    expect(unexpected).toEqual([]);
  });
}

test('the landing page links to the price list, and so do its header and footer', async ({ page }) => {
  const unexpected = await installApiFixture(page, signedOutApi(billingOff));
  await page.goto('/');
  await expect(page.locator('.pub-nav').getByRole('link', { name: 'Pricing', exact: true })).toBeVisible();
  await expect(page.locator('.pub-foot').getByRole('link', { name: 'Pricing', exact: true })).toBeVisible();
  const link = page.locator('.pub-band').getByRole('link', { name: 'See plans and prices' });
  await link.focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/pricing$/);
  await expect(page.locator('.pub-hero h1')).toBeVisible();
  await page.goBack();
  await page.locator('.pub-foot').getByRole('link', { name: 'Pricing', exact: true }).click();
  await expect(page).toHaveURL(/\/pricing$/);
  expect(unexpected).toEqual([]);
});

test('the plans side by side: prices follow the interval, and only Enterprise has its features', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
  await page.goto('/pricing');
  const table = page.locator('.pub-compare table');
  await expect(page.getByRole('heading', { name: 'Compare plans' })).toBeVisible();
  await expect(table.locator('thead th[scope="col"]')).toHaveText(['Plan feature', 'Free', 'Basic', 'Pro', 'Enterprise']);
  const row = (name: string) => table.locator('tbody tr', { has: page.getByRole('rowheader', { name, exact: true }) }).locator('td');
  await expect(row('Price')).toHaveText(['$0', '$6/seat/mo', '$8/seat/mo', '$190/10 people/mo']);
  await expect(row('Storage')).toHaveText(['1 GiB for each private repository; public ones have no limit', '10 GiB for the repository', '10 GiB per seat, shared by the space', 'No limit']);
  await expect(row('Bought for')).toHaveText(['Each repository', 'One repository', 'A personal space or an organization', 'An enterprise account']);
  await expect(row('Teammates')).toHaveText(['Unlimited', 'Unlimited', 'Unlimited', 'Unlimited']);
  await page.getByRole('radio', { name: /^Annual/ }).check();
  await expect(row('Price')).toHaveText(['$0', '$60/seat/yr', '$80/seat/yr', '$1,900/10 people/yr']);
  // The eleven features of the card; none is marked as coming.
  await expect(row('Domain verification').nth(3)).toHaveText('Included');
  await expect(row('Owner recovery').nth(0)).toHaveText('Not included');
  await expect(row('Owner recovery').nth(2)).toHaveText('Not included');
  await expect(table.getByRole('cell', { name: 'Included', exact: true })).toHaveCount(11);
  await expect(table.getByRole('cell', { name: 'Coming', exact: true })).toHaveCount(0);
  await expect(row('MFA enforcement').nth(3)).toHaveText('Included');
  await expect(row('IP allowlist').nth(3)).toHaveText('Included');
  await expect(row('Retention policies').nth(3)).toHaveText('Included');
  await expect(row('Audit log export and SIEM delivery').nth(3)).toHaveText('Included');
  await expect(row('Required SSO').nth(3)).toHaveText('Included');
  await expect(row('SCIM provisioning').nth(3)).toHaveText('Included');
  await expect(row('SCIM provisioning').nth(1)).toHaveText('Not included');
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('on a phone the table scrolls inside its own box, which the keyboard reaches, and the page does not', async ({ page }) => {
  const unexpected = await installApiFixture(page, signedOutApi({ body: live }));
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/pricing');
  const region = page.getByRole('region', { name: 'Table of what each plan includes' });
  await region.scrollIntoViewIfNeeded();
  expect(await region.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await tabTo(page, region);
  await expect(region).toBeFocused();
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('ArrowRight');
  await expect.poll(() => region.evaluate((el) => el.scrollLeft)).toBeGreaterThan(0);
  // The names of what is compared stay in view while the plans scroll by.
  const header = page.getByRole('rowheader', { name: 'Storage', exact: true });
  const box = await header.boundingBox();
  const frame = await region.boundingBox();
  expect(box!.x).toBeGreaterThanOrEqual(frame!.x - 1);
  expect(box!.x).toBeLessThan(frame!.x + 20);
  expect(unexpected).toEqual([]);
});

test('the questions stand with their answers, as the terms and the refund policy answer them', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, signedOutApi({ body: live }));
  await page.goto('/pricing');
  const questions = page.getByRole('region', { name: 'Questions and answers' });
  await expect(questions.locator('h3')).toHaveText([
    'Are public repositories free?', 'How do I add seats?', 'Does my plan renew automatically?', 'How do I cancel?', 'Can I get a refund?', 'What happens when I go over the storage limit?', 'How do I pay?', 'Need invoices or a contract?',
  ]);
  const answer = (name: string) => questions.locator('section', { has: page.getByRole('heading', { name }) });
  await expect(answer('Can I get a refund?')).toContainText('Payments are not refunded, and cancelling only stops the next renewal.');
  await expect(answer('What happens when I go over the storage limit?')).toContainText('Nothing stored is deleted and everything stays readable.');
  await expect(answer('What happens when I go over the storage limit?')).toContainText('Pro\'s limit is shared by all the space\'s repositories');
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('on a phone the comparison says that it goes on to the right, and the names on the left stay in sight', async ({ page }) => {
  const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
  await page.setViewportSize({ width: 375, height: 800 });
  await page.goto('/pricing');
  const box = page.getByRole('region', { name: en.pricing.compareTable, exact: true });
  const more = page.getByText(en.common.moreColumns, { exact: true });
  await expect(more).toBeVisible();
  await expect(box).toHaveAttribute('data-fade', 'right');
  await expect(box).toHaveCSS('mask-image', /linear-gradient/);
  await expect(box).toHaveAttribute('tabindex', '0');
  const top = () => box.evaluate((element) => element.getBoundingClientRect().top + scrollY);
  const before = await top();
  await box.evaluate((element) => { element.scrollLeft = element.scrollWidth; });
  // At its end the words go and leave their room. The names of the rows and of the group are not faded over.
  await expect(box).toHaveAttribute('data-fade', 'left');
  await expect(box).toHaveCSS('mask-image', 'none');
  await expect(more).toBeHidden();
  expect(await top()).toBe(before);
  const left = (await box.boundingBox())!.x;
  for (const name of [en.pricing.table_price, en.pricing.featuresTitle]) {
    expect((await box.getByText(name, { exact: true }).boundingBox())!.x, name).toBeCloseTo(left, 0);
  }
  // Reached with the keyboard its edge does not fade, or the ring would fade with it.
  await box.evaluate((element) => { element.scrollLeft = 0; });
  await expect(box).toHaveAttribute('data-fade', 'right');
  await page.keyboard.press('Tab');
  await box.focus();
  await expect(box).toHaveCSS('mask-image', 'none');
  await page.keyboard.press('ArrowRight');
  await expect(box).toHaveAttribute('data-fade', 'both');
  // A table that fits has no sign, and the keyboard does not stop at it. Its name stays.
  await page.setViewportSize({ width: 1440, height: 800 });
  await expect(more).toHaveCount(0);
  await expect(page.getByRole('table', { name: en.pricing.compareTable, exact: true })).toBeVisible();
  await expect(page.locator('.pub-compare')).not.toHaveAttribute('tabindex');
  expect(unexpected).toEqual([]);
});

test.describe('the browser is in Korean', () => {
  test.use({ locale: 'ko-KR' });
  test('the table and the questions are in Korean', async ({ page }) => {
    const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
    await page.goto('/pricing');
    const table = page.locator('.pub-compare table');
    await expect(page.getByRole('heading', { name: ko.pricing.compareTitle })).toBeVisible();
    await expect(table.locator('thead th[scope="col"]')).toHaveText([ko.pricing.compareFeature, 'Free', 'Basic', 'Pro', 'Enterprise']);
    await expect(table.locator('tbody tr', { has: page.getByRole('rowheader', { name: ko.pricing.table_price, exact: true }) }).locator('td'))
      .toHaveText(['$0', `$6${ko.pricing.perSeatMonth}`, `$8${ko.pricing.perSeatMonth}`, `$190${ko.pricing.perBundleMonth}`]);
    await expect(table.getByRole('cell', { name: ko.pricing.tableYes, exact: true })).toHaveCount(11);
    await expect(page.getByRole('heading', { name: ko.pricing.faqTitle })).toBeVisible();
    await expect(page.getByRole('heading', { name: ko.pricing.faq_public_q })).toBeVisible();
    await expect(page.getByText(ko.pricing.faq_refund_a.split('. ')[0]!)).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    expect(unexpected).toEqual([]);
  });
});
