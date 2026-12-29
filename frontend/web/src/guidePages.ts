// The pages of the guide for teams (/guide/<slug>), in the order they are read: what is known of each before it is read. Their
// texts, in both languages, are in i18n/locales/guide.en.ts and guide.ko.ts. This file is in the first load of the app: what
// is written here is what a browser's tab and search results show, in English.

export interface GuidePage {
  slug: string;
  /** The title that a browser's tab and search results show. */
  head: string;
  description: string;
}

export const GUIDE_PAGES = [
  {
    slug: 'what-cxthub-keeps',
    head: 'What CXTHub Keeps of a Session, and Who Reads It',
    description: 'CXTHub cuts each Claude Code and Codex session at its Git commits. See what is uploaded, when your team can read it, and what others never see.',
  },
  {
    slug: 'setup',
    head: 'Set Up CXTHub for Claude Code and Codex',
    description: 'Connect a GitHub repository once, then run one command on each computer. The commands for macOS, Linux and Windows, and what cxt setup and cxt doctor print.',
  },
  {
    slug: 'invite-your-team',
    head: 'Invite Your Team to a CXTHub Repository',
    description: 'Send one link to your team and choose what each person may do. See which role fits who works with an agent, and who only reads.',
  },
  {
    slug: 'a-day-in-a-team',
    head: "Continue a Teammate's Claude Code or Codex Session",
    description: 'Follow one commit from the first prompt to the summary, the search and the fork: how a Claude Code session goes on in Codex on another computer.',
  },
  {
    slug: 'three-people-one-week',
    head: 'Three Developers, One Week of Shared Agent Context',
    description: 'A first day without a meeting, a merge conflict between two reasons, and an office that is locked out: how a team finds out why its code is as it is.',
  },
  {
    slug: 'agents-in-the-team',
    head: "Let Coding Agents Read Your Team's Sessions Over MCP",
    description: 'The six read-only tools of the CXTHub MCP server, five prompts that work well, and how Claude Code looks up why the code was written this way.',
  },
  {
    slug: 'read-the-history',
    head: 'Read the Sessions Behind Your Git History',
    description: 'Find the conversation behind a merged, squashed or rebased commit, leave a note where there is none, and see what happened between two commits.',
  },
  {
    slug: 'hand-over-and-review',
    head: 'Hand Over Agent Work, and Review It With Its Session',
    description: 'Leave unfinished work so that a teammate can go on with it, and review a pull request with the conversation that made it open beside the diff.',
  },
  {
    slug: 'secrets',
    head: 'Keep Secrets Out of Shared Agent Sessions',
    description: "What cxt masks before it uploads a session, how to share the list of your team's secrets, and how to take a session off the server again.",
  },
  {
    slug: 'habits',
    head: 'Nine Habits for Teams That Code With AI Agents',
    description: 'Small habits that make shared sessions worth reading: give the reason, let the agent commit, push every day, and look up the history first.',
  },
] as const satisfies readonly GuidePage[];

export type GuideSlug = (typeof GUIDE_PAGES)[number]['slug'];
export const guidePageOf = (slug: string) => GUIDE_PAGES.find((page) => page.slug === slug);
export const guidePath = (slug?: GuideSlug): string => (slug ? `/guide/${slug}` : '/guide');
