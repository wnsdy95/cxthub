import { expect, test, type Locator, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture, type ApiRequest, type ApiResponse } from './api-fixture';
import { DEFAULT_CATALOG, type BillingCatalog, type BillingOverview, type BillingSpace } from '../src/billing';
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

const button = (page: Page, tier: string) => page.locator(`.pricing-tier-${tier}`).getByRole('button');

test('a server without billing shows the prices and offers nothing to buy', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, signedOutApi(billingOff));
  await page.goto('/pricing');
  await expect(page.locator('.pricing-tier-basic .pricing-price')).toHaveText('$6/seat/mo');
  await expect(page.locator('.pricing-tier-pro .pricing-price')).toHaveText('$8/seat/mo');
  await expect(page.locator('.pricing-tier-enterprise .pricing-price')).toContainText('$190');
  await expect(button(page, 'free')).toBeEnabled();
  await expect(button(page, 'free')).toHaveText('Start for free');
  for (const tier of ['basic', 'pro', 'enterprise']) {
    await expect(button(page, tier)).toBeDisabled();
    await expect(button(page, tier)).toHaveText('Not available yet');
  }
  // No launch offer is promised where nothing can be bought.
  await expect(page.locator('.pricing-badge')).toHaveCount(0);
  await expect(page.locator('.pricing-notice')).toHaveCount(0);
  await expect(page.locator('.pricing-tier-pro .pricing-first')).toHaveText('');
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('Basic stays "not available yet" until the server lists it, and the other plans can be chosen', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
  await page.goto('/pricing');
  await expect(button(page, 'basic')).toBeDisabled();
  await expect(button(page, 'basic')).toHaveText('Not available yet');
  await expect(page.locator('.pricing-tier-basic .pricing-price')).toHaveText('$6/seat/mo');
  await expect(page.locator('.pricing-tier-basic .pricing-badge')).toHaveCount(0);
  await expect(page.locator('.pricing-tier-basic .pricing-first')).toHaveText('');
  for (const tier of ['free', 'pro', 'enterprise']) await expect(button(page, tier)).toBeEnabled();
  await expect(button(page, 'pro')).toHaveText('Sign up for Pro');
  await expect(page.locator('.pricing-tier-pro .pricing-badge')).toHaveText('First month free');
  await expect(page.locator('.pricing-notice')).toContainText('launch offer');
  // Annual does not open Basic either.
  await page.getByRole('button', { name: 'Annual', exact: true }).click();
  await expect(page.locator('.pricing-tier-basic .pricing-price')).toHaveText('$60/seat/yr');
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
  await expect(page.locator('.pricing-card').first()).toBeVisible();

  const annual = page.getByRole('button', { name: 'Annual', exact: true });
  const monthly = page.getByRole('button', { name: 'Monthly', exact: true });
  await tabTo(page, annual);
  await page.keyboard.press('Enter');
  await expect(annual).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.pricing-tier-pro .pricing-price')).toHaveText('$80/seat/yr');
  await page.keyboard.press('Shift+Tab');
  await expect(monthly).toBeFocused();
  await page.keyboard.press('Space');
  await expect(monthly).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.pricing-tier-pro .pricing-price')).toHaveText('$8/seat/mo');

  // From the interval buttons: Free, then Pro (Basic is disabled, so Tab does not stop on it), then Enterprise.
  await page.keyboard.press('Tab');
  await expect(annual).toBeFocused();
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
  await expect(page.locator('.auth-card')).toBeVisible();
  await expect(page.locator('.auth-card input[type="email"]')).toBeFocused();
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
async function signInFixture(page: Page): Promise<{ signedIn: () => boolean; unexpected: string[] }> {
  let signedIn = false;
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (method === 'POST' && pathname === '/api/v1/auth/session') { signedIn = true; return { body: { user, expires_at: '2099-01-01T00:00:00Z' } }; }
    if (method === 'GET' && pathname === '/api/v1/me') return signedIn ? { body: user } : anonymous;
    if (method === 'GET' && pathname === '/api/v1/billing/plans') return { body: live };
    if (method === 'GET' && pathname === '/api/v1/billing') return { body: overview };
    if (method === 'GET' && (pathname === '/api/v1/me/invitations' || pathname === '/api/v1/organizations' || pathname === '/api/v1/enterprises')) return { body: [] };
    return undefined;
  });
  return { signedIn: () => signedIn, unexpected };
}

async function signInWithCard(page: Page): Promise<void> {
  await page.locator('.auth-card input[type="email"]').fill('alice@example.test');
  await page.locator('.auth-card button[type="submit"]').click();
}

test('a visitor who signs in after choosing a plan comes back to that plan\'s checkout', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const fixture = await signInFixture(page);
  await page.goto('/pricing');
  await page.getByRole('button', { name: 'Annual', exact: true }).click();
  await button(page, 'pro').click();
  await expect(page.locator('.auth-card')).toBeVisible();
  await signInWithCard(page);
  // Billing settings opens the checkout of Pro for the personal space, on the annual price.
  await expect(page).toHaveURL(/\/settings\/billing$/);
  const checkout = page.locator('form.billing-checkout');
  await expect(checkout.locator('h3')).toHaveText('Subscribe to Pro');
  await expect(checkout.getByRole('button', { name: 'Annual' })).toHaveAttribute('aria-pressed', 'true');
  expect(fixture.signedIn()).toBe(true);
  expect(pageErrors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('Free, signed out, goes to sign-up and then stays on the price list', async ({ page }) => {
  const fixture = await signInFixture(page);
  await page.goto('/pricing');
  await button(page, 'free').click();
  await expect(page.locator('.auth-card')).toBeVisible();
  await signInWithCard(page);
  await expect(page).toHaveURL(/\/pricing$/);
  await expect(button(page, 'free')).toHaveText('Go to my repositories');
  expect(fixture.unexpected).toEqual([]);
});

test('a plan chosen and then abandoned is not followed by a later sign-in', async ({ page }) => {
  const fixture = await signInFixture(page);
  await page.goto('/pricing');
  await button(page, 'pro').click();
  await expect(page.locator('.auth-card')).toBeVisible();
  await page.locator('.auth-card').getByRole('button', { name: /Back/ }).click();
  await expect(page.locator('.pricing-card').first()).toBeVisible();
  await page.locator('.landing-header').getByRole('button', { name: 'Sign in', exact: true }).click();
  await signInWithCard(page);
  await expect(page).toHaveURL(/\/pricing$/);
  await expect(button(page, 'pro')).toHaveText('Choose Pro');
  expect(fixture.unexpected).toEqual([]);
});

test('signed in, a plan goes straight to its checkout', async ({ page }) => {
  const fixture = await signInFixture(page);
  await page.goto('/pricing');
  await button(page, 'free').click();
  await signInWithCard(page);
  await expect(button(page, 'pro')).toHaveText('Choose Pro');
  await button(page, 'pro').click();
  await expect(page).toHaveURL(/\/settings\/billing$/);
  await expect(page.locator('form.billing-checkout h3')).toHaveText('Subscribe to Pro');
  await expect(page.locator('form.billing-checkout').getByRole('button', { name: 'Monthly' })).toHaveAttribute('aria-pressed', 'true');
  expect(fixture.unexpected).toEqual([]);
});

for (const width of [390, 320]) {
  test(`the price list fits a ${width}px phone: one column, no sideways scroll, buttons a thumb can hit`, async ({ page }) => {
    const pageErrors = capturePageErrors(page);
    const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
    await page.setViewportSize({ width, height: 800 });
    await page.goto('/pricing');
    await expect(page.locator('.pricing-card').first()).toBeVisible();
    const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(await overflow()).toBeLessThanOrEqual(0);
    const cards = await page.locator('.pricing-card').evaluateAll((els) => els.map((el) => { const r = el.getBoundingClientRect(); return { x: r.x, width: r.width, right: r.right }; }));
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
    await page.getByRole('button', { name: 'Annual', exact: true }).click();
    expect(await overflow()).toBeLessThanOrEqual(0);
    expect(pageErrors).toEqual([]);
    expect(unexpected).toEqual([]);
  });
}

test('the price list is in Korean, with seats and the not-yet label', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
  await page.addInitScript(() => localStorage.setItem('cxt.locale', 'ko'));
  await page.goto('/pricing');
  await expect(page.locator('.pricing-tier-pro .pricing-price')).toHaveText(`$8${ko.pricing.perSeatMonth}`);
  await expect(page.locator('.pricing-tier-basic .pricing-price')).toHaveText(`$6${ko.pricing.perSeatMonth}`);
  await expect(button(page, 'basic')).toHaveText(ko.pricing.unavailable);
  await expect(button(page, 'basic')).toBeDisabled();
  await expect(page.locator('.pricing-tier-pro .pricing-includes')).toContainText(ko.pricing.seatMeans);
  await expect(button(page, 'free')).toHaveText(ko.pricing.ctaGuest);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

/** WCAG contrast of the text of each selector against the first opaque background behind it. */
async function contrasts(page: Page, selectors: string[]): Promise<{ selector: string; ratio: number }[]> {
  return page.evaluate((list) => {
    const parse = (value: string): [number, number, number, number] => {
      const m = /^rgba?\(([^)]+)\)$/.exec(value);
      if (!m) throw new Error(`cannot read colour ${value}`);
      const parts = m[1]!.split(/[ ,/]+/).filter(Boolean).map(Number);
      return [parts[0]!, parts[1]!, parts[2]!, parts[3] ?? 1];
    };
    const luminance = ([r, g, b]: number[]) => {
      const f = (c: number) => { const s = c / 255; return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4; };
      return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
    };
    const backdrop = (el: Element): [number, number, number, number] => {
      for (let node: Element | null = el; node; node = node.parentElement) {
        const c = parse(getComputedStyle(node).backgroundColor);
        if (c[3] === 1) return c;
      }
      return [255, 255, 255, 1];
    };
    return list.map((selector) => {
      const el = document.querySelector(selector);
      if (!el) throw new Error(`no ${selector}`);
      const fg = parse(getComputedStyle(el).color);
      const bg = backdrop(el);
      const [hi, lo] = [luminance(fg), luminance(bg)].sort((a, b) => b - a);
      return { selector, ratio: (hi! + 0.05) / (lo! + 0.05) };
    });
  }, selectors);
}

for (const scheme of ['light', 'dark'] as const) {
  test(`pricing text stays readable in the ${scheme} colour scheme`, async ({ page }) => {
    // The app has one theme so far, so both schemes look the same; the check holds once a dark theme exists.
    const unexpected = await installApiFixture(page, signedOutApi({ body: live }));
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto('/pricing');
    await expect(page.locator('.pricing-card').first()).toBeVisible();
    // The cards draw before the price list arrives; the launch notice needs the list.
    await expect(page.locator('.pricing-notice')).toBeVisible();
    const results = await contrasts(page, [
      '.pricing-hero h1', '.pricing-hero > p', '.pricing-public', '.pricing-notice', '.pricing-tier-pro h2', '.pricing-tier-pro .pricing-summary',
      '.pricing-tier-pro .pricing-price strong', '.pricing-tier-pro .pricing-price span', '.pricing-tier-pro .pricing-first',
      '.pricing-tier-pro .pricing-includes li', '.pricing-tier-pro .pricing-badge', '.pricing-tier-pro button', '.pricing-tier-free button',
      '.pricing-tier-enterprise .pricing-features li.soon', '.pricing-tier-enterprise .pricing-contact', '.pricing-legal',
      '.pricing-matrix thead th:nth-child(3)', '.pricing-matrix tbody th[scope="row"]', '.pricing-matrix td', '.pricing-matrix td.pricing-matrix-price',
      '.pricing-matrix th.pricing-matrix-group', '.pricing-yes', '.pricing-no', '.pricing-matrix .pricing-soon', '.pricing-faq h2',
      '.pricing-question summary', '.pricing-question p',
    ]);
    for (const { selector, ratio } of results) expect(ratio, `${selector} in the ${scheme} scheme`).toBeGreaterThanOrEqual(4.5);
    expect(unexpected).toEqual([]);
  });
}

test('the landing page links to the price list, and so do its header and footer', async ({ page }) => {
  const unexpected = await installApiFixture(page, signedOutApi(billingOff));
  await page.goto('/');
  await expect(page.locator('.landing-nav').getByRole('link', { name: 'Pricing', exact: true })).toBeVisible();
  await expect(page.locator('.landing-footer').getByRole('link', { name: 'Pricing', exact: true })).toBeVisible();
  const link = page.locator('.landing-cta').getByRole('link', { name: 'See plans and prices' });
  await link.focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/pricing$/);
  await expect(page.locator('.pricing-hero h1')).toBeVisible();
  await page.goBack();
  await page.locator('.landing-footer').getByRole('link', { name: 'Pricing', exact: true }).click();
  await expect(page).toHaveURL(/\/pricing$/);
  expect(unexpected).toEqual([]);
});

test('the plans side by side: prices follow the interval, and only Enterprise has its features, with what is not built marked coming', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
  await page.goto('/pricing');
  const table = page.locator('table.pricing-matrix');
  await expect(page.getByRole('heading', { name: 'Compare plans' })).toBeVisible();
  await expect(table.locator('thead th[scope="col"]')).toHaveText(['Plan feature', 'Free', 'Basic', 'Pro', 'Enterprise']);
  const row = (name: string) => table.locator('tbody tr', { has: page.getByRole('rowheader', { name, exact: true }) }).locator('td');
  await expect(row('Price')).toHaveText(['$0', '$6/seat/mo', '$8/seat/mo', '$190/10 people/mo']);
  await expect(row('Storage')).toHaveText(['1 GiB for each private repository; public ones have no limit', '10 GiB for the repository', '10 GiB per seat, shared by the space', 'No limit']);
  await expect(row('Bought for')).toHaveText(['Each repository', 'One repository', 'A personal space or an organization', 'An enterprise account']);
  await expect(row('Teammates')).toHaveText(['Unlimited', 'Unlimited', 'Unlimited', 'Unlimited']);
  await page.getByRole('button', { name: 'Annual', exact: true }).click();
  await expect(row('Price')).toHaveText(['$0', '$60/seat/yr', '$80/seat/yr', '$1,900/10 people/yr']);
  // The same eight features the card says exist, and the two it says are coming.
  await expect(row('Domain verification').nth(3).getByRole('img', { name: 'Included', exact: true })).toBeVisible();
  await expect(row('Owner recovery').nth(0).getByRole('img', { name: 'Not included' })).toBeVisible();
  await expect(row('Owner recovery').nth(2).getByRole('img', { name: 'Not included' })).toBeVisible();
  await expect(table.getByRole('img', { name: 'Included', exact: true })).toHaveCount(9);
  await expect(table.locator('.pricing-soon')).toHaveCount(1);
  await expect(row('Retention policies').nth(3).getByRole('img', { name: 'Included', exact: true })).toBeVisible();
  await expect(row('Audit log export and SIEM delivery').nth(3).getByRole('img', { name: 'Included', exact: true })).toBeVisible();
  await expect(row('Required SSO').nth(3).getByRole('img', { name: 'Included', exact: true })).toBeVisible();
  await expect(row('SCIM provisioning').nth(3).getByRole('img', { name: 'Included', exact: true })).toBeVisible();
  await expect(row('SCIM provisioning').nth(1).getByRole('img', { name: 'Not included' })).toBeVisible();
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

test('the questions open and close from the keyboard and answer what the terms and the refund policy answer', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, signedOutApi({ body: live }));
  await page.goto('/pricing');
  const questions = page.locator('.pricing-question');
  await expect(questions).toHaveCount(7);
  await expect(page.locator('.pricing-question summary')).toHaveText([
    'Are public repositories free?', 'How do I add seats?', 'Does my plan renew automatically?', 'How do I cancel?', 'Can I get a refund?', 'What happens when I go over the storage limit?', 'How do I pay?',
  ]);
  for (let i = 0; i < 7; i++) await expect(questions.nth(i)).not.toHaveAttribute('open', '');
  const refund = questions.filter({ hasText: 'Can I get a refund?' });
  await expect(refund.getByText('Payments are not refunded')).toBeHidden();
  await tabTo(page, refund.locator('summary'));
  await page.keyboard.press('Enter');
  await expect(refund).toHaveAttribute('open', '');
  await expect(refund.getByText('Payments are not refunded, and cancelling only stops the next renewal.')).toBeVisible();
  await page.keyboard.press('Space');
  await expect(refund).not.toHaveAttribute('open', '');
  const storage = questions.filter({ hasText: 'storage limit' });
  await storage.locator('summary').click();
  await expect(storage.getByText('Nothing stored is deleted and everything stays readable.')).toBeVisible();
  await expect(storage.getByText('Pro\'s limit is shared by all the space\'s repositories')).toBeVisible();
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('the table and the questions are in Korean', async ({ page }) => {
  const unexpected = await installApiFixture(page, signedOutApi({ body: basicWaiting }));
  await page.addInitScript(() => localStorage.setItem('cxt.locale', 'ko'));
  await page.goto('/pricing');
  const table = page.locator('table.pricing-matrix');
  await expect(page.getByRole('heading', { name: ko.pricing.compareTitle })).toBeVisible();
  await expect(table.locator('thead th[scope="col"]')).toHaveText([ko.pricing.compareFeature, 'Free', 'Basic', 'Pro', 'Enterprise']);
  await expect(table.locator('tbody tr', { has: page.getByRole('rowheader', { name: ko.pricing.table_price, exact: true }) }).locator('td'))
    .toHaveText(['$0', `$6${ko.pricing.perSeatMonth}`, `$8${ko.pricing.perSeatMonth}`, `$190${ko.pricing.perBundleMonth}`]);
  await expect(table.getByRole('img', { name: ko.pricing.tableYes, exact: true })).toHaveCount(9);
  await expect(page.getByRole('heading', { name: ko.pricing.faqTitle })).toBeVisible();
  await expect(page.locator('.pricing-question summary').first()).toHaveText(ko.pricing.faq_public_q);
  await page.locator('.pricing-question summary', { hasText: ko.pricing.faq_refund_q }).click();
  await expect(page.getByText(ko.pricing.faq_refund_a.split('. ')[0]!)).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  expect(unexpected).toEqual([]);
});
