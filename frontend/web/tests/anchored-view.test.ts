import assert from 'node:assert/strict';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate } from '../src/i18n/index.tsx';
import { ko } from '../src/i18n/locales/ko';
import { SessionSearch } from '../src/components/SessionSearch';
import { AnchoredView } from '../src/components/AnchoredView.tsx';
import { EventStream } from '../src/components/EventStream.tsx';
import { AgentExchangeContext } from '../src/components/AgentExchangeRow.tsx';
import { DocumentEventReaderContext } from '../src/documentEventReader';
import { DocumentReadScope } from '../src/documentReadScope';
import { anchoredPath, type AnchoredSelection } from '../src/route';
import { ApiError } from '../src/api';
import type { AnchoredCommitSegment, AnchoredNote, AnchoredSession, AnchoredSearchResult, AnchoredSessionSummary, AnchoredSummary, BranchLifetime, PushOrigin, RemoteCommit, RemoteGitView, Repo, ReportedWorktree } from '../src/types';

const repo = { id: `sha256:${'9'.repeat(64)}`, remote_url: 'https://example.test/alice/app', default_branch: 'main' } as Repo;
const repository = { id: 'repository-1', owner_username: 'alice', slug: 'app' };
const sha = (letter: string) => letter.repeat(40);
const doc = `sha256:${'2'.repeat(64)}`;
const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;

const summaries: AnchoredSessionSummary[] = [
  { provider: 'claude', session_id: 'parent-session', sub: false, revision: 2, body_hash: `sha256:${'0'.repeat(64)}`, records: 6, commands: 3, segments: 2,
    machine: 'laptop', started_at: at(0), ended_at: at(50), content: true, updated_at: at(55),
    commits: [
      { sha: sha('a'), segment_no: 1, rule: 'printed-number', subject: 'Add the parser', created_at: at(10) },
      { sha: sha('b'), segment_no: 2, rule: 'same-folder-and-time', subject: 'Fix the parser', created_at: at(20) },
      { sha: sha('c'), segment_no: 2, rule: 'same-folder-and-time', subject: 'Fix the parser tests', created_at: at(21) },
    ],
    uncommitted: { commands: 1, started_at: at(40), ended_at: at(50), unplaced: false, places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' }] } },
  { provider: 'claude', session_id: 'child-session', sub: true, parent: 'parent-session', revision: 1, body_hash: `sha256:${'0'.repeat(64)}`, records: 2, commands: 0,
    segments: 0, machine: 'laptop', started_at: at(15), content: false, commits: [], spawned_in: { segment_no: 2, rule: 'tool-call' }, updated_at: at(55),
    uncommitted: { commands: 0, unplaced: true, places: [] } },
];
const lifetimes: BranchLifetime[] = [
  { repo_id: repo.id, ledger_id: 'a'.repeat(32), name: 'feature', opened_at: at(1), opened_by: { kind: 'registered', account: 'alice' }, closed_at: at(5), closed_by: { kind: 'hosting-push' }, linked: [] },
  { repo_id: repo.id, ledger_id: 'b'.repeat(32), name: 'feature', opened_at: at(30), opened_by: { kind: 'registered', account: 'alice' }, linked: [] },
];
const session: AnchoredSession = {
  repo_id: repo.id, provider: 'claude', session_id: 'parent-session', uploader: 'alice', revision: 2, body_hash: `sha256:${'0'.repeat(64)}`, created_at: at(55), updated_at: at(55),
  body: {
    rule_version: 1, sub: false, scope: 'working-folder', machine: 'laptop', started_at: at(0), ended_at: at(50), records: 6, commands: 3, copied_records: 0,
    segments: [
      { first: 'm1', last: 'm2', first_ordinal: 0, last_ordinal: 1, commands: 1, events: 2, closes_turn: false, commits: [{ sha: sha('a'), rule: 'printed-number', subject: 'Add the parser' }] },
      { first: 'm3', last: 'm4', first_ordinal: 2, last_ordinal: 3, commands: 1, first_event: 2, events: 1, closes_turn: true,
        commits: [{ sha: sha('b'), rule: 'same-folder-and-time', subject: 'Fix the parser' }, { sha: sha('c'), rule: 'same-folder-and-time', subject: 'Fix the parser tests' }] },
    ],
    uncommitted: { first: 'm5', last: 'm6', first_ordinal: 4, last_ordinal: 5, commands: 1, first_event: 3, events: 1, unplaced: false, places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' }] },
    agent_calls: [{ tool: 'Task', from: 'parent-session', to: ['child-session'], status: 'completed', at: at(15) }],
    content: { doc, events: 4 },
  },
};
const commitSegments: AnchoredCommitSegment[] = [{ provider: 'claude', session_id: 'parent-session', segment_no: 2, rule: 'same-folder-and-time', segment: session.body.segments[1] }];
const commitSummaries: AnchoredSummary[] = [{ repo_id: repo.id, provider: 'claude', session_id: 'parent-session', commit: sha('b'), body_hash: `sha256:${'3'.repeat(64)}`,
  body: { summary: 'Fixed the **parser** edge case.', key_facts: ['The parser reads TOML.'], open_tasks: ['Document the parser.'] }, created_at: at(21), updated_at: at(21), segment_no: 2, uploader: 'alice-id' }];
const message = (index: number, role: string, text: string) => ({ kind: 'message', role, blocks: [{ type: 'text', text }], event_index: index });

// What the server read from the provider: main a - e (merge of pull request 7: b, c), and d on a branch no session worked on.
const remoteCommit = (letter: string, minute: number, subject: string, ...parents: string[]): RemoteCommit =>
  ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(minute), committed_at: at(minute), subject });
const remotePage: RemoteGitView = {
  default_branch: 'main', synced_at: at(58),
  branches: [{ name: 'main', sha: sha('e') }, { name: 'feature', sha: sha('c') }, { name: 'quiet', sha: sha('d') }],
  pulls: [{ number: 7, title: 'Fix the parser', state: 'merged', head_ref: 'feature', head_sha: sha('c'), base_ref: 'main', merge_sha: sha('e'), commits: [sha('b'), sha('c')], updated_at: at(57) }],
  commits: [remoteCommit('a', 10, 'Add the parser'), remoteCommit('b', 20, 'Fix the parser', 'a'), remoteCommit('c', 21, 'Fix the parser tests', 'b'),
    remoteCommit('d', 30, 'Quiet change', 'a'), remoteCommit('e', 40, 'Merge pull request', 'a', 'c')],
};
const worktrees: ReportedWorktree[] = [
  { machine: 'laptop', name: 'app', branch: 'feature', removed: false, first_seen_at: at(0), last_seen_at: at(55) },
  { machine: 'laptop', name: 'scratch', removed: true, first_seen_at: at(0), last_seen_at: at(5) },
];
const notes: AnchoredNote[] = [
  { repo_id: repo.id, id: `note_${'a'.repeat(32)}`, target: { kind: 'commit', commit: sha('d') }, author: 'alice-id', body: 'Applied by hand.\nSee the ticket.', created_at: at(31), updated_at: at(32) },
];

function render(selection?: AnchoredSelection, withRemote = false, sessions = summaries, reader: { member?: boolean; archived?: boolean } = {}): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  // Without it the server answers that it has not read GitHub yet.
  if (!withRemote) client.setQueryData(['remote-git', repo.id], { pageParams: [''], pages: [{ commits: [] }] });
  else {
    client.setQueryData(['remote-git', repo.id], { pageParams: [''], pages: [remotePage] });
    client.setQueryData(['reported-worktrees', repo.id], worktrees);
    client.setQueryData(['anchored-notes', repo.id], notes);
    client.setQueryData(['me'], { id: 'alice-id', username: 'alice' });
  }
  client.setQueryData(['anchored-sessions', repo.id], sessions);
  client.setQueryData(['branch-lifetimes', repo.id], lifetimes);
  client.setQueryData(['anchored-commit', repo.id, sha('b'), 'claude:parent-session@2'], commitSegments);
  client.setQueryData(['anchored-commit-summaries', repo.id, sha('b'), 'claude:parent-session@2'], commitSummaries);
  client.setQueryData(['anchored-session', repo.id, 'claude', 'parent-session', 2], session);
  // The conversation is read by the session, never by its document's hash.
  client.setQueryData(['anchored-events', repo.id, 'claude', 'parent-session', 2, 0], { pageParams: [0], pages: [{ offset: 0, next: -1, events: [
    message(0, 'user', 'Write the parser.'), message(1, 'assistant', 'Committed the parser.'), message(2, 'assistant', 'Fixed the parser.'), message(3, 'user', 'What is left?'),
  ] }] });
  client.setQueryData(['anchored-events', repo.id, 'claude', 'parent-session', 2, 2], { pageParams: [2], pages: [{ offset: 2, next: 3, events: [message(2, 'assistant', 'Fixed the parser.')] }] });
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, ...reader, selection, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
}
const count = (html: string, pattern: RegExp) => html.match(pattern)?.length ?? 0;

// Nothing selected: the lists on the left, every commit in the middle, and beside it the newest commit.
const first = render();
// Every session, asked for by name.
const overview = render({ kind: 'all' });
assert.match(overview, /<nav id="[^"]+" class="app-side" aria-label="Sessions, branches and pull requests"/);
assert.match(first, /class="anchor-commit on"[^>]*data-commit="c{40}"/, 'the newest commit is open beside the list');
assert.doesNotMatch(overview, /class="anchor-commits"/, 'the sessions stand in place of the commits');
assert.match(render({ kind: 'branch', name: 'feature' }), /aria-current="page"[^>]*href="[^"]*branch=feature"|branch=feature"[^>]*aria-current="page"/, 'the list marks what is open');
assert.match(overview, /href="\/alice\/app\?tab=sessions&amp;worktree=app&amp;machine=laptop"/);
assert.match(overview, /href="\/alice\/app\?tab=sessions&amp;branch=feature"[^>]*>.*?1 earlier branch/s, 'a reused branch name shows its earlier use');
assert.deepEqual([...first.matchAll(/data-commit="([0-9a-f]{40})"/g)].map(match => match[1]), [sha('c'), sha('b'), sha('a')], 'commits are listed newest first');
assert.match(first, /Add the parser<\/span>.*?1 segment</s);
assert.match(overview, /href="\/alice\/app\?tab=sessions&amp;session=claude%3Aparent-session"/);
assert.match(overview, /<summary>1 sub-session<\/summary>/, 'a spawned session sits under its parent');
assert.match(overview, /location unknown/, 'an uncommitted part with no place is marked, not guessed');
assert.match(overview, /Your sessions are shown in full; a teammate&#x27;s, as far as it is pushed\./);

// A commit: the segment that ends at it, the other commit of the same segment, the session spawned in it.
const commit = render({ kind: 'commit', sha: sha('b') });
assert.match(commit, /class="anchor-commit on"[^>]*aria-current="true" data-commit="b{40}"/);
assert.match(commit, /data-segment="claude:parent-session#2"/);
assert.match(commit, /Segment 2 of 2.*?<dt>Why it ends here<\/dt><dd>linked by the same folder and time<\/dd>/s, 'the rule that linked the segment is told on demand');
assert.match(overview, /6 records · 3 commands · 2 segments · 1 sub-session/);
assert.match(overview, /<p class="anchor-card-meta" title="Commands are the shell commands the agent ran\. The coding tool&#x27;s log of this session has 6 lines\.">6 records/, 'a card says on hover what its counts are');
assert.match(overview, /2 records · 0 commands · 0 segments/);
assert.match(render({ kind: 'all' }, false, [{ ...summaries[0], records: 1, commands: 1, segments: 1 }]), /1 record · 1 command · 1 segment</, 'one of each is said in the singular');
assert.match(overview, /All sessions<\/span><span class="ds-count">1<\/span>/, 'the count is of the sessions listed: a sub-session sits under its parent');
assert.match(commit, /Commits sharing this segment:.*?href="\/alice\/app\?tab=sessions&amp;commit=c{40}"/s);
assert.match(commit, /Sub-sessions spawned in this segment:.*?session=claude%3Achild-session/s);
assert.match(commit, /href="\/alice\/app\?tab=sessions&amp;session=claude%3Aparent-session&amp;segment=2(&amp;[^"]*)?"/, 'the session opens at that segment');
assert.match(commit, /data-summary="claude:parent-session"><summary>Summary at this commit<\/summary>.*?<strong>parser<\/strong>.*?Worth keeping.*?The parser reads TOML\..*?Left to do.*?Document the parser\./s,
  'the summary written at the commit sits with its segment');
assert.doesNotMatch(render({ kind: 'commit', sha: sha('f') }), /Summary at this commit/, 'a commit without a summary shows none');
assert.match(render({ kind: 'commit', sha: sha('f') }), /No session/, 'a commit no segment ends at has no context');

// A branch: the name as it is now and its earlier use, each with the uncommitted parts that fall in it.
const branch = render({ kind: 'branch', name: 'feature' });
assert.match(branch, /<h3 class="ds-h3">Current .*?<\/h3><p class="anchor-card-meta">Uncommitted conversations worked on this branch\.<\/p><ul class="anchor-cards">.*?segment=rest/s,
  'the lead stands with the conversations it is about');
assert.match(branch, /<h3 class="ds-h3">Earlier branch of this name .*?<\/h3><p class="[^"]*anchor-empty">No session<\/p>/s);
assert.match(render({ kind: 'worktree', name: 'app', machine: 'laptop' }), /Worktree <code>app<\/code> <em>laptop<\/em>.*?After the last commit · 1 command/s);

// A session: its parts, the calls it exchanged, and the conversation with a divider where each part begins.
const opened = render({ kind: 'session', provider: 'claude', id: 'parent-session' });
// Each divider is a heading, so that a screen reader says where a segment begins and moves between them.
assert.equal(count(opened, /<h4 class="session-divider anchor-divider"/g), 3);
assert.match(opened, /data-part="1">Segment 1<code>a{10}<\/code><\/h4>.*?Write the parser\..*?Committed the parser\..*?data-part="2".*?Fixed the parser\..*?data-part="rest">After the last commit<\/h4>.*?What is left\?/s);
assert.match(opened, /A session is cut at each commit it made\. Pick a segment to read from there\./);
assert.match(opened, /<span title="Commands are the shell commands the agent ran\. The coding tool&#x27;s log of this session has 6 lines\.">3 commands · 2 segments<\/span>/,
  'the counts are counted, and what a record is is said on demand');
assert.match(opened, /<summary>1 sub-session<\/summary>/, 'the sub-sessions of a segment are counted, and listed when opened');
assert.match(opened, /Sub-sessions spawned in this segment:.*?session=claude%3Achild-session/s);
assert.match(opened, /Calls between agents/);
assert.match(opened, /child-se · 1 sent · 0 received/);
assert.doesNotMatch(opened, /Show from the beginning/);
// A session the server does not have says so in the reader's words and leads back to the list: reading it again cannot
// help. A read that failed says so and offers to read again. The server's own words are kept for a hover.
function renderSessionError(error: Error): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false, retryOnMount: false } } });
  client.setQueryData(['anchored-sessions', repo.id], summaries);
  client.setQueryData(['branch-lifetimes', repo.id], lifetimes);
  client.getQueryCache().build(client, { queryKey: ['anchored-session', repo.id, 'claude', 'parent-session', 2] })
    .setState({ status: 'error', error, fetchStatus: 'idle', errorUpdatedAt: 1 });
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, selection: { kind: 'session', provider: 'claude', id: 'parent-session' }, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
}
const missing = renderSessionError(new ApiError('Session not found', 'not_found', 404));
assert.match(missing, /<p role="alert" class="ds-err anchor-session-missing" title="Session not found">This session is not in this repository\. It may have been deleted, or not uploaded yet\. <a href="\/alice\/app\?tab=sessions&amp;show=all">All sessions<\/a><\/p>/);
assert.doesNotMatch(missing, />Retry</, 'reading a session the server does not have again cannot help');
const unreadable = renderSessionError(new ApiError('internal server error', 'internal', 500));
assert.match(unreadable, /<p role="alert" class="ds-err" title="internal server error">The session could not be loaded\. Try again\. <button type="button" class="ds-btn ds-btn-s">Retry<\/button><\/p>/);
assert.doesNotMatch(unreadable, />internal server error</, 'the server\'s words are not the message');
// A long list of segments shows the open one and those next to it, and all of them on request.
{
  const parts = Array.from({ length: 7 }, (_, index) => ({ first: `l${index}`, last: `l${index}`, first_ordinal: index, last_ordinal: index, commands: 1,
    first_event: index, events: 1, closes_turn: true, commits: [{ sha: String(index + 1).repeat(40), rule: 'printed-number' as const, subject: `Step ${index + 1}` }] }));
  const long: AnchoredSession = { ...session, session_id: 'long-session', revision: 1, body: { ...session.body, segments: parts, uncommitted: undefined, agent_calls: [], content: { doc, events: 7 } } };
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['anchored-sessions', repo.id], [{ ...summaries[0], session_id: 'long-session', revision: 1, segments: 7, commits: [], uncommitted: undefined }]);
  client.setQueryData(['branch-lifetimes', repo.id], lifetimes);
  client.setQueryData(['anchored-session', repo.id, 'claude', 'long-session', 1], long);
  const shown = renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, selection: { kind: 'session', provider: 'claude', id: 'long-session', segment: 4 }, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
  const listed = shown.match(/<section class="anchor-parts".*?<\/section>/s)?.[0] ?? '';
  assert.deepEqual([...listed.matchAll(/>Segment (\d)<\/a>/g)].map(match => match[1]), ['3', '4', '5']);
  assert.match(listed, /<button type="button" class="ds-btn anchor-parts-more">Show all 7 segments<\/button>/);
}
const second = render({ kind: 'session', provider: 'claude', id: 'parent-session', segment: 2 });
assert.match(second, /Show from the beginning/);
assert.equal(count(second, /<h4 class="session-divider anchor-divider"/g), 2, 'reading has reached the part after the second segment');
assert.doesNotMatch(second, /Write the parser\./);
assert.match(second, /Load more/, 'more of the conversation is read on request');

// With what the server read from the provider: the graph also holds commits no session made.
const graph = render(undefined, true);
assert.deepEqual([...graph.matchAll(/data-commit="([0-9a-f])[0-9a-f]{39}" data-lane="(\d)"/g)].map(match => match[1] + match[2]), ['e0', 'd2', 'c1', 'b1', 'a0'],
  'the default branch keeps the first lane; the merged line and the unmerged branch get their own');
assert.equal(count(graph, /<svg class="anchor-lanes"/g), 5);
// The commit pull request 7 was merged as is listed with the sessions of the pull request's commits, each once: b and c
// end one segment of one session. It has none of its own, and opening it shows them under the pull request (below).
const rowOf = (html: string, letter: string) => html.match(new RegExp(`data-commit="${letter}{40}".*?</li>`, 's'))?.[0] ?? '';
const mergeRow = rowOf(graph, 'e');
assert.match(mergeRow, /Merge pull request<\/span>.*?<span class="ds-cg-branch"[^>]*><span class="ds-vh">Branch <\/span>main<.*?<span class="ds-cg-rel">#7</s);
assert.match(mergeRow, /<span class="anchor-through" data-through="7" title="The sessions of the commits of pull request #7, which was merged as this commit\. Open the commit to see them\."><span class="anchor-through-count">1 session<\/span> <span class="anchor-through-pull">via #7<\/span><\/span>/,
  'the count and the pull request it came through are apart, so a narrow line cuts only the pull request');
assert.doesNotMatch(mergeRow, /No session|segment/, 'a merged pull request\'s commit is not said to have no session');
{
  // A merge commit a session made keeps that session's segment first; the pull request's sessions follow, a session
  // that made several of its commits counted once.
  const merger: AnchoredSessionSummary = { ...summaries[0], session_id: 'merge-session', segments: 1, uncommitted: undefined,
    commits: [{ sha: sha('e'), segment_no: 1, rule: 'printed-number', subject: 'Merge pull request', created_at: at(40) }] };
  const helper: AnchoredSessionSummary = { ...summaries[0], session_id: 'helper-session', segments: 1, uncommitted: undefined,
    commits: [{ sha: sha('c'), segment_no: 1, rule: 'printed-number', subject: 'Fix the parser tests', created_at: at(21) }] };
  const own = rowOf(render(undefined, true, [...summaries, merger, helper]), 'e');
  assert.match(own, /<span>1 segment<\/span>.*?<span class="anchor-through" data-through="7"[^>]*><span class="anchor-through-count">2 sessions<\/span> <span class="anchor-through-pull">via #7<\/span><\/span>/);
  assert.doesNotMatch(own, /No session/);
  // A session that made a commit of the pull request and then the merge commit is named by its segment there, once:
  // nothing else came through the pull request.
  const worker: AnchoredSessionSummary = { ...summaries[0], session_id: 'worker-session', segments: 2, uncommitted: undefined,
    commits: [{ sha: sha('c'), segment_no: 1, rule: 'printed-number', subject: 'Fix the parser tests', created_at: at(21) },
      { sha: sha('e'), segment_no: 2, rule: 'printed-number', subject: 'Merge pull request', created_at: at(40) }] };
  const once = rowOf(render(undefined, true, [worker]), 'e');
  assert.match(once, /<span>1 segment<\/span>/);
  assert.doesNotMatch(once, /data-through|anchor-through|No session/, 'one session is not counted in both badges');
}
assert.equal(translate('ko', 'anchored.throughCount', { count: 2 }), '\uC138\uC158 2\uAC1C');
assert.equal(translate('ko', 'anchored.throughPull', { number: 604 }), '#604 \uCEE4\uBC0B\uC758');
assert.match(translate('ko', 'anchored.throughPullHint', { number: 604 }), /^\uC774 \uCEE4\uBC0B\uC73C\uB85C \uBCD1\uD569\uB41C PR #604\uC758 /);
assert.match(graph, /data-commit="d{40}".*?Quiet change<\/span>.*?No session/s);
assert.match(graph, /data-commit="b{40}".*?1 segment/s);
assert.doesNotMatch(graph, /not on the remote/, 'every commit of the reports is on the remote here');
assert.doesNotMatch(overview, /not on the remote/, 'before the remote was read no commit is called missing');
// A commit of a report that the remote does not list is marked, once the remote was read.
const unpushed = render(undefined, true, [{ ...summaries[0], segments: 3, commits: [...summaries[0].commits, { sha: sha('f'), segment_no: 3, rule: 'printed-number', subject: 'Local only', created_at: at(45) }] }]);
assert.match(unpushed, /data-commit="f{40}".*?Local only<\/span>.*?1 segment.*?not on the remote/s);
assert.equal(count(unpushed, /<li><div class="anchor-commit-row[^>]*>(?:(?!<\/li>).)*not on the remote/gs), 1);
assert.match(unpushed, /<li><div class="anchor-commit-row[^"]* pending last-pending"[^>]*>(?:(?!<\/li>).)*Local only/s, 'the commits not pushed yet stand together at the top');
assert.match(unpushed, /class="anchor-unpushed"/);
assert.doesNotMatch(graph, /class="anchor-unpushed"/);
assert.match(graph, /Pull requests<\/h2>.*?href="\/alice\/app\?tab=sessions&amp;pull=7".*?<code>#7<\/code>.*?Fix the parser.*?merged/s);
assert.match(graph, /worktree=scratch&amp;machine=laptop"[^>]*>.*?removed worktree/s, 'a worktree no session worked in is listed from the machine\'s own list');
assert.match(graph, /GitHub read at/);

// A commit no session made: no context, the note written about it, and the form to write one.
const quiet = render({ kind: 'commit', sha: sha('d') }, true);
assert.match(quiet, /No session<\/p>/);
assert.match(quiet, /data-note="note_a{32}".*?manual note<\/span><em>you<\/em>.*?Applied by hand\.\nSee the ticket\./s);
assert.match(quiet, />Write a note<\/button>/);
assert.match(quiet, /href="\/alice\/app\?tab=sessions&amp;branch=quiet"/);
// A commit a segment ends at takes one too, beside its other actions, and is not said to have no session.
const madeHere = render({ kind: 'commit', sha: sha('b') }, true);
assert.match(madeHere, /<div class="anchor-actions">(?:(?!<\/header>).)*>Write a note<\/button>/s);
assert.doesNotMatch(madeHere, /No agent session explains this|class="anchor-notes"/);
// The merge commit leads through its pull request to the segments of the commits it merged.
const mergeCommit = render({ kind: 'commit', sha: sha('e') }, true);
assert.match(mergeCommit, /Merged pull request .*?pull=7.*?commit=c{40}.*?title="Fix the parser tests · parent-session"[^>]*>Claude parent-s · Segment 2.*?commit=b{40}.*?Claude parent-s · Segment 2/s);
const pull = render({ kind: 'pull', number: 7 }, true);
assert.match(pull, /Pull request #7 <span class="ds-b">merged<\/span>/);
assert.match(pull, /branch=feature"[^>]*>feature<\/a> → .*?branch=main.*?merged as .*?commit=e{40}/s);
assert.match(pull, /class="anchor-commit in"[^>]*data-commit="c{40}"/, 'the commits of the selected pull request are marked in the graph');
assert.match(render({ kind: 'pull', number: 99 }, true), /Pull request #99 has not been read yet\./);
// A branch: its pull request's commits when it has one, otherwise what its base does not have yet.
assert.match(render({ kind: 'branch', name: 'feature' }, true), /Commits of pull request #7<\/h3>.*?commit=c{40}.*?commit=b{40}/s);
const quietBranch = render({ kind: 'branch', name: 'quiet' }, true);
assert.match(quietBranch, /Commits not on main yet<\/h3>.*?commit=d{40}.*?Quiet change.*?No session/s);
assert.match(quietBranch, />Write a note<\/button>/);
// The name as it is now is explained by sessions and takes no new note; its earlier use, which nothing explains, does.
const featureBranch = render({ kind: 'branch', name: 'feature' }, true);
assert.doesNotMatch(featureBranch.slice(featureBranch.indexOf('<h3 class="ds-h3">Current'), featureBranch.indexOf('<h3 class="ds-h3">Earlier branch of this name')), /Write a note|No session/);
assert.match(featureBranch.slice(featureBranch.indexOf('<h3 class="ds-h3">Earlier branch of this name')), /No session.*?Write a note/s);
// A worktree: the branch checked out in it; one no session worked in has no context and takes a note.
assert.match(render({ kind: 'worktree', name: 'app', machine: 'laptop' }, true), /Checked out now: <a class="ds-tag"[^>]*>feature<\/a>/);
assert.match(render({ kind: 'worktree', name: 'scratch', machine: 'laptop' }, true), /removed worktree.*?No session.*?Write a note/s);

// A teammate's session: listed with its uploader, read as far as it is pushed. The second segment is not open; the part
// after the last commit is open in part. Its places name no worktree, and its notes are read but not changed.
const theirs: AnchoredSessionSummary = { provider: 'claude', session_id: 'their-session', sub: false, revision: 1, body_hash: `sha256:${'0'.repeat(64)}`,
  records: 3, commands: 1, segments: 1, content: true, updated_at: at(55), uploader: 'bob-id', uploader_name: 'bob', shared: true,
  commits: [{ sha: sha('a'), segment_no: 1, rule: 'printed-number', subject: 'Add the parser', on_remote: true }],
  uncommitted: { commands: 0, unplaced: false, places: [{ worktree: '', branch: 'feature', rule: 'recorded-by-tool' }] } };
const theirSession: AnchoredSession = { ...session, session_id: 'their-session', uploader: 'bob-id', revision: 1, body: {
  rule_version: 1, sub: false, scope: 'working-folder', records: 3, commands: 1, copied_records: 0,
  segments: [session.body.segments[0], { first: '', last: '', first_ordinal: 0, last_ordinal: 0, commands: 0, closes_turn: false, commits: [], hidden: true }],
  uncommitted: { first: '', last: '', first_ordinal: 4, last_ordinal: 4, commands: 0, first_event: 3, events: 1, unplaced: false, partial: true,
    places: [{ worktree: '', branch: 'feature', rule: 'recorded-by-tool' }] },
  content: { events: 4 },
} };
// The names come with the sessions and notes: not every reader may read the member list.
function renderShared(selection?: AnchoredSelection, reader: { member?: boolean; manage?: boolean; signedIn?: boolean; listed?: AnchoredSessionSummary } = {}): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['me'], reader.signedIn === false ? null : { id: 'alice-id', username: 'alice' });
  client.setQueryData(['anchored-sessions', repo.id], [reader.listed ?? theirs]);
  client.setQueryData(['branch-lifetimes', repo.id], lifetimes);
  client.setQueryData(['anchored-notes', repo.id], [{ ...notes[0], author: 'bob-id', author_name: 'bob' }]);
  client.setQueryData(['remote-git', repo.id], { pageParams: [''], pages: [remotePage] });
  client.setQueryData(['reported-worktrees', repo.id], []);
  client.setQueryData(['anchored-session', repo.id, 'claude', 'their-session', 1], theirSession);
  // What can be read of another member's session is part of the key: a push opens more of it without a new report.
  client.setQueryData(['anchored-events', repo.id, 'claude', 'their-session', 1, 0, ';0-2,3-4'], { pageParams: [0, 3], pages: [
    { offset: 0, next: -1, events: [message(0, 'user', 'Write the parser.'), message(1, 'assistant', 'Committed the parser.')] },
    { offset: 3, next: -1, events: [message(3, 'user', 'What is left?')] },
  ] });
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, member: reader.member, manage: reader.manage, selection, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
}
const sharedList = renderShared({ kind: 'all' });
assert.match(sharedList, /title="Add the parser"[^>]*>Add the parser<\/a> <code class="anchor-session-id" title="their-session">their-se<\/code><span class="ds-b">bob<\/span>/,
  'a teammate\'s session is named by the commit it made, with its uploader');
assert.doesNotMatch(sharedList, /worktree=&amp;|<span class="anchor-nav-name"><\/span>/, 'a teammate\'s places make no worktree');
const sharedOpened = renderShared({ kind: 'session', provider: 'claude', id: 'their-session' });
assert.match(sharedOpened, /Session of bob\. You see the parts that are pushed\./);
assert.match(sharedOpened, /<span>Segment 2<\/span><span class="ds-b ds-b-info">not pushed yet<\/span>/);
assert.match(sharedOpened, /shown in part/);
assert.match(sharedOpened, /Write the parser\..*?Committed the parser\..*?class="session-divider anchor-divider hidden"[^>]*data-part="2">Segment 2<span> · not pushed yet, and not shown<\/span>.*?data-part="rest">After the last commit<\/h4>.*?What is left\?/s,
  'reading goes on past the part that is not open');
assert.doesNotMatch(sharedOpened, /Fixed the parser\./);
assert.doesNotMatch(sharedOpened, /Calls between agents/);
// The reader's own session says that its part after the last commit is the reader's alone, and what opens it: in the head
// with a link to the part, in the list of parts and where the part begins. A teammate's says none of it, also if a mark
// came with it.
{
  const old = (summary: AnchoredSessionSummary, open: 'none' | 'partial' | 'whole'): AnchoredSessionSummary =>
    ({ ...summary, uncommitted: { ...summary.uncommitted!, started_at: '2021-01-02T03:40:00Z', ended_at: '2021-01-02T03:50:00Z', open } });
  const only = { kind: 'session', provider: 'claude', id: 'parent-session' } as const;
  const held = render(only, false, [old(summaries[0], 'none'), summaries[1]]);
  assert.match(held, /<p class="anchor-card-meta anchor-rest-notice"><a href="\/alice\/app\?tab=sessions&amp;session=claude%3Aparent-session&amp;segment=rest">After the last commit<\/a>: Teammates cannot read this part\. They can once this session commits and you push\. <a href="\/alice\/app\?tab=sessions&amp;commit=c{40}">You can also write a note at the last commit\.<\/a><\/p>/);
  assert.match(held, />After the last commit<\/a><span class="anchor-card-meta">1 command<\/span><span class="ds-b">only you<\/span>/);
  assert.match(held, /data-part="rest">After the last commit<span> · only you<\/span><\/h4>/);
  assert.equal(count(held, /<span class="ds-b">only you<\/span>/g), 1, 'a segment is not marked');
  const partly = render(only, false, [old(summaries[0], 'partial'), summaries[1]]);
  assert.match(partly, /class="anchor-card-meta anchor-rest-notice">.*?<\/a>: Open in part; what came after is not\. <a [^>]*commit=c{40}">You can also write a note at the last commit\.<\/a><\/p>/);
  assert.doesNotMatch(partly.slice(partly.indexOf('<article')), /only you/);
  // The note is named to one who may write it.
  for (const reader of [{ member: false }, { archived: true }]) {
    const unable = render(only, false, [old(summaries[0], 'none'), summaries[1]], reader);
    assert.match(unable, /They can once this session commits and you push\.<\/p>/);
  }
  for (const quiet of [opened, render(only, false, [old(summaries[0], 'whole'), summaries[1]]), renderShared({ kind: 'session', provider: 'claude', id: 'their-session' }, { listed: old(theirs, 'none') })]) {
    assert.doesNotMatch(quiet.slice(quiet.indexOf('<article')), /only you|Teammates cannot read|anchor-rest-notice/);
  }
}
assert.match(translate('ko', 'anchored.restHeld'), /^\uD300\uC6D0\uC740 /);
const sharedNote = renderShared({ kind: 'commit', sha: sha('d') });
assert.match(sharedNote, /data-note="note_a{32}".*?manual note<\/span><em>bob<\/em>.*?Applied by hand\./s);
assert.doesNotMatch(sharedNote, /class="ds-btn ds-btn-s"[^>]*>(Edit|Delete)<\/button>/, 'only its author changes or removes a note');
assert.match(quiet, /class="ds-btn ds-btn-s"[^>]*>Edit<\/button>/, 'the author does');

// Whoever may view the repository reads what is pushed: a viewer, or a visitor who is not signed in. Such a reader has
// no work of their own to list and writes no note.
for (const signedIn of [true, false]) {
  const viewed = renderShared({ kind: 'all' }, { member: false, signedIn });
  assert.match(viewed, /their-se<\/code><span class="ds-b">bob<\/span>/);
  assert.match(viewed, /Sessions are shown as far as they are pushed\./);
  assert.doesNotMatch(viewed, /On Hold|only you|>Worktrees<|Your sessions are shown in full/);
  assert.match(viewed, /<h2>Branches<\/h2>/, 'branches and pull requests are everyone\'s');
  const viewedNote = renderShared({ kind: 'commit', sha: sha('d') }, { member: false, signedIn });
  assert.match(viewedNote, /manual note<\/span><em>bob<\/em>.*?Applied by hand\./s);
  assert.doesNotMatch(viewedNote, /Write a note|>Edit<\/button>|>Delete<\/button>/, 'a note is written by a member');
  assert.doesNotMatch(renderShared({ kind: 'commit', sha: sha('b') }, { member: false, signedIn }), /Write a note/, 'also beside a session');
  assert.doesNotMatch(renderShared({ kind: 'held' }, { member: false, signedIn }), /Only you see this list/, 'the list of work before a push is a member\'s own');
}
assert.match(renderShared({ kind: 'all' }, { member: false, signedIn: false, listed: { ...theirs, uploader_name: undefined } }), /<span class="ds-b">a member<\/span>/,
  'an uploader whose handle is not given is not shown by account');
const nothingPushed = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
nothingPushed.setQueryData(['me'], null);
for (const key of ['anchored-sessions', 'branch-lifetimes', 'anchored-notes', 'reported-worktrees']) nothingPushed.setQueryData([key, repo.id], []);
nothingPushed.setQueryData(['remote-git', repo.id], { pageParams: [''], pages: [remotePage] });
const empty = renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client: nothingPushed },
  createElement(AnchoredView, { repo, member: false, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
assert.match(empty, /Nothing of this repository&#x27;s sessions is pushed yet\./);
assert.doesNotMatch(empty, /cxt segments push/, 'a reader who cannot upload is not told to');

// The caller's own work before a push: commits the remote does not hold, then what is not committed yet.
const waiting: AnchoredSessionSummary[] = [
  { ...summaries[0], segments: 3, commits: [...summaries[0].commits, { sha: sha('9'), segment_no: 3, rule: 'printed-number', subject: 'Draft the lexer', created_at: at(45), on_remote: false }] },
  summaries[1],
];
assert.match(overview, /href="\/alice\/app\?tab=sessions&amp;show=held"[^>]*><span class="app-side-name">On Hold <span class="ds-meta">only you<\/span><\/span><span class="ds-count">2<\/span>/,
  'the list counts the uncommitted parts while no commit is known to be missing from the remote');
const held = render({ kind: 'held' }, true, waiting);
// The Waiting item sits right below On Hold, for every reader, counted once the push origins are read: here they are
// not, so a piece without a number holds its place.
assert.match(overview, /show=held"(?:(?!<li>).)*<\/li><li><a class="app-side-item" data-nav="waiting" href="\/alice\/app\?tab=sessions&amp;show=waiting"><span class="app-side-name">Waiting<\/span><span class="ds-sk ds-count" aria-hidden="true"[^>]*><i class="ds-sk-line" data-words="00"><\/i><\/span><\/a>/s);
{
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['anchored-sessions', repo.id], summaries);
  client.setQueryData(['branch-lifetimes', repo.id], lifetimes);
  const at0 = '2031-01-02T03:00:00Z';
  client.setQueryData(['push-origins', repo.id], { wait_days: 3, collectors: [{ id: 'a'.repeat(20), by: 'bob', machine: 'desk', heard_at: at0, failing: false, own: false }],
    pushes: [{ branch: 'main', sha: sha('7'), at: at0, state: 'unknown', waiting: [0], wait_until: '2031-01-05T03:00:00Z' },
      { branch: 'main', sha: sha('8'), at: at0, state: 'no_cxt' }] });
  const waitingTab = (selection?: AnchoredSelection, member = true) => renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, member, selection, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
  const listed = waitingTab({ kind: 'all' });
  assert.match(listed, /data-nav="waiting" href="[^"]*"><span class="app-side-name">Waiting<\/span><span class="ds-count"><span aria-hidden="true">1<\/span><span class="ds-vh">1 push waits<\/span><\/span><\/a>/, 'one push waits');
  assert.doesNotMatch(listed, /class="anchor-waiting"/, 'the Waiting panel is the item\'s own, not above every view');
  const opened = waitingTab({ kind: 'waiting' });
  assert.match(opened, /class="app-side-item" aria-current="page" data-nav="waiting" href="\/alice\/app\?tab=sessions&amp;show=waiting"><span class="app-side-name">Waiting/);
  assert.match(opened, /class="anchor-waiting"[^>]*data-waiting="1"/);
  assert.match(opened, /data-waiting-commit="7{40}"/);
  assert.doesNotMatch(opened, /data-waiting-commit="8{40}"/, 'a push that waits no more is not listed');
  assert.doesNotMatch(opened, /class="anchor-commits"/, 'the panel stands in place of the commit graph');
  // A reader who only views sees it too, without actions.
  const viewed = waitingTab({ kind: 'waiting' }, false);
  assert.match(viewed, /data-nav="waiting" href="[^"]*"><span class="app-side-name">Waiting/);
  assert.doesNotMatch(viewed, />Stop waiting<|>Rename</);
}
assert.match(held, /class="app-side-item" aria-current="page" href="\/alice\/app\?tab=sessions&amp;show=held"><span class="app-side-name">On Hold <span class="ds-meta">only you<\/span><\/span><span class="ds-count">3<\/span>/);
assert.match(held, /Only you see this list\./);
assert.match(held, /Committed, not pushed yet <span class="ds-count">1<\/span>.*?commit=9{40}.*?Draft the lexer.*?session=claude%3Aparent-session&amp;segment=3/s);
assert.match(held, /Not committed yet: commit and push to open <span class="ds-count">2<\/span>.*?session=claude%3Aparent-session&amp;segment=rest.*?Worktree <code>app<\/code>.*?branch=feature/s);
assert.doesNotMatch(held, /class="anchor-commits"/, 'the list stands in place of the commit graph');
assert.match(render({ kind: 'held' }, true, [{ ...summaries[0], uncommitted: undefined }]), /Nothing of yours is waiting to be committed or pushed\./);
assert.match(render({ kind: 'held' }, false, waiting), /The commit list has not been read from GitHub yet\./, 'until the remote is read no commit is said to be missing there');
// With the server's marks, only what the caller can open is counted: a commit by pushing it, a part by committing it and
// pushing that commit. What opened with its parent is not listed; what waits with its parent's commit sits under it;
// what is still being worked on, set aside two weeks ago or not yet stored as open by the server is shown and not
// counted. The list measures ages from now.
const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const DAY = 24 * 60;
const child = summaries[1];
const markedList: AnchoredSessionSummary[] = [
  { ...summaries[0], segments: 4, ended_at: minutesAgo(3 * 60), commits: [
    ...summaries[0].commits.map(commit => ({ ...commit, on_remote: true, open: true })),
    { sha: sha('9'), segment_no: 3, rule: 'printed-number', subject: 'Draft the lexer', created_at: minutesAgo(2 * DAY), on_remote: false, open: false },
    { sha: sha('8'), segment_no: 4, rule: 'printed-number', subject: 'Set the lexer aside', created_at: minutesAgo(20 * DAY), on_remote: false, open: false },
  ], uncommitted: { ...summaries[0].uncommitted!, started_at: minutesAgo(4 * 60), ended_at: minutesAgo(3 * 60), open: 'partial',
    open_by: { kind: 'commit', commit: sha('6') }, held_turns: 2, held_from: minutesAgo(3.5 * 60) } },
  { ...child, spawned_in: { segment_no: 3, rule: 'tool-call', open: false }, uncommitted: { commands: 0, unplaced: true, places: [], ended_at: minutesAgo(2 * DAY), open: 'none' } },
  { ...child, session_id: 'opened-child', spawned_in: { segment_no: 2, rule: 'tool-call', open: true }, uncommitted: { commands: 0, unplaced: true, places: [], open: 'whole' } },
  { ...child, session_id: 'stuck-child', spawned_in: { segment_no: 2, rule: 'tool-call', open: true },
    uncommitted: { commands: 0, unplaced: true, places: [], ended_at: minutesAgo(DAY), open: 'none', opens_unstored: 'whole' } },
  { ...child, session_id: 'live-session', sub: false, parent: undefined, spawned_in: undefined, started_at: minutesAgo(30),
    uncommitted: { commands: 2, unplaced: false, places: [], started_at: minutesAgo(30), ended_at: minutesAgo(5), open: 'none' } },
];
const markedHeld = render({ kind: 'held' }, true, markedList);
assert.match(markedHeld, /show=held"><span class="app-side-name">On Hold <span class="ds-meta">only you<\/span><\/span><span class="ds-count">2<\/span>/, 'the commit 9 and the part open in part; nothing else counts');
assert.match(markedHeld, /Your work the team cannot read yet\. Only you see this list\. A commit opens once it is pushed\. Work not committed yet opens once it is committed and that commit is pushed/);
assert.match(held, /Your work that is not pushed yet\. Only you see this list\./, 'without the server\'s marks the list holds what is open too, and its lead says only that');
assert.doesNotMatch(held, /cannot read/);
assert.equal(count(markedHeld, /<li class="anchor-card" data-held-root=/g), 4, 'one card per root session: two listed, one folded away, one the server has not stored');
assert.match(markedHeld, /data-held-root="claude:live-session".*?After the last commit<\/a> · 2 commands.*?<span class="ds-b ds-b-info">still working<\/span>/s);
assert.match(markedHeld, /data-held-commit="9{40}" data-held-class="waiting">.*?Draft the lexer.*?segment=3.*?<summary>1 sub-session waits with this and opens with it<\/summary>.*?child-se/s);
assert.match(markedHeld, /data-held-part="claude:parent-session" data-held-class="waiting">.*?segment=rest.*?branch=feature.*?Open in part; 2 turns after it open once committed and pushed/s);
// Nothing on the list says that a push of a branch opens a part after the last commit.
assert.doesNotMatch(markedHeld, /push of|push(es)? (a|the|its) branch/i);
assert.doesNotMatch(markedHeld, /data-held-part="claude:(opened-child|child-session)"/, 'opened with its parent, or waiting with it, it is no item of its own');
assert.match(markedHeld, /data-held="stuck">.*?has not stored them as open.*?<summary>Opens on the server&#x27;s next read <span class="ds-count">1<\/span><\/summary>.*?data-held-part="claude:stuck-child" data-held-class="stuck"/s);
assert.match(markedHeld, /data-held="stale"><summary>Set aside for 14 days or more <span class="ds-count">1<\/span><\/summary>.*?data-held-commit="8{40}" data-held-class="stale">.*?Set the lexer aside/s);
assert.ok(markedHeld.indexOf('data-held="stuck"') < markedHeld.indexOf('data-held-root="claude:live-session"') && markedHeld.indexOf('data-held="stale"') > markedHeld.indexOf('data-held-commit="9'),
  'the server\'s problem is said first, what was set aside is folded away last');
// A part on no branch, in a worktree on a detached HEAD or in no worktree at all, waits to be committed and pushed as
// any part does, and counts; the sub-session spawned in it sits under it. No push of a branch is named.
const detached = [{ worktree: 'agent-wt', rule: 'head-log' as const }];
const noBranch = render({ kind: 'held' }, true, [
  { ...child, session_id: 'detached-session', sub: false, parent: undefined, spawned_in: undefined, started_at: minutesAgo(5 * 60),
    uncommitted: { commands: 2, unplaced: false, places: detached, started_at: minutesAgo(5 * 60), ended_at: minutesAgo(4 * 60), open: 'none' } },
  { ...child, session_id: 'detached-sub', parent: 'detached-session', spawned_in: { uncommitted: true, rule: 'tool-call', open: false }, started_at: minutesAgo(4.5 * 60),
    uncommitted: { commands: 0, unplaced: false, places: detached, ended_at: minutesAgo(4 * 60), open: 'none' } },
  { ...child, session_id: 'unplaced-session', sub: false, parent: undefined, spawned_in: undefined, started_at: minutesAgo(3 * 60),
    uncommitted: { commands: 1, unplaced: true, places: [], started_at: minutesAgo(3 * 60), ended_at: minutesAgo(2 * 60), open: 'none' } },
  { ...child, session_id: 'unplaced-sub', parent: 'unplaced-session', spawned_in: { uncommitted: true, rule: 'tool-call', open: false }, started_at: minutesAgo(2.5 * 60),
    uncommitted: { commands: 0, unplaced: true, places: [], ended_at: minutesAgo(2 * 60), open: 'none' } },
]);
const noBranchList = noBranch.slice(noBranch.indexOf('aria-label="On Hold"'));
assert.match(noBranch, /show=held"><span class="app-side-name">On Hold <span class="ds-meta">only you<\/span><\/span><span class="ds-count">2<\/span>/, 'each root part counts once; its sub-session does not count apart');
for (const root of ['unplaced-session', 'detached-session']) {
  assert.match(noBranchList, new RegExp(`data-held-root="claude:${root}">.*?Not committed yet: commit and push to open <span class="ds-count">1</span>.*?`
    + `data-held-part="claude:${root}" data-held-class="waiting">.*?<summary>1 sub-session waits with this and opens with it</summary>`, 's'));
}
assert.match(noBranchList, /data-held-root="claude:unplaced-session">.*?location unknown/s);
assert.match(noBranchList, /data-held-part="claude:detached-session" data-held-class="waiting">.*?<span>Worktree <code>agent-wt<\/code>\s*<\/span>/s, 'its worktree, and no branch');
assert.doesNotMatch(noBranchList, /ref-badge branch|branch=/, 'neither part names a branch');
assert.doesNotMatch(noBranchList, /push of|push(es)? (a|the|its) branch/i);
// Nothing waits, though something is set aside: the list says so above the fold.
const setAside = render({ kind: 'held' }, true, [{ ...markedList[0], commits: markedList[0].commits.filter(commit => commit.sha !== sha('9')), uncommitted: undefined }]);
assert.doesNotMatch(overview, /Commit and push to open these/, 'the list itself says how its work is opened, not the menu');
assert.match(setAside, /show=held"><span class="app-side-name">On Hold <span class="ds-meta">only you<\/span><\/span><span class="ds-count">0<\/span>.*?Nothing of yours is waiting to be committed or pushed\..*?data-held="stale"/s);
// A root session's card shows ten parts, and the rest when asked; root sessions come twenty at a time.
const manyParts = render({ kind: 'held' }, true, [summaries[0], ...Array.from({ length: 12 }, (_, at) => ({ ...child, session_id: `child-${at}` }))]);
assert.equal(count(manyParts, /data-held-part=/g), 10);
assert.match(manyParts, /<button type="button" class="ds-btn ds-btn-s">Show 3 more<\/button>/, 'thirteen parts: the parent\'s and twelve sub-sessions\'');
const manyRoots = render({ kind: 'held' }, true, Array.from({ length: 23 }, (_, at) => ({ ...summaries[0], session_id: `root-${at}`, commits: [] })));
assert.equal(count(manyRoots, /<li class="anchor-card" data-held-root=/g), 20);
assert.match(manyRoots, /<button type="button" class="ds-btn">Show 3 more<\/button>/);
// The button names how many it shows, not how many are left.
const moreRoots = render({ kind: 'held' }, true, Array.from({ length: 45 }, (_, at) => ({ ...summaries[0], session_id: `root-${at}`, commits: [] })));
assert.match(moreRoots, /<button type="button" class="ds-btn">Show 20 more<\/button>/);
// A commit whose segment the team reads the beginning of says so; what the server opens without storing it is listed
// under a heading that does not say it is not pushed; a part the rule opens the beginning of still waits.
const inPart = render({ kind: 'held' }, true, [
  { ...summaries[0], segments: 3, ended_at: minutesAgo(3 * 60), commits: [
    { sha: sha('9'), segment_no: 3, rule: 'printed-number', subject: 'Draft the lexer', created_at: minutesAgo(2 * DAY), on_remote: false, open: false, open_part: true },
    { sha: sha('7'), segment_no: 2, rule: 'printed-number', subject: 'Pushed and on GitHub', created_at: minutesAgo(DAY), on_remote: true, open: false, opens_unstored: true },
  ], uncommitted: { ...summaries[0].uncommitted!, started_at: minutesAgo(4 * 60), ended_at: minutesAgo(3 * 60), open: 'none', opens_unstored: 'partial',
    held_turns: 4, held_from: minutesAgo(3.5 * 60) } },
]);
assert.match(inPart, /show=held"><span class="app-side-name">On Hold <span class="ds-meta">only you<\/span><\/span><span class="ds-count">2<\/span>/, 'the commit open in part and the part the rule opens the beginning of');
assert.match(inPart, /data-held-commit="9{40}" data-held-class="waiting">.*?Draft the lexer.*?data-held-partial="">Open in part; what came after is not/s);
assert.match(inPart, /data-held-part="claude:parent-session" data-held-class="waiting">.*?data-held-partial="unstored">The server opens more of this on its next read; 4 turns after that open once committed and pushed/s);
assert.match(inPart, /data-held="stuck">.*?<h3 class="ds-h3">Committed <span class="ds-count">1<\/span><\/h3>.*?data-held-commit="7{40}" data-held-class="stuck">.*?Pushed and on GitHub/s);
assert.doesNotMatch(/data-held="stuck">(.*?)<\/details><\/div>/s.exec(inPart)![1], /Committed, not pushed yet/);
assert.match(inPart, /<\/details>(?:<\/div>)+<ul class="anchor-cards anchor-held">.*?<h3 class="ds-h3">Committed, not pushed yet <span class="ds-count">1<\/span>/s);
assert.match(translate('ko', 'anchored.heldLead'), /^\uD300\uC774 \uC544\uC9C1 \uC77D\uC744 \uC218 \uC5C6\uB294 \uB0B4 \uC791\uC5C5\uC785\uB2C8\uB2E4\./);
assert.match(translate('ko', 'anchored.heldUncommitted'), /^\uC544\uC9C1 \uCEE4\uBC0B\uD558\uC9C0 \uC54A\uC740 \uAC83: \uCEE4\uBC0B\uD558\uACE0 \uD478\uC2DC\uD558\uBA74 \uC5F4\uB9BD\uB2C8\uB2E4$/);
assert.match(translate('ko', 'anchored.heldLeadUnmarked'), /^\uC544\uC9C1 \uD478\uC2DC\uD558\uC9C0 \uC54A\uC740 \uB0B4 \uC791\uC5C5\uC785\uB2C8\uB2E4\./);
assert.match(translate('ko', 'anchored.heldPartialUnstored', { count: 4 }), /4/);
assert.match(translate('ko', 'anchored.heldPartial', { count: 2 }), /2.*\uCEE4\uBC0B\uD558\uACE0 \uD478\uC2DC\uD558\uBA74 \uC5F4\uB9BD\uB2C8\uB2E4$/);
assert.match(translate('ko', 'anchored.heldWithParent', { count: 3 }), /3/);

// A search lists what the query was found in, each hit beginning with what it is and leading to it.
function renderSearch(query: string, found?: AnchoredSearchResult): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['me'], { id: 'alice-id', username: 'alice' });
  for (const key of ['anchored-sessions', 'branch-lifetimes', 'anchored-notes', 'reported-worktrees']) client.setQueryData([key, repo.id], key === 'anchored-sessions' ? summaries : []);
  client.setQueryData(['remote-git', repo.id], { pageParams: [''], pages: [remotePage] });
  if (found) client.setQueryData(['anchored-search', repo.id, query.trim()], found);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, selection: { kind: 'search', query }, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
}
const searched = renderSearch('parser', { truncated: true, hits: [
  { kind: 'pull', title: 'Fix the parser', pull: 7, branch: 'feature' },
  { kind: 'branch', title: 'parser-notes', branch: 'parser-notes' },
  { kind: 'commit', title: 'Add the parser', commit: sha('a'), at: at(10) },
  { kind: 'segment', title: 'assistant', snippet: 'Committed the parser.', provider: 'claude', session_id: 'parent-session', segment_no: 2, event: 1 },
  { kind: 'segment', title: 'user', snippet: 'Is the parser done?', provider: 'claude', session_id: 'parent-session', rest: true, event: 3 },
  { kind: 'note', title: 'bob', snippet: 'The parser was applied by hand.', note_id: `note_${'a'.repeat(32)}`, target: { kind: 'commit', commit: sha('d') } },
  { kind: 'note', title: 'alice', snippet: 'parser scratch', note_id: `note_${'b'.repeat(32)}`, target: { kind: 'worktree', worktree: 'app', machine: 'laptop' } },
] });
const box = (query: string) => renderToStaticMarkup(createElement(I18nProvider, null, createElement(SessionSearch, { selection: { kind: 'search', query }, href: (target?: AnchoredSelection) => anchoredPath(repository, target) })));
assert.match(box('parser'), /role="search".*?<input[^>]*type="search"[^>]*name="q"[^>]*value="parser"/, 'the box keeps what was asked');
assert.match(searched, /Found for &quot;parser&quot;/);
assert.deepEqual([...searched.matchAll(/data-hit="([a-z]+)"><span class="ds-b hit-[a-z]+">([^<]+)</g)].map(match => `${match[1]}:${match[2]}`),
  ['pull:PR', 'branch:Branch', 'commit:Commit', 'segment:Segment', 'segment:Segment', 'note:Note', 'note:Note'], 'every hit begins with what it is');
assert.match(searched, /href="\/alice\/app\?tab=sessions&amp;pull=7"><code>#7<\/code> <span>Fix the parser<\/span><\/a>/);
assert.match(searched, /href="\/alice\/app\?tab=sessions&amp;branch=parser-notes"><code>parser-notes<\/code>/);
assert.match(searched, /href="\/alice\/app\?tab=sessions&amp;commit=a{40}"><code>a{10}<\/code> <span>Add the parser<\/span><\/a>/);
// A conversation hit leads to its message, not only to the top of its segment.
assert.match(searched, /title="parent-session" href="\/alice\/app\?tab=sessions&amp;session=claude%3Aparent-session&amp;segment=2&amp;event=1"><span class="anchor-hit-name">Fix the parser tests · Segment 2<\/span> <span>Claude<\/span><\/a>.*?<span>Committed the <\/span><mark>parser<\/mark><span>\.<\/span>/s,
  'a part of a session is named by its session and part, by who said it as its rows say it (the agent by its tool), with the query marked');
assert.match(searched, /session=claude%3Aparent-session&amp;segment=rest&amp;event=3"><span class="anchor-hit-name">Fix the parser tests · After the last commit<\/span> <span>user<\/span><\/a>/, 'the person is the user, as the row says');
assert.match(searched, /<code>a{10}<\/code> <span>Add the parser<\/span><\/a><span class="anchor-hit-time"> · <time/, 'the time is set apart from the title');
assert.match(searched, /commit=d{40}"><code>d{10}<\/code> <span>bob<\/span><\/a>.*?applied by hand/s, 'a note leads to what it was written about');
assert.match(searched, /worktree=app&amp;machine=laptop"><code>app<\/code>/);
assert.match(searched, /More was found than is listed\./);
assert.doesNotMatch(searched, /class="anchor-commits"/, 'the results stand in place of the commit graph');
assert.match(renderSearch('parser', { truncated: false, hits: [] }), /Nothing was found\./);
assert.match(renderSearch('p'), /Type at least two characters\./);
assert.doesNotMatch(renderSearch('parser', { truncated: false, hits: [] }), /Not everything could be searched/);
// Nothing found is not more than is listed, and not a sure answer either when not everything was searched.
const partly = renderSearch('CI', { truncated: true, hits: [] });
assert.match(partly, /Nothing was found\..*?<p class="anchor-card-meta">Not everything could be searched\. Try three characters or more, or the one word that tells most\.<\/p>/s);
assert.doesNotMatch(partly, /More was found/);
assert.doesNotMatch(searched, /Not everything could be searched/);
assert.match(translate('ko', 'anchored.searchPartly'), /\uC138 \uAE00\uC790 \uC774\uC0C1/);
// Without the phrase the server looks for the words: the view says so, and marks them in place of the phrase.
assert.doesNotMatch(searched, /No exact match/);
const byWords = renderSearch('parser committing', { truncated: false, match: 'message', words: ['parser', 'commit'], hits: [
  { kind: 'segment', title: 'assistant', snippet: 'Committed the parser.', provider: 'claude', session_id: 'parent-session', segment_no: 2, event: 1 },
] });
assert.match(byWords, /<p class="anchor-card-meta">No exact match\. Found by separate words\.<\/p>.*?<mark>Commit<\/mark><span>ted the <\/span><mark>parser<\/mark>/s);
assert.match(translate('ko', 'anchored.searchWords'), /\uB2E8\uC5B4\uBCC4\uB85C/);
assert.match(translate('ko', 'anchored.hit_segment'), /\uC870\uAC01/);

assert.match(translate('ko', 'anchored.heldOnlyYou'), /\uB098\uB9CC \uBD04/);

// Two commits are compared: one is set as the base, and every commit opened from the list afterwards shows what lies
// between the two, each commit with the segments that explain it.
assert.match(commit, /<a class="ds-btn" href="\/alice\/app\?tab=sessions&amp;commit=b{40}&amp;base=b{40}">⇆ Set as compare base<\/a>/);
const picking = render({ kind: 'commit', sha: sha('a'), base: sha('a') }, true);
assert.match(picking, /This commit is the compare base\. Open another commit from the list/);
assert.match(picking, /data-commit="e{40}"[^>]*href="\/alice\/app\?tab=sessions&amp;commit=e{40}&amp;base=a{40}"/, 'the list keeps the base while another commit is opened');
assert.match(picking, /data-commit="a{40}"[^>]*>(?:(?!<\/li>).)*Add the parser(?:(?!<\/li>).)*<span class="ds-b ds-b-mark">base</s);
assert.match(picking, /<a class="ds-btn ds-btn-s" href="\/alice\/app\?tab=sessions&amp;commit=a{40}">Clear compare base<\/a>/);
const compared = render({ kind: 'commit', sha: sha('e'), base: sha('a') }, true);
assert.match(compared, /<section class="anchor-block anchor-compare" aria-label="Compare"><h3 class="ds-h3">Compare: <a href="[^"]*commit=a{40}&amp;base=a{40}"><code>a{10}<\/code><\/a> → <code>e{10}<\/code><span class="ds-small"> · 3 commits<\/span>/);
assert.deepEqual([...(compared.match(/<section class="anchor-block anchor-compare".*?<\/section>/s)?.[0] ?? '').matchAll(/commit=([0-9a-f]{40})"><code>/g)].map(match => match[1][0]), ['e', 'c', 'b'],
  'the commits between the two, newest first');
assert.match(compared, /<section class="anchor-block anchor-compare".*?commit=b{40}"><code>b{10}<\/code><\/a> <span>Fix the parser<\/span>.*?session=claude%3Aparent-session&amp;segment=2/s,
  'each with the segment that explains it');
assert.equal(count(compared, /class="anchor-commit(?: [a-z]+)* in"/g), 3, 'and they are marked in the graph');
assert.match(render({ kind: 'commit', sha: sha('a'), base: sha('e') }, true), /This commit has nothing the base does not have\./);
assert.match(render({ kind: 'commit', sha: sha('b'), base: sha('a') }), /Only commits read from the remote can be compared\./);
assert.match(translate('ko', 'anchored.compareSet'), /\uBE44\uAD50 \uAE30\uC900/);

// A commit can be forked from: the page shows the command that makes a Git branch there, and, for each session a
// segment of which ends at the commit, the command that continues that conversation up to it.
assert.match(commit, /<button type="button" class="ds-btn ds-btn-1" aria-expanded="false" aria-controls="([^"]+)">⑂ Fork from this commit<\/button><a class="ds-btn"[^>]*>[^<]*Set as compare base<\/a><button type="button" class="ds-btn">Write a note<\/button><div id="\1" class="anchor-fork" data-fork="b{40}" hidden="">/);
assert.match(commit, /<div class="anchor-fork-command"><span class="ds-cmd copy-command"><code>cxt fork --at b{40} --branch &lt;name&gt;<\/code><button[^>]*aria-label="Copy: cxt fork --at b{40} --branch &lt;name&gt;"/);
assert.match(commit, /<div class="anchor-fork-command"><span class="ds-cmd copy-command"><code>cxt fork claude parent-session --at b{40}<\/code><button[^>]*aria-label="Copy: cxt fork claude parent-session --at b{40}"/);
assert.equal(count(commit, /class="anchor-fork-command"/g), 1 + count(commit, /data-segment="/g), 'one command for the branch and one for each session at the commit');
const bare = render({ kind: 'commit', sha: sha('e') }, true);
assert.match(bare, /cxt fork --at e{40} --branch &lt;name&gt;/, 'a commit no session made can still be branched from');
assert.equal(count(bare, /class="anchor-fork-command"/g), 1);
assert.match(translate('ko', 'anchored.forkBranch'), /Git \uBE0C\uB79C\uCE58/);

// An archived session is listed only among the archived sessions, and is opened from there. Its uploader archives and
// restores it, and so does a reader who manages the repository.
assert.doesNotMatch(overview, /Archived sessions/, 'the list is offered once a session is archived');
const openedOwn = render({ kind: 'session', provider: 'claude', id: 'parent-session' });
assert.match(openedOwn, /<button type="button" class="ds-btn">Archive session<\/button>/);
assert.doesNotMatch(openedOwn, /class="ds-b">archived</);
const withArchived: AnchoredSessionSummary[] = [{ ...summaries[0], archived_at: at(56) }, summaries[1]];
const afterArchive = render(undefined, false, withArchived) + render({ kind: 'all' }, false, withArchived);
assert.match(afterArchive, /href="\/alice\/app\?tab=sessions&amp;show=archived"[^>]*><span class="app-side-name">Archived sessions<\/span><span class="ds-count">1<\/span>/);
assert.match(afterArchive, /All sessions<\/span><span class="ds-count">1<\/span>/, 'an archived session is not counted among the sessions');
assert.doesNotMatch(afterArchive, /data-commit="/, 'the commits only an archived session made are not listed');
assert.doesNotMatch(afterArchive, /session=claude%3Aparent-session/);
const archivedList = render({ kind: 'archived' }, false, withArchived);
assert.match(archivedList, /class="app-side-item" aria-current="page" href="\/alice\/app\?tab=sessions&amp;show=archived">/);
assert.match(archivedList, /It is opened from here; nothing of it is removed\./);
assert.match(archivedList, /<ul class="anchor-archived"><li><span class="ds-ag ds-mono">Claude<\/span> <a class="anchor-session-link" title="Fix the parser tests" href="\/alice\/app\?tab=sessions&amp;session=claude%3Aparent-session">Fix the parser tests<\/a> <code class="anchor-session-id" title="parent-session">parent-s<\/code>.*?archived <time/s);
assert.doesNotMatch(archivedList, /class="anchor-commits"/, 'the list stands in place of the commit graph');
assert.match(render({ kind: 'archived' }), /No archived sessions\./);
const openedArchived = render({ kind: 'session', provider: 'claude', id: 'parent-session' }, false, withArchived);
assert.match(openedArchived, /<span class="ds-b ds-b-dash">archived<\/span> This session is listed only among the archived sessions\. Archived <time/);
assert.match(openedArchived, /<button type="button" class="ds-btn">Restore session<\/button>/);
assert.match(openedArchived, /Write the parser\./, 'its conversation is still read');
assert.doesNotMatch(renderShared({ kind: 'session', provider: 'claude', id: 'their-session' }), /Archive session/, 'another member\'s session is not theirs to archive');
assert.match(renderShared({ kind: 'session', provider: 'claude', id: 'their-session' }, { manage: true }), /<button type="button" class="ds-btn">Archive session<\/button>/,
  'a reader who manages the repository archives any session');
assert.match(renderShared({ kind: 'archived' }, { member: false, signedIn: false, listed: { ...theirs, archived_at: at(56) } }),
  /session=claude%3Atheir-session"[^>]*>Add the parser<\/a> <code class="anchor-session-id" title="their-session">their-se<\/code>.*? · bob.*?archived <time/s, 'a visitor opens what is pushed of an archived session');
assert.match(translate('ko', 'anchored.archivedSessions'), /\uBCF4\uAD00\uD55C \uC138\uC158/);

assert.match(translate('ko', 'anchored.noContext'), /\uC138\uC158 \uC5C6\uC74C/);
assert.match(translate('ko', 'anchored.unplaced'), /\uC704\uCE58\uB97C \uC54C \uC218 \uC5C6\uC74C/);

// What a session exchanged with its sub-agent, as a document converted before the CLI read the record marks holds it:
// the Agent call in full, its result deferred, the sub-agent's report and the task notification as plain user text.
const agentSummaries: AnchoredSessionSummary[] = [
  { ...summaries[0], revision: 3, segments: 1, commits: [summaries[0].commits[0]], uncommitted: undefined },
  { ...summaries[1], content: true, records: 3, spawned_in: { segment_no: 1, rule: 'tool-call', call_id: 'toolu_1' } },
];
const agentSegment = { ...session.body.segments[0], events: 8 };
const agentParent: AnchoredSession = { ...session, revision: 3, body: { ...session.body, segments: [agentSegment], uncommitted: undefined, agent_calls: [], content: { events: 8 } } };
const agentChild: AnchoredSession = { ...session, session_id: 'child-session', revision: 1, body: {
  rule_version: 1, sub: true, parent: 'parent-session', scope: 'working-folder', records: 3, commands: 0, copied_records: 0, segments: [],
  uncommitted: { first: 'c1', last: 'c3', first_ordinal: 0, last_ordinal: 2, commands: 0, events: 3, unplaced: true, places: [] }, content: { events: 3 },
} };
const lexerPrompt = 'Read lexer.go and report what it misses.';
const parentEvents = [
  message(0, 'user', 'Check the lexer with a sub-agent.'),
  { kind: 'tool_call', role: 'assistant', tool_name: 'unknown:Agent', provider_tool_name: 'Agent', call_id: 'toolu_1', event_index: 1,
    input: { description: 'Check the lexer', subagent_type: 'general-purpose', prompt: lexerPrompt } },
  { kind: 'tool_result', seq: 2, event_index: 2, deferred: true, event_bytes: 240 },
  message(3, 'user', 'Another Claude session sent a message:\n<agent-message from="child-session">\n[Subagent hand-back] The report follows:\n  The lexer misses tabs.'),
  message(4, 'user', '<task-notification>\n<tool-use-id>toolu_1</tool-use-id>\n<status>completed</status>\n<summary>Agent "Check the lexer" finished</summary>\n'
    + '<result>This agent\'s report was delivered to you as a message from "child-session" (its SubagentHandback call).</result>\n</task-notification>'),
  message(5, 'user', '[Request interrupted by user]'),
  message(6, 'assistant', 'The sub-agent found that tabs are missed.'),
  message(7, 'user', '<task-notification>\n<tool-use-id>toolu_9</tool-use-id>\n<status>completed</status>\n<summary>Background command "make" completed</summary>\n</task-notification>'),
];
const childEvents = [
  message(0, 'user', lexerPrompt),
  message(1, 'assistant', 'Reading the lexer.'),
  { kind: 'tool_call', role: 'assistant', tool_name: 'unknown:SubagentHandback', provider_tool_name: 'SubagentHandback', call_id: 'toolu_9', event_index: 2,
    input: { message: 'The lexer misses tabs.' } },
];
function renderAgents(id: string, result?: unknown, events: { parent?: unknown[]; child?: unknown[] } = {}, sessions = agentSummaries): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['anchored-sessions', repo.id], sessions);
  client.setQueryData(['branch-lifetimes', repo.id], []);
  client.setQueryData(['anchored-session', repo.id, 'claude', 'parent-session', 3], agentParent);
  client.setQueryData(['anchored-session', repo.id, 'claude', 'child-session', 1], agentChild);
  client.setQueryData(['anchored-events', repo.id, 'claude', 'parent-session', 3, 0], { pageParams: [0], pages: [{ offset: 0, next: -1, events: events.parent ?? parentEvents }] });
  client.setQueryData(['anchored-events', repo.id, 'claude', 'child-session', 1, 0], { pageParams: [0], pages: [{ offset: 0, next: -1, events: events.child ?? childEvents }] });
  // The delegate call's own result, read once from the server (a stock Claude Code result that holds the report).
  const parentHash = 'anchored:claude/parent-session@3';
  if (result) client.setQueryData(['anchored-events', repo.id, parentHash, 0, 'body', 'event', repo.id, parentHash, 2], result);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, selection: { kind: 'session', provider: 'claude', id }, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
}
const parentPage = renderAgents('parent-session');
const delegateRow = parentPage.match(/<div class="msg agent out" data-agent-exchange="delegate".*?<\/div><\/div>/s)?.[0] ?? '';
assert.match(delegateRow, /Asked a sub-agent<\/span><strong>Check the lexer<\/strong><span class="agent-kind">general-purpose agent<\/span><a class="agent-link"[^>]*href="\/alice\/app\?tab=sessions&amp;session=claude%3Achild-session">Open the sub-session<\/a>/,
  'the call names what the sub-agent was asked and leads to its sub-session');
assert.match(delegateRow, /Read lexer\.go and report what it misses\./, 'the prompt is shown without a click');
assert.doesNotMatch(parentPage, /data-agent-report/, 'a result not read yet shows nothing');
assert.match(parentPage, /data-agent-exchange="report" data-agent-label="reportIn"><span class="msg-role">agent<\/span><div class="msg-body"><p class="agent-head"><span class="agent-label">Report from a sub-agent<\/span><strong>Check the lexer<\/strong><a class="agent-link"[^>]*href="[^"]*session=claude%3Achild-session"/,
  'the report is titled by what its sub-agent was asked');
assert.match(parentPage, /<p>The lexer misses tabs\.<\/p>/, 'without the frame the hand-back came in');
assert.match(parentPage, /<strong>Check the lexer<\/strong><span class="ds-b">completed<\/span><a class="agent-link"[^>]*session=claude%3Achild-session/,
  'the task notification about the call is its report, linked to its sub-session');
assert.doesNotMatch(parentPage, /Background command/, 'notices are folded with the work');
assert.match(parentPage, /<div class="msg notice interrupt" data-interrupt=""><span class="msg-role"><\/span><div class="msg-body"><details class="tool-more"><summary>The person stopped the agent here<\/summary>/,
  'an interrupt shows where the person stopped the agent');
assert.equal(count(parentPage, /class="msg user"/g), 1, 'only the person\'s prompt is a prompt');
assert.equal(count(parentPage, /<span aria-hidden="true">▸ <\/span>Show the work before this answer \(1 step\)<\/button>/g), 1,
  'the call\'s result is folded as work before what it led to');
assert.equal(count(parentPage, /<span aria-hidden="true">▸ <\/span>Show the work that followed \(1 step\)<\/button>/g), 1,
  'the last notice is folded as work, and no answer follows it');
// A call that ran in the foreground, as other Claude Code versions run it: no task notification is about it.
const foreground = { parent: parentEvents.map(event => (event.event_index === 4 ? message(4, 'assistant', 'The sub-agent is done.') : event)) };
const heldReport = { kind: 'tool_result', call_id: 'toolu_1', output: [{ type: 'text', text: 'Tabs are not tokens.' }, { type: 'text', text: 'agentId: child-session (to resume it)\n<usage>tool_uses: 2</usage>' }], event_index: 2 };
const withReport = renderAgents('parent-session', heldReport, foreground);
assert.match(withReport,
  /data-agent-exchange="delegate".*?<div class="agent-report" data-agent-report=""><p class="agent-head"><span class="agent-label">Report from a sub-agent<\/span><\/p><div class="agent-text"><div class="md ds-md"><p>Tabs are not tokens\.<\/p><\/div><\/div><\/div>/s,
  'a result that holds the report is shown under the call, without what the tool added after it');
assert.doesNotMatch(withReport, /usage|agentId/);
assert.doesNotMatch(renderAgents('parent-session', { kind: 'tool_result', call_id: 'toolu_1', output: 'Async agent launched successfully.\nagentId: child-session', event_index: 2 }, foreground), /data-agent-report/,
  'a launch notice is no report');
assert.doesNotMatch(renderAgents('parent-session', heldReport), /data-agent-report/,
  'a call a task notification is about ran in the background: once it links its sub-session, its result is not read');
const refused = renderAgents('parent-session', { kind: 'tool_result', call_id: 'toolu_1', is_error: true, event_index: 2,
  output: [{ type: 'text', text: '<tool_use_error>Agent type \'reviewr\' not found.</tool_use_error>' }] }, foreground);
assert.match(refused, /data-agent-exchange="delegate".*?<div class="agent-report" data-agent-error=""><p class="agent-head"><span class="ds-b ds-b-bad">The call failed<\/span><\/p><div class="agent-text"><pre>Agent type &#x27;reviewr&#x27; not found\.<\/pre>/s,
  'a call the tool refused shows its error, not a report');
assert.doesNotMatch(refused, /data-agent-report/);
// The calls read so far tell which notifications are reports, whatever their summary says.
const quietSummary = renderAgents('parent-session', undefined, { parent: parentEvents.map(event => (event.event_index === 4
  ? message(4, 'user', '<task-notification>\n<tool-use-id>toolu_1</tool-use-id>\n<status>completed</status>\n<summary>The lexer check finished</summary>\n</task-notification>') : event)) });
assert.match(quietSummary, /<strong>The lexer check finished<\/strong><span class="ds-b">completed<\/span><a class="agent-link"[^>]*session=claude%3Achild-session/,
  'a notification about a loaded Agent call is its report');
const childPage = renderAgents('child-session');
assert.match(childPage, /data-event-index="0"><div class="msg agent in" data-agent-exchange="received" data-agent-label="requestFromParent">.*?Request from the parent agent<\/span><a class="agent-link" href="\/alice\/app\?tab=sessions&amp;session=claude%3Aparent-session&amp;segment=1">Open the parent session<\/a>/s,
  'the sub-session opens with its parent\'s request');
assert.doesNotMatch(childPage, /class="msg user"/, 'nobody typed in a sub-session');
assert.match(childPage, /Report to the parent agent.*?The lexer misses tabs\./s);
assert.doesNotMatch(childPage, /class="asst-work"/, 'its report is shown, not folded as work');
// A sub-session that worked in a committed segment of its parent is named by that segment, and its only part is all of it:
// nothing says that its work was not committed. Where it was
// started says whose segment that is; how the link was found is told on demand.
assert.match(childPage, /<a href="[^"]*session=claude%3Achild-session&amp;segment=rest">Whole sub-session<\/a>/);
assert.match(childPage, /data-part="rest">Whole sub-session<\/h4>/);
assert.match(childPage, /<h2 class="ds-h1">Sub-session in segment 1: Add the parser<\/h2>/);
assert.doesNotMatch(childPage, /No commit yet|Not committed yet/);
assert.doesNotMatch(childPage, /After the last commit/);
assert.match(childPage, /<p class="anchor-card-meta anchor-spawned-by">Started by session <a [^>]*><code>parent-s<\/code><\/a> <span title="Found by the call that started it">in its segment 1<\/span><\/p>/);
// A parent that is not uploaded is named without a link, still a word apart from where it started the session.
const orphan = renderAgents('child-session', undefined, {}, agentSummaries.slice(1));
assert.match(orphan, /data-part="rest">No commit yet<\/h4>/, 'a parent the reader has no summary of is not named');
assert.match(orphan, /Started by session <code title="The parent session has not been uploaded\.">parent-s<\/code> <span title="Found by the call that started it">in its segment 1<\/span>/);
// A sub-session a workflow ran: the person's request it relays, the task it computed, and the result its script reads.
const workflowChild = renderAgents('child-session', undefined, { child: [
  message(0, 'user', '[Workflow harness — user request] The harness relays, verbatim and indented below, the user request.\n  Check the lexer.'),
  message(1, 'user', '[Workflow harness — computed task] Read lexer.go and list what it misses.'),
  { kind: 'tool_call', role: 'assistant', tool_name: 'unknown:StructuredOutput', provider_tool_name: 'StructuredOutput', call_id: 'toolu_s', event_index: 2, input: { missed: ['tabs'] } },
] });
assert.deepEqual([...workflowChild.matchAll(/data-agent-label="([A-Za-z]+)"/g)].map(match => match[1]), ['relayedRequest', 'requestFromParent', 'resultToWorkflow']);
assert.match(workflowChild, /The person&#x27;s request, relayed by the workflow.*?Request from the parent agent.*?Result to the workflow.*?&quot;missed&quot;/s);

// Every row as it was recorded: a notice is one line until opened; a user message too large for its page starts no turn
// and is read once to say what it is.
function renderRows(events: unknown[], context = {}, fragment?: unknown, mode: 'all' | 'chat' | 'prompts' = 'all'): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  const owner = ['anchored-events', repo.id, 'document', 0];
  if (fragment) client.setQueryData([...owner, 'body', 'fragment', repo.id, 'document', 1, 0], fragment);
  const reader = { key: 'document', event: () => new Promise<never>(() => undefined), fragment: () => new Promise<never>(() => undefined) };
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(DocumentEventReaderContext.Provider, { value: reader }, createElement(DocumentReadScope.Provider, { value: owner },
      createElement(AgentExchangeContext.Provider, { value: { context, sessionHref: () => undefined, childrenByCall: new Map() } },
        createElement(EventStream, { events: events as never, repoId: repo.id, hash: 'document', mode })))))));
}
const rows = renderRows([message(0, 'user', '<system-reminder>\nThe date has changed.\n</system-reminder>'), message(1, 'system', 'hookPrompt: check the plan')]);
assert.match(rows, /<div class="msg notice"><span class="msg-role">notice<\/span><div class="msg-body"><details class="tool-more"><summary><code>&lt;system-reminder&gt;<\/code> \u2026<\/summary><pre>&lt;system-reminder&gt;\nThe date has changed\.\n&lt;\/system-reminder&gt;<\/pre>/);
assert.equal(count(rows, /class="msg notice"/g), 2, 'Codex\'s role system message is a notice too');
// A task notification folded as a notice is labelled by its summary and its status, not by its opening tag.
const notified = renderRows([message(0, 'user', '<task-notification>\n<task-id>b1</task-id>\n<tool-use-id>toolu_B1</tool-use-id>\n<status>failed</status>\n'
  + '<summary>Background command "go test ./..." failed (exit code 1)</summary>\n</task-notification>')], { provider: 'claude' });
assert.match(notified, /<div class="msg notice"><span class="msg-role">notice<\/span><div class="msg-body"><details class="tool-more"><summary><span class="notice-summary">Background command &quot;go test \.\/\.\.\.&quot; failed \(exit code 1\)<\/span> <span class="ds-b ds-b-bad">failed<\/span><\/summary><pre>&lt;task-notification&gt;/);
assert.doesNotMatch(notified, /<code>&lt;task-notification&gt;<\/code>/);
// A notification still waiting says so in every language; a status with no label of its own shows no badge.
const notification = (status: string) => message(0, 'user', `<task-notification>\n<status>${status}</status>\n<summary>2 queued messages</summary>\n</task-notification>`);
assert.match(renderRows([notification('pending')], { provider: 'claude' }), /<span class="notice-summary">2 queued messages<\/span> <span class="ds-b">pending<\/span><\/summary>/);
assert.equal(translate('ko', 'anchored.agentStatus_pending'), '\uB300\uAE30 \uC911');
for (const status of ['queued', 'constructor']) {
  assert.match(renderRows([notification(status)], { provider: 'claude' }), /<span class="notice-summary">2 queued messages<\/span><\/summary>/, status);
}
// A message of the person's without text, as an image becomes, is a quiet line in the turn of the prompt it came with.
const withImage = [{ ...message(0, 'user', ''), ts: at(1) }, { ...message(1, 'user', 'Why is this red?'), ts: at(1) }, message(2, 'assistant', 'A lint error.')];
for (const mode of ['chat', 'prompts'] as const) {
  const shown = renderRows(withImage, { provider: 'claude' }, undefined, mode);
  assert.equal(count(shown, /class="turn"/g), 1, `${mode}: one turn`);
  assert.match(shown, /^<div class="turn"><div data-event-index="0"><div class="msg meta attachment" data-attachment=""><span class="msg-role"><\/span><div class="msg-body">Attachment \(not uploaded\)<\/div><\/div><\/div><div data-event-index="1"><div class="msg user">/, mode);
}
const allRows = renderRows(withImage, { provider: 'claude' });
assert.equal(count(allRows, /class="msg user"/g), 1, 'the message without text is no prompt in any mode');
assert.equal(count(allRows, /data-attachment=""/g), 1);
// A message that held only an image becomes two messages without text from one moment: one row says it was there, and
// whose it was, since no prompt stands below it.
const imageOnly = [message(0, 'assistant', 'Send a screenshot.'), { ...message(1, 'user', ''), ts: at(2) }, { ...message(2, 'user', ''), ts: at(2) },
  message(3, 'assistant', 'The button is red.')];
for (const mode of ['chat', 'all'] as const) {
  const shown = renderRows(imageOnly, { provider: 'claude' }, undefined, mode);
  assert.equal(count(shown, /data-attachment=""/g), 1, `${mode}: one row for one message`);
  assert.match(shown, /<div data-event-index="1"><div class="msg meta attachment" data-attachment=""><span class="msg-role">user<\/span><div class="msg-body">Attachment \(not uploaded\)<\/div><\/div><\/div>(<\/div><div class="turn-answer">)?<div data-event-index="3">/, mode);
  assert.doesNotMatch(shown, /data-event-index="2"/, mode);
}
assert.equal(translate('ko', 'anchored.attachment'), '\uCCA8\uBD80 (\uC62C\uB9AC\uC9C0 \uC54A\uC74C)');
// A compaction summary too large for its page is labelled as a summary, never by its role.
const deferredSummary = renderRows([message(0, 'user', 'Go on.'), { kind: 'message', role: 'user', compact_summary: true, seq: 1, event_index: 1, deferred: true, event_bytes: 19_407 }]);
assert.match(deferredSummary, /<div data-event-index="1"><div class="msg meta compact-summary"><span class="msg-role"><\/span><div class="msg-body"><details class="tool-more" data-deferred-event="1"><summary>\u25C8 Expand — Context compaction summary \(agent-written\) \(19,407 B\)<\/summary>/);
assert.equal(count(deferredSummary, /<span class="msg-role">user<\/span>/g), 1, 'only the prompt is the user\'s');
// A tool row the page describes says what it did when the server read it for that: the coding tool's name for the tool
// and its argument, a result's first line and whether it failed. Without that it is described by its size, as before.
const described = renderRows([
  message(0, 'user', 'Run the tests.'),
  { kind: 'tool_call', tool_name: 'shell', provider_tool_name: 'Bash', head: 'go test ./...', seq: 1, event_index: 1, deferred: true, event_bytes: 330 },
  { kind: 'tool_result', head: 'FAIL: TestParser', is_error: true, seq: 2, event_index: 2, deferred: true, event_bytes: 2_738 },
  { kind: 'tool_call', tool_name: 'read_file', seq: 3, event_index: 3, deferred: true, event_bytes: 255 },
], { provider: 'claude' });
assert.match(described, /<div data-event-index="1"><div class="msg tool"><span class="msg-role">tool<\/span><div class="msg-body"><details class="tool-more" data-deferred-event="1"><summary title="Expand \(330 B\)"><strong>Bash<\/strong> <code>\(go test \.\/\.\.\.\)<\/code><\/summary>/);
assert.match(described, /<div data-event-index="2"><div class="msg tool failed"><span class="msg-role"><\/span><div class="msg-body"><details class="tool-more" data-deferred-event="2"><summary title="Expand \(2,738 B\)">↳ <code>FAIL: TestParser<\/code> <span class="ds-b ds-b-bad">failed<\/span><\/summary>/);
assert.match(described, /<div data-event-index="3"><div class="msg tool"><span class="msg-role">tool<\/span><div class="msg-body"><details class="tool-more" data-deferred-event="3"><summary>Expand — read_file \(255 B\)<\/summary>/);
assert.doesNotMatch(described, /TOOL_|tool_call|tool_result/, 'no row is named by the protocol\'s kinds');
// Work at the end of what was read, which no answer follows yet, is not said to come before an answer.
const unanswered = renderRows([message(0, 'user', 'Run the tests.'), message(1, 'assistant', 'Running them.'),
  { kind: 'tool_call', tool_name: 'shell', seq: 2, event_index: 2, deferred: true, event_bytes: 300 }], { provider: 'claude' }, undefined, 'chat');
assert.match(unanswered, /<span aria-hidden="true">▸ <\/span>Show the work that followed \(1 step\)<\/button>/);
assert.doesNotMatch(unanswered, /before this answer/);
assert.equal(translate('ko', 'anchored.trailingWork', { count: 2 }), '\uC774\uC5B4\uC11C \uD55C \uC791\uC5C5 2\uAC1C \uBCF4\uAE30');
// A workflow's row is named by the meta literal its script begins with; the script itself stays folded.
const workflowScript = 'export const meta = {\n  name: \'review-parser\',\n  description: \'Review the parser change, then verify each finding\',\n};\nexport default async () => 1;';
const workflowRow = renderRows([{ kind: 'tool_call', tool_name: 'unknown:Workflow', call_id: 'toolu_w', event_index: 0, input: { script: workflowScript } }], { provider: 'claude' });
assert.match(workflowRow, /data-agent-exchange="workflow".*?<span class="agent-label">Started a workflow<\/span><strong>review-parser<\/strong>.*?<p>Review the parser change, then verify each finding<\/p>.*?View the script/s);
assert.doesNotMatch(renderRows([{ kind: 'tool_call', tool_name: 'unknown:Workflow', call_id: 'toolu_w', event_index: 0, input: { script: 'export default async () => 1;' } }], { provider: 'claude' }),
  /<strong>/, 'a script without a meta literal keeps the row as it was');
const large = { kind: 'message', role: 'user', seq: 1, event_index: 1, deferred: true, event_bytes: 300_000 };
assert.match(renderRows([message(0, 'user', 'Paste it.'), large]), /data-large-message="unread"><span class="msg-role">user<\/span>.*?Large message \u00B7 300,000 B.*?Loading/s);
const largeHandBack = { event_index: 1, byte_offset: 0, next: 65536, total_bytes: 300_000,
  json_fragment: '{"agent_author":"child-session","agent_message":true,"blocks":[{"text":"Another Claude session sent a message:\\n<agent-message from=\\"child-session\\">\\n[Subagent hand-back] The report follows:\\n  A long rep' };
assert.match(renderRows([message(0, 'user', 'Paste it.'), large], { provider: 'claude' }, largeHandBack),
  /data-large-message="exchange"><span class="msg-role">agent<\/span>.*?Report from a sub-agent.*?A long rep/s, 'its first fragment says it is a report');

// A hit in a conversation is titled by who said it: another agent's message, a notice and a summary of an earlier context
// (a compaction summary, or a summary cxt seeded) are not the person's. A Codex answer is Codex's.
const agentHits = renderSearch('lexer', { truncated: false, hits: [
  { kind: 'segment', title: 'agent', snippet: 'The lexer misses tabs.', provider: 'claude', session_id: 'parent-session', segment_no: 1, event: 3 },
  { kind: 'segment', title: 'notice', snippet: 'lexer task finished', provider: 'claude', session_id: 'parent-session', segment_no: 1, event: 4 },
  { kind: 'segment', title: 'system', snippet: 'lexer hook', provider: 'codex', session_id: 'parent-session', segment_no: 1, event: 5 },
  { kind: 'segment', title: 'summary', snippet: 'The lexer was split.', provider: 'claude', session_id: 'parent-session', segment_no: 1, event: 6 },
  { kind: 'segment', title: 'assistant', snippet: 'The lexer reads tabs now.', provider: 'codex', session_id: 'parent-session', segment_no: 1, event: 7 },
] });
assert.deepEqual([...agentHits.matchAll(/<\/(?:code|span)> <span>([^<]+)<\/span><\/a>/g)].map(match => match[1]), ['agent', 'notice', 'notice', 'context summary', 'Codex']);
assert.equal(translate('ko', 'anchored.agentRole'), '\uC5D0\uC774\uC804\uD2B8');
assert.equal(translate('ko', 'anchored.summaryRole'), '\uCEE8\uD14D\uC2A4\uD2B8 \uC694\uC57D');
assert.equal(translate('ko', 'anchored.agentRelayedRequest'), '\uC6CC\uD06C\uD50C\uB85C\uAC00 \uC804\uB2EC\uD55C \uC0AC\uC6A9\uC790 \uC694\uCCAD');
console.log('sessions tab: lists by worktree, branch and commit; a session opens with a divider at each segment');

// A list that could not be read says what that means in a sentence, keeps the server's words folded under it, and
// leaves the rest of the tab in place: the lists on the left, the search, and no setup guide for a list that failed.
{
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false, retryOnMount: false } } });
  client.setQueryData(['branch-lifetimes', repo.id], lifetimes);
  client.setQueryData(['remote-git', repo.id], { pageParams: [''], pages: [remotePage] });
  client.getQueryCache().build(client, { queryKey: ['anchored-sessions', repo.id] })
    .setState({ status: 'error', error: new Error('internal server error'), fetchStatus: 'idle', data: undefined, dataUpdatedAt: 0, errorUpdatedAt: 1 });
  const failed = renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
  assert.match(failed, /<div role="alert" class="ds-note ds-note-bad failure"><b>Error<\/b><div><p>The sessions could not be loaded\. Nothing is lost; try again in a moment\.<\/p><button type="button" class="ds-btn ds-btn-s">Retry<\/button><details><summary>What the server said<\/summary><code>internal server error<\/code><\/details><\/div>/);
  assert.match(failed, /class="app-side"/, 'the lists stay');
  assert.doesNotMatch(failed, /class="[^"]*anchor-setup"/, 'a list that failed is not called empty');
  assert.match(failed, /data-commit="e{40}"/, 'the commits read from GitHub stay');
  assert.doesNotMatch(failed, /No session/, 'while the sessions are not known, no commit is said to have none');
  assert.doesNotMatch(failed, /(All sessions|On Hold) <span class="ds-count">/, 'nor is any list said to hold none');
  assert.doesNotMatch(failed, /<h2[^>]*>All sessions<\/h2>|Sub-sessions sit under their parent/,
    'no list heading stands over a list that could not be read');
}

// A repository nothing was uploaded to: a member is told how to install cxt and connect a clone with this repository's
// own address, and that later sessions upload by themselves; a reader who only views is told nothing is pushed yet.
{
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['anchored-sessions', repo.id], []);
  client.setQueryData(['branch-lifetimes', repo.id], []);
  const view = (member: boolean) => renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, member, setupAddress: 'https://hub.example.test/alice/app', href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
  const shown = view(true);
  // A long command may wrap after the slashes of its address, never inside "https://", and after the dots of a host
  // too long for a phone's line.
  assert.match(shown, /<code>curl -fsSL https:\/\/raw\.<wbr\/>githubusercontent\.<wbr\/>com\/<wbr\/>wnsdy95\/<wbr\/>/);
  const empty = shown.replace(/<wbr\/>/g, '');
  assert.match(empty, /If cxt is not on your computer yet, install it:<\/p> <span class="ds-cmd copy-command"><code>curl -fsSL https:\/\/raw\.githubusercontent\.com\/[^<]+\/distrib\/install \| sh<\/code>/);
  assert.match(empty, /<code>cxt setup https:\/\/hub\.example\.test\/alice\/app<\/code><button type="button" class="ds-btn ds-btn-s copy-btn"/);
  assert.match(empty, /<code>cxt push<\/code><span> uploads the ones recorded before setup\.<\/span>/);
  assert.doesNotMatch(empty, /segments push/, 'the first step is setup, not an upload that needs it');
  assert.match(view(false), /Nothing of this repository&#x27;s sessions is pushed yet\./);
}

// Commits read from GitHub do not hide how to begin: until a session is uploaded, the guide stands beside them.
{
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['anchored-sessions', repo.id], []);
  client.setQueryData(['branch-lifetimes', repo.id], []);
  client.setQueryData(['remote-git', repo.id], { pageParams: [''], pages: [remotePage] });
  const page = renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, setupAddress: 'https://hub.example.test/alice/app', href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
  assert.match(page, /class="anchor-commits".*?class="[^"]*anchor-setup"/s);
}

// Notices: the GitHub connection offers the way to connect only to one who manages the repository; cxt's own failure
// on the reader's computer is told in sentences, with what cxt reported set apart and the command shown as code.
{
  const notices = (manage: boolean) => {
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
    client.setQueryData(['anchored-sessions', repo.id], summaries);
    client.setQueryData(['branch-lifetimes', repo.id], lifetimes);
    client.setQueryData(['github-connection', repo.id], { state: 'not_connected', connect_url: 'https://hub.example.test/connect/github' });
    client.setQueryData(['push-origins', repo.id], { collectors: [{ machine: 'laptop', heard_at: at(50), failing: true, own: true, run_error: 'upload refused: 413' }], pushes: [] });
    return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
      createElement(AnchoredView, { repo, manage, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
  };
  const asMember = notices(false);
  assert.match(asMember, /<div role="alert" class="ds-note ds-note-warn" data-github-connection="not_connected"><div><p>CXTHub is not connected to this repository on GitHub, so it cannot see pushes[^<]*<\/p><p>Ask a maintainer of the repository to connect it\.<\/p><\/div><\/div>/);
  assert.match(notices(true), /data-github-connection="not_connected">.*?<a class="ds-btn ds-btn-s" href="https:\/\/hub\.example\.test\/connect\/github">Connect GitHub<\/a>/s);
  assert.match(asMember, /data-own-collector="laptop"><div><p>cxt on your computer laptop reported that its last run failed\.<\/p><pre aria-label="What cxt reported"><code>upload refused: 413<\/code><\/pre><p><span>Run <\/span><code>cxt segments doctor<\/code>/);
}

// The commit list says why it is empty: still being read, not read from GitHub yet, or read and empty.
{
  const commits = (remote?: RemoteGitView) => {
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
    client.setQueryData(['anchored-sessions', repo.id], []);
    client.setQueryData(['branch-lifetimes', repo.id], []);
    if (remote) client.setQueryData(['remote-git', repo.id], { pageParams: [''], pages: [remote] });
    return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
      createElement(AnchoredView, { repo, member: false, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
  };
  assert.match(commits({ ...remotePage, synced_at: undefined, commits: [], branches: [], pulls: [] }), /<p class="[^"]*anchor-empty-commits">Commits appear once CXTHub has read this repository on GitHub\.<\/p>/);
  assert.match(commits({ ...remotePage, commits: [], branches: [], pulls: [] }), /<p class="[^"]*anchor-empty-commits">No commits yet\.<\/p>/);
  assert.doesNotMatch(commits({ ...remotePage, commits: [], branches: [], pulls: [] }), /No session has made a commit/);
}

// A merge commit is explained by the commits it merged: it points to them, and a note is offered beside them.
{
  const merge = render({ kind: 'commit', sha: sha('e') }, true);
  assert.match(merge, /<p class="[^"]*anchor-empty">This merge commit has no session of its own\. The sessions are on the merged commits below\.<\/p>/);
  assert.match(merge, /<div class="anchor-actions">(?:(?!<\/header>).)*>Write a note<\/button>/s);
  assert.doesNotMatch(merge, /No agent session explains this/);
}

// A pull request links to GitHub and, when no session made any of its commits, says so.
{
  const linked = { ...repo, git_remote_url: 'https://github.com/alice/app.git' } as Repo;
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['anchored-sessions', linked.id], summaries);
  client.setQueryData(['branch-lifetimes', linked.id], lifetimes);
  client.setQueryData(['remote-git', linked.id], { pageParams: [''], pages: [{ ...remotePage, pulls: [...remotePage.pulls,
    { number: 8, title: 'Quiet change', state: 'open', head_ref: 'quiet', head_sha: sha('d'), base_ref: 'main', commits: [sha('d')], updated_at: at(58) }] }] });
  const pullView = (number: number) => renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo: linked, selection: { kind: 'pull', number }, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
  assert.match(pullView(8), /<a class="anchor-external" href="https:\/\/github\.com\/alice\/app\/pull\/8" target="_blank" rel="noreferrer">Open on GitHub ↗\ufe0e<\/a>/);
  assert.match(pullView(8), /No agent session made a commit of this pull request\./);
  assert.doesNotMatch(pullView(7), /No agent session made a commit/, 'pull request 7 has sessions');
}

// The details: the badges of a commit are set apart from its time; a note says what it is for and its box has a label.
{
  const quietCommit = render({ kind: 'commit', sha: sha('d') }, true);
  assert.match(quietCommit, /<a class="ds-cg-branch"[^>]*><span class="ds-vh">Branch <\/span>quiet<\/a>/);
  assert.match(quietCommit, /No agent session explains this\. A note says why, for everyone who can read the repository\. <button type="button" class="ds-btn ds-btn-s">Write a note<\/button>/);
}

// A branch merged and deleted, no longer on GitHub and holding nothing now, shows only its earlier use.
{
  const gone: BranchLifetime[] = [{ repo_id: repo.id, ledger_id: 'c'.repeat(32), name: 'gone', opened_at: at(1), opened_by: { kind: 'registered', account: 'alice' }, closed_at: at(5), closed_by: { kind: 'hosting-push' }, linked: [] }];
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['anchored-sessions', repo.id], summaries);
  client.setQueryData(['branch-lifetimes', repo.id], gone);
  const page = renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(AnchoredView, { repo, selection: { kind: 'branch', name: 'gone' }, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
  assert.doesNotMatch(page, /<h3 class="ds-h3">Current|never seen|not on GitHub now/);
  assert.match(page, /<h3 class="ds-h3">Earlier branch of this name /);
}

// A long list of sub-sessions shows ten, those that made commits first, and the rest on request.
{
  const children: AnchoredSessionSummary[] = Array.from({ length: 12 }, (_, at) => ({ ...summaries[1], session_id: `child-${String(at).padStart(2, '0')}-session`,
    records: at, commits: at === 3 ? [{ sha: sha('a'), segment_no: 1, rule: 'printed-number', subject: 'Child commit' }] : [] }));
  const page = render({ kind: 'all' }, false, [summaries[0], ...children]);
  assert.match(page, /<summary>12 sub-sessions<\/summary><ul class="anchor-sub"><li class="anchor-sub-more">Showing 10 of 12: [^<]*<button type="button" class="ds-btn ds-btn-s">Show all 12<\/button><\/li><li>.*?Child commit/s);
  assert.equal(count(page, /child-\d\d-se/g), 20, 'ten are listed, each linked by its address and named in its tooltip');
  assert.doesNotMatch(page, /child-00-session/, 'the smallest without a commit waits');
}

// Merged work reads as merged: a squashed branch meets main on a solid line at a large node with the number of its
// commits, and its row says how it was merged. What a rebase or a force-push left is folded under the commit that took
// its place; a cherry-pick is joined to its original. Each relation is said in words, never by the line alone.
{
  const copy = (letter: string, minute: number, subject: string, authored: number, parents: string[], copies: string[] = []): RemoteCommit =>
    ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(authored), committed_at: at(minute), subject, ...(copies.length ? { copies: copies.map(sha) } : {}) });
  // main: a - f (squash of pull request 8: b, c) - 4 (cherry-pick of 9, which fix holds under 5). topic: rebased from 1
  // onto f as 3. Pull request 10 (6, then 7 by a force-push) was closed.
  const page: RemoteGitView = {
    default_branch: 'main', synced_at: at(58),
    branches: [{ name: 'main', sha: sha('4') }, { name: 'topic', sha: sha('3') }, { name: 'fix', sha: sha('5') }],
    pulls: [{ number: 10, title: 'Try it', state: 'closed', head_ref: 'try', head_sha: sha('7'), base_ref: 'main', commits: [sha('7')], updated_at: at(57) },
      { number: 8, title: 'Parser', state: 'merged', head_ref: 'parser', head_sha: sha('c'), base_ref: 'main', merge_sha: sha('f'), commits: [sha('b'), sha('c')], updated_at: at(57) }],
    commits: [copy('a', 1, 'Start', 1, []), copy('b', 2, 'Parse', 2, ['a']), copy('c', 3, 'Parse more', 3, ['b']), copy('1', 4, 'Topic work', 4, ['a'], ['3']),
      copy('9', 5, 'Fix it', 5, ['a'], ['4']), copy('f', 6, 'Parser (#8)', 6, ['a']), copy('3', 7, 'Topic work', 4, ['f'], ['1']), copy('4', 8, 'Fix it', 5, ['f'], ['9']),
      copy('5', 9, 'Fix more', 9, ['9']), copy('6', 10, 'Try', 10, ['a']), copy('7', 11, 'Try harder', 11, ['a'])],
  };
  const show = (selection?: AnchoredSelection) => {
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
    client.setQueryData(['remote-git', repo.id], { pageParams: [''], pages: [page] });
    client.setQueryData(['reported-worktrees', repo.id], []);
    client.setQueryData(['anchored-notes', repo.id], []);
    client.setQueryData(['me'], { id: 'alice-id', username: 'alice' });
    client.setQueryData(['anchored-sessions', repo.id], []);
    client.setQueryData(['branch-lifetimes', repo.id], []);
    client.setQueryData(['push-origins', repo.id], { collectors: [], pushes: [{ branch: 'try', sha: sha('7'), at: at(12), state: 'no_cxt' }, { branch: 'try', sha: sha('6'), at: at(10), state: 'no_cxt' }] });
    return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
      createElement(AnchoredView, { repo, selection, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
  };
  const html = show();
  const row = (letter: string) => html.match(new RegExp(`<li><div class="anchor-commit-row[^>]*>(?:(?!</li>).)*data-commit="${letter}{40}".*?</li>`, 's'))?.[0] ?? '';
  const squash = row('f');
  assert.match(squash, /<span class="anchor-commit-subject">Parser \(#8\)<\/span>.*?<span class="ds-cg-rel" data-merge="squash"><svg class="ds-cg-glyph"[^>]*>.*?<\/svg>Squash-merged #8 · 2 commits</s);
  assert.match(squash, /<g data-node="squash"><circle class="ds-cg-node ds-cg-sum"[^>]*><\/circle><text class="ds-cg-count"[^>]*>2<\/text>/, 'a large node with the number of commits');
  assert.match(squash, /<path class="ds-cg-arrow"/, 'and an arrowhead where the branch ends at it');
  assert.match(squash, /<path class="ds-cg-line"[^>]* d="M [^"]+" data-merged="true"><\/path>/, 'the branch leaves the squash commit on a solid line');
  assert.doesNotMatch(squash, /data-joined/);
  assert.doesNotMatch(row('c'), /ds-cg-link|ds-cg-pick/, 'the branch\'s lane is solid down from where it was merged');
  assert.match(row('c'), /<div class="anchor-commit-row part"[^>]*>.*?<span data-part-of="8">part of #8<\/span>/s, 'a commit of the branch says what it became a part of');
  // The earlier version is one line under the copy, with a link in none of its words; its commit has no row until then.
  assert.equal(row('1'), '');
  assert.match(row('3'), /<details class="anchor-old-branch"[^>]*><summary data-fold="3{40}"><svg.*?<\/svg><span class="anchor-old-says"><span class="ds-vh">Topic work: <\/span><span>Branch before the rebase ·<\/span> <span>1 commit<\/span><\/span><\/summary><\/details>/s);
  assert.match(row('3'), /<g data-old-line="starts"><path class="ds-cg-line ds-cg-old ds-cg-link"/, 'a thin dashed line leads to it from the copy');
  assert.doesNotMatch(row('3'), /data-joined/);
  assert.match(html, /anchor-commits-title" class="ds-lbl">Commits <span class="ds-count">9<\/span><span class="anchor-old-count"> · 1 before a rebase · 1 before a force-push<\/span>/, 'both are counted, each by what left it');
  // Asked for, it is unfolded and says what it was rebased as, with a link beside the row's own link.
  const unfolded = show({ kind: 'commit', sha: sha('1') });
  const earlier = unfolded.match(/<li><div class="anchor-commit-row on old"[^>]*>(?:(?!<\/li>).)*data-commit="1{40}".*?<\/li>/s)?.[0] ?? '';
  assert.match(earlier, /<\/a><p class="anchor-commit-rel"><span class="ds-cg-newer anchor-relation" data-relation="rebased"><svg.*?<\/svg><span>Rebased as<\/span> <span><a [^>]*commit=3{40}"[^>]*><code>3{10}<\/code><\/a><\/span><\/span><\/p><\/div><\/li>/s);
  assert.match(unfolded, /<p class="anchor-old-start"[^>]*><svg.*?<\/svg><span>Started from <a [^>]*commit=a{40}"[^>]*><code>a{10}<\/code><\/a><\/span><\/p>/s, 'and where its branch started');
  assert.match(unfolded, /<g data-old-line="ends"><path class="ds-cg-line ds-cg-old"/, 'its line goes on down to that commit');
  assert.match(row('9'), /data-relation="picked-as"><span>Cherry-picked as<\/span> <span><a [^>]*><code>4{10}<\/code><\/a>/);
  assert.match(row('4'), /data-relation="picked-from"><span>Cherry-picked from<\/span> <span><a [^>]*><code>9{10}<\/code><\/a>/);
  assert.match(row('a'), /<circle class="ds-cg-node" cx="[^"]+" cy="25" r="[^"]+"><\/circle>/, 'a commit with one parent keeps the plain dot');
  assert.equal(row('6'), '');
  assert.match(row('7'), /<span>Branch before the force-push ·<\/span> <span>1 commit<\/span><\/span><\/summary>/, 'what a force-push replaced is folded under what came after it');
  assert.match(show({ kind: 'commit', sha: sha('6') }), /data-relation="replaced"><svg.*?<\/svg><span>Newer version:<\/span> <span><a [^>]*><code>7{10}<\/code><\/a>/s);
  assert.match(row('7'), /<g data-node="closed">.*?<span class="ds-cg-rel" data-pull="closed"><svg class="ds-cg-glyph".*?<\/svg>#10 closed, not merged</s, 'a line that ends unmerged says why');
  assert.doesNotMatch(row('c'), /data-pull/, 'a merged pull request is said at the commit it became');
  assert.match(row('4'), /<path class="ds-cg-line ds-cg-pick"[^>]* data-joined="true"/, 'the way to what was picked is dotted');
  // Opened, the copy names what it was.
  assert.match(show({ kind: 'commit', sha: sha('3') }), /data-relation="earlier"><span>Before the rebase:<\/span> <span><a [^>]*><code>1{10}<\/code><\/a><\/span><\/span><\/p>/);
  assert.match(show({ kind: 'commit', sha: sha('f') }), /<p class="anchor-meta-row">(?:(?!<\/p>).)*<span class="ds-cg-rel" data-merge="squash"><svg.*?<\/svg>Squash-merged #8 · 2 commits<\/span>/s);
  assert.match(earlier, /<line [^>]*y2="100%"/, 'the lanes go on down the whole row, however tall its text makes it');
  assert.doesNotMatch(html, /anchor-lanes"[^>]* height=/, 'no height is fixed: a row takes what its text needs');
  // In Korean too.
  assert.equal(translate('ko', 'anchored.mergedRebase', { number: 40, count: 5 }), ko.anchored.mergedRebase.replace('{number}', '40').replace('{count}', '5'));
}

// What explains a commit is said where it is: a session before a rebase or a force-push, also below the merge the commit
// went into. Nobody is told then that no session explains it.
{
  const copy = (letter: string, minute: number, parents: string[], copies: string[] = []): RemoteCommit =>
    ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(minute), committed_at: at(minute), subject: `Change ${letter}`, ...(copies.length ? { copies: copies.map(sha) } : {}) });
  const made = (id: string, letter: string): AnchoredSessionSummary => ({ ...summaries[1], session_id: id, sub: false, parent: undefined, spawned_in: undefined, uncommitted: undefined, segments: 1,
    commits: [{ sha: sha(letter), segment_no: 1, rule: 'printed-number', subject: `Change ${letter}` }] });
  const show = (page: RemoteGitView, letter: string, pushes: PushOrigin[] = []) => {
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
    client.setQueryData(['remote-git', repo.id], { pageParams: [''], pages: [page] });
    client.setQueryData(['me'], { id: 'alice-id', username: 'alice' });
    client.setQueryData(['anchored-sessions', repo.id], [made('early', '1')]);
    client.setQueryData(['push-origins', repo.id], { collectors: [], pushes });
    for (const none of ['reported-worktrees', 'anchored-notes', 'branch-lifetimes']) client.setQueryData([none, repo.id], []);
    const html = renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
      createElement(AnchoredView, { repo, selection: { kind: 'commit', sha: sha(letter) }, href: (target?: AnchoredSelection) => anchoredPath(repository, target) }))));
    return { html, pane: html.slice(html.indexOf('<article')) };
  };
  const NOTE = /No agent session explains this\. A note says why/;
  // topic: 1 on a, rebased onto b as 2, and squash-merged as s.
  const topic = [copy('2', 4, ['b'], ['1']), copy('b', 3, ['a']), copy('1', 2, ['a'], ['2']), copy('a', 1, [])];
  const rebased: RemoteGitView = { default_branch: 'main', synced_at: at(58), branches: [{ name: 'main', sha: sha('b') }, { name: 'topic', sha: sha('2') }], pulls: [], commits: topic };
  const kept = show(rebased, '2');
  assert.match(kept.html, / · 1 before a rebase</);
  assert.match(kept.pane, /This commit has no session of its own\. The sessions are on the commits it replaced, below\..*<h3 class="ds-h3">Before the rebase<\/h3>/s);
  assert.doesNotMatch(kept.pane, NOTE);
  assert.match(show(rebased, 'b').pane, NOTE, 'a commit nothing explains is offered one');
  const merged = show({ ...rebased, branches: [{ name: 'main', sha: sha('5') }], commits: [copy('5', 5, ['b']), ...topic],
    pulls: [{ number: 8, title: 'Topic', state: 'merged', head_ref: 'topic', head_sha: sha('2'), base_ref: 'main', merge_sha: sha('5'), commits: [sha('2')], updated_at: at(57) }] }, '5');
  assert.match(merged.pane, /The sessions are on the commits that the merged ones replaced, below\..*Before the rebase/s);
  // Rebased from 1 to 2, then changed and pushed as 3: each old version is named by what left it.
  const twice = show({ ...rebased, branches: [{ name: 'main', sha: sha('b') }, { name: 'topic', sha: sha('3') }],
    commits: [copy('3', 5, ['b'], ['1', '2']), copy('2', 4, ['b'], ['1', '3']), copy('b', 3, ['a']), copy('1', 2, ['a'], ['2', '3']), copy('a', 1, [])] }, '3');
  assert.match(twice.pane, /<span>Before the rebase:<\/span> <span><a [^>]*><code>1{10}<\/code><\/a><\/span><\/span>.*?<span>Before the force-push:<\/span> <span><a [^>]*><code>2{10}<\/code><\/a><\/span><\/span>/s);
  // The same commit changed and pushed over the old one: no rebase is spoken of, in the list or beside it.
  const pushed = show({ ...rebased, branches: [{ name: 'main', sha: sha('a') }, { name: 'topic', sha: sha('2') }], commits: [copy('2', 4, ['a']), copy('1', 2, ['a']), copy('a', 1, [])] }, '2',
    [{ branch: 'topic', sha: sha('2'), at: at(4), state: 'no_cxt' }, { branch: 'topic', sha: sha('1'), at: at(2), state: 'no_cxt' }]);
  assert.match(pushed.html, / · 1 before a force-push</);
  assert.match(pushed.html, /1 session before the force-push/);
  assert.match(pushed.pane, /<h3 class="ds-h3">Before the force-push<\/h3>/);
  assert.doesNotMatch(pushed.html, /rebase/i);
  // The server tells the two apart as copies: that is a newer version too, and no rebase.
  const told = show({ ...rebased, branches: [{ name: 'main', sha: sha('a') }, { name: 'topic', sha: sha('2') }], commits: [copy('2', 4, ['a'], ['1']), copy('1', 2, ['a'], ['2']), copy('a', 1, [])] }, '1');
  assert.match(told.html, / · 1 before a force-push</);
  assert.match(told.pane, /data-relation="replaced"><svg.*?<\/svg><span>Newer version:<\/span>/);
  assert.doesNotMatch(told.html, /rebase/i);
}
