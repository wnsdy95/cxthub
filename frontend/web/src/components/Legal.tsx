import { useEffect } from 'react';
import { LocaleScope, useLocale, useOtherLanguage, usePageLanguage, useT, type Locale } from '../i18n';
import { loadLocale } from '../i18n/messages';
import { LEGAL_DOCUMENTS, LEGAL_EFFECTIVE_DATE, LEGAL_PATHS, OPERATOR, legalBlocks, legalDateVars, legalVars, type LegalDocument } from '../legal';
import { AppLink } from './AppLink';
import { ConsentLink } from './ConsentBanner';
import { Note } from './Form';
import { part } from '../onDemand';
import { NotLoaded } from './OnDemand';
import { MarketingFooter, MarketingLink, PublicBar, type OpenSignIn } from './MarketingChrome';

// The link to the other version reads its texts early, as a link to a page of its own does.
for (const lang of ['ko', 'en'] as const) part((route) => route?.kind === 'legal' && route.lang === lang, () => loadLocale(lang));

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
  return <section className="ds-box doc-operator" aria-labelledby="operator">
    <h2 id="operator" className="ds-h3">{t('legal.operatorTitle')}</h2>
    <dl className="ds-dl">
      <dt>{t('legal.operatorName')}</dt><dd>{OPERATOR.name}</dd>
      <dt>{t('legal.operatorAddress')}</dt><dd>{t('legal.address')}</dd>
      <dt>{t('legal.operatorRegistration')}</dt><dd className="ds-mono">{OPERATOR.registration}</dd>
      <dt>{t('legal.operatorContact')}</dt><dd><a href={`mailto:${OPERATOR.contact}`}>{OPERATOR.contact}</a></dd>
      <dt>{t('legal.operatorPrivacy')}</dt><dd><a href={`mailto:${OPERATOR.privacy}`}>{OPERATOR.privacy}</a></dd>
    </dl>
  </section>;
}

/** The address of a section inside its document: its number, which a new wording of its title leaves alone. */
const sectionId = (title: string) => title.replace(/^.*\.(s\d+)Title$/, '$1');

/** The address of a document in one language, whatever the browser's is. It can be shared and reloaded; nothing remembers it. */
export const legalVersionPath = (doc: LegalDocument, lang: Locale) => `${LEGAL_PATHS[doc]}?lang=${lang}`;

/**
 * The terms of service, or the refund and automatic renewal policy, of the hosted service. The Korean version is the
 * original and governs, so either version opens whatever the browser's language is: `lang` names the one asked for. The
 * rest of the bar and the footer stay in the browser's language, as every other page does.
 */
export function LegalPage({ doc, lang, onSignIn }: { doc: LegalDocument; lang?: Locale; onSignIn?: OpenSignIn }) {
  const locale = useLocale();
  const { shown, state } = useOtherLanguage(lang ?? locale);
  usePageLanguage(shown);
  useEffect(() => {
    const target = location.hash ? window.document.getElementById(location.hash.slice(1)) : null;
    if (target) target.scrollIntoView();
    else window.scrollTo({ top: 0, left: 0 });
  }, [doc, shown]);
  return (
    <div className="ds doc-page" lang={locale}>
      <PublicBar onSignIn={onSignIn} crumb={<LocaleScope locale={shown}><Crumb doc={doc} /></LocaleScope>} />
      <LocaleScope locale={shown}><Document doc={doc} version={state} /></LocaleScope>
      <MarketingFooter current={doc} />
    </div>
  );
}

/** The document's title in the bar, in the document's language and not in the browser's. */
function Crumb({ doc }: { doc: LegalDocument }) {
  const t = useT();
  const locale = useLocale();
  return <span className="app-crumb"><span className="app-crumb-name" lang={locale}>{t(LEGAL_DOCUMENTS[doc].title)}</span></span>;
}

/** `version`: the texts of the version that was asked for, which takes the place of this one when they are read. */
function Document({ doc, version: asked }: { doc: LegalDocument; version: 'read' | 'reading' | 'failed' }) {
  const t = useT();
  const locale = useLocale();
  const document = LEGAL_DOCUMENTS[doc];
  const other: LegalDocument = doc === 'terms' ? 'refund' : 'terms';
  const vars = legalVars(t, locale);
  const version: Locale = locale === 'ko' ? 'en' : 'ko';
  return (
    <div className="doc-body" lang={locale}>
      <nav className="doc-toc" aria-labelledby="doc-toc-title">
        <h2 id="doc-toc-title" className="ds-lbl">{t('legal.onThisPage')}</h2>
        <ol>
          <li><a href="#operator">{t('legal.operatorTitle')}</a></li>
          {document.sections.map(([title]) => <li key={title}><a href={`#${sectionId(title)}`}>{t(title)}</a></li>)}
        </ol>
      </nav>
      <main className="doc" aria-labelledby="legal-title">
        <h1 id="legal-title" className="doc-title">{t(document.title)}</h1>
        <p className="ds-meta">{t('legal.effective', { date: t('legal.effectiveDate', legalDateVars(LEGAL_EFFECTIVE_DATE, locale)) })}<br />{t('legal.deletionEffective', vars)}</p>
        <p className="doc-lead">{t(document.intro, vars)}</p>
        <Note level="info" word={t('legal.languageNote')} role="note">
          {/* The link is in the words of the reader it is for: English, also on the Korean page. */}
          <p>{t('legal.translationNote')} <AppLink href={legalVersionPath(doc, version)} hrefLang={version} lang="en">{t('legal.otherVersion')}</AppLink>{asked === 'reading' && <span role="status"> {t('common.loadingLabel')}</span>}</p>
        </Note>
        {asked === 'failed' && <NotLoaded />}
        <OperatorDetails />
        {document.sections.map(([title, body]) => <section key={title} aria-labelledby={sectionId(title)}>
          <h2 id={sectionId(title)}>{t(title)}</h2>
          <Body text={t(body, vars)} />
          {title === PRIVACY_SECTION && <p><ConsentLink /></p>}
        </section>)}
        <p className="doc-other">
          <MarketingLink to={LEGAL_PATHS[other]}>{t(other === 'terms' ? 'pricing.legalTerms' : 'pricing.legalRefund')}</MarketingLink>
        </p>
      </main>
    </div>
  );
}
