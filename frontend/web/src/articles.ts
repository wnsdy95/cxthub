// The articles of the guide (/guide/<slug>): what is known of each before it is read. Their texts are the Markdown files of
// src/articles/, in English only, as search results are; components/Article.tsx draws them. A new article is a file there, an
// entry here, its text in parts.ts and its address in public/sitemap.xml.

export interface Article {
  slug: string;
  /** What the list of all pages beside it calls it. */
  name: string;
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
    name: 'Share Claude Code memory',
    title: 'How to Share Claude Code Memory Across Your Engineering Team',
    head: 'Claude Code Shared Memory for Teams: A Practical Guide',
    description: 'See what CLAUDE.md and auto memory share. Compare four ways to hand off a bug investigation, from a short Markdown note to a Git-linked session.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'share-claude-code-sessions',
    name: 'Share Claude Code sessions',
    title: 'How to Share Claude Code Sessions With Your Teammates',
    head: 'How to Share Claude Code Sessions With Your Team',
    description: 'Export one session, share a cloud session by link, or link every session to its commit. See what a teammate can read before and after a push.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'claude-code-persistent-memory',
    name: 'What Claude Code remembers',
    title: 'Claude Code Persistent Memory: A Complete Guide',
    head: 'Claude Code Persistent Memory: A Complete Guide',
    description: 'What Claude Code remembers between sessions, where it is kept and for how long. Set up built-in memory in ten minutes, and see when it is enough.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'claude-code-git-commits',
    name: 'Attach sessions to commits',
    title: 'How to Attach Claude Code Sessions to Git Commits',
    head: 'Attach Claude Code Sessions to Git Commits',
    description: 'One session often makes several commits. See how to split the conversation at each commit, by hand with a trailer or automatically, with real output.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'claude-code-to-codex',
    name: 'Claude Code and Codex together',
    title: 'How to Share Context Between Claude Code and Codex',
    head: 'Share Context Between Claude Code and Codex',
    description: 'One AGENTS.md for the rules, a five-line note for the task, or a rebuilt session. See what reached Codex from a real Claude Code session, and what did not.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'entire-cli-alternative',
    name: 'Entire CLI and CXTHub compared',
    title: 'Entire CLI Alternative: Git-Native Context Sharing',
    head: 'Entire CLI Alternative: CXTHub Compared',
    description: 'We ran Entire CLI and CXTHub on the same two commits. Compare setup, where conversations go, what one push shares, masking, deletion and cost.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'self-hosted-claude-code-memory',
    name: 'Host the memory yourself',
    title: 'How to Self-Host a Claude Code Memory System',
    head: 'How to Self-Host a Claude Code Memory System',
    description: 'Run CXTHub on your own machine in a few commands, then see what a team server needs: license, PostgreSQL, sign-in, backups, and what deletion really does.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'ai-code-review-context',
    name: 'Review AI code with context',
    title: 'How to Review AI-Generated Code With Its Original Context',
    head: 'Review AI-Generated Code With Its Context',
    description: 'Six reviews of one commit, three with the diff and three with the conversation too. See which questions disappeared, which stayed, and which were new.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'coding-agent-handoff',
    name: 'Hand off a coding task',
    title: 'How to Hand Off an AI Coding Task to Another Developer',
    head: 'How to Hand Off an AI Coding Task to a Developer',
    description: "A six-line handoff note to copy, an example, and a test of what the next developer's agent can and cannot find in the code by itself.",
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  {
    slug: 'agent-memory-privacy',
    name: 'Keep secrets out of memory',
    title: 'How to Prevent Sensitive Data Leaks in AI Agent Memory',
    head: 'Prevent Sensitive Data Leaks in AI Agent Memory',
    description: 'We put made-up secrets in an agent session and checked what three tools stored. What masking misses, who can read sessions, and a ten-point checklist.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
] as const satisfies readonly Article[];

export type ArticleSlug = (typeof ARTICLES)[number]['slug'];
export const articleOf = (slug: string) => ARTICLES.find((article) => article.slug === slug);
export const articlePath = (slug: ArticleSlug): string => `/guide/${slug}`;
