// The guide for teams (/guide) and its pages (/guide/<slug>). It is read with its texts in the reader's language, and only
// when it is opened (parts.ts).
import { useLayoutEffect } from 'react';
import { GUIDE_PAGES, guidePath, type GuideSlug } from '../guidePages';
import { useMe } from '../hooks';
import { useLocale, useT } from '../i18n';
import { replacePath } from '../route';
import { isUntold } from '../telemetry/routeTemplate';
import { useUntold } from '../telemetry/untold';
import { AppLink } from './AppLink';
import { FORMER_SECTIONS, GuideOverview, GuidePage, type GuideTexts } from './GuidePages';
import { useArrival } from './GuideFrame';
import { MarketingFooter, PublicBar, type OpenSignIn } from './MarketingChrome';

function Opened({ slug, moved, texts }: { slug?: GuideSlug; moved: boolean; texts: GuideTexts }) {
  useArrival(moved);
  return slug ? <GuidePage slug={slug} texts={texts} /> : <GuideOverview texts={texts} />;
}

/** The guide in the language of `texts`. */
export function guideIn(texts: GuideTexts) {
  return function Guide({ page, onSignIn }: { page?: GuideSlug; onSignIn?: OpenSignIn }) {
    const t = useT();
    const locale = useLocale();
    const known = useMe().isFetched;
    useUntold(isUntold(location.search));
    // An address from the time when the guide was one page leads to the page its section has become.
    const moved = page ? undefined : GUIDE_PAGES.find(({ slug }) => `#${FORMER_SECTIONS[slug]}` === location.hash)?.slug;
    // Before the page begins: the name of the section is none of its own.
    useLayoutEffect(() => { if (moved) replacePath(guidePath(moved)); }, [moved]);
    const crumb = page
      ? <nav className="app-crumb" aria-label={t('common.currentLocation')}><AppLink className="app-crumb-owner" href={guidePath()}>{t('landing.guide')}</AppLink></nav>
      : <span className="app-crumb"><span className="app-crumb-name">{t('landing.guide')}</span></span>;
    return (
      <div className="ds doc-page" lang={locale}>
        <PublicBar onSignIn={onSignIn} known={known} crumb={crumb} />
        <Opened key={page ?? moved ?? ''} slug={page ?? moved} moved={moved !== undefined} texts={texts} />
        <MarketingFooter current={page ?? moved ? undefined : 'guide'} />
      </div>
    );
  };
}
