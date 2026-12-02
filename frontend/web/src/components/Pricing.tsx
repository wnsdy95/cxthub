import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import {
  DEFAULT_CATALOG, LEGAL_LINKS, bytesLabel, chargedQuantity, cheapestTier, cycleTotal, legalLinksReady, planOf, promotionSeatCap, regularCost, usd,
  type BillingCatalog, type BillingInterval, type BillingTier, type CatalogPlan, type PaidTier,
} from '../billing';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { navigate } from '../route';
import { MarketingFooter, MarketingHeader, type SignInMode } from './MarketingChrome';
import { useDateFormat } from './SpaceParts';

const TIERS: BillingTier[] = ['free', 'basic', 'pro', 'unlimited'];
const COMPARE_PEOPLE = [1, 2, 3, 5, 8, 10, 11, 17, 18, 25, 40];

/** The price list, from the server when it answers, else the same list built in. */
export function useBillingCatalog(): BillingCatalog {
  const plans = useQuery({ queryKey: ['billing-plans'], queryFn: ({ signal }) => api.billingPlans(signal), retry: false, staleTime: 5 * 60_000 });
  return plans.data ?? DEFAULT_CATALOG;
}

export function promotionActive(catalog: BillingCatalog, now = Date.now()): boolean {
  return catalog.promotion_active && now <= Date.parse(catalog.promotion_until);
}

function PlanCard({ plan, interval, promo, onChoose, signedIn }: { plan: CatalogPlan; interval: BillingInterval; promo: boolean; onChoose: () => void; signedIn: boolean }) {
  const t = useT();
  const tier = plan.terms.tier;
  const name = t(`pricing.name_${tier}`);
  const schedule = interval === 'monthly' ? plan.monthly : plan.annual;
  const promotion = interval === 'monthly' ? plan.monthly_promotion : plan.annual_promotion;
  const unit = tier === 'unlimited' ? t(interval === 'monthly' ? 'pricing.perBundleMonth' : 'pricing.perBundleYear') : t(interval === 'monthly' ? 'pricing.perMonth' : 'pricing.perYear');
  const base = schedule ? cycleTotal(schedule.regular, plan.terms.min_quantity) : 0;
  const extraTier = schedule?.regular.tiers?.[1];
  const extra = tier === 'unlimited' ? `${usd(base)}${t(interval === 'monthly' ? 'pricing.perMonth' : 'pricing.perYear')}` : extraTier ? `${usd(extraTier.cents)}${t(interval === 'monthly' ? 'pricing.perMonth' : 'pricing.perYear')}` : '';
  const first = promotion?.trial ? cycleTotal(promotion.trial, chargedQuantity(promotion, plan.terms.min_quantity)) : undefined;
  const flatOffer = promo && interval === 'annual' && !!promotion?.flat;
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
      <li>{t(`pricing.people_${tier}`, { extra })}</li>
      <li>{tier === 'unlimited' ? t('pricing.storageFair', { size: bytesLabel(plan.terms.storage_bytes) }) : t('pricing.storage', { size: bytesLabel(plan.terms.storage_bytes) })}</li>
      <li>{t('pricing.includeAgents')}</li>
      {tier !== 'free' && <li>{t('pricing.readersFree')}</li>}
      {flatOffer && <li>{t('pricing.flatOffer', { count: plan.terms.included_seats, cap: promotionSeatCap(tier) })}</li>}
    </ul>
    <button className={tier === 'pro' ? 'btn-primary lg' : 'btn-secondary lg'} type="button" disabled={!plan.available} onClick={onChoose}>
      {!plan.available ? t('pricing.unavailable') : tier === 'free' ? t(signedIn ? 'pricing.ctaAuthed' : 'pricing.ctaGuest') : t(signedIn ? 'pricing.ctaChoose' : 'pricing.ctaSignUp', { plan: name })}
    </button>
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
            <h2>{t('pricing.compareTitle')}</h2>
            <p>{t('pricing.compareSubtitle')}</p>
          </div>
          <div className="pricing-compare-wrap">
            <table className="pricing-compare">
              <thead><tr><th scope="col">{t('pricing.comparePeople')}</th>{TIERS.map((tier) => <th key={tier} scope="col">{t(`pricing.name_${tier}`)}</th>)}</tr></thead>
              <tbody>{COMPARE_PEOPLE.map((people) => {
                const best = cheapestTier(catalog, people);
                return <tr key={people}>
                  <th scope="row">{people}</th>
                  {TIERS.map((tier) => {
                    const cents = regularCost(planOf(catalog, tier), 'monthly', people);
                    return <td key={tier} className={best === tier ? 'cheapest' : undefined}>
                      {cents === undefined ? t('pricing.compareNone') : usd(cents)}
                      {best === tier && <span className="pricing-cheapest">{t('pricing.compareCheapest')}</span>}
                    </td>;
                  })}
                </tr>;
              })}</tbody>
            </table>
          </div>
          <div className="pricing-section-head pricing-seats">
            <h2>{t('pricing.seatsTitle')}</h2>
            <p>{t('pricing.seatsBody')}</p>
          </div>
        </section>
      </main>
      <MarketingFooter />
    </div>
  );
}
