import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate as translateApp, translateLegal, type LegalKey, type Locale, type MsgKey, type Vars } from '../src/i18n/index.tsx';
import { DELETION_EFFECTIVE_DATE, LEGAL_DOCUMENTS, LEGAL_EFFECTIVE_DATE, LEGAL_PATHS, OPERATOR, PRIVACY_EFFECTIVE_DATE, legalBlocks, legalDateVars, legalDayStart, legalVars, ownTermsPage, type LegalDocument } from '../src/legal.ts';
import { pageMeta, SITE_ORIGIN } from '../src/pageMeta.ts';
import { parseRoute } from '../src/route.ts';
import { LegalPage } from '../src/components/Legal.tsx';
import { MarketingFooter } from '../src/components/MarketingChrome.tsx';
import { SignUpTerms } from '../src/components/SignUpTerms.tsx';
import { TermsNotice } from '../src/components/TermsNotice.tsx';
import { TERMS_NOTICE, termsNoticeShown } from '../src/termsNotice.ts';

const DOCUMENTS: LegalDocument[] = ['terms', 'refund', 'privacy'];
const LOCALES: Locale[] = ['ko', 'en'];
const DOCUMENT_KEY = /^legal\.(terms|refund|privacy)\./;
/** A text of the app or of a document. */
const translate = (locale: Locale, key: MsgKey | LegalKey, vars?: Vars) => DOCUMENT_KEY.test(key) ? translateLegal(locale, key as LegalKey, vars) : translateApp(locale, key as MsgKey, vars);
/** A text of the documents as the page fills it in. */
const filled = (locale: Locale, key: MsgKey | LegalKey) => translate(locale, key, legalVars((k, vars) => translate(locale, k, vars), locale));

/** Text as React writes it into HTML. */
function html(text: string): string {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#x27;');
}

function render(element: ReactElement): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  client.setQueryData(['me'], null);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element)));
}

test('each document has its own address, and nothing else under /legal is a page', () => {
  for (const doc of DOCUMENTS) {
    assert.deepEqual(parseRoute(LEGAL_PATHS[doc], ''), { kind: 'legal', doc });
    assert.deepEqual(parseRoute(`${LEGAL_PATHS[doc]}/`, ''), { kind: 'legal', doc });
  }
  // The version asked for is part of the address; any other value is ignored, and so is it on any other page.
  assert.deepEqual(parseRoute('/legal/terms', '?lang=ko'), { kind: 'legal', doc: 'terms', lang: 'ko' });
  assert.deepEqual(parseRoute('/legal/refund', '?lang=en'), { kind: 'legal', doc: 'refund', lang: 'en' });
  for (const value of ['', 'KO', 'ja', 'ko-KR', '<b>']) assert.deepEqual(parseRoute('/legal/terms', `?lang=${encodeURIComponent(value)}`), { kind: 'legal', doc: 'terms' });
  assert.deepEqual(parseRoute('/pricing', '?lang=ko'), { kind: 'pricing' });
  assert.equal(pageMeta(parseRoute('/legal/terms', '?lang=ko')).canonical, `${SITE_ORIGIN}/legal/terms`);
  for (const path of ['/legal', '/legal/cookies', '/legal/terms/extra', '/legal/%2e%2e']) {
    assert.deepEqual(parseRoute(path, ''), { kind: 'notFound' }, path);
  }
  // legal is reserved: no space can take the address.
  assert.deepEqual(parseRoute('/legal', ''), { kind: 'notFound' });
});

test('every document is complete in both languages, with every name filled in', () => {
  for (const doc of DOCUMENTS) {
    const { title, intro, sections } = LEGAL_DOCUMENTS[doc];
    assert.ok(sections.length > 0, doc);
    for (const key of [title, intro, ...sections.flat()]) {
      for (const locale of LOCALES) {
        const text = filled(locale, key);
        assert.notEqual(text, key, `${locale} ${key} exists`);
        assert.ok(text.trim().length > 0, `${locale} ${key} is not empty`);
        assert.doesNotMatch(text, /\{\w+\}/, `${locale} ${key} names nothing left unfilled`);
      }
    }
    // The two languages have the same structure: as many lists and paragraphs.
    for (const [, body] of sections) {
      const shape = (locale: Locale) => legalBlocks(filled(locale, body)).map((block) => block.list ? `list:${block.lines.length}` : 'p');
      assert.deepEqual(shape('en'), shape('ko'), body);
    }
  }
  assert.ok(translate('ko', 'legal.terms.s16Body').endsWith(translate('ko', 'legal.translationNote').split('. ').slice(1).join('. ')), 'the Korean note says what article 16 says');
  assert.ok(translate('en', 'legal.translationNote').length > 0, 'the English version says it is a translation');
  for (const locale of LOCALES) {
    assert.ok(filled(locale, 'legal.terms.s13Body').includes(OPERATOR.privacy), `${locale} names where to ask for the deletion of an account`);
    const contact = filled(locale, 'legal.terms.s17Body');
    assert.ok(contact.includes(OPERATOR.contact), `${locale} names where to ask`);
    assert.ok(filled(locale, 'legal.terms.s11Body').includes(OPERATOR.privacy), `${locale} names where to ask about personal data`);
    assert.ok(filled(locale, 'legal.terms.s1Body').includes(OPERATOR.name), `${locale} names the operator`);
  }
});

test('the documents describe the plans on sale: Basic for a repository and Pro for a space by seat, Enterprise', () => {
  for (const locale of LOCALES) {
    assert.match(filled(locale, 'legal.refund.intro'), /\(Basic, Pro, Enterprise\)/, `${locale} refund policy names the plans on sale`);
    // Pro is named for a personal space too, and seats as well as bundles grow a plan.
    for (const key of ['legal.terms.s2Body', 'legal.terms.s6Body', 'legal.refund.s1Body'] as const) {
      assert.match(filled(locale, key), /Basic/, `${locale} ${key} names Basic`);
      assert.match(filled(locale, key), /Pro/, `${locale} ${key} names Pro`);
    }
    assert.match(filled(locale, 'legal.refund.s2Body'), /Basic/, `${locale} says what becomes of a covered Basic`);
  }
  assert.match(translate('en', 'legal.terms.s2Body'), /Basic \(one repository, one seat for each person with write access to it\)/);
  assert.match(translate('en', 'legal.terms.s2Body'), /Pro \(one personal space or organization, one seat for each person with write access\)/);
  assert.doesNotMatch(translate('en', 'legal.terms.s6Body'), /cannot buy Pro/, 'a personal space may buy Pro');
  assert.match(translate('en', 'legal.refund.s1Body'), /Seats added to a Basic or Pro plan/);
  assert.match(translate('en', 'legal.refund.s2Body'), /its Basic stops renewing and stays until the end of the period already paid for; that period is not refunded/);
});

test('a body reads as paragraphs and lists', () => {
  assert.deepEqual(legalBlocks('One.\nStill one.\n\n- a\n- b\n\nTwo.'), [
    { list: false, lines: ['One.', 'Still one.'] },
    { list: true, lines: ['a', 'b'] },
    { list: false, lines: ['Two.'] },
  ]);
  assert.deepEqual(legalBlocks('Lead:\n- not a list, since one line is not an item'), [
    { list: false, lines: ['Lead:', '- not a list, since one line is not an item'] },
  ]);
});

test('each page shows its sections, the operator, and the other documents', () => {
  for (const doc of DOCUMENTS) {
    const page = render(createElement(LegalPage, { doc }));
    const { title, sections } = LEGAL_DOCUMENTS[doc];
    const locale = LOCALES.find((l) => page.includes(`id="legal-title" class="doc-title">${html(translate(l, title))}</h1>`));
    assert.ok(locale, `${doc} has its title`);
    // The sections and the operator's details.
    assert.equal((page.match(/<h2[ >]/g) ?? []).length, sections.length + 2, `${doc} shows every section, the operator and the contents`);
    for (const [heading] of sections) {
      const id = new RegExp(`<h2 id="([^"]+)">${html(translate(locale, heading)).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}</h2>`).exec(page)?.[1];
      assert.ok(id && page.includes(`href="#${id}"`), `${heading} is there, and in the contents`);
    }
    for (const value of [OPERATOR.name, OPERATOR.registration, `mailto:${OPERATOR.contact}`, `mailto:${OPERATOR.privacy}`, translate(locale, 'legal.address')]) {
      assert.ok(page.includes(html(value)), `${doc} shows ${value}`);
    }
    for (const other of DOCUMENTS.filter((name) => name !== doc)) assert.ok(page.includes(`href="${LEGAL_PATHS[other]}"`), `${doc} links to ${other}`);
    // The effective date comes from the one constant.
    const effective = translate(locale, 'legal.effective', { date: translate(locale, 'legal.effectiveDate', legalDateVars(doc === 'privacy' ? PRIVACY_EFFECTIVE_DATE : LEGAL_EFFECTIVE_DATE, locale)) });
    assert.ok(page.includes(html(effective)), `${doc} shows the effective date`);
  }
});

test('the clauses on deleted content have a day of their own, which each place names', () => {
  assert.ok(legalDayStart(DELETION_EFFECTIVE_DATE) >= legalDayStart(LEGAL_EFFECTIVE_DATE));
  for (const locale of LOCALES) {
    const day = translate(locale, 'legal.effectiveDate', legalDateVars(DELETION_EFFECTIVE_DATE, locale));
    for (const key of ['legal.deletionEffective', 'legal.terms.s10Body', 'legal.refund.s2Body', 'legal.noticeTitle'] as const) assert.ok(filled(locale, key).includes(day), `${locale} ${key} names the day`);
  }
  for (const doc of ['terms', 'refund'] as const) {
    const page = render(createElement(LegalPage, { doc }));
    assert.ok(LOCALES.some((locale) => page.includes(html(filled(locale, 'legal.deletionEffective')))), `${doc} says at its head that they take effect later`);
  }
});

test('a restore within the paid period brings the plan back, and the announcement says so too', () => {
  const policy = translate('en', 'legal.refund.s2Body');
  assert.match(policy, /stops its plan and its payments at once\. The rest of a period already paid for is not refunded/);
  assert.match(policy, /restored before that period ends, the plan can be used again for what is left of the period, and a subscription that was not cancelled goes on renewing automatically/);
  assert.match(policy, /If the period ends before that, the subscription is cancelled/);
  assert.match(translate('en', 'legal.noticeBody'), /restored within the period already paid for, the plan and its automatic renewal go on/);
});

test('the change is announced to people who are signed in, where the terms are this operator\'s own', () => {
  const [own, origin] = ['https://cxthub.io/legal/terms', 'https://cxthub.io'];
  const before = Date.parse('2026-12-23T00:00:00Z');
  assert.ok(termsNoticeShown(own, null, before, origin));
  assert.ok(termsNoticeShown(own, '2026-12-28', before, origin), 'closing an earlier notice does not close this one');
  assert.ok(termsNoticeShown(own, DELETION_EFFECTIVE_DATE, before, origin), 'a text that says more is shown once more to those who closed the one before');
  assert.equal(termsNoticeShown(own, TERMS_NOTICE, before, origin), false, 'closed');
  assert.equal(termsNoticeShown('', null, before, origin), false, 'no terms published');
  assert.equal(termsNoticeShown('https://example.com/terms', null, before, origin), false, 'another operator\'s terms');
  assert.ok(termsNoticeShown(own, null, Date.parse('2027-01-20T00:00:00Z'), origin), 'for those who come later');
  assert.equal(termsNoticeShown(own, null, Date.parse('2027-02-01T00:00:00Z'), origin), false, 'not forever');
  // A build without terms of its own renders nothing.
  assert.equal(render(createElement(TermsNotice, {})), '');
});

test('signing up names the terms, the age and the privacy policy, each with its link', () => {
  for (const provider of [false, true]) {
    const line = render(createElement(SignUpTerms, { provider, terms: LEGAL_PATHS.terms }));
    assert.ok(line.includes(`href="${LEGAL_PATHS.terms}"`) && line.includes(`href="${LEGAL_PATHS.privacy}"`));
    assert.match(line, /14/);
  }
  assert.equal(render(createElement(SignUpTerms, { terms: '' })), '', 'a build without these terms says nothing of them');
  assert.equal(render(createElement(SignUpTerms, { terms: 'https://example.com/terms' })), '');
});

test('the footer names the operator only for this build’s own terms page', () => {
  assert.equal(ownTermsPage('/legal/terms', 'https://cxthub.io'), true);
  assert.equal(ownTermsPage('https://cxthub.io/legal/terms', 'https://cxthub.io'), true);
  assert.equal(ownTermsPage('https://example.com/legal/terms', 'https://cxthub.io'), false, 'another site’s page');
  assert.equal(ownTermsPage('https://cxthub.io/terms', 'https://cxthub.io'), false);
  assert.equal(ownTermsPage('', 'https://cxthub.io'), false);
  assert.equal(ownTermsPage('https://cxthub.io/legal/terms'), true, 'in the files of the build, which no browser draws');
  // This build sets no legal links: no links and no operator in the footer.
  const footer = render(createElement(MarketingFooter));
  assert.doesNotMatch(footer, /legal\/(terms|refund|privacy)/);
  assert.ok(!footer.includes(OPERATOR.registration));
});

test('the privacy policy says what the terms say about keeping data, and where to write', () => {
  for (const locale of LOCALES) {
    const body = (n: number) => filled(locale, `legal.privacy.s${n}Body` as LegalKey);
    for (const n of [7, 10, 11]) assert.ok(body(n).includes(OPERATOR.privacy), `${locale} section ${n} names the address`);
    assert.ok(body(12).includes(translate(locale, 'legal.effectiveDate', legalDateVars(PRIVACY_EFFECTIVE_DATE, locale))), `${locale} names its day`);
    // Every company named as a processor is also among the transfers abroad.
    for (const company of ['Render', 'Amazon Web Services', 'Cloudflare', 'Google (Firebase)', 'Resend', 'Sentry', 'PostHog']) {
      const name = locale === 'ko' ? company.replace(' (', '(') : company;
      for (const n of [4, 5]) assert.ok(body(n).split('\n').some((line) => line.startsWith(`- ${name}`) && line.includes(':')), `${locale} section ${n} names ${company}`);
    }
  }
  assert.match(filled('en', 'legal.privacy.s2Body'), /at least three months and normally up to a year/);
  // Of its two versions the more favorable one applies; of the other documents, the Korean one.
  for (const [doc, note] of [['privacy', 'legal.privacyTranslationNote'], ['terms', 'legal.translationNote'], ['refund', 'legal.translationNote']] as const) {
    assert.ok(render(createElement(LegalPage, { doc, lang: 'en' })).includes(translate('en', note)), `${doc} says which version applies`);
  }
  assert.match(filled('en', 'legal.terms.s10Body'), /at least three months/);
  // Each company abroad has an address for questions beside its name.
  for (const locale of LOCALES) {
    const companies = legalBlocks(filled(locale, 'legal.privacy.s5Body')).find((block) => block.list)!.lines;
    assert.equal(companies.length, 7);
    for (const line of companies) assert.match(line.split(':')[0]!, /[\w-]+@[\w.-]+\.\w+/, `${locale} ${line}`);
  }
  // The number a Korean text refers to is the one its heading has.
  for (let n = 1; n <= 13; n++) assert.match(translate('ko', `legal.privacy.s${n}Title` as LegalKey), new RegExp(`^\\D${n}\\D \\(`));
  const page = (doc: LegalDocument) => render(createElement(LegalPage, { doc, lang: 'en' }));
  const article = page('terms').split('id="s11"')[1]!.split('<section')[0]!;
  assert.ok(article.includes(`href="${LEGAL_PATHS.privacy}"`), 'article 11 leads to the policy');
});

test('the effective date is set in one place, as a real day, and reads in each language', () => {
  assert.match(LEGAL_EFFECTIVE_DATE, /^\d{4}-\d{2}-\d{2}$/);
  assert.deepEqual(legalDateVars('2026-12-12', 'ko'), { year: 2026, month: 12, day: 12 });
  assert.deepEqual(legalDateVars('2026-12-12', 'en'), { year: 2026, month: 'December', day: 12 });
  assert.throws(() => legalDateVars('2026-02-30', 'ko'));
  assert.throws(() => legalDateVars('12/12/2026', 'ko'));
  assert.equal(translate('en', 'legal.effectiveDate', legalDateVars('2026-12-12', 'en')), 'December 12, 2026');
  // Korean names the month by its number, after the year.
  assert.match(translate('ko', 'legal.effectiveDate', legalDateVars('2026-12-12', 'ko')), /^2026\D+12\D+12\D*$/);
  for (const locale of LOCALES) {
    const text = translate(locale, 'legal.effectiveDate', legalDateVars('2027-01-05', locale));
    assert.ok(text.includes('2027') && /\b5\b/.test(text), `${locale}: ${text}`);
    assert.doesNotMatch(text, /\{/, `${locale} fills every part of the date`);
  }
});
