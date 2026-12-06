import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate, type Locale } from '../src/i18n/index.tsx';
import { LEGAL_DOCUMENTS, LEGAL_EFFECTIVE_DATE, LEGAL_PATHS, LEGAL_VARS, OPERATOR, legalBlocks, legalDateVars, ownTermsPage, type LegalDocument } from '../src/legal.ts';
import { parseRoute } from '../src/route.ts';
import { LegalPage } from '../src/components/Legal.tsx';
import { MarketingFooter } from '../src/components/MarketingChrome.tsx';

const DOCUMENTS: LegalDocument[] = ['terms', 'refund'];
const LOCALES: Locale[] = ['ko', 'en'];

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
  for (const path of ['/legal', '/legal/privacy', '/legal/terms/extra', '/legal/%2e%2e']) {
    assert.deepEqual(parseRoute(path, ''), { kind: 'notFound' }, path);
  }
  // legal is reserved: no space can take the address.
  assert.deepEqual(parseRoute('/legal', ''), { kind: 'notFound' });
});

test('both documents are complete in both languages, with every name filled in', () => {
  for (const doc of DOCUMENTS) {
    const { title, intro, sections } = LEGAL_DOCUMENTS[doc];
    assert.ok(sections.length > 0, doc);
    for (const key of [title, intro, ...sections.flat()]) {
      for (const locale of LOCALES) {
        const text = translate(locale, key, LEGAL_VARS);
        assert.notEqual(text, key, `${locale} ${key} exists`);
        assert.ok(text.trim().length > 0, `${locale} ${key} is not empty`);
        assert.doesNotMatch(text, /\{\w+\}/, `${locale} ${key} names nothing left unfilled`);
      }
    }
    // The two languages have the same structure: as many lists and paragraphs.
    for (const [, body] of sections) {
      const shape = (locale: Locale) => legalBlocks(translate(locale, body, LEGAL_VARS)).map((block) => block.list ? `list:${block.lines.length}` : 'p');
      assert.deepEqual(shape('en'), shape('ko'), body);
    }
  }
  assert.equal(translate('ko', 'legal.translationNote'), '', 'the Korean version is the original');
  assert.ok(translate('en', 'legal.translationNote').length > 0, 'the English version says it is a translation');
  for (const locale of LOCALES) {
    const contact = translate(locale, 'legal.terms.s17Body', LEGAL_VARS);
    assert.ok(contact.includes(OPERATOR.contact), `${locale} names where to ask`);
    assert.ok(translate(locale, 'legal.terms.s11Body', LEGAL_VARS).includes(OPERATOR.privacy), `${locale} names where to ask about personal data`);
    assert.ok(translate(locale, 'legal.terms.s1Body', LEGAL_VARS).includes(OPERATOR.name), `${locale} names the operator`);
  }
});

test('the documents describe the plans on sale: Basic for a repository and Pro for a space by seat, Enterprise', () => {
  for (const locale of LOCALES) {
    assert.match(translate(locale, 'legal.refund.intro', LEGAL_VARS), /\(Basic, Pro, Enterprise\)/, `${locale} refund policy names the plans on sale`);
    // Pro is named for a personal space too, and seats as well as bundles grow a plan.
    for (const key of ['legal.terms.s2Body', 'legal.terms.s6Body', 'legal.refund.s1Body'] as const) {
      assert.match(translate(locale, key, LEGAL_VARS), /Basic/, `${locale} ${key} names Basic`);
      assert.match(translate(locale, key, LEGAL_VARS), /Pro/, `${locale} ${key} names Pro`);
    }
    assert.match(translate(locale, 'legal.refund.s2Body', LEGAL_VARS), /Basic/, `${locale} says what becomes of a covered Basic`);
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

test('each page shows its sections, the operator, and the other document', () => {
  for (const doc of DOCUMENTS) {
    const page = render(createElement(LegalPage, { doc }));
    const { title, sections } = LEGAL_DOCUMENTS[doc];
    const locale = LOCALES.find((l) => page.includes(`<h1 id="legal-title">${html(translate(l, title))}</h1>`));
    assert.ok(locale, `${doc} has its title`);
    // The sections and the operator's details.
    assert.equal((page.match(/<h2[ >]/g) ?? []).length, sections.length + 1, `${doc} shows every section`);
    for (const [heading] of sections) assert.ok(page.includes(`<h2>${html(translate(locale, heading))}</h2>`), heading);
    for (const value of [OPERATOR.name, OPERATOR.registration, `mailto:${OPERATOR.contact}`, `mailto:${OPERATOR.privacy}`, translate(locale, 'legal.address')]) {
      assert.ok(page.includes(html(value)), `${doc} shows ${value}`);
    }
    const other = doc === 'terms' ? 'refund' : 'terms';
    assert.ok(page.includes(`href="${LEGAL_PATHS[other]}"`), `${doc} links to ${other}`);
    // The effective date comes from the one constant.
    const effective = translate(locale, 'legal.effective', { date: translate(locale, 'legal.effectiveDate', legalDateVars(LEGAL_EFFECTIVE_DATE, locale)) });
    assert.ok(page.includes(html(effective)), `${doc} shows the effective date`);
  }
});

test('the footer names the operator only for this build’s own terms page', () => {
  assert.equal(ownTermsPage('/legal/terms', 'https://cxthub.io'), true);
  assert.equal(ownTermsPage('https://cxthub.io/legal/terms', 'https://cxthub.io'), true);
  assert.equal(ownTermsPage('https://example.com/legal/terms', 'https://cxthub.io'), false, 'another site’s page');
  assert.equal(ownTermsPage('https://cxthub.io/terms', 'https://cxthub.io'), false);
  assert.equal(ownTermsPage('', 'https://cxthub.io'), false);
  // This build sets no legal links: no links and no operator in the footer.
  const footer = render(createElement(MarketingFooter));
  assert.doesNotMatch(footer, /legal\/terms|legal\/refund/);
  assert.ok(!footer.includes(OPERATOR.registration));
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
