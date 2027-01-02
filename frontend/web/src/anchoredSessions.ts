// Pure helpers for the sessions tab: they turn the caller's own session
// reports into the lists the screen shows. Nothing here guesses: a list holds
// only what a report or the branch ledger states.
import { literalStars } from './literalStars';
import type {
  AnchoredAgentCall, AnchoredCommit, AnchoredLinkRule, AnchoredNote, AnchoredNoteTarget, AnchoredOrigin, AnchoredPlace, AnchoredProvider, AnchoredRange,
  AnchoredSessionBody, AnchoredSessionSummary, AnchoredShown, BranchLifetime, PushOrigin, RemoteBranch, RemoteCommit, RemotePull, ReportedWorktree,
} from './types';
import { commitsNotOn, type GitNode } from './anchoredGraph';
import { foldOldVersions, isOldVersion, withoutFolded, type FoldedCommits } from './branchFolds';

export const ANCHORED_PROVIDERS: Record<AnchoredProvider, { name: string; ink: string }> = {
  claude: { name: 'Claude', ink: '#D97757' },
  codex: { name: 'Codex', ink: '#5E68F0' },
};

/** Identifies a session across tools: the same identifier under another tool is another session. */
export function anchoredKey(provider: string, sessionId: string): string {
  return `${provider}:${sessionId}`;
}
export function anchoredShortId(sessionId: string): string {
  return sessionId.length > 12 ? sessionId.slice(0, 8) : sessionId;
}
export function anchoredShortSha(sha: string): string {
  return sha.slice(0, 10);
}

// How long a first line may be where it stands for the whole text: a session's title, a note that is asked about.
const LEAD_LENGTH = 80;

/** What a prompt or a note says first, on one line and without Markdown marks, cut to a title's length. */
export function promptLead(text: string): string | undefined {
  const line = text.split('\n').map(value => value.replace(/^[#>\-*\s]+/, '').replace(/\*\*|__|`/g, '').trim()).find(value => value !== '');
  if (!line) return undefined;
  return line.length > LEAD_LENGTH ? `${line.slice(0, LEAD_LENGTH - 1).trimEnd()}…` : line;
}

/** The parent of a session, when the reader has its summary: a parent that is not listed is never named. */
export function anchoredParent(index: Pick<AnchoredIndex, 'sessions' | 'archived'>, summary: Pick<AnchoredSessionSummary, 'provider' | 'parent'> | undefined): AnchoredSessionSummary | undefined {
  if (!summary?.parent) return undefined;
  const key = anchoredKey(summary.provider, summary.parent);
  return index.sessions.get(key) ?? index.archived.get(key);
}

/** The subject of the newest of some commits; a commit without a subject names nothing. */
function newestSubject(commits: AnchoredSessionSummary['commits']): string | undefined {
  const at = (commit: AnchoredSessionSummary['commits'][number]) => Date.parse(commit.created_at ?? commit.authored_at ?? '') || 0;
  const named = commits.filter(commit => commit.subject?.trim());
  if (named.length === 0) return undefined;
  return named.reduce((best, commit) => (at(commit) > at(best) || (at(commit) === at(best) && commit.segment_no > best.segment_no) ? commit : best)).subject!.trim();
}

/**
 * The segment of its parent a session without a commit of its own belongs to, with the subject of the commit that closed
 * that segment. Undefined when it made a commit, when it was spawned after the parent's last commit, or when the reader
 * has no summary of the parent: then nothing says that its work was committed.
 */
export function anchoredSpawnedWithin(summary: Pick<AnchoredSessionSummary, 'commits' | 'spawned_in'>, parent: Pick<AnchoredSessionSummary, 'commits'> | undefined): { segment: number; subject: string } | undefined {
  const segment = summary.spawned_in?.segment_no;
  if (!parent || !segment || summary.commits.length > 0) return undefined;
  const closing = parent.commits.filter(commit => commit.segment_no === segment);
  if (closing.length === 0) return undefined;
  return { segment, subject: newestSubject(closing) ?? anchoredShortSha(closing[0].sha) };
}

/**
 * What a session is called, as far as its report says: the title it has in its tool; without one, the subject of the
 * newest commit it made; for a session that made none, the segment of its parent it worked in, else the branch or
 * worktree its uncommitted work was done on. Nothing is guessed from the conversation.
 */
export type AnchoredSessionTitle = { title: string } | { subject: string } | { within: { segment: number; subject: string } } | { place: string } | undefined;
export function anchoredSessionTitle(summary: Pick<AnchoredSessionSummary, 'title' | 'commits' | 'uncommitted' | 'spawned_in'>, parent?: Pick<AnchoredSessionSummary, 'commits'>): AnchoredSessionTitle {
  if (summary.title?.text) return { title: summary.title.text };
  const subject = newestSubject(summary.commits);
  if (subject) return { subject };
  const within = anchoredSpawnedWithin(summary, parent);
  if (within) return { within };
  const place = summary.uncommitted?.places.find(entry => entry.branch || entry.worktree);
  if (place) return { place: place.branch || place.worktree };
  return undefined;
}

/**
 * The name a session goes by everywhere it is listed or opened: its title in its tool, else its newest commit's subject,
 * or, without a commit of its own, its place in its parent or the place it is on, each in the words given. Undefined when
 * nothing names it.
 */
export function anchoredSessionName(index: Pick<AnchoredIndex, 'sessions' | 'archived'>, summary: AnchoredSessionSummary | undefined,
  words: { within: (segment: number, subject: string) => string; notCommitted: (place: string) => string }): string | undefined {
  const title = summary && anchoredSessionTitle(summary, anchoredParent(index, summary));
  if (!title) return undefined;
  if ('title' in title) return title.title;
  if ('subject' in title) return title.subject;
  return 'within' in title ? words.within(title.within.segment, title.within.subject) : words.notCommitted(title.place);
}

/**
 * A search snippet as text: the Markdown marks a message was written with (fences, emphasis, inline code, headings)
 * left out, and split around each place the query was found, so the view can mark them. When the server looked for
 * separate words, those are marked in its place: where a word begins with one, or inside words when none does.
 */
export function anchoredSnippet(snippet: string, query: string, words?: string[]): { text: string; found: boolean }[] {
  const text = snippet
    .replace(/```[\w-]*\n?/g, '')
    .replace(/\*\*(?=\S)((?:(?!\*\*)[\s\S])*\S)\*\*/g, (typed: string, words: string, at: number, whole: string) => (literalStars(whole, at, at + typed.length - 2, 2) ? typed : words))
    .replace(/`([^`]*)`/g, '$1')
    .replace(/^\s{0,3}#{1,6}\s+/gm, '')
    .replace(/\s+/g, ' ')
    .trim();
  const lower = text.toLowerCase();
  const places = (words ?? [query.trim().toLowerCase()]).filter(asked => asked.length > 1).flatMap(asked => {
    const all: { at: number; end: number }[] = [];
    for (let at = lower.indexOf(asked); at !== -1; at = lower.indexOf(asked, at + asked.length)) all.push({ at, end: at + asked.length });
    const begins = words ? all.filter(({ at }) => !/[\p{L}\p{M}\p{N}_]$/u.test(lower.slice(0, at))) : [];
    return begins.length > 0 ? begins : all;
  }).sort((a, b) => a.at - b.at || b.end - a.end);
  const parts: { text: string; found: boolean }[] = [];
  let from = 0;
  for (const { at, end } of places) {
    if (at < from) continue;
    if (at > from) parts.push({ text: text.slice(from, at), found: false });
    parts.push({ text: text.slice(at, end), found: true });
    from = end;
  }
  if (from < text.length || parts.length === 0) parts.push({ text: text.slice(from), found: false });
  return parts;
}

/** A segment that ends at a commit. `copyOf` is the commit the session made, when this row is a copy of it on the remote. */
/** `origin`: where the segment was worked; `madeBy`: the cloud session the commit's Claude-Session trailer names. `membersOnly`: it is not pushed, and its author shows it to teammates. */
interface AnchoredCommitLink { provider: AnchoredProvider; session_id: string; segment_no: number; rule: AnchoredLinkRule; copyOf?: string; origin?: AnchoredOrigin; madeBy?: string; membersOnly?: boolean }
export interface AnchoredCommitRow extends GitNode {
  subject: string;
  links: AnchoredCommitLink[];
  /** The remote holds this commit. False for a commit only a report names. */
  remote: boolean;
  author: string;
  /** Remote branches whose newest commit this is. */
  heads: string[];
  /** Pull requests that list this commit, and the one merged as it. */
  pulls: number[];
  merged?: number;
  /** The pull request that ends at this commit and is not merged: still open, or closed without a merge. */
  pullHead?: { number: number; state: 'open' | 'closed' };
  /**
   * How the pull request in `merged` became this commit when its branch is not among the commit's parents: `squash`,
   * one commit made of them all, or `rebase`, its commits copied onto the base, this one the last. `mergedCommits` is
   * how many commits the pull request lists.
   */
  mergeKind?: 'squash' | 'rebase';
  mergedCommits?: number;
  /** When the commit was written, as the remote lists it: a copy keeps it. */
  authoredAt?: string;
  /** The other commits the server stored with this one's author, author time and subject, among those listed here. */
  copies?: string[];
  /**
   * What a rebase, a force-push or a cherry-pick made of this commit. `rebasedAs`: no branch holds this commit any
   * more, and this is the copy that stands for it now. `earlier`: the earlier versions of this commit that `rebasedAs`
   * names. `pickedAs`: a branch still holds this commit, and these copies were cherry-picked from it. `pickedFrom`:
   * the commit this one was cherry-picked from. `replacedBy`: a force-push took this commit off its branch and brought
   * that one, which is no copy of it; that one lists it in `earlier` too.
   */
  rebasedAs?: string;
  earlier?: string[];
  pickedAs?: string[];
  pickedFrom?: string;
  replacedBy?: string;
  /**
   * The sessions of the pull request merged as this commit, by key, each once: those with a segment that ends at one
   * of its other commits, the newest commit's first, leaving out a session that has a segment in `links`. A squash
   * leaves those commits out of the history of the branch it lands on, and stands for them. Absent when no other
   * session made them.
   */
  mergedSessions?: string[];
  /** The merged pull request this commit was a part of, or whose commit it is the copy of; not at the commit it was merged as. */
  partOf?: number;
  /** The sessions of this commit's earlier versions, by key, each once, leaving out a session that has a segment in `links`. */
  earlierSessions?: string[];
  /** The newest commit of the push this commit came with, when the server saw that push. */
  pushHead?: string;
}
interface AnchoredWorktreeRow {
  key: string; name: string; machine: string; removed: boolean; sessions: string[]; branches: string[];
  /** The branch checked out in it, as the machine's own list last said. */
  current?: string;
}
/** One use of a branch name: the name as it is now, or an earlier lifetime the ledger closed. */
export interface AnchoredBranchUse { lifetime?: BranchLifetime; sessions: string[] }
interface AnchoredBranchRow {
  name: string; current: AnchoredBranchUse; earlier: AnchoredBranchUse[];
  /** The branch's newest commit on the remote, and the pull requests opened from it. */
  head?: string;
  pulls: RemotePull[];
}
/** What the server read from the hosting provider: the newest commits, every branch and pull request. */
export interface AnchoredRemote {
  /** False until the server has read the remote once: nothing can then be said about what the remote lacks. */
  read: boolean;
  defaultBranch: string; branches: RemoteBranch[]; pulls: RemotePull[]; commits: RemoteCommit[];
  /** The server has read all of the history: a commit not listed here is on a page further down. */
  complete?: boolean;
  /** The pushes the server knows of, in any order. */
  pushes?: AnchoredPush[];
}
/**
 * What an index said while the server had read everything. After a push the server first lists the branch at a commit it
 * has not read yet. It cannot be told then what that branch holds, and what was said before is kept until it can.
 */
export interface AnchoredBefore {
  /** The default branch's newest commit that was listed, the commits a rebase or a force-push had left, with the one that stood for them, and the branches that were left behind, with their commit. */
  main?: string; old: ReadonlyMap<string, string>; left: ReadonlyMap<string, string>;
  /** The commits that stood in a fold. */
  folded?: ReadonlySet<string>;
}
/** A push: the branch, and the commit it was at after it. */
type AnchoredPush = Pick<PushOrigin, 'branch' | 'sha' | 'at'>;
export interface AnchoredIndex extends FoldedCommits {
  /** What the next index keeps while the server is reading what was just pushed. */
  before: AnchoredBefore;
  /** Of `commits`, those that keep a row of their own: the others stand in `folds`. */
  listed: AnchoredCommitRow[];
  sessions: Map<string, AnchoredSessionSummary>;
  /** Sessions whose parent is not among the reports, newest first. */
  roots: AnchoredSessionSummary[];
  /** Spawned sessions by their parent's key, oldest first. */
  children: Map<string, AnchoredSessionSummary[]>;
  /** Every commit the remote lists or a segment ends at, newest first. */
  commits: AnchoredCommitRow[];
  commitBySha: Map<string, AnchoredCommitRow>;
  worktrees: AnchoredWorktreeRow[];
  branches: AnchoredBranchRow[];
  /** Pull requests: open ones first, then the highest number first. */
  pulls: RemotePull[];
  defaultBranch: string;
  /** The server has read the remote, so a commit it does not list is known to be missing there. */
  remoteRead: boolean;
  /** Sessions whose uncommitted part could not be placed. */
  unplaced: string[];
  /** What of the caller's own sessions nobody else reads yet, as the list of work before a push shows it. */
  held: AnchoredHeld;
  /** The archived sessions by key, the one archived last first. Nothing else in the index holds them. */
  archived: Map<string, AnchoredSessionSummary>;
}

/** How recent the last record of a part after the last commit is while the part counts as still being worked on. */
export const HELD_IN_PROGRESS_MS = 60 * 60 * 1000;
/** How long work stays unpushed, or not committed, before it is folded away as set aside. */
export const HELD_STALE_MS = 14 * 24 * 60 * 60 * 1000;
/** How soon after the list of work before a push was last classed its clock moves on at the earliest. */
const HELD_CLOCK_MIN_MS = 60 * 1000;
/** The longest the clock's timer waits; a timer set for longer than a timer can wait fires at once. */
const HELD_CLOCK_MAX_MS = 24 * 60 * 60 * 1000;

/**
 * What one item of the caller's own work is to the list of work before a push. An item is a commit one of the
 * caller's sessions made that the remote lacks, once for each segment that ends at it, or a session's part after its
 * last commit. A part after the last commit never opens by a push of a branch it passed through: it opens once its work
 * is committed and that commit is pushed, or with the place in its parent it was spawned at.
 * - `open`: the team can read it. It is not listed.
 * - `waiting`: what the caller can open: a commit by pushing it, a part by committing its work and pushing that commit,
 *   whatever branch it was worked on, or none, as in a worktree on a detached HEAD or a folder in no worktree. Listed
 *   and counted.
 * - `with-parent`: a sub-session's part that opens with the place in its parent it was spawned at, where that place is
 *   listed and not open. Shown under that place, not counted.
 * - `in-progress`: a part whose last record is less than an hour old. Listed, not counted.
 * - `stale`: a commit not pushed, or a part not committed, for 14 days or more. Folded away, not counted.
 * - `stuck`: the server's rule opens all of it with what the server read, but the server has not stored it as open.
 *   Shown as the server's problem, not counted. A part the rule opens only the beginning of still waits.
 */
export type AnchoredHeldClass = 'open' | 'waiting' | 'with-parent' | 'in-progress' | 'stale' | 'stuck';

/** One listed item: a commit the remote lacks, with the segments here that end at it, or a session's part after its last commit. */
export interface AnchoredHeldEntry {
  kind: 'commit' | 'part';
  class: Exclude<AnchoredHeldClass, 'open' | 'with-parent'>;
  /** The session the part is of; for a commit, the first session here with a segment that ends at it. */
  key: string;
  sha?: string;
  /** Of a commit: the segments that end at it and are classed alike, open in part alike too, by session key and segment number. */
  links: { key: string; segment: number }[];
  /** When the commit was made, or when the part's last record was written. */
  at?: string;
  /**
   * Of what is open in part: of a part whose beginning is open, the turns after what is open, which open once their work
   * is committed and pushed. `unstored` is set when the server's rule opens that beginning but the server has not stored
   * it. A commit's segment open in part says neither. Nothing here names a branch: no push of one opens a part.
   */
  partial?: { turns?: number; from?: string; unstored?: boolean };
  /** Sub-sessions that open with this item, by key, the oldest first. */
  subs: string[];
}
/** The listed items of the sessions that descend from one root session, as All sessions has them. */
export interface AnchoredHeldGroup { root: string; entries: AnchoredHeldEntry[] }
/**
 * The caller's own work before a push. `marked` is false when the server did not say what of the caller's sessions is
 * open, as a server from before it does not: every item then waits, as before. `counted` is what waits for the caller:
 * each commit once, to be pushed, and each part, to be committed and pushed. `groups` hold what waits and what is still
 * being worked on, `stale` what was set aside for 14 days or more and `stuck` what the server opens without having
 * stored it, each by root session, the group with the newest item first. `changesAt` is the first moment after the
 * time the list was classed at when time alone moves an item to another class: a part's last record is an hour old, or
 * an item is set aside. It is absent when nothing changes with time, as in a list without the server's marks.
 */
export interface AnchoredHeld {
  marked: boolean; counted: number; groups: AnchoredHeldGroup[]; stale: AnchoredHeldGroup[]; stuck: AnchoredHeldGroup[]; changesAt?: number;
}

/**
 * Classes the caller's own work before a push and folds it by root session. `sessions` are the sessions the tab lists
 * by key, archived ones left out; `now` is the time to measure ages from.
 *
 * A commit is classed by each segment that ends at it: open when that segment is, stuck when the rule opens it without
 * its being stored, stale when it was made 14 days ago or more, otherwise waiting. A part is open when all of it is,
 * stuck when the rule opens all of it without its being stored. A sub-session's part then waits with the place in its
 * parent it was spawned at, when that place is listed and not open, unless any of it is open or opens unstored, or that
 * place is stale and the part is not: it is then classed as a root's part is. The branches a part passed through do
 * not matter: a push of one opens nothing of it. A root's part is in progress when its last record is under an hour
 * old, stale when it is 14 days or more, otherwise waiting. A commit whose segment is open in part, and a part whose
 * beginning is open, keep their class and say so.
 */
export function anchoredHeld(sessions: Map<string, AnchoredSessionSummary>, now = Date.now()): AnchoredHeld {
  const own = [...sessions].filter(([, summary]) => !summary.shared);
  const marked = own.some(([, summary]) => summary.commits.some(commit => commit.open !== undefined) || summary.uncommitted?.open !== undefined
    || summary.spawned_in?.open !== undefined);
  const age = (at?: string) => now - time(at);
  // The first moment after now when an item's age moves it to another class.
  let changesAt: number | undefined;
  const changes = (moment: number) => {
    if (moment > now && (changesAt === undefined || moment < changesAt)) changesAt = moment;
  };
  const rootOf = (key: string) => {
    const seen = new Set<string>();
    let current = key;
    for (;;) {
      seen.add(current);
      const summary = sessions.get(current)!;
      const parent = summary.parent ? anchoredKey(summary.provider, summary.parent) : '';
      if (!parent || !sessions.has(parent) || seen.has(parent)) return current;
      current = parent;
    }
  };
  type Listed = AnchoredHeldEntry['class'];
  const entries = new Map<string, AnchoredHeldEntry & { root: string }>();
  const entry = (id: string, make: () => AnchoredHeldEntry & { root: string }) => {
    let found = entries.get(id);
    if (!found) entries.set(id, found = make());
    return found;
  };

  // Commits, by each segment that ends at them. A place in a session where a sub-session can wait is a segment with a
  // listed commit: its newest one stands for it.
  const segments = new Map<string, { id: string; class: Listed; at?: string; sha: string }>();
  for (const [key, summary] of own) {
    for (const commit of summary.commits) {
      if (!(commit.on_remote === false && !commit.copies?.length) && !commit.opens_unstored) continue;
      const at = commit.created_at ?? commit.authored_at;
      const kind: AnchoredHeldClass = !marked ? 'waiting' : commit.open ? 'open' : commit.opens_unstored ? 'stuck' : age(at) >= HELD_STALE_MS ? 'stale' : 'waiting';
      if (kind === 'open') continue;
      if (marked && kind === 'waiting') changes(time(at) + HELD_STALE_MS);
      // The team reads the beginning of a segment that a range stored while the session was cut another way opens: said
      // so, apart.
      const inPart = marked && Boolean(commit.open_part);
      const root = rootOf(key);
      const id = `${root}\ncommit:${kind}${inPart ? ':in-part' : ''}:${commit.sha}`;
      entry(id, () => ({ kind: 'commit', class: kind, key, sha: commit.sha, links: [], ...(at ? { at } : {}), ...(inPart ? { partial: {} } : {}), subs: [], root }))
        .links.push({ key, segment: commit.segment_no });
      const place = `${key}#${commit.segment_no}`;
      const before = segments.get(place);
      if (!before || newestFirst(at, before.at) < 0 || (newestFirst(at, before.at) === 0 && commit.sha < before.sha)) segments.set(place, { id, class: kind, at, sha: commit.sha });
    }
  }

  // Parts. A part is listed as an entry of its own, or waits with a listed place in its parent: then `anchor` is that
  // place's entry, `of` its class and `alone` the class the part has on its own.
  type Part = { class: AnchoredHeldClass; anchor?: string; of?: Listed; alone?: Listed };
  const parts = new Map<string, Part>();
  const placing = new Set<string>();
  const classPart = (key: string): Part => {
    const known = parts.get(key);
    if (known) return known;
    const summary = sessions.get(key)!;
    const part = summary.uncommitted!;
    const ended = time(part.ended_at ?? summary.ended_at);
    const lastAge = now - ended;
    const alone: Listed = !marked ? 'waiting' : lastAge < HELD_IN_PROGRESS_MS ? 'in-progress' : lastAge >= HELD_STALE_MS ? 'stale' : 'waiting';
    let found: Part;
    if (marked && part.open === 'whole') found = { class: 'open' };
    else if (marked && part.opens_unstored === 'whole') found = { class: 'stuck' };
    else {
      found = { class: alone };
      if (marked) {
        changes(ended + HELD_IN_PROGRESS_MS);
        changes(ended + HELD_STALE_MS);
      }
      if (marked && summary.sub && summary.spawned_in && part.open !== 'partial' && !part.opens_unstored && !placing.has(key)) {
        placing.add(key);
        const place = parentPlace(summary);
        placing.delete(key);
        if (place && !(place.of === 'stale' && alone !== 'stale')) {
          found = { class: 'with-parent', anchor: place.anchor, of: place.of, alone };
        }
      }
    }
    parts.set(key, found);
    return found;
  };
  // The listed place in its own parent a sub-session was spawned at, unless that point is open.
  const parentPlace = (summary: AnchoredSessionSummary): { anchor: string; of: Listed } | undefined => {
    const spawn = summary.spawned_in!;
    const parentKey = anchoredKey(summary.provider, summary.parent ?? '');
    const parent = sessions.get(parentKey);
    if (!parent || parent.shared || spawn.open) return undefined;
    if (spawn.segment_no) {
      const place = segments.get(`${parentKey}#${spawn.segment_no}`);
      return place && { anchor: place.id, of: place.class };
    }
    if (!spawn.uncommitted || !parent.uncommitted) return undefined;
    const held = classPart(parentKey);
    if (held.class === 'open') return undefined;
    if (held.class === 'with-parent') return { anchor: held.anchor!, of: held.of! };
    return { anchor: `${rootOf(parentKey)}\npart:${parentKey}`, of: held.class as Listed };
  };
  const listPart = (key: string, held: Listed) => {
    const summary = sessions.get(key)!;
    const part = summary.uncommitted!;
    const root = rootOf(key);
    const at = part.ended_at ?? summary.ended_at;
    // Open in part: its beginning as stored, or further by the rule without its being stored. A part the rule opens all
    // of is stuck and says only what is stored.
    const unstored = part.opens_unstored === 'partial';
    entry(`${root}\npart:${key}`, () => ({ kind: 'part', class: held, key, links: [], ...(at ? { at } : {}), subs: [], root,
      ...(marked && (part.open === 'partial' || unstored) ? { partial: { ...(part.held_turns ? { turns: part.held_turns } : {}),
        ...(part.held_from ? { from: part.held_from } : {}), ...(unstored ? { unstored } : {}) } } : {}) }));
  };
  const nested: { key: string; held: Part }[] = [];
  for (const [key, summary] of own) {
    if (!summary.uncommitted) continue;
    const held = classPart(key);
    if (held.class === 'open') continue;
    if (held.class === 'with-parent') nested.push({ key, held });
    else listPart(key, held.class as Listed);
  }
  // Every place a part waits with is listed; should one not be, the part is listed on its own rather than nowhere.
  for (const { key, held } of nested) {
    const place = entries.get(held.anchor!);
    if (place) place.subs.push(key);
    else listPart(key, held.alone!);
  }

  const started = (key: string) => sessions.get(key)?.started_at;
  const rank = (item: AnchoredHeldEntry) => (item.class === 'in-progress' ? 0 : item.kind === 'commit' ? 1 : 2);
  const fold = (wanted: Listed[]) => {
    const groups = new Map<string, AnchoredHeldEntry[]>();
    for (const { root, ...item } of entries.values()) {
      if (!wanted.includes(item.class)) continue;
      item.subs.sort((a, b) => oldestFirst(started(a), started(b)) || a.localeCompare(b));
      groups.set(root, [...(groups.get(root) ?? []), item]);
    }
    const newest = (items: AnchoredHeldEntry[]) => items.reduce<string | undefined>((best, item) => (newestFirst(item.at, best) < 0 ? item.at : best), undefined);
    return [...groups].map(([root, items]) => ({
      root, entries: items.sort((a, b) => rank(a) - rank(b) || newestFirst(a.at, b.at) || (a.sha ?? a.key).localeCompare(b.sha ?? b.key)),
    })).sort((a, b) => newestFirst(newest(a.entries), newest(b.entries)) || a.root.localeCompare(b.root));
  };
  const groups = fold(['waiting', 'in-progress']);
  const waiting = groups.flatMap(group => group.entries).filter(item => item.class === 'waiting');
  const counted = new Set(waiting.filter(item => item.kind === 'commit').map(item => item.sha)).size + waiting.filter(item => item.kind === 'part').length;
  return { marked, counted, groups, stale: fold(['stale']), stuck: fold(['stuck']), ...(changesAt === undefined ? {} : { changesAt }) };
}

/**
 * The clock of the list of work before a push, so that the list and its count follow the time while a page stays open
 * and nothing new is read: a part counts once its last record is an hour old. `from` is the time the list was classed
 * at, and `changesAt` what that list says of it (AnchoredHeld.changesAt). Calls `tick` with the time to class the list
 * at again once `changesAt` has come, but not sooner than a minute after `from`, so that the list is classed again at
 * most once a minute. Sets nothing when nothing changes with time. Returns what stops the timer.
 */
export function anchoredHeldClock(changesAt: number | undefined, from: number, tick: (now: number) => void): () => void {
  if (changesAt === undefined) return () => {};
  const at = Math.min(Math.max(changesAt, from + HELD_CLOCK_MIN_MS), Date.now() + HELD_CLOCK_MAX_MS);
  // A timer that fires a little early still classes the list at the moment it was set for.
  const timer = setTimeout(() => tick(Math.max(Date.now(), at)), Math.max(0, at - Date.now()));
  return () => clearTimeout(timer);
}

function time(value?: string): number {
  const parsed = value ? Date.parse(value) : NaN;
  return Number.isFinite(parsed) ? parsed : NaN;
}
/** Newest first; an unknown time sorts last. */
function newestFirst(a?: string, b?: string): number {
  const left = time(a), right = time(b);
  if (Number.isNaN(left) || Number.isNaN(right)) return Number(Number.isNaN(left)) - Number(Number.isNaN(right));
  return right - left;
}
function oldestFirst(a?: string, b?: string): number {
  const left = time(a), right = time(b);
  if (Number.isNaN(left) || Number.isNaN(right)) return Number(Number.isNaN(left)) - Number(Number.isNaN(right));
  return left - right;
}
function pushUnique(list: string[], value: string): void {
  if (!list.includes(value)) list.push(value);
}

/** The lifetime an uncommitted part belongs to: a closed one that held the name at that time, otherwise the name as it is now. */
function branchUse(row: AnchoredBranchRow, at?: string): AnchoredBranchUse {
  const moment = time(at);
  if (Number.isNaN(moment)) return row.current;
  return row.earlier.find(use => {
    const lifetime = use.lifetime!;
    return moment >= time(lifetime.opened_at) && moment <= time(lifetime.closed_at);
  }) ?? row.current;
}

/**
 * How a pull request whose branch is not among the parents of the commit it was merged as became that commit. A rebase
 * copies the branch's newest commit, which keeps its author time and subject; a squash makes a new commit. The server's
 * copies say so where it sends them; otherwise the two commits are compared, when the branch's newest is listed.
 */
function mergeKind(merged: AnchoredCommitRow, head: AnchoredCommitRow | undefined, headSha: string): 'squash' | 'rebase' {
  if (merged.copies?.includes(headSha) || head?.copies?.includes(merged.sha)) return 'rebase';
  if (head?.remote && head.authoredAt && head.authoredAt === merged.authoredAt && head.subject === merged.subject) return 'rebase';
  return 'squash';
}

/**
 * What a rebase, a force-push or a cherry-pick made of each listed commit, from the copies the server names. Of two
 * copies the one committed earlier is the original. Where a branch still holds the original (it is reachable from a
 * branch's newest commit among the listed commits) the copy was cherry-picked from it, and the graph joins the two with
 * a dotted line while both lanes go on. So it is where the listed commits cannot tell: a branch that leaves them above
 * the original may still hold it. Otherwise the original is an earlier version that a rebase or a force-push left:
 * it is said to be rebased as the copy that stands for it now. Of several that landed or that a branch holds this is the
 * one on the branch of the original, or that moved together with the commits beside it (see `versionOf`), and with none
 * it is the newest copy.
 * In the graph the lane of an earlier version ends at the next one: a dotted line joins its newest
 * commit to the copy that came right after it, so a branch rebased many times is one chain of versions. The commits of
 * a merged pull request are left out: the merge stands for them.
 *
 * A branch whose work all went on elsewhere (see `leftBehind`) holds nothing: it is kept, but its commits are earlier
 * versions like those of a branch that is gone.
 *
 * A force-push can also change what a copy is told by, the author time or the subject. The pushes the server saw then
 * tell: the newest commit of a push, which no branch and no pull request holds, gave way to the one the next push of
 * the same branch brought. Where that push took commits back, or put the branch on the default branch again, it brought
 * no newer version.
 */
function copyRelations(commitBySha: Map<string, AnchoredCommitRow>, remote: AnchoredRemote | undefined, pulls: RemotePull[], lifetimes: BranchLifetime[], before?: AnchoredBefore): { now: AnchoredBefore; unknownFrom?: number } {
  if (!remote) return { now: { old: new Map(), left: new Map() } };
  const row = (sha: string) => {
    const found = commitBySha.get(sha);
    return found?.remote ? found : undefined;
  };
  const later = (a: AnchoredCommitRow, b: AnchoredCommitRow) => time(a.at) > time(b.at) || (time(a.at) === time(b.at) && a.sha > b.sha);
  const newestOf = (rows: AnchoredCommitRow[]) => rows.reduce((best, entry) => (later(entry, best) ? entry : best));
  const named = remote.branches.find(branch => branch.name === remote.defaultBranch)?.sha;
  const main = named && row(named) ? named : before?.main && row(before.main) ? before.main : undefined;
  const { landed, left } = leftBehind(row, remote, pulls, main);
  // A branch that was left behind and has not moved still is, while the server reads what was pushed elsewhere.
  if (!remote.complete) for (const branch of remote.branches) if (before?.left.get(branch.name) === branch.sha) left.add(branch.name);
  // Of several pull requests that end at one commit, an open one comes first, then the newest: the list is in that
  // order. What a closed one left can have landed through another.
  for (const pull of pulls) {
    const last = pull.state === 'open' || (pull.state === 'closed' && !landed.has(pull.head_sha)) ? row(pull.head_sha) : undefined;
    if (last) last.pullHead ??= { number: pull.number, state: pull.state === 'open' ? 'open' : 'closed' };
  }
  const { onBranch, unknownFrom } = heldByBranches(row, remote, remote.branches.filter(branch => !left.has(branch.name)));
  // Whether a branch may still hold the commit: it does, or the commits read so far cannot tell that it does not.
  const mayBeOnBranch = (entry: AnchoredCommitRow) => onBranch.has(entry.sha) || (!(time(entry.at) > unknownFrom) && !(!remote.complete && before?.old.has(entry.sha)));
  // Where a rebase left the merge itself, it stands for nothing any more.
  const mergeLeft = (pull: RemotePull) => {
    const merge = row(pull.merge_sha ?? '');
    return merge && merge.mergeKind !== 'rebase' && !landed.has(merge.sha)
      && (!mayBeOnBranch(merge) || (!remote.complete && pull.commits.some(sha => before?.old.has(sha) || before?.folded?.has(sha))));
  };
  const mergedAway = new Set(pulls.filter(pull => pull.state === 'merged' && !pull.fork && !mergeLeft(pull)).flatMap(pull => pull.commits));
  // A commit some listed commit names as a parent, or merged from, is not the newest of its lane.
  const hasChild = new Set<string>(), broughtIn = new Set<string>(), next = new Map<string, AnchoredCommitRow[]>();
  for (const entry of commitBySha.values()) {
    for (const sha of [...entry.parents, ...(entry.mergedFrom ?? [])]) hasChild.add(sha);
    for (const sha of [...entry.parents.slice(1), ...(entry.mergedFrom ?? [])]) broughtIn.add(sha);
    if (entry.parents[0]) next.set(entry.parents[0], [...(next.get(entry.parents[0]) ?? []), entry]);
  }
  const mainLine = new Set<string>();
  for (let at = row(main ?? ''); at && !mainLine.has(at.sha); at = row(at.parents[0] ?? '')) mainLine.add(at.sha);
  const copiesOf = (original: AnchoredCommitRow) => (original.copies ?? []).map(row).filter((copy): copy is AnchoredCommitRow => copy !== undefined && later(copy, original));
  const standingOf = (original: AnchoredCommitRow) => copiesOf(original).filter(copy => landed.has(copy.sha) || onBranch.has(copy.sha));
  // Whether one of the two leads to the other on one branch; on the default branch they must stand side by side.
  const together = (a: AnchoredCommitRow, b: AnchoredCommitRow) => (mainLine.has(a.sha) || mainLine.has(b.sha) ? a.parents[0] === b.sha || b.parents[0] === a.sha
    : [[a, b], [b, a]].some(([top, end]) => {
      const seen = new Set<string>();
      for (let at: AnchoredCommitRow | undefined = top; at && !mainLine.has(at.sha) && !seen.has(at.sha); at = row(at.parents[0] ?? '')) {
        if (at === end) return true;
        seen.add(at.sha);
      }
      return false;
    }));
  // The names of the branches a commit was on: those a commit above it on its line is or was the newest of.
  const pushedTo = pushedBranches(remote.pushes), pullsOf = new Map<string, RemotePull[]>();
  for (const pull of pulls) if (pull.state !== 'closed') for (const sha of pull.commits) pullsOf.set(sha, [...(pullsOf.get(sha) ?? []), pull]);
  const pushedAbove = new Map<string, ReadonlySet<string>>(), begun = new Set<string>();
  const namesOf = (commit: AnchoredCommitRow): ReadonlySet<string> => {
    if (pullsOf.has(commit.sha)) return new Set(pullsOf.get(commit.sha)!.map(pull => pull.head_ref));
    if (mainLine.has(commit.sha)) return new Set();
    for (const walk = [commit]; walk.length > 0;) {
      const at = walk[walk.length - 1], children = (next.get(at.sha) ?? []).filter(child => !mainLine.has(child.sha));
      const first = begun.has(at.sha) ? [] : children.filter(child => !pushedAbove.has(child.sha));
      begun.add(at.sha);
      if (first.length > 0) walk.push(...first);
      else pushedAbove.set(walk.pop()!.sha, new Set([...at.heads, ...(pushedTo.get(at.sha) ?? []), ...children.flatMap(child => [...(pushedAbove.get(child.sha) ?? [])])]));
    }
    return pushedAbove.get(commit.sha)!;
  };
  // Of several copies that stand, the newer version is the one on a branch of the same name. Then it is the one that
  // moved together with copies of the commits beside the original: a rebase moves a whole branch, a cherry-pick takes one
  // commit. Then one that is on its way to the default branch or there, then one that landed elsewhere, then the newest.
  const versionOf = (original: AnchoredCommitRow, standing: AnchoredCommitRow[]) => {
    if (standing.length < 2) return standing[0];
    const names = namesOf(original);
    const beside = [row(original.parents[0] ?? ''), ...(next.get(original.sha) ?? [])].map(entry => (entry?.remote ? standingOf(entry) : []));
    const signs = (copy: AnchoredCommitRow) => [Number([...namesOf(copy)].some(name => names.has(name))), beside.filter(copies => copies.some(other => together(copy, other))).length,
      Number(mainLine.has(copy.sha) || Boolean(pullsOf.get(copy.sha)?.some(pull => pull.base_ref === remote.defaultBranch))), Number(landed.has(copy.sha))];
    return standing.map(copy => ({ copy, signs: signs(copy) })).reduce((best, other) =>
      ((other.signs.map((sign, at) => sign - best.signs[at]).find(difference => difference !== 0) ?? Number(later(other.copy, best.copy))) > 0 ? other : best)).copy;
  };
  for (const original of [...commitBySha.values()].sort((a, b) => a.sha.localeCompare(b.sha))) {
    if (!original.remote || !original.copies || mergedAway.has(original.sha)) continue;
    const copies = copiesOf(original);
    if (copies.length === 0) continue;
    // Where it cannot be told, both lanes go on: a lane never ends at the edge of what was read.
    if (mayBeOnBranch(original)) {
      original.pickedAs = copies.map(copy => copy.sha);
      for (const copy of copies) {
        copy.pickedFrom ??= original.sha;
        if (copy.pickedFrom === original.sha) pushUnique(copy.joined ??= [], original.sha);
      }
      continue;
    }
    // Until a push is read, a branch that was pushed to seems to hold nothing: what stood for the commit still does.
    const stood = remote.complete ? undefined : copies.find(copy => copy.sha === before?.old.get(original.sha));
    const now = stood ?? versionOf(original, standingOf(original)) ?? newestOf(copies);
    original.rebasedAs = now.sha;
    pushUnique(now.earlier ??= [], original.sha);
    if (!hasChild.has(original.sha)) pushUnique(copies.reduce((first, copy) => (later(first, copy) ? copy : first)).joined ??= [], original.sha);
  }

  // A pull request merged by rebase put a copy of each of its commits on the branch it landed on, the last one as the
  // commit it was merged as. They are named only when every one of them is found, in the pull request's order.
  for (const pull of pulls) {
    const merged = pull.state === 'merged' && !pull.fork && !pull.truncated && pull.merge_sha ? row(pull.merge_sha) : undefined;
    if (merged?.mergeKind !== 'rebase') continue;
    const pairs: [AnchoredCommitRow, AnchoredCommitRow][] = [];
    let copy: AnchoredCommitRow | undefined = merged;
    for (const sha of [...pull.commits].reverse()) {
      const original = row(sha);
      if (!original || !copy || original === copy || mergeKind(copy, original, sha) !== 'rebase') break;
      pairs.push([original, copy]);
      copy = row(copy.parents[0] ?? '');
    }
    if (pairs.length !== pull.commits.length) continue;
    for (const [original, stands] of pairs) {
      original.rebasedAs = stands.sha;
      pushUnique(stands.earlier ??= [], original.sha);
      if (stands !== merged) stands.partOf = pull.number;
    }
  }

  // A commit a pull request ends at was the last of its branch: nothing took its place there.
  const ended = new Set(pulls.map(pull => pull.head_sha));
  // A branch put at a commit of the default branch starts over there, unless its own pull request brought that commit.
  const startsOver = (name: string, sha: string) => name !== remote.defaultBranch && mainLine.has(sha)
    && !pulls.some(pull => !pull.fork && pull.head_ref === name && pull.commits.includes(sha));
  const byBranch = new Map<string, AnchoredPush[]>();
  for (const push of remote.pushes ?? []) byBranch.set(push.branch, [...(byBranch.get(push.branch) ?? []), push]);
  // What another branch had on top of the commit holds it no more once a newer version of that took its place too.
  const held = (old: AnchoredCommitRow, name: string) => hasChild.has(old.sha)
    && (broughtIn.has(old.sha) || !next.get(old.sha)!.every(child => isOldVersion(child) && !namesOf(child).has(name)));
  let waiting: (() => boolean)[] = [];
  for (const [name, pushes] of byBranch) {
    pushes.sort((a, b) => oldestFirst(a.at, b.at));
    const closed = lifetimes.filter(lifetime => lifetime.name === name && lifetime.closed_at).map(lifetime => time(lifetime.closed_at));
    pushes.forEach((push, at) => {
      const old = row(push.sha);
      if (!old || ended.has(old.sha) || mergedAway.has(old.sha) || old.rebasedAs || old.pickedAs || mayBeOnBranch(old)) return;
      waiting.push(() => {
        if (held(old, name)) return false;
        const newer = pushes.slice(at + 1).find(other => {
          const brought = row(other.sha);
          return brought && (startsOver(name, other.sha) || (time(brought.at) > time(old.at) && !leadsTo(row, old, brought)));
        });
        // A branch that was closed in between is another one of the same name.
        if (!newer || startsOver(name, newer.sha) || closed.some(moment => moment >= time(push.at) && moment <= time(newer.at))) return true;
        const now = row(newer.sha)!;
        old.replacedBy = now.sha;
        pushUnique(now.earlier ??= [], old.sha);
        if (!hasChild.has(old.sha)) pushUnique(now.joined ??= [], old.sha);
        return true;
      });
    });
  }
  // The commits of a stack are replaced from the top down.
  for (let count = -1; waiting.length !== count;) {
    count = waiting.length;
    waiting = waiting.filter(replaced => !replaced());
  }
  return { ...(remote.complete ? {} : { unknownFrom }), now: { ...(main ? { main } : {}), old: new Map([...commitBySha.values()].filter(isOldVersion).map(entry => [entry.sha, entry.rebasedAs ?? entry.replacedBy!])),
    left: new Map(remote.branches.filter(branch => left.has(branch.name)).map(branch => [branch.name, branch.sha])) } };
}

/** The branches each commit was pushed to as their newest one. */
function pushedBranches(pushes: AnchoredPush[] = []): Map<string, string[]> {
  const branches = new Map<string, string[]>();
  for (const { branch, sha } of pushes) branches.set(sha, [...(branches.get(sha) ?? []), branch]);
  return branches;
}

/** Whether the commit comes after the other one, as far as the listed commits tell. */
function leadsTo(row: (sha: string) => AnchoredCommitRow | undefined, from: AnchoredCommitRow, to: AnchoredCommitRow): boolean {
  const seen = new Set<string>();
  const walk = [...from.parents];
  while (walk.length > 0) {
    const sha = walk.pop()!;
    if (sha === to.sha) return true;
    if (seen.has(sha)) continue;
    seen.add(sha);
    walk.push(...(row(sha)?.parents ?? []));
  }
  return false;
}

/** The commits these branches hold among the listed ones, and the newest commit time they may still reach beyond them. */
function heldByBranches(row: (sha: string) => AnchoredCommitRow | undefined, remote: AnchoredRemote, branches: RemoteBranch[]): { onBranch: Set<string>; unknownFrom: number } {
  const onBranch = new Set<string>();
  let unknownFrom = -Infinity;
  // Once the server has read everything, a commit not listed is on a page further down: it is older than every listed
  // commit, and so is all it leads to, unless it was given a date before its parents'. Until then it may be one not read yet, of any age: a head then tells nothing,
  // and a missing parent can lead to any commit made before the one that names it.
  const edge = remote.complete ? remote.commits.reduce((oldest, commit) => Math.min(oldest, time(commit.committed_at)), Infinity) : Infinity;
  const walk: { sha: string; from: number }[] = branches.map(branch => ({ sha: branch.sha, from: Infinity }));
  while (walk.length > 0) {
    const { sha, from } = walk.pop()!;
    if (onBranch.has(sha)) continue;
    const held = row(sha);
    if (!held) {
      unknownFrom = Math.max(unknownFrom, Math.min(from, edge));
      continue;
    }
    onBranch.add(sha);
    for (const parent of held.parents) walk.push({ sha: parent, from: time(held.at) });
  }
  return { onBranch, unknownFrom };
}

/**
 * Branches whose work all went on elsewhere, by name, and the commits that work can have landed as: those of the
 * default branch, of the merged pull requests and of the open ones. A branch is left behind when each commit it has and
 * the default branch does not is one of those or has a later copy among them: the copy of an earlier one, as on a branch
 * of backports, is work of this branch. A commit that only merges landed commits into the branch brings nothing of its
 * own. The default branch and the branch of an open pull request are never left
 * behind, and neither is a branch whose own commits are not all listed.
 */
function leftBehind(row: (sha: string) => AnchoredCommitRow | undefined, remote: AnchoredRemote, pulls: RemotePull[], mainSha?: string): { landed: Set<string>; left: Set<string> } {
  const main = remote.branches.find(branch => branch.name === remote.defaultBranch);
  const left = new Set<string>();
  const onMain = main && mainSha ? heldByBranches(row, remote, [{ ...main, sha: mainSha }]).onBranch : new Set<string>();
  const landed = new Set(onMain);
  for (const pull of pulls) if (pull.state !== 'closed') for (const sha of pull.commits) landed.add(sha);
  if (onMain.size === 0) return { landed, left };
  const open = new Set(pulls.filter(pull => pull.state === 'open' && !pull.fork).map(pull => pull.head_ref));
  const went = (commit: AnchoredCommitRow) => landed.has(commit.sha) || Boolean(commit.copies?.some(sha => { const copy = landed.has(sha) && row(sha); return copy && time(copy.at) >= time(commit.at); }))
    || (commit.parents.length > 1 && commit.parents.slice(1).every(parent => landed.has(parent)));
  for (const branch of remote.branches) {
    if (branch === main || open.has(branch.name)) continue;
    const seen = new Set<string>();
    const walk = [branch.sha];
    let whole = true;
    while (whole && walk.length > 0) {
      const sha = walk.pop()!;
      if (seen.has(sha) || onMain.has(sha)) continue;
      seen.add(sha);
      const commit = row(sha);
      whole = commit !== undefined && went(commit);
      if (commit) walk.push(...commit.parents);
    }
    if (whole && seen.size > 0) left.add(branch.name);
  }
  return { landed, left };
}

/** Every version of a commit that a rebase or a force-push left, those of its earlier versions included. */
function earlierVersions(commitBySha: Map<string, AnchoredCommitRow>, sha: string): string[] {
  const seen = new Set([sha]);
  for (const at of seen) for (const old of commitBySha.get(at)?.earlier ?? []) seen.add(old);
  seen.delete(sha);
  return [...seen];
}

/** For a commit a pull request was merged as: the earlier versions of the pull request's commits, with what lies in the folds under them, or under their copies. */
function beforeParts({ commitBySha, folds, foldOf }: FoldedCommits & Pick<AnchoredIndex, 'commitBySha'>, commit: AnchoredCommitRow, parts: string[]): string[] {
  return parts.flatMap(sha => [...earlierVersions(commitBySha, sha), ...(folds.get(commit.mergeKind === 'rebase' ? foldOf.get(sha) ?? sha : sha)?.shas ?? [])]);
}

/** The names a coding tool commits under where it commits as itself, as in its cloud sessions. */
const TOOL_AUTHORS = ['claude', 'claude code', 'codex'];
/** Whether a commit's author is only the name of the tool, which says nothing about whose or which session it was. The name decides: the server sends no address. */
export const anchoredByTool = (commit: Pick<AnchoredCommitRow, 'author'>): boolean => TOOL_AUTHORS.includes(commit.author.trim().toLowerCase());
/**
 * The sessions that made a commit whose author is only the tool's name, by key: its own, else for a squash those of the
 * pull request's commits, which it holds, else those of its earlier versions. The last commit of a rebased pull request
 * and a merge commit hold none of the others, so the sessions of those are not theirs. Empty for a commit under another
 * name, and where no session is known.
 */
export function anchoredCommitMakers(commit: AnchoredCommitRow): string[] {
  if (!anchoredByTool(commit)) return [];
  const own = [...new Set(commit.links.map(link => anchoredKey(link.provider, link.session_id)))];
  return own.length > 0 ? own : (commit.mergeKind === 'squash' ? commit.mergedSessions : undefined) ?? commit.earlierSessions ?? [];
}

/**
 * The commits with a session that this one stands for now: its own earlier versions, what no other commit was made from
 * in the fold under it, and for a commit a pull request was merged as what was before the pull request's commits. Those
 * are not among them.
 */
export function anchoredEarlier(index: AnchoredIndex, commit: AnchoredCommitRow): string[] {
  const parts = index.pulls.find(pull => pull.number === commit.merged)?.commits ?? [];
  const before = [...earlierVersions(index.commitBySha, commit.sha), ...(index.folds.get(commit.sha)?.rest ?? []), ...beforeParts(index, commit, [...parts].reverse().filter(sha => sha !== commit.sha))];
  return [...new Set(before)].filter(sha => sha !== commit.sha && !parts.includes(sha) && Boolean(index.commitBySha.get(sha)?.links.length));
}

export function buildAnchoredIndex(
  listed: AnchoredSessionSummary[], lifetimes: BranchLifetime[] = [],
  extra: { worktrees?: ReportedWorktree[]; remote?: AnchoredRemote; now?: number; before?: AnchoredBefore } = {},
): AnchoredIndex {
  const remote = extra.remote;
  // An archived session is left out of everything the tab lists; it is kept apart for the list of archived sessions.
  const summaries = listed.filter(summary => !summary.archived_at);
  const archived = new Map(listed.filter(summary => summary.archived_at)
    .sort((a, b) => newestFirst(a.archived_at, b.archived_at) || a.session_id.localeCompare(b.session_id))
    .map(summary => [anchoredKey(summary.provider, summary.session_id), summary]));
  const sessions = new Map(summaries.map(summary => [anchoredKey(summary.provider, summary.session_id), summary]));
  const children = new Map<string, AnchoredSessionSummary[]>();
  const roots: AnchoredSessionSummary[] = [];
  for (const summary of summaries) {
    const parent = summary.parent ? anchoredKey(summary.provider, summary.parent) : '';
    if (parent && sessions.has(parent)) children.set(parent, [...(children.get(parent) ?? []), summary]);
    else roots.push(summary);
  }
  roots.sort((a, b) => newestFirst(a.started_at, b.started_at) || a.session_id.localeCompare(b.session_id));
  for (const list of children.values()) list.sort((a, b) => oldestFirst(a.started_at, b.started_at) || a.session_id.localeCompare(b.session_id));

  const commitBySha = new Map<string, AnchoredCommitRow>();
  for (const commit of remote?.commits ?? []) {
    commitBySha.set(commit.sha, { sha: commit.sha, parents: commit.parents, at: commit.committed_at, subject: commit.subject, links: [], remote: true,
      author: commit.author_name ?? '', heads: [], pulls: [], ...(commit.head ? { pushHead: commit.head } : {}),
      ...(commit.authored_at ? { authoredAt: commit.authored_at } : {}), ...(commit.copies?.length ? { copies: [...commit.copies] } : {}) });
  }
  for (const summary of summaries) {
    for (const commit of summary.commits) {
      const link = { provider: summary.provider, session_id: summary.session_id, segment_no: commit.segment_no, rule: commit.rule,
        ...(commit.origin ? { origin: commit.origin } : {}), ...(commit.session ? { madeBy: commit.session } : {}), ...(commit.members_only ? { membersOnly: true } : {}) };
      // A commit that was rebased or cherry-picked is shown at its copies on the remote.
      const copies = commit.on_remote ? [] : (commit.copies ?? []).filter(copy => commitBySha.get(copy)?.remote);
      for (const copy of copies) commitBySha.get(copy)!.links.push({ ...link, copyOf: commit.sha });
      if (copies.length > 0) continue;
      const row = commitBySha.get(commit.sha) ?? { sha: commit.sha, parents: [], at: '', subject: '', links: [], remote: false, author: '', heads: [], pulls: [] };
      row.subject ||= commit.subject ?? '';
      row.at ||= commit.created_at ?? commit.authored_at ?? '';
      row.links.push(link);
      commitBySha.set(commit.sha, row);
    }
  }
  for (const branch of remote?.branches ?? []) commitBySha.get(branch.sha)?.heads.push(branch.name);
  const pulls = [...(remote?.pulls ?? [])].sort((a, b) => Number(b.state === 'open') - Number(a.state === 'open') || b.number - a.number);
  for (const pull of pulls) {
    for (const sha of pull.commits) commitBySha.get(sha)?.pulls.push(pull.number);
    const merged = pull.merge_sha ? commitBySha.get(pull.merge_sha) : undefined;
    if (merged) {
      merged.merged = pull.number;
      // A squash or rebase leaves the branch out of the commit's parents: the graph draws the branch merged into it all
      // the same, and its lane ends there. Only a commit read from the remote has its parents, so only it can be told
      // not to have the branch among them.
      if (pull.state === 'merged' && !pull.fork && merged.remote && pull.head_sha && pull.head_sha !== merged.sha && !merged.parents.includes(pull.head_sha)) {
        (merged.mergedFrom ??= []).push(pull.head_sha);
        merged.mergeKind = mergeKind(merged, commitBySha.get(pull.head_sha), pull.head_sha);
        merged.mergedCommits = pull.commits.length;
      }
    }
  }
  const { now: before, unknownFrom } = copyRelations(commitBySha, remote, pulls, lifetimes, extra.before);
  for (const pull of pulls) if (pull.state === 'merged') for (const sha of pull.commits) {
    const part = commitBySha.get(sha);
    if (part && part.merged !== pull.number) part.partOf ??= pull.number;
  }
  const commits = [...commitBySha.values()].sort((a, b) => newestFirst(a.at, b.at) || a.sha.localeCompare(b.sha));
  const folded = foldOldVersions(commits, commitBySha, pulls, { ...before, pushedTo: pushedBranches(remote?.pushes), ...(unknownFrom === undefined ? {} : { settled: extra.before?.folded ?? new Set(), unknownFrom }) });
  before.folded = new Set(folded.foldOf.keys());
  // An old version's sessions explain the version that stands for it now.
  const sessionsOf = (shas: string[], own: ReadonlySet<string>) => [...new Set(shas.flatMap(sha => (commitBySha.get(sha)?.links ?? []).map(link => anchoredKey(link.provider, link.session_id))))].filter(key => !own.has(key));
  const ownSessions = (row: AnchoredCommitRow) => new Set(row.links.map(link => anchoredKey(link.provider, link.session_id)));
  for (const row of commits) {
    const keys = sessionsOf([...earlierVersions(commitBySha, row.sha), ...(folded.folds.get(row.sha)?.rest ?? [])], ownSessions(row));
    if (keys.length > 0) row.earlierSessions = keys;
  }
  // A commit a pull request was merged as, also by a squash, stands for that pull request's commits: it is named with
  // their sessions. Its own links stay what they are, so opening it shows what it showed before, and a session it has a
  // segment of is named by that segment, not counted a second time.
  const pullByNumber = new Map(pulls.map(pull => [pull.number, pull]));
  for (const row of commitBySha.values()) {
    const pull = row.merged === undefined ? undefined : pullByNumber.get(row.merged);
    if (!pull) continue;
    const parts = [...pull.commits].reverse().filter(sha => sha !== row.sha);
    const keys = sessionsOf([...parts, ...beforeParts({ ...folded, commitBySha }, row, parts)], ownSessions(row));
    if (keys.length > 0) row.mergedSessions = keys;
  }

  const branchRows = new Map<string, AnchoredBranchRow>();
  const branchRow = (name: string) => {
    let row = branchRows.get(name);
    if (!row) branchRows.set(name, row = { name, current: { sessions: [] }, earlier: [], pulls: [] });
    return row;
  };
  for (const branch of remote?.branches ?? []) branchRow(branch.name).head = branch.sha;
  for (const pull of pulls) if (!pull.fork) branchRows.get(pull.head_ref)?.pulls.push(pull);
  for (const lifetime of [...lifetimes].sort((a, b) => newestFirst(a.opened_at, b.opened_at))) {
    const row = branchRow(lifetime.name);
    if (lifetime.closed_at) row.earlier.push({ lifetime, sessions: [] });
    else row.current.lifetime = lifetime;
  }

  const worktreeRows = new Map<string, AnchoredWorktreeRow>();
  // The machine's own list says which worktrees exist, also one no session worked in.
  const reported = new Set<string>();
  for (const worktree of extra.worktrees ?? []) {
    const machine = worktree.machine ?? '';
    const key = `${machine}\n${worktree.name}`;
    reported.add(key);
    worktreeRows.set(key, { key, name: worktree.name, machine, removed: worktree.removed, sessions: [], branches: [], ...(worktree.branch ? { current: worktree.branch } : {}) });
  }
  const unplaced: string[] = [];
  for (const summary of summaries) {
    const part = summary.uncommitted;
    if (!part) continue;
    const key = anchoredKey(summary.provider, summary.session_id);
    if (part.unplaced) unplaced.push(key);
    for (const place of part.places) {
      // Another member's worktrees are theirs alone: their places name only the branch.
      if (place.worktree && !summary.shared) {
        const machine = summary.machine ?? '';
        const worktreeKey = `${machine}\n${place.worktree}`;
        let row = worktreeRows.get(worktreeKey);
        if (!row) worktreeRows.set(worktreeKey, row = { key: worktreeKey, name: place.worktree, machine, removed: false, sessions: [], branches: [] });
        if (!reported.has(worktreeKey)) row.removed ||= Boolean(place.removed);
        pushUnique(row.sessions, key);
        if (place.branch) pushUnique(row.branches, place.branch);
      }
      if (place.branch) pushUnique(branchUse(branchRow(place.branch), part.ended_at ?? part.started_at).sessions, key);
    }
  }
  const worktrees = [...worktreeRows.values()].sort((a, b) => a.name.localeCompare(b.name) || a.machine.localeCompare(b.machine));
  const branches = [...branchRows.values()].sort((a, b) => a.name.localeCompare(b.name));
  return { sessions, roots, children, commits, commitBySha, worktrees, branches, pulls, defaultBranch: remote?.defaultBranch ?? '', remoteRead: Boolean(remote?.read), unplaced,
    held: anchoredHeld(sessions, extra.now), archived, before, ...folded, listed: withoutFolded(commits, folded.foldOf) };
}

/**
 * The commits of a branch: the commit list of its pull request when it has
 * one, otherwise the commits its base branch does not have yet. Newest first.
 * `complete` is false when the list may be longer than what is known.
 */
export function anchoredBranchCommits(index: AnchoredIndex, name: string): { shas: string[]; complete: boolean; pull?: RemotePull } {
  const branch = index.branches.find(row => row.name === name);
  const pull = branch?.pulls.find(candidate => candidate.state === 'open') ?? branch?.pulls[0];
  if (pull) return { shas: [...pull.commits].reverse(), complete: !pull.truncated, pull };
  const base = index.branches.find(row => row.name === index.defaultBranch)?.head;
  if (!branch?.head || !base || name === index.defaultBranch) return { shas: [], complete: true };
  return commitsNotOn(index.commitBySha, branch.head, base);
}

/**
 * What lies between two commits, as `git log base..head` lists it: the commits
 * `head` descends from and `base` does not, newest first. Only a commit the
 * server read from the remote has its parents, so both must be such commits:
 * `comparable` is false otherwise. `complete` is false when the commits read
 * so far end before the range does.
 */
export function anchoredCompare(index: AnchoredIndex, base: string, head: string): { shas: string[]; complete: boolean; comparable: boolean } {
  if (!index.commitBySha.get(base)?.remote || !index.commitBySha.get(head)?.remote) return { shas: [], complete: false, comparable: false };
  return { ...commitsNotOn(index.commitBySha, head, base), comparable: true };
}

function sameTarget(a: AnchoredNoteTarget, b: AnchoredNoteTarget): boolean {
  if (a.kind === 'commit' && b.kind === 'commit') return a.commit === b.commit;
  if (a.kind === 'branch' && b.kind === 'branch') return a.branch === b.branch && (a.ledger_id ?? '') === (b.ledger_id ?? '');
  if (a.kind === 'worktree' && b.kind === 'worktree') return a.worktree === b.worktree && (a.machine ?? '') === (b.machine ?? '');
  return false;
}
/** The notes written about one target, oldest first as the server lists them. */
export function anchoredNotesFor(notes: AnchoredNote[], target: AnchoredNoteTarget): AnchoredNote[] {
  return notes.filter(note => sameTarget(note.target, target));
}

/** The other commits that share a segment with this one: one command can make several commits. */
export function anchoredSegmentCommits(summary: AnchoredSessionSummary | undefined, segmentNo: number): string[] {
  return (summary?.commits ?? []).filter(commit => commit.segment_no === segmentNo).map(commit => commit.sha);
}

/** A session's parts in order: each segment, then the part after the last commit. */
export interface AnchoredPart {
  kind: 'segment' | 'uncommitted';
  /** 1-based segment number; 0 for the uncommitted part. */
  no: number;
  range: AnchoredRange;
  firstEvent: number;
  events: number;
  commits: AnchoredCommit[];
  places: AnchoredPlace[];
  unplaced: boolean;
  /** Another member's session: the part is not open, and only its place is known. */
  hidden: boolean;
  /** Another member's session: the part is open up to here and goes on. */
  partial: boolean;
  /** Another member's session: the part, or its end, is not pushed, and its author shows it to teammates. */
  membersOnly: boolean;
  /** Another member's session: the beginning of the part is not shown. */
  beforeHidden: boolean;
  /** The events of the part that can be read, each range as its first event and the one after its last. */
  spans: [number, number][];
  /** Where the part was worked, when the report says. */
  origin?: AnchoredOrigin;
}
export function anchoredParts(body: AnchoredSessionBody): AnchoredPart[] {
  const parts: AnchoredPart[] = body.segments.map((segment, index) => ({
    kind: 'segment', no: index + 1, range: segment, firstEvent: segment.first_event ?? 0, events: segment.events ?? 0,
    commits: segment.commits, places: [], unplaced: false, hidden: Boolean(segment.hidden), partial: false,
    membersOnly: Boolean(segment.members_only), beforeHidden: Boolean(segment.before_hidden), spans: [],
    ...(segment.origin ? { origin: segment.origin } : {}),
  }));
  if (body.uncommitted) {
    const part = body.uncommitted;
    const first = part.first_event ?? 0;
    const shownOn = part.partial && part.members_only && body.shown;
    parts.push({ kind: 'uncommitted', no: 0, range: part, firstEvent: first,
      // What everybody reads is its beginning only; what its author shows goes on to the end of the conversation.
      events: shownOn ? Math.max((body.content?.events ?? 0) - first, part.events ?? 0) : part.events ?? 0,
      commits: [], places: part.places, unplaced: part.unplaced, hidden: false, partial: Boolean(part.partial),
      membersOnly: Boolean(part.members_only), beforeHidden: Boolean(part.before_hidden), spans: [], ...(part.origin ? { origin: part.origin } : {}) });
  }
  return parts.map(part => ({ ...part, spans: readableSpans(part, body.shown) }));
}

/**
 * The events of a part that can be read. A part its author shows before it is pushed can have gaps: what repeats the
 * earlier conversation is left out, and everybody reads what stands before the first event that is shown, except where
 * its beginning is not shown or ends earlier.
 */
function readableSpans(part: AnchoredPart, shown: AnchoredShown | undefined): [number, number][] {
  const from = part.firstEvent, to = from + part.events;
  if (part.hidden || to === from) return [];
  if (!part.membersOnly || !shown) return [[from, to]];
  const everybody = part.partial ? from + (part.range.events ?? 0) : part.beforeHidden ? from : Math.min(shown.first_event, to);
  const spans: [number, number][] = [];
  for (const [first, end] of [[from, everybody], ...(shown.open ?? [])]) {
    const start = Math.max(first, from), stop = Math.min(end, to), last = spans.at(-1);
    if (stop <= start) continue;
    if (last && start <= last[1]) last[1] = Math.max(last[1], stop);
    else spans.push([start, stop]);
  }
  return spans;
}
/** Index of the part a link names: a segment by its number, or the part after the last commit. It is the first part when the session has no such part. */
export function anchoredPartIndex(parts: AnchoredPart[], segment?: number, rest?: boolean): number {
  const found = segment ? parts.findIndex(part => part.kind === 'segment' && part.no === segment)
    : rest ? parts.findIndex(part => part.kind === 'uncommitted') : -1;
  return found < 0 ? 0 : found;
}
/**
 * Where reading the conversation starts for the parts from `first` on: the first event that can be read. A session with
 * no event there starts at its first open part. Undefined when none can be read.
 */
export function anchoredStart(parts: AnchoredPart[], first: number): number | undefined {
  const open = parts.slice(first).filter(part => !part.hidden);
  const readable = open.find(part => part.spans.length > 0);
  return readable ? readable.spans[0][0] : open.every(part => part.events === 0) ? open[0]?.firstEvent : undefined;
}
/** Where reading goes on after what cannot be read: the first event of each stretch that can. */
export function anchoredOpenStarts(parts: AnchoredPart[]): number[] {
  return parts.flatMap(part => part.spans.map(([from]) => from)).sort((a, b) => a - b);
}

/** Where reading goes on after a page: a page that ends where something is left out names no next one. Undefined at the end. */
export function anchoredNextStart(page: { offset: number; next: number; events: unknown[] }, starts: number[]): number | undefined {
  return page.next !== -1 ? page.next : starts.find(start => start >= page.offset + Math.max(page.events.length, 1));
}

const samePlace = (a: AnchoredOrigin, b: AnchoredOrigin) => a.kind === b.kind && a.session === b.session && a.computer === b.computer;
/**
 * Where a session was worked, said once for all of its parts: the place most of them name, the first of them when several
 * are named as often. `elsewhere` tells the parts that were worked somewhere else or do not say. Of a part whose
 * beginning is not shown the server does not give the place.
 */
export function anchoredMainPlace(parts: AnchoredPart[]): { origin?: AnchoredOrigin; elsewhere: (part: AnchoredPart) => boolean } {
  const origins = parts.flatMap(part => (part.origin && !part.hidden ? [part.origin] : []));
  const count = (origin: AnchoredOrigin) => origins.filter(other => samePlace(origin, other)).length;
  const main = origins.reduce<AnchoredOrigin | undefined>((best, origin) => (best && count(best) >= count(origin) ? best : origin), undefined);
  return { ...(main ? { origin: main } : {}), elsewhere: part => Boolean(main) && !part.hidden && !part.beforeHidden && !(part.origin && samePlace(main!, part.origin)) };
}

type AnchoredStreamItem<Event> = { kind: 'divider'; part: AnchoredPart } | { kind: 'shown'; part: AnchoredPart } | { kind: 'gap'; part: AnchoredPart; at: number } | { kind: 'events'; part: AnchoredPart; events: Event[] };
/** Events read in one request, from `offset` on, in order. */
interface AnchoredEventRun<Event> { offset: number; events: Event[] }
/**
 * Lays out the events read so far with a divider where each part begins.
 * `runs` hold the conversation's events from the first shown part onward, in
 * order: each run starts where the one before ended, or at a later stretch that
 * can be read when what lies between cannot. A part is announced once reading
 * has reached it, so a part with no event of its own still gets its divider,
 * and so does a part that is not open, which holds none. What a part leaves out
 * between its events is one gap, however much it is. `shownFrom` is the event
 * the reader's own session is shown to teammates from.
 */
export function anchoredStream<Event>(runs: AnchoredEventRun<Event>[], parts: AnchoredPart[], first: number, shownFrom?: number): AnchoredStreamItem<Event>[] {
  const start = anchoredStart(parts, first) ?? Infinity;
  const read = new Map<number, Event>();
  for (const run of runs) run.events.forEach((event, position) => read.set(run.offset + position, event));
  const last = runs.at(-1);
  let reached = last ? last.offset + last.events.length : start;
  const items: AnchoredStreamItem<Event>[] = [];
  let cursor = 0;
  for (const part of parts.slice(first)) {
    if (part.hidden) {
      if (cursor > reached) break;
      items.push({ kind: 'divider', part });
      continue;
    }
    if (part.firstEvent > reached) break;
    items.push({ kind: 'divider', part });
    const end = part.firstEvent + part.events;
    const starts = new Set(part.spans.map(([from]) => from));
    let own: Event[] = [];
    const close = () => {
      if (own.length) items.push({ kind: 'events', part, events: own });
      own = [];
    };
    for (let index = part.firstEvent; index < end;) {
      if (read.has(index)) {
        if (index === shownFrom) {
          close();
          items.push({ kind: 'shown', part });
        }
        own.push(read.get(index) as Event);
        index++;
        continue;
      }
      // Not read yet, or not there to read: only then it is a gap, up to the next event that is.
      if (index > reached || (index === reached && part.spans.some(([from, to]) => from <= index && index < to))) break;
      close();
      items.push({ kind: 'gap', part, at: index });
      while (index < end && !read.has(index) && !(index >= reached && starts.has(index))) index++;
      reached = Math.max(reached, index);
    }
    close();
    cursor = end;
  }
  return items;
}

/** Another agent this session exchanged recorded calls with. */
export interface AnchoredPartner { id: string; sent: number; received: number; calls: AnchoredAgentCall[] }
/** Groups recorded agent calls by the other party. A call is never attributed to a party it does not name. */
export function anchoredPartners(sessionId: string, calls: AnchoredAgentCall[]): AnchoredPartner[] {
  const partners = new Map<string, AnchoredPartner>();
  const partner = (id: string) => {
    let entry = partners.get(id);
    if (!entry) partners.set(id, entry = { id, sent: 0, received: 0, calls: [] });
    return entry;
  };
  for (const call of [...calls].sort((a, b) => oldestFirst(a.at, b.at))) {
    if (call.from === sessionId) {
      for (const receiver of call.to) {
        if (receiver === sessionId) continue;
        const entry = partner(receiver);
        entry.sent += 1;
        entry.calls.push(call);
      }
    } else if (call.to.includes(sessionId)) {
      const entry = partner(call.from);
      entry.received += 1;
      entry.calls.push(call);
    }
  }
  return [...partners.values()];
}

/**
 * Where the segments that end at a commit were worked, each kind once in the order the links name them, and the cloud
 * session the commit's Claude-Session trailer names, when one does.
 */
export function anchoredCommitWorkedIn(links: { origin?: AnchoredOrigin; madeBy?: string }[]): { kinds: AnchoredOrigin['kind'][]; madeBy?: string } {
  const kinds: AnchoredOrigin['kind'][] = [];
  let madeBy: string | undefined;
  for (const link of links) {
    if (link.origin && !kinds.includes(link.origin.kind)) kinds.push(link.origin.kind);
    madeBy ??= link.madeBy;
  }
  return { kinds, ...(madeBy ? { madeBy } : {}) };
}
