import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate } from '../src/i18n/index.tsx';
import { en } from '../src/i18n/locales/en.ts';
import { ko } from '../src/i18n/locales/ko.ts';
import { api } from '../src/api.ts';
import {
  DEFAULT_CATALOG, ENTERPRISE_FEATURES, buyerOf, canSubscribe, chosenQuantity, cycleTotal, isPayPalApproval, legalLinksReady, nextPayment, perPerson, placesFor, planOf, quantityFor, scheduleFor, storageOf, tierFor, usd,
  type BillingSpace, type BillingSubscription, type BillingTier,
} from '../src/billing.ts';
import { parseRoute, accountPath } from '../src/route.ts';
import { Pricing } from '../src/components/Pricing.tsx';
import { BillingSettings } from '../src/components/BillingSettings.tsx';

const GiB = 2 ** 30;

test('prices follow the published plans: Basic and Pro per writer, Enterprise per bundle of ten', () => {
  assert.deepEqual(DEFAULT_CATALOG.plans.map((p) => p.terms.tier), ['free', 'basic', 'pro', 'enterprise'], 'Basic between Free and Pro');
  const basic = planOf(DEFAULT_CATALOG, 'basic');
  assert.equal(cycleTotal(basic.monthly!.regular, 1), 600, '$6 a writer of the repository');
  assert.equal(cycleTotal(basic.annual!.regular, 1), 6000, '$60 a writer a year');
  assert.equal(cycleTotal(basic.monthly!.regular, 3), 1800, 'three seats');
  assert.equal(cycleTotal(scheduleFor(basic, 'monthly', true)!.trial!, 3), 0, 'Basic first month free');
  assert.equal(cycleTotal(scheduleFor(basic, 'annual', true)!.trial!, 1), 4200, 'Basic first year 30% off: $42 a writer');
  assert.equal(basic.annual_promotion_percent, 30);
  const pro = planOf(DEFAULT_CATALOG, 'pro');
  const enterprise = planOf(DEFAULT_CATALOG, 'enterprise');
  assert.equal(cycleTotal(pro.monthly!.regular, 1), 800, '$8 a writer');
  assert.equal(cycleTotal(pro.annual!.regular, 1), 8000, '$80 a writer a year');
  assert.equal(cycleTotal(pro.monthly!.regular, 3), 2400, 'three seats');
  assert.equal(cycleTotal(enterprise.monthly!.regular, 2), 38000, 'two bundles');
  assert.equal(cycleTotal(enterprise.annual!.regular, 1), 190000);
  // Every paid plan has a quantity: no schedule is flat any more.
  for (const plan of [basic, pro, enterprise]) {
    for (const schedule of [plan.monthly, plan.annual, plan.monthly_promotion, plan.annual_promotion]) assert.equal('flat' in schedule!, false);
  }
  // The launch offer: the first month free, the first year off.
  assert.equal(cycleTotal(scheduleFor(pro, 'monthly', true)!.trial!, 3), 0);
  assert.equal(cycleTotal(scheduleFor(pro, 'annual', true)!.trial!, 1), 5600, 'Pro first year 30% off: $56 a writer');
  assert.equal(cycleTotal(scheduleFor(pro, 'annual', true)!.trial!, 3), 16800);
  assert.equal(pro.annual_promotion_percent, 30);
  assert.equal(cycleTotal(scheduleFor(enterprise, 'annual', true)!.trial!, 1), 114000, 'Enterprise first year 40% off');
  assert.equal(enterprise.annual_promotion_percent, 40);
  assert.equal(cycleTotal(scheduleFor(enterprise, 'annual', true)!.regular, 3), 570000);
  assert.equal(scheduleFor(pro, 'monthly', false)!.trial, undefined, 'the regular plan has no trial');
  assert.equal(perPerson(enterprise, 'monthly'), 1900, '$19 a person');
  assert.equal(perPerson(pro, 'monthly'), 800);
  assert.equal(usd(19000), '$190');
  assert.equal(usd(1250), '$12.50');
});

test('Basic is a seat for each writer of a repository with 10 GiB for it; Pro a seat for each writer of a space with 10 GiB each; Enterprise bundles of ten with no storage limit', () => {
  const basic = planOf(DEFAULT_CATALOG, 'basic').terms;
  assert.equal(basic.unit, 'seat');
  assert.equal(basic.scope, 'repository');
  assert.equal(quantityFor(basic, 0), 1, 'at least one seat');
  assert.equal(quantityFor(basic, 4), 4);
  assert.equal(storageOf(basic, 1), 10 * GiB);
  assert.equal(storageOf(basic, 5), 10 * GiB, '10 GiB for the repository, whatever its seats');
  const pro = planOf(DEFAULT_CATALOG, 'pro').terms;
  assert.equal(pro.unit, 'seat');
  assert.equal(pro.scope, 'space');
  assert.equal(quantityFor(pro, 0), 1, 'at least one seat');
  assert.equal(quantityFor(pro, 1), 1);
  assert.equal(quantityFor(pro, 3), 3);
  assert.equal(quantityFor(pro, 5000), 1000, 'past the most a checkout sells');
  assert.equal(storageOf(pro, 1), 10 * GiB);
  assert.equal(storageOf(pro, 3), 30 * GiB, 'pooled: 3 seats give 30 GiB');
  const enterprise = planOf(DEFAULT_CATALOG, 'enterprise').terms;
  assert.equal(quantityFor(enterprise, 0), 1);
  assert.equal(quantityFor(enterprise, 10), 1);
  assert.equal(quantityFor(enterprise, 11), 2);
  assert.equal(quantityFor(enterprise, 23), 3);
  assert.equal(storageOf(enterprise, 3), 0, 'Enterprise has no storage limit');
  assert.equal(enterprise.storage_limited, false);
  assert.equal(planOf(DEFAULT_CATALOG, 'free').terms.scope, 'repository');
  assert.equal(storageOf(planOf(DEFAULT_CATALOG, 'free').terms, 1), GiB);
  // A personal space buys Pro, as an organization does.
  assert.equal(tierFor({ kind: 'user' }), 'pro');
  assert.equal(tierFor({ kind: 'organization' }), 'pro');
  assert.equal(tierFor({ kind: 'enterprise' }), 'enterprise');
  assert.equal(tierFor({ kind: 'organization', covered_by: 'enterprise' }), undefined, 'what Enterprise covers buys nothing');
  assert.equal(tierFor({ kind: 'repository' }), 'basic', 'a repository buys Basic');
  for (const covered_by of ['pro', 'enterprise', 'operator'] as const) assert.equal(tierFor({ kind: 'repository', covered_by }), undefined, `what ${covered_by} covers buys nothing`);
  assert.equal(tierFor({ kind: 'repository', public: true }), undefined, 'a public repository is already free');
  assert.equal(tierFor({ kind: 'repository', public: false }), 'basic', 'a private repository buys Basic');
});

test('a typed seat count never goes below what the people need', () => {
  assert.equal(chosenQuantity('', 3), 3);
  assert.equal(chosenQuantity('1', 3), 3);
  assert.equal(chosenQuantity('0', 3), 3);
  assert.equal(chosenQuantity('-4', 3), 3);
  assert.equal(chosenQuantity('abc', 3), 3);
  assert.equal(chosenQuantity('3', 3), 3);
  assert.equal(chosenQuantity('5', 3), 5);
  assert.equal(chosenQuantity('5.9', 3), 5);
});

/** Answers every fetch with `body` while `run` runs, and lists what was sent. */
async function withFetch(body: unknown, run: () => Promise<unknown>): Promise<{ url: string; method: string; body: unknown }[]> {
  const sent: { url: string; method: string; body: unknown }[] = [];
  const original = globalThis.fetch;
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    sent.push({ url: String(input), method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined });
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
  }) as typeof fetch;
  try {
    await run();
  } finally {
    globalThis.fetch = original;
  }
  return sent;
}

test('checkout sends a quantity, never bundles, and a quantity change goes to /billing/quantity', async () => {
  const personal = { kind: 'namespace', id: 'ns-alice' } as const;
  const redirect = { subscription_id: 'I-1', approve_url: 'https://www.sandbox.paypal.com/x' };
  assert.deepEqual(await withFetch(redirect, () => api.billingCheckout(personal, 'pro', 'annual', 4)), [
    { url: '/api/v1/billing/checkout', method: 'POST', body: { subject: personal, tier: 'pro', interval: 'annual', quantity: 4 } },
  ]);
  assert.deepEqual(await withFetch(redirect, () => api.billingCheckout(personal, 'pro', 'monthly')), [
    { url: '/api/v1/billing/checkout', method: 'POST', body: { subject: personal, tier: 'pro', interval: 'monthly' } },
  ], 'no quantity: what the people need');
  const repository = { kind: 'repository', id: 'ws-notes' } as const;
  assert.deepEqual(await withFetch(redirect, () => api.billingCheckout(repository, 'basic', 'monthly', 3)), [
    { url: '/api/v1/billing/checkout', method: 'POST', body: { subject: repository, tier: 'basic', interval: 'monthly', quantity: 3 } },
  ], 'Basic for a repository, by seat');
  assert.deepEqual(await withFetch(redirect, () => api.billingQuantity(personal, 5)), [
    { url: '/api/v1/billing/quantity', method: 'POST', body: { subject: personal, quantity: 5 } },
  ]);
});

test('only PayPal approval pages are followed, and checkout waits for the legal pages', () => {
  assert.equal(isPayPalApproval('https://www.sandbox.paypal.com/webapps/billing/subscriptions?ba_token=BA-1'), true);
  assert.equal(isPayPalApproval('https://www.paypal.com/webapps/billing/subscriptions?ba_token=BA-1'), true);
  assert.equal(isPayPalApproval('http://www.paypal.com/x'), false);
  assert.equal(isPayPalApproval('https://www.paypal.com.example.test/x'), false);
  assert.equal(isPayPalApproval('javascript:alert(1)'), false);
  assert.equal(legalLinksReady({ terms: '', refund: '' }), false);
  assert.equal(legalLinksReady({ terms: 'https://cxthub.test/terms', refund: '' }), false);
  assert.equal(legalLinksReady({ terms: 'https://cxthub.test/terms', refund: 'https://cxthub.test/refund' }), true);
});

test('billing settings has its own address', () => {
  assert.deepEqual(parseRoute('/settings/billing', '?subscription_id=I-1&paypal=return'), { kind: 'account', section: 'billing' });
  assert.equal(accountPath('billing'), '/settings/billing');
  assert.deepEqual(parseRoute('/settings/billing/new'), { kind: 'notFound' });
});

function render(element: ReactElement, data: [unknown[], unknown][] = []): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  client.setQueryData(['me'], null);
  for (const [key, value] of data) client.setQueryData(key, value);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element)));
}

test('the pricing page shows four plans, Basic and Pro per writer, and marks what Enterprise does not have yet', () => {
  const html = render(createElement(Pricing, {}));
  assert.equal((html.match(/<article class="pub-plan"/g) ?? []).length, 4);
  const order = ['free', 'basic', 'pro', 'enterprise'].map((tier) => html.indexOf(`data-tier="${tier}"`));
  assert.ok(order.every((at, i) => at >= 0 && (i === 0 || at > order[i - 1])), 'Free, Basic, Pro, Enterprise in order');
  for (const price of ['$0', '$6', '$8', '$190']) assert.ok(html.includes(`data-part="price">${price}<`), price);
  for (const gone of ['$12', '$24']) assert.ok(!html.includes(`data-part="price">${gone}<`), gone);
  const unlimited = html.match(/<li><b>[^<]+<\/b><\/li>/g) ?? [];
  assert.equal(unlimited.length, 4, 'every card says teammates are unlimited');
  // The cards say what is coming; the comparison table repeats it, so only the cards are counted here.
  const cards = (html.match(/<article[\s\S]*?<\/article>/g) ?? []).join('');
  assert.equal((cards.match(/<li>[^<]+ <span class="ds-b">/g) ?? []).length, ENTERPRISE_FEATURES.filter((f) => !f.ready).length);
  assert.ok(ENTERPRISE_FEATURES.some((f) => f.ready));
  const unit = (locale: 'en' | 'ko', tier: 'free' | 'basic' | 'pro' | 'enterprise', size: string) => translate(locale, `pricing.unit_${tier}`, { size, bundle: '$190', period: translate(locale, 'pricing.perMonth') });
  for (const [tier, size] of [['free', '1 GiB'], ['basic', '10 GiB'], ['pro', '10 GiB'], ['enterprise', '0 GiB']] as const) {
    assert.ok(html.includes(unit('en', tier, size)) || html.includes(unit('ko', tier, size)), `${tier} names its unit`);
  }
  assert.ok(html.includes(translate('en', 'pricing.perSeatMonth')) || html.includes(translate('ko', 'pricing.perSeatMonth')), 'Pro is priced per writer');
  assert.doesNotMatch(html, /href="\/terms"/, 'no link to a page that does not exist');
});

test('billing and pricing texts name Basic for a repository, and none offers the old prices', () => {
  for (const [name, messages] of [['en', en], ['ko', ko]] as const) {
    for (const section of [messages.pricing, messages.billing]) {
      for (const [key, value] of Object.entries(section)) {
        assert.doesNotMatch(value, /\$12\b|\$24\b|100 GiB/, `${name} ${key}`);
      }
    }
    assert.equal(messages.pricing.name_basic, 'Basic');
    assert.match(messages.pricing.storageBody, /Basic/, `${name} storage names Basic`);
    assert.ok(messages.billing.kind_repository && messages.billing.writers_repository && messages.billing.includes_basic, `${name} repository texts`);
  }
});

const space = (over: Partial<BillingSpace>): BillingSpace => ({
  subject: { kind: 'namespace', id: 'ns_alice' }, kind: 'user', slug: 'alice', name: 'Alice',
  entitlement: { tier: 'free', quantity: 1, storage_bytes: GiB }, subscription: null, next_billing_at: null, ends_at: null, pending_approval: false,
  payer_left: false, promotion_eligible: true, storage: { plan: '', current_bytes: 0, limit_bytes: 0, state: 'metering' }, people: 1, required_quantity: 1, ...over,
});

const paid = (over: Partial<BillingSubscription> = {}, at: Partial<BillingSpace> = {}): BillingSpace => space({
  subject: { kind: 'namespace', id: 'ns_acme' }, kind: 'organization', slug: 'acme', name: 'Acme', people: 3, required_quantity: 3,
  entitlement: { tier: 'pro', quantity: 4, storage_bytes: 40 * GiB, subscription_id: 'I-PRO' }, next_billing_at: '2027-02-05T00:00:00Z',
  subscription: { provider: 'paypal', subscription_id: 'I-PRO', subject: { kind: 'namespace', id: 'ns_acme' }, created_by: 'u_alice', tier: 'pro', interval: 'monthly', quantity: 4,
    status: 'ACTIVE', current_period_end: '2027-02-05T00:00:00Z', promo: false, activated_at: '2026-12-05T00:00:00Z', shortfall_due_at: null, created_at: '2026-12-05T00:00:00Z', updated_at: '2026-12-05T00:00:00Z', ...over }, ...at });

test('the next payment is the amount the server gives, and unknown without it', () => {
  assert.equal(nextPayment(paid({ next_payment_cents: 3200 })), 3200);
  assert.equal(nextPayment(paid({ next_payment_cents: 3200 }), 7), 5600, 'with other seats, at the price of one in that amount');
  assert.equal(nextPayment(paid({ next_payment_cents: 3201 })), 3201, 'the amount stands even when it is no whole price of a seat');
  assert.equal(nextPayment(paid({ next_payment_cents: 3201 }), 7), undefined);
  assert.equal(nextPayment(paid()), undefined, 'the web app works no amount out by itself');
  assert.equal(nextPayment(paid({ next_payment_cents: 3200 }, { next_billing_at: null })), undefined);
  assert.equal(nextPayment(space({})), undefined);
});

test('the billing page shows only amounts the server answered', () => {
  const overview: [unknown[], unknown] = [['billing'], { promotion_until: '2099-01-01T00:00:00Z', spaces: [paid({ next_payment_cents: 3200 }), space({})] }];
  const known = render(createElement(BillingSettings), [overview, [['billing-plans'], DEFAULT_CATALOG]]);
  assert.ok(known.includes('<p class="bill-due">$32</p>'), 'the next payment');
  assert.ok(known.includes('4 seats \u00d7 $8/mo') && known.includes('<b>$32/mo</b>'), 'with its arithmetic');
  assert.ok(known.includes('1 seat \u00d7 $8/mo = $8/mo'), 'what Pro would cost the free space');
  const unknown = render(createElement(BillingSettings), [[['billing'], { promotion_until: '2099-01-01T00:00:00Z', spaces: [paid(), space({})] }]]);
  assert.ok(unknown.includes('class="bill-due is-date"'), 'the date stands alone');
  assert.ok(!unknown.includes('$'), 'no amount without the next payment and the list');
});

test('the places of a tier say which can buy it, which have it already, and why another cannot', () => {
  const at = '2026-12-01T00:00:00Z';
  const held = (slug: string, over: Partial<BillingSubscription>, more: Partial<BillingSpace> = {}): BillingSpace => space({ subject: { kind: 'namespace', id: `ns_${slug}` }, slug, entitlement: { tier: 'pro', quantity: 1, storage_bytes: 10 * GiB },
    subscription: { provider: 'paypal', subscription_id: 'I-1', subject: { kind: 'namespace', id: `ns_${slug}` }, created_by: 'u', tier: 'pro', interval: 'monthly', quantity: 1, status: 'ACTIVE', current_period_end: null,
      promo: false, activated_at: at, shortfall_due_at: null, created_at: at, updated_at: at, ...over }, ...more });
  const active = held('active', {}), cancelled = held('cancelled', { status: 'CANCELLED' }), given = held('given', { provider: 'operator' }), ending = held('ending', { provider: 'operator', current_period_end: '2027-03-31T00:00:00Z' });
  const stopped = held('stopped', { status: 'SUSPENDED' }, { entitlement: { tier: 'free', quantity: 1, storage_bytes: GiB } });
  const covered = held('covered', {}, { covered_by: 'enterprise', subscription: null, entitlement: { tier: 'enterprise', quantity: 1, storage_bytes: 0 } });
  assert.deepEqual([space({}), active, cancelled, given, stopped].map(canSubscribe), [true, false, true, false, false]);
  const states = (spaces: BillingSpace[], tier: BillingTier) => placesFor(spaces, tier).map(({ space: { slug }, state }) => `${slug} ${state}`);
  assert.deepEqual(states([covered, stopped, ending, active, given, cancelled, space({})], 'pro'),
    [`${space({}).slug} open`, 'cancelled open', 'active subscribed', 'given subscribed', 'ending given', 'stopped stopped', 'covered covered'], 'what can be bought first, and first of it what has no plan');
  // Three enterprises of which one is subscribed: the plan can be bought for the other two.
  const enterprise = (slug: string, tier: BillingTier) => held(slug, {}, { subject: { kind: 'enterprise', id: slug }, kind: 'enterprise', entitlement: { tier, quantity: 1, storage_bytes: 0 }, ...(tier === 'free' ? { subscription: null } : {}) });
  assert.deepEqual(states([enterprise('one', 'enterprise'), enterprise('two', 'free'), enterprise('three', 'free'), active], 'enterprise'), ['two open', 'three open', 'one subscribed']);
  const repository = (slug: string, more: Partial<BillingSpace>) => space({ subject: { kind: 'repository', id: slug }, kind: 'repository', slug, ...more });
  assert.deepEqual(states([repository('a/open-source', { public: true }), repository('a/in-pro', { covered_by: 'pro' }), repository('a/app', {})], 'basic'), ['a/app open', 'a/in-pro covered', 'a/open-source public']);
  assert.deepEqual(states([active], 'enterprise'), []);
  assert.equal(buyerOf([cancelled, space({})], 'pro')?.slug, space({}).slug, 'a space without a plan before one that cancelled its own');
  assert.equal(buyerOf([cancelled], 'pro'), cancelled);
});

test('the billing page lists each space with its repositories, enterprises, then repositories owned elsewhere', () => {
  const repo = (id: string, parent: string, over: Partial<BillingSpace>) => space({ subject: { kind: 'repository', id }, kind: 'repository', slug: `${parent}/${id}`, name: id,
    parent: { kind: 'namespace', id: `ns_${parent}` }, people: 2, required_quantity: 2, storage: { plan: 'free', current_bytes: GiB / 4, limit_bytes: GiB, state: 'active' }, ...over });
  const shown = render(createElement(BillingSettings), [[['billing'], { promotion_until: '2099-01-01T00:00:00Z', spaces: [
    space({}),
    repo('notes', 'alice', {}),
    space({ subject: { kind: 'namespace', id: 'ns_acme' }, kind: 'organization', slug: 'acme', name: 'Acme', people: 3, required_quantity: 3,
      entitlement: { tier: 'pro', quantity: 3, storage_bytes: 30 * GiB } }),
    repo('api', 'acme', { covered_by: 'pro', people: undefined, required_quantity: undefined }),
    space({ subject: { kind: 'enterprise', id: 'ep_1' }, kind: 'enterprise', slug: 'acme-group', name: 'Acme Group', people: 23, required_quantity: 3 }),
    repo('shared', 'bob', { elsewhere: true, promotion_eligible: false, people: 4, required_quantity: 4,
      entitlement: { tier: 'basic', quantity: 3, storage_bytes: 10 * GiB },
      storage: { plan: 'basic', current_bytes: 2 * GiB, limit_bytes: 10 * GiB, state: 'active' },
      next_billing_at: '2027-01-01T00:00:00Z',
      subscription: { provider: 'paypal', subscription_id: 'I-BASIC', subject: { kind: 'repository', id: 'shared' }, created_by: 'u_alice', tier: 'basic', interval: 'monthly',
        quantity: 3, status: 'ACTIVE', current_period_end: '2027-01-01T00:00:00Z', promo: false, activated_at: '2026-12-01T00:00:00Z', shortfall_due_at: '2027-01-01T00:00:00Z',
        created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' } }),
  ] }]]);
  assert.equal((shown.match(/<section class="bill-space"/g) ?? []).length, 4, 'three spaces and the repositories of other creators');
  const card = (id: string) => shown.slice(shown.indexOf(`id="billing-space-${id}"`), shown.indexOf('</section>', shown.indexOf(`id="billing-space-${id}"`)));
  const row = (id: string) => shown.slice(shown.indexOf(`id="billing-space-repository-${id}"`), shown.indexOf('</li>', shown.indexOf(`id="billing-space-repository-${id}"`)));
  assert.match(card('namespace-ns_alice'), /Subscribe to Pro/, 'a personal space buys Pro');
  assert.ok(card('namespace-ns_alice').includes('alice/notes'), 'the personal repository is listed under its space');
  assert.match(row('notes'), /Subscribe to Basic/, 'a repository buys Basic');
  assert.match(row('notes'), /role="meter"[^>]*aria-valuemax="1073741824"/, 'Free counts against 1 GiB');
  assert.ok(card('namespace-ns_acme').includes('acme/api'), 'the organization repository is listed under its organization');
  assert.match(row('api'), new RegExp(translate('en', 'billing.coveredBy_pro').slice(0, 20)), 'Pro covers its repositories');
  assert.doesNotMatch(row('api'), /role="meter"|Subscribe to Basic/, 'a covered repository has no limit or plan of its own');
  assert.match(card('enterprise-ep_1'), /Subscribe to Enterprise/);
  const elsewhere = card('elsewhere');
  assert.ok(elsewhere.includes('bob/shared'), 'a repository owned elsewhere has its own card');
  assert.match(row('shared'), /role="meter"[^>]*aria-valuemax="10737418240"/, 'Basic counts against 10 GiB');
  assert.match(row('shared'), /Approve 4 seats at PayPal/, 'a Basic short of seats asks for them');
  assert.ok(row('shared').includes(translate('en', 'billing.writers_repository').slice(0, 30)), 'who writes to a repository');
});
