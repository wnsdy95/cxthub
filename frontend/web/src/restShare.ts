// What the tab says of what is not pushed yet and shown to teammates. A person turns it on for a repository:
// teammates then read what is said in the person's sessions from that moment on. The server says of each session which
// end of it that is (AnchoredShown); nothing here works it out.
import { anchoredKey, type AnchoredCommitRow, type AnchoredIndex, type AnchoredPart } from './anchoredSessions';
import { atLeast, type Role } from './roles';
import type { AnchoredSessionSummary, AnchoredShown, PushCollector, Repository, RestShareState } from './types';

/** The first cxt that says where new talk begins; what an older one sent is never shown. The next release of cxt settles it. */
export const REST_SHARE_CXT = '0.8.0';

/** Whether a version of cxt is older than the one that can show it. A version that is not a number is not said to be. */
function olderCxt(version: string | undefined): boolean {
  const parts = /^v?(\d+)\.(\d+)\.(\d+)/.exec(version ?? '')?.slice(1).map(Number);
  if (!parts) return false;
  const needed = REST_SHARE_CXT.split('.').map(Number);
  const at = parts.findIndex((part, place) => part !== needed[place]);
  return at >= 0 && parts[at] < needed[at];
}

/**
 * The reader's own computers whose cxt is too old to show anything: those they work on, and one that comes and goes, as
 * a cloud session does, once it sent something since the switch was turned on.
 */
export function olderComputers(collectors: PushCollector[] | undefined, since: string | undefined): PushCollector[] {
  return (collectors ?? []).filter(collector => collector.own && !collector.stopped && olderCxt(collector.cxt_version)
    && (!(collector.cloud || collector.short_lived) || Date.parse(collector.heard_at) >= Date.parse(since ?? '')));
}

/**
 * Whether the reader may be offered to show teammates what is not pushed: a signed-in member of a repository that takes
 * writes. A public repository says why it cannot be turned on there.
 */
export type RestShareOffer = 'private' | 'public';
export function restShareOffer(repository: Pick<Repository, 'visibility' | 'archived'> | null, signedIn: boolean, role: Role | null): RestShareOffer | undefined {
  if (!repository || !signedIn || !atLeast(role, 'member') || repository.archived) return undefined;
  return repository.visibility === 'public' ? 'public' : 'private';
}

/** What stands at the switch, and the time it names. Undefined where there is no switch. */
export type RestShareSwitch = { says: 'on' | 'off' | 'ended'; time?: string } | { says: 'public' };
/** Where nobody else has access there is nobody to show anything to: the switch is there only to turn it off. */
export function restShareSwitch(offer: RestShareOffer | undefined, state: RestShareState | undefined, onlyReader: boolean): RestShareSwitch | undefined {
  if (!offer || !state || (onlyReader && !state.on)) return undefined;
  if (state.on) return { says: 'on', time: state.since };
  if (offer === 'public') return { says: 'public' };
  return state.ended_at ? { says: 'ended', time: state.ended_at } : { says: 'off' };
}

/**
 * What is said beside a part that is not pushed and not read by its author alone. Of the reader's own work: teammates
 * read it, or its end. Of a teammate's: what it waits for before everybody reads it.
 */
export const SHARE_MARKS = {
  read: 'anchored.teamReads', readEnd: 'anchored.teamReadsEnd', notCommitted: 'anchored.notCommittedBadge', notPushed: 'anchored.notPushedBadge',
} as const;
export type ShareMark = keyof typeof SHARE_MARKS;

/** The mark of a part on its session's page. `shown` is what teammates read of the reader's own session, not given for a teammate's. */
export function partMark(part: Pick<AnchoredPart, 'kind' | 'no' | 'firstEvent' | 'events' | 'membersOnly'>, shown: AnchoredShown | undefined, listed: Listed | undefined): ShareMark | undefined {
  if (part.membersOnly) return part.kind === 'segment' ? 'notPushed' : 'notCommitted';
  if (!shown || part.firstEvent + part.events <= shown.first_event || openToAll(listed, part.kind === 'segment' ? part.no : undefined)) return undefined;
  return part.firstEvent >= shown.first_event ? 'read' : 'readEnd';
}

/**
 * Whether only the author reads a segment of the reader's own session, while teammates read what came after it: it was
 * said before the switch was turned on and is not pushed. Not said of one that opened in part, or opens on the next read.
 */
export function stillClosed(part: Pick<AnchoredPart, 'kind' | 'no' | 'firstEvent' | 'events'>, shown: AnchoredShown | undefined, listed: Listed | undefined): boolean {
  if (!shown || !listed || part.kind !== 'segment' || part.firstEvent + part.events > shown.first_event) return false;
  return !listed.commits.some(commit => commit.segment_no === part.no && (commit.open || commit.open_part || commit.opens_unstored));
}

/** Whether the commands of a session are all counted. Those of a part whose beginning a teammate does not show are not. */
export function commandsCounted({ shared, shown }: Pick<AnchoredSessionSummary, 'shared' | 'shown'>): boolean {
  return !shared || !shown;
}

type Listed = Pick<AnchoredSessionSummary, 'shared' | 'shown' | 'commits' | 'uncommitted' | 'started_at'>;
/** Whether everybody who may view the repository reads the segment with this number, or the part after the last commit. */
function openToAll(summary: Listed | undefined, segment?: number): boolean {
  return segment === undefined ? summary?.uncommitted?.open === 'whole' : Boolean(summary?.commits.some(commit => commit.segment_no === segment && commit.open));
}

const at = (value: string | undefined): number => (value ? Date.parse(value) : NaN);
/** Git keeps the time of a commit in whole seconds. */
const COMMIT_TIME_MS = 999;

/**
 * The same mark in a list, whose parts have times and no events: of the segment with this number, or of the part after
 * the last commit. What is shown goes on to the end of the session, so the end of that part is always in it.
 */
export function listedMark(summary: Listed, segment?: number): ShareMark | undefined {
  const commits = summary.commits.filter(commit => commit.segment_no === segment);
  if (summary.shared) return segment === undefined ? summary.uncommitted?.members_only ? 'notCommitted' : undefined : commits.some(commit => commit.members_only) ? 'notPushed' : undefined;
  const since = at(summary.shown?.since);
  if (Number.isNaN(since) || openToAll(summary, segment)) return undefined;
  if (segment === undefined) return !summary.uncommitted ? undefined : at(summary.uncommitted.started_at) >= since ? 'read' : 'readEnd';
  const ended = (no: number) => Math.max(...summary.commits.filter(commit => commit.segment_no === no).map(commit => at(commit.created_at)));
  if (!(ended(segment) + COMMIT_TIME_MS >= since)) return undefined;
  return (segment === 1 ? at(summary.started_at) : ended(segment - 1)) >= since ? 'read' : 'readEnd';
}

/** The mark of a whole session in a list: of the reader's own, whether teammates read it or its end. */
export function sessionMark(summary: Listed): ShareMark | undefined {
  if (summary.shared || !summary.shown) return undefined;
  return at(summary.started_at) >= at(summary.shown.since) ? 'read' : 'readEnd';
}

/** One mark for a commit that several segments end at. */
export function commitMark(marks: (ShareMark | undefined)[]): ShareMark | undefined {
  const given = marks.filter(Boolean);
  if (given.includes('notPushed')) return 'notPushed';
  return given.length === 0 ? undefined : given.length === marks.length && marks.every(mark => mark === 'read') ? 'read' : 'readEnd';
}

/** Whether all of a part was said before the reader turned the switch on. Only when that is known. */
export function saidBefore(state: RestShareState | undefined, ended: string | undefined): boolean {
  return Boolean(state?.on) && at(state?.since) > at(ended);
}

/** Whether teammates read any of the reader's own work that is not pushed, or with `shared`, the reader any of theirs. */
export function anyShown(sessions: Iterable<Pick<AnchoredSessionSummary, 'shared' | 'shown'>>, shared = false): boolean {
  return [...sessions].some(summary => Boolean(summary.shared) === shared && summary.shown);
}

/** The sessions where nobody else has access to the repository: nothing of the reader's own is then said to be read by teammates. */
export function withoutTeammates(sessions: AnchoredSessionSummary[]): AnchoredSessionSummary[] {
  return sessions.map(summary => (summary.shared || !summary.shown ? summary : { ...summary, shown: undefined }));
}

/** Whether nobody but the reader reads any of these commits that are not pushed. */
export function onlyOwnCommits(commits: Pick<AnchoredCommitRow, 'links'>[], sessions: AnchoredIndex['sessions']): boolean {
  return commits.every(commit => commit.links.every(link => {
    const summary = sessions.get(anchoredKey(link.provider, link.session_id));
    return summary !== undefined && !summary.shared && !listedMark(summary, link.segment_no);
  }));
}

/** Whether a commit is known only because its author shows teammates the session that made it. */
export function shownCommit(commit: Pick<AnchoredCommitRow, 'links' | 'remote'> | undefined): boolean {
  return Boolean(commit && !commit.remote && commit.links.length > 0 && commit.links.every(link => link.membersOnly));
}

/** The first event at or after this one that can be read, and the place of its part. */
export function readableFrom(parts: AnchoredPart[], event: number): { part: number; event: number } | undefined {
  for (const [place, part] of parts.entries()) {
    const span = part.spans.find(([, to]) => to > event);
    if (span) return { part: place, event: Math.max(span[0], event) };
  }
  return undefined;
}
