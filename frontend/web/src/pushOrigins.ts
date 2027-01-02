import type { PushCollector, PushOrigin, PushOriginView } from './types';
import { hiddenComputerNumber } from './computerName';

/**
 * Where a commit without a session came from, as far as the server knows.
 * The server stores each commit with the push it came with, and says of each
 * push whether a computer where cxt runs made it.
 */
export interface CommitOrigin {
  push: PushOrigin;
  /** The collector that said its clone made the push. */
  collector?: PushCollector;
  /** Collectors the push still waits for: one of them may still say that it made it. */
  waiting: PushCollector[];
  /** For a push that waits no more: collectors active in the week before it that said nothing since. */
  silent: PushCollector[];
}

function collectorsAt(view: PushOriginView, positions: number[] | undefined): PushCollector[] {
  return (positions ?? []).map(index => view.collectors[index]).filter((collector): collector is PushCollector => collector !== undefined);
}

/**
 * The origin of each push by its newest commit. The same commit pushed to two
 * branches is one commit: a push a collector claimed says more about it than
 * one nobody claimed, and otherwise the newer push is kept, which the server
 * lists first.
 */
export function pushOriginsByHead(view: PushOriginView | undefined): Map<string, CommitOrigin> {
  const byHead = new Map<string, CommitOrigin>();
  if (!view) return byHead;
  for (const push of view.pushes) {
    const held = byHead.get(push.sha);
    if (held && (held.push.collector !== undefined || push.collector === undefined)) continue;
    byHead.set(push.sha, {
      push,
      collector: push.collector === undefined ? undefined : view.collectors[push.collector],
      waiting: collectorsAt(view, push.waiting),
      silent: collectorsAt(view, push.silent),
    });
  }
  return byHead;
}

/** A commit came with a push; where that push came from is where the commit came from. */
export function commitOrigin(byHead: Map<string, CommitOrigin>, pushHead: string | undefined): CommitOrigin | undefined {
  return pushHead ? byHead.get(pushHead) : undefined;
}

/** With more computers than this to name, a sentence names the first ones and counts the others. */
const NAMED_COMPUTERS = 3;

/**
 * The computers the sentence about a commit without a session speaks of, the one heard last first: it was the one in
 * use nearest to the push. `said` are those the sentence names; the others are in a list of their own.
 */
export function namedCollectors(origin: CommitOrigin): { all: PushCollector[]; said: PushCollector[] } {
  const state = originNoteState(origin);
  const all = state === 'unknown' ? [...origin.waiting] : state === 'no_cxt_silent' ? [...origin.silent] : origin.collector ? [origin.collector] : [];
  all.sort((left, right) => Date.parse(right.heard_at) - Date.parse(left.heard_at));
  return { all, said: all.length > NAMED_COMPUTERS ? all.slice(0, NAMED_COMPUTERS - 1) : all };
}

/** The caller's own collectors whose last run failed: the one person who can repair them is told. */
export function ownFailingCollectors(view: PushOriginView | undefined): PushCollector[] {
  return (view?.collectors ?? []).filter(collector => collector.own && collector.failing);
}

/**
 * How a collector is named, by the first that holds: the name its member gave it; the title of the cloud session it
 * runs in, as the reader's list of sessions shows it; its machine's label, or for a cloud collector the session's short
 * identifier. A computer whose name its member does not show is a hidden computer: it is named by whose it is and a
 * short code (computerName.ts). `title` looks up a session's title; it gives nothing for a session the reader does not
 * have.
 */
export type CollectorLabel =
  | { kind: 'name' | 'title' | 'machine'; text: string }
  | { kind: 'computer'; by: string; number: number }
  | { kind: 'cloud'; id: string }
  | { kind: 'none' };

export function collectorLabel(collector: PushCollector | undefined, title: (provider: string, sessionId: string) => string | undefined): CollectorLabel {
  if (!collector) return { kind: 'none' };
  if (collector.name) return { kind: 'name', text: collector.name };
  const titled = collector.session && title(collector.session.provider, collector.session.session_id);
  if (titled) return { kind: 'title', text: titled };
  if (collector.cloud) return { kind: 'cloud', id: collector.cloud };
  const number = hiddenComputerNumber(collector.machine);
  if (number !== null) return { kind: 'computer', by: collector.by_name || collector.by || '', number };
  if (collector.machine) return { kind: 'machine', text: collector.machine };
  return { kind: 'none' };
}

/** One collector the waiting pushes wait for: when its wait ends, the latest end among the pushes that wait for it. */
export interface WaitedCollector { collector: PushCollector; waitEnds: string; pushes: number }

/** The pushes that still wait, and the collectors they wait for, each once, the one whose wait ends last first. */
export interface Waiting { pushes: PushOrigin[]; collectors: WaitedCollector[] }

export function waitingPushes(view: PushOriginView | undefined): Waiting {
  const pushes = (view?.pushes ?? []).filter(push => push.state === 'unknown' && (push.waiting?.length ?? 0) > 0);
  const byPosition = new Map<number, WaitedCollector>();
  for (const push of pushes) {
    for (const index of push.waiting ?? []) {
      const collector = view?.collectors[index];
      if (!collector) continue;
      const ends = push.wait_until ?? push.at;
      const held = byPosition.get(index);
      if (!held) byPosition.set(index, { collector, waitEnds: ends, pushes: 1 });
      else {
        held.pushes += 1;
        if (Date.parse(ends) > Date.parse(held.waitEnds)) held.waitEnds = ends;
      }
    }
  }
  const collectors = [...byPosition.values()].sort((left, right) => Date.parse(right.waitEnds) - Date.parse(left.waitEnds));
  return { pushes, collectors };
}

/**
 * Who may stop waiting for a collector, as the server decides: a member who may write in a repository that takes
 * writes, for their own collector, and whoever manages it, for anyone's. `write` is false for a reader who only views,
 * for a visitor, and in an archived repository.
 */
export function mayStopWaiting(collector: PushCollector, write: boolean, manage: boolean): boolean {
  return write && Boolean(collector.id) && !collector.stopped && (collector.own || manage);
}

/** Who may rename a collector: its own account, as a member who may write in a repository that takes writes. */
export function mayRename(collector: PushCollector, write: boolean): boolean {
  return write && collector.own && Boolean(collector.id);
}

/** The wait a repository may choose, in whole days. */
export const MAX_WAIT_DAYS = 30;
export function clampWaitDays(value: number): number {
  return Number.isFinite(value) ? Math.min(MAX_WAIT_DAYS, Math.max(0, Math.round(value))) : 0;
}

/**
 * What is said of a push: its state, except that a push no collector claimed while some collector stayed silent is
 * not said to have come from a computer without cxt.
 */
export type OriginNoteState = PushOrigin['state'] | 'no_cxt_silent';
export function originNoteState(origin: CommitOrigin): OriginNoteState {
  return origin.push.state === 'no_cxt' && origin.silent.length > 0 ? 'no_cxt_silent' : origin.push.state;
}
