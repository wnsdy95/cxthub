import type { ReactNode } from 'react';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { HeaderActions } from './HeaderActions';
import { AppBar, BarRoom } from './AppBar';
import { AppLink } from './AppLink';
import { OutMark } from './OutMark';
import { ThemeToggle } from './ThemeToggle';
import type { SignInMode } from '../signIn';
import type { AuthSource } from '../telemetry/events';
import { LEGAL_LINKS, legalLinksReady } from '../billing';
import { LEGAL_PATHS, OPERATOR, ownTermsPage, type LegalDocument } from '../legal';
import { ConsentLink } from './ConsentBanner';

export type { SignInMode };

export const SOURCE_URL = 'https://github.com/wnsdy95/cxthub';

/** Opens the sign-in card in a form, saying which button opened it (product analytics, telemetry/events.ts). */
export type OpenSignIn = (mode: SignInMode, source?: AuthSource) => void;

export function MarketingLink({ to, current, children }: { to: string; current?: boolean; children: ReactNode }) {
  return <AppLink href={to} aria-current={current ? 'page' : undefined}>{children}</AppLink>;
}

/** The sections of the landing page the header links to. */
const SECTIONS = [
  { hash: '#workflow', label: 'landing.navWorkflow' },
  { hash: '#timeline', label: 'landing.navProduct' },
  { hash: '#security', label: 'landing.navSecurity' },
] as const;

/**
 * The header of the landing and pricing pages, on the slab. Both show the same links: on the landing page they jump to its
 * sections, on the pricing page they open the landing page at that section.
 */
export function MarketingHeader({ onSignIn, page }: { onSignIn?: OpenSignIn; page: 'landing' | 'pricing' }) {
  const t = useT();
  const me = useMe().data;
  return (
    <header className="pub-bar">
      <div className="pub-in pub-bar-row">
        <AppLink className="pub-wordmark" href="/" aria-label={`CXTHub, ${t('common.home')}`}>CXTHub</AppLink>
        <nav className="pub-nav" aria-label={t('landing.navLabel')}>
          {SECTIONS.map(({ hash, label }) =>
            page === 'landing'
              ? <a key={hash} href={hash}><span>{t(label)}</span></a>
              : <MarketingLink key={hash} to={`/${hash}`}><span>{t(label)}</span></MarketingLink>,
          )}
          <MarketingLink to="/pricing" current={page === 'pricing'}><span>{t('landing.navPricing')}</span></MarketingLink>
        </nav>
        <div className="pub-bar-do">
          {me ? <HeaderActions user={me} /> : (
            <>
              <button type="button" className="pub-signin" onClick={() => onSignIn?.('login', 'header')}><span>{t('common.signIn')}</span></button>
              <button type="button" className="pub-btn pub-btn-slab" onClick={() => onSignIn?.('signup', 'header')}>{t('common.signUp')}</button>
            </>
          )}
        </div>
        <ThemeToggle />
      </div>
    </header>
  );
}

/** The app's own bar on a public page that is not selling anything: a legal document, an address nobody knows. */
export function PublicBar({ onSignIn, crumb, known = true }: { onSignIn?: OpenSignIn; crumb?: ReactNode; /** False while it is not known who is here: the bar offers nothing yet. */ known?: boolean }) {
  const t = useT();
  const me = useMe().data;
  return (
    <AppBar word home="/" crumb={crumb}>
      {me ? <HeaderActions user={me} /> : !known ? <BarRoom /> : (
        <>
          <button type="button" className="app-bar-btn" onClick={() => onSignIn?.('login', 'header')}>{t('common.signIn')}</button>
          <button type="button" className="app-bar-btn is-main" onClick={() => onSignIn?.('signup', 'header')}>{t('common.signUp')}</button>
        </>
      )}
    </AppBar>
  );
}

/**
 * The footer of the public pages. With the terms and the refund policy
 * published, it links to both; when they are this build's own pages, it also
 * shows who operates the service, as the law asks a seller online to.
 */
export function MarketingFooter({ current }: { current?: LegalDocument | 'pricing' | 'guide' }) {
  const t = useT();
  const legal = legalLinksReady();
  const here = (page: string) => (current === page ? 'page' as const : undefined);
  return (
    <footer className="pub-foot ds">
      <div className="pub-in pub-foot-row">
        <span className="pub-mark" aria-hidden="true" />
        <div>
          <p className="pub-foot-name">CXTHub</p>
          <p>{t('landing.footerTagline')}</p>
          {legal && ownTermsPage(LEGAL_LINKS.terms) && <p className="pub-operator">
            {t('legal.footerOperator', { name: OPERATOR.name, registration: OPERATOR.registration, address: t('legal.address'), contact: OPERATOR.contact })}
          </p>}
        </div>
        <ul>
          <li><MarketingLink to="/pricing" current={current === 'pricing'}>{t('landing.navPricing')}</MarketingLink></li>
          <li><MarketingLink to="/guide" current={current === 'guide'}>{t('landing.guide')}</MarketingLink></li>
          {legal && <li><a href={LEGAL_LINKS.terms} aria-current={here('terms')}>{t('pricing.legalTerms')}</a></li>}
          {legal && <li><a href={LEGAL_LINKS.refund} aria-current={here('refund')}>{t('pricing.legalRefund')}</a></li>}
          {legal && ownTermsPage(LEGAL_LINKS.terms) && <li><a href={LEGAL_PATHS.privacy} aria-current={here('privacy')}>{t('pricing.legalPrivacy')}</a></li>}
          <li><a href={SOURCE_URL} target="_blank" rel="noreferrer">GitHub <OutMark /></a></li>
          <li><ConsentLink /></li>
        </ul>
      </div>
    </footer>
  );
}
