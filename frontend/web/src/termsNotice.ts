// The announcement of a change of the terms to people who are signed in (terms, art. 3): from the day it is published
// until a month after the change takes effect, or until the reader closes it. The browser keeps that it was closed.
import { DELETION_EFFECTIVE_DATE, legalDayStart, ownTermsPage } from './legal';

const KEY = 'cxt.termsNotice';
/**
 * What closing it is remembered by: the day of the change and the edition of the text. A text that says more gets a new
 * edition, so that those who closed the one before see it once more.
 */
export const TERMS_NOTICE = `${DELETION_EFFECTIVE_DATE}/2`;
const MONTH = 31 * 24 * 60 * 60 * 1000;

/** Whether the change is announced. Only a build that publishes this operator's own terms has something to announce. */
export function termsNoticeShown(terms: string, closed: string | null, now: number = Date.now(), origin?: string): boolean {
  return ownTermsPage(terms, origin) && closed !== TERMS_NOTICE && now < legalDayStart(DELETION_EFFECTIVE_DATE) + MONTH;
}

export function closedTermsNotice(): string | null {
  try { return localStorage.getItem(KEY); } catch { return null; }
}

export function closeTermsNotice(): void {
  try { localStorage.setItem(KEY, TERMS_NOTICE); } catch { /* it comes back with the next page load */ }
}
