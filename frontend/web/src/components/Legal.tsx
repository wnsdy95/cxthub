import { Fragment, useEffect } from 'react';
import { arriveAtSection } from '../arrival';
import { LocaleScope, translateLegal, useLegalLanguage, useLocale, usePageLanguage, useT, type LegalKey, type Locale, type Vars } from '../i18n';
import { loadLegal, readerLocale } from '../i18n/messages';
import { LEGAL_DOCUMENTS, LEGAL_EFFECTIVE_DATE, LEGAL_PATHS, OPERATOR, PRIVACY_EFFECTIVE_DATE, legalBlocks, legalDateVars, legalVars, type LegalDocument } from '../legal';
import { AppLink } from './AppLink';
import { ConsentLink } from './ConsentBanner';
import { Note } from './Form';
import { part } from '../onDemand';
import { PRIVACY_EDITIONS, privacyEditionPath, type PrivacyEdition } from '../privacyEditions';
import { NotLoaded } from './OnDemand';
import { MarketingFooter, MarketingLink, PublicBar, type OpenSignIn } from './MarketingChrome';

// The documents are files of their own. A link to one reads it early, as a link to a page of its own does.
for (const lang of ['ko', 'en'] as const) for (const edition of [undefined, ...PRIVACY_EDITIONS]) {
  part((route) => route?.kind === 'legal' && route.edition === edition && (route.lang ?? readerLocale()) === lang, () => loadLegal(lang, edition));
}

/** The article of the terms on personal data, which leads to the privacy policy. */
const PRIVACY_SECTION: LegalKey = 'legal.terms.s11Title';
/** The section of the privacy policy on its changes, which leads to its earlier versions. */
const EDITIONS_SECTION: LegalKey = 'legal.privacy.s12Title';
/** The sections that describe the analytics choice, and offer it again. */
const CONSENT_SECTIONS: readonly string[] = [PRIVACY_SECTION, 'legal.privacy.s8Title'];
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
export const legalVersionPath = (doc: LegalDocument, lang: Locale, edition?: PrivacyEdition) => `${edition ? privacyEditionPath(edition) : LEGAL_PATHS[doc]}?lang=${lang}`;

/**
 * The terms of service, the refund and automatic renewal policy, or the privacy policy, of the hosted service. The Korean version is the
 * original and governs; of the privacy policy, the version more favorable to the reader applies. So either version opens whatever the browser's language is: `lang` names the one asked for. The
 * rest of the bar and the footer stay in the browser's language, as every other page does. `edition` is an earlier version of the
 * privacy policy, as it was published.
 */
export function LegalPage({ doc, edition, lang, onSignIn }: { doc: LegalDocument; edition?: PrivacyEdition; lang?: Locale; onSignIn?: OpenSignIn }) {
  const locale = useLocale();
  const { shown, documents, state } = useLegalLanguage(lang ?? locale, edition);
  usePageLanguage(shown);
  useEffect(() => {
    const end = arriveAtSection();
    if (!end) window.scrollTo({ top: 0, left: 0 });
    return end;
  }, [doc, shown, documents]);
  return (
    <div className="ds doc-page" lang={locale}>
      <PublicBar onSignIn={onSignIn} crumb={<LocaleScope locale={shown}><Crumb doc={doc} /></LocaleScope>} />
      <LocaleScope locale={shown}>{documents ? <Document doc={doc} edition={edition} version={state} /> : <NoDocument doc={doc} failed={state === 'failed'} />}</LocaleScope>
      <MarketingFooter current={edition ? undefined : doc} />
    </div>
  );
}

/** The document's title in the bar, in the document's language and not in the browser's. */
function Crumb({ doc }: { doc: LegalDocument }) {
  const t = useT();
  const locale = useLocale();
  return <span className="app-crumb"><span className="app-crumb-name" lang={locale}>{t(LEGAL_DOCUMENTS[doc].title)}</span></span>;
}

/** The page while its document is read, or when it cannot be. */
function NoDocument({ doc, failed }: { doc: LegalDocument; failed: boolean }) {
  const t = useT();
  return (
    <div className="doc-body">
      <main className="doc" aria-labelledby="legal-title">
        <h1 id="legal-title" className="doc-title">{t(LEGAL_DOCUMENTS[doc].title)}</h1>
        {failed ? <NotLoaded /> : <p role="status">{t('common.loadingLabel')}</p>}
      </main>
    </div>
  );
}

/** `version`: the texts of the version that was asked for, which takes the place of this one when they are read. */
function Document({ doc, edition, version: asked }: { doc: LegalDocument; edition?: PrivacyEdition; version: 'read' | 'reading' | 'failed' }) {
  const t = useT();
  const locale = useLocale();
  const text = (key: LegalKey, vars?: Vars) => translateLegal(locale, key, vars, edition);
  const document = LEGAL_DOCUMENTS[doc];
  const others = (Object.keys(LEGAL_PATHS) as LegalDocument[]).filter((name) => name !== doc);
  const day = (iso: string) => t('legal.effectiveDate', legalDateVars(iso, locale));
  const vars = legalVars(t, locale);
  const version: Locale = locale === 'ko' ? 'en' : 'ko';
  return (
    <div className="doc-body" lang={locale}>
      <nav className="doc-toc" aria-labelledby="doc-toc-title">
        <h2 id="doc-toc-title" className="ds-lbl">{t('legal.onThisPage')}</h2>
        <ol>
          <li><a href="#operator">{t('legal.operatorTitle')}</a></li>
          {document.sections.map(([title]) => <li key={title}><a href={`#${sectionId(title)}`}>{text(title)}</a></li>)}
        </ol>
      </nav>
      <main className="doc" aria-labelledby="legal-title">
        <h1 id="legal-title" className="doc-title">{t(document.title)}</h1>
        <p className="ds-meta">{t('legal.effective', { date: day(edition ?? (doc === 'privacy' ? PRIVACY_EFFECTIVE_DATE : LEGAL_EFFECTIVE_DATE)) })}{doc !== 'privacy' && <><br />{t('legal.deletionEffective', vars)}</>}{doc === 'terms' && <><br />{t('legal.trialEffective', vars)}</>}</p>
        {edition && <Note level="warn" word={t('legal.earlierVersion')}><p>{t('legal.earlierVersionNote')} <MarketingLink to={LEGAL_PATHS[doc]}>{t('legal.presentVersion')}</MarketingLink></p></Note>}
        <p className="doc-lead">{text(document.intro, vars)}</p>
        <Note level="info" word={t('legal.languageNote')} role="note">
          {/* The link is in the words of the reader it is for: English, also on the Korean page. */}
          <p>{t(doc === 'privacy' ? 'legal.privacyTranslationNote' : 'legal.translationNote')} <AppLink href={legalVersionPath(doc, version, edition)} hrefLang={version} lang="en">{t('legal.otherVersion')}</AppLink>{asked === 'reading' && <span role="status"> {t('common.loadingLabel')}</span>}</p>
        </Note>
        {asked === 'failed' && <NotLoaded />}
        <OperatorDetails />
        {document.sections.map(([title, body]) => <section key={title} aria-labelledby={sectionId(title)}>
          <h2 id={sectionId(title)}>{text(title)}</h2>
          <Body text={text(body, vars)} />
          {title === PRIVACY_SECTION && <p><MarketingLink to={LEGAL_PATHS.privacy}>{t(LEGAL_DOCUMENTS.privacy.title)}</MarketingLink></p>}
          {title === EDITIONS_SECTION && !edition && PRIVACY_EDITIONS.map((each) => <p key={each}><MarketingLink to={privacyEditionPath(each)}>{t('legal.readEarlierVersion', { date: day(each) })}</MarketingLink></p>)}
          {CONSENT_SECTIONS.includes(title) && <p><ConsentLink /></p>}
        </section>)}
        <p className="doc-other">
          {others.map((name, index) => <Fragment key={name}>{index > 0 && ' · '}<MarketingLink to={LEGAL_PATHS[name]}>{t(LEGAL_DOCUMENTS[name].title)}</MarketingLink></Fragment>)}
        </p>
      </main>
    </div>
  );
}
