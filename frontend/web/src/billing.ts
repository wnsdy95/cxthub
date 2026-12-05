// Plans and prices as the pricing page shows them, and the shapes of the
// billing API. The server holds the authoritative prices (the PayPal plans it
// checks against its own catalog) and never takes an amount from this page:
// a checkout sends a subject, a tier, an interval and, for Enterprise,
// bundles. Each plan is for one unit: Basic for a repository, Pro for an
// organization, Enterprise for an enterprise account.

export type BillingTier = 'free' | 'basic' | 'pro' | 'enterprise';
export type PaidTier = Exclude<BillingTier, 'free'>;
export type BillingInterval = 'monthly' | 'annual';
export type BillingStatus = 'APPROVAL_PENDING' | 'APPROVED' | 'ACTIVE' | 'SUSPENDED' | 'CANCELLED' | 'EXPIRED';

export interface PriceTier { first: number; last: number; cents: number }
export interface CyclePrice { free?: boolean; fixed_cents?: number; tiers?: PriceTier[] }
/** flat: a plan without a quantity (Basic, Pro). */
export interface Schedule { trial?: CyclePrice | null; regular: CyclePrice; flat?: boolean }
export interface PlanTerms {
  tier: BillingTier;
  /** What the subscription quantity counts: one plan, or bundles of ten people (Enterprise). */
  unit: 'plan' | 'bundle';
  seats_per_unit?: number;
  min_quantity: number;
  max_quantity: number;
  /** What the plan is for and what its storage is counted over. */
  scope: 'repository' | 'organization' | 'enterprise';
  /** 0 with storage_limited false: no limit (Enterprise). */
  storage_bytes: number;
  storage_limited: boolean;
  storage_per_unit: boolean;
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

/** What a subscription belongs to: a repository, an organization (namespace), or an enterprise account. */
export interface BillingSubject { kind: 'namespace' | 'enterprise' | 'repository'; id: string }

export interface BillingSubscription {
  provider: 'paypal' | 'operator';
  subscription_id: string;
  subject: BillingSubject;
  created_by: string;
  tier: PaidTier;
  interval: BillingInterval;
  quantity: number;
  status: BillingStatus;
  current_period_end: string | null;
  promo: boolean;
  activated_at: string | null;
  /** Enterprise: the payment by which the bundles should cover its people. */
  shortfall_due_at: string | null;
  created_at: string;
  updated_at: string;
}
export interface BillingStorage {
  plan: string;
  current_bytes: number;
  limit_bytes: number;
  state: 'metering' | 'active' | 'warning' | 'overage' | 'grace' | 'read_only';
  /** While a grace lets the subject hold more than its plan: until when, and how much in all. */
  grace_until?: string | null;
  grace_limit_bytes?: number;
}
export interface EnterpriseSettingsState { open: boolean; grace_until: string | null; reason?: 'no_subscription' | 'bundles' }
export interface BillingSpace {
  subject: BillingSubject;
  kind: 'user' | 'organization' | 'repository' | 'enterprise';
  /** "owner/slug" for a repository. */
  slug: string;
  name: string;
  /** The space a repository belongs to. */
  parent?: BillingSubject | null;
  /** A repository the account owns through its own membership in a space it does not manage. */
  elsewhere?: boolean;
  /** The plan that already covers this subject from above; it buys nothing of its own. */
  covered_by?: 'pro' | 'enterprise';
  entitlement: { tier: BillingTier; quantity: number; storage_bytes: number; subscription_id?: string };
  subscription: BillingSubscription | null;
  next_billing_at: string | null;
  ends_at: string | null;
  pending_approval: boolean;
  /** The account that pays no longer manages the space. */
  payer_left: boolean;
  promotion_eligible: boolean;
  storage: BillingStorage;
  people?: number;
  required_bundles?: number;
  enterprise_settings?: EnterpriseSettingsState;
  /** The latest refund of an organization's own plan, ended when its enterprise's Enterprise plan began to cover it. */
  coverage_refund?: CoverageRefund | null;
}
export interface CoverageRefund {
  subscription_id: string;
  ended_at: string;
  state: 'pending' | 'refunded' | 'none' | 'manual';
  currency?: string;
  paid_cents?: number;
  refund_cents?: number;
}
export interface BillingOverview { spaces: BillingSpace[]; promotion_until: string }
export interface BillingRedirect { subscription_id: string; approve_url: string }

export const GiB = 2 ** 30;
const TiB = 2 ** 40;

function schedules(monthlyCents: number, annualPercent: number, flat: boolean): Pick<CatalogPlan, 'monthly' | 'annual' | 'monthly_promotion' | 'annual_promotion'> {
  const monthly: CyclePrice = { fixed_cents: monthlyCents };
  const annual: CyclePrice = { fixed_cents: monthlyCents * 10 };
  const firstYear: CyclePrice = { fixed_cents: Math.floor(monthlyCents * 10 * (100 - annualPercent) / 100) };
  const mark = flat ? { flat: true } : {};
  return {
    monthly: { regular: monthly, ...mark },
    annual: { regular: annual, ...mark },
    monthly_promotion: { trial: { free: true }, regular: monthly, ...mark },
    annual_promotion: { trial: firstYear, regular: annual, ...mark },
  };
}

/** The catalog the server answers on GET /billing/plans, for when it cannot be read. */
export const DEFAULT_CATALOG: BillingCatalog = {
  promotion_until: '2026-12-31T23:59:59Z',
  promotion_active: true,
  plans: [
    { terms: { tier: 'free', unit: 'plan', min_quantity: 1, max_quantity: 1, scope: 'repository', storage_bytes: GiB, storage_limited: true, storage_per_unit: false },
      monthly: null, annual: null, monthly_promotion: null, annual_promotion: null, annual_promotion_percent: 0, available: true },
    { terms: { tier: 'basic', unit: 'plan', min_quantity: 1, max_quantity: 1, scope: 'repository', storage_bytes: 10 * GiB, storage_limited: true, storage_per_unit: false },
      ...schedules(1200, 30, true), annual_promotion_percent: 30, available: true },
    { terms: { tier: 'pro', unit: 'plan', min_quantity: 1, max_quantity: 1, scope: 'organization', storage_bytes: 100 * GiB, storage_limited: true, storage_per_unit: false },
      ...schedules(2400, 40, true), annual_promotion_percent: 40, available: true },
    { terms: { tier: 'enterprise', unit: 'bundle', seats_per_unit: 10, min_quantity: 1, max_quantity: 100, scope: 'enterprise', storage_bytes: 0, storage_limited: false, storage_per_unit: false },
      ...schedules(19000, 40, false), annual_promotion_percent: 40, available: true },
  ],
};

/**
 * What Enterprise gives, in the order the pricing page lists it. ready: false
 * is shown as coming: the server does not enforce it yet, and the page claims
 * nothing that only a setting would say.
 */
export type EnterpriseFeature = 'domains' | 'sso' | 'signing' | 'approval' | 'recovery' | 'requiredSso' | 'scim' | 'policy' | 'retention' | 'auditExport';
export const ENTERPRISE_FEATURES: { key: EnterpriseFeature; ready: boolean }[] = [
  { key: 'domains', ready: true },
  { key: 'sso', ready: true },
  { key: 'signing', ready: true },
  { key: 'approval', ready: true },
  { key: 'recovery', ready: true },
  { key: 'requiredSso', ready: false },
  { key: 'scim', ready: false },
  { key: 'policy', ready: false },
  { key: 'retention', ready: false },
  { key: 'auditExport', ready: false },
];

/**
 * The tier a space buys: Basic for a repository, Pro for an organization,
 * Enterprise for an enterprise account; none for a personal space, or for
 * what a plan already covers from above.
 */
export function tierFor(space: Pick<BillingSpace, 'kind' | 'covered_by'>): PaidTier | undefined {
  if (space.covered_by) return undefined;
  switch (space.kind) {
    case 'repository': return 'basic';
    case 'organization': return 'pro';
    case 'enterprise': return 'enterprise';
    default: return undefined;
  }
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

/** The bundles that cover a number of people (Enterprise), at least one; 1 for a plan without a quantity. */
export function bundlesFor(terms: PlanTerms, people: number): number {
  if (!terms.seats_per_unit) return 1;
  return Math.min(Math.max(Math.ceil(people / terms.seats_per_unit), terms.min_quantity), terms.max_quantity);
}

/** What a quantity includes; 0 for no limit. */
export function storageOf(terms: PlanTerms, quantity: number): number {
  if (!terms.storage_limited) return 0;
  return terms.storage_per_unit ? quantity * terms.storage_bytes : terms.storage_bytes;
}

export function planOf(catalog: BillingCatalog, tier: BillingTier): CatalogPlan {
  return catalog.plans.find((p) => p.terms.tier === tier) ?? DEFAULT_CATALOG.plans.find((p) => p.terms.tier === tier)!;
}

/** The schedule a checkout gets: the promotion one when the space has it and it runs. */
export function scheduleFor(plan: CatalogPlan, interval: BillingInterval, promo: boolean): Schedule | null {
  if (promo) return interval === 'monthly' ? plan.monthly_promotion : plan.annual_promotion;
  return interval === 'monthly' ? plan.monthly : plan.annual;
}

/** The price of one person on a bundle, in cents (Enterprise: $190 for ten is $19). */
export function perPerson(plan: CatalogPlan, interval: BillingInterval): number {
  const schedule = interval === 'monthly' ? plan.monthly : plan.annual;
  const each = plan.terms.seats_per_unit ?? 1;
  return schedule ? Math.round(cycleTotal(schedule.regular, 1) / each) : 0;
}

export function usd(cents: number): string {
  return cents % 100 === 0 ? `$${(cents / 100).toLocaleString('en-US')}` : `$${(cents / 100).toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
}

export function bytesLabel(value: number): string {
  if (value >= TiB) return `${(value / TiB).toLocaleString(undefined, { maximumFractionDigits: 1 })} TiB`;
  return `${(value / GiB).toLocaleString(undefined, { maximumFractionDigits: 1 })} GiB`;
}

/**
 * Where the terms of service, the refund and automatic renewal policy, and
 * the custom contract enquiry are published. Checkout is offered only when
 * the first two are set (VITE_BILLING_TERMS_URL and VITE_BILLING_REFUND_URL
 * at build time); the enquiry is a link once VITE_BILLING_CONTACT_URL is set.
 */
const buildEnv: Record<string, string | undefined> = (import.meta as { env?: Record<string, string | undefined> }).env ?? {};
export const LEGAL_LINKS = {
  terms: buildEnv.VITE_BILLING_TERMS_URL?.trim() || '',
  refund: buildEnv.VITE_BILLING_REFUND_URL?.trim() || '',
};
export const CONTACT_URL = safeLink(buildEnv.VITE_BILLING_CONTACT_URL);

function safeLink(value: string | undefined): string {
  const v = value?.trim() ?? '';
  return /^(https:\/\/|mailto:)/.test(v) ? v : '';
}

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

export function sameSubject(a: BillingSubject, b: BillingSubject): boolean { return a.kind === b.kind && a.id === b.id; }
