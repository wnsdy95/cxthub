// What the page of the reader's own session says of its part after the last commit: that nobody else reads it, and what
// opens it. It goes by the class On Hold gives the part, so the page and that list say the same.
import type { AnchoredHeld, AnchoredHeldEntry } from './anchoredSessions';
import type { AnchoredSessionBody, AnchoredSessionSummary, Membership, Repository, User } from './types';

export interface RestNotice {
  /** The part is marked as read by the reader alone. */
  onlyYou: boolean;
  /** The head of the page says that teammates cannot read the part, and what opens it to them. */
  held: boolean;
  /** Set when its beginning is open and the rest is not: the head of the page says how far instead. */
  partial?: AnchoredHeldEntry['partial'];
}

/**
 * What is said of the part after the last commit of the session with this key. Nothing when the part is open, when the
 * server opens it by itself on its next read, when the session is archived or another member's, which On Hold does not
 * list, and when the server did not say what is open.
 *
 * A part still being worked on is marked and no more, and so are a part that opens with its parent, since no commit in
 * it opens it, and one of a single turn that ran no command, such as a closing question. A report from before the turn
 * marks says nothing of that, and the part then counts as more.
 */
export function restNotice(held: AnchoredHeld, key: string, rest: AnchoredSessionBody['uncommitted']): RestNotice | undefined {
  if (!held.marked || !rest) return undefined;
  const listed = [...held.groups, ...held.stale].flatMap(group => group.entries);
  const part = listed.find(entry => entry.kind === 'part' && entry.key === key);
  if (!part) return listed.some(entry => entry.subs.includes(key)) ? { onlyYou: true, held: false } : undefined;
  if (part.partial) return { onlyYou: false, held: false, partial: part.partial };
  const small = rest.turns?.length === 1 && rest.commands === 0;
  return { onlyYou: true, held: part.class !== 'in-progress' && !small };
}

/**
 * The commit to write a note at, for what was decided after it: the last one the session made, or its copy on the remote
 * where a rebase or a cherry-pick replaced it. Undefined for a session without a commit.
 */
export function lastCommit(segments: AnchoredSessionBody['segments'], summary: Pick<AnchoredSessionSummary, 'commits'> | undefined): string | undefined {
  const sha = segments.flatMap(segment => segment.commits).at(-1)?.sha;
  const listed = summary?.commits.find(commit => commit.sha === sha);
  return listed?.on_remote === false && listed.copies?.length ? listed.copies[0] : sha;
}

/**
 * Whether nobody but the reader can read the repository, so that nobody has to be told what others do not see: it is
 * private, it is in the reader's own space, where no organization or team gives access, and the list of members was read
 * and names nobody else.
 */
export function onlyReader(repository: Pick<Repository, 'visibility' | 'owner_username'>, reader: Pick<User, 'id' | 'username'> | null | undefined, members: Pick<Membership, 'user_id'>[] | undefined): boolean {
  if (!reader?.username || !members) return false;
  return repository.visibility !== 'public' && repository.owner_username === reader.username && members.every(member => member.user_id === reader.id);
}
