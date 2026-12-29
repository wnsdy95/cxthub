// The public pages as the files of their addresses hold them. The build writes them (scripts/static-pages.mjs); the app does not
// read this file, and draws its own page in the place of the one that is there.
//
// A page of the guide or an article is read before the app is there: the bar, whose theme buttons only take their room until
// then, and the whole text, on the lines on which the app will draw it. The landing page and the prices are only for those who
// run no scripts: they are what the app draws in English for somebody who is not signed in, while no server has answered yet.
import type { ReactElement, ReactNode } from 'react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderToStaticMarkup } from 'react-dom/server';
import { readArticle } from '../articleText';
import type { ArticleSlug } from '../articles';
import { guidePath, type GuideSlug } from '../guidePages';
import { LocaleScope, translate } from '../i18n';
import { guide, story } from '../i18n/locales/guide.en';
import { list } from '../i18n/locales/guideList.en';
import { loadLocale } from '../i18n/messages';
import { AppBar, BarRoom } from './AppBar';
import { AppLink } from './AppLink';
import { ArticleText } from './ArticleText';
import { GuideOverview, GuidePage } from './GuidePages';
import { Landing } from './Landing';
import { Pricing } from './Pricing';

const TEXTS = { guide, story, list };

/** `translated`: the app draws this text in the reader's language, so only a reader of English is shown it before. */
async function page(text: ReactNode, { translated, crumb = true }: { translated?: boolean; crumb?: boolean } = {}): Promise<string> {
  await loadLocale('en');
  const name = translate('en', 'landing.guide');
  return renderToStaticMarkup(
    <LocaleScope locale="en">
      <div className={`ds doc-page is-file${translated ? ' is-translated' : ''}`} lang="en">
        <AppBar word home="/" crumb={crumb
          ? <nav className="app-crumb" aria-label={translate('en', 'common.currentLocation')}><AppLink className="app-crumb-owner" href={guidePath()}>{name}</AppLink></nav>
          : <span className="app-crumb"><span className="app-crumb-name">{name}</span></span>}><BarRoom /></AppBar>
        {text}
      </div>
    </LocaleScope>,
  );
}

export const articleHtml = (slug: ArticleSlug, source: string): Promise<string> => page(<ArticleText slug={slug} text={readArticle(source)} list={list} />);
/** Without a slug, the page that lists them all. */
export const guideHtml = (slug?: GuideSlug): Promise<string> => page(slug ? <GuidePage slug={slug} texts={TEXTS} /> : <GuideOverview texts={TEXTS} />, { translated: true, crumb: slug !== undefined });

async function drawn(page: ReactElement): Promise<string> {
  await loadLocale('en');
  return renderToStaticMarkup(<QueryClientProvider client={new QueryClient()}><LocaleScope locale="en">{page}</LocaleScope></QueryClientProvider>);
}

export const landingHtml = (): Promise<string> => drawn(<Landing />);
/** With the prices the page has built in (DEFAULT_CATALOG), and without an offer: only the server says whether one is on. */
export const pricingHtml = (): Promise<string> => drawn(<Pricing />);
