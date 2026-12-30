import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate as translateApp, translateLegal, type LegalKey, type Locale, type MsgKey, type Vars } from '../src/i18n/index.tsx';
import { DELETION_EFFECTIVE_DATE, LEGAL_DOCUMENTS, LEGAL_EFFECTIVE_DATE, LEGAL_PATHS, OPERATOR, PRIVACY_EFFECTIVE_DATE, TRIAL_EFFECTIVE_DATE, legalBlocks, legalDateVars, legalDayStart, legalVars, ownTermsPage, type LegalDocument } from '../src/legal.ts';
import { pageMeta, SITE_ORIGIN } from '../src/pageMeta.ts';
import { PRIVACY_EDITIONS, privacyEditionPath } from '../src/privacyEditions.ts';
import { parseRoute } from '../src/route.ts';
import { LegalPage } from '../src/components/Legal.tsx';
import { MarketingFooter } from '../src/components/MarketingChrome.tsx';
import { SignUpTerms } from '../src/components/SignUpTerms.tsx';
import { TermsNotice } from '../src/components/TermsNotice.tsx';
import { TERMS_NOTICE, termsChanges } from '../src/termsNotice.ts';

const DOCUMENTS: LegalDocument[] = ['terms', 'refund', 'privacy'];
const LOCALES: Locale[] = ['ko', 'en'];
const DOCUMENT_KEY = /^legal\.(terms|refund|privacy)\./;
/** A text of the app or of a document. */
const translate = (locale: Locale, key: MsgKey | LegalKey, vars?: Vars) => DOCUMENT_KEY.test(key) ? translateLegal(locale, key as LegalKey, vars) : translateApp(locale, key as MsgKey, vars);
/** A text of the documents as the page fills it in. */
const filled = (locale: Locale, key: MsgKey | LegalKey) => translate(locale, key, legalVars((k, vars) => translate(locale, k, vars), locale));

/** Whether a text says this, in both languages. The Korean terms govern, so no assertion is made of the English text alone. */
function says(key: MsgKey | LegalKey, en: string, ko: string): void {
  for (const [locale, words] of [['en', en], ['ko', ko]] as const) assert.ok(translate(locale, key).includes(words), `${locale} ${key} says: ${words}`);
}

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
  for (const path of ['/legal', '/legal/cookies', '/legal/terms/extra', '/legal/%2e%2e', '/legal/privacy/2026-12-31', '/legal/privacy/2027-01-07', '/legal/privacy/2027-01-01/more', '/legal/terms/2027-01-01']) {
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

test('the clauses on free trials have a day of their own, which each place names', () => {
  assert.ok(legalDayStart(TRIAL_EFFECTIVE_DATE) >= legalDayStart(LEGAL_EFFECTIVE_DATE));
  for (const locale of LOCALES) {
    const day = translate(locale, 'legal.effectiveDate', legalDateVars(TRIAL_EFFECTIVE_DATE, locale));
    for (const key of ['legal.terms.s2Body', 'legal.terms.s6Body', 'legal.refund.intro', 'legal.privacy.s1Body', 'legal.privacy.s12Body', 'legal.trialNoticeTitle', 'legal.trialEffective'] as const) assert.ok(filled(locale, key).includes(day), `${locale} ${key} names the day`);
    // Article 11 changes on that day too and does not name it: the head of the terms does, and the notice tells of it.
    const head = (doc: LegalDocument) => render(createElement(LegalPage, { doc, lang: locale })).split('class="doc-lead"')[0]!;
    assert.ok(head('terms').includes(html(filled(locale, 'legal.trialEffective'))), `${locale}: the terms say it at their head`);
    for (const doc of ['refund', 'privacy'] as const) assert.ok(!head(doc).includes(html(filled(locale, 'legal.trialEffective'))), `${locale} ${doc} has no article 11 of the terms`);
  }
  says('legal.trialEffective', 'the first sentence of article 11', '\uc81c11\uc870\uc758 \uccab \ubb38\uc7a5');
  says('legal.trialNoticeBody', '(terms of service, art. 11)', '(\uc774\uc6a9\uc57d\uad00 \uc81c11\uc870)');
});

test('the documents say what a free trial is, what it asks, and what becomes of the answers', () => {
  says('legal.terms.s6Body', 'No payment method is needed. Each unit gets one trial, each account one of each plan', '\uacb0\uc81c \uc218\ub2e8\uc740 \ud544\uc694\ud558\uc9c0 \uc54a\uc2b5\ub2c8\ub2e4. \ubb34\ub8cc \uccb4\ud5d8\uc740 \ub2e8\uc704\ub9c8\ub2e4 \ud55c \ubc88, \uacc4\uc815\ub9c8\ub2e4 \uc694\uae08\uc81c\ubcc4\ub85c \ud55c \ubc88\uc774\uba70');
  says('legal.terms.s6Body', 'A trial ends by itself, never becomes a subscription, and nothing is charged for it.', '\ubb34\ub8cc \uccb4\ud5d8\uc740 \uc800\uc808\ub85c \ub05d\ub098\uace0 \uad6c\ub3c5\uc73c\ub85c \ubc14\ub00c\uc9c0 \uc54a\uc73c\uba70, \uc544\ubb34\uac83\ub3c4 \uccad\uad6c\ub418\uc9c0 \uc54a\uc2b5\ub2c8\ub2e4.');
  says('legal.terms.s6Body', 'a trial starts only when every question is answered', '\ubaa8\ub4e0 \uc9c8\ubb38\uc5d0 \ub2f5\ud574\uc57c \ubb34\ub8cc \uccb4\ud5d8\uc744 \uc2dc\uc791\ud560 \uc218 \uc788\uc2b5\ub2c8\ub2e4');
  says('legal.terms.s6Body', 'There is no trial of Enterprise.', 'Enterprise\uc5d0\ub294 \ubb34\ub8cc \uccb4\ud5d8\uc774 \uc5c6\uc2b5\ub2c8\ub2e4.');
  says('legal.refund.s2Body', 'A trial of a plan above does not end or stop a plan that is paid for.', '\uc0c1\uc704 \uc694\uae08\uc81c\uc758 \ubb34\ub8cc \uccb4\ud5d8\uc740 \uacb0\uc81c \uc911\uc778 \uc694\uae08\uc81c\ub97c \ub05d\ub0b4\uac70\ub098 \uba48\ucd94\uc9c0 \uc54a\uc2b5\ub2c8\ub2e4.');
  says('legal.privacy.s1Body', 'your name, job level, role, the size of your company or team, what you want to use CXTHub for, and what you write under "Other"', '\uc774\ub984, \uc9c1\uae09, \ud3ec\uc9c0\uc158, \ud68c\uc0ac\ub098 \ud300\uc758 \uc778\uc6d0, \uc4f0\ub824\ub294 \uc6a9\ub3c4, "\uae30\ud0c0"\uc5d0 \uc801\uc740 \ub0b4\uc6a9');
  says('legal.privacy.s2Body', '- The answers given when starting a trial: 12 months after the last trial was started, or until you ask us to delete them or your account.', '- \ubb34\ub8cc \uccb4\ud5d8\uc744 \uc2dc\uc791\ud560 \ub54c\uc758 \ub2f5\ubcc0: \ub9c8\uc9c0\ub9c9 \ubb34\ub8cc \uccb4\ud5d8\uc744 \uc2dc\uc791\ud55c \ub0a0\ubd80\ud130 12\uac1c\uc6d4, \ub610\ub294 \ub2f5\ubcc0\uc774\ub098 \uacc4\uc815\uc744 \uc9c0\uc6cc \ub2ec\ub77c\uace0 \uc694\uccad\ud560 \ub54c\uae4c\uc9c0.');
  says('legal.privacy.s7Body', '- The record that a trial was used, which section 2 describes.', '- \uc81c2\uc870\uc5d0 \uc801\uc740, \ubb34\ub8cc \uccb4\ud5d8\uc744 \uc37c\ub2e4\ub294 \uae30\ub85d.');
  // The purposes are in the policy: the terms refer to it and promise nothing narrower.
  says('legal.terms.s11Body', 'The Operator processes personal data only as far as needed for the purposes stated in the privacy policy,', '\uc6b4\uc601\uc790\ub294 \uac1c\uc778\uc815\ubcf4 \ucc98\ub9ac\ubc29\uce68\uc5d0 \uc801\uc740 \ubaa9\uc801\uc5d0 \ud544\uc694\ud55c \ub9cc\ud07c\ub9cc \uac1c\uc778\uc815\ubcf4\ub97c \ucc98\ub9ac\ud558\uba70,');
  // Every question is required, so no document may offer to leave one out.
  for (const locale of LOCALES) for (const doc of DOCUMENTS) for (const [, body] of LEGAL_DOCUMENTS[doc].sections) {
    assert.doesNotMatch(translate(locale, body), /can be declined|can decline each answer|\ub2f5\ud558\uc9c0 \uc54a\uc744 \uc218 \uc788/, `${locale} ${body}`);
  }
});

test('advertising by e-mail needs a consent of its own, and no document says otherwise', () => {
  says('legal.terms.s6Body', 'Agreeing to receive advertising is optional, and the trial starts all the same without it.', '\uad11\uace0\uc131 \uc815\ubcf4\ub97c \ubc1b\ub294 \ub370 \ub3d9\uc758\ud558\ub294 \uac83\uc740 \uc120\ud0dd\uc774\uba70, \ub3d9\uc758\ud558\uc9c0 \uc54a\uc544\ub3c4 \ubb34\ub8cc \uccb4\ud5d8\uc740 \ub611\uac19\uc774 \uc2dc\uc791\ub429\ub2c8\ub2e4.');
  says('legal.privacy.s1Body', 'Agreeing is optional, and trials and the Service work the same without it.', '\ub3d9\uc758\ub294 \uc120\ud0dd\uc774\uba70, \ub3d9\uc758\ud558\uc9c0 \uc54a\uc544\ub3c4 \ubb34\ub8cc \uccb4\ud5d8\uacfc \uc11c\ube44\uc2a4\ub97c \ub611\uac19\uc774 \uc4f8 \uc218 \uc788\uc2b5\ub2c8\ub2e4.');
  says('legal.privacy.s2Body', '- The use of your e-mail address, name and answers to send you advertising: until you withdraw your consent or your account is deleted.', '- \uc774\uba54\uc77c \uc8fc\uc18c\uc640 \uc774\ub984, \ub2f5\ubcc0\uc744 \uad11\uace0\uc131 \uc815\ubcf4\ub97c \ubcf4\ub0b4\ub294 \ub370 \uc4f0\ub294 \uae30\uac04: \ub3d9\uc758\ub97c \ucca0\ud68c\ud558\uac70\ub098 \uacc4\uc815\uc744 \uc0ad\uc81c\ud560 \ub54c\uae4c\uc9c0.');
  says('legal.privacy.s3Body', 'It does not use content for advertising. It uses personal data for advertising only to send it by e-mail to people who separately agreed, as section 1 describes.', '\ucf58\ud150\uce20\ub294 \uad11\uace0\uc5d0 \uc4f0\uc9c0 \uc54a\uc2b5\ub2c8\ub2e4. \uac1c\uc778\uc815\ubcf4\ub97c \uad11\uace0\uc5d0 \uc4f0\ub294 \uac83\uc740, \uc81c1\uc870\uc5d0 \uc801\uc740 \ub300\ub85c \ub530\ub85c \ub3d9\uc758\ud55c \uc0ac\ub78c\uc5d0\uac8c \uad11\uace0\uc131 \uc815\ubcf4\ub97c \uc774\uba54\uc77c\ub85c \ubcf4\ub0bc \ub54c\ubfd0\uc785\ub2c8\ub2e4.');
  // It said once that personal data is never used for advertising.
  for (const locale of LOCALES) assert.doesNotMatch(translate(locale, 'legal.privacy.s3Body'), /does not use it for advertising|\uad11\uace0\uc5d0 \uc4f0\uac70\ub098/, locale);
  says('legal.privacy.s7Body', 'You withdraw your consent to advertising in your account settings', '\uad11\uace0\uc131 \uc815\ubcf4\ub97c \ubc1b\uaca0\ub2e4\ub294 \ub3d9\uc758\ub294 \uacc4\uc815 \uc124\uc815\uc774\ub098');
  says('legal.privacy.s13Body', 'sends advertising e-mail of its own only to people who separately agreed', '\uc6b4\uc601\uc790 \uc790\uc2e0\uc758 \uad11\uace0\uc131 \uc774\uba54\uc77c\uc740 \ub530\ub85c \ub3d9\uc758\ud55c \uc0ac\ub78c\uc5d0\uac8c\ub9cc \ubcf4\ub0c5\ub2c8\ub2e4');
});

test('the policy says that only the choice of the person shows teammates what is not pushed yet', () => {
  says('legal.privacy.s3Body', 'At first only the person who uploaded a session can see it.', '\uc5c5\ub85c\ub4dc\ud55c \uc138\uc158\uc740 \ucc98\uc74c\uc5d0\ub294 \uc62c\ub9b0 \uc0ac\ub78c\ub9cc \ubcfc \uc218 \uc788\uc2b5\ub2c8\ub2e4.');
  says('legal.privacy.s3Body', '- You can choose, for a repository, to show your conversations before they are pushed. The members who have access to that repository can then also see what is said in your sessions from that moment on. This is off at first, and you can turn it off at any time.', '- \uc774\uc6a9\uc790\uac00 \ub808\ud3ec\uc9c0\ud1a0\ub9ac\uc5d0\uc11c \ud478\uc2dc\ud558\uae30 \uc804\uc758 \ub300\ud654\ub3c4 \ubcf4\uc5ec \uc8fc\ub3c4\ub85d \uc124\uc815\uc744 \ucf1c\uba74, \uadf8\ub54c\ubd80\ud130 \ub098\ub208 \ub300\ud654\ub294 \ud478\uc2dc\ud558\uae30 \uc804\uc5d0\ub3c4 \uadf8 \ub808\ud3ec\uc9c0\ud1a0\ub9ac\uc5d0 \uc811\uadfc \uad8c\ud55c\uc774 \uc788\ub294 \uba64\ubc84\uac00 \ubcfc \uc218 \uc788\uc2b5\ub2c8\ub2e4. \uc774 \uc124\uc815\uc740 \ucc98\uc74c\uc5d0\ub294 \uaebc\uc838 \uc788\uace0, \uc5b8\uc81c\ub4e0 \ub04c \uc218 \uc788\uc2b5\ub2c8\ub2e4.');
  // Added after the first version, so section 12 gives it the day of the trials, and the notice tells of it.
  says('legal.privacy.s12Body', 'What it says of trials, of advertising, of showing conversations before they are pushed, of the title of a session and of the name of an organization was added after its first version', '\ubb34\ub8cc \uccb4\ud5d8, \uad11\uace0\uc131 \uc815\ubcf4, \ud478\uc2dc\ud558\uae30 \uc804\uc758 \ub300\ud654\ub97c \ubcf4\uc5ec \uc8fc\ub294 \uac83, \uc138\uc158\uc758 \uc81c\ubaa9, \uc870\uc9c1\uc758 \uc774\ub984\uc5d0 \uad00\ud55c \ub0b4\uc6a9\uc740 \uccab \ubc88\uc9f8 \ud310 \ub4a4\uc5d0 \ub354\ud55c \uac83\uc774\uba70');
  says('legal.trialNoticeBody', 'before they are pushed (section 3)', '\ud478\uc2dc\ud558\uae30 \uc804\uc758 \ub300\ud654\ub97c \ub808\ud3ec\uc9c0\ud1a0\ub9ac\uc758 \uba64\ubc84\uc5d0\uac8c \ubcf4\uc5ec \uc904 \uc218 \uc788\ub2e4\ub294 \ub0b4\uc6a9(\uc81c3\uc870)');
});

test('the policy names the title of a session, and an organization\'s name that anyone can see', () => {
  says('legal.privacy.s1Body', 'summaries, and the title of a session.', '\uc694\uc57d, \uc138\uc158\uc758 \uc81c\ubaa9\ub3c4 \ud3ec\ud568\ud569\ub2c8\ub2e4.');
  says('legal.privacy.s3Body', '- Anyone can see the name of an organization that has a public repository.', '- \uacf5\uac1c \ub808\ud3ec\uc9c0\ud1a0\ub9ac\uac00 \uc788\ub294 \uc870\uc9c1\uc758 \uc774\ub984\uc740 \ub204\uad6c\ub098 \ubcfc \uc218 \uc788\uc2b5\ub2c8\ub2e4.');
  says('legal.trialNoticeBody', 'the title of a session is received (section 1), and that anyone can see the name of an organization that has a public repository (section 3)', '\uc138\uc158\uc758 \uc81c\ubaa9\ub3c4 \ubc1b\ub294\ub2e4\ub294 \uac83(\uc81c1\uc870)\uacfc, \uacf5\uac1c \ub808\ud3ec\uc9c0\ud1a0\ub9ac\uac00 \uc788\ub294 \uc870\uc9c1\uc758 \uc774\ub984\uc740 \ub204\uad6c\ub098 \ubcfc \uc218 \uc788\ub2e4\ub294 \uac83(\uc81c3\uc870)');
});

/** What the page of the first version showed when it was published: every text with the names and the day in it. */
const FIRST_VERSION = {
  ko: '6044696a6fc819d5622e061431fc4be6ca1af6e007a8ae4e00dfd28ebb78aeb1',
  en: '94ffaaff99bbeddf498cadbbe03272c6aac4baf3c2eaa9d9e3557924bb8d04b0',
};

test('an earlier version of the privacy policy stays as it was published, at an address of its own', () => {
  const [edition] = PRIVACY_EDITIONS;
  const path = privacyEditionPath(edition);
  assert.equal(path, '/legal/privacy/2027-01-01');
  assert.deepEqual(parseRoute(path, '?lang=ko'), { kind: 'legal', doc: 'privacy', edition, lang: 'ko' });
  const { canonical, noindex } = pageMeta(parseRoute(path, ''))!;
  assert.deepEqual([canonical, noindex], [null, true]);
  const { title, intro, sections } = LEGAL_DOCUMENTS.privacy;
  for (const locale of LOCALES) {
    const text = (key: MsgKey | LegalKey) => translateLegal(locale, key as LegalKey, undefined, edition);
    const written = [intro, ...sections.flat()].map((key) => `${key.split('.').at(-1)}: ${text(key)}`).join('\n');
    assert.equal(createHash('sha256').update(written).digest('hex'), FIRST_VERSION[locale], `${locale}: a published version never changes`);
    const page = render(createElement(LegalPage, { doc: 'privacy', edition, lang: locale }));
    for (const key of sections.flat()) for (const line of legalBlocks(text(key)).flatMap((block) => block.list ? block.lines : [block.lines.join(' ')])) assert.ok(page.includes(html(line)), `${locale} ${key}`);
    assert.ok(page.includes(html(translate(locale, title))));
    assert.ok(page.includes(html(translate(locale, 'legal.effective', { date: translate(locale, 'legal.effectiveDate', legalDateVars(edition, locale)) }))));
    // Before its text it says that it is not the present one, and leads there; the other language is of the same version.
    const top = page.slice(page.indexOf('id="legal-title"'), page.indexOf('class="doc-lead"'));
    assert.ok(top.includes(html(translate(locale, 'legal.earlierVersionNote'))) && top.includes(`href="${LEGAL_PATHS.privacy}"`), locale);
    assert.ok(page.includes(`href="${path}?lang=${locale === 'ko' ? 'en' : 'ko'}"`));
    assert.doesNotMatch(page, new RegExp(`href="${path}"`), 'it does not lead to itself');
    // The present policy leads to it from the section on changes, and has the note of an earlier one nowhere.
    const present = render(createElement(LegalPage, { doc: 'privacy', lang: locale }));
    assert.ok(present.split('id="s12"')[1]!.split('</section>')[0]!.includes(`href="${path}"`), `${locale}: section 12 leads to the earlier version`);
    assert.ok(!present.includes(html(translate(locale, 'legal.earlierVersionNote'))));
  }
});

test('a restore within the paid period brings the plan back, and the announcement says so too', () => {
  const policy = translate('en', 'legal.refund.s2Body');
  assert.match(policy, /stops its plan and its payments at once\. The rest of a period already paid for is not refunded/);
  assert.match(policy, /restored before that period ends, the plan can be used again for what is left of the period, and a subscription that was not cancelled goes on renewing automatically/);
  assert.match(policy, /If the period ends before that, the subscription is cancelled/);
  assert.match(translate('en', 'legal.noticeBody'), /restored within the period already paid for, the plan and its automatic renewal go on/);
});

test('the changes are announced to people who are signed in, where the terms are this operator\'s own', () => {
  const [own, origin] = ['https://cxthub.io/legal/terms', 'https://cxthub.io'];
  const days = (closed: string | null, now: string, terms = own) => termsChanges(terms, closed, Date.parse(now), origin).map(({ day }) => day);
  const before = '2026-12-31T00:00:00Z';
  const both = [TRIAL_EFFECTIVE_DATE, DELETION_EFFECTIVE_DATE];
  assert.deepEqual(days(null, before), both, 'both changes, the newer one first');
  assert.deepEqual(days('2026-12-28', before), both, 'closing an earlier notice does not close this one');
  assert.deepEqual(days(DELETION_EFFECTIVE_DATE, before), both, 'a text that says more is shown once more to those who closed the one before');
  assert.deepEqual(days(`${DELETION_EFFECTIVE_DATE}/2`, before), [TRIAL_EFFECTIVE_DATE], 'those who closed the notice of the older change see the newer one alone');
  assert.deepEqual(days(TERMS_NOTICE, before), [], 'closed');
  assert.deepEqual(days(null, before, ''), [], 'no terms published');
  assert.deepEqual(days(null, before, 'https://example.com/terms'), [], 'another operator\'s terms');
  assert.deepEqual(days(null, '2027-01-20T00:00:00Z'), both, 'for those who come later');
  assert.deepEqual(days(null, '2027-02-01T00:00:00Z'), [TRIAL_EFFECTIVE_DATE], 'each until a month after its day');
  assert.deepEqual(days(null, '2027-02-08T00:00:00Z'), [], 'not forever');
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
