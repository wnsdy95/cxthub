import { useEffect, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import {
  DEFAULT_CATALOG, ENTERPRISE_FEATURES, LEGAL_LINKS, bytesLabel, canSubscribe, cycleTotal, isTrying, legalLinksReady, perPerson, placesFor, planOf, tierFor, usd,
  type BillingCatalog, type BillingInterval, type BillingSpace, type BillingTier, type CatalogPlan, type PaidTier,
} from '../billing';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { useTrialT, type TrialT } from '../i18n/trial';
import { checkoutPath, forgetChoice, rememberChoice, takeChoice, type PlanChoice } from '../pricingChoice';
import { accountCreationPath, accountPath, navigate, repositoryCreationPath } from '../route';
import { AppLink } from './AppLink';
import { BarMenu } from './BarMenu';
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
export type Offer = 'open' | 'pending' | 'closed';
export function offerOf(plan: CatalogPlan, state: CatalogState): Offer {
  if (plan.terms.tier === 'free') return plan.available ? 'open' : 'closed';
  if (state === 'loading') return 'pending';
  return state === 'ready' && plan.available ? 'open' : 'closed';
}

/**
 * The same for who is here: signed in, a paid plan opens the list of the places it can be bought for, so nothing can be
 * chosen until those are read. Where they cannot be read (`spaces` stays undefined), the billing page says what is so.
 */
function useOffers(catalog: BillingCatalog, state: CatalogState, signedIn: boolean): { offers: Offer[]; spaces?: BillingSpace[]; reading: boolean } {
  const offers = TIERS.map((tier) => offerOf(planOf(catalog, tier), state));
  const sold = TIERS.some((tier, at) => tier !== 'free' && offers[at] === 'open');
  const mine = useQuery({ queryKey: ['billing'], queryFn: ({ signal }) => api.billing(signal), enabled: signedIn && sold, retry: false });
  const reading = signedIn && (state === 'loading' || mine.isLoading);
  return { offers: offers.map((offer, at) => (reading && TIERS[at] !== 'free' && offer === 'open' ? 'pending' : offer)), spaces: signedIn ? mine.data?.spaces : undefined, reading };
}

/** Whether the server lists a plan: also while the places it can be bought for are still read. */
const isSold = (offer: Offer) => offer !== 'closed';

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

/** The places a signed-in reader manages, under the button of a plan: one that has it already is grey and says so. */
function PlacePicker({ tier, spaces, choice, look, openAt, tt }: { tier: PaidTier; spaces: BillingSpace[]; choice: PlanChoice; look: string; openAt: boolean; tt?: TrialT | null }) {
  const t = useT();
  const { date } = useDateFormat();
  const plan = t(`pricing.name_${tier}`);
  const places = placesFor(spaces, tier);
  const says = { subscribed: t('billing.status_ACTIVE'), stopped: t('billing.status_SUSPENDED'), public: t('billing.publicLabel') };
  return <BarMenu wide={look} openAt={openAt} label={t('pricing.places', { plan })} trigger={<>{t('pricing.ctaChoose', { plan })}<svg className="ds-icon" viewBox="0 0 16 16" aria-hidden="true"><path d="M3 6l5 5 5-5" /></svg></>}>
    {places.length === 0 && <p className="app-menu-note">{t(`pricing.noPlace_${tier}`)}</p>}
    {places.length > 0 && <ul>
      {places.map(({ space, state }) => {
        const name = <span><code>{space.slug}</code>{tier === 'pro' && ` \u00b7 ${t(`billing.kind_${space.kind}`)}`}</span>;
        if (state === 'open') return <li key={space.subject.id}><AppLink href={checkoutPath(choice, space.subject)} onClick={() => track('plan_selected', { plan: tier, billing_period: choice.interval, signed_in: true })}>{name}{isTrying(space) ? tt && <small>{tt('badge')}</small> : space.subscription?.status === 'CANCELLED' && <small>{t('billing.status_CANCELLED')}</small>}</AppLink></li>;
        return <li key={space.subject.id}><span className="app-menu-off">{name}<small>{state === 'given' ? t('pricing.givenUntil', { date: date(space.subscription!.current_period_end!) })
          : state !== 'covered' ? says[state] : space.covered_by === 'operator' ? t('billing.operatorGrant') : t('pricing.within', { plan: t(`pricing.name_${space.covered_by!}`) })}</small></span></li>;
      })}
    </ul>}
    <ul>
      <li><AppLink href={tier === 'basic' ? repositoryCreationPath() : accountCreationPath(tier === 'pro' ? 'organizations' : 'enterprises')}>{t(tier === 'basic' ? 'createMenu.repository' : tier === 'pro' ? 'createMenu.organization' : 'createMenu.enterprise')}</AppLink></li>
      {places.some(({ space }) => space.entitlement.tier === tier) && <li><AppLink href={accountPath('billing')}>{t('pricing.manage')}</AppLink></li>}
    </ul>
  </BarMenu>;
}

/** What a year costs against twelve months at the monthly price: a month of it beside the monthly price, what is charged, and what that saves. */
function YearPrice({ plan, offered }: { plan: CatalogPlan; offered: boolean }) {
  const t = useT();
  const { base: month, unit } = priceParts(plan, 'monthly', t);
  const { base: year, unit: perYear } = priceParts(plan, 'annual', t);
  const first = offered && plan.annual_promotion?.trial ? cycleTotal(plan.annual_promotion.trial, 1) : undefined;
  const charged = first ?? year, twelve = month * 12;
  return <>
    <p className="pub-price" data-part="price">{usd(Math.round(charged / 12))}<small>{unit}</small> {charged < twelve && <s><span className="ds-vh">{t('pricing.monthlyPrice')} </span>{usd(month)}</s>}</p>
    <div data-part="first">
      <p>{first === undefined ? t('pricing.yearCharged', { price: `${usd(year)}${perYear}` }) : t('pricing.firstYear', { price: usd(first), regular: `${usd(year)}${perYear}` })}</p>
      {charged < twelve && <p data-part="saved"><b>{t(first === undefined ? 'pricing.yearSaved' : 'pricing.firstYearSaved', { saved: usd(twelve - charged), twelve: usd(twelve) })}</b></p>}
    </div>
  </>;
}

function PlanCard({ plan, interval, promo, offer, onChoose, signedIn, picker, tt, onTry }: { plan: CatalogPlan; interval: BillingInterval; promo: boolean; offer: Offer; onChoose: () => void; signedIn: boolean; /** The list of places it can be bought for, in the button's place. */ picker?: (look: string) => ReactNode; /** The words about trials, where a plan can be tried. */ tt?: TrialT | null; onTry: () => void }) {
  const t = useT();
  const tier = plan.terms.tier;
  // The launch offer is for a plan that can be bought: none is promised on one that cannot.
  const offered = promo && isSold(offer);
  const name = t(`pricing.name_${tier}`);
  const enterprise = tier === 'enterprise';
  // Prices are for one unit: a seat (Basic, Pro) or a bundle of ten people (Enterprise).
  const { base, unit } = priceParts(plan, interval, t);
  const period = t(interval === 'monthly' ? 'pricing.perMonth' : 'pricing.perYear');
  const look = tier === 'pro' ? 'pub-btn pub-btn-ink' : 'pub-btn pub-btn-line';
  const button = picker ? picker(look) : <button className={look} type="button" disabled={offer !== 'open'} onClick={onChoose}>
    {offer === 'closed' ? t('pricing.unavailable') : tier === 'free' ? t(signedIn ? 'pricing.ctaAuthed' : 'pricing.ctaGuest') : t(signedIn ? 'pricing.ctaChoose' : 'pricing.ctaSignUp', { plan: name })}
  </button>;
  return <article className="pub-plan" data-tier={tier} aria-labelledby={`pricing-${tier}-title`}>
    <div className="pub-plan-head">
      <h2 id={`pricing-${tier}-title`} className="pub-h">{name}</h2>
      {offered && tier !== 'free' && <span className="ds-b" data-part="offer">{interval === 'monthly' ? t('pricing.promoMonthly') : t('pricing.promoAnnual', { percent: plan.annual_promotion_percent })}</span>}
    </div>
    <p>{t(`pricing.summary_${tier}`)}</p>
    {interval === 'annual' && tier !== 'free' ? <YearPrice plan={plan} offered={offered} /> : <>
      <p className="pub-price" data-part="price">{usd(base)}{tier !== 'free' && <small>{unit}</small>}</p>
      <p data-part="first">{offered && plan.monthly_promotion?.trial ? t('pricing.firstMonthFree', { regular: `${usd(base)}${unit}` }) : ''}</p>
    </>}
    {tt && plan.trial_days && isSold(offer) ? <div className="pub-plan-try">
      {button}
      <button type="button" className="ds-quiet" onClick={onTry}>{tt('cardTry', { days: plan.trial_days })}<span className="ds-vh"> ({name})</span></button>
      <p className="ds-meta">{tt('noCard')}</p>
    </div> : button}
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
  // page opens again and goes on to that plan's checkout where only one place
  // can buy it, else shows the places. Coming here signed out (Back from the
  // sign-in card) drops a choice nobody followed.
  const signedInAs = me?.id;
  const [kept, setKept] = useState<PlanChoice | null>(null);
  useEffect(() => {
    if (!signedInAs) { forgetChoice(); return; }
    const choice = takeChoice();
    if (choice) { setKept(choice); setBillingInterval(choice.interval); }
  }, [signedInAs]);
  const prices = priceTexts(catalog, interval, t);
  const { offers, spaces, reading } = useOffers(catalog, state, !!me);
  useEffect(() => {
    if (!kept || (reading && !kept.trial)) return;
    // The form of a trial asks what it is for.
    if (kept.trial) { navigate(checkoutPath(kept)); return; }
    const able = spaces ? placesFor(spaces, kept.tier).filter((place) => place.state === 'open') : [];
    if (able.length < 2) navigate(checkoutPath(kept, able[0]?.space.subject));
  }, [kept, reading, spaces]);
  const tt = useTrialT(catalog.plans.some((plan) => plan.trial_days));
  // The launch offer is announced only while a plan that has it can be bought, and to who can still have it.
  const promo = state === 'ready' && promotionActive(catalog);
  const able = (spaces ?? []).filter(canSubscribe);
  const offeredFor = (tier: BillingTier) => {
    const own = able.filter((space) => tierFor(space) === tier);
    return promo && (!able.length || (own.length ? own : able).some((space) => space.promotion_eligible));
  };
  const follow = (choice: PlanChoice) => {
    if (me) { navigate(checkoutPath(choice)); return; }
    if (!onSignIn) return;
    rememberChoice(choice);
    onSignIn('signup', 'pricing_plan');
  };
  const choose = (tier: BillingTier) => {
    track('plan_selected', { plan: tier, billing_period: interval, signed_in: !!me });
    if (tier === 'free') {
      if (me) navigate(`/${encodeURIComponent(me.username)}`);
      else onSignIn?.('signup', 'pricing_plan');
      return;
    }
    follow({ tier, interval });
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
              {offers.some((offer, i) => TIERS[i] !== 'free' && isSold(offer) && offeredFor(TIERS[i]!)) && <p data-part="launch-offer">{t('pricing.promoUntil', { date: dateTime(catalog.promotion_until) })}</p>}
            </div>
          </section>
          <section className="pub-plans" aria-label={t('pricing.planAria')}>
            {TIERS.map((tier, i) => <PlanCard key={tier} plan={planOf(catalog, tier)} interval={interval} promo={offeredFor(tier)} offer={offers[i]!} signedIn={!!me} onChoose={() => choose(tier)}
              picker={tier !== 'free' && spaces && offers[i] === 'open' ? (look) => <PlacePicker tier={tier} spaces={spaces} choice={{ tier, interval }} look={look} openAt={!kept?.trial && kept?.tier === tier} tt={tt} /> : undefined}
              tt={tt} onTry={() => { if (tier !== 'free') follow({ tier, interval, trial: true }); }} />)}
          </section>
          <p className="pub-legal">
            {t('pricing.legalNote')}{tt && ` ${tt('legalNote')}`}
            {legalLinksReady() && <>
              {' '}<a href={LEGAL_LINKS.terms} target="_blank" rel="noopener noreferrer">{t('pricing.legalTerms')}</a>
              {' · '}<a href={LEGAL_LINKS.refund} target="_blank" rel="noopener noreferrer">{t('pricing.legalRefund')}</a>
            </>}
          </p>
          <PricingRules />
          <PlanComparison catalog={catalog} prices={prices} />
          <PricingFaq tt={tt} />
        </div>
      </main>
      <MarketingFooter current="pricing" />
    </div>
  );
}
