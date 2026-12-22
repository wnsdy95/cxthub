import { useEffect } from 'react';
import { useLocale, useT } from '../i18n';
import { LEGAL_DOCUMENTS, LEGAL_EFFECTIVE_DATE, LEGAL_PATHS, OPERATOR, legalBlocks, legalDateVars, legalVars, type LegalDocument } from '../legal';
import { ConsentLink } from './ConsentBanner';
import { MarketingFooter, MarketingHeader, MarketingLink, type OpenSignIn } from './MarketingChrome';

/** The section on personal data, which describes the analytics choice and offers it again. */
const PRIVACY_SECTION = 'legal.terms.s11Title';

function Body({ text }: { text: string }) {
  return <>{legalBlocks(text).map((block, index) => block.list
    ? <ul key={index}>{block.lines.map((line) => <li key={line}>{line}</li>)}</ul>
    : <p key={index}>{block.lines.join(' ')}</p>)}</>;
}

/** Who operates the hosted service, as the law asks a seller online to show. */
export function OperatorDetails() {
  const t = useT();
  return <section className="legal-operator" aria-labelledby="legal-operator">
    <h2 id="legal-operator">{t('legal.operatorTitle')}</h2>
    <dl>
      <dt>{t('legal.operatorName')}</dt><dd>{OPERATOR.name}</dd>
      <dt>{t('legal.operatorAddress')}</dt><dd>{t('legal.address')}</dd>
      <dt>{t('legal.operatorRegistration')}</dt><dd>{OPERATOR.registration}</dd>
      <dt>{t('legal.operatorContact')}</dt><dd><a href={`mailto:${OPERATOR.contact}`}>{OPERATOR.contact}</a></dd>
      <dt>{t('legal.operatorPrivacy')}</dt><dd><a href={`mailto:${OPERATOR.privacy}`}>{OPERATOR.privacy}</a></dd>
    </dl>
  </section>;
}

/** The terms of service, or the refund and automatic renewal policy, of the hosted service. */
export function LegalPage({ doc, onSignIn }: { doc: LegalDocument; onSignIn?: OpenSignIn }) {
  const t = useT();
  const document = LEGAL_DOCUMENTS[doc];
  const other: LegalDocument = doc === 'terms' ? 'refund' : 'terms';
  const note = t('legal.translationNote');
  const [locale] = useLocale();
  const vars = legalVars(t, locale);
  useEffect(() => { window.scrollTo({ top: 0, left: 0 }); }, [doc]);
  return (
    <div className="landing legal-page">
      <MarketingHeader onSignIn={onSignIn} />
      <main className="legal-main">
        <article className="legal-document" aria-labelledby="legal-title">
          <h1 id="legal-title">{t(document.title)}</h1>
          <p className="legal-effective">{t('legal.effective', { date: t('legal.effectiveDate', legalDateVars(LEGAL_EFFECTIVE_DATE, locale)) })}<br />{t('legal.deletionEffective', vars)}</p>
          {note && <p className="legal-note" role="note">{note}</p>}
          <p>{t(document.intro, vars)}</p>
          {document.sections.map(([title, body]) => <section key={title}>
            <h2>{t(title)}</h2>
            <Body text={t(body, vars)} />
            {title === PRIVACY_SECTION && <p><ConsentLink /></p>}
          </section>)}
          <OperatorDetails />
          <p className="legal-other">
            <MarketingLink to={LEGAL_PATHS[other]}>{t(other === 'terms' ? 'pricing.legalTerms' : 'pricing.legalRefund')}</MarketingLink>
          </p>
        </article>
      </main>
      <MarketingFooter />
    </div>
  );
}
