// The page for an address the app does not know.
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { navigate } from '../route';
import type { SignInMode } from '../signIn';
import { MarketingFooter, MarketingHeader } from './MarketingChrome';

export function NotFound({ onSignIn }: { onSignIn?: (mode: SignInMode) => void }) {
  const t = useT();
  const me = useMe().data;
  return (
    <div className="landing not-found-page">
      <MarketingHeader onSignIn={onSignIn} />
      <main className="not-found">
        <span className="hero-eyebrow">404</span>
        <h1>{t('common.pageNotFound')}</h1>
        <p>{t('common.notFoundBody')}</p>
        <div className="landing-actions">
          {me && (
            <button className="btn-primary lg" onClick={() => navigate(`/${encodeURIComponent(me.username)}`)}>
              {t('landing.goRepositories')}
            </button>
          )}
          <button className={me ? 'landing-secondary lg' : 'btn-primary lg'} onClick={() => navigate('/')}>
            {t('common.home')}
          </button>
        </div>
      </main>
      <MarketingFooter />
    </div>
  );
}
