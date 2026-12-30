// The times of a trial as the pages count them.
import { GiB, type BillingSpace } from './billing';

const DAY = 86_400_000;
const midnight = (time: number) => new Date(time).setHours(0, 0, 0, 0);

/** The days until a trial ends, by the reader's calendar: 0 on its last day. */
export function daysLeft(endsAt: string | undefined, now = Date.now()): number {
  // Rounded: a day is an hour shorter or longer when the clocks change.
  return Math.max(0, Math.round((midnight(Date.parse(endsAt ?? '')) - midnight(now)) / DAY)) || 0;
}

/** Whether a trial is in its last three days: its owners are told what follows. */
export const endsSoon = (endsAt: string | undefined, now = Date.now()): boolean => Date.parse(endsAt ?? '') - now <= 3 * DAY;

/** How long after its end a trial is told of in full. */
export const endedLately = (endsAt: string | undefined, now = Date.now()): boolean => now - Date.parse(endsAt ?? '') <= 14 * DAY;

/** When a trial that starts now ends. It lasts its days to the minute. */
export const trialEnd = (days: number, now = Date.now()): string => new Date(now + days * DAY).toISOString();

/**
 * The repositories of a trial that hold more than Free gives each: those that can take uploads for some days after its end,
 * and those that cannot. One with a plan of its own, or a public one, keeps its own limit.
 */
export function overFree(space: BillingSpace, repositories: readonly BillingSpace[]): { over: number; full: number } {
  const free = space.kind === 'repository' ? [space] : repositories.filter((each) => !each.public && each.entitlement.tier === 'free');
  const held = free.map((each) => each.storage.current_bytes);
  return { over: held.filter((bytes) => bytes > GiB && bytes <= 10 * GiB).length, full: held.filter((bytes) => bytes > 10 * GiB).length };
}

/** What a repository is called by is its address; a space has a name. */
export const nameOf = (space: BillingSpace): string => (space.kind === 'repository' ? space.slug : space.name);
