import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate, type Locale } from '../src/i18n/index.tsx';
import { en } from '../src/i18n/locales/en.ts';
import { enLegal } from '../src/i18n/locales/en.legal.ts';
import { ko } from '../src/i18n/locales/ko.ts';
import { koLegal } from '../src/i18n/locales/ko.legal.ts';
import { GiB, DEFAULT_CATALOG, ENTERPRISE_FEATURES, contactLink, cycleTotal, planOf, scheduleFor, type BillingCatalog, type BillingTier } from '../src/billing.ts';
import { OPERATOR } from '../src/legal.ts';
import {
  CHOICE_MAX_AGE_MS, checkoutPath, forgetChoice, rememberChoice, takeChoice, type ChoiceStore, type PlanChoice,
} from '../src/pricingChoice.ts';
import { Pricing, offerOf } from '../src/components/Pricing.tsx';

const source = (path: string) => readFileSync(resolve(process.cwd(), path), 'utf8');

// --- The built-in price list, which the page shows when the server cannot
// be read, is the table in docs/PRICING.md.

// The frontend's own export holds no docs/: there the checks against it are skipped, and the monorepo's run makes them.
const docsPath = resolve(process.cwd(), '../../docs/PRICING.md');
const docs = existsSync(docsPath) ? readFileSync(docsPath, 'utf8') : '';
const noDocs = docs ? false : 'docs/PRICING.md is not part of the component export';

/** The first table of the current decision: a plan's cells, by its name. */
function planRow(name: string): string[] {
  const line = docs.split('\n').find((l) => l.startsWith(`| ${name} |`));
  assert.ok(line, `docs/PRICING.md has a table row for ${name}`);
  return line.split('|').slice(1, -1).map((cell) => cell.trim());
}

/** The first dollar amount in a cell, in cents. */
function cents(cell: string): number {
  const match = /\$([\d,]+(?:\.\d+)?)/.exec(cell);
  assert.ok(match, `a price in "${cell}"`);
  return Math.round(Number(match[1]!.replace(/,/g, '')) * 100);
}

test('the built-in prices are the monthly and annual prices of docs/PRICING.md', { skip: noDocs }, () => {
  const [, freeMonthly, freeAnnual] = planRow('Free');
  assert.equal(cents(freeMonthly!), 0);
  assert.equal(freeAnnual, '–', 'Free has no annual price');
  assert.equal(planOf(DEFAULT_CATALOG, 'free').monthly, null);
  assert.equal(planOf(DEFAULT_CATALOG, 'free').annual, null);
  for (const [name, tier] of [['Basic', 'basic'], ['Pro', 'pro'], ['Enterprise', 'enterprise']] as const) {
    const [, monthly, annual] = planRow(name);
    const plan = planOf(DEFAULT_CATALOG, tier);
    assert.equal(cycleTotal(plan.monthly!.regular, 1), cents(monthly!), `${name} monthly`);
    assert.equal(cycleTotal(plan.annual!.regular, 1), cents(annual!), `${name} annual`);
  }
  assert.match(planRow('Basic')[1]!, /a seat/);
  assert.match(planRow('Pro')[1]!, /a seat/);
  assert.match(planRow('Enterprise')[1]!, /per 10 people/);
  assert.equal(planOf(DEFAULT_CATALOG, 'basic').terms.unit, 'seat');
  assert.equal(planOf(DEFAULT_CATALOG, 'pro').terms.unit, 'seat');
  assert.equal(planOf(DEFAULT_CATALOG, 'enterprise').terms.unit, 'bundle');
  assert.equal(planOf(DEFAULT_CATALOG, 'enterprise').terms.seats_per_unit, 10);
});

test('the built-in storage and what each plan is bought for are those of docs/PRICING.md', { skip: noDocs }, () => {
  const gib = (cell: string) => Number(/(\d+) GiB/.exec(cell)?.[1]) * GiB;
  const free = planRow('Free')[4]!, basic = planRow('Basic')[4]!, pro = planRow('Pro')[4]!, enterprise = planRow('Enterprise')[4]!;
  assert.match(free, /for each private repository/);
  assert.match(free, /no limit for a public one/);
  assert.equal(planOf(DEFAULT_CATALOG, 'free').terms.storage_bytes, gib(free));
  assert.equal(planOf(DEFAULT_CATALOG, 'free').terms.scope, 'repository');
  assert.match(basic, /for the repository/);
  assert.equal(planOf(DEFAULT_CATALOG, 'basic').terms.storage_bytes, gib(basic));
  assert.equal(planOf(DEFAULT_CATALOG, 'basic').terms.storage_per_unit, false, 'Basic: 10 GiB for the repository, whatever its seats');
  assert.equal(planOf(DEFAULT_CATALOG, 'basic').terms.scope, 'repository');
  assert.match(pro, /for each seat/);
  assert.equal(planOf(DEFAULT_CATALOG, 'pro').terms.storage_bytes, gib(pro));
  assert.equal(planOf(DEFAULT_CATALOG, 'pro').terms.storage_per_unit, true, 'Pro: 10 GiB for each seat, shared by the space');
  assert.equal(planOf(DEFAULT_CATALOG, 'pro').terms.scope, 'space');
  assert.match(enterprise, /no storage limit/);
  assert.equal(planOf(DEFAULT_CATALOG, 'enterprise').terms.storage_limited, false);
  assert.equal(planOf(DEFAULT_CATALOG, 'enterprise').terms.scope, 'enterprise');
});

test('the built-in launch promotion is the one docs/PRICING.md decided', { skip: noDocs }, () => {
  const start = docs.indexOf('**Launch promotion**');
  assert.ok(start >= 0, 'docs/PRICING.md names the launch promotion');
  const paragraph = docs.slice(start, docs.indexOf('\n\n', start)).replace(/\s+/g, ' ');
  assert.match(paragraph, /every monthly plan's first month is free/);
  const annual = /30% off for Basic \(\$(\d+) a seat\) and Pro \(\$(\d+) a seat\), and 40% off for Enterprise \(\$([\d,]+) a bundle\)/.exec(paragraph);
  assert.ok(annual, 'the annual offers are stated for Basic, Pro and Enterprise');
  const expected: [BillingTier, number, number][] = [
    ['basic', Number(annual[1]) * 100, 30],
    ['pro', Number(annual[2]) * 100, 30],
    ['enterprise', Number(annual[3]!.replace(/,/g, '')) * 100, 40],
  ];
  for (const [tier, firstYear, percent] of expected) {
    const plan = planOf(DEFAULT_CATALOG, tier);
    assert.equal(cycleTotal(scheduleFor(plan, 'annual', true)!.trial!, 1), firstYear, `${tier} first year`);
    assert.equal(plan.annual_promotion_percent, percent, `${tier} percent`);
    assert.equal(cycleTotal(scheduleFor(plan, 'monthly', true)!.trial!, 1), 0, `${tier} first month`);
  }
  assert.equal(DEFAULT_CATALOG.promotion_until, '2026-12-31T23:59:59Z', 'the default end of the promotion');
  assert.match(docs, /BILLING_PROMO_UNTIL`\s+\(default 2026-12-31T23:59:59Z\)/);
});

// --- A signed-out visitor's choice is kept through sign-in.

function memoryStore(): ChoiceStore & { items: Map<string, string> } {
  const items = new Map<string, string>();
  return { items, getItem: (k) => items.get(k) ?? null, setItem: (k, v) => { items.set(k, v); }, removeItem: (k) => { items.delete(k); } };
}

test('a chosen plan is remembered for one return after sign-in', () => {
  const store = memoryStore();
  const choice: PlanChoice = { tier: 'pro', interval: 'annual' };
  rememberChoice(choice, 1_000, store);
  assert.deepEqual(takeChoice(2_000, store), choice);
  assert.equal(takeChoice(2_000, store), null, 'followed once');
  assert.equal(store.items.size, 0);
  rememberChoice({ tier: 'basic', interval: 'monthly' }, 1_000, store);
  forgetChoice(store);
  assert.equal(takeChoice(2_000, store), null, 'forgotten when the card is left');
  assert.equal(checkoutPath({ tier: 'basic', interval: 'monthly' }), '/settings/billing?tier=basic&interval=monthly');
  assert.equal(checkoutPath(choice), '/settings/billing?tier=pro&interval=annual');
  assert.equal(checkoutPath(choice, { kind: 'namespace', id: 'ns_1' }), '/settings/billing?tier=pro&interval=annual&for=ns_1', 'for the place chosen in the list');
});

test('a plan chosen to be tried is remembered as such, and opens the form instead of the checkout', () => {
  const store = memoryStore();
  const choice: PlanChoice = { tier: 'pro', interval: 'monthly', trial: true };
  rememberChoice(choice, 1_000, store);
  const taken = takeChoice(2_000, store);
  assert.deepEqual(taken, choice);
  assert.equal(checkoutPath(taken!), '/settings/billing?tier=pro&interval=monthly&trial=1');
  store.setItem('cxtPricingChoice', JSON.stringify({ ...choice, trial: 'yes', at: 1_000 }));
  assert.deepEqual(takeChoice(2_000, store), { tier: 'pro', interval: 'monthly' }, 'anything else is no trial');
});

test('an old, odd or foreign choice is never followed', () => {
  const store = memoryStore();
  rememberChoice({ tier: 'pro', interval: 'monthly' }, 1_000, store);
  assert.equal(takeChoice(1_000 + CHOICE_MAX_AGE_MS + 1, store), null, 'too old');
  rememberChoice({ tier: 'pro', interval: 'monthly' }, 1_000 + CHOICE_MAX_AGE_MS, store);
  assert.deepEqual(takeChoice(1_000 + CHOICE_MAX_AGE_MS, store), { tier: 'pro', interval: 'monthly' }, 'just in time');
  rememberChoice({ tier: 'pro', interval: 'monthly' }, 10 * 60_000, store);
  assert.equal(takeChoice(1_000, store), null, 'written in the future');
  for (const raw of ['', 'not json', 'null', '[]', '{}', '{"tier":"free","interval":"monthly","at":1000}', '{"tier":"pro","interval":"weekly","at":1000}',
    '{"tier":"pro","interval":"monthly"}', '{"tier":"pro","interval":"monthly","at":"1000"}', '{"tier":"../x?y","interval":"monthly","at":1000}']) {
    store.items.set('cxtPricingChoice', raw);
    assert.equal(takeChoice(2_000, store), null, `ignored: ${raw}`);
    assert.equal(store.items.size, 0, `cleared: ${raw}`);
  }
});

test('without storage nothing is remembered and nothing breaks', () => {
  assert.doesNotThrow(() => rememberChoice({ tier: 'pro', interval: 'monthly' }, 1, null));
  assert.doesNotThrow(() => forgetChoice(null));
  assert.equal(takeChoice(1, null), null);
  const refusing: ChoiceStore = {
    getItem: () => { throw new Error('blocked'); }, setItem: () => { throw new Error('blocked'); }, removeItem: () => { throw new Error('blocked'); },
  };
  assert.doesNotThrow(() => rememberChoice({ tier: 'pro', interval: 'monthly' }, 1, refusing));
  assert.doesNotThrow(() => forgetChoice(refusing));
  assert.equal(takeChoice(1, refusing), null);
});

// --- What can be chosen: the server says, and until it does nothing is promised.

const available = (tier: BillingTier, on: boolean) => (catalog: BillingCatalog): BillingCatalog => ({
  ...catalog, plans: catalog.plans.map((p) => (p.terms.tier === tier ? { ...p, available: on } : p)),
});
/** What the server answers once billing is on: the price list with a launch offer that is still running. */
const live: BillingCatalog = { ...DEFAULT_CATALOG, promotion_until: '2099-12-31T23:59:59Z' };

test('a paid plan is offered only when the server says it is available', () => {
  const basic = planOf(DEFAULT_CATALOG, 'basic');
  assert.equal(offerOf(basic, 'ready'), 'open');
  assert.equal(offerOf({ ...basic, available: false }, 'ready'), 'closed');
  assert.equal(offerOf(basic, 'loading'), 'pending', 'nothing is promised before the server answers');
  assert.equal(offerOf(basic, 'unavailable'), 'closed', 'the built-in list never says a plan can be bought');
  assert.equal(offerOf(planOf(DEFAULT_CATALOG, 'enterprise'), 'unavailable'), 'closed');
  for (const state of ['loading', 'ready', 'unavailable'] as const) assert.equal(offerOf(planOf(DEFAULT_CATALOG, 'free'), state), 'open', `Free is always open (${state})`);
});

function render(element: ReactElement, data: [unknown[], unknown][], locale: Locale = 'en'): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  for (const [key, value] of data) client.setQueryData(key, value);
  const original = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  Object.defineProperty(globalThis, 'navigator', { value: { languages: [locale] }, configurable: true });
  try {
    return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element)));
  } finally {
    if (original) Object.defineProperty(globalThis, 'navigator', original);
    else delete (globalThis as { navigator?: unknown }).navigator;
  }
}

const signedOut: [unknown[], unknown] = [['me'], null];
const alice = { id: 'u1', username: 'alice', name: 'Alice', email: 'alice@example.test', locale: 'en' };

/** One plan's card, from its opening tag to its closing one. */
function cardOf(html: string, tier: BillingTier): string {
  const from = html.indexOf(`data-tier="${tier}"`);
  assert.ok(from >= 0, `the ${tier} card`);
  return html.slice(from, html.indexOf('</article>', from));
}
const disabled = (card: string) => /<button[^>]*\sdisabled=""/.test(card);

for (const locale of ['en', 'ko'] as const) {
  test(`${locale}: Basic that is not available yet says so, and has no button and no launch offer`, () => {
    const html = render(createElement(Pricing, {}), [signedOut, [['billing-plans'], available('basic', false)(live)]], locale);
    const not = translate(locale, 'pricing.unavailable');
    const basic = cardOf(html, 'basic');
    assert.ok(disabled(basic), 'Basic cannot be clicked');
    assert.ok(basic.includes(not), `Basic says "${not}"`);
    assert.ok(!basic.includes('data-part="offer"'), 'no offer on a plan nobody can buy');
    assert.ok(basic.includes('$6<small>'), 'its price is still shown');
    for (const tier of ['free', 'pro', 'enterprise'] as const) {
      const card = cardOf(html, tier);
      assert.ok(!disabled(card), `${tier} can be chosen`);
      assert.ok(!card.includes(not), `${tier} is not "${not}"`);
    }
    assert.ok(cardOf(html, 'pro').includes('data-part="offer"'), 'Pro keeps its launch offer');
    assert.ok(html.includes('data-part="launch-offer"'), 'the launch offer is announced while a plan has it');
  });
}

test('until the server answers, a paid plan is not clickable and no offer is shown', () => {
  const html = render(createElement(Pricing, {}), [signedOut]);
  assert.ok(!disabled(cardOf(html, 'free')));
  for (const tier of ['basic', 'pro', 'enterprise'] as const) {
    const card = cardOf(html, tier);
    assert.ok(disabled(card), `${tier} waits`);
    assert.ok(!card.includes(translate('en', 'pricing.unavailable')), `${tier} does not claim to be unavailable before the answer`);
    assert.ok(!card.includes('data-part="offer"'), `${tier} has no offer`);
  }
  assert.ok(!html.includes('data-part="launch-offer"'));
});

test('when no paid plan is available, none is offered and no launch offer is announced', () => {
  const none = (['basic', 'pro', 'enterprise'] as const).reduce((c, tier) => available(tier, false)(c), live);
  const html = render(createElement(Pricing, {}), [signedOut, [['billing-plans'], none]]);
  for (const tier of ['basic', 'pro', 'enterprise'] as const) {
    assert.ok(disabled(cardOf(html, tier)), `${tier} is closed`);
    assert.ok(cardOf(html, tier).includes(translate('en', 'pricing.unavailable')));
  }
  assert.ok(!disabled(cardOf(html, 'free')), 'Free stays open');
  assert.ok(!html.includes('data-part="offer"'));
  assert.ok(!html.includes('data-part="launch-offer"'));
  for (const price of ['$6', '$8', '$190']) assert.ok(html.includes(`${price}<small>`), `${price} is still shown`);
});

test('the buttons say where each plan leads, signed out and signed in', () => {
  const plans: [unknown[], unknown] = [['billing-plans'], live];
  const out = render(createElement(Pricing, {}), [signedOut, plans]);
  assert.ok(cardOf(out, 'free').includes(translate('en', 'pricing.ctaGuest')), 'Free: start');
  assert.ok(cardOf(out, 'pro').includes(translate('en', 'pricing.ctaSignUp', { plan: 'Pro' })), 'Pro: sign up first');
  const signedIn = render(createElement(Pricing, {}), [[['me'], alice], plans]);
  assert.ok(cardOf(signedIn, 'free').includes(translate('en', 'pricing.ctaAuthed')));
  assert.ok(cardOf(signedIn, 'pro').includes(translate('en', 'pricing.ctaChoose', { plan: 'Pro' })));
  assert.ok(cardOf(signedIn, 'basic').includes(translate('en', 'pricing.ctaChoose', { plan: 'Basic' })));
});

test('until the plans of who is signed in are read, nothing can be chosen, and the launch offer stands already', () => {
  const waiting = render(createElement(Pricing, {}), [[['me'], alice], [['billing-plans'], live]]);
  assert.ok(disabled(cardOf(waiting, 'pro')) && !disabled(cardOf(waiting, 'free')));
  assert.ok(cardOf(waiting, 'pro').includes(translate('en', 'pricing.ctaChoose', { plan: 'Pro' })) && !cardOf(waiting, 'pro').includes(translate('en', 'billing.status_ACTIVE')));
  assert.ok(waiting.includes('data-part="launch-offer"') && cardOf(waiting, 'pro').includes('data-part="offer"'));
});

test('Basic and Pro cards price a seat and say what a seat is', () => {
  const html = render(createElement(Pricing, {}), [signedOut, [['billing-plans'], live]]);
  for (const tier of ['basic', 'pro'] as const) {
    const card = cardOf(html, tier);
    assert.ok(card.includes(translate('en', 'pricing.perSeatMonth')), `${tier} is priced a seat a month`);
    assert.ok(card.includes(translate('en', 'pricing.seatMeans')), `${tier} says what a seat is`);
    assert.ok(card.includes(translate('en', 'pricing.readersFree')), `${tier} says readers are free`);
  }
  assert.equal(en.pricing.perSeatMonth, '/seat/mo');
  assert.equal(en.pricing.seatMeans, 'A seat is a person with write access');
  assert.ok(!cardOf(html, 'free').includes(translate('en', 'pricing.seatMeans')));
});

test('the pricing and landing texts of both languages are filled in and say seat, not writer', () => {
  for (const [name, messages] of [['en', en], ['ko', ko]] as const) {
    for (const key of ['unavailable', 'seatMeans', 'perSeatMonth', 'perSeatYear', 'summary_basic', 'summary_pro', 'unit_pro'] as const) {
      assert.ok(messages.pricing[key].trim().length > 0, `${name} pricing.${key}`);
    }
    assert.ok(messages.landing.ctaPricing.trim().length > 0, `${name} landing.ctaPricing`);
  }
  // The Korean word for a seat is the one the billing page and the terms use.
  const seat = ko.billing.seats.slice(0, 2);
  for (const key of ['summary_basic', 'summary_pro', 'perSeatMonth', 'perSeatYear', 'unit_pro'] as const) {
    assert.doesNotMatch(en.pricing[key], /writer/i, `en pricing.${key} says seat`);
    assert.ok(ko.pricing[key].includes(seat), `ko pricing.${key} says seat`);
  }
  assert.equal(en.pricing.unavailable, 'Not available yet');
  assert.notEqual(ko.pricing.unavailable, ko.pricing.ctaChoose);
  assert.notEqual(ko.pricing.unavailable, en.pricing.unavailable);
});

// --- Enterprise: the enquiry for a custom contract.

test('a custom contract is asked for at the configured address, else at the address the footer shows', () => {
  const own = 'https://cxthub.example/legal/terms';
  assert.equal(contactLink('https://forms.example/contract', own, 'https://cxthub.example'), 'https://forms.example/contract', 'the configured address wins');
  assert.equal(contactLink('mailto:sales@example.test', '', ''), 'mailto:sales@example.test');
  assert.equal(contactLink('', own, 'https://cxthub.example'), `mailto:${OPERATOR.contact}`, 'this build publishes the operator, and its address');
  assert.equal(contactLink('', own, 'https://preview.example'), '', 'another origin does not show the operator, so it is not named');
  assert.equal(contactLink('', 'https://elsewhere.example/terms', 'https://elsewhere.example'), '', 'terms that are not this build\'s own');
  assert.equal(contactLink('', '', 'https://cxthub.example'), '', 'no terms, no address');
});

test('without an address the Enterprise card names the enquiry and does not link it', () => {
  const html = render(createElement(Pricing, {}), [signedOut, [['billing-plans'], live]]);
  const card = cardOf(html, 'enterprise');
  assert.ok(card.includes('data-part="contact"'));
  assert.ok(card.includes(translate('en', 'pricing.contactNote')));
  assert.ok(card.includes(translate('en', 'pricing.contactText')), 'a build without an address names the enquiry');
  assert.ok(!card.includes('href='), 'and links nothing');
});

// --- The page follows the app's colours, so a dark theme changes it too.

test('the pricing styles take every colour from the theme variables', () => {
  const rules = source('src/ui/public.css').split('\n').filter((line) => /^\s*\.pub-/.test(line));
  assert.ok(rules.length > 20, 'the pricing rules were found');
  for (const rule of rules) {
    assert.doesNotMatch(rule, /#[0-9a-fA-F]{3,8}\b|\brgba?\(|\bhsla?\(|\b(white|black)\b(?!-)/, `a fixed colour in: ${rule.trim().slice(0, 80)}`);
  }
});

// --- The plans side by side, and the questions.

/** One table row's cells, by the text of its row header. */
function tableRow(html: string, header: string): string[] {
  const row = new RegExp(`<tr><th scope="row">${header.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}</th>([\\s\\S]*?)</tr>`).exec(html);
  assert.ok(row, `a table row "${header}"`);
  return (row[1]!.match(/<td[^>]*>[\s\S]*?<\/td>/g) ?? []).map((cell) => cell.replace(/<[^>]+>/g, '').trim());
}

test('the comparison table lines the four plans up with the prices and storage of the cards and of docs/PRICING.md', () => {
  const html = render(createElement(Pricing, {}), [signedOut, [['billing-plans'], live]]);
  const table = html.slice(html.indexOf('<table>'), html.indexOf('</table>'));
  assert.deepEqual([...table.matchAll(/<th scope="col">([^<]+)<\/th>/g)].map((m) => m[1]), ['Free', 'Basic', 'Pro', 'Enterprise']);
  assert.deepEqual(tableRow(table, 'Price'), ['$0', '$6/seat/mo', '$8/seat/mo', '$190/10 people/mo']);
  assert.deepEqual(tableRow(table, 'Storage'), ['1 GiB for each private repository; public ones have no limit', '10 GiB for the repository', '10 GiB per seat, shared by the space', 'No limit']);
  assert.deepEqual(tableRow(table, 'Bought for'), ['Each repository', 'One repository', 'A personal space or an organization', 'An enterprise account']);
  assert.deepEqual(tableRow(table, 'Teammates'), ['Unlimited', 'Unlimited', 'Unlimited', 'Unlimited']);
  assert.deepEqual(tableRow(table, 'People who only read'), ['Free', 'Free', 'Free', 'Free']);
});

test('the comparison table says what docs/PRICING.md says each plan is bought for and how many repositories it holds', { skip: noDocs }, () => {
  assert.match(planRow('Basic')[3]!, /one repository/);
  assert.match(planRow('Pro')[3]!, /personal space or an organization/);
  assert.match(planRow('Enterprise')[3]!, /one enterprise account/);
  assert.match(planRow('Free')[4]!, /any number of repositories/);
  assert.equal(en.pricing.bought_basic, 'One repository');
  assert.equal(en.pricing.bought_pro, 'A personal space or an organization');
  assert.equal(en.pricing.bought_enterprise, 'An enterprise account');
  assert.match(en.pricing.repositories_free, /Any number, private ones included/);
});

test('the comparison table says which Enterprise features exist and which are coming, and Free, Basic and Pro have none', () => {
  const html = render(createElement(Pricing, {}), [signedOut, [['billing-plans'], live]]);
  const table = html.slice(html.indexOf('<table>'), html.indexOf('</table>'));
  const featureRows = [...table.matchAll(/<tr><th scope="row">(Domain verification|OIDC and SAML sign-in|SAML signing key management|CLI and MCP access approval|Owner recovery|Required SSO|SCIM provisioning|MFA enforcement|IP allowlist|Retention policies|Audit log export and SIEM delivery)<\/th>([\s\S]*?)<\/tr>/g)];
  assert.equal(featureRows.length, ENTERPRISE_FEATURES.length, 'every Enterprise feature has a row');
  for (const [, , cells] of featureRows) {
    const marks = (cells!.match(/<td[^>]*>[\s\S]*?<\/td>/g) ?? []);
    assert.equal(marks.length, 4);
    for (const none of marks.slice(0, 3)) assert.ok(none.includes('Not included'), 'only Enterprise has these');
  }
  const enterprise = featureRows.map(([, , cells]) => (cells!.match(/<td[^>]*>[\s\S]*?<\/td>/g) ?? [])[3]!);
  assert.equal(enterprise.filter((cell) => cell === `<td>${en.pricing.soon}</td>`).length, ENTERPRISE_FEATURES.filter((f) => !f.ready).length, 'what is not built is marked coming');
  assert.equal(enterprise.filter((cell) => cell === '<td>Included</td>').length, ENTERPRISE_FEATURES.filter((f) => f.ready).length);
});

test('the comparison table follows the interval and the storage of the server\'s list', () => {
  const bigger: BillingCatalog = { ...live, plans: live.plans.map((p) => (p.terms.tier === 'pro' ? { ...p, terms: { ...p.terms, storage_bytes: 20 * GiB } } : p)) };
  const html = render(createElement(Pricing, {}), [signedOut, [['billing-plans'], bigger]]);
  assert.ok(tableRow(html, 'Storage')[2]!.startsWith('20 GiB per seat'), 'the table shows what the server says');
});

/** How React writes text into markup. */
const escaped = (text: string) => text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#x27;');

const QUESTION_IDS = ['public', 'seats', 'renew', 'cancel', 'refund', 'storage', 'pay'] as const;

for (const locale of ['en', 'ko'] as const) {
  test(`${locale}: every question stands with its answer`, () => {
    const html = render(createElement(Pricing, {}), [signedOut, [['billing-plans'], live]], locale);
    assert.ok(html.includes(translate(locale, 'pricing.faqTitle')));
    for (const id of QUESTION_IDS) {
      assert.ok(html.includes(`${escaped(translate(locale, `pricing.faq_${id}_q`))}</h3>`), `${locale} question ${id}`);
      assert.ok(html.includes(escaped(translate(locale, `pricing.faq_${id}_a`))), `${locale} answer ${id}`);
      assert.ok(translate(locale, `pricing.faq_${id}_a`).length > 60, `${locale} answer ${id} says something`);
    }
    assert.ok(!html.includes('<details'), 'no answer is folded away');
    assert.ok(!html.includes('legal/terms') && !html.includes('legal/refund'), 'without published terms there is no link to them');
  });
}

test('the answers say what the refund policy, the terms and docs/PRICING.md say', () => {
  const refund = Object.values(enLegal.refund).join('\n');
  const terms = Object.values(enLegal.terms).join('\n');
  const koRefund = Object.values(koLegal.refund).join('\n');
  // The Korean policy's words for the covered Basic: the end of the bullet that names Basic and PayPal.
  const koCoveredBasic = koRefund.split('\n').find((line) => line.includes('Basic') && line.includes('PayPal'))?.split('. ').pop()?.split(', ').pop()?.replace(/\.$/, '') ?? '(no covered Basic in the Korean policy)';
  // [where it is written, what it says there, what the answer says]
  const same: [string, string, string, string][] = [
    ['cancelling: where', refund, 'Settings > Billing', en.pricing.faq_cancel_a],
    ['cancelling: where (ko)', koRefund, /\S+ > \S+/.exec(koRefund)?.[0] ?? '(no settings path in the Korean policy)', ko.pricing.faq_cancel_a],
    ['a free period: nothing charged', refund, 'Cancelling during a free period means nothing is charged', en.pricing.faq_cancel_a.replace('charges nothing', 'means nothing is charged')],
    ['price changes: notice', refund, 'at least 30 days in advance', en.pricing.faq_renew_a.replace('ahead', 'in advance')],
    ['price changes: notice (ko)', koRefund, /\d+/.exec(koLegal.refund.s4Body)?.[0] ?? '(no notice period in the Korean policy)', ko.pricing.faq_renew_a],
    ['refunds: none by default', refund, 'Payments are not refunded', en.pricing.faq_refund_a],
    ['a Basic approved after a plan above covers its repository: cancelled', refund, 'cancelled when it starts', en.pricing.faq_refund_a],
    ['a Basic approved after a plan above covers its repository: refunded', refund, 'any payment taken for it is refunded', en.pricing.faq_refund_a],
    ['a Basic approved after a plan above covers its repository (ko)', koRefund, koCoveredBasic, ko.pricing.faq_refund_a],
    ['refunds: none by default (ko)', koRefund, koLegal.refund.s3Body.split('.')[0]!.slice(0, 8), ko.pricing.faq_refund_a],
    ['receipts', refund, 'PayPal sends the receipts', en.pricing.faq_renew_a],
    ['receipts (ko)', koRefund, koLegal.refund.s1Body.split('\n').filter((line) => line.startsWith('- ')).pop()?.slice(2).replace(/\.$/, '') ?? '(no receipts line in the Korean policy)', ko.pricing.faq_renew_a],
    ['card details', terms, 'neither receives nor stores', en.pricing.faq_pay_a],
    ['added seats: charged from the next payment', refund, 'charged from the next payment', en.pricing.faq_seats_a],
  ];
  for (const [label, written, phrase, answer] of same) {
    assert.ok(written.includes(phrase), `${label}: "${phrase}" is written there`);
    assert.ok(answer.toLowerCase().includes(phrase.toLowerCase()), `${label}: the answer says it`);
  }
  // Every refund case of the policy is in the answer.
  for (const [phrase, policy] of [['two subscriptions', 'two subscriptions'], ['applied twice', 'applied twice'], ["operator's mistake", "Operator's mistake"], ['ends the service', 'ends the Service'], ['joins an enterprise', 'joins an enterprise']] as const) {
    assert.ok(refund.includes(policy), `the policy has: ${policy}`);
    assert.ok(en.pricing.faq_refund_a.includes(phrase), `the refund answer has: ${phrase}`);
  }
});

test('the answers about storage and seats say what docs/PRICING.md says', { skip: noDocs }, () => {
  const flat = docs.replace(/\s+/g, ' ');
  const same: [string, string, string][] = [
    ['what is counted', 'conversation documents, secrets and settings, session reports and notes', en.pricing.faq_storage_a],
    ['storage: nothing is deleted', 'nothing is deleted and everything stays readable', en.pricing.faq_storage_a.replace('Nothing stored', 'nothing stored').replace('nothing stored is deleted', 'nothing is deleted')],
    ['seats: from the renewal on an annual plan', 'on an annual plan, the renewal', en.pricing.faq_seats_a.replace('from the renewal', 'the renewal')],
  ];
  for (const [label, phrase, answer] of same) {
    assert.ok(flat.includes(phrase), `${label}: "${phrase}" is in docs/PRICING.md`);
    assert.ok(answer.includes(phrase), `${label}: the answer says it`);
  }
});

test('the pricing page says public repositories are free, with unlimited storage (fair use), and the Free card says it too', () => {
  for (const locale of ['en', 'ko'] as const) {
    const html = render(createElement(Pricing, {}), [signedOut, [['billing-plans'], live]], locale);
    assert.ok(html.includes(escaped(translate(locale, 'pricing.publicFree'))), `${locale} notice`);
    assert.ok(cardOf(html, 'free').includes(escaped(translate(locale, 'pricing.publicFreeShort'))), `${locale} Free card`);
    for (const tier of ['basic', 'pro', 'enterprise'] as const) assert.ok(!cardOf(html, tier).includes(escaped(translate(locale, 'pricing.publicFreeShort'))), `${locale} ${tier}`);
  }
});
