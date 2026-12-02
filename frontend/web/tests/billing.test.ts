import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider } from '../src/i18n/index.tsx';
import {
  DEFAULT_CATALOG, chargedQuantity, cheapestTier, cycleTotal, isPayPalApproval, legalLinksReady, onFlatOffer, planOf, promotionSeatCap, quantityFor, regularCost, usd,
} from '../src/billing.ts';
import { parseRoute, accountPath } from '../src/route.ts';
import { Pricing } from '../src/components/Pricing.tsx';

const monthly = (tier: 'free' | 'basic' | 'pro' | 'unlimited', people: number) => regularCost(planOf(DEFAULT_CATALOG, tier), 'monthly', people);

test('prices follow the published plans', () => {
  assert.equal(monthly('free', 1), 0);
  assert.equal(monthly('free', 40), 0, 'Free has no limit on people');
  assert.equal(monthly('basic', 1), 1200);
  assert.equal(monthly('basic', 5), 1200 + 4 * 800);
  assert.equal(monthly('basic', 6), undefined, 'Basic stops at five');
  assert.equal(monthly('pro', 1), 2400, 'Pro charges its three included people');
  assert.equal(monthly('pro', 17), 19200);
  assert.equal(monthly('pro', 18), 20400);
  assert.equal(monthly('unlimited', 18), 19400, 'two bundles');
  const pro = planOf(DEFAULT_CATALOG, 'pro');
  assert.equal(cycleTotal(pro.annual!.regular, 3), 24000);
  // The Basic and Pro first-year offers are flat: one price for the included people.
  assert.equal(pro.annual_promotion!.flat, true);
  assert.equal(chargedQuantity(pro.annual_promotion, 3), 1);
  assert.equal(cycleTotal(pro.annual_promotion!.trial!, 1), 14400, 'Pro annual first year is 40% off, for 3 people');
  assert.equal(cycleTotal(pro.annual_promotion!.regular, 1), 24000);
  assert.equal(cycleTotal(planOf(DEFAULT_CATALOG, 'basic').annual_promotion!.trial!, 1), 8400);
  assert.equal(planOf(DEFAULT_CATALOG, 'unlimited').annual_promotion!.flat, undefined, 'Unlimited keeps its bundles');
  assert.equal(cycleTotal(pro.annual!.regular, 4), 36000, 'after people are added, four people at the regular price');
  assert.equal(promotionSeatCap('pro'), 10);
  assert.equal(promotionSeatCap('basic'), 5);
  assert.equal(onFlatOffer({ tier: 'pro', interval: 'annual', promo: true }), true);
  assert.equal(onFlatOffer({ tier: 'pro', interval: 'annual', promo: false }), false);
  assert.equal(onFlatOffer({ tier: 'unlimited', interval: 'annual', promo: true }), false);
  assert.equal(cycleTotal(planOf(DEFAULT_CATALOG, 'unlimited').annual_promotion!.trial!, 1), 58200);
  assert.equal(cycleTotal(pro.monthly_promotion!.trial!, 9), 0, 'the first month is free');
  assert.equal(quantityFor(planOf(DEFAULT_CATALOG, 'unlimited').terms, 11), 2);
});

test('the comparison marks the cheapest plan for each size', () => {
  // Free is $0 at any size; the comparison marks the cheapest paid plan.
  assert.equal(cheapestTier(DEFAULT_CATALOG, 1), 'basic');
  assert.equal(cheapestTier(DEFAULT_CATALOG, 2), 'basic');
  assert.equal(cheapestTier(DEFAULT_CATALOG, 9), 'pro');
  assert.equal(cheapestTier(DEFAULT_CATALOG, 10), 'unlimited');
  assert.equal(cheapestTier(DEFAULT_CATALOG, 17), 'pro', '17 people: Pro $192 against Unlimited $194');
  assert.equal(cheapestTier(DEFAULT_CATALOG, 18), 'unlimited', '18 people: Unlimited $194 against Pro $204');
  assert.equal(usd(19400), '$194');
  assert.equal(usd(1250), '$12.50');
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

function render(element: ReactElement): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  client.setQueryData(['me'], null);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element)));
}

test('the pricing page shows four plans and the comparison by size', () => {
  const html = render(createElement(Pricing, {}));
  assert.equal((html.match(/<article class="pricing-card/g) ?? []).length, 4);
  for (const price of ['$0', '$12', '$24', '$97']) assert.ok(html.includes(`<strong>${price}</strong>`), price);
  assert.match(html, /class="pricing-compare"/);
  assert.equal((html.match(/class="cheapest"/g) ?? []).length, 11, 'one cheapest plan per row');
  assert.doesNotMatch(html, /href="\/terms"/, 'no link to a page that does not exist');
});
