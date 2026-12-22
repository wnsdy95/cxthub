// When the collection the terms announce in advance begins: web vitals for every visitor, and, with consent, clicks,
// heatmaps and the masked screen recording. It begins on the day the current terms take effect (legal.ts), at midnight
// in Seoul, where the operator is, so a build merged and deployed before that day collects none of it until then.
import { LEGAL_EFFECTIVE_DATE, legalDayStart } from '../legal';

/** The moment the terms dated `date` (YYYY-MM-DD) take effect, in milliseconds; NaN for a date that is not one. */
export function collectionStart(date: string = LEGAL_EFFECTIVE_DATE): number {
  return legalDayStart(date);
}

/** Whether that collection has begun. An unreadable date never begins it. */
export function newCollectionStarted(now: number = Date.now(), date: string = LEGAL_EFFECTIVE_DATE): boolean {
  const start = collectionStart(date);
  return Number.isFinite(start) && now >= start;
}
