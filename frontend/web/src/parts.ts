// The files of the app that are not in the first one. The first holds what a visitor meets: the landing page, prices, the
// legal pages, signing in, and what is said when the server is down. scripts/check-first-load.mjs keeps it that small.
import { ARTICLES, type ArticleSlug } from './articles';
import type { GuideShots, GuideText } from './guide';
import { browserLocale } from './i18n/messages';
import { part } from './onDemand';
import { heldByWeb } from './route';

/** Repositories, profiles, settings, organizations and the cards that answer a request: one file, since each leads to the others. */
export const workspace = part(
  (route) => !heldByWeb(route) && route?.kind !== 'notFound' && route?.kind !== 'enterprise' && route?.kind !== 'enterpriseJoin' && route?.kind !== 'verificationRefused',
  () => import('./workspace'),
);
/** The guide in one language: the page, its texts and the addresses of its pictures are read together. */
const guideIn = (locale: ReturnType<typeof browserLocale>, text: () => Promise<{ guide: GuideText }>, pictures: () => Promise<{ shots: GuideShots }>) => part(
  (route) => route?.kind === 'guide' && browserLocale() === locale,
  async () => {
    const [page, { guide }, { shots }] = await Promise.all([import('./components/Guide'), text(), pictures()]);
    return page.guideIn(guide, shots);
  },
);
export const guide = {
  en: guideIn('en', () => import('./i18n/locales/guide.en'), () => import('./guideShots.en')),
  ko: guideIn('ko', () => import('./i18n/locales/guide.ko'), () => import('./guideShots.ko')),
};
const articleTexts: Record<ArticleSlug, () => Promise<{ default: string }>> = {
  'claude-code-shared-memory': () => import('./articles/claude-code-shared-memory.md?raw'),
  'share-claude-code-sessions': () => import('./articles/share-claude-code-sessions.md?raw'),
  'claude-code-git-commits': () => import('./articles/claude-code-git-commits.md?raw'),
  'claude-code-to-codex': () => import('./articles/claude-code-to-codex.md?raw'),
  'ai-code-review-context': () => import('./articles/ai-code-review-context.md?raw'),
  'coding-agent-handoff': () => import('./articles/coding-agent-handoff.md?raw'),
  'agent-memory-privacy': () => import('./articles/agent-memory-privacy.md?raw'),
};
/** The articles of the guide, by slug: the page and the text of one are read together. */
export const articles = ARTICLES.map(({ slug }) => ({ slug, file: part(
  (route) => route?.kind === 'article' && route.slug === slug,
  async () => {
    const [page, text] = await Promise.all([import('./components/Article'), articleTexts[slug]()]);
    return page.articleIn(slug, text.default);
  },
) }));
export const accountEmail = part((route) => route?.kind === 'accountEmail', () => import('./components/AccountEmail'));
export const enterprise = part((route) => route?.kind === 'enterprise', () => import('./components/EnterpriseProfile'));
export const enterpriseJoin = part((route) => route?.kind === 'enterpriseJoin' || route?.kind === 'verificationRefused', () => import('./components/EnterpriseJoin'));
