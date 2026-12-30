// The articles of the guide (/guide/<slug>), in the order of the list beside them. Their texts are the Markdown files of
// src/articles/, in English only, as search results are; components/Article.tsx draws them. A new article is a file there, an
// entry here, what search results show of it in guideHeads.ts, its text in parts.ts and its address in public/sitemap.xml.
// This file is in the first load of the app.

export const ARTICLES = [
  { slug: 'claude-code-shared-memory', name: 'Share Claude Code memory' },
  { slug: 'share-claude-code-sessions', name: 'Share Claude Code sessions' },
  { slug: 'claude-code-persistent-memory', name: 'What Claude Code remembers' },
  { slug: 'claude-code-forgetting', name: 'Why Claude Code forgets' },
  { slug: 'claude-md-vs-memory-md', name: 'CLAUDE.md, MEMORY.md, history' },
  { slug: 'claude-code-session-history', name: 'Where sessions are stored' },
  { slug: 'export-claude-code-history', name: 'Export a conversation' },
  { slug: 'search-team-sessions', name: "Search your team's sessions" },
  { slug: 'claude-code-git-commits', name: 'Attach sessions to commits' },
  { slug: 'claude-code-to-codex', name: 'Claude Code and Codex together' },
  { slug: 'claude-code-memory-tools', name: 'Memory tools compared' },
  { slug: 'claude-mem-alternative', name: 'claude-mem and CXTHub compared' },
  { slug: 'entire-cli-alternative', name: 'Entire CLI and CXTHub compared' },
  { slug: 'self-hosted-claude-code-memory', name: 'Host the memory yourself' },
  { slug: 'build-shared-agent-memory', name: 'Build shared memory' },
  { slug: 'ai-code-review-context', name: 'Review AI code with context' },
  { slug: 'preserve-agent-context', name: 'Keep context across sessions' },
  { slug: 'raw-context-vs-summary', name: 'Summary or original: a test' },
  { slug: 'coding-agent-handoff', name: 'Hand off a coding task' },
  { slug: 'agent-memory-privacy', name: 'Keep secrets out of memory' },
] as const satisfies readonly { slug: string; /** What the list of all pages beside it calls it. */ name: string }[];

export type ArticleSlug = (typeof ARTICLES)[number]['slug'];
export const articleOf = (slug: string) => ARTICLES.find((article) => article.slug === slug);
export const articlePath = (slug: ArticleSlug): string => `/guide/${slug}`;
