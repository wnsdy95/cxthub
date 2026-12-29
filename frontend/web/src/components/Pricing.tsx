import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import {
  DEFAULT_CATALOG, ENTERPRISE_FEATURES, LEGAL_LINKS, bytesLabel, cycleTotal, isSubscribed, legalLinksReady, perPerson, planOf, usd,
  type BillingCatalog, type BillingInterval, type BillingTier, type CatalogPlan,
} from '../billing';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { checkoutPath, forgetChoice, rememberChoice, takeChoice } from '../pricingChoice';
import { accountPath, navigate } from '../route';
import { AppLink } from './AppLink';
import { MarketingFooter, MarketingHeader, type OpenSignIn } from './MarketingChrome';
import { ContactLink, PlanComparison, PricingFaq, PricingRules } from './PricingDetails';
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

/**
 * Whether a plan can be chosen now. Free always can. A paid plan can only when
 * the server's own price list says it is available; until the server has
 * answered it is pending, and when it cannot answer it is not offered, so the
 * page never promises a plan that checkout would refuse.
 */
export type Offer = 'open' | 'pending' | 'closed' | 'subscribed';
export function offerOf(plan: CatalogPlan, state: CatalogState): Offer {
  if (plan.terms.tier === 'free') return plan.available ? 'open' : 'closed';
  if (state === 'loading') return 'pending';
  return state === 'ready' && plan.available ? 'open' : 'closed';
}

/**
 * The same for who is here: signed in, a plan they are subscribed to, with nothing else to buy it for, is not offered
 * again. Until their plans are read nothing can be chosen; where they cannot be read, the billing page says what is so.
 */
function useOffers(catalog: BillingCatalog, state: CatalogState, signedIn: boolean): Offer[] {
  const offers = TIERS.map((tier) => offerOf(planOf(catalog, tier), state));
  const sold = TIERS.some((tier, at) => tier !== 'free' && offers[at] === 'open');
  const mine = useQuery({ queryKey: ['billing'], queryFn: ({ signal }) => api.billing(signal), enabled: signedIn && sold, retry: false });
  return offers.map((offer, at) => {
    const tier = TIERS[at]!;
    if (!signedIn || tier === 'free' || offer !== 'open') return offer;
    return mine.isLoading ? 'pending' : mine.data && isSubscribed(mine.data.spaces, tier) ? 'subscribed' : 'open';
  });
}

/** Whether the server lists a plan that this reader does not have: also while their plans are still read. */
const isSold = (offer: Offer) => offer === 'open' || offer === 'pending';

export function promotionActive(catalog: BillingCatalog, now = Date.now()): boolean {
  return catalog.promotion_active && now <= Date.parse(catalog.promotion_until);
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
  const offered = promo && isSold(offer);
  const name = t(`pricing.name_${tier}`);
  const enterprise = tier === 'enterprise';
  const promotion = interval === 'monthly' ? plan.monthly_promotion : plan.annual_promotion;
  // Prices are for one unit: a seat (Basic, Pro) or a bundle of ten people (Enterprise).
  const { base, unit } = priceParts(plan, interval, t);
  const first = promotion?.trial ? cycleTotal(promotion.trial, 1) : undefined;
  const period = t(interval === 'monthly' ? 'pricing.perMonth' : 'pricing.perYear');
  return <article className="pub-plan" data-tier={tier} aria-labelledby={`pricing-${tier}-title`}>
    <div className="pub-plan-head">
      <h2 id={`pricing-${tier}-title`} className="pub-h">{name}</h2>
      {offered && tier !== 'free' && <span className="ds-b" data-part="offer">{interval === 'monthly' ? t('pricing.promoMonthly') : t('pricing.promoAnnual', { percent: plan.annual_promotion_percent })}</span>}
    </div>
    <p>{t(`pricing.summary_${tier}`)}</p>
    <p className="pub-price" data-part="price">{usd(base)}{tier !== 'free' && <small>{unit}</small>}</p>
    <p data-part="first">{offer === 'subscribed' ? <AppLink href={accountPath('billing')}>{t('pricing.manage')}</AppLink> : offered && first !== undefined
      ? (interval === 'monthly' ? t('pricing.firstMonthFree', { regular: `${usd(base)}${unit}` }) : t('pricing.firstYear', { price: usd(first), regular: `${usd(base)}${unit}` }))
      : interval === 'annual' && tier !== 'free' ? t('pricing.annualSave') : ''}</p>
    <button className={tier === 'pro' ? 'pub-btn pub-btn-ink' : 'pub-btn pub-btn-line'} type="button" disabled={offer !== 'open'} onClick={onChoose}>
      {offer === 'closed' ? t('pricing.unavailable') : offer === 'subscribed' ? t('billing.status_ACTIVE') : tier === 'free' ? t(signedIn ? 'pricing.ctaAuthed' : 'pricing.ctaGuest') : t(signedIn ? 'pricing.ctaChoose' : 'pricing.ctaSignUp', { plan: name })}
    </button>
    <div className="pub-plan-more">
      <h3 className="ds-lbl">{t(`pricing.bought_${tier}`)}</h3>
      <ul className="pub-list" data-part="includes">
        <li><b>{t('pricing.peopleUnlimited')}</b></li>
        {tier === 'free' && <li>{t('pricing.publicFreeShort')}</li>}
        <li data-part="unit">{t(`pricing.unit_${tier}`, { size: bytesLabel(plan.terms.storage_bytes), bundle: usd(base), period })}</li>
        {enterprise && <li>{t('pricing.perPerson', { person: usd(perPerson(plan, interval)), period })}</li>}
        {(tier === 'basic' || tier === 'pro') && <li>{t('pricing.seatMeans')}</li>}
        {tier !== 'free' && <li>{t('pricing.readersFree')}</li>}
        <li>{t('pricing.includeAgents')}</li>
      </ul>
      {enterprise && <>
        <h3 className="ds-lbl">{t('pricing.featuresTitle')}</h3>
        <ul className="pub-list" data-part="features">
          {ENTERPRISE_FEATURES.map((f) => <li key={f.key}>{t(`pricing.feature_${f.key}`)}{!f.ready && <> <span className="ds-b">{t('pricing.soon')}</span></>}</li>)}
        </ul>
        <p data-part="contact">{t('pricing.contactNote')} <ContactLink /></p>
      </>}
    </div>
  </article>;
}

/** Each plan's price in words, for the comparison. */
export function priceTexts(catalog: BillingCatalog, interval: BillingInterval, t: ReturnType<typeof useT>): Record<BillingTier, string> {
  return Object.fromEntries(TIERS.map((tier) => {
    const { base, unit } = priceParts(planOf(catalog, tier), interval, t);
    return [tier, tier === 'free' ? usd(0) : `${usd(base)}${unit}`];
  })) as Record<BillingTier, string>;
}

export function Pricing({ onSignIn }: { onSignIn?: OpenSignIn }) {
  const t = useT();
  const me = useMe().data;
  const { catalog, state } = useBillingCatalogState();
  const { dateTime } = useDateFormat();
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
  const prices = priceTexts(catalog, interval, t);
  const offers = useOffers(catalog, state, !!me);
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
    <div className="ds pub">
      <MarketingHeader onSignIn={onSignIn} page="pricing" />
      <main>
        <section className="pub-hero" aria-labelledby="pricing-title">
          <div className="pub-in"><h1 id="pricing-title" className="pub-statement">{t('pricing.title')}</h1></div>
        </section>
        <div className="pub-in">
          <section className="pub-band pub-thirds pub-terms" aria-label={t('pricing.eyebrow')}>
            <div>
              <p>{t('pricing.subtitle')}</p>
              <p className="pub-after">{t('pricing.publicFree')}</p>
            </div>
            <div>
              <fieldset className="pub-interval">
                <legend className="ds-lbl">{t('pricing.intervalAria')}</legend>
                <div className="ds-seg">
                  {(['monthly', 'annual'] as const).map((value) => (
                    <label key={value}>
                      <input type="radio" name="pricing-interval" value={value} checked={interval === value}
                        onChange={() => { track('billing_period_toggled', { billing_period: value }); setBillingInterval(value); }} />
                      <span>{t(`pricing.${value}`)}{value === 'annual' && <> · <b>{t('pricing.annualSave')}</b></>}</span>
                    </label>
                  ))}
                </div>
              </fieldset>
            </div>
            <div>
              {promo && offers.some((offer, i) => TIERS[i] !== 'free' && isSold(offer)) && <p data-part="launch-offer">{t('pricing.promoUntil', { date: dateTime(catalog.promotion_until) })}</p>}
            </div>
          </section>
          <section className="pub-plans" aria-label={t('pricing.planAria')}>
            {TIERS.map((tier, i) => <PlanCard key={tier} plan={planOf(catalog, tier)} interval={interval} promo={promo} offer={offers[i]!} signedIn={!!me} onChoose={() => choose(tier)} />)}
          </section>
          <p className="pub-legal">
            {t('pricing.legalNote')}
            {legalLinksReady() && <>
              {' '}<a href={LEGAL_LINKS.terms} target="_blank" rel="noopener noreferrer">{t('pricing.legalTerms')}</a>
              {' · '}<a href={LEGAL_LINKS.refund} target="_blank" rel="noopener noreferrer">{t('pricing.legalRefund')}</a>
            </>}
          </p>
          <PricingRules />
          <PlanComparison catalog={catalog} prices={prices} />
          <PricingFaq />
        </div>
      </main>
      <MarketingFooter current="pricing" />
    </div>
  );
}
