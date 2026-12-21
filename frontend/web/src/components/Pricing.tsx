import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import {
  DEFAULT_CATALOG, ENTERPRISE_FEATURES, LEGAL_LINKS, bytesLabel, contactLink, cycleTotal, legalLinksReady, perPerson, planOf, usd,
  type BillingCatalog, type BillingInterval, type BillingTier, type CatalogPlan,
} from '../billing';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { checkoutPath, forgetChoice, rememberChoice, takeChoice } from '../pricingChoice';
import { navigate } from '../route';
import { MarketingFooter, MarketingHeader, type OpenSignIn } from './MarketingChrome';
import { PlanComparison, PricingFaq } from './PricingDetails';
import { useDateFormat } from './SpaceParts';
import { track } from '../telemetry/events';

const TIERS: BillingTier[] = ['free', 'basic', 'pro', 'enterprise'];

/** Whether the server has answered with its price list: not yet, yes, or it cannot (billing is off, or the request failed). */
export type CatalogState = 'loading' | 'ready' | 'unavailable';

/**
 * The price list, from the server when it answers, else the same list built in
 * (the prices only: the built-in list says nothing about what can be bought).
 */
export function useBillingCatalogState(): { catalog: BillingCatalog; state: CatalogState } {
  const plans = useQuery({ queryKey: ['billing-plans'], queryFn: ({ signal }) => api.billingPlans(signal), retry: false, staleTime: 5 * 60_000 });
  return { catalog: plans.data ?? DEFAULT_CATALOG, state: plans.data ? 'ready' : plans.isError ? 'unavailable' : 'loading' };
}

export function useBillingCatalog(): BillingCatalog {
  return useBillingCatalogState().catalog;
}

/**
 * Whether a plan can be chosen now. Free always can. A paid plan can only when
 * the server's own price list says it is available; until the server has
 * answered it is pending, and when it cannot answer it is not offered, so the
 * page never promises a plan that checkout would refuse.
 */
export type Offer = 'open' | 'pending' | 'closed';
export function offerOf(plan: CatalogPlan, state: CatalogState): Offer {
  if (plan.terms.tier === 'free') return plan.available ? 'open' : 'closed';
  if (state === 'loading') return 'pending';
  return state === 'ready' && plan.available ? 'open' : 'closed';
}

export function promotionActive(catalog: BillingCatalog, now = Date.now()): boolean {
  return catalog.promotion_active && now <= Date.parse(catalog.promotion_until);
}

/** The enquiry for a custom contract: a link once its address is configured. */
export function ContactLink({ className, surface = 'pricing' }: { className?: string; surface?: 'pricing' | 'billing' }) {
  const t = useT();
  const href = contactLink();
  if (!href) return <span className={className}>{t('pricing.contactText')}</span>;
  const counted = () => track('contact_clicked', { surface });
  // A mail address opens the mail program, not a new tab.
  return href.startsWith('mailto:')
    ? <a className={className} href={href} onClick={counted}>{t('pricing.contact')}</a>
    : <a className={className} href={href} target="_blank" rel="noopener noreferrer" onClick={counted}>{t('pricing.contact')}</a>;
}

export function EnterpriseFeatures() {
  const t = useT();
  return <ul className="pricing-features" aria-label={t('pricing.featuresTitle')}>
    {ENTERPRISE_FEATURES.map((f) => <li key={f.key} className={f.ready ? undefined : 'soon'}>
      <span>{t(`pricing.feature_${f.key}`)}</span>
      {!f.ready && <span className="pricing-soon">{t('pricing.soon')}</span>}
    </li>)}
  </ul>;
}

/** What one unit of a plan costs a cycle, and how the page writes the unit: a seat, or a bundle of ten people. */
function priceParts(plan: CatalogPlan, interval: BillingInterval, t: ReturnType<typeof useT>): { base: number; unit: string } {
  const monthly = interval === 'monthly';
  const unit = t(plan.terms.unit === 'bundle' ? (monthly ? 'pricing.perBundleMonth' : 'pricing.perBundleYear')
    : plan.terms.unit === 'seat' ? (monthly ? 'pricing.perSeatMonth' : 'pricing.perSeatYear')
      : (monthly ? 'pricing.perMonth' : 'pricing.perYear'));
  const schedule = monthly ? plan.monthly : plan.annual;
  return { base: schedule ? cycleTotal(schedule.regular, 1) : 0, unit };
}

function PlanCard({ plan, interval, promo, offer, onChoose, signedIn }: { plan: CatalogPlan; interval: BillingInterval; promo: boolean; offer: Offer; onChoose: () => void; signedIn: boolean }) {
  const t = useT();
  const tier = plan.terms.tier;
  // The launch offer is for a plan that can be bought: none is promised on one that cannot.
  const offered = promo && offer === 'open';
  const name = t(`pricing.name_${tier}`);
  const enterprise = tier === 'enterprise';
  const promotion = interval === 'monthly' ? plan.monthly_promotion : plan.annual_promotion;
  // Prices are for one unit: a seat (Basic, Pro) or a bundle of ten people (Enterprise).
  const { base, unit } = priceParts(plan, interval, t);
  const first = promotion?.trial ? cycleTotal(promotion.trial, 1) : undefined;
  const period = t(interval === 'monthly' ? 'pricing.perMonth' : 'pricing.perYear');
  return <article className={`pricing-card pricing-tier-${tier}`} aria-labelledby={`pricing-${tier}-title`}>
    <div className="pricing-card-head">
      <div>
        <h2 id={`pricing-${tier}-title`}>{name}</h2>
        <p className="pricing-summary">{t(`pricing.summary_${tier}`)}</p>
      </div>
      {offered && tier !== 'free' && <span className="pricing-badge">{interval === 'monthly' ? t('pricing.promoMonthly') : t('pricing.promoAnnual', { percent: plan.annual_promotion_percent })}</span>}
    </div>
    <div className="pricing-price"><strong>{usd(base)}</strong>{tier !== 'free' && <span>{unit}</span>}</div>
    <p className="pricing-first">{offered && first !== undefined
      ? (interval === 'monthly' ? t('pricing.firstMonthFree', { regular: `${usd(base)}${unit}` }) : t('pricing.firstYear', { price: usd(first), regular: `${usd(base)}${unit}` }))
      : interval === 'annual' && tier !== 'free' ? t('pricing.annualSave') : ' '}</p>
    <ul className="pricing-includes">
      <li><strong>{t('pricing.peopleUnlimited')}</strong></li>
      {tier === 'free' && <li className="pricing-public-line">{t('pricing.publicFreeShort')}</li>}
      <li className="pricing-unit">{t(`pricing.unit_${tier}`, { size: bytesLabel(plan.terms.storage_bytes), bundle: usd(base), period })}</li>
      {enterprise && <li>{t('pricing.perPerson', { person: usd(perPerson(plan, interval)), period })}</li>}
      {(tier === 'basic' || tier === 'pro') && <li>{t('pricing.seatMeans')}</li>}
      {tier !== 'free' && <li>{t('pricing.readersFree')}</li>}
      <li>{t('pricing.includeAgents')}</li>
    </ul>
    {enterprise && <>
      <h3 className="pricing-features-title">{t('pricing.featuresTitle')}</h3>
      <EnterpriseFeatures />
    </>}
    <button className={tier === 'pro' ? 'btn-primary lg' : 'btn-secondary lg'} type="button" disabled={offer !== 'open'} onClick={onChoose}>
      {offer === 'closed' ? t('pricing.unavailable') : tier === 'free' ? t(signedIn ? 'pricing.ctaAuthed' : 'pricing.ctaGuest') : t(signedIn ? 'pricing.ctaChoose' : 'pricing.ctaSignUp', { plan: name })}
    </button>
    {enterprise && <p className="pricing-contact">{t('pricing.contactNote')} <ContactLink /></p>}
  </article>;
}

export function Pricing({ onSignIn }: { onSignIn?: OpenSignIn }) {
  const t = useT();
  const me = useMe().data;
  const { catalog, state } = useBillingCatalogState();
  const { date } = useDateFormat();
  const [interval, setBillingInterval] = useState<BillingInterval>('monthly');
  useEffect(() => { window.scrollTo({ top: 0, left: 0 }); }, []);
  // A signed-out visitor's choice is kept while they sign in: signed in, this
  // page opens again and goes on to that plan's checkout. Coming here signed
  // out (Back from the sign-in card) drops a choice nobody followed.
  const signedInAs = me?.id;
  useEffect(() => {
    if (!signedInAs) { forgetChoice(); return; }
    const choice = takeChoice();
    if (choice) navigate(checkoutPath(choice));
  }, [signedInAs]);
  const prices = Object.fromEntries(TIERS.map((tier) => {
    const { base, unit } = priceParts(planOf(catalog, tier), interval, t);
    return [tier, tier === 'free' ? usd(0) : `${usd(base)}${unit}`];
  })) as Record<BillingTier, string>;
  const offers = TIERS.map((tier) => offerOf(planOf(catalog, tier), state));
  // The launch offer is announced only while a plan that has it can be bought.
  const promo = state === 'ready' && promotionActive(catalog);
  const choose = (tier: BillingTier) => {
    track('plan_selected', { plan: tier, billing_period: interval, signed_in: !!me });
    if (tier === 'free') {
      if (me) navigate(`/${encodeURIComponent(me.username)}`);
      else onSignIn?.('signup', 'pricing_plan');
      return;
    }
    const choice = { tier, interval };
    if (me) { navigate(checkoutPath(choice)); return; }
    if (!onSignIn) return;
    rememberChoice(choice);
    onSignIn('signup', 'pricing_plan');
  };
  return (
    <div className="landing pricing-page">
      <MarketingHeader onSignIn={onSignIn} page="pricing" />
      <main className="pricing-main">
        <section className="pricing-hero">
          <span className="hero-eyebrow">{t('pricing.eyebrow')}</span>
          <h1>{t('pricing.title')}</h1>
          <p>{t('pricing.subtitle')}</p>
          <p className="pricing-public" role="note">{t('pricing.publicFree')}</p>
          <div className="auth-tabs pricing-interval" role="group" aria-label={t('pricing.intervalAria')}>
            {(['monthly', 'annual'] as const).map((value) => <button key={value} type="button" className={interval === value ? 'on' : ''} aria-pressed={interval === value} onClick={() => { if (value !== interval) track('billing_period_toggled', { billing_period: value }); setBillingInterval(value); }}>{t(`pricing.${value}`)}</button>)}
          </div>
          {promo && offers.some((offer, i) => TIERS[i] !== 'free' && offer === 'open') && <p className="pricing-notice" role="note">{t('pricing.promoUntil', { date: date(catalog.promotion_until) })}</p>}
        </section>
        <section className="pricing-grid pricing-tiers" aria-label={t('pricing.planAria')}>
          {TIERS.map((tier, i) => <PlanCard key={tier} plan={planOf(catalog, tier)} interval={interval} promo={promo} offer={offers[i]!} signedIn={!!me} onChoose={() => choose(tier)} />)}
        </section>
        <p className="pricing-legal">
          <span>{t('pricing.legalNote')}</span>
          {legalLinksReady() && <>
            {' '}<a href={LEGAL_LINKS.terms} target="_blank" rel="noopener noreferrer">{t('pricing.legalTerms')}</a>
            {' · '}<a href={LEGAL_LINKS.refund} target="_blank" rel="noopener noreferrer">{t('pricing.legalRefund')}</a>
          </>}
        </p>
        <PlanComparison catalog={catalog} prices={prices} />
        <PricingFaq />
        <section className="pricing-explainer">
          <div className="pricing-section-head">
            <h2>{t('pricing.basicTitle')}</h2>
            <p>{t('pricing.basicBody')}</p>
          </div>
          <div className="pricing-section-head">
            <h2>{t('pricing.spacesTitle')}</h2>
            <p>{t('pricing.spacesBody')}</p>
          </div>
          <div className="pricing-section-head">
            <h2>{t('pricing.storageTitle')}</h2>
            <p>{t('pricing.storageBody')}</p>
          </div>
          <div className="pricing-section-head">
            <h2>{t('pricing.enterpriseTitle')}</h2>
            <p>{t('pricing.enterpriseBody')}</p>
          </div>
        </section>
      </main>
      <MarketingFooter />
    </div>
  );
}
