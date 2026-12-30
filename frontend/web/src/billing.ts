// Plans and prices as the pricing page shows them, and the shapes of the
// billing API. The server holds the authoritative prices (the PayPal plans it
// checks against its own catalog) and never takes an amount from this page:
// a checkout sends a subject, a tier, an interval and a quantity. Basic is
// for one repository, one seat for each person with write access to it; Pro
// is for a space (a personal space or an organization), one seat for each
// writer; Enterprise is for an enterprise account, in bundles of ten people.

import { OPERATOR, ownTermsPage } from './legal';
import type { TrialAnswers } from './trialAnswers';

export type BillingTier = 'free' | 'basic' | 'pro' | 'enterprise';
export type PaidTier = Exclude<BillingTier, 'free'>;
/** The plans that can be tried. */
export type TrialTier = Exclude<PaidTier, 'enterprise'>;
export type BillingInterval = 'monthly' | 'annual';
export type BillingStatus = 'APPROVAL_PENDING' | 'APPROVED' | 'ACTIVE' | 'SUSPENDED' | 'CANCELLED' | 'EXPIRED';

export interface PriceTier { first: number; last: number; cents: number }
export interface CyclePrice { free?: boolean; fixed_cents?: number; tiers?: PriceTier[] }
/** Each price is for one unit: a seat (Basic, Pro) or a bundle (Enterprise). */
export interface Schedule { trial?: CyclePrice | null; regular: CyclePrice }
export interface PlanTerms {
  tier: BillingTier;
  /** What the subscription quantity counts: one plan (Free), a seat for each writer (Basic, Pro), or bundles of ten people (Enterprise). */
  unit: 'plan' | 'seat' | 'bundle';
  seats_per_unit?: number;
  min_quantity: number;
  max_quantity: number;
  /** What the plan is for and what its storage is counted over: one repository (Free, Basic), the space (Pro), or the enterprise. */
  scope: 'repository' | 'space' | 'enterprise';
  /** For each unit when storage_per_unit (Pro), else for the scope (Basic: 10 GiB for the repository); 0 with storage_limited false: no limit (Enterprise). */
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
  /** How long a trial of the plan lasts; left out while trials cannot be started on this server. */
  trial_days?: number;
}
export interface BillingCatalog { promotion_until: string; promotion_active: boolean; plans: CatalogPlan[] }

/** What a subscription belongs to: a repository, a space (a personal space or an organization: a namespace), or an enterprise account. */
export interface BillingSubject { kind: 'namespace' | 'enterprise' | 'repository'; id: string }

export interface BillingSubscription {
  provider: 'paypal' | 'operator';
  subscription_id: string;
  subject: BillingSubject;
  created_by: string;
  tier: PaidTier;
  interval: BillingInterval;
  /** Seats (Basic, Pro) or bundles (Enterprise). */
  quantity: number;
  status: BillingStatus;
  current_period_end: string | null;
  promo: boolean;
  activated_at: string | null;
  /** What the next payment charges, in cents; left out when the server is not certain of it. */
  next_payment_cents?: number;
  /** The payment by which the seats or bundles should cover the subject's people. */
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
/**
 * What a repository's settings show of its storage: scope says whose limit it
 * is (the repository's own, its space's shared by the space's repositories,
 * or none); current_bytes is what counts against it, and repository_bytes
 * what the repository itself holds.
 */
export interface RepositoryStorage extends BillingStorage {
  scope: 'repository' | 'space' | 'none';
  repository_bytes: number;
  /** With scope space: the caller may read the space's storage, and current_bytes, limit_bytes and the grace are the space's (else 0). */
  space_visible: boolean;
  /** The caller manages the plan that sets the limit: the repository's (Free, Basic) or its space's Pro. */
  can_upgrade: boolean;
}
export interface EnterpriseSettingsState { open: boolean; grace_until: string | null; reason?: 'no_subscription' | 'bundles' | 'invoice_overdue' }
/** An invoice still owed, of any of an enterprise's contracts; due 30 days after it is issued. */
export interface BillingInvoiceSummary { contract: string; reference: string; amount_cents: number; issued_at: string; due_at: string; past_due: boolean; overdue: boolean }
/** The custom contract of an enterprise that pays by invoice, which the operator records. */
export interface BillingContract { reference: string; storage_bytes?: number; term_start: string }
export interface BillingSpace {
  subject: BillingSubject;
  kind: 'user' | 'organization' | 'repository' | 'enterprise';
  /** "owner/slug" for a repository. */
  slug: string;
  name: string;
  /** The space a repository belongs to. */
  parent?: BillingSubject | null;
  /** A repository the account owns in a space it does not manage. */
  elsewhere?: boolean;
  /**
   * The plan that already covers this subject from above; it buys nothing of
   * its own: pro (a repository of a space on Pro), enterprise (an
   * organization, or its repository, of an enterprise on Enterprise), operator
   * (a repository of a space with a plan the operator provisioned).
   */
  covered_by?: 'pro' | 'enterprise' | 'operator';
  /** The space's Pro is a trial until then: the repository's own plan goes on beside it, and can be bought. */
  covered_until?: string;
  /** Left out where there is nothing to try. */
  trial?: SpaceTrial;
  /** A public repository: free, with unlimited storage (fair use); it buys no Basic. */
  public?: boolean;
  entitlement: { tier: BillingTier; quantity: number; storage_bytes: number; subscription_id?: string };
  subscription: BillingSubscription | null;
  next_billing_at: string | null;
  ends_at: string | null;
  pending_approval: boolean;
  /** The account that pays no longer manages the space. */
  payer_left: boolean;
  promotion_eligible: boolean;
  storage: BillingStorage;
  /** The people with write access, counted by the server: a repository's, a space's, or across an enterprise's organizations. */
  people?: number;
  /** The seats (Basic, Pro) or bundles (Enterprise) that cover them. */
  required_quantity?: number;
  enterprise_settings?: EnterpriseSettingsState;
  /** An enterprise that pays by invoice: its current contract. */
  contract?: BillingContract;
  /** The invoices still owed, of all the enterprise's contracts. */
  invoices?: BillingInvoiceSummary[];
  /** The latest refund of an organization's own plan, ended when its enterprise's Enterprise plan began to cover it. */
  coverage_refund?: CoverageRefund | null;
}
/**
 * A trial of the plan a subject buys: this account may start one (offered), it runs or ended at ends_at, or the account
 * has used its one trial of that plan for something else.
 */
export interface SpaceTrial { state: 'offered' | 'running' | 'ended' | 'account_used'; ends_at?: string }
export interface CoverageRefund {
  subscription_id: string;
  ended_at: string;
  state: 'pending' | 'refunded' | 'none' | 'manual';
  currency?: string;
  paid_cents?: number;
  refund_cents?: number;
}
/** A plan the account pays for whose payments stopped because what it is for is deleted. */
export interface PausedPlan {
  subject: BillingSubject;
  kind: 'repository' | 'organization' | 'enterprise';
  /** Its address when it was deleted: owner/slug for a repository. */
  name: string;
  tier: PaidTier;
  interval: BillingInterval;
  quantity: number;
  /** The end of the period paid for: restored before, the plan goes on until then. */
  until: string;
  /** The payments can go on from then after a restore, if the account then has access. */
  renews: boolean;
  /** PayPal had suspended it before the deletion: a restore brings it back like that. */
  suspended_before: boolean;
}
export interface BillingOverview {
  spaces: BillingSpace[];
  /** Absent from a server that does not list them yet. */
  paused?: PausedPlan[];
  /** What this account answered when it last started a trial. */
  trial_answers?: TrialAnswers;
  promotion_until: string;
}
export interface BillingRedirect { subscription_id: string; approve_url: string }

export const GiB = 2 ** 30;
const TiB = 2 ** 40;

function schedules(monthlyCents: number, annualPercent: number): Pick<CatalogPlan, 'monthly' | 'annual' | 'monthly_promotion' | 'annual_promotion'> {
  const monthly: CyclePrice = { fixed_cents: monthlyCents };
  const annual: CyclePrice = { fixed_cents: monthlyCents * 10 };
  const firstYear: CyclePrice = { fixed_cents: Math.floor(monthlyCents * 10 * (100 - annualPercent) / 100) };
  return {
    monthly: { regular: monthly },
    annual: { regular: annual },
    monthly_promotion: { trial: { free: true }, regular: monthly },
    annual_promotion: { trial: firstYear, regular: annual },
  };
}

/** The catalog the server answers on GET /billing/plans, for when it cannot be read. */
export const DEFAULT_CATALOG: BillingCatalog = {
  promotion_until: '2026-12-31T23:59:59Z',
  promotion_active: true,
  plans: [
    { terms: { tier: 'free', unit: 'plan', min_quantity: 1, max_quantity: 1, scope: 'repository', storage_bytes: GiB, storage_limited: true, storage_per_unit: false },
      monthly: null, annual: null, monthly_promotion: null, annual_promotion: null, annual_promotion_percent: 0, available: true },
    { terms: { tier: 'basic', unit: 'seat', seats_per_unit: 1, min_quantity: 1, max_quantity: 1000, scope: 'repository', storage_bytes: 10 * GiB, storage_limited: true, storage_per_unit: false },
      ...schedules(600, 30), annual_promotion_percent: 30, available: true },
    { terms: { tier: 'pro', unit: 'seat', seats_per_unit: 1, min_quantity: 1, max_quantity: 1000, scope: 'space', storage_bytes: 10 * GiB, storage_limited: true, storage_per_unit: true },
      ...schedules(800, 30), annual_promotion_percent: 30, available: true },
    { terms: { tier: 'enterprise', unit: 'bundle', seats_per_unit: 10, min_quantity: 1, max_quantity: 100, scope: 'enterprise', storage_bytes: 0, storage_limited: false, storage_per_unit: false },
      ...schedules(19000, 40), annual_promotion_percent: 40, available: true },
  ],
};

/**
 * What Enterprise gives, in the order the pricing page lists it. ready: false
 * is shown as coming: it cannot be used on the hosted service yet, and the page claims
 * nothing that only a setting would say.
 */
export type EnterpriseFeature = 'domains' | 'sso' | 'signing' | 'approval' | 'recovery' | 'requiredSso' | 'scim' | 'mfa' | 'ipAllowlist' | 'retention' | 'auditExport';
export const ENTERPRISE_FEATURES: { key: EnterpriseFeature; ready: boolean }[] = [
  { key: 'domains', ready: true },
  { key: 'sso', ready: true },
  { key: 'signing', ready: true },
  { key: 'approval', ready: true },
  { key: 'recovery', ready: true },
  { key: 'requiredSso', ready: true },
  { key: 'scim', ready: true },
  { key: 'mfa', ready: true },
  { key: 'ipAllowlist', ready: true },
  { key: 'retention', ready: true },
  { key: 'auditExport', ready: true },
];

/** The plan above that takes the place of a subject's own. A trial above does not: it ends, and the own plan goes on. */
export const coveredFor = (space: Pick<BillingSpace, 'covered_by' | 'covered_until'>) => (space.covered_until ? undefined : space.covered_by);

/** Whether a subject's own plan is a trial now. */
export const isTrying = (space: Pick<BillingSpace, 'trial'>): boolean => space.trial?.state === 'running';

/**
 * The tier a subject buys: Basic for a repository, Pro for a personal space
 * or an organization, Enterprise for an enterprise account; none for what a
 * plan already covers from above, nor for a public repository, which is free.
 */
export function tierFor(space: Pick<BillingSpace, 'kind' | 'covered_by' | 'covered_until' | 'public'>): PaidTier | undefined {
  if (coveredFor(space) || (space.kind === 'repository' && space.public)) return undefined;
  switch (space.kind) {
    case 'repository': return 'basic';
    case 'user': case 'organization': return 'pro';
    case 'enterprise': return 'enterprise';
    default: return undefined;
  }
}

/** Whether a subject can subscribe now: it has no plan, or a trial, or it cancelled the one whose paid period still runs. */
export function canSubscribe(space: BillingSpace): boolean {
  const sub = space.subscription;
  if (!tierFor(space) || sub?.status === 'SUSPENDED') return false;
  return space.entitlement.tier === 'free' || isTrying(space) || (sub?.provider === 'paypal' && sub.status === 'CANCELLED');
}

/** The subject a tier is bought for first: the one that tries it, then one without a plan before one that cancelled its own. */
export function buyerOf(spaces: readonly BillingSpace[], tier: BillingTier): BillingSpace | undefined {
  const able = spaces.filter((space) => tierFor(space) === tier && canSubscribe(space));
  return able.find(isTrying) ?? able.find((space) => space.entitlement.tier === 'free') ?? able[0];
}

/**
 * What the list of the places a plan can be bought for says of one: it can be bought there, it is subscribed there, its
 * plan was given and ends by itself, its last payment failed, a plan above it holds it, or it is public and needs none.
 */
export type PlaceState = 'open' | 'subscribed' | 'given' | 'stopped' | 'covered' | 'public';
const PLACE_ORDER: PlaceState[] = ['open', 'subscribed', 'given', 'stopped', 'covered', 'public'];
const TIER_OF_KIND: Record<BillingSpace['kind'], BillingTier> = { repository: 'basic', user: 'pro', organization: 'pro', enterprise: 'enterprise' };

function placeState(space: BillingSpace): PlaceState {
  if (coveredFor(space)) return 'covered';
  if (space.kind === 'repository' && space.public) return 'public';
  if (canSubscribe(space)) return 'open';
  const sub = space.subscription;
  if (sub?.status === 'SUSPENDED') return 'stopped';
  return sub?.provider === 'operator' && !space.contract && sub.current_period_end ? 'given' : 'subscribed';
}

/** Every place an account manages that a tier is for, those it can be bought for first: one that tries it, then those without a plan. */
export function placesFor(spaces: readonly BillingSpace[], tier: BillingTier): { space: BillingSpace; state: PlaceState }[] {
  const rank = ({ space, state }: { space: BillingSpace; state: PlaceState }) => PLACE_ORDER.indexOf(state) * 3 + (state !== 'open' || isTrying(space) ? 0 : space.entitlement.tier === 'free' ? 1 : 2);
  return spaces.filter((space) => TIER_OF_KIND[space.kind] === tier).map((space) => ({ space, state: placeState(space) })).sort((a, b) => rank(a) - rank(b));
}

/** Where a subject's plan stands on the billing page, the one place where a plan is bought, changed and cancelled. */
export const billingAnchor = ({ subject }: Pick<BillingSpace, 'subject'>): string => `billing-space-${subject.kind}-${subject.id}`;

/** What one cycle charges for a quantity, in cents. */
export function cycleTotal(price: CyclePrice, quantity: number): number {
  if (price.free || quantity <= 0) return 0;
  if (!price.tiers?.length) return quantity * (price.fixed_cents ?? 0);
  return price.tiers.reduce((sum, t) => {
    const last = t.last === 0 || t.last > quantity ? quantity : t.last;
    return last >= t.first ? sum + (last - t.first + 1) * t.cents : sum;
  }, 0);
}

/**
 * The quantity that covers a number of people: a seat for each (Basic, Pro), or
 * bundles of ten (Enterprise); at least the plan's minimum and at most its
 * maximum; 1 for a plan without a quantity.
 */
export function quantityFor(terms: PlanTerms, people: number): number {
  if (!terms.seats_per_unit) return 1;
  return Math.min(Math.max(Math.ceil(people / terms.seats_per_unit), terms.min_quantity), terms.max_quantity);
}

/** A quantity typed into a form: a whole number, never below what is required. */
export function chosenQuantity(input: string, required: number): number {
  return Math.max(required, Math.floor(Number(input)) || required);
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

/**
 * What a subscription's next payment charges for a quantity, in cents: the server's own amount for the seats it has, and that
 * amount's price of one seat for another count. Undefined when the server gives none.
 */
export function nextPayment(space: BillingSpace, quantity = space.subscription?.quantity ?? 0): number | undefined {
  const sub = space.subscription;
  if (!sub?.next_payment_cents || !space.next_billing_at) return undefined;
  if (quantity === sub.quantity) return sub.next_payment_cents;
  return sub.next_payment_cents % sub.quantity === 0 ? (sub.next_payment_cents / sub.quantity) * quantity : undefined;
}

/**
 * Before when a plan with too few seats or bundles wants an approval. The server keeps the end of the period in which it
 * came to be short. Once that has passed, the settings of an enterprise are locked and nothing is left to wait for; seats
 * lock nothing, and are asked for before the payment that comes next.
 */
export function shortfallDue({ subscription, next_billing_at }: BillingSpace): string | null {
  const first = subscription?.shortfall_due_at;
  if (first && Date.parse(first) > Date.now()) return first;
  return first && subscription.tier === 'enterprise' ? null : next_billing_at ?? null;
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

/**
 * A size as a person reads it beside a limit in GiB: GiB from a tenth of one,
 * MiB or KiB below, with at most one decimal ("0.4 GiB", "12.5 MiB").
 */
export function usageLabel(value: number): string {
  const one = (n: number) => n.toLocaleString(undefined, { maximumFractionDigits: 1 });
  if (value >= TiB) return `${one(value / TiB)} TiB`;
  if (value >= GiB / 10) return `${one(value / GiB)} GiB`;
  if (value >= 2 ** 20) return `${one(value / 2 ** 20)} MiB`;
  if (value >= 1024) return `${one(value / 1024)} KiB`;
  return `${value.toLocaleString()} B`;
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

/**
 * Where to ask for a custom contract: the configured address; else, when this
 * build publishes the operator's own terms (and so shows who operates the
 * service, with this address, in its footer), the operator's contact address;
 * else nowhere, and the page names the enquiry without a link.
 */
export function contactLink(configured: string = CONTACT_URL, terms: string = LEGAL_LINKS.terms, origin?: string): string {
  if (configured) return configured;
  return ownTermsPage(terms, origin) ? `mailto:${OPERATOR.contact}` : '';
}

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
