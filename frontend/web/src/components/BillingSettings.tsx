import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import {
  LEGAL_LINKS, bytesLabel, chargedQuantity, cycleTotal, isPayPalApproval, legalLinksReady, onFlatOffer, planOf, promotionSeatCap, quantityFor, seatsOf, usd,
  type BillingInterval, type BillingOverview, type BillingSpace, type PaidTier,
} from '../billing';
import { useT } from '../i18n';
import { replacePath } from '../route';
import { promotionActive, useBillingCatalog } from './Pricing';
import { ErrorText, useDateFormat } from './SpaceParts';

const PAID: PaidTier[] = ['basic', 'pro', 'unlimited'];

function isTier(value: string | null): value is PaidTier { return value === 'basic' || value === 'pro' || value === 'unlimited'; }
function isInterval(value: string | null): value is BillingInterval { return value === 'monthly' || value === 'annual'; }

/** Sends the browser to PayPal's approval page, and nowhere else. */
function goToPayPal(url: string): boolean {
  if (!isPayPalApproval(url)) return false;
  window.location.assign(url);
  return true;
}

function UsageBar({ space }: { space: BillingSpace }) {
  const t = useT();
  const limited = space.limit_bytes > 0;
  const share = limited ? Math.min(1, space.current_bytes / space.limit_bytes) : 0;
  return <li className={`billing-space ${space.state}`}>
    <div className="billing-space-head">
      <span>{space.kind === 'user' ? t('billing.personal') : t('billing.organization')} · <code>{space.slug}</code></span>
      <span>{limited ? t('billing.storageValue', { used: bytesLabel(space.current_bytes), limit: bytesLabel(space.limit_bytes) }) : t('billing.storageMetering', { used: bytesLabel(space.current_bytes) })}</span>
    </div>
    {limited && <div className="billing-bar" role="meter" aria-valuemin={0} aria-valuemax={space.limit_bytes} aria-valuenow={Math.min(space.current_bytes, space.limit_bytes)} aria-label={space.slug}>
      <span style={{ width: `${(share * 100).toFixed(1)}%` }} />
    </div>}
    {space.state === 'read_only' && <p className="warn-red">{t('billing.readOnly')}</p>}
  </li>;
}

function LegalLinks() {
  const t = useT();
  if (!legalLinksReady()) return <p className="hint">{t('billing.legalMissing')}</p>;
  return <p className="billing-legal">
    <a href={LEGAL_LINKS.terms} target="_blank" rel="noopener noreferrer">{t('pricing.legalTerms')}</a>
    {' · '}<a href={LEGAL_LINKS.refund} target="_blank" rel="noopener noreferrer">{t('pricing.legalRefund')}</a>
  </p>;
}

function Checkout({ overview }: { overview: BillingOverview }) {
  const t = useT();
  const catalog = useBillingCatalog();
  const query = new URLSearchParams(typeof location === 'undefined' ? '' : location.search);
  const [tier, setTier] = useState<PaidTier>(isTier(query.get('tier')) ? query.get('tier') as PaidTier : 'pro');
  const [interval, setBillingInterval] = useState<BillingInterval>(isInterval(query.get('interval')) ? query.get('interval') as BillingInterval : 'monthly');
  const plan = planOf(catalog, tier);
  const [chosenPeople, setPeople] = useState(() => Math.max(overview.seats.used, 1));
  const [refused, setRefused] = useState(false);
  const promotion = interval === 'monthly' ? plan.monthly_promotion : plan.annual_promotion;
  const promo = overview.promotion_eligible && promotionActive(catalog);
  // A flat first-year offer is for the people the tier includes; more are
  // added after subscribing.
  const flat = promo && !!promotion?.flat;
  const people = flat ? plan.terms.included_seats : chosenPeople;
  const quantity = quantityFor(plan.terms, people);
  const schedule = promo && promotion ? promotion : interval === 'monthly' ? plan.monthly : plan.annual;
  const unit = t(interval === 'monthly' ? 'pricing.perMonth' : 'pricing.perYear');
  const checkout = useMutation({
    mutationFn: () => api.billingCheckout(tier, interval, people),
    onSuccess: (redirect) => { if (!goToPayPal(redirect.approve_url)) setRefused(true); },
  });
  const ready = legalLinksReady() && plan.available && quantity !== undefined && (flat || seatsOf(plan.terms, quantity) >= overview.seats.used);
  const submit = (event: FormEvent) => { event.preventDefault(); if (ready) checkout.mutate(); };
  let total = '';
  if (quantity !== undefined && schedule) {
    const charged = chargedQuantity(schedule, quantity);
    const regular = usd(cycleTotal(schedule.regular, charged));
    total = !promo || !schedule.trial ? t('billing.total', { price: regular, unit })
      : interval === 'monthly' ? t('billing.totalPromoMonthly', { price: regular, unit })
        : t('billing.totalPromoAnnual', { first: usd(cycleTotal(schedule.trial, charged)), price: regular, unit });
  }
  return <section className="account-card billing-checkout" aria-labelledby="billing-choose">
    <h2 id="billing-choose">{t('billing.choose')}</h2>
    <form className="form" onSubmit={submit}>
      <fieldset className="billing-tiers">
        <legend>{t('billing.tier')}</legend>
        {PAID.map((value) => <label key={value} className={tier === value ? 'on' : undefined}>
          <input type="radio" name="tier" value={value} checked={tier === value} onChange={() => setTier(value)} />
          <span>{t(`pricing.name_${value}`)}</span>
        </label>)}
      </fieldset>
      <div className="auth-tabs" role="group" aria-label={t('billing.interval')}>
        {(['monthly', 'annual'] as const).map((value) => <button key={value} type="button" className={interval === value ? 'on' : ''} aria-pressed={interval === value} onClick={() => setBillingInterval(value)}>{t(`billing.interval_${value}`)}</button>)}
      </div>
      <label>{t('billing.people')}
        <input type="number" min={1} max={plan.terms.max_quantity * plan.terms.seats_per_unit} value={people} disabled={flat} onChange={(e) => setPeople(Math.max(1, Math.floor(Number(e.target.value) || 1)))} />
      </label>
      <p className="hint">{flat ? t('billing.flatHint', { count: plan.terms.included_seats, cap: promotionSeatCap(tier) }) : t(`billing.peopleHint_${tier}`)}</p>
      {total && <p className="billing-total"><strong>{total}</strong>{promo && <span className="pricing-badge">{t('billing.promoApplied')}</span>}</p>}
      {!plan.available && <p className="warn-red">{t('billing.planUnavailable')}</p>}
      {!flat && quantity !== undefined && seatsOf(plan.terms, quantity) < overview.seats.used && <p className="warn-red">{t('billing.seatsBelowWriters', { used: overview.seats.used })}</p>}
      {quantity === undefined && <p className="warn-red">{t('billing.seatsPastPlan', { max: plan.terms.max_quantity * plan.terms.seats_per_unit })}</p>}
      <p className="hint">{t('billing.consent')}</p>
      <LegalLinks />
      <button className="btn-primary" type="submit" disabled={!ready || checkout.isPending}>{t(checkout.isPending ? 'billing.subscribing' : 'billing.subscribe')}</button>
      <ErrorText error={checkout.error} />
      {refused && <p className="err" role="alert">{t('billing.redirectRefused')}</p>}
    </form>
  </section>;
}

function Subscription({ overview }: { overview: BillingOverview }) {
  const t = useT();
  const qc = useQueryClient();
  const { date } = useDateFormat();
  const sub = overview.subscription!;
  const catalog = useBillingCatalog();
  const plan = planOf(catalog, sub.tier);
  const flat = onFlatOffer(sub);
  const [people, setPeople] = useState(flat ? plan.terms.included_seats : seatsOf(plan.terms, sub.quantity));
  const [accepted, setAccepted] = useState(false);
  const [saved, setSaved] = useState(false);
  const [refused, setRefused] = useState(false);
  const inPromotion = !!sub.promo_ends_at && Date.parse(sub.promo_ends_at) > Date.now();
  const cap = inPromotion ? promotionSeatCap(sub.tier) : 0;
  // Adding people to a flat first-year offer moves the subscription to the
  // regular annual plan: the regular price of everyone applies from the
  // renewal, which the subscriber accepts first.
  const adding = flat && people > plan.terms.included_seats;
  const renewalQuantity = quantityFor(plan.terms, people);
  const renewalPrice = plan.annual && renewalQuantity !== undefined ? usd(cycleTotal(plan.annual.regular, renewalQuantity)) : '';
  const overCap = cap > 0 && people > cap;
  const seats = useMutation({
    mutationFn: () => api.billingSeats(people, adding && accepted),
    onSuccess: async (redirect) => {
      if (redirect.approve_url) { if (!goToPayPal(redirect.approve_url)) setRefused(true); return; }
      setSaved(true);
      await qc.invalidateQueries({ queryKey: ['billing'] });
    },
  });
  const cancel = useMutation({ mutationFn: () => api.billingCancel(), onSuccess: (data) => qc.setQueryData(['billing'], data) });
  const active = sub.status === 'ACTIVE';
  const askCancel = () => {
    const end = overview.next_billing_at;
    if (window.confirm(end ? t('billing.cancelConfirm', { date: date(end) }) : t('billing.cancelConfirmNow'))) cancel.mutate();
  };
  return <>
    {active && <section className="account-card" aria-labelledby="billing-people">
      <h2 id="billing-people">{t('billing.changeSeats')}</h2>
      <form className="form billing-seats" onSubmit={(e) => { e.preventDefault(); setSaved(false); seats.mutate(); }}>
        <label>{t('billing.people')}
          <input type="number" min={1} max={plan.terms.max_quantity * plan.terms.seats_per_unit} value={people} onChange={(e) => setPeople(Math.max(1, Math.floor(Number(e.target.value) || 1)))} />
        </label>
        <p className="hint">{t(`billing.peopleHint_${sub.tier}`)}</p>
        {cap > 0 && <p className={overCap ? 'warn-red' : 'hint'}>{t('billing.promoCap', { cap })}</p>}
        {adding && <label className="billing-consent">
          <input type="checkbox" checked={accepted} onChange={(e) => setAccepted(e.target.checked)} />
          <span>{t('billing.flatConsent', { date: overview.next_billing_at ? date(overview.next_billing_at) : '', price: renewalPrice })}</span>
        </label>}
        <button type="submit" className="ghost" disabled={seats.isPending || overCap || (adding && !accepted)}>{t(seats.isPending ? 'billing.applyingSeats' : 'billing.applySeats')}</button>
        <ErrorText error={seats.error} />
        {saved && <p role="status">{t('billing.seatsSaved')}</p>}
        {refused && <p className="err" role="alert">{t('billing.redirectRefused')}</p>}
      </form>
    </section>}
    {(active || sub.status === 'SUSPENDED') && <section className="account-card billing-cancel">
      <button type="button" className="ghost danger" disabled={cancel.isPending} onClick={askCancel}>{t(cancel.isPending ? 'billing.cancelling' : 'billing.cancel')}</button>
      <ErrorText error={cancel.error} />
    </section>}
  </>;
}

export function BillingSettings() {
  const t = useT();
  const qc = useQueryClient();
  const { date } = useDateFormat();
  const overview = useQuery({ queryKey: ['billing'], queryFn: ({ signal }) => api.billing(signal), retry: false });
  const [notice, setNotice] = useState<'confirmed' | 'cancelled' | null>(null);
  const confirm = useMutation({
    mutationFn: (id: string) => api.billingConfirm(id),
    onSuccess: (data) => { qc.setQueryData(['billing'], data); setNotice('confirmed'); },
  });
  // PayPal sends the browser back with the subscription it approved; the
  // server reads it from PayPal before anything changes. A development
  // StrictMode effect runs twice; confirming is the same either way, and the
  // ref keeps it to one request.
  const handled = useRef(false);
  useEffect(() => {
    if (handled.current) return;
    handled.current = true;
    const query = new URLSearchParams(location.search);
    const id = query.get('subscription_id');
    const back = query.get('paypal');
    if (id) confirm.mutate(id);
    else if (back === 'cancel') setNotice('cancelled');
    if (id || back) replacePath('/settings/billing');
  }, [confirm]);

  if (overview.isPending) return <p aria-live="polite">{t('billing.loading')}</p>;
  if (overview.isError) {
    const unavailable = overview.error instanceof ApiError && overview.error.code === 'billing_unavailable';
    return <div className="empty-box">{unavailable ? <p>{t('billing.unavailable')}</p> : <ErrorText error={overview.error} />}
      {!unavailable && <button type="button" onClick={() => void overview.refetch()}>{t('billing.retry')}</button>}</div>;
  }
  const data = overview.data;
  const sub = data.subscription;
  const tier = data.entitlement.tier;
  const entitled = tier !== 'free';
  return <div className="account-settings billing-settings">
    {confirm.isPending && <p role="status">{t('billing.confirming')}</p>}
    <ErrorText error={confirm.error} />
    {notice === 'confirmed' && <p role="status" className="billing-notice">{t('billing.confirmed')}</p>}
    {notice === 'cancelled' && <p role="status" className="billing-notice">{t('billing.returnCancelled')}</p>}
    <section className="account-card" aria-labelledby="billing-current">
      <div className="account-card-toolbar">
        <div>
          <h2 id="billing-current">{t('billing.current')}: {t(`pricing.name_${tier}`)}</h2>
          {sub && <p className="hint">{t(`billing.status_${sub.status}`)} · {t(`billing.interval_${sub.interval}`)}{sub.promo ? ` · ${t('billing.promoApplied')}` : ''}</p>}
          {data.next_billing_at && <p>{t('billing.nextBilling', { date: date(data.next_billing_at) })}</p>}
          {data.ends_at && <p>{t('billing.endsAt', { date: date(data.ends_at) })}</p>}
          {data.pending_approval && <p className="hint">{t('billing.pending')}</p>}
        </div>
      </div>
      <dl className="storage-totals">
        <div><dt>{t('billing.seats')}</dt><dd>{data.seats.unlimited ? t('billing.seatsUnlimited', { used: data.seats.used }) : t('billing.seatsValue', { used: data.seats.used, limit: data.seats.limit })}</dd></div>
      </dl>
      {!data.seats.unlimited && data.seats.used > data.seats.limit && <p className="warn-red">{t('billing.seatsOver')}</p>}
    </section>
    <section className="account-card" aria-labelledby="billing-storage">
      <h2 id="billing-storage">{t('billing.storage')}</h2>
      <ul className="billing-spaces">{data.spaces.map((space) => <UsageBar key={space.namespace_id} space={space} />)}</ul>
    </section>
    {sub && (entitled || sub.status === 'SUSPENDED') && <Subscription overview={data} />}
    {sub?.status !== 'SUSPENDED' && (!entitled || sub?.status === 'CANCELLED') && <Checkout overview={data} />}
  </div>;
}
