// The document title, meta description, canonical address and robots rule of each page, set on every navigation.
//
// Public pages (the landing page, pricing, the guide and its articles, the legal pages, profiles and public repository
// pages) get an English title, description and canonical address, since search engines and link previews read them. Every
// other screen is for a signed-in person or one visit (settings, invitations, device sign-in, consent, not found) and is
// marked noindex.
//
// The text is English only: it is what search results and link previews show, and the site targets English readers.
// Analytics and error tracking drop the document title (telemetry/analyticsScrub.ts, telemetry/scrub.ts), so a
// repository name in a title never reaches them.
import { ARTICLES, articlePath, type ArticleSlug } from './articles';
import type { ArticleHead, PageHead } from './guideHeads';
import { GUIDE_PAGES, guidePath, type GuideSlug } from './guidePages';
import { PRIVACY_EDITIONS, privacyEditionPath } from './privacyEditions';
import type { Route } from './route';

/** The public origin that canonical addresses name. */
export const SITE_ORIGIN = 'https://cxthub.io';
export const SITE_NAME = 'CXTHub';
export const DEFAULT_TITLE = 'CXTHub — Coding-agent sessions beside your Git commits';
export const DEFAULT_DESCRIPTION =
  'CXTHub keeps each Claude Code and Codex session with the Git commits it produced, so your team reads the conversation behind every pushed commit, right beside the code.';

/** The picture of a link to any page without one of its own, as index.html names it. */
export const SITE_PICTURE = {
  address: `${SITE_ORIGIN}/link-preview.png`,
  alt: 'CXTHub: Where the code goes, the context follows. Claude Code and Codex sessions, kept with the Git commits they produced.',
};

/** The public pages with a fixed address besides the landing page. Each gets a file of its own in the build, and stands in public/sitemap.xml. */
export const FIXED_PAGES = ['/pricing', '/guide', ...GUIDE_PAGES.map(({ slug }) => guidePath(slug)), ...ARTICLES.map(({ slug }) => articlePath(slug)), '/legal/terms', '/legal/refund', '/legal/privacy'];
/** Those with a fixed address that are not indexed. Each gets a file too, which says so, and stands in no sitemap. */
export const UNLISTED_PAGES = PRIVACY_EDITIONS.map(privacyEditionPath);

export interface PageMeta {
  title: string;
  description: string;
  /** The canonical address, or null for a page that is not indexed. */
  canonical: string | null;
  noindex: boolean;
  /** What the page is, in the words of schema.org, as search engines read it. */
  data?: object;
  /** What it is for a chat or a network that shows a preview of its link: `website` unless it says otherwise. */
  type?: 'article';
  /** The picture of its link, and what that shows, if it has one of its own. */
  picture?: { address: string; alt: string };
}

/** Where a page under the guide stands on the site. */
function places(title: string, canonical: string): object {
  const list = [[SITE_NAME, `${SITE_ORIGIN}/`], ['Guide for teams', `${SITE_ORIGIN}/guide`], [title, canonical]];
  return { '@type': 'BreadcrumbList', itemListElement: list.map(([name, item], at) => ({ '@type': 'ListItem', position: at + 1, name, item })) };
}

const ORGANIZATION = { '@type': 'Organization', name: SITE_NAME, url: `${SITE_ORIGIN}/`, logo: `${SITE_ORIGIN}/icon-192.png` };

/** What the landing page says of the whole site: whose it is, and its name. */
function siteData(): object {
  const id = `${SITE_ORIGIN}/#organization`;
  return {
    '@context': 'https://schema.org',
    '@graph': [
      { ...ORGANIZATION, '@id': id },
      { '@type': 'WebSite', '@id': `${SITE_ORIGIN}/#website`, name: SITE_NAME, url: `${SITE_ORIGIN}/`, publisher: { '@id': id } },
    ],
  };
}

/** An article, and where it stands on the site. CXTHub is its author: no person is named. */
function articleData({ title, description, published, updated }: ArticleHead, canonical: string, image: string): object {
  return {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'Article', '@id': `${canonical}#article`, headline: title, description, inLanguage: 'en', image,
        datePublished: published, dateModified: updated, author: ORGANIZATION, publisher: ORGANIZATION, mainEntityOfPage: canonical,
      },
      places(title, canonical),
    ],
  };
}

function indexed(path: string, title: string, description: string): PageMeta {
  return { title, description, canonical: `${SITE_ORIGIN}${path}`, noindex: false };
}

function hidden(title: string): PageMeta {
  return { title, description: DEFAULT_DESCRIPTION, canonical: null, noindex: true };
}

const NOT_FOUND = `Page not found · ${SITE_NAME}`;

function segment(value: string): string {
  return encodeURIComponent(value);
}

/** The heads of the guide's pages and of the articles, once guideHeads.ts is read. */
let heads: { guide: Record<GuideSlug, PageHead>; articles: Record<ArticleSlug, ArticleHead> } | undefined;
export function knowHeads(known: NonNullable<typeof heads>): void {
  heads = known;
}

/**
 * What stands at an address: its page; the sign-in card in place of it (a signed-out visit to a screen that needs an account, or
 * to a repository that cannot be shown); or the note that nothing is there, because the server knows no such name.
 */
export type Shown = 'page' | 'signIn' | 'nothing';

/** The head of the page an address shows, or undefined for a page of the guide whose file is not read yet. */
export function pageMeta(route: Route, shown: Shown = 'page'): PageMeta | undefined {
  if (shown === 'signIn') return hidden(`Sign in · ${SITE_NAME}`);
  if (shown === 'nothing') return hidden(NOT_FOUND);
  if (route === null) return { ...indexed('/', DEFAULT_TITLE, DEFAULT_DESCRIPTION), data: siteData() };
  switch (route.kind) {
    case 'pricing':
      return indexed(
        '/pricing',
        `Pricing · ${SITE_NAME}`,
        'CXTHub pricing: start free and pay only for the people with write access. Everyone who only reads is free, and so are public repositories.',
      );
    case 'guide': {
      if (route.page) {
        const at = heads?.guide[route.page];
        if (!at) return undefined;
        const page = indexed(guidePath(route.page), at.head, at.description);
        return { ...page, data: { '@context': 'https://schema.org', '@graph': [places(at.head, page.canonical!)] } };
      }
      return indexed(
        '/guide',
        `Guide: Claude Code and Codex in a team · ${SITE_NAME}`,
        'How a team shares the context of its Claude Code and Codex sessions with CXTHub: set-up, a day in a team, the MCP tools, reviews, hand-overs and secrets.',
      );
    }
    case 'article': {
      const article = heads?.articles[route.slug];
      if (!article) return undefined;
      const page = indexed(articlePath(route.slug), article.head, article.description);
      // Its title, drawn by scripts/link-preview.mjs.
      const picture = { address: `${page.canonical}.png`, alt: `${SITE_NAME}: ${article.title}` };
      return { ...page, data: articleData(article, page.canonical!, picture.address), type: 'article', picture };
    }
    case 'legal':
      if (route.edition) return hidden(`Privacy Policy (earlier version) · ${SITE_NAME}`);
      if (route.doc === 'privacy') return indexed('/legal/privacy', `Privacy Policy · ${SITE_NAME}`, 'The privacy policy of CXTHub, the hosted service at cxthub.io.');
      return route.doc === 'terms'
        ? indexed('/legal/terms', `Terms of Service · ${SITE_NAME}`, 'The terms of service of CXTHub, the hosted service at cxthub.io.')
        : indexed('/legal/refund', `Refund Policy · ${SITE_NAME}`, 'The refund policy of CXTHub, the hosted service at cxthub.io.');
    case 'repository': {
      const name = `${route.username}/${route.slug}`;
      // Members, connections and settings are for the people who run the repository; the sessions tab is the page.
      if (route.tab && route.tab !== 'sessions') return hidden(`${name} · ${SITE_NAME}`);
      return indexed(
        `/${segment(route.username)}/${route.slug.split('/').map(segment).join('/')}`,
        `${name} · ${SITE_NAME}`,
        `Read the Claude Code and Codex sessions behind the commits of ${name} on CXTHub.`,
      );
    }
    case 'user':
      return indexed(`/${segment(route.username)}`, `${route.username} · ${SITE_NAME}`, `${route.username}'s repositories on CXTHub.`);
    case 'enterprise':
      return indexed(`/enterprises/${segment(route.slug)}`, `${route.slug} · ${SITE_NAME}`, `${route.slug} on CXTHub.`);
    case 'account':
    case 'repositoryCreate':
    case 'settingRequest':
      return hidden(`Settings · ${SITE_NAME}`);
    case 'invite':
      return hidden(`Invitation · ${SITE_NAME}`);
    case 'notFound':
      return hidden(NOT_FOUND);
    // A repository by its identifier (the address redirects to its canonical one), GitHub connections, device
    // sign-in, MCP consent and enterprise sign-up are screens for one person.
    default:
      return hidden(SITE_NAME);
  }
}

function setMeta(doc: Document, attribute: 'name' | 'property', key: string, content: string | null): void {
  let el = doc.head.querySelector<HTMLMetaElement>(`meta[${attribute}="${key}"]`);
  if (content === null) {
    el?.remove();
    return;
  }
  if (!el) {
    el = doc.createElement('meta');
    el.setAttribute(attribute, key);
    doc.head.appendChild(el);
  }
  el.setAttribute('content', content);
}

/** Writes the page's head: title, description, canonical link, robots rule, what the page is, and the matching Open Graph and Twitter text. Without one it leaves the head as it is. */
export function applyPageMeta(meta: PageMeta | undefined, doc: Document = document): void {
  if (!meta) return;
  doc.title = meta.title;
  setMeta(doc, 'name', 'description', meta.description);
  setMeta(doc, 'name', 'robots', meta.noindex ? 'noindex' : null);
  setMeta(doc, 'property', 'og:title', meta.title);
  setMeta(doc, 'property', 'og:description', meta.description);
  setMeta(doc, 'property', 'og:url', meta.canonical);
  setMeta(doc, 'property', 'og:type', meta.type ?? 'website');
  const { address, alt } = meta.picture ?? SITE_PICTURE;
  setMeta(doc, 'property', 'og:image', address);
  setMeta(doc, 'property', 'og:image:alt', alt);
  setMeta(doc, 'name', 'twitter:title', meta.title);
  setMeta(doc, 'name', 'twitter:description', meta.description);
  const data = doc.head.querySelector('script[type="application/ld+json"]');
  if (!meta.data) data?.remove();
  else {
    const written = data ?? doc.head.appendChild(Object.assign(doc.createElement('script'), { type: 'application/ld+json' }));
    written.textContent = JSON.stringify(meta.data);
  }
  let link = doc.head.querySelector<HTMLLinkElement>('link[rel="canonical"]');
  if (meta.canonical === null) {
    link?.remove();
    return;
  }
  if (!link) {
    link = doc.createElement('link');
    link.rel = 'canonical';
    doc.head.appendChild(link);
  }
  link.href = meta.canonical;
}
