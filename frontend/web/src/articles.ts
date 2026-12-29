// The articles of the guide (/guide/<slug>): what is known of each before it is read. Their texts are the Markdown files of
// src/articles/, in English only, as search results are; components/Article.tsx draws them. A new article is a file there, an
// entry here, its text in parts.ts and its address in public/sitemap.xml.

export interface Article {
  slug: string;
  /** The heading of the page. */
  title: string;
  /** The title that a browser's tab and search results show. */
  head: string;
  description: string;
  published: string;
  updated: string;
}

export const ARTICLES = [
  {
    slug: 'claude-code-shared-memory',
    title: 'How to Share Claude Code Memory Across Your Engineering Team',
    head: 'Claude Code Shared Memory for Teams: A Practical Guide',
    description: 'See what CLAUDE.md and auto memory share. Compare four ways to hand off a bug investigation, from a short Markdown note to a Git-linked session.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'share-claude-code-sessions',
    title: 'How to Share Claude Code Sessions With Your Teammates',
    head: 'How to Share Claude Code Sessions With Your Team',
    description: 'Export one session, share a cloud session by link, or link every session to its commit. See what two accounts can read before and after a push.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'claude-code-git-commits',
    title: 'How to Attach Claude Code Sessions to Git Commits',
    head: 'Attach Claude Code Sessions to Git Commits',
    description: 'One session often makes several commits. See how to split the conversation at each commit, by hand with a trailer or automatically, with real output.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'claude-code-to-codex',
    title: 'How to Share Context Between Claude Code and Codex',
    head: 'Share Context Between Claude Code and Codex',
    description: 'One AGENTS.md for the rules, a five-line note for the task, or a rebuilt session. See what reached Codex from a real Claude Code session, and what did not.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
] as const satisfies readonly Article[];

export type ArticleSlug = (typeof ARTICLES)[number]['slug'];
export const articleOf = (slug: string) => ARTICLES.find((article) => article.slug === slug);
export const articlePath = (slug: ArticleSlug): string => `/guide/${slug}`;
