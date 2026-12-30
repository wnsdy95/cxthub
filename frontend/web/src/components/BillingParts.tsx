// What the parts of the billing page share: the count of seats, the storage, and what is said when something failed.
import { ApiError, ApiTransportError } from '../api';
import { errorText, refusedByEnterprise } from '../accountText';
import {
  LEGAL_LINKS, bytesLabel, chosenQuantity, coveredFor, isPayPalApproval, isTrying, legalLinksReady, quantityFor,
  type BillingSpace, type BillingStatus, type BillingStorage, type PaidTier, type PlanTerms,
} from '../billing';
import { useT } from '../i18n';
import { CoveredByTrial, TrialStatus } from './BillingTrial';
import { Failure } from './Failure';
import { Note } from './Form';
import { useDateFormat } from './SpaceParts';

/** Basic and Pro are bought by seat, a seat for each writer; Enterprise in bundles. */
export function bySeat(tier: PaidTier): boolean { return tier === 'basic' || tier === 'pro'; }

/** Sends the browser to PayPal's approval page, and nowhere else. */
export function goToPayPal(url: string): boolean {
  if (!isPayPalApproval(url)) return false;
  window.location.assign(url);
  return true;
}

/** The seats (Basic, Pro) or bundles (Enterprise) a subject's people need, as the server counts them. */
export function requiredOf(space: BillingSpace, terms: PlanTerms): number {
  return Math.max(space.required_quantity ?? 0, quantityFor(terms, space.people ?? 0));
}

/**
 * A seat or bundle count with − and + beside it. The field between them takes the arrow keys and a typed count: what
 * is typed stays as typed while it is edited, and it never counts, nor reads after leaving the field, below what the
 * people need.
 */
export function Stepper({ tier, name, text, setText, required, max, hint }: { tier: PaidTier; name: string; text: string; setText: (value: string) => void; required: number; max: number; /** The id of the words that say what the least count is. */ hint?: string }) {
  const t = useT();
  const quantity = chosenQuantity(text, required);
  const seats = bySeat(tier);
  const label = t(seats ? 'billing.seatsFor' : 'billing.bundlesFor', { name });
  const least = quantity <= required, most = quantity >= max;
  // At the end of its range a button stays in place for the keyboard, and does nothing.
  return <div className="ds-stepper" role="group" aria-label={label}>
    <button type="button" aria-label={t(seats ? 'billing.fewerSeats' : 'billing.fewerBundles')} aria-disabled={least || undefined} onClick={() => { if (!least) setText(String(quantity - 1)); }}>{'\u2212'}</button>
    <input type="number" inputMode="numeric" min={required} max={max} step={1} value={text} aria-label={label} aria-describedby={hint}
      onChange={(event) => setText(event.target.value)} onBlur={() => setText(String(quantity))} />
    <button type="button" aria-label={t(seats ? 'billing.moreSeats' : 'billing.moreBundles')} aria-disabled={most || undefined} onClick={() => { if (!most) setText(String(quantity + 1)); }}>+</button>
  </div>;
}

const STATUS_BADGE: Partial<Record<BillingStatus, string>> = { ACTIVE: ' ds-b-ok', SUSPENDED: ' ds-b-bad', CANCELLED: ' ds-b-warn' };

/**
 * The state of a subject's plan in words: subscribed, monthly, with the launch offer. What another plan covers, or the
 * operator gave, is subscribed too: beside it stands why there is nothing to buy or to cancel. A trial is not.
 */
export function PlanStatus({ space }: { space: BillingSpace }) {
  const t = useT();
  const { date } = useDateFormat();
  const sub = space.subscription;
  const subscribed = <span className="ds-b ds-b-ok">{t('billing.status_ACTIVE')}</span>;
  if (coveredFor(space)) return space.kind === 'repository' ? null : <p className="ds-row">{subscribed}</p>;
  if (isTrying(space)) return <TrialStatus space={space} />;
  if (!sub || (space.entitlement.tier === 'free' && sub.status !== 'SUSPENDED')) return null;
  if (space.contract) return <p className="ds-row"><span className="ds-b">{t('billing.contract', { reference: space.contract.reference })}</span></p>;
  if (sub.provider === 'operator') return <p className="ds-row">{subscribed}<span className="ds-b">{t('billing.operatorGrant')}</span>{sub.current_period_end && <span className="ds-small">{t('billing.endsAt', { date: date(sub.current_period_end) })}</span>}</p>;
  return <p className="ds-row ds-small">
    <span className={`ds-b${STATUS_BADGE[sub.status] ?? ''}`}>{t(`billing.status_${sub.status}`)}</span>
    <span>{t(`billing.interval_${sub.interval}`)}</span>
    {sub.promo && <span>{t('billing.promoApplied')}</span>}
  </p>;
}

/** Why there is nothing to buy for a subject, or nothing to cancel. */
export function PlanReason({ space }: { space: BillingSpace }) {
  const t = useT();
  if (space.covered_until) return <CoveredByTrial space={space} />;
  const why = space.covered_by ? `${t(`billing.coveredBy_${space.covered_by}`)}${space.kind === 'organization' ? ` ${t('billing.coveredHow')}` : ''}`
    : space.kind === 'repository' && space.public ? t('billing.publicRepository')
      : space.entitlement.tier !== 'free' && space.subscription?.provider === 'operator' && !space.contract && !isTrying(space) ? t('billing.grantHow') : '';
  return why ? <p className="ds-meta ds-read">{why}</p> : null;
}

/** Who counts as a writer: of a repository for Basic, of a space for Pro. */
export function WritersNote({ space }: { space: BillingSpace }) {
  const t = useT();
  if (space.kind === 'enterprise') return null;
  return <details className="ds-small"><summary>{t('billing.whoCounts')}</summary><p className="ds-meta ds-read">{t(`billing.writers_${space.kind}`)}</p></details>;
}

/** What is stored, against its limit. `each`: a space without a plan has no limit of its own, but each repository has. */
export function StorageMeter({ storage, label, each }: { storage: BillingStorage; label: string; each?: boolean }) {
  const t = useT();
  const { dateTime } = useDateFormat();
  const limited = storage.limit_bytes > 0;
  const used = bytesLabel(storage.current_bytes), limit = bytesLabel(storage.limit_bytes);
  const share = limited ? Math.min(1, storage.current_bytes / storage.limit_bytes) : 0;
  return <div className="bill-storage" data-state={storage.state}>
    <p><b>{limited ? t('billing.storageValue', { used, limit }) : t(each ? 'billing.storageEach' : 'billing.storageMetering', { used })}</b></p>
    {limited && <div className="ds-meter" role="meter" aria-label={t('billing.storageOf', { name: label })} aria-valuemin={0} aria-valuemax={storage.limit_bytes}
      aria-valuenow={Math.min(storage.current_bytes, storage.limit_bytes)} aria-valuetext={t('billing.storageValue', { used, limit })}>
      <i style={{ width: `${(share * 100).toFixed(1)}%` }} />
    </div>}
    {storage.grace_until && storage.grace_limit_bytes ? <Note level="warn" word={t('billing.storage')}><p>{t('billing.grace', { date: dateTime(storage.grace_until), limit: bytesLabel(storage.grace_limit_bytes) })}</p></Note> : null}
    {storage.state === 'read_only' && <Note level="bad" word={t('billing.storage')}><p>{t('billing.readOnly')}</p></Note>}
  </div>;
}

export function LegalLinks() {
  const t = useT();
  if (!legalLinksReady()) return <p className="ds-meta">{t('billing.legalMissing')}</p>;
  return <p className="ds-row ds-small">
    <a href={LEGAL_LINKS.terms} target="_blank" rel="noopener noreferrer">{t('pricing.legalTerms')}</a>
    <a href={LEGAL_LINKS.refund} target="_blank" rel="noopener noreferrer">{t('pricing.legalRefund')}</a>
  </p>;
}

export type BillingAction = 'checkout' | 'quantity' | 'cancel' | 'confirm';

/** Whose problem it is: PayPal's, CXTHub's, or the reader's own request, which is said as anywhere else. */
export function billingFault(error: unknown): 'paypal' | 'plan' | 'exists' | 'cxthub' | 'request' {
  if (error instanceof ApiTransportError || refusedByEnterprise(error)) return 'request';
  if (!(error instanceof ApiError)) return 'cxthub';
  if (error.code === 'billing_provider_unavailable') return 'paypal';
  if (error.code === 'billing_plan_unverified') return 'plan';
  if (error.code === 'subscription_exists') return 'exists';
  return error.status >= 500 ? 'cxthub' : 'request';
}

/** A payment step that failed: whose problem it is, what stays as it was, and what to do next. */
export function BillingFailure({ error, action, retry }: { error: unknown; action: BillingAction; retry?: () => void }) {
  const t = useT();
  if (!error) return null;
  const fault = billingFault(error);
  const what = fault === 'request' ? errorText(t, error) : t(`billing.fault_${fault}`);
  return <Failure word={fault === 'paypal' ? 'PayPal' : undefined} message={`${what} ${t(`billing.after_${action}`)}`} error={error} retry={retry} />;
}

/** The address the server answered was not PayPal's, so it was not opened. */
export function RedirectRefused() {
  const t = useT();
  return <Note level="bad" word={t('common.errorWord')} role="alert"><p>{t('billing.redirectRefused')}</p></Note>;
}
