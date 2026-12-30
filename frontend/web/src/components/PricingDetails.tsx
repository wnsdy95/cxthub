import { ENTERPRISE_FEATURES, LEGAL_LINKS, bytesLabel, contactLink, legalLinksReady, planOf, type BillingCatalog, type BillingTier } from '../billing';
import { useT } from '../i18n';
import type { TrialT } from '../i18n/trial';
import { track } from '../telemetry/events';
import { WideTable } from './WideTable';

const TIERS: BillingTier[] = ['free', 'basic', 'pro', 'enterprise'];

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

/**
 * What a plan includes, side by side: the price of one unit (as the cards
 * show it), what the plan is bought for, its storage, and Enterprise's
 * features, those the server does not enforce yet marked as coming.
 */
export function PlanTable({ catalog, prices }: { catalog: BillingCatalog; prices: Record<BillingTier, string> }) {
  const t = useT();
  const same = (text: string) => TIERS.map((tier) => <td key={tier}>{text}</td>);
  const included = (yes: boolean) => <td className={yes ? undefined : 'is-no'}>{t(yes ? 'pricing.tableYes' : 'pricing.tableNo')}</td>;
  return <WideTable name={t('pricing.compareTable')} className="pub-compare is-pinned">
      <table>
        <caption className="ds-vh">{t('pricing.compareTable')}</caption>
        <thead>
          <tr>
            <th scope="col"><span className="ds-vh">{t('pricing.compareFeature')}</span></th>
            {TIERS.map((tier) => <th scope="col" key={tier}>{t(`pricing.name_${tier}`)}</th>)}
          </tr>
        </thead>
        <tbody>
          <tr><th scope="row">{t('pricing.table_price')}</th>{TIERS.map((tier) => <td key={tier}>{prices[tier]}</td>)}</tr>
          <tr><th scope="row">{t('pricing.table_bought')}</th>{TIERS.map((tier) => <td key={tier}>{t(`pricing.bought_${tier}`)}</td>)}</tr>
          <tr><th scope="row">{t('pricing.table_storage')}</th>{TIERS.map((tier) => {
            const terms = planOf(catalog, tier).terms;
            return <td key={tier}>{terms.storage_limited ? t(`pricing.storage_${tier}`, { size: bytesLabel(terms.storage_bytes) }) : t('pricing.storage_unlimited')}</td>;
          })}</tr>
          <tr><th scope="row">{t('pricing.table_repositories')}</th>{TIERS.map((tier) => <td key={tier}>{t(`pricing.repositories_${tier}`)}</td>)}</tr>
          <tr><th scope="row">{t('pricing.table_teammates')}</th>{same(t('pricing.tableUnlimited'))}</tr>
          <tr><th scope="row">{t('pricing.table_charged')}</th>{TIERS.map((tier) => <td key={tier}>{t(tier === 'free' ? 'pricing.charged_free' : tier === 'enterprise' ? 'pricing.charged_enterprise' : 'pricing.charged_seat')}</td>)}</tr>
          <tr><th scope="row">{t('pricing.table_readers')}</th>{same(t('pricing.tableFree'))}</tr>
          <tr><th scope="row">{t('pricing.table_agents')}</th>{same(t('pricing.tableNoCharge'))}</tr>
        </tbody>
        <tbody>
          <tr className="is-group"><th scope="colgroup" colSpan={TIERS.length + 1}><span>{t('pricing.featuresTitle')}</span></th></tr>
          {ENTERPRISE_FEATURES.map((feature) => <tr key={feature.key}>
            <th scope="row">{t(`pricing.feature_${feature.key}`)}</th>
            {included(false)}{included(false)}{included(false)}
            {feature.ready ? included(true) : <td>{t('pricing.soon')}</td>}
          </tr>)}
        </tbody>
      </table>
    </WideTable>;
}

export function PlanComparison(props: { catalog: BillingCatalog; prices: Record<BillingTier, string> }) {
  const t = useT();
  return <section className="pub-band" aria-labelledby="pricing-compare-title">
    <div className="pub-band-head">
      <h2 id="pricing-compare-title" className="pub-h">{t('pricing.compareTitle')}</h2>
      <p className="pub-after">{t('pricing.compareBody')}</p>
    </div>
    <PlanTable {...props} />
  </section>;
}

/** What each plan counts and what happens past its limit. */
export function PricingRules() {
  const t = useT();
  return <section className="pub-band" aria-labelledby="pricing-rules-title">
    <h2 id="pricing-rules-title" className="ds-vh">{t('pricing.rulesTitle')}</h2>
    <div className="pub-matrix">
      {(['basic', 'spaces', 'storage', 'enterprise'] as const).map((rule) => <section key={rule}>
        <h3 className="pub-h">{t(`pricing.${rule}Title`)}</h3>
        <p>{t(`pricing.${rule}Body`)}</p>
      </section>)}
    </div>
  </section>;
}

/** The questions people ask before paying, answered as the terms and the refund policy answer them. */
const QUESTIONS = [
  { id: 'public' },
  { id: 'seats' },
  { id: 'renew', policy: 'refund', trial: 'faq_renew' },
  { id: 'cancel', policy: 'refund', trial: 'faq_cancel' },
  { id: 'refund', policy: 'refund' },
  { id: 'storage' },
  { id: 'pay', policy: 'terms', trial: 'faq_pay' },
] as const;

/** `tt`: the words about trials, where a plan can be tried. */
export function PricingFaq({ tt }: { tt?: TrialT | null }) {
  const t = useT();
  const published = legalLinksReady();
  return <section className="pub-band" aria-labelledby="pricing-faq-title">
    <div className="pub-band-head"><h2 id="pricing-faq-title" className="pub-h">{t('pricing.faqTitle')}</h2></div>
    <div className="pub-matrix">
      {tt && <section>
        <h3 className="pub-h">{tt('faq_q')}</h3>
        <p>{tt('faq_a')}</p>
      </section>}
      {QUESTIONS.map((question) => <section key={question.id}>
        <h3 className="pub-h">{t(`pricing.faq_${question.id}_q`)}</h3>
        <p>{t(`pricing.faq_${question.id}_a`)}{tt && 'trial' in question && ` ${tt(question.trial)}`}</p>
        {'policy' in question && published && <p>
          <a href={LEGAL_LINKS[question.policy]} target="_blank" rel="noopener noreferrer">{t(question.policy === 'refund' ? 'pricing.legalRefund' : 'pricing.legalTerms')}</a>
        </p>}
      </section>)}
      <section>
        <h3 className="pub-h">{t('pricing.contactNote')}</h3>
        <p><ContactLink /></p>
      </section>
    </div>
  </section>;
}
