import type { ReactNode } from 'react';
import { useMe } from '../hooks';
import { navigate } from '../route';
import { useT } from '../i18n';
import { Logo } from './Logo';
import { LocaleSwitcher } from './LocaleSwitcher';
import { HeaderActions } from './HeaderActions';
import { AppLink } from './AppLink';
import type { SignInMode } from '../signIn';

export type { SignInMode };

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
export function MarketingHeader({ onSignIn, page }: { onSignIn?: (mode: SignInMode) => void; page?: 'landing' | 'pricing' }) {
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
            <button className="ghost" onClick={() => onSignIn?.('login')}>{t('common.signIn')}</button>
            <button className="btn-primary" onClick={() => onSignIn?.('signup')}>{t('common.signUp')}</button>
          </>
        )}
      </div>
    </header>
  );
}

export function MarketingFooter() {
  const t = useT();
  return (
    <footer className="landing-footer">
      <span className="brand sm"><Logo /></span>
      <span>{t('landing.footerTagline')}</span>
      <MarketingLink to="/pricing">{t('landing.navPricing')}</MarketingLink>
      <a href="https://github.com/wnsdy95/cxthub" target="_blank" rel="noreferrer">GitHub ↗</a>
    </footer>
  );
}
