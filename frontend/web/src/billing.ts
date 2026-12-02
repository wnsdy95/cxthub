// Plans and prices as the pricing page shows them, and the shapes of the
// billing API. The server holds the authoritative prices (the PayPal plans it
// checks against its own catalog) and never takes an amount from this page:
// a checkout sends a tier, an interval and a number of people.

export type BillingTier = 'free' | 'basic' | 'pro' | 'unlimited';
export type PaidTier = Exclude<BillingTier, 'free'>;
export type BillingInterval = 'monthly' | 'annual';
export type BillingStatus = 'APPROVAL_PENDING' | 'APPROVED' | 'ACTIVE' | 'SUSPENDED' | 'CANCELLED' | 'EXPIRED';

export interface PriceTier { first: number; last: number; cents: number }
export interface CyclePrice { free?: boolean; fixed_cents?: number; tiers?: PriceTier[] }
/** flat: no quantity; the prices are for the people the tier includes (the Basic and Pro first-year offers). */
export interface Schedule { trial?: CyclePrice | null; regular: CyclePrice; flat?: boolean }
export interface PlanTerms {
  tier: BillingTier;
  unit: 'seat' | 'bundle';
  seats_per_unit: number;
  included_seats: number;
  min_quantity: number;
  max_quantity: number;
  storage_bytes: number;
  storage_per_unit: boolean;
  /** Any number of people may have write access (Free). */
  unlimited_seats?: boolean;
}
export interface CatalogPlan {
  terms: PlanTerms;
  monthly: Schedule | null;
  annual: Schedule | null;
  monthly_promotion: Schedule | null;
  annual_promotion: Schedule | null;
  annual_promotion_percent: number;
  available: boolean;
}
export interface BillingCatalog { promotion_until: string; promotion_active: boolean; plans: CatalogPlan[] }

export interface BillingSubscription {
  provider: 'paypal';
  subscription_id: string;
  tier: PaidTier;
  interval: BillingInterval;
  quantity: number;
  status: BillingStatus;
  current_period_end: string | null;
  promo: boolean;
  activated_at: string | null;
  /** First renewal of a subscription activated on a promotion plan. */
  promo_ends_at: string | null;
  created_at: string;
  updated_at: string;
}
export interface BillingSpace {
  namespace_id: string;
  slug: string;
  kind: 'user' | 'organization';
  plan: string;
  current_bytes: number;
  limit_bytes: number;
  state: 'metering' | 'active' | 'warning' | 'overage' | 'grace' | 'read_only';
}
export interface BillingOverview {
  entitlement: { tier: BillingTier; quantity: number; seats: number; unlimited_seats?: boolean; storage_bytes: number; subscription_id?: string };
  subscription: BillingSubscription | null;
  next_billing_at: string | null;
  ends_at: string | null;
  pending_approval: boolean;
  seats: { used: number; limit: number; unlimited?: boolean };
  spaces: BillingSpace[];
  promotion_eligible: boolean;
  promotion_until: string;
}
export interface BillingRedirect { subscription_id: string; approve_url: string }

const GiB = 2 ** 30;
const TiB = 2 ** 40;

function schedules(monthly: CyclePrice, annualPercent: number, flatSeats = 0): Pick<CatalogPlan, 'monthly' | 'annual' | 'monthly_promotion' | 'annual_promotion'> {
  const scale = (p: CyclePrice, n: number, d: number): CyclePrice => ({
    ...(p.fixed_cents ? { fixed_cents: Math.floor(p.fixed_cents * n / d) } : {}),
    ...(p.tiers ? { tiers: p.tiers.map((t) => ({ ...t, cents: Math.floor(t.cents * n / d) })) } : {}),
  });
  const annual = scale(monthly, 10, 1);
  // A flat first-year offer: one fixed price for the included people, as
  // PayPal takes no tiered price in a trial cycle.
  const flat: CyclePrice = { fixed_cents: cycleTotal(annual, flatSeats) };
  return {
    monthly: { regular: monthly },
    annual: { regular: annual },
    monthly_promotion: { trial: { free: true }, regular: monthly },
    annual_promotion: flatSeats > 0
      ? { trial: scale(flat, 100 - annualPercent, 100), regular: flat, flat: true }
      : { trial: scale(annual, 100 - annualPercent, 100), regular: annual },
  };
}

/** The catalog the server answers on GET /billing/plans, for when it cannot be read. */
export const DEFAULT_CATALOG: BillingCatalog = {
  promotion_until: '2026-12-31T23:59:59Z',
  promotion_active: true,
  plans: [
    { terms: { tier: 'free', unit: 'seat', seats_per_unit: 1, included_seats: 0, min_quantity: 1, max_quantity: 1, storage_bytes: GiB, storage_per_unit: false, unlimited_seats: true },
      monthly: null, annual: null, monthly_promotion: null, annual_promotion: null, annual_promotion_percent: 0, available: true },
    { terms: { tier: 'basic', unit: 'seat', seats_per_unit: 1, included_seats: 1, min_quantity: 1, max_quantity: 5, storage_bytes: 10 * GiB, storage_per_unit: false },
      ...schedules({ tiers: [{ first: 1, last: 1, cents: 1200 }, { first: 2, last: 5, cents: 800 }] }, 30, 1), annual_promotion_percent: 30, available: true },
    { terms: { tier: 'pro', unit: 'seat', seats_per_unit: 1, included_seats: 3, min_quantity: 3, max_quantity: 1000, storage_bytes: 100 * GiB, storage_per_unit: false },
      ...schedules({ tiers: [{ first: 1, last: 3, cents: 800 }, { first: 4, last: 0, cents: 1200 }] }, 40, 3), annual_promotion_percent: 40, available: true },
    { terms: { tier: 'unlimited', unit: 'bundle', seats_per_unit: 10, included_seats: 10, min_quantity: 1, max_quantity: 100, storage_bytes: TiB, storage_per_unit: true },
      ...schedules({ fixed_cents: 9700 }, 40), annual_promotion_percent: 40, available: true },
  ],
};

/** The quantity a schedule charges: 1 on a flat plan, else the quantity. */
export function chargedQuantity(schedule: Schedule | null | undefined, quantity: number): number { return schedule?.flat ? 1 : quantity; }

/** The most people a tier covers while a promotion period runs; 0 when only the tier's maximum applies. */
export function promotionSeatCap(tier: BillingTier): number { return tier === 'basic' ? 5 : tier === 'pro' ? 10 : 0; }

/** Whether a subscription is on a flat first-year offer. */
export function onFlatOffer(sub: Pick<BillingSubscription, 'tier' | 'interval' | 'promo'>): boolean {
  return sub.promo && sub.interval === 'annual' && (sub.tier === 'basic' || sub.tier === 'pro');
}

/** What one cycle charges for a quantity, in cents. */
export function cycleTotal(price: CyclePrice, quantity: number): number {
  if (price.free || quantity <= 0) return 0;
  if (!price.tiers?.length) return quantity * (price.fixed_cents ?? 0);
  return price.tiers.reduce((sum, t) => {
    const last = t.last === 0 || t.last > quantity ? quantity : t.last;
    return last >= t.first ? sum + (last - t.first + 1) * t.cents : sum;
  }, 0);
}

/** The quantity a number of people buys, or undefined past the plan's maximum. */
export function quantityFor(terms: PlanTerms, people: number): number | undefined {
  const q = Math.max(Math.ceil(Math.max(people, 1) / terms.seats_per_unit), terms.min_quantity);
  return q > terms.max_quantity ? undefined : q;
}

export function seatsOf(terms: PlanTerms, quantity: number): number { return quantity * terms.seats_per_unit; }

export function storageOf(terms: PlanTerms, quantity: number): number {
  return terms.storage_per_unit ? quantity * terms.storage_bytes : terms.storage_bytes;
}

export function planOf(catalog: BillingCatalog, tier: BillingTier): CatalogPlan {
  return catalog.plans.find((p) => p.terms.tier === tier) ?? DEFAULT_CATALOG.plans.find((p) => p.terms.tier === tier)!;
}

/** The regular price of a plan for a number of people per interval, in cents; undefined when the plan cannot cover them. */
export function regularCost(plan: CatalogPlan, interval: BillingInterval, people: number): number | undefined {
  if (plan.terms.tier === 'free') return plan.terms.unlimited_seats || people <= plan.terms.included_seats ? 0 : undefined;
  const q = quantityFor(plan.terms, people);
  const schedule = interval === 'monthly' ? plan.monthly : plan.annual;
  return q === undefined || !schedule ? undefined : cycleTotal(schedule.regular, q);
}

/** The cheapest paid tier for a number of people, by regular monthly price. Free costs nothing at any size; what sets it apart is its storage. */
export function cheapestTier(catalog: BillingCatalog, people: number): BillingTier | undefined {
  let best: { tier: BillingTier; cents: number } | undefined;
  for (const plan of catalog.plans) {
    if (plan.terms.tier === 'free') continue;
    const cents = regularCost(plan, 'monthly', people);
    if (cents !== undefined && (!best || cents < best.cents)) best = { tier: plan.terms.tier, cents };
  }
  return best?.tier;
}

export function usd(cents: number): string {
  return cents % 100 === 0 ? `$${(cents / 100).toLocaleString('en-US')}` : `$${(cents / 100).toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
}

export function bytesLabel(value: number): string {
  if (value >= TiB) return `${(value / TiB).toLocaleString(undefined, { maximumFractionDigits: 1 })} TiB`;
  return `${(value / GiB).toLocaleString(undefined, { maximumFractionDigits: 1 })} GiB`;
}

/**
 * Where the terms of service and the refund and automatic renewal policy are
 * published. Checkout is offered only when both are set (VITE_BILLING_TERMS_URL
 * and VITE_BILLING_REFUND_URL at build time).
 */
const buildEnv: Record<string, string | undefined> = (import.meta as { env?: Record<string, string | undefined> }).env ?? {};
export const LEGAL_LINKS = {
  terms: buildEnv.VITE_BILLING_TERMS_URL?.trim() || '',
  refund: buildEnv.VITE_BILLING_REFUND_URL?.trim() || '',
};

export function legalLinksReady(links: { terms: string; refund: string } = LEGAL_LINKS): boolean {
  return links.terms !== '' && links.refund !== '';
}

/** Only PayPal's own approval pages are followed. */
export function isPayPalApproval(url: string): boolean {
  try {
    const u = new URL(url);
    return u.protocol === 'https:' && (u.hostname === 'www.paypal.com' || u.hostname === 'www.sandbox.paypal.com');
  } catch { return false; }
}
