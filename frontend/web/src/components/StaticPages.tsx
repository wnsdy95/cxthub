// A page of the guide or an article as the file of its address holds it: the bar, whose theme buttons only take their room
// until the app is there, and the whole text. The build writes it (scripts/static-pages.mjs); the app does not read this file,
// and draws its own page in the place of this one, on the same lines.
import type { ReactNode } from 'react';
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
