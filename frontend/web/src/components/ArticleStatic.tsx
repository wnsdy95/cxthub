// The page of an article as its file holds it: the bar, whose theme buttons only take their room until the app is there, and
// the whole text. The build writes it (scripts/article-pages.mjs); the app does not read this file, and draws its own page in
// the place of this one, on the same lines.
import { renderToStaticMarkup } from 'react-dom/server';
import { readArticle } from '../articleText';
import type { ArticleSlug } from '../articles';
import { LocaleScope, translate } from '../i18n';
import { loadLocale } from '../i18n/messages';
import { AppBar, BarRoom } from './AppBar';
import { AppLink } from './AppLink';
import { ArticleText } from './ArticleText';

export async function articleHtml(slug: ArticleSlug, source: string): Promise<string> {
  await loadLocale('en');
  return renderToStaticMarkup(
    <LocaleScope locale="en">
      <div className="ds doc-page is-file" lang="en">
        <AppBar word home="/" crumb={<nav className="app-crumb" aria-label={translate('en', 'common.currentLocation')}><AppLink className="app-crumb-owner" href="/guide">{translate('en', 'landing.guide')}</AppLink></nav>}><BarRoom /></AppBar>
        <ArticleText slug={slug} text={readArticle(source)} />
      </div>
    </LocaleScope>,
  );
}
