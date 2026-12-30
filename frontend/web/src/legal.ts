import type { LegalKey, MsgKey, Vars } from './i18n';
import { SITE_ORIGIN } from './pageMeta';

/**
 * The operator of the hosted service at cxthub.io, as the terms of service
 * and the refund policy name it. The address is in the locale files, since it
 * is written differently in each language.
 */
export const OPERATOR = {
  name: 'DLYKS',
  registration: '513-29-01826',
  contact: 'contact@dlyks.io',
  privacy: 'privacy@dlyks.io',
} as const;

/**
 * The day the terms of service and the refund policy take effect, the one
 * place it is set. Before the pages are merged, set it to the day they are
 * deployed plus 7 days: the terms announce a change at least 7 days before it
 * takes effect (art. 3). Live payments are not turned on before this day.
 */
export const LEGAL_EFFECTIVE_DATE = '2027-01-01';

/**
 * The day the clauses on deleted content take effect: how long it is kept, and
 * what becomes of its plan. They were announced after the rest, so they have a
 * day of their own, at least 7 days after they were published (art. 3).
 */
export const DELETION_EFFECTIVE_DATE = '2027-01-01';

/**
 * The day the clauses on free trials, and on advertising by e-mail to people who agreed to it, take effect in the three
 * documents. They were announced after the rest, so they have a day of their own, as those on deleted content do, and trials
 * open on it. The first sentence of article 11 of the terms changed with them: the line under the title of the terms gives it this
 * day (legal.trialEffective). The days of the documents themselves do not move for it: telemetry/collectionStart.ts counts from the later of them.
 */
export const TRIAL_EFFECTIVE_DATE = '2027-01-07';

/**
 * The day the privacy policy takes effect. Set it to the day it is published,
 * or later, before the page is merged.
 */
export const PRIVACY_EFFECTIVE_DATE = '2027-01-01';

/** The moment a day of the terms (YYYY-MM-DD) begins, at midnight in Seoul, where the operator is; NaN for what is not one. */
export function legalDayStart(iso: string): number {
  return /^\d{4}-\d{2}-\d{2}$/.test(iso) ? Date.parse(`${iso}T00:00:00+09:00`) : Number.NaN;
}

const MONTH_NAMES = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];

/**
 * The parts of an ISO date (YYYY-MM-DD) the locales' effectiveDate pattern
 * names, each locale's pattern naming the same three: in English the month
 * is its name, elsewhere its number.
 */
export function legalDateVars(iso: string, locale: string): { year: number; month: number | string; day: number } {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(iso);
  if (!match) throw new Error(`not an ISO date: ${iso}`);
  const [year, month, day] = [Number(match[1]), Number(match[2]), Number(match[3])];
  const date = new Date(Date.UTC(year, month - 1, day));
  if (date.getUTCFullYear() !== year || date.getUTCMonth() !== month - 1 || date.getUTCDate() !== day) throw new Error(`not a day: ${iso}`);
  return { year, month: locale === 'en' ? MONTH_NAMES[month - 1] : month, day };
}

export type LegalDocument = 'terms' | 'refund' | 'privacy';

/**
 * Whether to ask people for the consent to advertising by e-mail outside a trial, in the account settings: from the day the
 * clause on it takes effect, and only where this operator's own policy is the one that holds.
 */
export function asksForAdvertising(terms: string, now: number = Date.now(), origin?: string): boolean {
  return ownTermsPage(terms, origin) && now >= legalDayStart(TRIAL_EFFECTIVE_DATE);
}

/** Where each document is published. */
export const LEGAL_PATHS: Record<LegalDocument, string> = {
  terms: '/legal/terms',
  refund: '/legal/refund',
  privacy: '/legal/privacy',
};

/** The values the documents' text names, in the reader's language. */
export function legalVars(t: (key: MsgKey, vars?: Vars) => string, locale: string) {
  return {
    operator: OPERATOR.name, contact: OPERATOR.contact, privacy: OPERATOR.privacy,
    deletionDate: t('legal.effectiveDate', legalDateVars(DELETION_EFFECTIVE_DATE, locale)),
    privacyDate: t('legal.effectiveDate', legalDateVars(PRIVACY_EFFECTIVE_DATE, locale)),
    trialDate: t('legal.effectiveDate', legalDateVars(TRIAL_EFFECTIVE_DATE, locale)),
  };
}

/** Each document's title, which is also the text of a link to it, its introduction and its sections (heading, then body), in order. */
export const LEGAL_DOCUMENTS: Record<LegalDocument, { title: MsgKey; intro: LegalKey; sections: readonly (readonly [LegalKey, LegalKey])[] }> = {
  terms: {
    title: 'pricing.legalTerms',
    intro: 'legal.terms.intro',
    sections: [
      ['legal.terms.s1Title', 'legal.terms.s1Body'],
      ['legal.terms.s2Title', 'legal.terms.s2Body'],
      ['legal.terms.s3Title', 'legal.terms.s3Body'],
      ['legal.terms.s4Title', 'legal.terms.s4Body'],
      ['legal.terms.s5Title', 'legal.terms.s5Body'],
      ['legal.terms.s6Title', 'legal.terms.s6Body'],
      ['legal.terms.s7Title', 'legal.terms.s7Body'],
      ['legal.terms.s8Title', 'legal.terms.s8Body'],
      ['legal.terms.s9Title', 'legal.terms.s9Body'],
      ['legal.terms.s10Title', 'legal.terms.s10Body'],
      ['legal.terms.s11Title', 'legal.terms.s11Body'],
      ['legal.terms.s12Title', 'legal.terms.s12Body'],
      ['legal.terms.s13Title', 'legal.terms.s13Body'],
      ['legal.terms.s14Title', 'legal.terms.s14Body'],
      ['legal.terms.s15Title', 'legal.terms.s15Body'],
      ['legal.terms.s16Title', 'legal.terms.s16Body'],
      ['legal.terms.s17Title', 'legal.terms.s17Body'],
    ],
  },
  refund: {
    title: 'pricing.legalRefund',
    intro: 'legal.refund.intro',
    sections: [
      ['legal.refund.s1Title', 'legal.refund.s1Body'],
      ['legal.refund.s2Title', 'legal.refund.s2Body'],
      ['legal.refund.s3Title', 'legal.refund.s3Body'],
      ['legal.refund.s4Title', 'legal.refund.s4Body'],
      ['legal.refund.s5Title', 'legal.refund.s5Body'],
    ],
  },
  privacy: {
    title: 'pricing.legalPrivacy',
    intro: 'legal.privacy.intro',
    sections: [
      ['legal.privacy.s1Title', 'legal.privacy.s1Body'],
      ['legal.privacy.s2Title', 'legal.privacy.s2Body'],
      ['legal.privacy.s3Title', 'legal.privacy.s3Body'],
      ['legal.privacy.s4Title', 'legal.privacy.s4Body'],
      ['legal.privacy.s5Title', 'legal.privacy.s5Body'],
      ['legal.privacy.s6Title', 'legal.privacy.s6Body'],
      ['legal.privacy.s7Title', 'legal.privacy.s7Body'],
      ['legal.privacy.s8Title', 'legal.privacy.s8Body'],
      ['legal.privacy.s9Title', 'legal.privacy.s9Body'],
      ['legal.privacy.s10Title', 'legal.privacy.s10Body'],
      ['legal.privacy.s11Title', 'legal.privacy.s11Body'],
      ['legal.privacy.s12Title', 'legal.privacy.s12Body'],
      ['legal.privacy.s13Title', 'legal.privacy.s13Body'],
    ],
  },
};

export interface LegalBlock { list: boolean; lines: string[] }

/**
 * A body's blocks: paragraphs are separated by an empty line, and a block whose
 * every line starts with "- " is a list.
 */
export function legalBlocks(body: string): LegalBlock[] {
  return body.split(/\n\s*\n/).map((block) => block.split('\n').map((line) => line.trim()).filter(Boolean))
    .filter((lines) => lines.length > 0)
    .map((lines) => lines.every((line) => line.startsWith('- '))
      ? { list: true, lines: lines.map((line) => line.slice(2)) }
      : { list: false, lines });
}

/**
 * Whether a link points at this build's own terms page, which names this
 * operator. A server that publishes its own terms elsewhere shows nothing of
 * this operator. Outside a browser it is asked for the files of the build
 * (components/StaticPages.tsx), which name cxthub.io throughout.
 */
export function ownTermsPage(link: string, origin: string = typeof location === 'undefined' ? SITE_ORIGIN : location.origin): boolean {
  if (!link) return false;
  try {
    const base = origin || 'https://origin.invalid';
    const url = new URL(link, base);
    return url.pathname === LEGAL_PATHS.terms && url.origin === new URL(base).origin;
  } catch {
    return false;
  }
}
