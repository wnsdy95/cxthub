import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate } from '../src/i18n/index.tsx';
import {
  DEFAULT_CATALOG, ENTERPRISE_FEATURES, bundlesFor, cycleTotal, isPayPalApproval, legalLinksReady, perPerson, planOf, scheduleFor, storageOf, tiersFor, usd,
} from '../src/billing.ts';
import { parseRoute, accountPath } from '../src/route.ts';
import { Pricing } from '../src/components/Pricing.tsx';

test('prices follow the published plans', () => {
  const basic = planOf(DEFAULT_CATALOG, 'basic');
  const pro = planOf(DEFAULT_CATALOG, 'pro');
  const enterprise = planOf(DEFAULT_CATALOG, 'enterprise');
  assert.equal(cycleTotal(basic.monthly!.regular, 1), 1200);
  assert.equal(cycleTotal(pro.monthly!.regular, 1), 2400);
  assert.equal(cycleTotal(basic.annual!.regular, 1), 12000);
  assert.equal(cycleTotal(pro.annual!.regular, 1), 24000);
  assert.equal(cycleTotal(enterprise.monthly!.regular, 2), 38000, 'two bundles');
  assert.equal(cycleTotal(enterprise.annual!.regular, 1), 190000);
  // Basic and Pro are flat: no quantity.
  assert.equal(basic.monthly!.flat, true);
  assert.equal(enterprise.monthly!.flat, undefined);
  // The launch offer: the first month free, the first year off.
  assert.equal(cycleTotal(scheduleFor(pro, 'monthly', true)!.trial!, 1), 0);
  assert.equal(cycleTotal(scheduleFor(basic, 'annual', true)!.trial!, 1), 8400, 'Basic first year 30% off');
  assert.equal(cycleTotal(scheduleFor(pro, 'annual', true)!.trial!, 1), 14400, 'Pro first year 40% off');
  assert.equal(cycleTotal(scheduleFor(enterprise, 'annual', true)!.trial!, 1), 114000, 'Enterprise first year 40% off');
  assert.equal(cycleTotal(scheduleFor(enterprise, 'annual', true)!.regular, 3), 570000);
  assert.equal(scheduleFor(pro, 'monthly', false)!.trial, undefined, 'the regular plan has no trial');
  assert.equal(perPerson(enterprise, 'monthly'), 1900, '$19 a person');
  assert.equal(usd(19000), '$190');
  assert.equal(usd(1250), '$12.50');
});

test('Enterprise is counted in bundles of ten; other plans hold any number of people', () => {
  const enterprise = planOf(DEFAULT_CATALOG, 'enterprise').terms;
  assert.equal(bundlesFor(enterprise, 0), 1);
  assert.equal(bundlesFor(enterprise, 10), 1);
  assert.equal(bundlesFor(enterprise, 11), 2);
  assert.equal(bundlesFor(enterprise, 23), 3);
  assert.equal(storageOf(enterprise, 3), 3 * 2 ** 40);
  assert.equal(bundlesFor(planOf(DEFAULT_CATALOG, 'basic').terms, 20), 1, 'Basic holds twenty people');
  assert.deepEqual(tiersFor({ kind: 'namespace', id: 'ns_1' }), ['basic', 'pro']);
  assert.deepEqual(tiersFor({ kind: 'enterprise', id: 'ep_1' }), ['enterprise']);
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

test('the pricing page shows four plans, unlimited teammates on each, and what Enterprise has and does not have yet', () => {
  const html = render(createElement(Pricing, {}));
  assert.equal((html.match(/<article class="pricing-card/g) ?? []).length, 4);
  for (const price of ['$0', '$12', '$24', '$190']) assert.ok(html.includes(`<strong>${price}</strong>`), price);
  const unlimited = html.match(/<li><strong>[^<]+<\/strong><\/li>/g) ?? [];
  assert.equal(unlimited.length, 4, 'every card says teammates are unlimited');
  assert.doesNotMatch(html, /class="pricing-compare"/, 'no comparison by people');
  assert.equal((html.match(/class="pricing-soon"/g) ?? []).length, ENTERPRISE_FEATURES.filter((f) => !f.ready).length);
  assert.ok(ENTERPRISE_FEATURES.filter((f) => !f.ready).length > 0 && ENTERPRISE_FEATURES.some((f) => f.ready));
  const bundle = (locale: 'en' | 'ko') => translate(locale, 'pricing.enterpriseBundle', { bundle: '$190', person: '$19', period: translate(locale, 'pricing.perMonth') });
  assert.ok(html.includes(bundle('en')) || html.includes(bundle('ko')), 'Enterprise is priced per ten people and per person');
  assert.doesNotMatch(html, /href="\/terms"/, 'no link to a page that does not exist');
});
