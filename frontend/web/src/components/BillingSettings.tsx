import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { arriveAtSection } from '../arrival';
import { billingAnchor, buyerOf, canSubscribe, coveredFor, isTrying, nextPayment, sameSubject, tierFor, usd, type BillingInterval, type BillingOverview, type BillingSpace, type BillingSubscription, type PaidTier, type TrialTier } from '../billing';
import { useT } from '../i18n';
import { useTrialT } from '../i18n/trial';
import { accountCreationPath, replacePath } from '../route';
import { errorCategory, track } from '../telemetry/events';
import type { TrialAnswers } from '../trialAnswers';
import { AppLink } from './AppLink';
import { BillingFailure, PlanReason, PlanStatus, StorageMeter } from './BillingParts';
import { NothingToTry, TrialEnded, TrialNote, TrialStarted, TryPlan, WhereToBegin, useTrialDays } from './BillingTrial';
import { BillingWaiting } from './BillingWaiting';
import { CancelPlan, CheckoutSheet, PausedPlans, Seats, useArithmetic, useNextSum } from './BillingPlan';
import { Note } from './Form';
import { NotLoaded } from './OnDemand';
import { priceTexts, useBillingCatalogState } from './Pricing';
import { PlanTable } from './PricingDetails';
import { ErrorText, useDateFormat } from './SpaceParts';
import { TrialSheet } from './TrialSheet';

function isTier(value: string | null): value is PaidTier { return value === 'basic' || value === 'pro' || value === 'enterprise'; }
function isInterval(value: string | null): value is BillingInterval { return value === 'monthly' || value === 'annual'; }

/** `subject`: whom to buy it for. `trial`: to try the plan, not to buy it; `at` then names the space it is for, when the link was in that space. */
type Preset = { tier?: PaidTier; interval?: BillingInterval; subject?: string; trial?: boolean; at?: string };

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

/** How many seats or bundles a subscription has. */
const countOf = (sub: BillingSubscription, t: ReturnType<typeof useT>) => t(sub.tier === 'enterprise' ? 'billing.count_bundles' : 'billing.count_seats', { count: sub.quantity });

/** The next payment of one subscription with its arithmetic, or until when a cancelled one stays. */
function PlanSum({ space }: { space: BillingSpace }) {
  const t = useT();
  const { date } = useDateFormat();
  const sumOf = useNextSum();
  const sub = space.subscription;
  if (isTrying(space)) return null;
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

const isActive = (space: BillingSpace) => space.subscription?.provider === 'paypal' && space.subscription.status === 'ACTIVE';
const canCancel = (space: BillingSpace) => space.subscription?.provider === 'paypal' && (space.subscription.status === 'ACTIVE' || space.subscription.status === 'SUSPENDED');

/** What a trial has just begun for, and what was changed about advertising by e-mail in its form. */
interface Started { space: BillingSpace; said?: boolean }
/** What the card of a space and the row of a repository are drawn from, beside their plan. `target`: whose checkout is open from the start. */
interface PlanPart { space: BillingSpace; preset: Preset; target?: BillingSpace; trying: { start: (space: BillingSpace) => void; started?: Started; /** Where to begin, and beside which trial it is said: once, however many run. */ begin?: { at: BillingSpace; answers: TrialAnswers } } }
const hasStarted = (space: BillingSpace, { started }: Pick<PlanPart['trying'], 'started'>) => Boolean(started && sameSubject(started.space.subject, space.subject));

/** The button that opens the checkout, with what the plan would cost this subject now. */
function Subscribe({ space, preset, open, small }: { space: BillingSpace; preset: Preset; open: boolean; small?: boolean }) {
  const t = useT();
  const arithmetic = useArithmetic();
  const [choosing, setChoosing] = useState(open);
  const buys = tierFor(space);
  if (!buys || !canSubscribe(space)) return null;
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
function RepositoryRow({ space, preset, target, trying }: PlanPart) {
  const t = useT();
  const id = billingAnchor(space);
  const above = coveredFor(space);
  // Beside a Basic that is no trial, a space that tries Pro shares no limit: each of its repositories has its own.
  const ownLimit = Boolean(space.covered_until) && space.storage.limit_bytes > 0;
  const plan = above === 'operator' ? t('billing.operatorGrant') : !above && space.public ? t('billing.publicLabel') : t(`pricing.name_${above ?? space.entitlement.tier}`);
  return <li className="bill-repo" aria-labelledby={id}>
    <p className="bill-repo-head"><code id={id} tabIndex={-1} className="ds-focus-quiet">{space.slug}</code> <b>{plan}</b></p>
    <PlanReason space={space} />
    <PlanStatus space={space} />
    <TrialEnded space={space} />
    {hasStarted(space, trying) && <TrialStarted space={space} said={trying.started?.said} />}
    <TrialNote space={space} />
    <PlanSum space={space} />
    <PlanNotes space={space} />
    {(!space.covered_by || ownLimit) && <StorageMeter storage={space.storage} label={space.slug} />}
    {trying.begin?.at === space && <WhereToBegin answers={trying.begin.answers} />}
    {isActive(space) && <Seats space={space} />}
    <Subscribe space={space} preset={preset} open={space === target} small />
    <TryPlan space={space} small onTry={trying.start} />
    {canCancel(space) && <CancelPlan space={space} at={id} />}
  </li>;
}

function SpaceCard({ space, repositories, preset, target, trying }: PlanPart & { repositories: BillingSpace[] }) {
  const t = useT();
  // Only a repository is covered by an operator's plan; a space shows its own.
  const above = coveredFor(space);
  const tier = above && above !== 'operator' ? above : space.entitlement.tier;
  const id = billingAnchor(space);
  return <section className="bill-space" aria-labelledby={id}>
    <header>
      <p className="ds-meta">{t(`billing.kind_${space.kind}`)}{' · '}<code>{space.slug}</code></p>
      <h2 id={id} tabIndex={-1} className="ds-focus-quiet">{space.name}: {t(`pricing.name_${tier}`)}</h2>
      <PlanStatus space={space} />
      <PlanReason space={space} />
      <TrialEnded space={space} />
    </header>
    {hasStarted(space, trying) && <TrialStarted space={space} said={trying.started?.said} />}
    <TrialNote space={space} repositories={repositories} />
    <PlanSum space={space} />
    <PlanNotes space={space} />
    <Subscribe space={space} preset={preset} open={space === target} />
    <TryPlan space={space} onTry={trying.start} />
    {trying.begin?.at === space && <WhereToBegin answers={trying.begin.answers} />}
    {isActive(space) && <Row title={t(space.subscription!.tier === 'enterprise' ? 'billing.bundles' : 'billing.seats')}><Seats space={space} /></Row>}
    <Row title={t('billing.storage')}><StorageMeter storage={space.storage} label={space.slug} each={space.kind !== 'enterprise' && (tier === 'free' || isTrying(space))} /></Row>
    {space.kind !== 'enterprise' && <Row title={t('billing.repositories')}>
      {repositories.length === 0
        ? <p className="ds-meta">{t('billing.noRepositories')}</p>
        : <ul className="bill-repos">{repositories.map((r) => <RepositoryRow key={r.subject.id} space={r} preset={preset} target={target} trying={trying} />)}</ul>}
    </Row>}
    {canCancel(space) && <CancelPlan space={space} at={id} />}
  </section>;
}

/** Repositories of other spaces the account is an owner of: each shows its space in its address. */
function ElsewhereCard({ repositories, preset, target, trying }: Omit<PlanPart, 'space'> & { repositories: BillingSpace[] }) {
  const t = useT();
  return <section className="bill-space" aria-labelledby="billing-space-elsewhere">
    <header>
      <h2 id="billing-space-elsewhere">{t('billing.elsewhereTitle')}</h2>
      <p className="ds-meta ds-read">{t('billing.elsewhereHint')}</p>
    </header>
    <ul className="bill-repos">{repositories.map((r) => <RepositoryRow key={r.subject.id} space={r} preset={preset} target={target} trying={trying} />)}</ul>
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
    return { tier: isTier(tier) ? tier : undefined, interval: isInterval(interval) ? interval : undefined, subject: query.get('for') ?? undefined, trial: query.get('trial') === '1', at: typeof location === 'undefined' ? '' : location.hash.slice(1) };
  });
  // Came to try a plan; until a form was opened.
  const [came, setCame] = useState(Boolean(preset.trial && preset.tier));
  // The form of a trial as it was opened: whatever is read later, it stays with what was typed until it is closed or sent.
  const [form, setForm] = useState<{ spaces: BillingSpace[]; tier: TrialTier; days: number }>();
  const [started, setStarted] = useState<Started>();
  // The space a trial was refused for, a new object each time: its plan is shown as it is read again.
  const [refused, setRefused] = useState<{ space: BillingSpace }>();
  const daysOf = useTrialDays();
  const offers = Boolean(preset.tier && daysOf(preset.tier));
  // The page waits for the words about trials only where a trial is part of a plan it shows.
  const tries = Boolean(overview.data?.spaces.some((space) => space.trial || space.covered_until));
  const tt = useTrialT(tries || Boolean(form) || (came && offers));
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

  // The settings of a space lead to its plan (SpacePlan), once it is there.
  const { isSuccess } = overview;
  useEffect(() => (isSuccess ? arriveAtSection() : undefined), [isSuccess]);

  // The name of what the trial began for, or was refused for: after the form is gone, which gives the focus back to the button that opened it. That button goes too.
  useEffect(() => { if (started) document.getElementById(billingAnchor(started.space))?.focus(); }, [started]);
  useEffect(() => { if (refused) document.getElementById(billingAnchor(refused.space))?.focus(); }, [refused]);

  if (overview.isPending || (tries && tt === undefined)) return <BillingWaiting />;
  if (overview.isLoadingError || (overview.isError && !(tt && form))) {
    const unavailable = overview.error instanceof ApiError && overview.error.code === 'billing_unavailable';
    return unavailable ? <div className="ds-empty"><p>{t('billing.unavailable')}</p></div>
      : <div className="ds-stack"><ErrorText error={overview.error} /><button type="button" className="ds-btn" onClick={() => void overview.refetch()}>{t('billing.retry')}</button></div>;
  }
  const { spaces, paused = [], trial_answers: answers } = overview.data;
  const tops = spaces.filter((s) => s.kind !== 'repository');
  const repositoriesOf = (space: BillingSpace) => spaces.filter((s) => s.kind === 'repository' && !s.elsewhere && s.parent && sameSubject(s.parent, space.subject));
  // Repositories the account owns in spaces it does not manage: every owner
  // of a repository may pay for its Basic.
  const elsewhere = spaces.filter((s) => s.kind === 'repository' && (s.elsewhere || !tops.some((top) => s.parent && sameSubject(s.parent, top.subject))));
  // The plan chosen on the pricing page opens the checkout of the subject
  // chosen there, else of the first one that can buy it.
  const target = preset.trial ? undefined : preset.tier && buyerOf(preset.subject ? spaces.filter((s) => s.subject.id === preset.subject) : spaces, preset.tier);
  const missing = preset.tier && !preset.trial && !target ? preset.tier : undefined;
  const offered = came && offers ? spaces.filter((space) => space.trial?.state === 'offered' && tierFor(space) === preset.tier) : [];
  const named = offered.find((space) => billingAnchor(space) === preset.at);
  const openTrial = (on: BillingSpace[]) => {
    const tier = tierFor(on[0]!), days = tier && daysOf(tier);
    if (tier && tier !== 'enterprise' && days) setForm({ spaces: on, tier, days });
    setCame(false);
  };
  if (offered.length) openTrial(named ? [named] : offered);
  const openOne = (space: BillingSpace) => openTrial([space]);
  const closeTrial = () => setForm(undefined);
  const trialStarted = async (data: BillingOverview, space: BillingSpace, said?: boolean) => {
    // A list asked for before the start does not take its place when it comes later.
    await qc.cancelQueries({ queryKey: ['billing'] });
    qc.setQueryData(['billing'], data);
    void qc.invalidateQueries({ queryKey: ['repository-storage'] });
    // The form that was sent may have been closed meanwhile, and one for something else opened.
    setForm((now) => (now?.spaces.some((each) => sameSubject(each.subject, space.subject)) ? undefined : now));
    setStarted({ space, said });
  };
  const tried = spaces.filter(isTrying);
  const at = tried.find((space) => hasStarted(space, { started })) ?? tried[0];
  const trying = { start: openOne, started, begin: at && answers && { at, answers } };
  return <div className="bill">
    <div className="bill-notices">
      {confirm.isPending && <p role="status">{t('billing.confirming')}</p>}
      <BillingFailure error={confirm.error} action="confirm" retry={confirm.variables ? () => confirm.mutate(confirm.variables!) : undefined} />
      {notice === 'confirmed' && <Note level="ok" word="PayPal" role="status"><p>{t('billing.confirmed')}</p></Note>}
      {notice === 'cancelled' && <Note level="info" word="PayPal" role="status"><p>{t('billing.returnCancelled')}</p></Note>}
      {missing === 'enterprise' && <Note level="info" word={t('pricing.name_enterprise')}><p>{t(spaces.some((s) => s.kind === 'enterprise') ? 'billing.noFreeEnterprise' : 'billing.noEnterprise')} <AppLink href={accountCreationPath('enterprises')}>{t('billing.createEnterprise')}</AppLink></p></Note>}
      {missing === 'pro' && <Note level="info" word={t('pricing.name_pro')}><p>{t('billing.noFreeSpace')} <AppLink href={accountCreationPath('organizations')}>{t('billing.createOrganization')}</AppLink></p></Note>}
      {came && offers && preset.tier && !offered.length && <NothingToTry spaces={spaces} tier={preset.tier} />}
      {tt === null && <NotLoaded />}
      {missing === 'basic' && <Note level="info" word={t('pricing.name_basic')}><p>{t('billing.noRepository')}</p></Note>}
    </div>
    {tt && form && <TrialSheet tt={tt} {...form} last={answers}
      paysBelow={(space) => repositoriesOf(space).some(isActive)}
      basicBelow={(space) => repositoriesOf(space).some((repository) => repository.entitlement.tier === 'basic' && repository.trial?.state !== 'running')}
      onStarted={(...now) => void trialStarted(...now)}
      onReload={(space) => { closeTrial(); setRefused({ space }); void qc.invalidateQueries({ queryKey: ['billing'] }); }} onClose={closeTrial} />}
    <NextPayment spaces={spaces} />
    {tops.map((space) => <SpaceCard key={`${space.subject.kind}:${space.subject.id}`} space={space} repositories={repositoriesOf(space)} preset={preset} target={target} trying={trying} />)}
    {elsewhere.length > 0 && <ElsewhereCard repositories={elsewhere} preset={preset} target={target} trying={trying} />}
    {paused.length > 0 && <PausedPlans plans={paused} />}
    <Compare />
  </div>;
}
