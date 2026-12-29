// What the guide (/guide) is made of. Its texts are in i18n/locales/guide.en.ts and guide.ko.ts, one of which is read
// with the page, so that nobody else loads them.

/** A command as it is typed, or several, each with what it is for. */
export type GuideCommand = string | [use: string, command: string][];
/** What the reader does, what they type for it, and what they then see. */
export interface GuideStep { do: string; run?: GuideCommand; see?: string; look?: (GuideShot | GuideScreen)[] }
/** The pictures of the app. `npm run guide:shots` makes them: guide-shots/shots.spec.ts says what each one shows. */
export type ShotName = 'start' | 'github' | 'invite' | 'held' | 'commit' | 'prompts' | 'search' | 'fork' | 'graph' | 'pull' | 'archive' | 'reason' | 'week';
/** A picture of the app, by name. `alt` says what it shows; `points` says what the numbers in it mean, from 1. */
export interface GuideShot { shot: ShotName; alt: string; points?: string[] }
/**
 * What a terminal shows, as text. A line that begins with `$`, `❯` or `›` was typed; one that begins with `⋯` says what
 * is left out here.
 */
export interface GuideScreen { screen: string; text: string }
export type GuideBlock =
  | string
  | { title: string }
  | { list: string[] }
  | { steps: GuideStep[] }
  | { run: string; use: string }
  | GuideShot
  | GuideScreen
  | { table: { name: string; head: string[]; rows: string[][] } }
  /** What to say to an agent, and what it does then. */
  | { ask: [prompt: string, does: string][] }
  | { note: string; text: string[] }
  /** Links to the articles (articles.ts). */
  | { articles: 'all' }
  | { link: string; to: string };
export interface GuideSection { id: string; title: string; blocks: GuideBlock[] }
export interface GuideText {
  title: string;
  lead: string;
  contents: string;
  /** Before what the reader sees after a step. */
  see: string;
  sections: GuideSection[];
}

/** What is said in the sessions of the examples. The terminals of the guide show it, and so do its pictures of the app. */
export interface GuideStory {
  limit: string; limitPlan: string; limitTest: string; limitDone: string; commit: string;
  wait: string; waitPlan: string; waitDone: string;
  email: string; emailPlan: string; emailDone: string;
  conflict: string; conflictPlan: string; conflictDone: string;
  office: string; officeLook: string; officeDone: string;
  committed: string; why1: string; why2: string; catchup: string; reading: string; uptodate: string; look: string;
  /** What is searched for: in the day, and in the week. */
  searchDay: string; searchWeek: string;
}
/** The address of each picture, by `<name>-<light|dark>-<phone|wide>`, and how large it is. */
export interface GuideShots { url: Record<string, string>; size: Record<string, Record<string, number[]>> }

/** What an agent says in a terminal: its mark, and every paragraph after the first set in under it. */
export const said = (mark: string, text: string) => `${mark} ${text.replaceAll('\n\n', '\n\n  ')}`;
