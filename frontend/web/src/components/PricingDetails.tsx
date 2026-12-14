import { ENTERPRISE_FEATURES, LEGAL_LINKS, bytesLabel, legalLinksReady, planOf, type BillingCatalog, type BillingTier } from '../billing';
import { useT } from '../i18n';

const TIERS: BillingTier[] = ['free', 'basic', 'pro', 'enterprise'];

/**
 * What a plan includes, side by side: the price of one unit (as the cards
 * show it), what the plan is bought for, its storage, and Enterprise's
 * features, those the server does not enforce yet marked as coming. Every
 * mark has a word for a screen reader; a table wider than the screen scrolls
 * inside its own box, which the keyboard can reach.
 */
export function PlanComparison({ catalog, prices }: { catalog: BillingCatalog; prices: Record<BillingTier, string> }) {
  const t = useT();
  const mark = (included: boolean) => <span role="img" className={included ? 'pricing-yes' : 'pricing-no'} aria-label={t(included ? 'pricing.tableYes' : 'pricing.tableNo')}>{included ? '✓' : '—'}</span>;
  const same = (text: string) => TIERS.map((tier) => <td key={tier}>{text}</td>);
  return <section className="pricing-matrix-section" aria-labelledby="pricing-compare-title">
    <div className="pricing-section-head">
      <h2 id="pricing-compare-title">{t('pricing.compareTitle')}</h2>
      <p>{t('pricing.compareBody')}</p>
    </div>
    <div className="pricing-matrix-scroll" role="region" tabIndex={0} aria-label={t('pricing.compareTable')}>
      <table className="pricing-matrix">
        <thead>
          <tr>
            <th scope="col"><span className="sr-only">{t('pricing.compareFeature')}</span></th>
            {TIERS.map((tier) => <th scope="col" key={tier}>{t(`pricing.name_${tier}`)}</th>)}
          </tr>
        </thead>
        <tbody>
          <tr><th scope="row">{t('pricing.table_price')}</th>{TIERS.map((tier) => <td key={tier} className="pricing-matrix-price">{prices[tier]}</td>)}</tr>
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
          <tr><th scope="colgroup" colSpan={TIERS.length + 1} className="pricing-matrix-group">{t('pricing.featuresTitle')}</th></tr>
          {ENTERPRISE_FEATURES.map((feature) => <tr key={feature.key}>
            <th scope="row">{t(`pricing.feature_${feature.key}`)}</th>
            <td>{mark(false)}</td><td>{mark(false)}</td><td>{mark(false)}</td>
            <td>{feature.ready ? mark(true) : <span className="pricing-soon">{t('pricing.soon')}</span>}</td>
          </tr>)}
        </tbody>
      </table>
    </div>
  </section>;
}

/** The questions people ask before paying, answered as the terms and the refund policy answer them. */
const QUESTIONS = [
  { id: 'public' },
  { id: 'seats' },
  { id: 'renew', policy: 'refund' },
  { id: 'cancel', policy: 'refund' },
  { id: 'refund', policy: 'refund' },
  { id: 'storage' },
  { id: 'pay', policy: 'terms' },
] as const;

export function PricingFaq() {
  const t = useT();
  const published = legalLinksReady();
  return <section className="pricing-faq" aria-labelledby="pricing-faq-title">
    <h2 id="pricing-faq-title">{t('pricing.faqTitle')}</h2>
    {QUESTIONS.map((question) => <details key={question.id} className="pricing-question">
      <summary>{t(`pricing.faq_${question.id}_q`)}</summary>
      <p>{t(`pricing.faq_${question.id}_a`)}</p>
      {'policy' in question && published && <p className="pricing-question-link">
        <a href={LEGAL_LINKS[question.policy]} target="_blank" rel="noopener noreferrer">{t(question.policy === 'refund' ? 'pricing.legalRefund' : 'pricing.legalTerms')}</a>
      </p>}
    </details>)}
  </section>;
}
