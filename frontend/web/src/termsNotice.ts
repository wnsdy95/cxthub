// The announcement of a change of the terms to people who are signed in (terms, art. 3): from the day it is published
// until a month after the change takes effect, or until the reader closes it. The browser keeps that it was closed.
import type { MsgKey } from './i18n';
import { DELETION_EFFECTIVE_DATE, TRIAL_EFFECTIVE_DATE, legalDayStart, ownTermsPage } from './legal';

const KEY = 'cxt.termsNotice';
const MONTH = 31 * 24 * 60 * 60 * 1000;

/**
 * The changes that are announced, the newest first. `id` is what closing the notice is remembered by: the day of the change and
 * the edition of the text. A text that says more gets a new edition, so that those who closed the one before see it once more.
 */
const CHANGES = [
  { id: `${TRIAL_EFFECTIVE_DATE}/2`, day: TRIAL_EFFECTIVE_DATE, title: 'legal.trialNoticeTitle', body: 'legal.trialNoticeBody' },
  { id: `${DELETION_EFFECTIVE_DATE}/2`, day: DELETION_EFFECTIVE_DATE, title: 'legal.noticeTitle', body: 'legal.noticeBody' },
] as const satisfies readonly { id: string; day: string; title: MsgKey; body: MsgKey }[];
export const TERMS_NOTICE = CHANGES[0].id;

/**
 * The changes to announce, the newest first: those after the one that was `closed`. Only a build that publishes this operator's
 * own terms has something to announce.
 */
export function termsChanges(terms: string, closed: string | null, now: number = Date.now(), origin?: string): readonly (typeof CHANGES)[number][] {
  if (!ownTermsPage(terms, origin)) return [];
  const known = CHANGES.findIndex(({ id }) => id === closed);
  return CHANGES.filter(({ day }, at) => (known < 0 || at < known) && now < legalDayStart(day) + MONTH);
}

export function closedTermsNotice(): string | null {
  try { return localStorage.getItem(KEY); } catch { return null; }
}

export function closeTermsNotice(): void {
  try { localStorage.setItem(KEY, TERMS_NOTICE); } catch { /* it comes back with the next page load */ }
}
