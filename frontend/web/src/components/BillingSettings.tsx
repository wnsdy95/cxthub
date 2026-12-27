import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { nextPayment, sameSubject, tierFor, usd, type BillingInterval, type BillingSpace, type BillingStatus, type BillingSubscription, type PaidTier } from '../billing';
import { useT } from '../i18n';
import { accountCreationPath, replacePath } from '../route';
import { errorCategory, track } from '../telemetry/events';
import { AppLink } from './AppLink';
import { BillingFailure, StorageMeter } from './BillingParts';
import { BillingWaiting } from './BillingWaiting';
import { CancelPlan, CheckoutSheet, PausedPlans, Seats, useArithmetic, useNextSum } from './BillingPlan';
import { Note } from './Form';
import { priceTexts, useBillingCatalogState } from './Pricing';
import { PlanTable } from './PricingDetails';
import { ErrorText, useDateFormat } from './SpaceParts';

function isTier(value: string | null): value is PaidTier { return value === 'basic' || value === 'pro' || value === 'enterprise'; }
function isInterval(value: string | null): value is BillingInterval { return value === 'monthly' || value === 'annual'; }

type Preset = { tier?: PaidTier; interval?: BillingInterval };

const subjectId = (space: BillingSpace) => `billing-space-${space.subject.kind}-${space.subject.id}`;

/** A contract's dates as the contract and its invoices state them: in UTC. */
export function utcDate(value: string): string {
  const at = new Date(value);
  return Number.isNaN(at.getTime()) ? value : `${at.toISOString().slice(0, 16).replace('T', ' ')} UTC`;
}

/** A refund in dollars, as PayPal shows it. */
export function refundAmount(cents: number | undefined): string {
  return '$' + ((cents ?? 0) / 100).toFixed(2);
}

function EnterpriseSettingsNote({ space }: { space: BillingSpace }) {
  const t = useT();
  const { dateTime } = useDateFormat();
  const s = space.enterprise_settings;
  if (!s) return null;
  if (s.open && s.grace_until && space.entitlement.tier !== 'enterprise') return <Note level="info" word={t('billing.settingsWord')}><p>{t('billing.settingsGrace', { date: dateTime(s.grace_until) })}</p></Note>;
  if (s.open) return null;
  const locked = s.reason === 'bundles' ? 'billing.settingsLockedBundles' : s.reason === 'invoice_overdue' ? 'billing.settingsLockedInvoice' : 'billing.settingsLocked';
  return <Note level="warn" word={t('billing.settingsWord')}><p>{t(locked)}</p></Note>;
}

/** An enterprise's custom contract and the invoices still owed, of this and earlier contracts, which the operator records. */
function ContractNote({ space }: { space: BillingSpace }) {
  const t = useT();
  const invoices = space.invoices ?? [];
  if (!space.contract && invoices.length === 0) return null;
  return <>
    {space.contract && space.next_billing_at && <p>{t('billing.contractTerm', { date: utcDate(space.next_billing_at) })}</p>}
    {invoices.length > 0 && <ul className="ds-rows">
      {invoices.map((invoice) => <li key={`${invoice.contract}/${invoice.reference}`}>
        <p>{t('billing.contractInvoice', { reference: invoice.reference, contract: invoice.contract, amount: refundAmount(invoice.amount_cents), date: utcDate(invoice.due_at) })}</p>
        {(invoice.overdue || invoice.past_due) && <span className={`ds-b ds-b-${invoice.overdue ? 'bad' : 'warn'}`}>{t(invoice.overdue ? 'billing.contractInvoiceOverdue' : 'billing.contractInvoicePastDue')}</span>}
      </li>)}
    </ul>}
  </>;
}

const STATUS_BADGE: Partial<Record<BillingStatus, string>> = { ACTIVE: ' ds-b-ok', SUSPENDED: ' ds-b-bad', CANCELLED: ' ds-b-warn' };

/** The state of a subject's subscription in words: active, monthly, with the launch offer. */
function PlanStatus({ space }: { space: BillingSpace }) {
  const t = useT();
  const sub = space.subscription;
  if (!sub || (space.entitlement.tier === 'free' && sub.status !== 'SUSPENDED')) return null;
  if (space.contract) return <p className="ds-row"><span className="ds-b">{t('billing.contract', { reference: space.contract.reference })}</span></p>;
  if (sub.provider === 'operator') return <p className="ds-row"><span className="ds-b">{t('billing.operatorGrant')}</span></p>;
  return <p className="ds-row ds-small">
    <span className={`ds-b${STATUS_BADGE[sub.status] ?? ''}`}>{t(`billing.status_${sub.status}`)}</span>
    <span>{t(`billing.interval_${sub.interval}`)}</span>
    {sub.promo && <span>{t('billing.promoApplied')}</span>}
  </p>;
}

/** How many seats or bundles a subscription has. */
const countOf = (sub: BillingSubscription, t: ReturnType<typeof useT>) => t(sub.tier === 'enterprise' ? 'billing.count_bundles' : 'billing.count_seats', { count: sub.quantity });

/** The next payment of one subscription with its arithmetic, or until when a cancelled one stays. */
function PlanSum({ space }: { space: BillingSpace }) {
  const t = useT();
  const { date } = useDateFormat();
  const sumOf = useNextSum();
  const sub = space.subscription;
  if (space.ends_at) return <p className="bill-sum"><b>{t('billing.endsAt', { date: date(space.ends_at) })}</b></p>;
  if (!sub || sub.provider !== 'paypal' || sub.status === 'SUSPENDED' || !space.next_billing_at) return null;
  const sum = sumOf(space);
  return <p className="bill-sum"><b>{t('billing.nextBilling', { date: date(space.next_billing_at) })}</b>
    <span className="ds-mono">{sum ? <>{sum.sum} = <b>{sum.total}</b></> : countOf(sub, t)}</span></p>;
}

/** What the owners have to know of a plan before anything else. */
function PlanNotes({ space }: { space: BillingSpace }) {
  const t = useT();
  const { date } = useDateFormat();
  const refund = space.kind === 'organization' ? space.coverage_refund : undefined;
  return <>
    {space.subscription?.provider === 'paypal' && space.subscription.status === 'SUSPENDED' && <Note level="bad" word="PayPal" role="alert"><p>{t('billing.suspended')}</p></Note>}
    {space.pending_approval && <Note level="info" word="PayPal"><p>{t('billing.pending')}</p></Note>}
    {space.payer_left && <Note level="warn" word={t('billing.payerWord')} role="status"><p>{t('billing.payerLeft')}</p></Note>}
    {refund && <Note level="info" word={t('billing.refundWord')} role="status"><p>{t(`billing.${space.covered_by === 'enterprise' ? 'coverageRefund' : 'coverageRefundPast'}_${refund.state}`, {
      date: date(refund.ended_at), amount: refundAmount(refund.refund_cents),
    })}</p></Note>}
    {space.kind === 'enterprise' && <ContractNote space={space} />}
    {space.kind === 'enterprise' && <EnterpriseSettingsNote space={space} />}
  </>;
}

/** Why there is nothing to buy for a subject. */
function NothingToBuy({ space }: { space: BillingSpace }) {
  const t = useT();
  if (space.covered_by) return <p className="ds-meta ds-read">{t(`billing.coveredBy_${space.covered_by}`)}</p>;
  if (space.kind === 'repository' && space.public) return <p className="ds-meta ds-read">{t('billing.publicRepository')}</p>;
  return null;
}

const isActive = (space: BillingSpace) => space.subscription?.provider === 'paypal' && space.subscription.status === 'ACTIVE';
const canCancel = (space: BillingSpace) => space.subscription?.provider === 'paypal' && (space.subscription.status === 'ACTIVE' || space.subscription.status === 'SUSPENDED');

/** The button that opens the checkout, with what the plan would cost this subject now. */
function Subscribe({ space, preset, open, small }: { space: BillingSpace; preset: Preset; open: boolean; small?: boolean }) {
  const t = useT();
  const arithmetic = useArithmetic();
  const [choosing, setChoosing] = useState(open);
  const sub = space.subscription;
  const buys = tierFor(space);
  const paypal = sub?.provider === 'paypal';
  if (!buys || sub?.status === 'SUSPENDED' || !(space.entitlement.tier === 'free' || (paypal && sub?.status === 'CANCELLED'))) return null;
  const plan = t(`pricing.name_${buys}`);
  const sum = arithmetic(buys, 'monthly', space.required_quantity ?? 0);
  return <div className="ds-row">
    <button type="button" className={`ds-btn${small ? ' ds-btn-s' : ' ds-btn-1'}`} onClick={() => setChoosing(true)}>{t('billing.chooseTier', { plan })}<span className="ds-vh"> ({space.slug})</span></button>
    {sum && !!space.required_quantity && <span className="ds-meta ds-mono">{sum.sum} = {sum.total}</span>}
    {choosing && <CheckoutSheet space={space} tier={buys} first={open ? preset.interval : undefined} onClose={() => setChoosing(false)} />}
  </div>;
}

function Row({ title, children }: { title: string; children: ReactNode }) {
  return <div className="bill-row"><h3>{title}</h3><div>{children}</div></div>;
}

/** One repository: its own limit (Free or Basic) unless a plan above covers it, and its Basic. */
function RepositoryRow({ space, preset, open }: { space: BillingSpace; preset: Preset; open: boolean }) {
  const t = useT();
  const id = subjectId(space);
  const plan = space.covered_by === 'operator' ? t('billing.operatorGrant') : !space.covered_by && space.public ? t('billing.publicLabel') : t(`pricing.name_${space.covered_by ?? space.entitlement.tier}`);
  return <li className="bill-repo" aria-labelledby={id}>
    <p className="bill-repo-head"><code id={id} tabIndex={-1} className="ds-focus-quiet">{space.slug}</code> <b>{plan}</b></p>
    <NothingToBuy space={space} />
    <PlanStatus space={space} />
    <PlanSum space={space} />
    <PlanNotes space={space} />
    {!space.covered_by && <StorageMeter storage={space.storage} label={space.slug} />}
    {isActive(space) && <Seats space={space} />}
    <Subscribe space={space} preset={preset} open={open} small />
    {canCancel(space) && <CancelPlan space={space} at={id} />}
  </li>;
}

function SpaceCard({ space, repositories, preset, target }: { space: BillingSpace; repositories: BillingSpace[]; preset: Preset; target?: BillingSpace }) {
  const t = useT();
  // Only a repository is covered by an operator's plan; a space shows its own.
  const tier = space.covered_by && space.covered_by !== 'operator' ? space.covered_by : space.entitlement.tier;
  const id = subjectId(space);
  return <section className="bill-space" aria-labelledby={id}>
    <header>
      <p className="ds-meta">{t(`billing.kind_${space.kind}`)}{' · '}<code>{space.slug}</code></p>
      <h2 id={id} tabIndex={-1} className="ds-focus-quiet">{space.name}: {t(`pricing.name_${tier}`)}</h2>
      <PlanStatus space={space} />
      <NothingToBuy space={space} />
    </header>
    <PlanSum space={space} />
    <PlanNotes space={space} />
    <Subscribe space={space} preset={preset} open={space === target} />
    {isActive(space) && <Row title={t(space.subscription!.tier === 'enterprise' ? 'billing.bundles' : 'billing.seats')}><Seats space={space} /></Row>}
    <Row title={t('billing.storage')}><StorageMeter storage={space.storage} label={space.slug} each={space.kind !== 'enterprise' && tier === 'free'} /></Row>
    {space.kind !== 'enterprise' && <Row title={t('billing.repositories')}>
      {repositories.length === 0
        ? <p className="ds-meta">{t('billing.noRepositories')}</p>
        : <ul className="bill-repos">{repositories.map((r) => <RepositoryRow key={r.subject.id} space={r} preset={preset} open={r === target} />)}</ul>}
    </Row>}
    {canCancel(space) && <CancelPlan space={space} at={id} />}
  </section>;
}

/** Repositories of other spaces the account is an owner of: each shows its space in its address. */
function ElsewhereCard({ repositories, preset, target }: { repositories: BillingSpace[]; preset: Preset; target?: BillingSpace }) {
  const t = useT();
  return <section className="bill-space" aria-labelledby="billing-space-elsewhere">
    <header>
      <h2 id="billing-space-elsewhere">{t('billing.elsewhereTitle')}</h2>
      <p className="ds-meta ds-read">{t('billing.elsewhereHint')}</p>
    </header>
    <ul className="bill-repos">{repositories.map((r) => <RepositoryRow key={r.subject.id} space={r} preset={preset} open={r === target} />)}</ul>
  </section>;
}

/** The first payment that is due of all subscriptions: when, how much, and for what. */
function NextPayment({ spaces }: { spaces: BillingSpace[] }) {
  const t = useT();
  const { date } = useDateFormat();
  const id = useId();
  const due = spaces.filter((space) => isActive(space) && space.next_billing_at).sort((a, b) => Date.parse(a.next_billing_at!) - Date.parse(b.next_billing_at!));
  if (!due.length) return null;
  const [first] = due;
  const sub = first.subscription!;
  const cents = nextPayment(first);
  return <section className="bill-total" aria-labelledby={id}>
    <div>
      <h2 id={id} className="ds-lbl">{t('billing.nextTitle')}</h2>
      {cents === undefined
        ? <p className="bill-due is-date">{date(first.next_billing_at!)}</p>
        : <><p className="bill-due">{usd(cents)}</p><p>{date(first.next_billing_at!)}</p></>}
      {due.length > 1 && <p className="ds-meta">{t('billing.nextOthers', { count: due.length - 1 })}</p>}
    </div>
    <div><h3 className="ds-lbl">{t('billing.nextFor')}</h3><p>{first.kind === 'repository' ? first.slug : first.name}: {t(`pricing.name_${sub.tier}`)}</p><p className="ds-meta">{countOf(sub, t)} · {t(`billing.interval_${sub.interval}`)}</p></div>
    <div><h3 className="ds-lbl">{t('billing.nextWith')}</h3><p>PayPal</p></div>
    <div><h3 className="ds-lbl">{t('billing.nextReceipts')}</h3><p>{t('billing.nextReceiptsBody')}</p></div>
  </section>;
}

/** The four plans side by side, folded, so that nobody has to leave the page to compare them. */
function Compare() {
  const t = useT();
  const { catalog, state } = useBillingCatalogState();
  const [interval, setBillingInterval] = useState<BillingInterval>('monthly');
  if (state !== 'ready') return null;
  return <details className="bill-compare">
    <summary>{t('billing.compare')}</summary>
    <div className="ds-stack">
      <fieldset className="ds-seg"><legend className="ds-vh">{t('billing.interval')}</legend>
        {(['monthly', 'annual'] as const).map((value) => <label key={value}><input type="radio" name="billing-compare" checked={interval === value} onChange={() => setBillingInterval(value)} />{t(`billing.interval_${value}`)}</label>)}
      </fieldset>
      <PlanTable catalog={catalog} prices={priceTexts(catalog, interval, t)} />
      <p><AppLink href="/pricing">{t('billing.seePricing')}</AppLink></p>
    </div>
  </details>;
}

export function BillingSettings() {
  const t = useT();
  const qc = useQueryClient();
  const overview = useQuery({ queryKey: ['billing'], queryFn: ({ signal }) => api.billing(signal), retry: false });
  const [notice, setNotice] = useState<'confirmed' | 'cancelled' | null>(null);
  const [preset] = useState<Preset>(() => {
    const query = new URLSearchParams(typeof location === 'undefined' ? '' : location.search);
    const tier = query.get('tier'), interval = query.get('interval');
    return { tier: isTier(tier) ? tier : undefined, interval: isInterval(interval) ? interval : undefined };
  });
  const confirm = useMutation({
    mutationFn: (id: string) => api.billingConfirm(id),
    onSuccess: async (data, id) => {
      // A list asked for before the confirmation does not take its place when it comes later.
      await qc.cancelQueries({ queryKey: ['billing'] });
      qc.setQueryData(['billing'], data);
      setNotice('confirmed');
      const confirmed = data.spaces.find((space) => space.subscription?.subscription_id === id)?.subscription;
      if (confirmed) track('checkout_completed', { plan: confirmed.tier, billing_period: confirmed.interval });
    },
    onError: (error) => track('checkout_failed', { stage: 'confirm', error_category: errorCategory(error) }),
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
    else if (back === 'cancel') {
      setNotice('cancelled');
      track('checkout_failed', { stage: 'approval', error_category: 'cancelled' });
    }
    if (id || back || query.has('tier')) replacePath('/settings/billing');
  }, [confirm]);

  if (overview.isPending) return <BillingWaiting />;
  if (overview.isError) {
    const unavailable = overview.error instanceof ApiError && overview.error.code === 'billing_unavailable';
    return unavailable ? <div className="ds-empty"><p>{t('billing.unavailable')}</p></div>
      : <div className="ds-stack"><ErrorText error={overview.error} /><button type="button" className="ds-btn" onClick={() => void overview.refetch()}>{t('billing.retry')}</button></div>;
  }
  const { spaces, paused = [] } = overview.data;
  const tops = spaces.filter((s) => s.kind !== 'repository');
  const repositoriesOf = (space: BillingSpace) => spaces.filter((s) => s.kind === 'repository' && !s.elsewhere && s.parent && sameSubject(s.parent, space.subject));
  // Repositories the account owns in spaces it does not manage: every owner
  // of a repository may pay for its Basic.
  const elsewhere = spaces.filter((s) => s.kind === 'repository' && (s.elsewhere || !tops.some((top) => s.parent && sameSubject(s.parent, top.subject))));
  // The plan chosen on the pricing page opens the checkout of the first
  // subject that can buy it.
  const target = preset.tier ? spaces.find((s) => s.entitlement.tier === 'free' && tierFor(s) === preset.tier) : undefined;
  const missing = preset.tier && !target ? preset.tier : undefined;
  return <div className="bill">
    <div className="bill-notices">
      {confirm.isPending && <p role="status">{t('billing.confirming')}</p>}
      <BillingFailure error={confirm.error} action="confirm" retry={confirm.variables ? () => confirm.mutate(confirm.variables!) : undefined} />
      {notice === 'confirmed' && <Note level="ok" word="PayPal" role="status"><p>{t('billing.confirmed')}</p></Note>}
      {notice === 'cancelled' && <Note level="info" word="PayPal" role="status"><p>{t('billing.returnCancelled')}</p></Note>}
      {missing === 'enterprise' && <Note level="info" word={t('pricing.name_enterprise')}><p>{t('billing.noEnterprise')} <AppLink href={accountCreationPath('enterprises')}>{t('billing.createEnterprise')}</AppLink></p></Note>}
      {missing === 'pro' && <Note level="info" word={t('pricing.name_pro')}><p>{t('billing.noFreeSpace')} <AppLink href={accountCreationPath('organizations')}>{t('billing.createOrganization')}</AppLink></p></Note>}
      {missing === 'basic' && <Note level="info" word={t('pricing.name_basic')}><p>{t('billing.noRepository')}</p></Note>}
    </div>
    <NextPayment spaces={spaces} />
    {tops.map((space) => <SpaceCard key={`${space.subject.kind}:${space.subject.id}`} space={space} repositories={repositoriesOf(space)} preset={preset} target={target} />)}
    {elsewhere.length > 0 && <ElsewhereCard repositories={elsewhere} preset={preset} target={target} />}
    {paused.length > 0 && <PausedPlans plans={paused} />}
    <Compare />
  </div>;
}
