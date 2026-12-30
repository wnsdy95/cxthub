// What a browser's tab, search results and link previews show of the pages of the guide and of the articles, in English. It is
// read with those pages, not in the first load of the app: until then pageMeta() has no head for them, and what the file of
// the address says stays (scripts/page-files.mjs).
import type { ArticleSlug } from './articles';
import type { GuideSlug } from './guidePages';
import { knowHeads } from './pageMeta';

export interface PageHead {
  head: string;
  description: string;
}
export interface ArticleHead extends PageHead {
  /** The heading of the page. */
  title: string;
  published: string;
  updated: string;
}

export const GUIDE_HEADS: Record<GuideSlug, PageHead> = {
  'what-cxthub-keeps': {
    head: 'What CXTHub Keeps of a Session, and Who Reads It',
    description: 'CXTHub cuts each Claude Code and Codex session at its Git commits. See what is uploaded, when your team can read it, and what others never see.',
  },
  setup: {
    head: 'Set Up CXTHub for Claude Code and Codex',
    description: 'Connect a GitHub repository once, then run one command on each computer. The commands for macOS, Linux and Windows, and what cxt setup and cxt doctor print.',
  },
  'invite-your-team': {
    head: 'Invite Your Team to a CXTHub Repository',
    description: 'Send one link to your team and choose what each person may do. See which role fits who works with an agent, and who only reads.',
  },
  'a-day-in-a-team': {
    head: "Continue a Teammate's Claude Code or Codex Session",
    description: 'Follow one commit from the first prompt to the summary, the search and the fork: how a Claude Code session goes on in Codex on another computer.',
  },
  'three-people-one-week': {
    head: 'Three Developers, One Week of Shared Agent Context',
    description: 'A first day without a meeting, a merge conflict between two reasons, and an office that is locked out: how a team finds out why its code is as it is.',
  },
  'agents-in-the-team': {
    head: "Let Coding Agents Read Your Team's Sessions Over MCP",
    description: 'The six read-only tools of the CXTHub MCP server, five prompts that work well, and how Claude Code looks up why the code was written this way.',
  },
  'read-the-history': {
    head: 'Read the Sessions Behind Your Git History',
    description: 'Find the conversation behind a merged, squashed or rebased commit, leave a note where there is none, and see what happened between two commits.',
  },
  'hand-over-and-review': {
    head: 'Hand Over Agent Work, and Review It With Its Session',
    description: 'Leave unfinished work so that a teammate can go on with it, and review a pull request with the conversation that made it open beside the diff.',
  },
  secrets: {
    head: 'Keep Secrets Out of Shared Agent Sessions',
    description: "What cxt masks before it uploads a session, how to share the list of your team's secrets, and how to take a session off the server again.",
  },
  habits: {
    head: 'Nine Habits for Teams That Code With AI Agents',
    description: 'Small habits that make shared sessions worth reading: give the reason, let the agent commit, push every day, and look up the history first.',
  },
};

export const ARTICLE_HEADS: Record<ArticleSlug, ArticleHead> = {
  'claude-code-shared-memory': {
    title: 'How to Share Claude Code Memory Across Your Engineering Team',
    head: 'Claude Code Shared Memory for Teams: A Practical Guide',
    description: 'See what CLAUDE.md and auto memory share. Compare four ways to hand off a bug investigation, from a short Markdown note to a Git-linked session.',
    published: '2026-12-29',
    updated: '2026-12-30',
  },
  'share-claude-code-sessions': {
    title: 'How to Share Claude Code Sessions With Your Teammates',
    head: 'How to Share Claude Code Sessions With Your Team',
    description: 'Export one session, share a cloud session by link, or link every session to its commit. See what a teammate can read before and after a push.',
    published: '2026-12-29',
    updated: '2026-12-30',
  },
  'claude-code-persistent-memory': {
    title: 'Claude Code Persistent Memory: A Complete Guide',
    head: 'Claude Code Persistent Memory: A Complete Guide',
    description: 'What Claude Code remembers between sessions, where it is kept and for how long. Set up built-in memory in ten minutes, and see when it is enough.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'claude-code-forgetting': {
    title: 'Why Claude Code Keeps Forgetting Your Project',
    head: 'Why Claude Code Keeps Forgetting Your Project',
    description: 'Four checks, in order: the folder you started in, the file that did not load, a new or compacted session, and auto memory. With test results.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'claude-md-vs-memory-md': {
    title: 'CLAUDE.md vs MEMORY.md vs Session History',
    head: 'CLAUDE.md vs MEMORY.md vs Session History',
    description: 'Who writes each file, where it is kept and who can read it. With one coding rule, one preference and one investigation as examples.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'claude-code-session-history': {
    title: 'Where Does Claude Code Store Session History?',
    head: 'Where Does Claude Code Store Session History?',
    description: "Claude Code keeps sessions in ~/.claude/projects, 30 days by default. Find yesterday's session, see what one file holds, keep it longer, or delete it.",
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'export-claude-code-history': {
    title: 'How to Export Claude Code Conversation History',
    head: 'How to Export Claude Code Conversation History',
    description: 'Export a Claude Code session as text, Markdown or JSONL, cut it to the part you need, and check it for keys and names before you send it.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'search-team-sessions': {
    title: 'How to Search Your Team’s Claude Code Conversations',
    head: "How to Search Your Team's Claude Code Conversations",
    description: 'Go from a line of code to its commit to the conversation, or search by words. See what an author, a member and a stranger each find.',
    published: '2026-12-29',
    updated: '2026-12-30',
  },
  'claude-code-git-commits': {
    title: 'How to Attach Claude Code Sessions to Git Commits',
    head: 'Attach Claude Code Sessions to Git Commits',
    description: 'One session often makes several commits. See how to split the conversation at each commit, by hand with a trailer or automatically, with real output.',
    published: '2026-12-29',
    updated: '2026-12-30',
  },
  'claude-code-to-codex': {
    title: 'How to Share Context Between Claude Code and Codex',
    head: 'Share Context Between Claude Code and Codex',
    description: 'One AGENTS.md for the rules, a five-line note for the task, or a rebuilt session. See what reached Codex from a real Claude Code session, and what did not.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'claude-code-memory-tools': {
    title: 'Best Claude Code Memory Tools for Engineering Teams',
    head: 'Best Claude Code Memory Tools for Teams, Compared',
    description: 'Five tools installed and compared: what they keep, where, who can read it, and how to take it back. Written by the maker of one of them.',
    published: '2026-12-29',
    updated: '2026-12-30',
  },
  'claude-mem-alternative': {
    title: 'CXTHub vs claude-mem: Which Memory Approach Fits Your Team?',
    head: 'CXTHub vs claude-mem: Which Fits Your Team?',
    description: "claude-mem writes notes for your next session. CXTHub keeps the conversation with the commit for your teammates. Two cases, compared by CXTHub's maker.",
    published: '2026-12-29',
    updated: '2026-12-30',
  },
  'entire-cli-alternative': {
    title: 'Entire CLI Alternative: Git-Native Context Sharing',
    head: 'Entire CLI Alternative: CXTHub Compared',
    description: 'We ran Entire CLI and CXTHub on the same two commits. Compare setup, where conversations go, what one push shares, masking, deletion and cost.',
    published: '2026-12-29',
    updated: '2026-12-30',
  },
  'self-hosted-claude-code-memory': {
    title: 'How to Self-Host a Claude Code Memory System',
    head: 'How to Self-Host a Claude Code Memory System',
    description: 'Run CXTHub on your own machine in a few commands, then see what a team server needs: license, PostgreSQL, sign-in, backups, and what deletion really does.',
    published: '2026-12-29',
    updated: '2026-12-30',
  },
  'build-shared-agent-memory': {
    title: 'How to Build Shared Memory for AI Coding Agents',
    head: 'How to Build Shared Memory for AI Coding Agents',
    description: 'Five parts: collect, name the repository, check permission, store and search, and MCP. With SQL you can run and a test of who sees what.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'ai-code-review-context': {
    title: 'How to Review AI-Generated Code With Its Original Context',
    head: 'Review AI-Generated Code With Its Context',
    description: 'Six reviews of one commit, three with the diff and three with the conversation too. See which questions disappeared, which stayed, and which were new.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'preserve-agent-context': {
    title: 'How to Preserve AI Coding Agent Context Across Sessions',
    head: 'Preserve AI Coding Agent Context Across Sessions',
    description: 'Twelve sessions finished the same task with four kinds of notes. One sentence about the goal made the difference. Copy the three-line note.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'raw-context-vs-summary': {
    title: 'Raw Agent Context vs Summarized Memory: An Experiment',
    head: 'Raw Agent Context vs Summarized Memory: A Test',
    description: 'New sessions took over an invented day of work. A short summary answered 79% of the questions, the whole conversation 92%. The numbers, and what they do not show.',
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'coding-agent-handoff': {
    title: 'How to Hand Off an AI Coding Task to Another Developer',
    head: 'How to Hand Off an AI Coding Task to a Developer',
    description: "A six-line handoff note to copy, an example, and a test of what the next developer's agent can and cannot find in the code by itself.",
    published: '2026-12-29',
    updated: '2026-12-29',
  },
  'agent-memory-privacy': {
    title: 'How to Prevent Sensitive Data Leaks in AI Agent Memory',
    head: 'Prevent Sensitive Data Leaks in AI Agent Memory',
    description: 'We put made-up secrets in an agent session and checked what three tools stored. What masking misses, who can read sessions, and a ten-point checklist.',
    published: '2026-12-29',
    updated: '2026-12-30',
  },
};

knowHeads({ guide: GUIDE_HEADS, articles: ARTICLE_HEADS });
