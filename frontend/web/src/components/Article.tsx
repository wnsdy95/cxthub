// The page of an article (/guide/<slug>). It is read with its text, and only when it is opened (parts.ts).
import { useEffect } from 'react';
import { arriveAtSection, wasThere } from '../arrival';
import { readArticle } from '../articleText';
import type { ArticleSlug } from '../articles';
import { useMe } from '../hooks';
import { useLocale, usePageLanguage, useT } from '../i18n';
import { AppLink } from './AppLink';
import { ArticleText } from './ArticleText';
import { MarketingFooter, PublicBar, type OpenSignIn } from './MarketingChrome';

export function articleIn(slug: ArticleSlug, source: string) {
  const text = readArticle(source);
  return function ArticlePage({ onSignIn }: { onSignIn?: OpenSignIn }) {
    const t = useT();
    const locale = useLocale();
    const known = useMe().isFetched;
    usePageLanguage('en');
    useEffect(() => {
      // The text of the page's own file was there before the app: who reads it may be further down by now.
      if (wasThere()) return;
      const end = arriveAtSection();
      if (!end) window.scrollTo({ top: 0, left: 0 });
      return end;
    }, []);
    return (
      <div className="ds doc-page" lang={locale}>
        <PublicBar onSignIn={onSignIn} known={known} crumb={<nav className="app-crumb" aria-label={t('common.currentLocation')}><AppLink className="app-crumb-owner" href="/guide">{t('landing.guide')}</AppLink></nav>} />
        <ArticleText slug={slug} text={text} />
        <MarketingFooter />
      </div>
    );
  };
}
