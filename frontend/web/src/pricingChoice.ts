// The plan a signed-out visitor chose on the pricing page, kept while they sign
// in, so that they come back to the checkout of that plan instead of the price
// list. It lives in the tab's session storage for a short while: a choice that
// was never followed (the card closed with Back, or the visitor left) must not
// send a later sign-in to a checkout nobody asked for.
import type { BillingInterval, BillingSubject, PaidTier } from './billing';

export interface PlanChoice { tier: PaidTier; interval: BillingInterval; /** To try it, not to buy it. */ trial?: true }

const KEY = 'cxtPricingChoice';
/** A sign-up may take a few minutes; a choice older than this is forgotten. */
export const CHOICE_MAX_AGE_MS = 30 * 60_000;

export type ChoiceStore = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;

/** The tab's session storage, or null where the browser refuses it (a private window, blocked site data). */
function tabStore(): ChoiceStore | null {
  try {
    return typeof sessionStorage === 'undefined' ? null : sessionStorage;
  } catch {
    return null;
  }
}

const TIERS: readonly string[] = ['basic', 'pro', 'enterprise'];
const INTERVALS: readonly string[] = ['monthly', 'annual'];

export function rememberChoice(choice: PlanChoice, now: number = Date.now(), store: ChoiceStore | null = tabStore()): void {
  try {
    store?.setItem(KEY, JSON.stringify({ ...choice, at: now }));
  } catch {
    // Without storage the visitor lands on the price list after signing in and chooses again.
  }
}

export function forgetChoice(store: ChoiceStore | null = tabStore()): void {
  try {
    store?.removeItem(KEY);
  } catch {
    // Nothing to forget.
  }
}

/** The remembered choice, if it is recent, and forgets it: it is followed once. */
export function takeChoice(now: number = Date.now(), store: ChoiceStore | null = tabStore()): PlanChoice | null {
  if (!store) return null;
  let raw: string | null = null;
  try {
    raw = store.getItem(KEY);
  } catch {
    return null;
  }
  forgetChoice(store);
  if (!raw) return null;
  try {
    const value = JSON.parse(raw) as Record<string, unknown>;
    const { tier, interval, at, trial } = value;
    if (typeof tier !== 'string' || !TIERS.includes(tier) || typeof interval !== 'string' || !INTERVALS.includes(interval)) return null;
    if (typeof at !== 'number' || now - at > CHOICE_MAX_AGE_MS || at - now > 60_000) return null;
    return { tier: tier as PaidTier, interval: interval as BillingInterval, ...(trial === true && { trial }) };
  } catch {
    return null;
  }
}

/**
 * Where a plan is bought: billing settings opens its checkout for the subject, else for the first one that can buy it, or the
 * form that starts a trial.
 */
export function checkoutPath(choice: PlanChoice, subject?: BillingSubject): string {
  return `/settings/billing?tier=${choice.tier}&interval=${choice.interval}${choice.trial ? '&trial=1' : ''}${subject ? `&for=${encodeURIComponent(subject.id)}` : ''}`;
}
