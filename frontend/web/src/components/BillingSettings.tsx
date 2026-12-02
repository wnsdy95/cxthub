import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import {
  LEGAL_LINKS, bundlesFor, bytesLabel, cycleTotal, isPayPalApproval, legalLinksReady, planOf, scheduleFor, storageOf, tiersFor, usd,
  type BillingInterval, type BillingSpace, type BillingStorage, type PaidTier,
} from '../billing';
import { useT } from '../i18n';
import { accountCreationPath, replacePath } from '../route';
import { AppLink } from './AppLink';
import { ContactLink, promotionActive, useBillingCatalog } from './Pricing';
import { ErrorText, useDateFormat } from './SpaceParts';

function isTier(value: string | null): value is PaidTier { return value === 'basic' || value === 'pro' || value === 'enterprise'; }
function isInterval(value: string | null): value is BillingInterval { return value === 'monthly' || value === 'annual'; }

/** Sends the browser to PayPal's approval page, and nowhere else. */
function goToPayPal(url: string): boolean {
  if (!isPayPalApproval(url)) return false;
  window.location.assign(url);
  return true;
}

function StorageBar({ storage, label }: { storage: BillingStorage; label: string }) {
  const t = useT();
  const limited = storage.limit_bytes > 0;
  const share = limited ? Math.min(1, storage.current_bytes / storage.limit_bytes) : 0;
  return <div className={`billing-space ${storage.state}`}>
    <div className="billing-space-head">
      <span>{t('billing.storage')}</span>
      <span>{limited ? t('billing.storageValue', { used: bytesLabel(storage.current_bytes), limit: bytesLabel(storage.limit_bytes) }) : t('billing.storageMetering', { used: bytesLabel(storage.current_bytes) })}</span>
    </div>
    {limited && <div className="billing-bar" role="meter" aria-valuemin={0} aria-valuemax={storage.limit_bytes} aria-valuenow={Math.min(storage.current_bytes, storage.limit_bytes)} aria-label={label}>
      <span style={{ width: `${(share * 100).toFixed(1)}%` }} />
    </div>}
    {storage.state === 'read_only' && <p className="warn-red">{t('billing.readOnly')}</p>}
  </div>;
}

function LegalLinks() {
  const t = useT();
  if (!legalLinksReady()) return <p className="hint">{t('billing.legalMissing')}</p>;
  return <p className="billing-legal">
    <a href={LEGAL_LINKS.terms} target="_blank" rel="noopener noreferrer">{t('pricing.legalTerms')}</a>
    {' · '}<a href={LEGAL_LINKS.refund} target="_blank" rel="noopener noreferrer">{t('pricing.legalRefund')}</a>
  </p>;
}

function Checkout({ space, preset }: { space: BillingSpace; preset: { tier?: PaidTier; interval?: BillingInterval } }) {
  const t = useT();
  const catalog = useBillingCatalog();
  const tiers = tiersFor(space.subject);
  const [tier, setTier] = useState<PaidTier>(preset.tier && tiers.includes(preset.tier) ? preset.tier : tiers[tiers.length - 1]);
  const [interval, setBillingInterval] = useState<BillingInterval>(preset.interval ?? 'monthly');
  const plan = planOf(catalog, tier);
  const enterprise = tier === 'enterprise';
  const required = enterprise ? space.required_bundles ?? bundlesFor(plan.terms, space.people ?? 0) : 1;
  const [bundles, setBundles] = useState(required);
  const quantity = enterprise ? Math.max(bundles, required) : 1;
  const [refused, setRefused] = useState(false);
  const promo = space.promotion_eligible && promotionActive(catalog);
  const schedule = scheduleFor(plan, interval, promo);
  const unit = t(interval === 'monthly' ? 'pricing.perMonth' : 'pricing.perYear');
  const checkout = useMutation({
    mutationFn: () => api.billingCheckout(space.subject, tier, interval, enterprise ? quantity : 0),
    onSuccess: (redirect) => { if (!goToPayPal(redirect.approve_url)) setRefused(true); },
  });
  const ready = legalLinksReady() && plan.available && quantity <= plan.terms.max_quantity;
  const submit = (event: FormEvent) => { event.preventDefault(); if (ready) checkout.mutate(); };
  let total = '';
  if (schedule) {
    const regular = usd(cycleTotal(schedule.regular, quantity));
    total = !promo || !schedule.trial ? t('billing.total', { price: regular, unit })
      : interval === 'monthly' ? t('billing.totalPromoMonthly', { price: regular, unit })
        : t('billing.totalPromoAnnual', { first: usd(cycleTotal(schedule.trial, quantity)), price: regular, unit });
  }
  const id = `billing-choose-${space.subject.kind}-${space.subject.id}`;
  return <form className="form billing-checkout" onSubmit={submit} aria-labelledby={id}>
    <h3 id={id}>{t('billing.choose')}</h3>
    {tiers.length > 1 && <fieldset className="billing-tiers">
      <legend>{t('billing.tier')}</legend>
      {tiers.map((value) => <label key={value} className={tier === value ? 'on' : undefined}>
        <input type="radio" name={`tier-${space.subject.id}`} value={value} checked={tier === value} onChange={() => setTier(value)} />
        <span>{t(`pricing.name_${value}`)}</span>
      </label>)}
    </fieldset>}
    <div className="auth-tabs" role="group" aria-label={t('billing.interval')}>
      {(['monthly', 'annual'] as const).map((value) => <button key={value} type="button" className={interval === value ? 'on' : ''} aria-pressed={interval === value} onClick={() => setBillingInterval(value)}>{t(`billing.interval_${value}`)}</button>)}
    </div>
    {enterprise && <>
      <label>{t('billing.bundles')}
        <input type="number" min={required} max={plan.terms.max_quantity} value={quantity} onChange={(e) => setBundles(Math.max(required, Math.floor(Number(e.target.value) || required)))} />
      </label>
      <p className="hint">{t('billing.bundlesHint', { people: space.people ?? 0, required })}</p>
    </>}
    <p className="hint">{t('billing.includes', { size: bytesLabel(storageOf(plan.terms, quantity)) })}</p>
    {total && <p className="billing-total"><strong>{total}</strong>{promo && <span className="pricing-badge">{t('billing.promoApplied')}</span>}</p>}
    {!plan.available && <p className="warn-red">{t('billing.planUnavailable')}</p>}
    {quantity > plan.terms.max_quantity && <p className="warn-red">{t('billing.bundlesPastPlan')} <ContactLink /></p>}
    <p className="hint">{t('billing.consent')}</p>
    <LegalLinks />
    <button className="btn-primary" type="submit" disabled={!ready || checkout.isPending}>{t(checkout.isPending ? 'billing.subscribing' : 'billing.subscribe')}</button>
    <ErrorText error={checkout.error} />
    {refused && <p className="err" role="alert">{t('billing.redirectRefused')}</p>}
  </form>;
}

function Bundles({ space }: { space: BillingSpace }) {
  const t = useT();
  const { date } = useDateFormat();
  const sub = space.subscription!;
  const required = space.required_bundles ?? 1;
  const [bundles, setBundles] = useState(Math.max(sub.quantity, required));
  const [refused, setRefused] = useState(false);
  const qc = useQueryClient();
  const change = useMutation({
    mutationFn: (n: number) => api.billingBundles(space.subject, n),
    onSuccess: async (redirect) => {
      if (redirect.approve_url) { if (!goToPayPal(redirect.approve_url)) setRefused(true); return; }
      await qc.invalidateQueries({ queryKey: ['billing'] });
    },
  });
  const short = sub.quantity < required;
  const due = sub.shortfall_due_at ?? space.next_billing_at;
  return <div className="billing-bundles">
    <p>{t('billing.peopleBundles', { people: space.people ?? 0, required, quantity: sub.quantity })}</p>
    {short && <div className="billing-shortfall" role="status">
      <p>{due ? t('billing.shortfall', { date: date(due), required }) : t('billing.shortfallNow', { required })}</p>
      <button type="button" className="btn-primary" disabled={change.isPending} onClick={() => change.mutate(0)}>{t('billing.approveBundles', { count: required })}</button>
    </div>}
    <form className="form billing-seats" onSubmit={(e) => { e.preventDefault(); change.mutate(bundles); }}>
      <label>{t('billing.bundles')}
        <input type="number" min={required} max={100} value={bundles} onChange={(e) => setBundles(Math.max(required, Math.floor(Number(e.target.value) || required)))} />
      </label>
      <button type="submit" className="ghost" disabled={change.isPending || bundles === sub.quantity}>{t(change.isPending ? 'billing.applyingBundles' : 'billing.applyBundles')}</button>
    </form>
    <ErrorText error={change.error} />
    {refused && <p className="err" role="alert">{t('billing.redirectRefused')}</p>}
  </div>;
}

function EnterpriseSettingsNote({ space }: { space: BillingSpace }) {
  const t = useT();
  const { date } = useDateFormat();
  const s = space.enterprise_settings;
  if (!s) return null;
  if (s.open && s.grace_until && space.entitlement.tier !== 'enterprise') return <p className="hint">{t('billing.settingsGrace', { date: date(s.grace_until) })}</p>;
  if (s.open) return null;
  return <p className="warn-red">{t(s.reason === 'bundles' ? 'billing.settingsLockedBundles' : 'billing.settingsLocked')}</p>;
}

function SpaceBilling({ space, preset, open: openFirst }: { space: BillingSpace; preset: { tier?: PaidTier; interval?: BillingInterval }; open: boolean }) {
  const t = useT();
  const qc = useQueryClient();
  const { date } = useDateFormat();
  const sub = space.subscription;
  const tier = space.entitlement.tier;
  const entitled = tier !== 'free';
  const paypal = sub?.provider === 'paypal';
  const [choosing, setChoosing] = useState(openFirst);
  const cancel = useMutation({ mutationFn: () => api.billingCancel(space.subject), onSuccess: (data) => qc.setQueryData(['billing'], data) });
  const active = paypal && sub.status === 'ACTIVE';
  const canBuy = !entitled || (paypal && sub?.status === 'CANCELLED');
  const askCancel = () => {
    const end = space.next_billing_at;
    if (window.confirm(end ? t('billing.cancelConfirm', { date: date(end) }) : t('billing.cancelConfirmNow'))) cancel.mutate();
  };
  const id = `billing-space-${space.subject.kind}-${space.subject.id}`;
  return <section className="account-card billing-space-card" aria-labelledby={id}>
    <div className="account-card-toolbar">
      <div>
        <p className="hint">{t(`billing.kind_${space.kind}`)} · <code>{space.slug}</code></p>
        <h2 id={id}>{space.name}: {t(`pricing.name_${tier}`)}</h2>
        {sub && entitled && <p className="hint">{sub.provider === 'operator' ? t('billing.operatorGrant') : t(`billing.status_${sub.status}`)}{paypal ? ` · ${t(`billing.interval_${sub.interval}`)}` : ''}{sub.promo ? ` · ${t('billing.promoApplied')}` : ''}</p>}
        {space.next_billing_at && paypal && <p>{t('billing.nextBilling', { date: date(space.next_billing_at) })}</p>}
        {space.ends_at && <p>{t('billing.endsAt', { date: date(space.ends_at) })}</p>}
        {space.pending_approval && <p className="hint">{t('billing.pending')}</p>}
      </div>
    </div>
    {space.payer_left && <p className="warn-red" role="status">{t('billing.payerLeft')}</p>}
    <StorageBar storage={space.storage} label={space.slug} />
    {space.kind === 'enterprise' && <EnterpriseSettingsNote space={space} />}
    {space.kind === 'enterprise' && active && sub.tier === 'enterprise' && <Bundles space={space} />}
    {(active || (paypal && sub.status === 'SUSPENDED')) && <div className="billing-cancel">
      <button type="button" className="ghost danger" disabled={cancel.isPending} onClick={askCancel}>{t(cancel.isPending ? 'billing.cancelling' : 'billing.cancel')}</button>
      <ErrorText error={cancel.error} />
    </div>}
    {canBuy && sub?.status !== 'SUSPENDED' && (choosing
      ? <Checkout space={space} preset={openFirst ? preset : {}} />
      : <button type="button" className="btn-secondary" onClick={() => setChoosing(true)}>{t('billing.choose')}</button>)}
  </section>;
}

export function BillingSettings() {
  const t = useT();
  const qc = useQueryClient();
  const overview = useQuery({ queryKey: ['billing'], queryFn: ({ signal }) => api.billing(signal), retry: false });
  const [notice, setNotice] = useState<'confirmed' | 'cancelled' | null>(null);
  const [preset] = useState(() => {
    const query = new URLSearchParams(typeof location === 'undefined' ? '' : location.search);
    const tier = query.get('tier'), interval = query.get('interval');
    return { tier: isTier(tier) ? tier : undefined, interval: isInterval(interval) ? interval : undefined };
  });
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
    if (id || back || query.has('tier')) replacePath('/settings/billing');
  }, [confirm]);

  if (overview.isPending) return <p aria-live="polite">{t('billing.loading')}</p>;
  if (overview.isError) {
    const unavailable = overview.error instanceof ApiError && overview.error.code === 'billing_unavailable';
    return <div className="empty-box">{unavailable ? <p>{t('billing.unavailable')}</p> : <ErrorText error={overview.error} />}
      {!unavailable && <button type="button" onClick={() => void overview.refetch()}>{t('billing.retry')}</button>}</div>;
  }
  const spaces = overview.data.spaces;
  // The plan chosen on the pricing page opens the checkout of the first space
  // that can buy it.
  const target = preset.tier ? spaces.find((s) => s.entitlement.tier === 'free' && tiersFor(s.subject).includes(preset.tier!)) : undefined;
  const noEnterprise = preset.tier === 'enterprise' && !spaces.some((s) => s.kind === 'enterprise');
  return <div className="account-settings billing-settings">
    {confirm.isPending && <p role="status">{t('billing.confirming')}</p>}
    <ErrorText error={confirm.error} />
    {notice === 'confirmed' && <p role="status" className="billing-notice">{t('billing.confirmed')}</p>}
    {notice === 'cancelled' && <p role="status" className="billing-notice">{t('billing.returnCancelled')}</p>}
    {noEnterprise && <p className="hint billing-notice">{t('billing.noEnterprise')} <AppLink href={accountCreationPath('enterprises')}>{t('billing.createEnterprise')}</AppLink></p>}
    {spaces.map((space) => <SpaceBilling key={`${space.subject.kind}:${space.subject.id}`} space={space} preset={preset} open={space === target} />)}
  </div>;
}
