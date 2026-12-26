// The rules of a maintenance: which planned window is on, what counts as an answer of our server, how much time is
// left and when to ask again. No state, no network and no clock of its own; serverStatus.ts gives it those.

/** A planned maintenance, in milliseconds since 1970 (UTC). */
export interface PlannedWindow { start: number; end: number }

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
/** The server may be stopped a little before the planned start. */
const EARLY = 10 * MINUTE;
/** So long after the planned end an outage is still that maintenance; later, a file nobody cleared counts no more. */
const OVERRUN = 6 * HOUR;
const LONGEST = 24 * HOUR;
/** People are told so long beforehand. */
const AHEAD = 7 * 24 * HOUR;
const UTC = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2})?Z$/;

/**
 * The windows public/maintenance.json names for the site at `site`. The file goes with the code to whoever runs it, and
 * says whose maintenance it is. What is not a window (no UTC time, an end before its start, more than a day) is left out.
 */
export function plannedWindows(file: unknown, site: string): PlannedWindow[] {
  const { origin, windows: list } = (file && typeof file === 'object' ? file : {}) as { origin?: unknown; windows?: unknown };
  if (origin !== site || !Array.isArray(list)) return [];
  return list.flatMap((entry: unknown) => {
    const { start, end } = (entry && typeof entry === 'object' ? entry : {}) as { start?: unknown; end?: unknown };
    if (typeof start !== 'string' || typeof end !== 'string' || !UTC.test(start) || !UTC.test(end)) return [];
    const window = { start: Date.parse(start), end: Date.parse(end) };
    return window.end > window.start && window.end - window.start <= LONGEST ? [window] : [];
  });
}

/** The window an outage at `now` belongs to: one that is on, else the one that ended last. */
export function windowAt(windows: readonly PlannedWindow[], now: number): PlannedWindow | undefined {
  const near = windows.filter((window) => now >= window.start - EARLY && now < window.end + OVERRUN);
  const on = near.filter((window) => now < window.end).sort((a, b) => a.end - b.end);
  return on[0] ?? near.sort((a, b) => b.end - a.end)[0];
}

/** The window people are told about while the server is up: the next one, until its end, as it may start late. */
export function comingWindow(windows: readonly PlannedWindow[], now: number): PlannedWindow | undefined {
  return windows.filter((window) => now >= window.start - AHEAD && now < window.end).sort((a, b) => a.start - b.start)[0];
}

/** The windows still to come once the server is back at `now`: the one it was down for is over, even before its planned end. */
export function windowsAfter(windows: readonly PlannedWindow[], now: number): PlannedWindow[] {
  return windows.filter((window) => now < window.start - EARLY);
}

/** What is said: planned with time left, planned but longer than that, or not planned. */
export type Outage = { kind: 'planned'; end: number; left: number } | { kind: 'late' } | { kind: 'unplanned' };
export function outageAt(windows: readonly PlannedWindow[], now: number): Outage {
  const window = windowAt(windows, now);
  if (!window) return { kind: 'unplanned' };
  return now < window.end ? { kind: 'planned', end: window.end, left: window.end - now } : { kind: 'late' };
}

/** The time left in its numbers, never below zero. A started second counts whole, so 0:01 is the last before the end. */
export function countdown(left: number): { hours: number; minutes: number; seconds: number } {
  const all = Math.max(0, Math.ceil(left / 1000));
  return { hours: Math.floor(all / 3600), minutes: Math.floor(all / 60) % 60, seconds: all % 60 };
}

/** How long until the time left has another number: a clock that waits this long each time skips none, however late it wakes. */
export function nextSecond(left: number): number {
  return left % 1000 || 1000;
}

/** Whether a body is an error in our server's own form. A proxy, or a stopped service's page, answers something else. */
export function isServerError(body: unknown): boolean {
  const error = body && typeof body === 'object' ? (body as { error?: unknown }).error : undefined;
  if (!error || typeof error !== 'object') return false;
  const { code, message } = error as { code?: unknown; message?: unknown };
  return typeof code === 'string' || typeof message === 'string';
}

interface Answer { status: number; headers: { has(name: string): boolean } }

/**
 * Whether an answer is the web host's own error: Vercel's, which can come as JSON in the same form as ours, or Cloudflare's
 * question whether the visitor is a person, which a request of the page cannot answer.
 */
export const isHostError = (response: Answer): boolean => response.headers.has('X-Vercel-Error') || response.headers.has('Cf-Mitigated');

/**
 * Whether a failed request was answered by our server. A 5xx is, only in our server's own form, and so is a 429: Cloudflare
 * answers with one of its own once a day's free requests are used up.
 */
export function isServerAnswer(response: Answer, body: unknown): boolean {
  return !isHostError(response) && ((response.status < 500 && response.status !== 429) || isServerError(body));
}

/** Whether an answer of the health endpoint says that our server is there. Any JSON of ours does, a refusal too. */
export function isHealthy(response: Answer, body: unknown): boolean {
  if (isHostError(response)) return false;
  return isServerError(body) || (response.status === 200 && (body as { status?: unknown } | undefined)?.status === 'ok');
}

/** How long to wait before asking again whether the server is back. `random` is from 0 to 1, so that readers do not all ask at once. */
export function nextCheck({ now, since, windows, hidden, random }: { now: number; since: number; windows: readonly PlannedWindow[]; hidden: boolean; random: number }): number {
  const between = (from: number, to: number) => from + random * (to - from);
  const outage = outageAt(windows, now);
  const left = outage.kind === 'planned' ? outage.left : Infinity;
  const wait = hidden ? between(4.5 * MINUTE, 5.5 * MINUTE)
    : outage.kind === 'planned' && left > 5 * MINUTE ? between(2 * MINUTE, 3 * MINUTE)
      : now - since > 10 * MINUTE && outage.kind !== 'planned' ? between(MINUTE, 2 * MINUTE)
        : between(20_000, 40_000);
  // Once soon after the planned end, whatever the pace.
  return Math.min(wait, left + between(1_000, 20_000));
}
