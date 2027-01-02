// A private repository of two people, alice who reads and mina, for the tests of what is shown to teammates before it is
// pushed. The world a test changes is what the server holds; the answers follow it as the server's do.
import type { Page } from '@playwright/test';
import type { AnchoredCommitSegment, AnchoredSearchHit, AnchoredSessionBody, AnchoredSessionSummary, AnchoredShown, PushCollector, RestShareState } from '../src/types';
import { installApiFixture, type ApiRequest, type ApiResponse } from './api-fixture';

export const sha = (letter: string) => letter.repeat(40);
export const minutesAgo = (minutes: number) => new Date(Math.floor(Date.now() / 60_000) * 60_000 - minutes * 60_000).toISOString();
const HASH = `sha256:${'0'.repeat(64)}`;

export interface World {
  role: string; visibility: 'private' | 'public'; archived: boolean; owner: string; members: string[]; signedIn: boolean;
  /** Not given for a server that does not know the switch. */
  share?: RestShareState;
  /** Given for a server that does not save the switch. */
  refuses?: number;
  /** Given once the reader may read nothing of the repository any more: what every question about it is answered with. */
  lost?: number;
  sessions: AnchoredSessionSummary[]; bodies: Record<string, AnchoredSessionBody>;
  /** The events of each session that the reader may read, each range as its first event and the one after its last. */
  open: Record<string, [number, number][]>;
  segments: Record<string, AnchoredCommitSegment[]>; hits: AnchoredSearchHit[]; collectors: PushCollector[];
  revision: number;
}

const summary = (id: string, more: Partial<AnchoredSessionSummary>): AnchoredSessionSummary => ({ provider: 'claude', session_id: id, sub: false, revision: 1, body_hash: HASH, records: 40, commands: 6,
  segments: 2, machine: 'laptop', content: true, commits: [], updated_at: minutesAgo(80), ...more });
const range = (first_event: number, events: number, commands: number, started: number, ended: number) =>
  ({ first: `m${first_event}`, last: `n${first_event}`, first_ordinal: first_event, last_ordinal: first_event + events - 1, commands, first_event, events, started_at: minutesAgo(started), ended_at: minutesAgo(ended) });
const commit = (letter: string, subject: string) => ({ sha: sha(letter), rule: 'printed-number' as const, subject });
const body = (more: Partial<AnchoredSessionBody>): AnchoredSessionBody => ({ rule_version: 1, sub: false, scope: 'working-folder', records: 40, commands: 6, copied_records: 0, segments: [], ...more });
const base = { archived: false, visibility: 'private' as const, owner: 'alice', members: ['alice', 'mina'], signedIn: true, segments: {}, hits: [], collectors: [], revision: 1 };

/** What the author is told of it: since when, and from which event on. */
export const shownFrom = (minutes: number, first_event: number): AnchoredShown => ({ since: minutesAgo(minutes), first_event });
/**
 * Alice's own work: a session with a pushed commit, one that is not pushed and a part after it, and a session that made
 * no commit and was left alone earlier. `shown` is what teammates read of the first.
 */
export function author(share?: RestShareState, shown?: AnchoredShown): World {
  const mine = summary('mine', { started_at: minutesAgo(360), ended_at: minutesAgo(90), ...(shown ? { shown } : {}),
    commits: [
      { ...commit('a', 'Read the settings file'), segment_no: 1, created_at: minutesAgo(300), on_remote: true, open: true },
      { ...commit('b', 'Keep old settings names'), segment_no: 2, created_at: minutesAgo(120), on_remote: false, open: false },
    ],
    uncommitted: { commands: 2, started_at: minutesAgo(118), ended_at: minutesAgo(90), places: [{ worktree: 'app', branch: 'settings', rule: 'recorded-by-tool' }], unplaced: false, open: 'none' } });
  const earlier = summary('earlier', { title: { text: 'Try another parser' } as AnchoredSessionSummary['title'], segments: 0, records: 12, commands: 3, started_at: minutesAgo(400), ended_at: minutesAgo(200),
    uncommitted: { commands: 3, started_at: minutesAgo(400), ended_at: minutesAgo(200), places: [], unplaced: true, open: 'none' } });
  return { ...base, role: 'member', share, sessions: [mine, earlier],
    bodies: {
      mine: body({ machine: 'laptop', started_at: minutesAgo(360), ended_at: minutesAgo(90), content: { events: 32 }, ...(shown ? { shown } : {}),
        segments: [
          { ...range(0, 10, 2, 360, 300), closes_turn: false, commits: [commit('a', 'Read the settings file')] },
          { ...range(10, 10, 2, 299, 120), closes_turn: false, commits: [commit('b', 'Keep old settings names')] },
        ],
        uncommitted: { ...range(20, 12, 2, 118, 90), places: [{ worktree: 'app', branch: 'settings', rule: 'recorded-by-tool' }], unplaced: false } }),
      earlier: body({ machine: 'laptop', records: 12, commands: 3, started_at: minutesAgo(400), ended_at: minutesAgo(200), content: { events: 12 }, uncommitted: { ...range(0, 12, 3, 400, 200), places: [], unplaced: true } }),
    },
    open: { mine: [[0, 32]], earlier: [[0, 12]] },
    segments: { [sha('b')]: [{ provider: 'claude', session_id: 'mine', segment_no: 2, rule: 'printed-number', segment: { ...range(10, 10, 2, 299, 120), closes_turn: false, commits: [commit('b', 'Keep old settings names')] } }] } };
}

const PIECE: AnchoredShown = { since: minutesAgo(150), first_event: 14, last_turn_event: 36, open: [[14, 28], [31, 40]] };
/** Mina's session as a teammate reads it while she shows it: a pushed commit, the end of one that is not pushed, and what follows it with something left out. */
export function teammate(): World {
  const second = { ...range(14, 6, 0, 150, 120), closes_turn: false, commits: [commit('b', 'Keep old settings names')], members_only: true, before_hidden: true };
  const first = { ...range(0, 10, 2, 360, 300), closes_turn: false, commits: [commit('a', 'Read the settings file')] };
  const { open: _, ...listed } = PIECE;
  return { ...base, role: 'member', share: { on: false },
    sessions: [summary('theirs', { shared: true, uploader: 'mina-id', uploader_name: 'mina', machine: undefined, commands: 4, started_at: minutesAgo(360), ended_at: minutesAgo(90), shown: listed,
      commits: [
        { ...commit('a', 'Read the settings file'), segment_no: 1, created_at: minutesAgo(300), on_remote: true },
        { ...commit('b', 'Keep old settings names'), segment_no: 2, created_at: minutesAgo(120), on_remote: false, members_only: true },
      ],
      uncommitted: { commands: 2, started_at: minutesAgo(118), ended_at: minutesAgo(90), places: [], unplaced: false, members_only: true } })],
    bodies: { theirs: body({ commands: 4, started_at: minutesAgo(360), ended_at: minutesAgo(90), content: { events: 40 }, shown: PIECE, segments: [first, second],
      uncommitted: { ...range(20, 20, 2, 118, 90), places: [], unplaced: false, members_only: true } }) },
    open: { theirs: [[0, 10], ...PIECE.open!] },
    segments: {
      [sha('a')]: [{ provider: 'claude', session_id: 'theirs', segment_no: 1, rule: 'printed-number', segment: first, shown: listed, after_last_commit: { from: 14, until: 40, last_turn_event: 36, last_at: minutesAgo(90) } }],
      [sha('b')]: [{ provider: 'claude', session_id: 'theirs', segment_no: 2, rule: 'printed-number', segment: second, shown: listed, after_last_commit: { from: 20, until: 40, last_turn_event: 36, last_at: minutesAgo(90) } }],
    },
    hits: [
      { kind: 'segment', title: 'user', snippet: 'words 32 about settings', provider: 'claude', session_id: 'theirs', rest: true, event: 32, shown: listed },
      { kind: 'segment', title: 'assistant', snippet: 'words 3 about settings', provider: 'claude', session_id: 'theirs', segment_no: 1, event: 3 },
      { kind: 'commit', title: 'Keep old settings names', commit: sha('b'), at: minutesAgo(120), shown: listed },
    ] };
}

/** Mina pushed the beginning of what follows her commit in another clone, and shows what she said later. */
export function pushedBeginning(): World {
  const world = teammate(), shown: AnchoredShown = { since: minutesAgo(100), first_event: 30, open: [[30, 40]] };
  const { open: _, ...listed } = shown;
  world.sessions[0] = { ...world.sessions[0], shown: listed, segments: 1, commits: world.sessions[0].commits.slice(0, 1),
    uncommitted: { commands: 1, started_at: minutesAgo(299), ended_at: minutesAgo(200), places: [], unplaced: false, members_only: true } };
  world.bodies.theirs = { ...world.bodies.theirs, shown, segments: world.bodies.theirs.segments.slice(0, 1), uncommitted: { ...range(10, 8, 1, 299, 200), places: [], unplaced: false, partial: true, members_only: true } };
  world.open.theirs = [[0, 18], [30, 40]];
  return world;
}

/**
 * Mina pushed nothing of it: only the end of the session is shown. The server counts neither the commands of a part whose
 * beginning it leaves out nor, in a list, the segments before it, and says where only the last part was worked.
 */
export function endOnly(): World {
  const world = teammate(), [listed] = world.sessions, { theirs } = world.bodies;
  world.sessions = [{ ...listed, commands: 2, segments: 1, commits: listed.commits.slice(1) }];
  world.bodies.theirs = { ...theirs, commands: 2, segments: [{ first: '', last: '', first_ordinal: 0, last_ordinal: 0, commands: 0, closes_turn: false, commits: [], hidden: true }, theirs.segments[1]],
    uncommitted: { ...theirs.uncommitted!, origin: { kind: 'local', computer: 'desk' } } };
  world.open.theirs = theirs.shown!.open!;
  return world;
}

/** Mina turned it off: only what is pushed is left. */
export function closed(world: World): void {
  const [{ shown: _, uncommitted: __, ...listed }] = world.sessions;
  world.sessions = [{ ...listed, segments: 2, commits: listed.commits.slice(0, 1) }];
  world.bodies.theirs = body({ started_at: minutesAgo(360), ended_at: minutesAgo(300), content: { events: 10 }, segments: [world.bodies.theirs.segments[0],
    { first: '', last: '', first_ordinal: 0, last_ordinal: 0, commands: 0, closes_turn: false, commits: [], hidden: true }] });
  world.open.theirs = [[0, 10]];
  world.segments = { [sha('a')]: [{ provider: 'claude', session_id: 'theirs', segment_no: 1, rule: 'printed-number', segment: world.bodies.theirs.segments[0] }] };
  world.hits = world.hits.filter(hit => !hit.shown);
  world.revision++;
}

function answer(world: World, { method, pathname, searchParams, body: sent }: ApiRequest): ApiResponse | undefined {
  const none = (status: number): ApiResponse => ({ status, body: { error: { message: 'refused' } } });
  const repository = { id: 'repository', name: 'app', slug: 'app', owner_username: world.owner, visibility: world.visibility, archived: world.archived };
  const path = decodeURIComponent(pathname).replace(/^\/api\/v1/, '');
  if (path === '/me') return world.signedIn ? { body: { id: 'alice-id', username: 'alice', locale: 'en' } } : none(401);
  if (path === '/repos' && method === 'GET') return { body: [{ id: 'repo', default_branch: 'main', remote_url: 'https://example.test/alice/app' }] };
  if (path === `/public/repositories/${world.owner}/app`) return { body: { ...repository, public_role: 'viewer', created_at: minutesAgo(9000) } };
  if (path.startsWith('/repositories') && !world.signedIn) return none(401);
  if (path === '/repositories') return { body: [{ ...repository, effective_role: world.role }] };
  if (path === '/repositories/repository/members') return { body: world.members.map(name => ({ repository_id: 'repository', user_id: `${name}-id`, role: 'member' })) };
  if (path === '/repositories/repository/invites') return { body: [] };
  const resource = /^\/repos\/repo\/(.+)$/.exec(path)?.[1] ?? '';
  if (resource && world.lost) return none(world.lost);
  if (resource === 'rest-share') {
    if (!world.share) return none(404);
    if (method === 'PUT') {
      if (world.refuses) return none(world.refuses);
      const { on } = sent as { on: boolean };
      world.share = { on, ...(on ? { since: minutesAgo(0) } : {}) };
      if (!on) world.sessions = world.sessions.map(session => ({ ...session, shown: undefined }));
      world.revision++;
    }
    return { body: world.share };
  }
  if (method !== 'GET') return undefined;
  if (resource === 'revision') return { body: { revision: `${world.revision}.0.0` } };
  if (resource === 'remote-git') {
    const pushed = (letter: string, minutes: number, subject: string, ...parents: string[]) =>
      ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: minutesAgo(minutes), committed_at: minutesAgo(minutes), subject });
    return { body: { default_branch: 'main', synced_at: minutesAgo(1), complete: true, branches: [{ name: 'main', sha: sha('a') }], pulls: [], commits: [pushed('a', 300, 'Read the settings file', '0'), pushed('0', 900, 'Start the project')] } };
  }
  if (resource === 'push-origins') return { body: { collectors: world.collectors, pushes: [] } };
  if (resource === 'anchored-sessions') return { body: world.sessions };
  if (resource === 'anchored-search') return { body: { truncated: false, hits: searchParams.get('q') === 'settings' ? world.hits : [] } };
  if (/^anchored-commits\/[0-9a-f]{40}\/summaries$/.test(resource)) return { body: [] };
  if (resource.startsWith('anchored-commits/')) return { body: world.segments[resource.slice('anchored-commits/'.length)] ?? [] };
  const [, id, what] = /^anchored-sessions\/claude\/([^/]+)(?:\/(.+))?$/.exec(resource) ?? [];
  if (!id || !world.bodies[id]) return id ? none(404) : undefined;
  if (!what) return { body: { repo_id: 'repo', provider: 'claude', session_id: id, uploader: 'x', revision: 1, body_hash: HASH, created_at: minutesAgo(80), updated_at: minutesAgo(80), body: world.bodies[id] } };
  if (what === 'calls') return { body: [] };
  if (what === 'events') {
    // A page ends where something is left out, and what is left out is not there.
    const offset = Number(searchParams.get('offset')), stretch = world.open[id].find(([from, to]) => from <= offset && offset < to);
    if (!stretch) return none(404);
    const end = Math.min(stretch[1], offset + Number(searchParams.get('limit') ?? 20));
    return { body: { offset, next: end < stretch[1] ? end : -1, events: Array.from({ length: end - offset }, (_, at) => said(offset + at)) } };
  }
  return undefined;
}
const said = (index: number) => ({ kind: 'message', role: index % 2 ? 'assistant' : 'user', seq: index, event_index: index, blocks: [{ type: 'text', text: `words ${index} about settings` }] });

/**
 * The keys of the answers the page still keeps with something in them that mina showed before she pushed it. They are in
 * memory and not on the page, so they are read from the app itself: the client of its queries is found through React.
 */
export function kept(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    interface Fiber { stateNode?: { current?: Fiber }; child?: Fiber; sibling?: Fiber; memoizedProps?: { client?: { getQueryCache?: () => { getAll: () => { queryKey: unknown; state: { data?: unknown } }[] } } } }
    const root = document.getElementById('root') as unknown as Record<string, Fiber>;
    const todo = [root[Object.keys(root).find(key => key.startsWith('__reactContainer$'))!].stateNode?.current];
    while (todo.length) {
      const fiber = todo.pop(), cache = fiber?.memoizedProps?.client?.getQueryCache?.();
      if (cache) return cache.getAll().filter(({ state }) => /words (1[4-9]|2\d|3\d) |Keep old settings names/.test(JSON.stringify(state.data ?? null))).map(({ queryKey }) => JSON.stringify(queryKey));
      if (fiber?.sibling) todo.push(fiber.sibling);
      if (fiber?.child) todo.push(fiber.child);
    }
    throw new Error('The client of the queries was not found');
  });
}

/** Serves the world to the page. `asked` holds every request, as method and path with its query. */
export async function serve(page: Page, world: World): Promise<{ unexpected: string[]; asked: string[] }> {
  const asked: string[] = [];
  const unexpected = await installApiFixture(page, request => {
    const query = request.searchParams.toString();
    asked.push(`${request.method} ${decodeURIComponent(request.pathname).replace('/api/v1', '')}${query && `?${query}`}`);
    return answer(world, request);
  });
  return { unexpected, asked };
}
