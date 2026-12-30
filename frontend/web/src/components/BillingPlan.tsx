// What an owner does with a plan: buy it, change its seats, cancel it. Each amount shown comes from the server's own
// price list; when that cannot be read, no amount is shown and nothing can be bought.
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { bytesLabel, chosenQuantity, cycleTotal, isTrying, legalLinksReady, nextPayment, planOf, scheduleFor, shortfallDue, storageOf, usd, type BillingInterval, type BillingSpace, type BillingSubject, type PaidTier, type PausedPlan } from '../billing';
import { useT } from '../i18n';
import { errorCategory, track } from '../telemetry/events';
import { BillingFailure, LegalLinks, RedirectRefused, Stepper, WritersNote, bySeat, goToPayPal, requiredOf } from './BillingParts';
import { TrialEnds } from './BillingTrial';
import { Note } from './Form';
import { promotionActive, useBillingCatalogState } from './Pricing';
import { ContactLink } from './PricingDetails';
import { Sheet } from './Sheet';
import { useDateFormat } from './SpaceParts';

const INTERVALS: BillingInterval[] = ['monthly', 'annual'];

/** "a month" or "a year", as it stands after an amount. */
function useCycleWord() {
  const t = useT();
  return (interval: BillingInterval) => t(interval === 'monthly' ? 'pricing.perMonth' : 'pricing.perYear');
}

/** Seats times the price of one, and what that makes: "6 seats × $8/mo = $48/mo". */
function useSum() {
  const t = useT();
  const cycle = useCycleWord();
  return (tier: PaidTier, interval: BillingInterval, quantity: number, one: number, all: number) => ({
    sum: t(`billing.breakdown_${tier}`, { count: quantity, quantity, price: usd(one), unit: cycle(interval) }),
    total: t('billing.total', { price: usd(all), unit: cycle(interval) }),
  });
}

/** The arithmetic of a subscription's next payment, from the amount the server gives; none without it. */
export function useNextSum() {
  const sumOf = useSum();
  return (space: BillingSpace) => {
    const sub = space.subscription, one = nextPayment(space, 1), all = nextPayment(space);
    return sub && one !== undefined && all !== undefined ? sumOf(sub.tier, sub.interval, sub.quantity, one, all) : undefined;
  };
}

/** The arithmetic of a plan that could be bought. Only from the server's own list. */
export function useArithmetic() {
  const sumOf = useSum();
  const { catalog, state } = useBillingCatalogState();
  return (tier: PaidTier, interval: BillingInterval, quantity: number): { sum: string; total: string } | undefined => {
    const plan = planOf(catalog, tier);
    const schedule = scheduleFor(plan, interval, false);
    if (state !== 'ready' || !plan.available || !schedule) return undefined;
    return sumOf(tier, interval, quantity, cycleTotal(schedule.regular, 1), cycleTotal(schedule.regular, quantity));
  };
}

/** The checkout: what is bought, what is charged today and later, and the way to PayPal. */
export function CheckoutSheet({ space, tier, first, onClose }: { space: BillingSpace; tier: PaidTier; first?: BillingInterval; onClose: () => void }) {
  const t = useT();
  const arithmetic = useArithmetic();
  const { catalog, state } = useBillingCatalogState();
  const [interval, setBillingInterval] = useState<BillingInterval>(first ?? 'monthly');
  const plan = planOf(catalog, tier);
  const required = requiredOf(space, plan.terms);
  const [text, setText] = useState(String(required));
  const quantity = chosenQuantity(text, required);
  const [refused, setRefused] = useState(false);
  const promo = space.promotion_eligible && promotionActive(catalog);
  const checkout = useMutation({
    mutationFn: () => api.billingCheckout(space.subject, tier, interval, quantity),
    onSuccess: (redirect) => {
      if (goToPayPal(redirect.approve_url)) return;
      setRefused(true);
      track('checkout_failed', { stage: 'redirect', error_category: 'refused' });
    },
    onError: (error) => track('checkout_failed', { stage: 'start', error_category: errorCategory(error) }),
  });
  const tooMany = quantity > plan.terms.max_quantity;
  const closed = state === 'unavailable' || (state === 'ready' && !plan.available);
  const ready = legalLinksReady() && state === 'ready' && plan.available && !tooMany;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!ready || checkout.isPending) return;
    setRefused(false);
    track('checkout_started', { plan: tier, billing_period: interval, subject_type: space.subject.kind === 'namespace' ? 'space' : space.subject.kind });
    checkout.mutate();
  };
  const schedule = state === 'ready' && plan.available ? scheduleFor(plan, interval, promo) : null;
  const sum = arithmetic(tier, interval, quantity);
  const included = storageOf(plan.terms, quantity);
  const seats = bySeat(tier);
  const hint = useId();
  return <Sheet title={t('billing.chooseTier', { plan: t(`pricing.name_${tier}`) })} onClose={onClose}>
    <form className="ds-form bill-checkout" onSubmit={submit}>
      <Note level="info" word="PayPal"><p>{t('billing.paypalRegion')}</p></Note>
      <p>{t(`billing.kind_${space.kind}`)}{' \u00b7 '}<code>{space.slug}</code></p>
      <fieldset className="ds-seg"><legend className="ds-vh">{t('billing.interval')}</legend>
        {INTERVALS.map((value) => <label key={value}><input type="radio" name="billing-interval" checked={interval === value} onChange={() => setBillingInterval(value)} />{t(`billing.interval_${value}`)}</label>)}
      </fieldset>
      <div className="ds-stack ds-stack-s">
        <p className="ds-name">{t(seats ? 'billing.seats' : 'billing.bundles')}</p>
        <Stepper tier={tier} name={space.name} text={text} setText={setText} required={required} max={plan.terms.max_quantity} hint={hint} />
        <p id={hint} className="ds-meta">{seats
          ? t('billing.seatsHint', { count: required, people: space.people ?? 0, required })
          : t('billing.bundlesHint', { people: space.people ?? 0, required })}</p>
        {seats && <WritersNote space={space} />}
      </div>
      <p className="ds-small">{included <= 0 ? t('billing.includesUnlimited')
        : plan.terms.storage_per_unit ? t('billing.includesSeats', { size: bytesLabel(included), each: bytesLabel(plan.terms.storage_bytes) })
          : t('billing.includes_basic', { size: bytesLabel(included) })}{tier === 'basic' && ` ${t('billing.basicPrivateOnly')}`}</p>
      {isTrying(space) && <TrialEnds space={space} />}
      <div className="bill-charged" aria-live="polite">
        {schedule && sum && !tooMany && <dl className="bill-charges">
          <div className="is-today"><dt>{t('billing.chargedToday')}</dt><dd>{usd(cycleTotal(schedule.trial ?? schedule.regular, quantity))}</dd></div>
          <div><dt>{t(`billing.chargedLater_${interval}${schedule.trial ? '_offer' : ''}`)}</dt><dd>{sum.total}</dd></div>
          <div><dt>{schedule.trial ? <span className="ds-b ds-b-ok">{t('billing.promoApplied')}</span> : null}</dt><dd className="ds-meta">{sum.sum}</dd></div>
        </dl>}
        {state === 'loading' && <p className="ds-meta">{t('billing.pricesLoading')}</p>}
        {closed && <Note level="bad" word={t('common.errorWord')}><p>{t(state === 'unavailable' ? 'billing.pricesUnavailable' : 'billing.planUnavailable')}</p></Note>}
        {tooMany && <Note level="warn" word={t(seats ? 'billing.seats' : 'billing.bundles')}><p>{t(seats ? 'billing.seatsPastPlan' : 'billing.bundlesPastPlan')} <ContactLink surface="billing" /></p></Note>}
      </div>
      <div className="ds-stack ds-stack-s">
        <p className="ds-small ds-read">{t('billing.consent')}</p>
        <LegalLinks />
      </div>
      <BillingFailure error={checkout.error} action="checkout" />
      {refused && <RedirectRefused />}
      <div className="ds-row">
        <button type="submit" className="ds-btn ds-btn-1 ds-btn-l" disabled={!ready} aria-busy={checkout.isPending || undefined}>{t(checkout.isPending ? 'billing.subscribing' : 'billing.subscribe')}</button>
        <button type="button" className="ds-btn ds-btn-l" onClick={onClose}>{t('common.cancel')}</button>
      </div>
    </form>
  </Sheet>;
}

/**
 * The seats (Basic, Pro) or bundles (Enterprise) of an active subscription. People past them are never refused: before
 * the next payment the owners are asked to approve what covers them. Only Enterprise locks anything meanwhile (its
 * settings).
 */
export function Seats({ space }: { space: BillingSpace }) {
  const t = useT();
  const { date, dateTime } = useDateFormat();
  const cycle = useCycleWord();
  const { catalog } = useBillingCatalogState();
  const sub = space.subscription!;
  const seats = bySeat(sub.tier);
  const plan = planOf(catalog, sub.tier);
  const required = requiredOf(space, plan.terms);
  const short = sub.quantity < required;
  const base = Math.max(sub.quantity, required);
  const [text, setText] = useState(String(base));
  const quantity = chosenQuantity(text, required);
  const [refused, setRefused] = useState(false);
  const hint = useId();
  const qc = useQueryClient();
  // 0 asks for exactly what the people need now.
  const change = useMutation({
    mutationFn: (n: number) => api.billingQuantity(space.subject, n),
    onSuccess: async (redirect) => {
      track('plan_changed', { plan: sub.tier, change: 'quantity_changed' });
      if (redirect.approve_url) { if (!goToPayPal(redirect.approve_url)) setRefused(true); return; }
      await qc.invalidateQueries({ queryKey: ['billing'] });
    },
  });
  const send = (n: number) => { if (change.isPending) return; setRefused(false); change.mutate(n); };
  const due = shortfallDue(space);
  const tooMany = quantity > plan.terms.max_quantity;
  /** What the next payment becomes with another count: the amounts only when the server gives one. */
  const preview = (n: number) => {
    const then = nextPayment(space, n), now = nextPayment(space);
    return then === undefined || now === undefined
      ? t('billing.previewNoAmount')
      : t('billing.preview', { price: usd(then), unit: cycle(sub.interval), now: usd(now) });
  };
  return <>
    <p id={hint}>{t(seats ? 'billing.peopleSeats' : 'billing.peopleBundles', { people: space.people ?? 0, required, quantity: sub.quantity })}</p>
    {seats && <WritersNote space={space} />}
    {short && <Note level="warn" word={t(seats ? 'billing.seats' : 'billing.bundles')} role="status">
      <p>{seats
        ? (due ? t('billing.shortfallSeats', { date: date(due), required }) : t('billing.shortfallSeatsNow', { required }))
        : (due ? t('billing.shortfall', { date: dateTime(due), required }) : t('billing.shortfallNow', { required }))}</p>
      <p>{preview(required)}</p>
      <button type="button" className="ds-btn ds-btn-1" aria-busy={change.isPending || undefined} onClick={() => send(0)}>{t(seats ? 'billing.approveSeats' : 'billing.approveBundles', { count: required })}</button>
    </Note>}
    <Stepper tier={sub.tier} name={space.name} text={text} setText={setText} required={required} max={plan.terms.max_quantity} hint={hint} />
    <div className="bill-preview" aria-live="polite">
      {tooMany ? <Note level="warn" word={t(seats ? 'billing.seats' : 'billing.bundles')}><p>{t(seats ? 'billing.seatsPastPlan' : 'billing.bundlesPastPlan')} <ContactLink surface="billing" /></p></Note>
        : quantity !== base && <>
          <p>{preview(quantity)}</p>
          <div className="ds-row">
            <button type="button" className={`ds-btn${short ? '' : ' ds-btn-1'}`} aria-busy={change.isPending || undefined} onClick={() => send(quantity)}>{t(change.isPending ? 'billing.applyingQuantity' : seats ? 'billing.applySeats' : 'billing.applyBundles')}</button>
            <button type="button" className="ds-quiet" onClick={() => setText(String(base))}>{t(seats ? 'billing.keepSeats' : 'billing.keepBundles', { count: base })}</button>
          </div>
        </>}
    </div>
    <BillingFailure error={change.error} action="quantity" />
    {refused && <RedirectRefused />}
  </>;
}

/**
 * The button that cancels a subscription, and the sheet that asks first; `children` say what follows. Cancelled, the
 * button is gone: the focus it had goes to what the plan is for, unless the reader has gone elsewhere meanwhile. That
 * holds too when only the next reading of the list says that it went through.
 */
export function CancelSubscription({ subject, tier, name, at, children }: { subject: BillingSubject; tier: PaidTier; /** The address of what the plan is for. */ name: string; /** The id of its name on the page. */ at: string; children: ReactNode }) {
  const t = useT();
  const qc = useQueryClient();
  const [asking, setAsking] = useState(false);
  const sent = useRef(false);
  const cancel = useMutation({ mutationFn: () => api.billingCancel(subject), onMutate: () => { sent.current = true; }, onSuccess: (data) => {
    qc.setQueryData(['billing'], data);
    track('plan_changed', { plan: tier, change: 'cancelled' });
  } });
  useEffect(() => () => {
    if (sent.current && (document.activeElement === document.body || !document.activeElement)) document.getElementById(at)?.focus();
  }, [at]);
  return <div className="bill-ends">
    <button type="button" className="ds-quiet" aria-busy={cancel.isPending || undefined} onClick={() => { if (!cancel.isPending) setAsking(true); }}>{t(cancel.isPending ? 'billing.cancelling' : 'billing.cancel')}<span className="ds-vh"> ({name})</span></button>
    <BillingFailure error={cancel.error} action="cancel" retry={() => void qc.invalidateQueries({ queryKey: ['billing'] }).then(() => cancel.reset())} />
    {asking && <Sheet title={t('billing.cancelTitle')} onClose={() => setAsking(false)}>
      <p><code className="ds-any">{name}</code></p>
      <dl className="bill-when">{children}</dl>
      <div className="ds-row">
        <button type="button" className="ds-btn ds-btn-l" onClick={() => { setAsking(false); cancel.mutate(); }}>{t('billing.cancel')}</button>
        <button type="button" className="ds-btn ds-btn-1 ds-btn-l" data-first onClick={() => setAsking(false)}>{t('billing.keepPlan', { plan: t(`pricing.name_${tier}`) })}</button>
      </div>
    </Sheet>}
  </div>;
}

/** Cancelling the plan of a space or repository: until when it stays and what follows. `at` is the id of its name. */
export function CancelPlan({ space, at }: { space: BillingSpace; at: string }) {
  const t = useT();
  const { date } = useDateFormat();
  const { catalog } = useBillingCatalogState();
  const sub = space.subscription!;
  const end = sub.status === 'ACTIVE' ? space.next_billing_at : null;
  const count = t(`billing.count_${bySeat(sub.tier) ? 'seats' : 'bundles'}`, { count: sub.quantity });
  const holds = space.entitlement.storage_bytes > 0 ? t('billing.cancelUntil', { count, size: bytesLabel(space.entitlement.storage_bytes) }) : t('billing.cancelUntilUnlimited', { count });
  const free = planOf(catalog, 'free').terms;
  return <CancelSubscription subject={space.subject} tier={sub.tier} name={space.slug} at={at}>
    {end && <><dt>{t('billing.cancelUntilDate', { date: date(end) })}</dt><dd>{holds} {t('billing.cancelNoCharge')}</dd></>}
    <dt>{t(end ? 'billing.cancelAfter' : 'billing.cancelNow')}</dt><dd>{t(`billing.cancelAfter_${sub.tier}`, { name: space.name, size: bytesLabel(free.storage_bytes) })}</dd>
    <dt>{t('billing.cancelAlways')}</dt><dd>{t('billing.cancelKept')}</dd>
  </CancelSubscription>;
}

/** The plans whose payments stopped because what they are for is deleted. Only the account that pays sees and cancels them. */
export function PausedPlans({ plans }: { plans: PausedPlan[] }) {
  const t = useT();
  const { dateTime } = useDateFormat();
  return <section className="bill-space" aria-labelledby="billing-paused">
    <header>
      <h2 id="billing-paused">{t('billing.pausedTitle')}</h2>
      <p className="ds-meta ds-read">{t('billing.pausedHint')}</p>
    </header>
    <ul className="bill-repos">{plans.map((plan) => {
      const id = `billing-paused-${plan.subject.kind}-${plan.subject.id}`;
      // With the hour: a restore on that day, before it, still lets the payments go on.
      const until = dateTime(plan.until);
      const open = plan.renews || plan.suspended_before;
      return <li key={id} className="bill-repo" aria-labelledby={id}>
        <p className="bill-repo-head"><code id={id} tabIndex={-1} className="ds-focus-quiet">{plan.name}</code> <b>{t(`pricing.name_${plan.tier}`)}</b></p>
        <p className="ds-row ds-small" role="status">
          <span className="ds-b ds-b-warn">{t(open ? 'billing.pausedStopped' : 'billing.pausedEnded')}</span>
          <span>{t(`billing.kind_${plan.kind}`)}</span>
          <span>{t(`billing.interval_${plan.interval}`)}</span>
        </p>
        <p className="ds-small ds-read">{t(plan.renews ? 'billing.pausedRenews' : plan.suspended_before ? 'billing.pausedBefore' : 'billing.pausedEnds', { date: until })}</p>
        {open && <CancelSubscription subject={plan.subject} tier={plan.tier} name={plan.name} at={id}>
          <dt>{t('billing.cancelNow')}</dt><dd>{t('billing.pausedCancelNow')}</dd>
          <dt>{t('billing.pausedRestored', { date: until })}</dt><dd>{t('billing.pausedRestoredThen')}</dd>
          <dt>{t('billing.pausedContent')}</dt><dd>{t('billing.pausedContentKept')}</dd>
        </CancelSubscription>}
      </li>;
    })}</ul>
  </section>;
}
