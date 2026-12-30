// Whether our server answers. A request that got no answer of ours raises the question (api.ts); it is settled here by
// asking the health endpoint, so one failed request, an error of our own or the reader's own network never count as an
// outage. While the server is down it is asked again now and then, and whoever waits for it is told when it is back.
import { isHealthy, nextCheck, outageAt, plannedWindows, windowsAfter, type PlannedWindow } from './maintenance';

export interface ServerStatus {
  /** `checking`: a request got no answer of ours, and it is not known yet why. */
  phase: 'up' | 'checking' | 'down';
  windows: readonly PlannedWindow[];
}

const HEALTH = `${(import.meta.env.VITE_API_BASE as string | undefined) ?? '/api/v1'}/health`;
/**
 * Served by the web host, not by the server: it holds the planned times, and shows that the reader's network works. The
 * app begins with what the file said when it was built, so that a notice is there from the first drawing on.
 */
const PLANNED = '/maintenance.json';
/** Before each try. A restart answers with errors for a few seconds, and is no outage. */
const TRIES = [0, 3_000, 5_000];
const TIME_LIMIT = 5_000;
/** A server that answered so shortly ago is up: what failed was the request. */
const RECENT = 5_000;
/** An open page reads the planned times again after so long. */
const PLANNED_AGAIN = 60 * 60_000;

let status: ServerStatus = { phase: 'up', windows: [] };
let started = false;
let since = 0;
let answeredAt = -Infinity;
let checkedAt = -Infinity;
let plannedAt = 0;
let timer = 0;
/** What to wait before the next checks, before the usual pace begins. */
let soon: number[] = [];
let question: Promise<boolean> | undefined;
const listeners = new Set<() => void>();

export const serverStatus = (): ServerStatus => status;
export function onServerStatus(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}
function set(next: Partial<ServerStatus>): void {
  status = { ...status, ...next };
  for (const listener of [...listeners]) listener();
}

// The time is the web host's, from the Date header of its answers, and runs on with the browser's steady clock: the
// computer's own clock may be wrong or be changed. Every check sets it again, as after sleep. Until an answer named a
// time, the computer's clock is all there is.
let clock: { at: number; time: number } | undefined;
export function serverTime(): number {
  return clock ? clock.time + (performance.now() - clock.at) : Date.now();
}
function readClock(response: Response): void {
  const time = Date.parse(response.headers.get('Date') ?? '');
  if (Number.isFinite(time)) clock = { at: performance.now(), time };
}

const wait = (ms: number) => new Promise<void>((resolve) => { window.setTimeout(resolve, ms); });

async function ask(address: string): Promise<{ response: Response; body: unknown } | undefined> {
  const limit = new AbortController();
  const stop = window.setTimeout(() => limit.abort(), TIME_LIMIT);
  try {
    const response = await fetch(address, { cache: 'no-store', signal: limit.signal });
    readClock(response);
    let body: unknown;
    try { body = JSON.parse(await response.text()); } catch { /* not JSON */ }
    return { response, body };
  } catch {
    return undefined;
  } finally {
    window.clearTimeout(stop);
  }
}

async function answers(): Promise<boolean> {
  const got = await ask(HEALTH);
  checkedAt = performance.now();
  const up = got !== undefined && isHealthy(got.response, got.body);
  if (up) answeredAt = checkedAt;
  return up;
}

/** Reads the planned times. False when the web host does not answer either, which is then the reader's own network. */
async function readPlanned(): Promise<boolean> {
  const got = await ask(PLANNED);
  if (!got || got.response.status >= 500) return false;
  plannedAt = performance.now();
  set({ windows: got.response.ok ? plannedWindows(got.body, location.origin) : [] });
  return true;
}

async function settle(): Promise<boolean> {
  set({ phase: 'checking' });
  for (const [n, delay] of TRIES.entries()) {
    if (delay) await wait(delay);
    if (await answers()) {
      set({ phase: 'up' });
      return false;
    }
    // In a planned window one try is enough to say so. The other tries follow while it is shown, should it be wrong.
    if (n === 0 && await readPlanned() && outageAt(status.windows, serverTime()).kind === 'planned') return goDown(TRIES.slice(1));
    // The browser says it is offline, and the web host does not answer either: whoever waits is told at once.
    if (!navigator.onLine && !await readPlanned()) {
      set({ phase: 'up' });
      return false;
    }
  }
  if (await readPlanned()) return goDown([]);
  set({ phase: 'up' });
  return false;
}

function goDown(first: number[]): true {
  since = serverTime();
  soon = first;
  set({ phase: 'down' });
  schedule(soon.shift());
  return true;
}

/** A request got no answer of ours: whether the server is down. Asked by several requests at once, it is settled once. */
export function confirmDown(): Promise<boolean> {
  if (!started) return Promise.resolve(false);
  if (status.phase === 'down') return Promise.resolve(true);
  if (!question && performance.now() - answeredAt < RECENT) return Promise.resolve(false);
  question ??= settle().finally(() => { question = undefined; });
  return question;
}

function schedule(delay = nextCheck({ now: serverTime(), since, windows: status.windows, hidden: document.hidden, random: Math.random() })): void {
  window.clearTimeout(timer);
  timer = window.setTimeout(() => void check(), delay);
}

async function check(): Promise<void> {
  if (status.phase !== 'down') return;
  if (await answers()) {
    window.clearTimeout(timer);
    set({ phase: 'up', windows: windowsAfter(status.windows, serverTime()) });
    return;
  }
  // The window may have been moved meanwhile.
  await readPlanned();
  schedule(soon.shift());
}

/** Waits until the server is back, or until the request that waits is given up. */
export function serverBack(signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const done = () => {
      if (status.phase === 'down' && !signal?.aborted) return;
      forget();
      signal?.removeEventListener('abort', done);
      if (signal?.aborted) reject(signal.reason); else resolve();
    };
    const forget = onServerStatus(done);
    signal?.addEventListener('abort', done);
    done();
  });
}

/** From here on a request without an answer is looked into. Without it (a unit test) every failure stays what it is. */
export function startServerStatus(): void {
  if (started) return;
  started = true;
  set({ windows: plannedWindows(import.meta.env.VITE_PLANNED_MAINTENANCE, location.origin) });
  plannedAt = performance.now();
  const planned = () => {
    if (status.phase === 'up' && !document.hidden && performance.now() - plannedAt > PLANNED_AGAIN) void readPlanned();
  };
  window.setInterval(planned, PLANNED_AGAIN / 4);
  const seen = () => {
    planned();
    if (status.phase !== 'down') return;
    // Shown again, or connected again: soon, but not with everybody else.
    if (!document.hidden && performance.now() - checkedAt > 15_000) schedule(Math.random() * 3_000);
    else schedule();
  };
  document.addEventListener('visibilitychange', seen);
  window.addEventListener('online', seen);
}
