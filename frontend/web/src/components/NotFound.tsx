// The page for an address the app does not know.
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import type { OpenSignIn } from './MarketingChrome';
import { MarketingFooter, PublicBar } from './MarketingChrome';

export function NotFound({ onSignIn }: { onSignIn?: OpenSignIn }) {
  const t = useT();
  const me = useMe().data;
  return (
    <div className="ds doc-page not-found-page">
      <PublicBar onSignIn={onSignIn} />
      <main className="not-found">
        <p className="ds-big">404</p>
        <h1>{t('common.pageNotFound')}</h1>
        <p className="ds-soft ds-read">{t('common.notFoundBody')}</p>
        <div className="ds-row">
          {me && <AppLink className="ds-btn ds-btn-1 ds-btn-l" href={`/${encodeURIComponent(me.username)}`}>{t('landing.goRepositories')}</AppLink>}
          <AppLink className={`ds-btn ds-btn-l${me ? '' : ' ds-btn-1'}`} href="/">{t('common.home')}</AppLink>
        </div>
      </main>
      <MarketingFooter />
    </div>
  );
}
