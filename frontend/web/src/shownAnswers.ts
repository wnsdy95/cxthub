// What is kept of the sessions their authors show teammates before they are pushed. What a teammate may read changes
// without a new report: when the author turns it off or on, and with a push. So the keys of what is kept name what could
// be read, and what an author stopped showing is taken out of memory as soon as an answer says so.
import type { QueryKey } from '@tanstack/react-query';
import { anchoredKey, type AnchoredPart } from './anchoredSessions';
import type { AnchoredSearchHit, AnchoredSession, AnchoredSessionSummary, AnchoredShown } from './types';

/** What can be read of a session, for the keys of its conversation. Empty for a session that can be read as a whole. */
export function openMark(parts: AnchoredPart[], shown: AnchoredShown | undefined): string {
  if (!parts.some(part => part.hidden || part.partial || part.membersOnly)) return '';
  const since = parts.some(part => part.membersOnly) ? shown?.since ?? '' : '';
  return `${since};${parts.flatMap(part => part.spans.map(([from, to]) => `${from}-${to}`)).join(',')}`;
}

/** What stands for a conversation in the keys of its long messages. */
export function conversationHash(provider: string, sessionId: string, revision: number, mark: string): string {
  return `anchored:${provider}/${sessionId}@${revision}${mark && `#${mark}`}`;
}

/** What stands for the reports of the sessions that end a segment at a commit, in the keys of what its page reads. */
export function commitReports(sessions: Pick<AnchoredSessionSummary, 'provider' | 'session_id' | 'revision' | 'shown'>[]): string {
  return sessions.map(({ provider, session_id: id, revision, shown }) => `${anchoredKey(provider, id)}@${revision}${shown ? `#${shown.since}` : ''}`).join(',');
}

interface Held { provider: string; id: string; since: string }
/** The sessions a kept answer holds something of that was shown before a push, and since when each was shown in it. */
function shownIn(key: QueryKey, data: unknown): Held[] {
  const [kind, , provider, id] = key.map(String);
  const of = (since: string | undefined): Held[] => (since ? [{ provider, id, since }] : []);
  if (kind === 'anchored-session') return of((data as AnchoredSession | undefined)?.body?.shown?.since);
  // What a commit's page reads names its sessions in the key (commitReports).
  if (kind === 'anchored-commit' || kind === 'anchored-commit-summaries') return [...id.matchAll(/([^,:]+):([^,@]+)@\d+#([^,]+)/g)].map(([, tool, session, since]) => ({ provider: tool, id: session, since }));
  if (kind !== 'anchored-events' && kind !== 'anchored-tools') return [];
  const long = /^anchored:([^/]+)\/(.+)@\d+#([^;]*);/.exec(provider);
  if (long) return long[3] ? [{ provider: long[1], id: long[2], since: long[3] }] : [];
  const mark = key[kind === 'anchored-events' ? 6 : 7];
  return of(typeof mark === 'string' ? mark.split(';')[0] : undefined);
}

/** Whether an answer holds something that was shown before a push. */
export function holdsShown(key: QueryKey, data?: unknown): boolean {
  return shownIn(key, data).length > 0;
}

/** Since when a session is shown now: empty for one that is not, undefined for one nothing is known of. */
export type ShownSince = (provider: string, id: string) => string | undefined;
/** What the list says is shown to the reader now. `commit`: whether a commit is known only through such a session. */
export interface ShownNow { since: ShownSince; commit: (sha: string) => boolean }
export function shownNow(listed: AnchoredSessionSummary[]): ShownNow {
  const sessions = new Map(listed.map(summary => [anchoredKey(summary.provider, summary.session_id), summary]));
  const commits = new Set(listed.flatMap(summary => summary.commits.filter(commit => commit.members_only).map(commit => commit.sha)));
  return {
    since: (provider, id) => {
      const summary = sessions.get(anchoredKey(provider, id));
      // The reader's own sessions are theirs to read, whoever else does.
      return summary && !summary.shared ? undefined : summary?.shown?.since ?? '';
    },
    commit: sha => commits.has(sha),
  };
}

/** Whether a kept answer holds what the reader was shown before it was pushed and is not shown any more. */
export function closedAnswer(repoId: string, now: ShownSince, key: QueryKey, data?: unknown): boolean {
  return key[1] === repoId && shownIn(key, data).some(held => {
    const since = now(held.provider, held.id);
    return since !== undefined && since !== held.since;
  });
}

/** Whether a search found something its author does not show any more: it is not drawn, and not kept. */
export function closedHit(hit: AnchoredSearchHit, now: ShownNow): boolean {
  if (!hit.shown) return false;
  if (hit.kind === 'commit') return !now.commit(hit.commit ?? '');
  const since = now.since(hit.provider ?? '', hit.session_id ?? '');
  return since !== undefined && since !== hit.shown.since;
}
