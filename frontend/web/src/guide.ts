// What the guide (/guide and its pages) is made of. Its texts are in i18n/locales/guide.en.ts and guide.ko.ts, one of which is
// read with a page, so that nobody else loads them.
import type { GuideSlug } from './guidePages';

/** A command as it is typed, or several, each with what it is for. */
export type GuideCommand = string | [use: string, command: string][];
/** What the reader does, what they type for it, and what they then see. */
export interface GuideStep { do: string; run?: GuideCommand; see?: string; look?: (GuideFigure | GuideScreen)[] }
/** The screens of the app that components/GuideFigures.tsx draws. */
export type FigureName = 'start' | 'github' | 'invite' | 'held' | 'commit' | 'prompts' | 'search' | 'fork' | 'graph' | 'pull' | 'archive' | 'reason' | 'week';
/** A screen of the app, by name. `alt` says what it shows; `points` says what the numbers in it mean, from 1. */
export interface GuideFigure { figure: FigureName; alt: string; points?: string[] }
/**
 * What a terminal shows, as text. A line that begins with `$`, `❯` or `›` was typed; one that begins with `⋯` says what
 * is left out here.
 */
export interface GuideScreen { screen: string; text: string }
/** A heading: `##`, or `###` with `under`. Its `id` is the same in both languages, so that an address leads to it in each. */
export interface GuideHeading { title: string; id: string; under?: true }
/** In a text `code`, **bold** and [a link](/guide/…) are drawn as such. */
export type GuideBlock =
  | string
  | GuideHeading
  | { list: string[] }
  | { steps: GuideStep[] }
  | { run: string; use: string }
  | GuideFigure
  | GuideScreen
  | { table: { name: string; head: string[]; rows: string[][] } }
  /** What to say to an agent, and what it does then. */
  | { ask: [prompt: string, does: string][] }
  | { note: string; text: string[] };
export interface GuidePageText {
  title: string;
  /** What the page answers, in one line: it stands in the list of all pages. */
  line: string;
  lead: string;
  blocks: GuideBlock[];
}
export interface GuideText {
  title: string;
  lead: string;
  /** Before what the reader sees after a step. */
  see: string;
  /** What in the examples is real. */
  about: string;
  /** The headings of the two lists of pages. */
  inGuide: string;
  articles: string;
  pages: Record<GuideSlug, GuidePageText>;
}
/** The words of the list beside every page of the guide and every article. */
export interface GuideList { overview: string; previous: string; next: string; names: Record<GuideSlug, string> }

/** What is said in the sessions of the examples. The terminals of the guide show it, and so do its screens of the app. */
export interface GuideStory {
  limit: string; limitPlan: string; limitTest: string; limitDone: string; commit: string;
  wait: string; waitDone: string;
  conflict: string; conflictPlan: string; conflictDone: string;
  office: string; officeLook: string; officeDone: string;
  committed: string; why1: string; why2: string; catchup: string; reading: string; uptodate: string; look: string;
  /** What is searched for. */
  searchDay: string;
}

/** What an agent says in a terminal: its mark, and every paragraph after the first set in under it. */
export const said = (mark: string, text: string) => `${mark} ${text.replaceAll('\n\n', '\n\n  ')}`;
