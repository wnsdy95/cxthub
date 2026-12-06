import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import {
  CONTACT_URL, DEFAULT_CATALOG, ENTERPRISE_FEATURES, LEGAL_LINKS, bytesLabel, cycleTotal, legalLinksReady, perPerson, planOf, usd,
  type BillingCatalog, type BillingInterval, type BillingTier, type CatalogPlan, type PaidTier,
} from '../billing';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { navigate } from '../route';
import { MarketingFooter, MarketingHeader, type SignInMode } from './MarketingChrome';
import { useDateFormat } from './SpaceParts';

const TIERS: BillingTier[] = ['free', 'basic', 'pro', 'enterprise'];

/** The price list, from the server when it answers, else the same list built in. */
export function useBillingCatalog(): BillingCatalog {
  const plans = useQuery({ queryKey: ['billing-plans'], queryFn: ({ signal }) => api.billingPlans(signal), retry: false, staleTime: 5 * 60_000 });
  return plans.data ?? DEFAULT_CATALOG;
}

export function promotionActive(catalog: BillingCatalog, now = Date.now()): boolean {
  return catalog.promotion_active && now <= Date.parse(catalog.promotion_until);
}

/** The enquiry for a custom contract: a link once its address is configured. */
export function ContactLink({ className }: { className?: string }) {
  const t = useT();
  return CONTACT_URL
    ? <a className={className} href={CONTACT_URL} target="_blank" rel="noopener noreferrer">{t('pricing.contact')}</a>
    : <span className={className}>{t('pricing.contactText')}</span>;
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

function PlanCard({ plan, interval, promo, onChoose, signedIn }: { plan: CatalogPlan; interval: BillingInterval; promo: boolean; onChoose: () => void; signedIn: boolean }) {
  const t = useT();
  const tier = plan.terms.tier;
  const name = t(`pricing.name_${tier}`);
  const enterprise = tier === 'enterprise';
  const schedule = interval === 'monthly' ? plan.monthly : plan.annual;
  const promotion = interval === 'monthly' ? plan.monthly_promotion : plan.annual_promotion;
  const monthly = interval === 'monthly';
  // Prices are for one unit: a writer's seat (Basic, Pro) or a bundle of ten people (Enterprise).
  const unit = t(plan.terms.unit === 'bundle' ? (monthly ? 'pricing.perBundleMonth' : 'pricing.perBundleYear')
    : plan.terms.unit === 'seat' ? (monthly ? 'pricing.perSeatMonth' : 'pricing.perSeatYear')
      : (monthly ? 'pricing.perMonth' : 'pricing.perYear'));
  const base = schedule ? cycleTotal(schedule.regular, 1) : 0;
  const first = promotion?.trial ? cycleTotal(promotion.trial, 1) : undefined;
  const period = t(interval === 'monthly' ? 'pricing.perMonth' : 'pricing.perYear');
  return <article className={`pricing-card pricing-tier-${tier}`} aria-labelledby={`pricing-${tier}-title`}>
    <div className="pricing-card-head">
      <div>
        <h2 id={`pricing-${tier}-title`}>{name}</h2>
        <p className="pricing-summary">{t(`pricing.summary_${tier}`)}</p>
      </div>
      {promo && tier !== 'free' && <span className="pricing-badge">{interval === 'monthly' ? t('pricing.promoMonthly') : t('pricing.promoAnnual', { percent: plan.annual_promotion_percent })}</span>}
    </div>
    <div className="pricing-price"><strong>{usd(base)}</strong>{tier !== 'free' && <span>{unit}</span>}</div>
    <p className="pricing-first">{promo && first !== undefined
      ? (interval === 'monthly' ? t('pricing.firstMonthFree', { regular: `${usd(base)}${unit}` }) : t('pricing.firstYear', { price: usd(first), regular: `${usd(base)}${unit}` }))
      : interval === 'annual' && tier !== 'free' ? t('pricing.annualSave') : ' '}</p>
    <ul className="pricing-includes">
      <li><strong>{t('pricing.peopleUnlimited')}</strong></li>
      <li className="pricing-unit">{t(`pricing.unit_${tier}`, { size: bytesLabel(plan.terms.storage_bytes), bundle: usd(base), period })}</li>
      {enterprise && <li>{t('pricing.perPerson', { person: usd(perPerson(plan, interval)), period })}</li>}
      {tier !== 'free' && <li>{t('pricing.readersFree')}</li>}
      <li>{t('pricing.includeAgents')}</li>
    </ul>
    {enterprise && <>
      <h3 className="pricing-features-title">{t('pricing.featuresTitle')}</h3>
      <EnterpriseFeatures />
    </>}
    <button className={tier === 'pro' ? 'btn-primary lg' : 'btn-secondary lg'} type="button" disabled={!plan.available} onClick={onChoose}>
      {!plan.available ? t('pricing.unavailable') : tier === 'free' ? t(signedIn ? 'pricing.ctaAuthed' : 'pricing.ctaGuest') : t(signedIn ? 'pricing.ctaChoose' : 'pricing.ctaSignUp', { plan: name })}
    </button>
    {enterprise && <p className="pricing-contact">{t('pricing.contactNote')} <ContactLink /></p>}
  </article>;
}

export function Pricing({ onSignIn }: { onSignIn?: (mode: SignInMode) => void }) {
  const t = useT();
  const me = useMe().data;
  const catalog = useBillingCatalog();
  const { date } = useDateFormat();
  const [interval, setBillingInterval] = useState<BillingInterval>('monthly');
  useEffect(() => { window.scrollTo({ top: 0, left: 0 }); }, []);
  const promo = promotionActive(catalog);
  const choose = (tier: BillingTier) => {
    if (!me) { onSignIn?.('signup'); return; }
    if (tier === 'free') { navigate(`/${encodeURIComponent(me.username)}`); return; }
    navigate(`/settings/billing?tier=${tier satisfies PaidTier}&interval=${interval}`);
  };
  return (
    <div className="landing pricing-page">
      <MarketingHeader onSignIn={onSignIn} page="pricing" />
      <main className="pricing-main">
        <section className="pricing-hero">
          <span className="hero-eyebrow">{t('pricing.eyebrow')}</span>
          <h1>{t('pricing.title')}</h1>
          <p>{t('pricing.subtitle')}</p>
          <div className="auth-tabs pricing-interval" role="group" aria-label={t('pricing.intervalAria')}>
            {(['monthly', 'annual'] as const).map((value) => <button key={value} type="button" className={interval === value ? 'on' : ''} aria-pressed={interval === value} onClick={() => setBillingInterval(value)}>{t(`pricing.${value}`)}</button>)}
          </div>
          {promo && <p className="pricing-notice" role="note">{t('pricing.promoUntil', { date: date(catalog.promotion_until) })}</p>}
        </section>
        <section className="pricing-grid pricing-tiers" aria-label={t('pricing.planAria')}>
          {TIERS.map((tier) => <PlanCard key={tier} plan={planOf(catalog, tier)} interval={interval} promo={promo} signedIn={!!me} onChoose={() => choose(tier)} />)}
        </section>
        <p className="pricing-legal">
          <span>{t('pricing.legalNote')}</span>
          {legalLinksReady() && <>
            {' '}<a href={LEGAL_LINKS.terms} target="_blank" rel="noopener noreferrer">{t('pricing.legalTerms')}</a>
            {' · '}<a href={LEGAL_LINKS.refund} target="_blank" rel="noopener noreferrer">{t('pricing.legalRefund')}</a>
          </>}
        </p>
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
