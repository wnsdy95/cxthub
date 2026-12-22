// The first screen of the landing page, on the slab under the public bar. It stands on its own: whatever replaces it needs
// only `onSignIn`, and keeps one clear thing to do (sign up and create a repository) that opens the sign-up form from 'hero'.
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { repositoryCreationPath } from '../route';
import { AppLink } from './AppLink';
import type { OpenSignIn } from './MarketingChrome';

export function LandingHero({ onSignIn }: { onSignIn?: OpenSignIn }) {
  const t = useT();
  const me = useMe().data;
  return (
    <section className="pub-hero is-landing" aria-labelledby="landing-title">
      <div className="pub-in">
        <h1 id="landing-title" className="pub-statement">
          <span className="pub-line"><span>{t('landing.heroTitle1')}</span></span>{' '}
          <span className="pub-line"><span>{t('landing.heroTitle2')}</span></span>
        </h1>
        <div className="pub-hero-do">
          {me ? (
            <>
              <AppLink className="pub-btn pub-btn-slab" href={`/${encodeURIComponent(me.username)}`}>{t('landing.goRepositories')}</AppLink>
              <AppLink className="pub-hero-link" href={repositoryCreationPath()}>{t('landing.createRepository')}</AppLink>
            </>
          ) : (
            <>
              <button type="button" className="pub-btn pub-btn-slab" onClick={() => onSignIn?.('signup', 'hero')}>{t('landing.ctaSignUp')}</button>
              <AppLink className="pub-hero-link" href="/pricing">{t('landing.ctaPricing')}</AppLink>
            </>
          )}
        </div>
      </div>
    </section>
  );
}
