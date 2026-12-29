// The files of the app that are not in the first one. The first holds what a visitor meets: the landing page, prices, the
// legal pages, signing in, and what is said when the server is down. scripts/check-first-load.mjs keeps it that small.
import { ARTICLES, type ArticleSlug } from './articles';
import type { GuideList, GuideStory, GuideText } from './guide';
import { browserLocale, type Locale } from './i18n/messages';
import { part } from './onDemand';
import { heldByWeb } from './route';

/** Repositories, profiles, settings, organizations and the cards that answer a request: one file, since each leads to the others. */
export const workspace = part(
  (route) => !heldByWeb(route) && route?.kind !== 'notFound' && route?.kind !== 'enterprise' && route?.kind !== 'enterpriseJoin' && route?.kind !== 'verificationRefused',
  () => import('./workspace'),
);
/** The names in the list beside the guide and its articles. */
const guideLists: Record<Locale, () => Promise<{ list: GuideList }>> = { en: () => import('./i18n/locales/guideList.en'), ko: () => import('./i18n/locales/guideList.ko') };
/** The guide in one language: its pages and their texts are read together. */
const guideIn = (locale: Locale, text: () => Promise<{ guide: GuideText; story: GuideStory }>) => part(
  (route) => route?.kind === 'guide' && browserLocale() === locale,
  async () => {
    const [pages, { guide, story }, { list }] = await Promise.all([import('./components/Guide'), text(), guideLists[locale]()]);
    return pages.guideIn({ guide, story, list });
  },
);
export const guide = { en: guideIn('en', () => import('./i18n/locales/guide.en')), ko: guideIn('ko', () => import('./i18n/locales/guide.ko')) };
const articleTexts: Record<ArticleSlug, () => Promise<{ default: string }>> = {
  'claude-code-shared-memory': () => import('./articles/claude-code-shared-memory.md?raw'),
  'share-claude-code-sessions': () => import('./articles/share-claude-code-sessions.md?raw'),
  'claude-code-persistent-memory': () => import('./articles/claude-code-persistent-memory.md?raw'),
  'claude-code-forgetting': () => import('./articles/claude-code-forgetting.md?raw'),
  'claude-md-vs-memory-md': () => import('./articles/claude-md-vs-memory-md.md?raw'),
  'claude-code-session-history': () => import('./articles/claude-code-session-history.md?raw'),
  'export-claude-code-history': () => import('./articles/export-claude-code-history.md?raw'),
  'search-team-sessions': () => import('./articles/search-team-sessions.md?raw'),
  'claude-code-git-commits': () => import('./articles/claude-code-git-commits.md?raw'),
  'claude-code-to-codex': () => import('./articles/claude-code-to-codex.md?raw'),
  'claude-code-memory-tools': () => import('./articles/claude-code-memory-tools.md?raw'),
  'claude-mem-alternative': () => import('./articles/claude-mem-alternative.md?raw'),
  'entire-cli-alternative': () => import('./articles/entire-cli-alternative.md?raw'),
  'self-hosted-claude-code-memory': () => import('./articles/self-hosted-claude-code-memory.md?raw'),
  'build-shared-agent-memory': () => import('./articles/build-shared-agent-memory.md?raw'),
  'ai-code-review-context': () => import('./articles/ai-code-review-context.md?raw'),
  'preserve-agent-context': () => import('./articles/preserve-agent-context.md?raw'),
  'raw-context-vs-summary': () => import('./articles/raw-context-vs-summary.md?raw'),
  'coding-agent-handoff': () => import('./articles/coding-agent-handoff.md?raw'),
  'agent-memory-privacy': () => import('./articles/agent-memory-privacy.md?raw'),
};
/** The articles of the guide, by slug: the page and the text of one are read together. */
export const articles = ARTICLES.map(({ slug }) => ({ slug, file: part(
  (route) => route?.kind === 'article' && route.slug === slug,
  async () => {
    const [page, text, { list }] = await Promise.all([import('./components/Article'), articleTexts[slug](), guideLists[browserLocale()]()]);
    return page.articleIn(slug, text.default, list);
  },
) }));
export const accountEmail = part((route) => route?.kind === 'accountEmail', () => import('./components/AccountEmail'));
export const enterprise = part((route) => route?.kind === 'enterprise', () => import('./components/EnterpriseProfile'));
export const enterpriseJoin = part((route) => route?.kind === 'enterpriseJoin' || route?.kind === 'verificationRefused', () => import('./components/EnterpriseJoin'));
