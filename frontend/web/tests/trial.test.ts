import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { formatDate } from '../src/accountText.ts';
import { ApiError } from '../src/api.ts';
import { DEFAULT_CATALOG, buyerOf, canSubscribe, coveredFor, placesFor, tierFor, type BillingCatalog, type BillingSpace, type BillingSubscription } from '../src/billing.ts';
import { BillingSettings } from '../src/components/BillingSettings.tsx';
import { Pricing } from '../src/components/Pricing.tsx';
import { AccountSettings } from '../src/components/Settings.tsx';
import { SpacePlan } from '../src/components/SpacePlan.tsx';
import { trialRefusal } from '../src/components/TrialSheet.tsx';
import { GUIDE_PAGES } from '../src/guidePages.ts';
import { I18nProvider, format } from '../src/i18n/index.tsx';
import { en } from '../src/i18n/locales/en.ts';
import { enTrial } from '../src/i18n/locales/en.trial.ts';
import { ko } from '../src/i18n/locales/ko.ts';
import { koTrial } from '../src/i18n/locales/ko.trial.ts';
import { guide as enGuide } from '../src/i18n/locales/guide.en.ts';
import { guide as koGuide } from '../src/i18n/locales/guide.ko.ts';
import { list as enList } from '../src/i18n/locales/guideList.en.ts';
import { list as koList } from '../src/i18n/locales/guideList.ko.ts';
import { TRIAL_TEXTS } from '../src/i18n/trial.ts';
import { OPERATOR, asksForAdvertising } from '../src/legal.ts';
import { daysLeft, endedLately, endsSoon, overFree, trialEnd } from '../src/trial.ts';
import { COMPANY_SIZES, JOB_LEVELS, PURPOSES, ROLES, answersOf, firstPages, openingForm, toggled, unanswered, type TrialAnswers } from '../src/trialAnswers.ts';
import type { User } from '../src/types.ts';

TRIAL_TEXTS.en.now = enTrial;
TRIAL_TEXTS.ko.now = koTrial;

const GiB = 2 ** 30, DAY = 86_400_000;
const last: TrialAnswers = { name: 'Mina', job_level: 'lead', role: 'engineering', company_size: 's11_50', purposes: ['software', 'other'], purpose_other: 'courses' };

// --- The questions

test('every answer has its words in both languages, and there are no words without an answer', () => {
  for (const texts of [enTrial, koTrial]) {
    assert.deepEqual(Object.keys(texts.jobLevels), [...JOB_LEVELS]);
    assert.deepEqual(Object.keys(texts.roles), [...ROLES]);
    assert.deepEqual(Object.keys(texts.companySizes), [...COMPANY_SIZES]);
    assert.deepEqual(Object.keys(texts.uses), [...PURPOSES]);
  }
});

test('the form opens with the last answers, or with the account\'s name alone', () => {
  assert.deepEqual(openingForm(undefined, 'Mina Kim'), { name: 'Mina Kim', job_level: '', role: '', company_size: '', purposes: [], purpose_other: '' });
  assert.equal(openingForm(undefined, 'mina@example.test').name, '', 'an e-mail address is no name');
  assert.deepEqual(openingForm(last, 'Another name'), last);
  assert.deepEqual(openingForm({ ...last, role: 'astronaut', job_level: 'intern', purposes: ['software', 'gone'] }, ''), { ...last, role: '', job_level: '', purposes: ['software'] }, 'an answer that is no longer on its list is asked again');
});

test('a purpose is ticked and cleared, whatever else is', () => {
  assert.deepEqual(toggled(['software'], 'review'), ['software', 'review']);
  assert.deepEqual(toggled(['software', 'review'], 'software'), ['review']);
});

test('every question has to be answered, in the order they are asked, and so has what "Other" is for', () => {
  assert.deepEqual(unanswered(openingForm(undefined, ' ')), ['name', 'job_level', 'role', 'company_size', 'purposes']);
  assert.deepEqual(unanswered(last as Required<TrialAnswers>), []);
  assert.deepEqual(unanswered({ ...last, purpose_other: ' ' }), ['purpose_other']);
  assert.deepEqual(unanswered({ ...last, purposes: ['software'], purpose_other: '' }), [], 'only beside "Other"');
});

test('the text beside "Other" is sent only with it', () => {
  assert.deepEqual(answersOf({ ...last, name: ' Mina ', purpose_other: ' courses ' }), last);
  assert.equal('purpose_other' in answersOf({ ...last, purposes: ['software'], purpose_other: 'courses' }), false);
});

test('whatever is answered leads to two or three pages of the guide, the first of them for the first purpose', () => {
  for (const role of ROLES) for (const company_size of COMPANY_SIZES) for (const purpose of PURPOSES) for (const second of PURPOSES) {
    const purposes = purpose === second ? [purpose] : [purpose, second];
    const pages = firstPages({ purposes, job_level: 'member', role, company_size });
    assert.ok(pages.length >= 2 && pages.length <= 3 && new Set(pages).size === pages.length, `${purposes} ${role} ${company_size}: ${pages}`);
    assert.equal(pages[0], firstPages({ purposes: [purpose], job_level: 'senior', role: 'other', company_size: 's1' })[0]);
    assert.ok(firstPages({ purposes, job_level: 'founder', role, company_size }).length >= 2);
    assert.ok(pages.every((page) => GUIDE_PAGES.some(({ slug }) => slug === page)), String(pages));
  }
  assert.deepEqual(firstPages({ purposes: ['gone'], job_level: 'gone', role: 'gone', company_size: 's1' }), ['setup'], 'an answer nobody knows leads nowhere');
});

test('every question that has to be answered has a say in where to begin', () => {
  const of = (over: Partial<TrialAnswers> = {}) => firstPages({ purposes: ['software'], job_level: 'member', role: 'engineering', company_size: 's1', ...over });
  assert.deepEqual(of(), ['a-day-in-a-team', 'setup']);
  assert.deepEqual(of({ purposes: ['software', 'review', 'onboarding'] }), ['a-day-in-a-team', 'hand-over-and-review', 'three-people-one-week']);
  assert.deepEqual(of({ role: 'security', purposes: ['software', 'review', 'onboarding'] }), ['a-day-in-a-team', 'secrets', 'hand-over-and-review'], 'the role, however many purposes there are');
  assert.deepEqual(of({ company_size: 's2_10' }), ['a-day-in-a-team', 'invite-your-team']);
  for (const job_level of JOB_LEVELS) {
    const leads = ['lead', 'manager', 'director', 'executive', 'founder'].includes(job_level);
    assert.deepEqual(of({ job_level, role: 'security', purposes: ['software', 'review'] }), leads ? ['invite-your-team', 'a-day-in-a-team', 'secrets'] : ['a-day-in-a-team', 'secrets', 'hand-over-and-review'], job_level);
  }
});

test('the pages are called what the guide calls them', () => {
  for (const [texts, list, guide] of [[enTrial, enList, enGuide], [koTrial, koList, koGuide]] as const) {
    for (const [slug, { name, line }] of Object.entries(texts.pages) as [keyof typeof texts.pages, { name: string; line: string }][]) {
      assert.deepEqual([name, line], [list.names[slug], guide.pages[slug].line], slug);
    }
  }
});

// --- Its time

test('the days left are counted by the calendar, and the last three days from the moment itself', () => {
  const now = new Date(2027, 1, 10, 15).getTime(), at = (days: number, hours = 0) => new Date(2027, 1, 10 + days, 15 + hours).toISOString();
  assert.equal(daysLeft(at(0, 3), now), 0, 'it ends today');
  assert.equal(daysLeft(at(0, 10), now), 1, 'it ends tomorrow, though in ten hours');
  assert.equal(daysLeft(at(14), now), 14);
  assert.equal(daysLeft(at(-1), now), 0);
  assert.equal(daysLeft(undefined, now), 0);
  assert.deepEqual([endsSoon(at(3), now), endsSoon(at(3, 1), now)], [true, false]);
  assert.deepEqual([endedLately(at(-14), now), endedLately(at(-14, -1), now)], [true, false]);
  assert.equal(Date.parse(trialEnd(14, now)) - now, 14 * DAY);
});

// --- What it changes for the plans

function space(over: Partial<BillingSpace>): BillingSpace {
  return { subject: { kind: 'namespace', id: 'ns_mina' }, kind: 'user', slug: 'mina', name: 'Mina', people: 1, required_quantity: 1,
    entitlement: { tier: 'free', quantity: 1, storage_bytes: GiB }, subscription: null, next_billing_at: null, ends_at: null, pending_approval: false,
    payer_left: false, promotion_eligible: false, storage: { plan: '', current_bytes: 0, limit_bytes: 0, state: 'metering' }, ...over };
}
const row = (over: Partial<BillingSubscription>): BillingSubscription => ({ provider: 'operator', subscription_id: 'trial-1', subject: { kind: 'namespace', id: 'ns_acme' }, created_by: 'u', tier: 'pro', interval: 'monthly', quantity: 6,
  status: 'ACTIVE', current_period_end: null, promo: false, activated_at: null, shortfall_due_at: null, created_at: '2027-02-01T00:00:00Z', updated_at: '2027-02-01T00:00:00Z', ...over });
const later = (days: number) => new Date(Date.now() + days * DAY).toISOString();
const acme = space({ subject: { kind: 'namespace', id: 'ns_acme' }, kind: 'organization', slug: 'acme-labs', name: 'Acme Labs', people: 6, required_quantity: 6 });
const trying = (days: number): BillingSpace => ({ ...acme, entitlement: { tier: 'pro', quantity: 6, storage_bytes: 60 * GiB, subscription_id: 'trial-1' }, subscription: row({}),
  storage: { plan: 'pro', current_bytes: 21 * GiB, limit_bytes: 60 * GiB, state: 'active' }, trial: { state: 'running', ends_at: later(days) } });
const repository = (slug: string, bytes: number, over: Partial<BillingSpace> = {}) => space({ subject: { kind: 'repository', id: slug }, kind: 'repository', slug, name: slug, parent: acme.subject,
  storage: { plan: 'free', current_bytes: bytes, limit_bytes: GiB, state: 'active' }, ...over });

test('a plan that is only tried is not subscribed: it can be bought, and is the first to be', () => {
  assert.equal(canSubscribe(trying(12)), true);
  assert.deepEqual(placesFor([space({}), trying(12)], 'pro').map((place) => [place.space.slug, place.state]), [['acme-labs', 'open'], [space({}).slug, 'open']]);
  assert.equal(buyerOf([space({}), trying(12)], 'pro')?.slug, 'acme-labs');
});

test('a trial of the space leaves the Basic of a repository as it is, to be bought and cancelled', () => {
  const under = repository('acme-labs/web', GiB, { covered_by: 'pro', covered_until: later(12) });
  assert.equal(coveredFor(under), undefined);
  assert.equal(tierFor(under), 'basic');
  assert.equal(canSubscribe(under), true);
  assert.equal(placesFor([under], 'basic')[0]?.state, 'open');
  assert.equal(tierFor({ ...under, covered_until: undefined }), undefined, 'a plan of the space does not');
});

test('what is told of the end counts only what falls back to Free', () => {
  const inside = [repository('acme-labs/small', GiB), repository('acme-labs/web', 6 * GiB), repository('acme-labs/big', 11 * GiB), repository('acme-labs/open', 50 * GiB, { public: true }),
    repository('acme-labs/paid', 8 * GiB, { entitlement: { tier: 'basic', quantity: 1, storage_bytes: 10 * GiB } })];
  assert.deepEqual(overFree(acme, inside), { over: 1, full: 1 });
  assert.deepEqual(overFree(repository('mina/notes', 3 * GiB, { entitlement: { tier: 'basic', quantity: 1, storage_bytes: 10 * GiB } }), []), { over: 1, full: 0 }, 'a repository on a trial of its own');
});

test('a refusal to start says why; anything else is a failure like any other', () => {
  const refused = (code: string, status = 409) => trialRefusal(new ApiError('', code, status));
  assert.deepEqual(['trial_used', 'subscription_exists', 'conflict'].map((code) => refused(code)), ['refused_used', 'refused_running', 'refused_covered']);
  assert.equal(trialRefusal(new ApiError('', 'conflict', 409), 'repository'), 'refused_covered_repository', 'a repository may have become public');
  assert.deepEqual([refused('billing_unavailable', 503), refused('billing_plan_unverified', 503)], ['refused_closed', 'refused_closed']);
  assert.equal(refused('rate_limited', 429), undefined);
  assert.equal(trialRefusal(new Error('offline')), undefined);
});

// --- The pages

function render(element: ReactElement, data: [unknown[], unknown][], language = 'en'): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  for (const [key, value] of data) client.setQueryData(key, value);
  const original = Object.getOwnPropertyDescriptor(globalThis, 'navigator')!;
  Object.defineProperty(globalThis, 'navigator', { value: { languages: [language] }, configurable: true });
  try {
    return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element))).replaceAll('&quot;', '"').replaceAll('&#x27;', "'");
  } finally {
    Object.defineProperty(globalThis, 'navigator', original);
  }
}
const open: BillingCatalog = { ...DEFAULT_CATALOG, plans: DEFAULT_CATALOG.plans.map((plan) => ({ ...plan, ...(['basic', 'pro'].includes(plan.terms.tier) && { trial_days: 14 }) })) };
const billing = (spaces: BillingSpace[], catalog: BillingCatalog = open, trial_answers?: TrialAnswers) => render(createElement(BillingSettings), [[['me'], { id: 'u', username: 'mina', name: 'Mina' }], [['billing'], { spaces, promotion_until: '2026-12-31T23:59:59Z', trial_answers }], [['billing-plans'], catalog]]);

for (const [language, texts] of [['en', enTrial], ['ko', koTrial]] as const) test(`${language}: a price card offers the trial under its button, and only while the server does`, () => {
  const page = (catalog: BillingCatalog) => render(createElement(Pricing, {}), [[['me'], null], [['billing-plans'], catalog]], language);
  const shown = page(open), closed = page(DEFAULT_CATALOG);
  const card = (tier: string) => shown.slice(shown.indexOf(`data-tier="${tier}"`), shown.indexOf('</article>', shown.indexOf(`data-tier="${tier}"`)));
  for (const tier of ['basic', 'pro']) assert.ok(card(tier).includes(format(texts.cardTry, { days: 14 })) && card(tier).includes(texts.noCard), tier);
  for (const tier of ['free', 'enterprise']) assert.ok(!card(tier).includes(texts.noCard), `${tier} is not tried`);
  for (const text of [texts.faq_q, texts.faq_a, texts.faq_renew, texts.faq_cancel, texts.faq_pay, texts.legalNote]) {
    assert.ok(shown.includes(text), text);
    assert.ok(!closed.includes(text), `closed: ${text}`);
  }
  assert.ok(!closed.includes('pub-plan-try'));
  const loading = render(createElement(Pricing, {}), [[['me'], null]], language);
  assert.ok(!loading.includes(texts.noCard), 'nothing is promised before the server answers');
});

test('a running trial shows what is left of it, not a subscription', () => {
  const page = billing([trying(12)]);
  assert.ok(page.includes('ds-b-info">Trial<') && page.includes('12 days left'));
  assert.match(page, /Ends by itself on [^<]+\. Nothing is charged\./);
  for (const not of ['Subscribed<', 'Provided by the operator', 'Next payment', 'Cancel subscription', 'The trial ends on']) assert.ok(!page.includes(not), not);
  assert.ok(page.includes('Subscribe to Pro'), 'it can be bought meanwhile');
});

test('in its last three days the owners are told what follows', () => {
  const page = billing([trying(2), repository('acme-labs/web', 6 * GiB, { covered_by: 'pro', covered_until: later(2) }), repository('acme-labs/big', 11 * GiB, { covered_by: 'pro', covered_until: later(2) })]);
  assert.ok(page.includes('ds-b-warn">Trial<') && page.includes('2 days left'));
  assert.match(page, /The trial ends on [^<]+ After that Acme Labs is on Free: 1 GiB for each private repository\. Nothing is deleted\. 1 repository holds more than that\. It can take uploads for 7 more days\. 1 repository holds more than 10 GiB/);
  assert.match(page, /On its space's Pro trial until /);
});

test('while a trial runs, the page says where to begin, once, and nobody without answers is told', () => {
  const small = { ...repository('mina/notes', 0), parent: space({}).subject, entitlement: { tier: 'basic' as const, quantity: 1, storage_bytes: 10 * GiB }, trial: { state: 'running' as const, ends_at: later(9) } };
  const page = billing([space({}), trying(12), small], open, last);
  assert.equal(page.split('Where to begin').length - 1, 1, 'once, however many run');
  const links = [...page.matchAll(/href="(\/guide\/[^"]+)"[^>]*>([^<]+)</g)].map((match) => [match[1], match[2]]);
  assert.deepEqual(links, [['/guide/invite-your-team?from=trial', 'Invite your team'], ['/guide/a-day-in-a-team?from=trial', 'A day in a team']]);
  assert.ok(!billing([trying(12)]).includes('Where to begin'), 'another owner started it');
  assert.ok(!billing([{ ...acme, trial: { state: 'ended', ends_at: later(-2) } }], open, last).includes('Where to begin'), 'it is over');
});

test('an ended trial is told in full for two weeks, then in a line, and not at all under a plan', () => {
  const ended = (since: number, over: Partial<BillingSpace> = {}) => billing([{ ...acme, subscription: row({ status: 'EXPIRED' }), trial: { state: 'ended', ends_at: later(-since) }, ...over }]);
  assert.match(ended(2), /The trial of Pro ended on [^<]+ Nothing was charged, and nothing is deleted\./);
  assert.match(ended(20), /The trial of Pro ended on [^<]+\.</);
  assert.ok(!ended(20).includes('Nothing was charged'));
  assert.ok(ended(20).includes('Subscribe to Pro') && !ended(20).includes('Try Pro'));
  assert.ok(!ended(2, { entitlement: { tier: 'pro', quantity: 6, storage_bytes: 60 * GiB }, subscription: row({ provider: 'paypal' }) }).includes('The trial of'));
});

test('a plan can be tried where the server offers it, and nothing is said where it does not', () => {
  const offered = billing([{ ...acme, trial: { state: 'offered' } }, space({ trial: { state: 'account_used' } })]);
  assert.equal(offered.split('Try Pro free for 14 days').length - 1, 1);
  assert.ok(!offered.includes('already used'));
  const closed = billing([acme, space({})], DEFAULT_CATALOG);
  assert.ok(!/trial|Try /i.test(closed), 'not a word while trials are closed');
});

test('an organization\'s own settings lead to the form for it, where a trial is offered', () => {
  const plan = (space: BillingSpace, catalog = open) => render(createElement(SpacePlan, { space }), [[['billing-plans'], catalog]]);
  const link = 'href="/settings/billing?tier=pro&amp;trial=1#billing-space-namespace-ns_acme">Try Pro free for 14 days</a>';
  assert.ok(plan({ ...acme, trial: { state: 'offered' } }).includes(link));
  for (const page of [plan({ ...acme, trial: { state: 'account_used' } }), plan(trying(5)), plan(acme, DEFAULT_CATALOG)]) assert.ok(!page.includes('trial=1'));
});

test('a paid Basic under a trial of its space keeps its state, its next payment and the way to cancel it', () => {
  const page = billing([trying(12), repository('acme-labs/web', 6 * GiB, { covered_by: 'pro', covered_until: later(12), entitlement: { tier: 'basic', quantity: 6, storage_bytes: 10 * GiB }, next_billing_at: later(9),
    subscription: row({ provider: 'paypal', subscription_id: 'I-1', tier: 'basic', next_payment_cents: 2400 }) })]);
  for (const text of ['Subscribed', 'Next payment', '$24', 'Cancel subscription', "On its space's Pro trial until"]) assert.ok(page.includes(text), text);
});

test('beside a paid Basic a trial of Pro shares no limit: the space says so, and each repository shows its own', () => {
  const own = { plan: 'basic', limit_bytes: 10 * GiB, state: 'active' as const };
  const under = { covered_by: 'pro' as const, covered_until: later(12) };
  const page = billing([{ ...trying(12), storage: { plan: '', current_bytes: 9 * GiB, limit_bytes: 0, state: 'metering' } },
    repository('acme-labs/web', 0, { ...under, storage: { ...own, current_bytes: 6 * GiB }, entitlement: { tier: 'basic', quantity: 6, storage_bytes: 10 * GiB }, subscription: row({ provider: 'paypal', subscription_id: 'I-1', tier: 'basic' }) }),
    repository('acme-labs/app', 0, { ...under, storage: { ...own, current_bytes: 3 * GiB } })]);
  assert.ok(page.includes('9 GiB in all. Each private repository has its own limit.') && !page.includes(' \u00b7 no limit'));
  for (const held of ['6 GiB / 10 GiB', '3 GiB / 10 GiB']) assert.ok(page.includes(held), held);
  const shared = billing([trying(12), repository('acme-labs/app', 0, { ...under, storage: { plan: '', current_bytes: 3 * GiB, limit_bytes: 0, state: 'metering' } })]);
  assert.ok(shared.includes('21 GiB / 60 GiB') && !shared.includes('its own limit') && !shared.includes(' \u00b7 no limit'), 'without one the limit is shared');
});

test('the account settings have the switch for advertising from the day of its clause, and before it for whoever answered', ({ mock }) => {
  const own = 'https://cxthub.io/legal/terms';
  const day = '2027-01-06T15:00:00Z'; // January 7, 2027 in Seoul
  assert.deepEqual(['2027-01-06T14:59:59Z', day].map((now) => asksForAdvertising(own, Date.parse(now), 'https://cxthub.io')), [false, true]);
  for (const terms of ['', 'https://example.com/legal/terms']) assert.equal(asksForAdvertising(terms, Date.parse(day), 'https://cxthub.io'), false, 'this operator has nothing to send there');
  const me: User = { id: 'u', username: 'mina', name: 'Mina', email: 'mina@example.test' };
  const settings = (user: User, language = 'en', terms?: string) => render(createElement(AccountSettings, { user, terms }), [[['me'], user]], language);
  mock.timers.enable({ apis: ['Date'], now: Date.parse('2027-01-06T14:59:59Z') });
  assert.ok(!settings(me, 'en', own).includes(en.accountUI.marketingLabel), 'before that day nobody is asked, and there is nothing to take back');
  mock.timers.setTime(Date.parse(day));
  const asked = settings(me, 'en', own);
  assert.match(asked, new RegExp(`>${en.accountUI.marketingLabel}</span><button[^>]*role="switch" aria-checked="false"`));
  assert.match(asked, /<span role="status"><\/span>/);
  assert.ok(!settings(me).includes(en.accountUI.marketingLabel), 'a build without terms of its own asks nobody');
  mock.timers.setTime(Date.parse('2026-12-31T00:00:00Z'));
  for (const [language, texts] of [['en', en], ['ko', ko]] as const) for (const consented of [true, false]) {
    const page = settings({ ...me, marketing_consent: { consented, at: '2027-02-01T00:00:00Z' } }, language);
    const { marketingLabel, marketingHint, marketingAgreed, marketingWithdrawn } = texts.accountUI;
    assert.match(page, new RegExp(`>${marketingLabel}</span><button[^>]*role="switch" aria-checked="${consented}"`));
    const said = page.replace(/<[^>]+>/g, '');
    for (const [text, shows] of [[marketingHint.replaceAll('**', ''), true], [marketingAgreed, consented], [marketingWithdrawn, !consented]] as const) {
      assert.equal(said.includes(format(text, { operator: OPERATOR.name, date: formatDate('2027-02-01T00:00:00Z', language) })), shows, `${language}: ${text}`);
    }
  }
});
