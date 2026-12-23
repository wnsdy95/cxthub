// What the guide (/guide) is made of. Its texts are in i18n/locales/guide.en.ts and guide.ko.ts, one of which is read
// with the page, so that nobody else loads them.

/** A command as it is typed, or several, each with what it is for. */
export type GuideCommand = string | [use: string, command: string][];
/** What the reader does, what they type for it, and what they then see. */
export interface GuideStep { do: string; run?: GuideCommand; see?: string }
export type GuideBlock =
  | string
  | { title: string }
  | { list: string[] }
  | { steps: GuideStep[] }
  | { run: string; use: string }
  | { table: { name: string; head: string[]; rows: string[][] } }
  /** What to say to an agent, and what it does then. */
  | { ask: [prompt: string, does: string][] }
  | { note: string; text: string[] }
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
