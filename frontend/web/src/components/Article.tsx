// The page of an article (/guide/<slug>). It is read with its text, and only when it is opened (parts.ts).
import { readArticle } from '../articleText';
import type { ArticleSlug } from '../articles';
import type { GuideList } from '../guide';
import { guidePath } from '../guidePages';
import { useMe } from '../hooks';
import { useLocale, usePageLanguage, useT } from '../i18n';
import { AppLink } from './AppLink';
import { ArticleText } from './ArticleText';
import { useArrival } from './GuideFrame';
import { MarketingFooter, PublicBar, type OpenSignIn } from './MarketingChrome';

export function articleIn(slug: ArticleSlug, source: string, list: GuideList) {
  const text = readArticle(source);
  return function ArticlePage({ onSignIn }: { onSignIn?: OpenSignIn }) {
    const t = useT();
    const locale = useLocale();
    const known = useMe().isFetched;
    usePageLanguage('en');
    useArrival();
    return (
      <div className="ds doc-page" lang={locale}>
        <PublicBar onSignIn={onSignIn} known={known} crumb={<nav className="app-crumb" aria-label={t('common.currentLocation')}><AppLink className="app-crumb-owner" href={guidePath()}>{t('landing.guide')}</AppLink></nav>} />
        <ArticleText slug={slug} text={text} list={list} />
        <MarketingFooter />
      </div>
    );
  };
}
