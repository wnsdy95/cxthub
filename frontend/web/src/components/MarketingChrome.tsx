import type { ReactNode } from 'react';
import { useMe } from '../hooks';
import { navigate } from '../route';
import { useT } from '../i18n';
import { Logo } from './Logo';
import { LocaleSwitcher } from './LocaleSwitcher';
import { HeaderActions } from './HeaderActions';
import { AppLink } from './AppLink';
import type { SignInMode } from '../signIn';
import type { AuthSource } from '../telemetry/events';
import { LEGAL_LINKS, legalLinksReady } from '../billing';
import { OPERATOR, ownTermsPage } from '../legal';
import { ConsentLink } from './ConsentBanner';

export type { SignInMode };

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
 * The header of the marketing pages. Every page shows the same links: on the
 * landing page they jump to its sections, elsewhere they open the landing page
 * at that section.
 */
export function MarketingHeader({ onSignIn, page }: { onSignIn?: OpenSignIn; page?: 'landing' | 'pricing' }) {
  const t = useT();
  const me = useMe().data;
  return (
    <header className="landing-header">
      <button className="linkish-logo" onClick={() => navigate('/')} aria-label={t('common.home')}>
        <div className="brand sm"><Logo /></div>
      </button>
      <nav className="landing-nav" aria-label={t('landing.navLabel')}>
        {SECTIONS.map(({ hash, label }) =>
          page === 'landing'
            ? <a key={hash} href={hash}>{t(label)}</a>
            : <MarketingLink key={hash} to={`/${hash}`}>{t(label)}</MarketingLink>,
        )}
        <MarketingLink to="/pricing" current={page === 'pricing'}>{t('landing.navPricing')}</MarketingLink>
      </nav>
      <div className="who">
        <LocaleSwitcher />
        {me ? (
          <HeaderActions user={me} />
        ) : (
          <>
            <button className="ghost" onClick={() => onSignIn?.('login', 'header')}>{t('common.signIn')}</button>
            <button className="btn-primary" onClick={() => onSignIn?.('signup', 'header')}>{t('common.signUp')}</button>
          </>
        )}
      </div>
    </header>
  );
}

/**
 * The footer of the marketing pages. With the terms and the refund policy
 * published, it links to both; when they are this build's own pages, it also
 * shows who operates the service, as the law asks a seller online to.
 */
export function MarketingFooter() {
  const t = useT();
  const legal = legalLinksReady();
  return (
    <footer className="landing-footer">
      <span className="brand sm"><Logo /></span>
      <span>{t('landing.footerTagline')}</span>
      <MarketingLink to="/pricing">{t('landing.navPricing')}</MarketingLink>
      {legal && <a href={LEGAL_LINKS.terms}>{t('pricing.legalTerms')}</a>}
      {legal && <a href={LEGAL_LINKS.refund}>{t('pricing.legalRefund')}</a>}
      <a href="https://github.com/wnsdy95/cxthub" target="_blank" rel="noreferrer">GitHub ↗</a>
      <ConsentLink />
      {legal && ownTermsPage(LEGAL_LINKS.terms) && <p className="landing-footer-operator">
        {t('legal.footerOperator', { name: OPERATOR.name, registration: OPERATOR.registration, address: t('legal.address'), contact: OPERATOR.contact })}
      </p>}
    </footer>
  );
}
