// The invented project of the guide's pictures: three people of acme-labs work on the sign-in of a shop. Every picture
// is taken of the app with these answers of the server. What is said in the conversations is in the guide's own texts
// (`story` in guide.en.ts and guide.ko.ts), so that a picture and a terminal never tell two stories.
import type { ApiRequest, ApiResponse } from '../e2e/api-fixture';
import type { GuideStory } from '../src/guide';

export type Person = 'alex' | 'sam' | 'mina';
export type Moment =
  /** alex has committed the limit, and not pushed it. */
  | 'committed'
  /** The limit is pushed, and nothing after it. */
  | 'pushed'
  /** sam's messages are on main by a squash merge. */
  | 'squashed'
  /** mina's pull request is open. */
  | 'review'
  /** mina's work is on main, and an office is locked out. */
  | 'friday'
  /** The office is let in again. */
  | 'week';

const PROJECT = { id: 'r-shop', name: 'shop', slug: 'shop', owner_username: 'acme-labs', owner_namespace_id: 'ns-acme', owner_id: 'u-alex', visibility: 'private' };
const REPO = 'repo-shop';
const hash = `sha256:${'0'.repeat(64)}`;
const doc = `sha256:${'2'.repeat(64)}`;

/** A commit's whole number: the seven signs the guide shows, and others after them. */
export const sha = (short: string) => (short + 'd41d8cd98f00b204e9800998ecf8427e9b3c5a7f').slice(0, 40);
export const COMMITS = {
  start: sha('51c07ab'), setup: sha('8e4f1d6'), limit: sha('3f2a9c1'), wait: sha('b70d3e8'), squashed: sha('c94e2f7'), email: sha('6a1d5b0'), merge: sha('e2b8c43'), office: sha('9d07f5a'),
};
export const SESSIONS = {
  limit: '4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34', wait: '01a2c5f0-7be3-7c41-9f26-d0a48c61e7b5', email: 'a83f0d6c-1e27-4b95-b3d8-57c9e4f20a16',
  merge: 'd5207b9e-64ac-4e3f-90b1-8f13a6c2de70', office: '01a2d1b7-3c90-7e58-a4f2-6b9e0d7c15f8',
};
const email = (who: Person) => `${who}@acme-labs.example`;
export const user = (who: Person) => ({ id: `u-${who}`, username: who, name: who, nickname: '', email: email(who) });

/** The week of the guide: Thursday 4 March 2027 is alex's day, and Friday 12 March the last one. */
const at = (day: number, time: string) => `2027-03-${String(day).padStart(2, '0')}T${time}:00Z`;
export const NOW: Record<Moment, string> = {
  committed: at(4, '10:26'), pushed: at(4, '10:40'), squashed: at(5, '15:30'), review: at(9, '14:10'), friday: at(12, '10:00'), week: at(12, '11:40'),
};

interface Event { kind: 'message' | 'tool_call' | 'tool_result'; role?: 'user' | 'assistant'; text?: string; tool?: string; input?: object }
interface Work {
  key: keyof typeof SESSIONS; who: Person; provider: 'claude' | 'codex'; commit: string; subject: string; branch: string; from: string; to: string;
  events: Event[];
}
const asks = (text: string): Event => ({ kind: 'message', role: 'user', text });
const says = (text: string): Event => ({ kind: 'message', role: 'assistant', text });
const runs = (tool: string, input: object): Event[] => [{ kind: 'tool_call', role: 'assistant', tool, input }, { kind: 'tool_result', text: 'ok' }];
const edits = (path: string) => runs('Edit', { file_path: path });

function works(story: GuideStory): Work[] {
  return [
    { key: 'limit', who: 'alex', provider: 'claude', commit: COMMITS.limit, subject: 'Limit sign-in attempts', branch: 'main', from: at(4, '10:02'), to: at(4, '10:21'),
      events: [asks(story.limit), says(story.limitPlan), ...edits('src/limit.js'), ...edits('src/signin.js'), says(story.limitTest), ...edits('test/signin.test.js'), ...runs('Bash', { command: 'npm test' }),
        says(story.limitDone), asks(story.commit), ...runs('Bash', { command: 'git commit -m "Limit sign-in attempts"' })] },
    { key: 'wait', who: 'sam', provider: 'codex', commit: COMMITS.wait, subject: 'Say how long to wait', branch: 'sign-in-messages', from: at(5, '09:10'), to: at(5, '09:24'),
      events: [asks(story.wait), says(story.waitPlan), ...edits('src/signin.js'), says(story.waitDone)] },
    { key: 'email', who: 'mina', provider: 'claude', commit: COMMITS.email, subject: 'Compare the email address without case', branch: 'sign-in-email', from: at(9, '09:30'), to: at(9, '09:41'),
      events: [asks(story.email), says(story.emailPlan), ...edits('src/signin.js'), says(story.emailDone)] },
    { key: 'merge', who: 'mina', provider: 'claude', commit: COMMITS.merge, subject: 'Merge branch \'main\' into sign-in-email', branch: 'sign-in-email', from: at(9, '13:40'), to: at(9, '13:52'),
      events: [asks(story.conflict), says(story.conflictPlan), ...edits('src/signin.js'), says(story.conflictDone)] },
    { key: 'office', who: 'sam', provider: 'codex', commit: COMMITS.office, subject: 'Count the pair of address and account', branch: 'main', from: at(12, '10:05'), to: at(12, '10:48'),
      events: [asks(story.office), says(story.officeDone), ...edits('src/limit.js')] },
  ];
}
/** The summary cxt writes at a commit, by its fixed rules and in its words: what was asked, and what was answered. */
function digest({ events }: Work) {
  const list = (role: string) => events.filter((event) => event.kind === 'message' && event.role === role).map(({ text }) => `- ${text!.split(/\s+/).join(' ')}\n`).join('');
  return `Conversation digest (extractive fallback; provider compaction summary unavailable):\n\n\nRecent user intent:\n${list('user')}\n\nRecent assistant outcomes:\n${list('assistant')}`.trim();
}
const HAPPENED: Record<Moment, (keyof typeof SESSIONS)[]> = {
  committed: ['limit'], pushed: ['limit'], squashed: ['limit', 'wait'], review: ['limit', 'wait', 'email', 'merge'], friday: ['limit', 'wait', 'email', 'merge'], week: ['limit', 'wait', 'email', 'merge', 'office'],
};

function remoteGit(moment: Moment) {
  const commit = (id: string, who: Person, when: string, subject: string, ...parents: string[]) => ({ sha: id, parents, author_name: who, authored_at: when, committed_at: when, subject });
  const step = ['committed', 'pushed', 'squashed', 'review', 'friday', 'week'].indexOf(moment);
  const { start, setup, limit, wait, squashed, email: caps, merge, office } = COMMITS;
  const mergedEmail = sha('07c3e9d');
  const commits = [
    commit(start, 'alex', at(1, '09:00'), 'Start the shop'), commit(setup, 'alex', at(3, '16:20'), 'Set up CXTHub', start),
    ...(step >= 1 ? [commit(limit, 'alex', at(4, '10:21'), 'Limit sign-in attempts', setup)] : []),
    ...(step >= 2 ? [commit(wait, 'sam', at(5, '09:24'), 'Say how long to wait', limit), commit(squashed, 'sam', at(5, '15:02'), 'Say how long to wait (#12)', limit)] : []),
    ...(step >= 3 ? [commit(caps, 'mina', at(9, '09:41'), 'Compare the email address without case', limit), commit(merge, 'mina', at(9, '13:52'), 'Merge branch \'main\' into sign-in-email', caps, squashed)] : []),
    ...(step >= 4 ? [commit(mergedEmail, 'mina', at(9, '16:15'), 'Compare the email address without case (#13)', squashed), commit(office, 'sam', at(12, '10:48'), 'Count the pair of address and account', mergedEmail)] : []),
  ].reverse();
  const head = commits.find(({ sha: id }) => ![wait, caps, merge].includes(id))!.sha;
  return {
    default_branch: 'main', synced_at: NOW[moment],
    branches: [{ name: 'main', sha: head }, ...(step === 3 ? [{ name: 'sign-in-email', sha: merge }] : [])],
    pulls: [
      ...(step >= 3 ? [{ number: 13, title: 'Compare the email address without case', state: step === 3 ? 'open' : 'merged', head_ref: 'sign-in-email', head_sha: merge, base_ref: 'main', commits: [caps, merge], updated_at: at(9, '13:55'), ...(step > 3 ? { merge_sha: mergedEmail } : {}) }] : []),
      ...(step >= 2 ? [{ number: 12, title: 'Say how long to wait', state: 'merged', head_ref: 'sign-in-messages', head_sha: wait, base_ref: 'main', merge_sha: squashed, commits: [wait], updated_at: at(5, '15:02') }] : []),
    ],
    commits,
  };
}

/** What `who` is answered at `moment`. `empty`: before the first session. */
export function answers(who: Person, moment: Moment, story: GuideStory, empty = false) {
  const pushed = moment !== 'committed';
  const done = empty ? [] : works(story).filter(({ key }) => HAPPENED[moment].includes(key));
  const origin = (work: Work) => ({ kind: work.provider === 'codex' ? 'codex' : 'local' });
  const segment = (work: Work) => ({ first: 'm1', last: 'm9', first_ordinal: 0, last_ordinal: 9, commands: work.events.filter(({ kind }) => kind === 'tool_call').length, events: work.events.length, first_event: 0,
    closes_turn: true, started_at: work.from, ended_at: work.to, origin: origin(work), commits: [{ sha: work.commit, rule: 'printed-number', subject: work.subject, created_at: work.to, authored_at: work.to }] });
  const events = (work: Work) => work.events.map((event, seq) => ({ kind: event.kind, role: event.role, seq, event_index: seq, ts: work.from,
    ...(event.kind === 'message' ? { blocks: [{ type: 'text', text: event.text }] } : event.kind === 'tool_call'
      ? { tool_name: event.tool, provider_tool_name: event.tool, call_id: `call-${seq}`, input: event.input } : { call_id: `call-${seq - 1}`, output: event.text }) }));
  const summaries = done.map((work) => ({ provider: work.provider, session_id: SESSIONS[work.key], sub: false, revision: 1, body_hash: hash, records: work.events.length, commands: segment(work).commands,
    segments: 1, ...(work.who === who ? { machine: 'laptop' } : {}), started_at: work.from, ended_at: work.to, content: true, updated_at: work.to, uploader: `u-${work.who}`,
    ...(work.who === who ? {} : { shared: true, uploader_name: work.who }),
    commits: [{ sha: work.commit, segment_no: 1, rule: 'printed-number', subject: work.subject, created_at: work.to, authored_at: work.to, on_remote: pushed, origin: origin(work), ...(work.who === who ? { open: pushed } : {}) }] }));

  return ({ method, pathname, searchParams }: Pick<ApiRequest, 'method' | 'pathname' | 'searchParams'>): ApiResponse | undefined => {
    if (method === 'POST' && pathname.endsWith('/invites')) return { body: { token: 'invented-link', repository_id: PROJECT.id, email: '', role: 'member', status: 'pending', created_at: NOW[moment], expires_at: at(11, '10:40') } };
    if (method !== 'GET') return undefined;
    const path = decodeURIComponent(pathname).replace('/api/v1', '');
    if (path === '/me') return { body: { ...user(who), locale: 'en' } };
    if (path === '/organizations') return { body: [{ id: 'org-acme', name: 'acme-labs', slug: 'acme-labs', namespace_id: 'ns-acme', effective_role: who === 'alex' ? 'owner' : 'member' }] };
    if (path === '/repositories') return { body: [{ ...PROJECT, effective_role: who === 'alex' ? 'owner' : 'member', can_delete: who === 'alex' }] };
    if (path === `/repositories/${PROJECT.id}/members`) return { body: (['alex', 'sam'] as const).map((name) => ({ repository_id: PROJECT.id, user_id: `u-${name}`, role: name === 'alex' ? 'owner' : 'member', user: user(name) })) };
    if (path === `/repositories/${PROJECT.id}/invites`) return { body: [] };
    if (path === '/repos') return { body: empty ? [] : [{ id: REPO, default_branch: 'main', remote_url: 'https://cxthub.io/acme-labs/shop', git_remote_url: 'https://github.com/acme-labs/shop.git' }] };
    if (path === '/github/connections') return { body: { enabled: true, identity: { external_id: 99, login: 'alex' }, owners: [{
      namespace: { id: 'ns-acme', slug: 'acme-labs', kind: 'organization' }, teams: [],
      connection: { namespace_id: 'ns-acme', generation: 1, enabled: true, status: 'connected', checked_at: NOW[moment], next_sync: at(28, '00:00'),
        installation: { id: 17, account_id: 21, login: 'acme-labs', kind: 'Organization', suspended: false },
        repositories: [{ id: 25, account_id: 21, full_name: 'acme-labs/shop', name: 'shop', private: true, html_url: 'https://github.com/acme-labs/shop' }], teams: [], bindings: [], mappings: [] },
      repositories: [{ id: PROJECT.id, slug: 'shop' }], context_repos: [{ id: REPO, repository_id: PROJECT.id, git_remote_url: 'https://github.com/acme-labs/shop.git' }] }] } };
    const resource = path.match(/^\/repos\/repo-shop\/(.+)$/)?.[1];
    if (!resource) return undefined;
    if (resource.startsWith('settings/') || resource === 'secrets') return { body: null };
    if (resource === 'github-connection') return { body: { state: 'connected', github_repository: 'acme-labs/shop', connected_through: 'acme-labs' } };
    if (resource === 'remote-git') return { body: remoteGit(moment) };
    if (resource === 'anchored-sessions') return { body: summaries };
    if (resource === 'anchored-search') return { body: { truncated: false, hits: found(searchParams.get('q') ?? '', done) } };
    const summary = resource.match(/^anchored-commits\/([0-9a-f]{40})\/summaries$/)?.[1];
    if (summary) return { body: done.filter(({ commit }) => commit === summary).map((work) => ({ repo_id: REPO, provider: work.provider, session_id: SESSIONS[work.key], commit: work.commit, body_hash: hash, body: { summary: digest(work), key_facts: [], open_tasks: [] },
      created_at: work.to, updated_at: work.to, segment_no: 1, uploader: `u-${work.who}`, uploader_name: work.who })) };
    const behind = resource.match(/^anchored-commits\/([0-9a-f]{40})$/)?.[1];
    if (behind) return { body: done.filter(({ commit }) => commit === behind).map((work) => ({ provider: work.provider, session_id: SESSIONS[work.key], segment_no: 1, rule: 'printed-number', segment: segment(work) })) };
    const [, id, rest] = resource.match(/^anchored-sessions\/(?:claude|codex)\/([^/]+)(?:\/(.+))?$/) ?? [];
    const work = done.find(({ key }) => SESSIONS[key] === id);
    if (!work) return undefined;
    if (rest === 'calls') return { body: [] };
    if (rest === 'events') return { body: { offset: 0, next: -1, events: events(work) } };
    if (rest) return undefined;
    return { body: { repo_id: REPO, provider: work.provider, session_id: id, uploader: `u-${work.who}`, revision: 1, body_hash: hash, created_at: work.to, updated_at: work.to,
      body: { rule_version: 1, sub: false, scope: 'working-folder', ...(work.who === who ? { machine: 'laptop' } : {}), started_at: work.from, ended_at: work.to, records: work.events.length, commands: segment(work).commands, copied_records: 0,
        segments: [segment(work)], content: { doc, events: work.events.length } } } };
  };
}

/** What a search finds: the words in the commits, and in what was said, as the server looks for them. */
function found(query: string, done: Work[]) {
  const has = (text: string) => text.toLowerCase().includes(query.toLowerCase());
  return [
    ...done.filter(({ subject }) => has(subject)).map((work) => ({ kind: 'commit', title: work.subject, commit: work.commit, at: work.to })),
    ...done.flatMap((work) => work.events.flatMap((event, index) => (event.text && has(event.text)
      ? [{ kind: 'segment', title: event.role, snippet: event.text.split('\n')[0], provider: work.provider, session_id: SESSIONS[work.key], segment_no: 1, event: index, at: work.to }] : []))).slice(0, 4),
  ];
}
