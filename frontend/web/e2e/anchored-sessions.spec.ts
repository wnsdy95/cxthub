import { expect, test, type Locator, type Page } from '@playwright/test';
import { changeLanguage, capturePageErrors, installApiFixture, type ApiRequest } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';

const origin = 'http://127.0.0.1:4174';
const sha = (letter: string) => letter.repeat(40);
const doc = `sha256:${'2'.repeat(64)}`;
const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;
const hash = `sha256:${'0'.repeat(64)}`;

const summaries = [
  { provider: 'claude', session_id: 'parent-session', sub: false, revision: 2, body_hash: hash, records: 6, commands: 3, segments: 2, machine: 'laptop',
    started_at: at(0), ended_at: at(50), content: true, updated_at: at(55),
    commits: [
      { sha: sha('a'), segment_no: 1, rule: 'printed-number', subject: 'Add the parser', created_at: at(10) },
      { sha: sha('b'), segment_no: 2, rule: 'same-folder-and-time', subject: 'Fix the parser', created_at: at(20) },
      { sha: sha('c'), segment_no: 2, rule: 'same-folder-and-time', subject: 'Fix the parser tests', created_at: at(21) },
    ],
    uncommitted: { commands: 1, started_at: at(40), ended_at: at(50), unplaced: false, places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' }] } },
  // Spawned by the Agent call of segment 2, which the server names because the reader may read the parent there.
  { provider: 'claude', session_id: 'child-session', sub: true, parent: 'parent-session', revision: 1, body_hash: hash, records: 3, commands: 0, segments: 0,
    machine: 'laptop', started_at: at(15), content: true, commits: [], spawned_in: { segment_no: 2, rule: 'tool-call', call_id: 'toolu_1' }, updated_at: at(55),
    uncommitted: { commands: 0, unplaced: true, places: [] } },
];
const lexerPrompt = 'Read lexer.go and report what it misses.';
const childSession = {
  repo_id: 'repo', provider: 'claude', session_id: 'child-session', uploader: 'member', revision: 1, body_hash: hash, created_at: at(55), updated_at: at(55),
  body: { rule_version: 1, sub: true, parent: 'parent-session', spawn: { at_record: 'm4', at_ordinal: 3, rule: 'tool-call', call_id: 'toolu_1' }, scope: 'working-folder',
    machine: 'laptop', started_at: at(15), records: 3, commands: 0, copied_records: 0, segments: [],
    uncommitted: { first: 'c1', last: 'c3', first_ordinal: 0, last_ordinal: 2, commands: 0, events: 3, unplaced: true, places: [] }, content: { doc, events: 3 } },
};
// The sub-session as a CLI that predates the record marks uploaded it: the parent's request is a plain user message.
const childEvents = [
  { kind: 'message', role: 'user', seq: 0, event_index: 0, blocks: [{ type: 'text', text: lexerPrompt }] },
  { kind: 'message', role: 'assistant', seq: 1, event_index: 1, blocks: [{ type: 'text', text: 'The lexer drops tabs.' }] },
  { kind: 'tool_call', role: 'assistant', tool_name: 'unknown:SubagentHandback', provider_tool_name: 'SubagentHandback', call_id: 'toolu_9', seq: 2, event_index: 2,
    input: { message: 'Tabs are not read as whitespace.' } },
];
// Event 22 is the agent's work before its answer 23, a Read call that the page defers as the server does; event 24 is
// the Agent call, which the server sends in full.
const readCall = { kind: 'tool_call', role: 'assistant', tool_name: 'Read', provider_tool_name: 'Read', call_id: 'toolu_r', input: { file_path: 'parser.go' }, seq: 22, event_index: 22 };
const agentCall = { kind: 'tool_call', role: 'assistant', tool_name: 'unknown:Agent', provider_tool_name: 'Agent', call_id: 'toolu_1', seq: 24, event_index: 24,
  input: { description: 'Check the lexer', subagent_type: 'general-purpose', prompt: lexerPrompt } };
function parentEvent(index: number) {
  if (index === 22) return { kind: 'tool_call', tool_name: 'Read', seq: 22, event_index: 22, deferred: true, event_bytes: 120 };
  if (index === 24) return agentCall;
  return { kind: 'message', role: index % 2 ? 'assistant' : 'user', seq: index, event_index: index, blocks: [{ type: 'text', text: `conversation ${index}` }] };
}
const segments = [
  { first: 'm1', last: 'm2', first_ordinal: 0, last_ordinal: 1, commands: 1, events: 20, closes_turn: false, commits: [{ sha: sha('a'), rule: 'printed-number', subject: 'Add the parser' }] },
  { first: 'm3', last: 'm4', first_ordinal: 2, last_ordinal: 3, commands: 1, first_event: 20, events: 5, closes_turn: true,
    commits: [{ sha: sha('b'), rule: 'same-folder-and-time', subject: 'Fix the parser' }, { sha: sha('c'), rule: 'same-folder-and-time', subject: 'Fix the parser tests' }] },
];
const session = {
  repo_id: 'repo', provider: 'claude', session_id: 'parent-session', uploader: 'member', revision: 2, body_hash: hash, created_at: at(55), updated_at: at(55),
  body: { rule_version: 1, sub: false, scope: 'working-folder', machine: 'laptop', started_at: at(0), ended_at: at(50), records: 6, commands: 3, copied_records: 0, segments,
    uncommitted: { first: 'm5', last: 'm6', first_ordinal: 4, last_ordinal: 5, commands: 1, first_event: 25, events: 20, unplaced: false, places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' }] },
    content: { doc, events: 45 } },
};
const lifetimes = [
  { repo_id: 'repo', ledger_id: 'a'.repeat(32), name: 'feature', opened_at: at(1), opened_by: { kind: 'registered', account: 'member' }, closed_at: at(5), closed_by: { kind: 'hosting-push' }, linked: [] },
  { repo_id: 'repo', ledger_id: 'b'.repeat(32), name: 'feature', opened_at: at(30), opened_by: { kind: 'registered', account: 'member' }, linked: [] },
];

// What the server read from the provider: main z - a - e (merge of pull request 7: b, c), and d on a branch no session worked on.
const remoteCommit = (letter: string, minute: number, subject: string, ...parents: string[]) =>
  ({ sha: sha(letter), parents: parents.map(sha), author_name: 'Dev', authored_at: at(minute), committed_at: at(minute), subject });
const remotePages: Record<string, unknown> = {
  '': { default_branch: 'main', synced_at: at(58), next: 'older',
    branches: [{ name: 'main', sha: sha('e') }, { name: 'feature', sha: sha('c') }, { name: 'quiet', sha: sha('d') }],
    pulls: [{ number: 7, title: 'Fix the parser', state: 'merged', head_ref: 'feature', head_sha: sha('c'), base_ref: 'main', merge_sha: sha('e'), commits: [sha('b'), sha('c')], updated_at: at(57) }],
    commits: [remoteCommit('a', 10, 'Add the parser', '0'), remoteCommit('b', 20, 'Fix the parser', 'a'), remoteCommit('c', 21, 'Fix the parser tests', 'b'),
      remoteCommit('d', 30, 'Quiet change', 'a'), remoteCommit('e', 40, 'Merge pull request', 'a', 'c')] },
  older: { commits: [remoteCommit('0', 1, 'Start the project')] },
};
const reportedWorktrees = [
  { machine: 'laptop', name: 'app', branch: 'feature', removed: false, first_seen_at: at(0), last_seen_at: at(55) },
  { machine: 'laptop', name: 'scratch', removed: true, first_seen_at: at(0), last_seen_at: at(5) },
];

function fixture(role: string, reads: string[], withRemote = false) {
  return ({ method, pathname, searchParams }: { method: string; pathname: string; searchParams: URLSearchParams }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { body: { id: 'member', username: 'alice', locale: 'en' } };
    if (pathname === '/api/v1/repositories') return { body: [{ id: 'repository', name: 'app', slug: 'app', owner_username: 'alice', visibility: 'private', effective_role: role }] };
    if (pathname === '/api/v1/repositories/repository/members') return { body: [{ repository_id: 'repository', user_id: 'member', role }] };
    if (pathname === '/api/v1/repositories/repository/invites') return { body: [] };
    if (pathname === '/api/v1/repos') return { body: [{ id: 'repo', default_branch: 'main', remote_url: 'https://example.test/alice/app' }] };
    const resource = decodeURIComponent(pathname).match(/^\/api\/v1\/repos\/repo\/(.+)$/)?.[1];
    if (!resource) return undefined;
    if (resource.startsWith('settings/') || resource === 'secrets') return { body: null };
    if (['branch-lifetimes', 'worktrees', 'remote-git'].includes(resource) || resource.startsWith('anchored-')) reads.push(resource);
    if (resource === 'worktrees') return { body: withRemote ? reportedWorktrees : [] };
    if (resource === 'anchored-notes') return { body: [] };
    if (resource === 'anchored-search') {
      return { body: searchParams.get('q') === 'parser' ? { truncated: false, hits: [
        { kind: 'pull', title: 'Fix the parser', pull: 7, branch: 'feature' },
        { kind: 'commit', title: 'Add the parser', commit: sha('a'), at: at(10) },
        { kind: 'segment', title: 'assistant', snippet: 'Fixed the parser.', provider: 'claude', session_id: 'parent-session', segment_no: 2, event: 21 },
      ] } : searchParams.get('q') === 'parser fixing' ? { truncated: false, match: 'message', words: ['parser', 'fix'], hits: [
        { kind: 'segment', title: 'assistant', snippet: 'Fixed the parser.', provider: 'claude', session_id: 'parent-session', segment_no: 2, event: 21 },
      ] } : { truncated: false, hits: [] } };
    }
    if (resource === 'remote-git') return { body: withRemote ? remotePages[searchParams.get('before') ?? ''] : { commits: [] } };
    if (resource === 'anchored-sessions/claude/parent-session/calls') return { body: [] };
    if (resource === 'anchored-sessions') return { body: summaries };
    if (resource === 'branch-lifetimes') return { body: lifetimes };
    if (resource === 'anchored-sessions/claude/parent-session') return { body: session };
    if (resource === `anchored-commits/${sha('b')}/summaries`) {
      return { body: [{ repo_id: 'repo', provider: 'claude', session_id: 'parent-session', commit: sha('b'), body_hash: hash,
        body: { summary: 'Fixed the parser edge case.', key_facts: ['The parser reads TOML.'], open_tasks: [] }, created_at: at(21), updated_at: at(21), segment_no: 2, uploader: 'member' }] };
    }
    if (/^anchored-commits\/[0-9a-f]{40}\/summaries$/.test(resource)) return { body: [] };
    if (resource === `anchored-commits/${sha('b')}`) return { body: [{ provider: 'claude', session_id: 'parent-session', segment_no: 2, rule: 'same-folder-and-time', segment: segments[1] }] };
    if (resource === `anchored-commits/${sha('c')}`) return { body: [{ provider: 'claude', session_id: 'parent-session', segment_no: 2, rule: 'same-folder-and-time', segment: segments[1] }] };
    // A session's conversation is read by the session, never by its document's hash.
    if (resource === 'anchored-sessions/claude/parent-session/events' && !searchParams.has('view') && searchParams.get('limit') === '20') {
      const offset = Number(searchParams.get('offset'));
      const end = Math.min(45, offset + 20);
      return { body: { offset, next: end === 45 ? -1 : end, events: Array.from({ length: end - offset }, (_, index) => parentEvent(offset + index)) } };
    }
    // The deferred Read call, read in full when it is opened.
    if (resource === 'anchored-sessions/claude/parent-session/events' && searchParams.get('view') === 'raw' && searchParams.get('offset') === '22') {
      return { body: { offset: 22, next: 23, events: [readCall] } };
    }
    if (resource === 'anchored-sessions/claude/child-session') return { body: childSession };
    if (resource === 'anchored-sessions/claude/child-session/calls') return { body: [] };
    if (resource === 'anchored-sessions/claude/child-session/events' && !searchParams.has('view') && searchParams.get('offset') === '0') {
      return { body: { offset: 0, next: -1, events: childEvents } };
    }
    return undefined;
  };
}

test('the sessions tab shows a member their sessions by commit, branch and worktree, and opens one cut at its commits', async ({ page }) => {
  const errors = capturePageErrors(page);
  const reads: string[] = [];
  const unexpected = await installApiFixture(page, fixture('member', reads));
  const url = (search: string) => new URL(`/alice/app${search}`, origin).href;

  await page.goto('/alice/app?tab=members');
  await page.getByRole('navigation', { name: 'Repository' }).getByRole('link', { name: 'Sessions', exact: true }).click();
  await expect(page).toHaveURL(url('?tab=sessions'));
  await expect(page.locator('.app-tabs [aria-current="page"]')).toHaveText('Sessions');
  await expect(page.locator('.anchor-commit .anchor-commit-subject')).toHaveText(['Fix the parser tests', 'Fix the parser', 'Add the parser']);
  const nav = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' });
  await expect(nav.getByRole('link', { name: /^app/ })).toBeVisible();
  await expect(nav.getByRole('link', { name: /^feature/ })).toContainText('1 earlier branch');
  // A spawned session sits under its parent; one with no place says so instead of guessing one.
  await nav.getByRole('link', { name: /^All sessions/ }).click();
  await page.getByText('1 sub-session', { exact: true }).click();
  await expect(page.getByText('location unknown')).toBeVisible();
  await page.goBack();

  // A commit shows the segment that ends at it; pointing at the segment marks every commit that shares it.
  await page.locator(`[data-commit="${sha('b')}"]`).click();
  await expect(page).toHaveURL(url(`?tab=sessions&commit=${sha('b')}`));
  const pane = page.getByRole('region', { name: 'Selected item' });
  const card = page.locator('[data-segment="claude:parent-session#2"]');
  await expect(card).toContainText('Segment 2 of 2');
  await expect(card).toContainText('1 command');
  await pane.getByText('About this segment', { exact: true }).click();
  await expect(pane).toContainText('linked by the same folder and time');
  await expect(pane).toContainText('Sub-sessions spawned in this segment:');
  await expect(page.locator('.anchor-commit.hl')).toHaveCount(0);
  await card.hover();
  await expect(page.locator('.anchor-commit.hl .anchor-commit-subject')).toHaveText(['Fix the parser tests', 'Fix the parser']);
  // The summary written at the commit sits with its segment, closed until asked for.
  await expect(pane.getByText('The parser reads TOML.')).toBeHidden();
  await pane.getByText('Summary at this commit').click();
  await expect(pane.getByText('Fixed the parser edge case.')).toBeVisible();
  await expect(pane.getByText('The parser reads TOML.')).toBeVisible();

  // The session opens at that segment; the earlier part is one click away.
  // What the conversation shows here is what the whole session opens with.
  const here = pane.getByRole('group', { name: 'What the conversation shows' });
  await here.getByRole('radio', { name: 'Prompts only' }).check();
  await expect(pane.getByRole('link', { name: /^Open the whole session/ })).toHaveAttribute('href', '/alice/app?tab=sessions&session=claude%3Aparent-session&segment=2&view=prompts');
  await here.getByRole('radio', { name: 'Conversation only' }).check();
  await pane.getByRole('link', { name: /^Open the whole session/ }).click();
  await expect(page).toHaveURL(url('?tab=sessions&session=claude%3Aparent-session&segment=2'));
  const conversation = page.getByRole('region', { name: 'Conversation' });
  // Each part begins with a heading a screen reader moves between.
  await expect(conversation.locator('h4.anchor-divider')).toHaveText([/^Segment 2/, 'After the last commit']);
  await expect(conversation.getByText('conversation 20', { exact: true })).toBeVisible();
  await expect(conversation.getByText('conversation 19', { exact: true })).toHaveCount(0);
  // Only what was said shows; the work before an answer opens from the button above it. What the agent asked a
  // sub-agent is said too: it shows without a click, with its own look.
  const shows = conversation.getByRole('group', { name: 'What the conversation shows' });
  await expect(shows.getByRole('radio', { name: 'Conversation only' })).toBeChecked();
  await expect(conversation.getByText('conversation 23', { exact: true })).toBeVisible();
  const delegate = conversation.locator('.msg.agent[data-agent-exchange="delegate"]');
  await expect(delegate).toContainText('Asked a sub-agent');
  await expect(delegate).toContainText('Check the lexer');
  await expect(delegate.getByText(lexerPrompt)).toBeVisible();
  await expect(conversation.locator('[data-event-index="20"] > .msg.user')).toHaveCount(1);
  await expect(conversation.locator('[data-event-index="24"] > .msg.user')).toHaveCount(0);
  const readRow = conversation.getByText('Expand — Read (120 B)');
  await expect(readRow).toHaveCount(0);
  const work = conversation.getByRole('button', { name: 'Show the work before this answer (1 step)', exact: true });
  await work.click();
  // The Read call came deferred, as the server sends work; it is read in full when it is opened.
  await expect(readRow).toBeVisible();
  await readRow.click();
  await expect(conversation.getByText('(parser.go)')).toBeVisible();
  await expect(work).toHaveAttribute('aria-expanded', 'true');
  await work.click();
  await expect(work).toHaveAttribute('aria-expanded', 'false');
  await expect(conversation.getByText('(parser.go)')).toHaveCount(0);
  // Only the prompts: the button under a prompt opens its turn. The part after
  // the last commit begins with the answer that followed the Agent call.
  await shows.getByRole('radio', { name: 'Prompts only' }).check();
  await expect(conversation.getByText('conversation 21', { exact: true })).toHaveCount(0);
  await expect(delegate).toHaveCount(0);
  await expect(conversation.getByRole('button', { name: '1 event of the turn above', exact: true })).toBeVisible();
  await expect(conversation.getByRole('button', { name: /before the first prompt/ })).toHaveCount(0);
  await conversation.getByRole('button', { name: 'Show this turn (4 events)', exact: true }).click();
  await expect(conversation.getByText('conversation 21', { exact: true })).toBeVisible();
  await expect(readRow).toBeVisible();
  await expect(delegate).toBeVisible();
  // Everything: every event as it was recorded, with no button in between, the exchange in its place.
  await shows.getByRole('radio', { name: 'Everything' }).check();
  await expect(readRow).toBeVisible();
  await expect(conversation.getByRole('button', { name: /detail/ })).toHaveCount(0);
  const order = await conversation.locator('[data-event-index]').evaluateAll(rows => rows.map(row => row.getAttribute('data-event-index')));
  expect(order.slice(0, 6)).toEqual(['20', '21', '22', '23', '24', '25']);
  await expect(conversation.locator('[data-event-index="24"] > .msg.agent')).toContainText('Check the lexer');
  await shows.getByRole('radio', { name: 'Conversation only' }).check();
  // The Agent call leads to the sub-session it spawned. Nobody typed there: it opens with the parent's request, and
  // its report to the parent is said, not folded.
  await delegate.getByRole('link', { name: 'Open the sub-session' }).click();
  await expect(page).toHaveURL(url('?tab=sessions&session=claude%3Achild-session'));
  const request = conversation.locator('.msg.agent[data-agent-label="requestFromParent"]');
  await expect(request).toContainText('Request from the parent agent');
  await expect(request.getByText(lexerPrompt)).toBeVisible();
  await expect(conversation.locator('.msg.user')).toHaveCount(0);
  await expect(conversation.locator('.msg.agent[data-agent-label="reportOut"]')).toContainText('Tabs are not read as whitespace.');
  await expect(request.getByRole('link', { name: 'Open the parent session' })).toHaveAttribute('href', '/alice/app?tab=sessions&session=claude%3Aparent-session&segment=2');
  await page.goBack();
  await expect(page).toHaveURL(url('?tab=sessions&session=claude%3Aparent-session&segment=2'));
  await conversation.getByRole('link', { name: 'Show from the beginning' }).click();
  await expect(page).toHaveURL(url('?tab=sessions&session=claude%3Aparent-session'));
  await expect(conversation.getByText('conversation 0', { exact: true })).toBeVisible();
  // The rest is read as the end of what is shown scrolls into view.
  for (const last of [39, 44]) {
    await conversation.getByText(`conversation ${last - (last === 39 ? 20 : 5)}`, { exact: true }).scrollIntoViewIfNeeded();
    await page.mouse.wheel(0, 20000);
    await expect(conversation.getByText(`conversation ${last}`, { exact: true })).toBeAttached();
  }
  await expect(conversation.locator('h4.anchor-divider')).toHaveText([/^Segment 1/, /^Segment 2/, 'After the last commit']);
  await expect(conversation.getByRole('button', { name: 'Load more' })).toHaveCount(0);

  // Back and Forward walk the selections; a reload keeps one.
  await page.goBack();
  await expect(page).toHaveURL(url('?tab=sessions&session=claude%3Aparent-session&segment=2'));
  await page.goBack();
  await expect(page).toHaveURL(url(`?tab=sessions&commit=${sha('b')}`));
  await page.reload();
  await expect(page.locator('.anchor-commit.on .anchor-commit-subject')).toHaveText('Fix the parser');

  // A reused branch name is split into the name as it is now and its earlier use.
  await nav.getByRole('link', { name: /^feature/ }).click();
  await expect(page).toHaveURL(url('?tab=sessions&branch=feature'));
  await expect(page.locator('.anchor-use h3')).toHaveText([/^Current/, /^Earlier branch of this name/]);
  await expect(page.locator('.anchor-use').first()).toContainText('After the last commit · 1 command');
  await expect(page.locator('.anchor-use').nth(1)).toContainText('No session');
  await nav.getByRole('link', { name: /^app/ }).click();
  await expect(page).toHaveURL(url('?tab=sessions&worktree=app&machine=laptop'));
  await expect(page.getByRole('region', { name: 'Selected item' })).toContainText('Uncommitted conversations worked in this worktree.');

  // The member's own work before a push stands in one list, in place of the graph.
  await nav.getByRole('link', { name: /^On Hold/ }).click();
  await expect(page).toHaveURL(url('?tab=sessions&show=held'));
  const held = page.getByRole('region', { name: 'On Hold' });
  await expect(held).toContainText('Only you see this list.');
  // A server that does not say what is open: both parts wait, on the one card of the session they descend from, and
  // the list says only that they are not pushed yet.
  await expect(held).toContainText('Your work that is not pushed yet.');
  await expect(held.locator('.anchor-held-items h3')).toHaveText([/^Not committed yet/]);
  await expect(held.locator('.anchor-card')).toHaveCount(1);
  await expect(held.locator('[data-held-part]')).toHaveCount(2);
  await expect(held.locator('[data-held-part]').first()).toContainText('After the last commit · 1 command');
  await expect(page.locator('.anchor-commits')).toHaveCount(0);
  await held.getByRole('link', { name: 'After the last commit', exact: true }).click();
  await expect(page).toHaveURL(url('?tab=sessions&session=claude%3Aparent-session&segment=rest'));

  // A search lists what the query was found in; each hit says what it is and leads to it.
  const box = page.getByRole('searchbox', { name: 'Search' });
  await box.fill('parser');
  await box.press('Enter');
  await expect(page).toHaveURL(url('?tab=sessions&q=parser'));
  const results = page.getByRole('region', { name: 'Found for "parser"' });
  await expect(results.locator('[data-hit] > .ds-b')).toHaveText(['PR', 'Commit', 'Segment']);
  await expect(results).toContainText('Fixed the parser.');
  await expect(results).not.toContainText('No exact match.');
  await page.reload();
  await expect(box).toHaveValue('parser');
  // A conversation hit leads to its message, read as far as it and brought into view.
  await results.getByRole('link', { name: /Fix the parser tests · Segment 2/ }).click();
  await expect(page).toHaveURL(url('?tab=sessions&session=claude%3Aparent-session&segment=2&event=21'));
  await expect(page.locator('[data-event-index="21"].target')).toBeInViewport();
  // Another link into the same part, as the next hit, is brought into view as well.
  await expect(page.locator('[data-event-index="39"]')).not.toBeInViewport();
  await page.evaluate(() => {
    history.pushState(null, '', `${location.pathname}?tab=sessions&session=claude%3Aparent-session&segment=2&event=39`);
    dispatchEvent(new PopStateEvent('popstate'));
  });
  await expect(page.locator('[data-event-index="39"].target')).toBeInViewport();
  await page.goBack();
  await page.goBack();
  await box.fill('nothing like it');
  await box.press('Enter');
  await expect(page.getByText('Nothing was found.')).toBeVisible();
  // What nothing has as a phrase is found by its words: the results say so, and mark each of them.
  await box.fill('parser fixing');
  await box.press('Enter');
  const loose = page.getByRole('region', { name: 'Found for "parser fixing"' });
  await expect(loose).toContainText('No exact match. Found by separate words.');
  await expect(loose.locator('mark')).toHaveText(['Fix', 'parser']);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

// What whoever may view the repository is given: another account's session as far as it is pushed, with its uploader's handle.
const pushedOnly = [{ ...summaries[0], session_id: 'their-session', uploader: 'other-account', uploader_name: 'bob', shared: true, machine: undefined, segments: 1,
  commits: [{ ...summaries[0].commits[0], on_remote: true }], uncommitted: undefined }];

// Opening a commit reads the session behind it: its conversation is on the commit's page.
const theirSession = ({ method, pathname }: { method: string; pathname: string }) => {
  if (method !== 'GET') return undefined;
  if (pathname === '/api/v1/repos/repo/anchored-sessions/claude/their-session') return { body: { ...session, session_id: 'their-session', uploader: 'other-account' } };
  if (pathname === '/api/v1/repos/repo/anchored-sessions/claude/their-session/events') return { body: { offset: 0, next: -1, events: [said(0, 'user', 'Write the parser, please.')] } };
  if (pathname === `/api/v1/repos/repo/anchored-commits/${sha('a')}`) {
    return { body: [{ provider: 'claude', session_id: 'their-session', segment_no: 1, rule: 'printed-number', segment: segments[0] }] };
  }
  return undefined;
};

// A session as an older server sends it and an older CLI uploaded it: agent calls deferred, reports and notices as
// plain user text, no spawn call named. Each exchange is still told apart from the person's words, read once each.
const leadSummaries = [
  { provider: 'claude', session_id: 'lead-session', sub: false, revision: 1, body_hash: hash, records: 12, commands: 2, segments: 0, machine: 'laptop',
    started_at: at(0), ended_at: at(30), content: true, commits: [], updated_at: at(55),
    uncommitted: { commands: 2, started_at: at(0), ended_at: at(30), unplaced: false, places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' }] } },
  { provider: 'claude', session_id: 'lead-child', sub: true, parent: 'lead-session', revision: 1, body_hash: hash, records: 3, commands: 0, segments: 0,
    machine: 'laptop', started_at: at(2), content: false, commits: [], spawned_in: { uncommitted: true, rule: 'start-time' }, updated_at: at(55),
    uncommitted: { commands: 0, unplaced: true, places: [] } },
];
const leadSession = {
  repo_id: 'repo', provider: 'claude', session_id: 'lead-session', uploader: 'member', revision: 1, body_hash: hash, created_at: at(55), updated_at: at(55),
  body: { rule_version: 1, sub: false, scope: 'working-folder', machine: 'laptop', started_at: at(0), ended_at: at(30), records: 12, commands: 2, copied_records: 0, segments: [],
    uncommitted: { first: 'l1', last: 'l12', first_ordinal: 0, last_ordinal: 11, commands: 2, events: 12, unplaced: false,
      places: [{ worktree: 'app', branch: 'feature', rule: 'recorded-by-tool' }] }, content: { doc, events: 12 } },
};
const said = (index: number, role: string, text: string) => ({ kind: 'message', role, seq: index, event_index: index, blocks: [{ type: 'text', text }] });
const notification = (use: string, summary: string, result?: string) =>
  `<task-notification>\n<task-id>t${use}</task-id>\n<tool-use-id>${use}</tool-use-id>\n<status>completed</status>\n<summary>${summary}</summary>\n${result === undefined ? '' : `<result>${result}</result>\n`}</task-notification>`;
const pastedLog = `Here is the whole build log:\n${'ok  \tparser\t0.1s\n'.repeat(40)}`;
const leadEvents = [
  said(0, 'user', 'Look at the lexer with a sub-agent.'),
  { kind: 'tool_call', tool_name: 'unknown:Agent', seq: 1, event_index: 1, deferred: true, event_bytes: 400 },
  { kind: 'tool_result', seq: 2, event_index: 2, deferred: true, event_bytes: 300 },
  said(3, 'user', 'Another Claude session sent a message:\n<agent-message from="lead-child">\n[Subagent hand-back] The report follows:\n  Tabs are dropped by the lexer.'),
  said(4, 'user', notification('toolu_7', 'Agent "Check the lexer" finished')),
  { kind: 'message', role: 'user', seq: 5, event_index: 5, deferred: true, event_bytes: 300_000 },
  said(6, 'user', '[Request interrupted by user]'),
  said(7, 'assistant', 'The sub-agent says the lexer drops tabs.'),
  said(8, 'user', notification('toolu_b', 'Background command "go test ./..." completed (exit code 0)')),
  { kind: 'tool_call', tool_name: 'unknown:Workflow', provider_tool_name: 'Workflow', call_id: 'toolu_w', seq: 9, event_index: 9, input: { script: 'export default async () => ({ findings: ["tabs"] })' } },
  said(10, 'user', notification('toolu_w', 'Dynamic workflow "Review the lexer" completed', '{"findings":["tabs"]}')),
  said(11, 'assistant', 'Both say the same: tabs.'),
];
const leadReads = {
  1: { kind: 'tool_call', tool_name: 'unknown:Agent', provider_tool_name: 'Agent', call_id: 'toolu_7', seq: 1, event_index: 1,
    input: { description: 'Check the lexer', subagent_type: 'general-purpose', prompt: 'Find what the lexer misses.' } },
  // A result that holds the report itself, as other Claude Code versions write it.
  2: { kind: 'tool_result', call_id: 'toolu_7', seq: 2, event_index: 2, output: [{ type: 'text', text: 'The lexer drops tabs between tokens.\n\nagentId: lead-child' }] },
} as Record<number, unknown>;
const largeHead = `{"blocks":[{"text":${JSON.stringify(pastedLog).slice(0, 200)}`;

test('on a phone, a link to a message lands on it, the tab bar shows every tab, and the page has the name the lists give', async ({ page }) => {
  const errors = capturePageErrors(page);
  const reads: string[] = [];
  const unexpected = await installApiFixture(page, fixture('member', reads));
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/alice/app?tab=sessions&session=claude%3Aparent-session&segment=2&event=21');
  await expect(page.locator('[data-event-index="21"].target')).toBeInViewport();
  // The page is headed by the session's name in the lists: its newest commit.
  await expect(page.locator('.anchor-session-head h2')).toHaveText('Fix the parser tests');
  // The next hit in the part already open is brought into view, not the top of the content.
  await expect(page.locator('[data-event-index="39"]')).not.toBeInViewport();
  await page.evaluate(() => {
    history.pushState(null, '', `${location.pathname}?tab=sessions&session=claude%3Aparent-session&segment=2&event=39`);
    dispatchEvent(new PopStateEvent('popstate'));
  });
  await expect(page.locator('[data-event-index="39"].target')).toBeInViewport();
  // Tabs wrap instead of scrolling out of sight.
  const tabs = page.locator('nav.app-tabs a');
  for (let i = 0; i < await tabs.count(); i++) {
    const box = await tabs.nth(i).boundingBox();
    expect(box && box.x + box.width <= 390).toBe(true);
  }
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('an older document still tells each exchange between agents from the person\'s words, reading each once', async ({ page }) => {
  const errors = capturePageErrors(page);
  const base = fixture('member', []);
  const raw: string[] = [];
  const unexpected = await installApiFixture(page, request => {
    const resource = decodeURIComponent(request.pathname).match(/^\/api\/v1\/repos\/repo\/(.+)$/)?.[1];
    const { searchParams } = request;
    if (request.method !== 'GET') return base(request);
    if (resource === 'anchored-sessions') return { body: leadSummaries };
    if (resource === 'anchored-sessions/claude/lead-session') return { body: leadSession };
    if (resource === 'anchored-sessions/claude/lead-session/calls') return { body: [] };
    if (resource === 'anchored-sessions/claude/lead-session/events' && searchParams.get('view') === 'raw') {
      const offset = Number(searchParams.get('offset'));
      raw.push(`event ${offset}`);
      return leadReads[offset] ? { body: { offset, next: offset + 1, events: [leadReads[offset]] } } : undefined;
    }
    if (resource === 'anchored-sessions/claude/lead-session/events' && searchParams.get('offset') === '0') return { body: { offset: 0, next: -1, events: leadEvents } };
    if (resource === 'anchored-sessions/claude/lead-session/event-fragments' && searchParams.get('index') === '5' && searchParams.get('offset') === '0') {
      raw.push('fragment 5');
      return { body: { event_index: 5, byte_offset: 0, next: largeHead.length, total_bytes: 300_000, json_fragment: largeHead } };
    }
    return base(request);
  });
  await page.goto('/alice/app?tab=sessions&session=claude%3Alead-session');
  const conversation = page.getByRole('region', { name: 'Conversation' });
  // The person wrote one prompt; everything else on the user's side is a sub-agent's, a workflow's or the tool's.
  await expect(conversation.locator('.msg.user:not(.large) .msg-body')).toHaveText(['Look at the lexer with a sub-agent.']);
  // The deferred Agent call reads itself, then its own result, which holds the report and names the sub-session.
  const delegate = conversation.locator('.msg.agent[data-agent-exchange="delegate"]');
  await expect(delegate).toContainText('Check the lexer');
  await expect(delegate.getByText('Find what the lexer misses.')).toBeVisible();
  await expect(delegate.locator('[data-agent-report] .agent-text')).toHaveText('The lexer drops tabs between tokens.');
  await expect(delegate.getByRole('link', { name: 'Open the sub-session' })).toHaveAttribute('href', '/alice/app?tab=sessions&session=claude%3Alead-child');
  // The hand-back is the sub-agent's report, and the task notification about the same call says how it ended.
  const reports = conversation.locator('.msg.agent[data-agent-exchange="report"]');
  await expect(reports).toHaveCount(3);
  await expect(reports.nth(0)).toContainText('Report from a sub-agent');
  await expect(reports.nth(0)).toContainText('Tabs are dropped by the lexer.');
  // It is titled by the name, since its status says how it ended.
  await expect(reports.nth(1).locator('strong')).toHaveText('Check the lexer');
  await expect(reports.nth(1).locator('.ds-b')).toHaveText('completed');
  // A workflow's report is its result, as JSON.
  await expect(conversation.locator('.msg.agent[data-agent-exchange="workflow"]')).toContainText('Started a workflow');
  await expect(reports.nth(2)).toContainText('Report from the workflow');
  await expect(reports.nth(2).locator('strong')).toHaveText('Review the lexer');
  await expect(reports.nth(2).locator('pre')).toHaveText('{\n  "findings": [\n    "tabs"\n  ]\n}');
  // A message too large for its page is read as far as its first fragment, and starts no turn.
  const large = conversation.locator('[data-large-message]');
  await expect(large).toHaveAttribute('data-large-message', 'prompt');
  await expect(large).toContainText('Large message · 300,000 B');
  await expect(large).toContainText('Here is the whole build log:');
  // Notices are folded with the work, as a background command's notification; where the person stopped the agent shows.
  await expect(conversation.getByText('Background command "go test ./..." completed (exit code 0)')).toHaveCount(0);
  await expect(conversation.locator('[data-interrupt] summary')).toHaveText('The person stopped the agent here');
  const shows = conversation.getByRole('group', { name: 'What the conversation shows' });
  await shows.getByRole('radio', { name: 'Everything' }).check();
  await expect(conversation.locator('.msg.notice')).toHaveCount(2);
  await expect(conversation.locator('.msg.notice').first().locator('summary')).toHaveText('The person stopped the agent here');
  // A task notification is labelled by its summary and its status, not by its opening tag.
  await expect(conversation.locator('.msg.notice').nth(1).locator('summary .notice-summary')).toHaveText('Background command "go test ./..." completed (exit code 0)');
  await expect(conversation.locator('.msg.notice').nth(1).locator('summary .ds-b')).toHaveText('completed');
  await shows.getByRole('radio', { name: 'Prompts only' }).check();
  await expect(conversation.locator('.turn')).toHaveCount(1);
  await shows.getByRole('radio', { name: 'Conversation only' }).check();
  await expect(delegate.locator('[data-agent-report]')).toBeVisible();
  // Each read once, whatever the conversation shows.
  expect(raw.sort()).toEqual(['event 1', 'event 2', 'fragment 5']);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

// A session whose first page holds three Agent calls an older server defers: each row reads its call by itself.
const busySummaries = [{ ...leadSummaries[0], session_id: 'busy-session', records: 7, uncommitted: { ...leadSummaries[0].uncommitted, commands: 1 } }];
const busySession = { ...leadSession, session_id: 'busy-session',
  body: { ...leadSession.body, records: 7, commands: 1, uncommitted: { ...leadSession.body.uncommitted, last_ordinal: 6, commands: 1, events: 7 }, content: { doc, events: 7 } } };
const busyCall = (index: number) => ({ kind: 'tool_call', tool_name: 'unknown:Agent', provider_tool_name: 'Agent', call_id: `toolu_${index}`, seq: index, event_index: index,
  input: { description: `Check part ${index}`, subagent_type: 'general-purpose', prompt: `Read part ${index}.` } });
const busyPages: Record<number, unknown> = {
  0: { offset: 0, next: 5, events: [said(0, 'user', 'Check the three parts.'), ...[1, 2, 3].map(index => ({ kind: 'tool_call', tool_name: 'unknown:Agent', seq: index, event_index: index, deferred: true, event_bytes: 400 })),
    said(4, 'assistant', 'Three sub-agents are reading.')] },
  5: { offset: 5, next: -1, events: [said(5, 'user', 'What did they find?'), said(6, 'assistant', 'Nothing is missing.')] },
};

test('the next page is read at once, however many rows of the page before read themselves', async ({ page }) => {
  const errors = capturePageErrors(page);
  const base = fixture('member', []);
  const pages: number[] = [];
  const unexpected = await installApiFixture(page, request => {
    const resource = decodeURIComponent(request.pathname).match(/^\/api\/v1\/repos\/repo\/(.+)$/)?.[1];
    if (request.method !== 'GET') return base(request);
    if (resource === 'anchored-sessions') return { body: busySummaries };
    if (resource === 'anchored-sessions/claude/busy-session') return { body: busySession };
    if (resource === 'anchored-sessions/claude/busy-session/calls') return { body: [] };
    if (resource === 'anchored-sessions/claude/busy-session/events' && !request.searchParams.has('view')) {
      const offset = Number(request.searchParams.get('offset'));
      pages.push(offset);
      return busyPages[offset] ? { body: busyPages[offset] } : undefined;
    }
    return base(request);
  });
  // The rows' reads are held until the next page has been asked for.
  const raw: number[] = [];
  let release = () => {};
  const released = new Promise<void>(resolve => { release = resolve; });
  await page.route(url => url.pathname.endsWith('/anchored-sessions/claude/busy-session/events') && url.searchParams.get('view') === 'raw', async route => {
    const offset = Number(new URL(route.request().url()).searchParams.get('offset'));
    raw.push(offset);
    await released;
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ offset, next: offset + 1, events: [busyCall(offset)] }) });
  });
  await page.goto('/alice/app?tab=sessions&session=claude%3Abusy-session');
  const conversation = page.getByRole('region', { name: 'Conversation' });
  await expect(conversation.getByText('Three sub-agents are reading.', { exact: true })).toBeVisible();
  await expect.poll(() => raw.length).toBeGreaterThan(0);
  await conversation.hover();
  await page.mouse.wheel(0, 20000);
  // The page is asked for while a row's read is still out; the other rows wait their turn behind that one.
  await expect.poll(() => pages, { timeout: 5000 }).toEqual([0, 5]);
  await expect(conversation.getByText('Nothing is missing.', { exact: true })).toBeAttached();
  expect(raw).toEqual([1]);
  release();
  for (const index of [1, 2, 3]) await expect(conversation.getByText(`Read part ${index}.`, { exact: true })).toBeVisible();
  expect(raw).toEqual([1, 2, 3]);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a viewer is offered the sessions tab and reads what is pushed', async ({ page }) => {
  const errors = capturePageErrors(page);
  const reads: string[] = [];
  const member = fixture('viewer', reads, true);
  const unexpected = await installApiFixture(page, request => {
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/anchored-sessions') return { body: pushedOnly };
    return theirSession(request) ?? member(request);
  });
  await page.goto('/alice/app');
  await page.getByRole('navigation', { name: 'Repository' }).getByRole('link', { name: 'Sessions', exact: true }).click();
  await expect(page).toHaveURL(new URL('/alice/app?tab=sessions', origin).href);
  await page.getByRole('link', { name: /^All sessions/ }).click();
  await expect(page.getByText('Sessions are shown as far as they are pushed.')).toBeVisible();
  const nav = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' });
  // Work before a push and worktrees are a member's own.
  await expect(nav.getByRole('link', { name: /^On Hold/ })).toHaveCount(0);
  await expect(nav.getByText('Worktrees', { exact: true })).toHaveCount(0);
  await expect(nav.getByRole('link', { name: /^feature/ })).toBeVisible();
  await expect(page.locator('.anchor-card')).toContainText('bob');
  await page.goBack();
  await expect(page.locator('.anchor-commit')).toHaveCount(5);
  // A commit nothing explains offers no note to one who is not a member.
  await page.locator(`[data-commit="${sha('d')}"]`).click();
  await expect(page.getByRole('region', { name: 'Selected item' })).toContainText('No session');
  await expect(page.getByRole('button', { name: 'Write a note' })).toHaveCount(0);
  // The member list is not asked for names: they come with the sessions.
  expect(reads).toContain('remote-git');
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a visitor who is not signed in reads the pushed sessions of a public repository', async ({ page }) => {
  const errors = capturePageErrors(page);
  const reads: string[] = [];
  const member = fixture('viewer', reads, true);
  const unexpected = await installApiFixture(page, request => {
    const { method, pathname, searchParams } = request;
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { status: 401, body: { error: { message: 'not signed in' } } };
    if (pathname === '/api/v1/public/repositories/alice/app') {
      return { body: { id: 'repository', name: 'app', slug: 'app', owner_username: 'alice', visibility: 'public', public_role: 'viewer', created_at: at(0) } };
    }
    if (pathname === '/api/v1/repos' && searchParams.get('repository') === 'repository') return { body: [{ id: 'repo', default_branch: 'main', remote_url: 'https://example.test/alice/app' }] };
    if (pathname === '/api/v1/repositories' || pathname.startsWith('/api/v1/repositories/')) return { status: 401, body: { error: { message: 'not signed in' } } };
    if (pathname === '/api/v1/repos/repo/anchored-sessions') return { body: pushedOnly };
    return theirSession(request) ?? member(request);
  });
  await page.goto('/alice/app');
  await page.getByRole('navigation', { name: 'Repository' }).getByRole('link', { name: 'Sessions', exact: true }).click();
  await expect(page).toHaveURL(new URL('/alice/app?tab=sessions', origin).href);
  await page.getByRole('link', { name: /^All sessions/ }).click();
  await expect(page.getByText('Sessions are shown as far as they are pushed.')).toBeVisible();
  await expect(page.locator('.anchor-card')).toContainText('bob');
  await page.goBack();
  await expect(page.locator('.anchor-commit')).toHaveCount(5);
  await expect(page.getByRole('link', { name: /^On Hold/ })).toHaveCount(0);
  // A selection is part of the address here too, and a reload keeps it.
  await page.locator(`[data-commit="${sha('a')}"]`).click();
  await expect(page).toHaveURL(new URL(`/alice/app?tab=sessions&commit=${sha('a')}`, origin).href);
  await page.reload();
  await expect(page.locator('.anchor-commit.on .anchor-commit-subject')).toContainText('Add the parser');
  await expect(page.locator('[data-segment="claude:their-session#1"]')).toContainText('Segment 1 of 1');
  await expect(page.getByText('Write the parser, please.')).toBeVisible();
  // The bar of someone who is not signed in: the theme, then Sign in, in the order they are tabbed through.
  const bar = page.locator('.app-bar');
  await expect(bar.locator('.app-crumb-vis')).toHaveText('Public');
  await expect(page.getByRole('heading', { name: 'Setup address' })).toHaveCount(0);
  await bar.getByRole('radio', { name: 'Auto' }).focus();
  await page.keyboard.press('Tab');
  await expect(bar.getByRole('button', { name: 'Sign in' })).toBeFocused();
  await expect(bar.locator('select')).toHaveCount(0);
  // Short of room, the theme takes the second row, and the badge is only read.
  await page.setViewportSize({ width: 375, height: 812 });
  const [signIn, theme] = await Promise.all([bar.getByRole('button', { name: 'Sign in' }).boundingBox(), bar.locator('.ds-theme').boundingBox()]);
  expect(theme!.y).toBeGreaterThan(signIn!.y + signIn!.height);
  expect((await bar.locator('.app-crumb-vis').boundingBox())!.width).toBeLessThanOrEqual(2);
  await changeLanguage(page, 'ko');
  await expect(bar.getByRole('button', { name: ko.common.signIn })).toBeVisible();
  await expect(page.locator('html')).toHaveAttribute('lang', 'ko');
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

/** Keeps notes the way the server does: a write answers the stored note, with its text masked. */
async function stubNotes(page: Page) {
  const state = { notes: [] as Record<string, unknown>[], fail: false, writes: [] as string[] };
  await page.route('**/api/v1/repos/repo/anchored-notes**', async route => {
    const request = route.request();
    const id = new URL(request.url()).pathname.split('/').at(-1)!;
    if (request.method() === 'GET') return route.fulfill({ json: state.notes });
    state.writes.push(`${request.method()} ${id}`);
    if (state.fail) return route.fulfill({ status: 422, json: { error: { code: 'validation', message: 'note text is empty' } } });
    if (request.method() === 'DELETE') {
      state.notes = state.notes.filter(note => note.id !== id);
      return route.fulfill({ status: 204, body: '' });
    }
    const sent = request.postDataJSON() as { target?: unknown; body: string };
    const body = sent.body.trim().replace(/ghp_[A-Za-z0-9]{36,}/g, '\u00abredacted:github-token\u00bb');
    if (request.method() === 'POST') {
      const note = { repo_id: 'repo', id: `note_${String(state.notes.length + 1).repeat(32).slice(0, 32)}`, target: sent.target, author: 'member', body, created_at: at(31), updated_at: at(31) };
      state.notes = [...state.notes, note];
      return route.fulfill({ json: note });
    }
    state.notes = state.notes.map(note => (note.id === id ? { ...note, body, updated_at: at(33) } : note));
    return route.fulfill({ json: state.notes.find(note => note.id === id) });
  });
  return state;
}

test('the graph holds commits no session made, and a note can be written where nothing explains them', async ({ page }) => {
  const errors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, fixture('member', [], true));
  const notes = await stubNotes(page);
  const url = (search: string) => new URL(`/alice/app${search}`, origin).href;
  const subjects = page.locator('.anchor-commit .anchor-commit-subject');
  const detail = page.getByRole('region', { name: 'Selected item' });

  await page.goto('/alice/app?tab=sessions');
  await expect(subjects).toHaveText([/Merge pull request$/, /Quiet change$/, /Fix the parser tests$/, 'Fix the parser', 'Add the parser']);
  await expect(page.locator(`[data-commit="${sha('e')}"]`)).toContainText('main');
  await expect(page.locator(`[data-commit="${sha('e')}"]`)).toContainText('#7');
  // The merge commit stands for the commits of its pull request: b and c end one segment of one session.
  await expect(page.locator(`[data-commit="${sha('e')}"] [data-through="7"]`)).toHaveText('1 session via #7');
  await expect(page.locator(`[data-commit="${sha('e')}"]`)).not.toContainText('No session');
  await expect(page.locator(`[data-commit="${sha('d')}"]`)).toContainText('No session');
  await expect(page.locator(`[data-commit="${sha('b')}"]`)).toContainText('1 segment');
  await expect(page.locator('.anchor-commit-row svg.anchor-lanes')).toHaveCount(5);
  // Older commits are read on request.
  await page.getByRole('button', { name: 'Show older commits' }).click();
  await expect(subjects).toHaveCount(6);
  await expect(subjects.last()).toHaveText('Start the project');
  await expect(page.getByRole('button', { name: 'Show older commits' })).toHaveCount(0);

  // A commit no session made says so, and takes a note. The stored note is what the server kept: masked.
  await page.locator(`[data-commit="${sha('d')}"]`).click();
  await expect(detail).toContainText('No session');
  await detail.getByRole('button', { name: 'Write a note' }).click();
  const text = detail.getByRole('textbox', { name: 'Note text' });
  await expect(detail.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
  notes.fail = true;
  await text.fill('Applied by hand with ghp_' + 'a1B2'.repeat(9));
  await detail.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(detail.getByRole('alert')).toContainText('The note was not saved. Your text is still here; try saving again.');
  await expect(detail.getByRole('alert').locator('details code')).toHaveText('note text is empty');
  await expect(text).toHaveValue(/^Applied by hand/);
  notes.fail = false;
  await detail.getByRole('button', { name: 'Save', exact: true }).click();
  const note = detail.locator('.anchor-note');
  await expect(note).toContainText('manual note');
  await expect(note.locator('.anchor-note-body')).toHaveText('Applied by hand with \u00abredacted:github-token\u00bb');
  await expect(text).toHaveCount(0);
  // Rewriting keeps the note; cancelling changes nothing.
  await note.getByRole('button', { name: 'Edit', exact: true }).click();
  await detail.getByRole('textbox', { name: 'Note text' }).fill('Discarded');
  await detail.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(note.locator('.anchor-note-body')).toHaveText(/^Applied by hand/);
  await note.getByRole('button', { name: 'Edit', exact: true }).click();
  await detail.getByRole('textbox', { name: 'Note text' }).fill('Applied by hand; see the ticket.');
  await detail.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(note.locator('.anchor-note-body')).toHaveText('Applied by hand; see the ticket.');
  await page.reload();
  await expect(detail.locator('.anchor-note-body')).toHaveText('Applied by hand; see the ticket.');
  await detail.locator('.anchor-note').getByRole('button', { name: 'Delete', exact: true }).click();
  const asked = page.getByRole('dialog', { name: 'Delete this note?', exact: true });
  await expect(asked.locator('.ds-sheet-head + p')).toHaveText('\u201cApplied by hand; see the ticket.\u201d');
  await asked.getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(detail.locator('.anchor-note')).toHaveCount(0);
  expect(notes.writes.map(write => write.split(' ')[0])).toEqual(['POST', 'POST', 'PUT', 'DELETE']);
  // A commit a session made takes one too, for what was said after it. It stands before the conversation, also for a reader of the merge.
  for (const [at, body] of [['b', 'Decided later: keep the old format until spring.'], ['e', 'See the note on the parser.']] as const) {
    await page.locator(`[data-commit="${sha(at)}"]`).click();
    if (at === 'b') await expect(detail.locator('[data-segment]')).toHaveCount(1);
    await expect(detail.getByText('No agent session explains this.')).toHaveCount(0);
    const write = detail.getByRole('button', { name: 'Write a note' });
    await write.press('Enter');
    await expect(text).toBeFocused();
    await expect(detail.locator('.anchor-note-form')).toContainText('once this commit is on GitHub');
    await text.fill('Discarded');
    await detail.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(write).toBeFocused();
    await expect(detail.locator('.anchor-notes')).toHaveCount(0);
    await write.click();
    await expect(text).toHaveValue('');
    await text.fill(body);
    await detail.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(detail.locator('.anchor-note-body')).toHaveText(body);
    await expect(detail.locator('header.anchor-block + .anchor-notes')).toHaveCount(1);
  }

  // The merge commit leads through its pull request to the segments of the commits it merged.
  await page.locator(`[data-commit="${sha('e')}"]`).click();
  await expect(detail).toContainText('Merged pull request');
  await expect(detail.locator('.anchor-refs li')).toHaveCount(2);
  await detail.getByRole('link', { name: '#7', exact: true }).first().click();
  await expect(page).toHaveURL(url('?tab=sessions&pull=7'));
  await expect(detail).toContainText('Pull request #7');
  await expect(page.locator('.anchor-commit.in .anchor-commit-subject')).toHaveText([/Fix the parser tests$/, 'Fix the parser']);
  await detail.locator('.anchor-refs').getByRole('link', { name: /Segment 2/ }).first().click();
  await expect(page).toHaveURL(url('?tab=sessions&session=claude%3Aparent-session&segment=2'));
  await page.goBack();

  // A branch nothing explains, and a worktree no session worked in.
  const nav = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' });
  await nav.getByRole('link', { name: /^quiet/ }).click();
  await expect(detail).toContainText('Commits not on main yet');
  await expect(detail.locator('.anchor-refs')).toContainText('Quiet change');
  await expect(detail.getByRole('button', { name: 'Write a note' })).toBeVisible();
  await nav.getByRole('link', { name: /^scratch/ }).click();
  await expect(page).toHaveURL(url('?tab=sessions&worktree=scratch&machine=laptop'));
  await expect(detail).toContainText('removed worktree');
  await expect(detail).toContainText('No session');
  await nav.getByRole('link', { name: /^app/ }).click();
  await expect(detail).toContainText('Checked out now:');

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

// The groups of the list at the left: worktrees, branches, pull requests and the setup address.
const sideGroup = (page: Page, name: string) => page.locator('.app-side details').filter({ has: page.getByRole('heading', { level: 2, name, exact: true }) });
const heading = (page: Page, name: string) => sideGroup(page, name).locator('summary');
const isOpen = (page: Page, name: string, open: boolean) => expect(sideGroup(page, name)).toHaveJSProperty('open', open);
/** Two repositories whose lists hold the same: two worktrees, three branches and a pull request. */
const twoRepositories = (request: ApiRequest) => (request.method === 'GET' && request.pathname === '/api/v1/repositories'
  ? { body: ['app', 'tool'].map((name) => ({ id: name === 'app' ? 'repository' : name, name, slug: name, owner_username: 'alice', visibility: 'private', effective_role: 'member' })) }
  : request.pathname === '/api/v1/repositories/tool/members' ? { body: [] } : fixture('member', [], true)(request));

test('each group of the list at the left opens and closes by its heading, and stays as it was left for every repository', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  const errors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, twoRepositories);
  const list = page.locator('.app-side');
  await page.goto('/alice/app?tab=sessions&show=all');
  // All are open at first, and what a list shows is not counted beside its heading.
  for (const name of ['Worktrees', 'Branches', 'Pull requests', 'Setup address']) await isOpen(page, name, true);
  await expect(list.getByRole('link', { name: /^quiet/ })).toBeVisible();
  await expect(list.locator('summary .ds-count')).toHaveCount(0);

  await heading(page, 'Branches').click();
  await isOpen(page, 'Branches', false);
  await expect(list.getByRole('link', { name: /^quiet/ })).toBeHidden();
  await expect(heading(page, 'Branches').locator('.ds-count [aria-hidden]')).toHaveText('3');
  await expect(heading(page, 'Branches').locator('.ds-count')).toContainText('3 items');
  for (const name of ['Worktrees', 'Pull requests', 'Setup address']) await isOpen(page, name, true);

  // By keyboard: Tab goes from the closed group to the next heading, Enter and Space close and open.
  await expect(heading(page, 'Branches')).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(heading(page, 'Pull requests')).toBeFocused();
  await page.keyboard.press('Enter');
  await isOpen(page, 'Pull requests', false);
  await expect(heading(page, 'Pull requests').locator('.ds-count')).toContainText('1 item');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Space');
  await isOpen(page, 'Pull requests', true);
  await expect(heading(page, 'Pull requests').locator('.ds-count')).toHaveCount(0);
  // The setup address has nothing to count.
  // A press is remembered with the press itself: whoever reloads or leaves right after it finds the list as they left it.
  expect(await heading(page, 'Setup address').evaluate((summary: HTMLElement) => { summary.click(); return localStorage.getItem('cxt:menu-closed'); })).toBe('branches setup');
  await expect(list.locator('.app-side-setup')).toBeHidden();
  await expect(heading(page, 'Setup address').locator('.ds-count')).toHaveCount(0);

  const left = async () => {
    await expect(list.getByRole('link', { name: /^All sessions/ })).toBeVisible();
    for (const [name, open] of [['Worktrees', true], ['Branches', false], ['Pull requests', true], ['Setup address', false]] as const) await isOpen(page, name, open);
  };
  await page.reload();
  await left();
  await page.goto('/alice/tool?tab=sessions&show=all');
  await left();
  await heading(page, 'Branches').click();
  await expect(list.getByRole('link', { name: /^quiet/ })).toBeVisible();
  await page.goto('/alice/app?tab=sessions&show=all');
  await isOpen(page, 'Branches', true);
  await isOpen(page, 'Setup address', false);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('the bar of the item the page shows is an edge that can be seen in light, in dark and in high contrast, and moves no word', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  await installApiFixture(page, twoRepositories);
  await page.goto('/alice/app?tab=sessions&branch=feature');
  const item = page.locator('.app-side').getByRole('link', { name: /^feature/ });
  await expect(item).toHaveAttribute('aria-current', 'page');
  const look = () => item.evaluate((link) => {
    const of = (each: Element) => getComputedStyle(each);
    const other = [...document.querySelectorAll('.app-side-item:not([aria-current]) > .app-side-swatch')][0]!;
    const left = (each: Element) => Math.round(each.getBoundingClientRect().left);
    return { width: of(link).borderLeftWidth, bar: of(link).borderLeftColor, ink: of(document.body).color, ground: of(link).backgroundColor, moved: left(link.querySelector('.app-side-swatch')!) - left(other) };
  });
  for (const media of [{ colorScheme: 'light' }, { colorScheme: 'dark' }, { colorScheme: 'light', forcedColors: 'active' }] as const) {
    await page.emulateMedia(media);
    const { width, bar, ink, ground, moved } = await look();
    expect({ width, moved }, JSON.stringify(media)).toEqual({ width: '3px', moved: 0 });
    // High contrast gives the edge of a link the color of links.
    if (!('forcedColors' in media)) expect(bar, JSON.stringify(media)).toBe(ink);
    expect(bar, JSON.stringify(media)).not.toBe(ground);
  }
});

test('a closed group opens for the item of it the page shows, and says that it holds it once it is closed again', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  const unexpected = await installApiFixture(page, twoRepositories);
  const list = page.locator('.app-side');
  await page.goto('/alice/app?tab=sessions&show=all');
  for (const name of ['Worktrees', 'Branches', 'Pull requests']) await heading(page, name).click();
  // A mark at its left that is a shape, not a color, and words for a screen reader.
  const holds = async (name: string, marked: boolean) => {
    await expect(heading(page, name)).toHaveCSS('border-left-width', marked ? '3px' : '0px');
    await expect(heading(page, name).getByText('holds the open page', { exact: true })).toHaveCount(marked ? 1 : 0);
  };

  // An address of a branch opens the branches, and no other group.
  await page.goto('/alice/app?tab=sessions&branch=feature');
  await isOpen(page, 'Branches', true);
  await expect(list.getByRole('link', { name: /^feature/ })).toHaveAttribute('aria-current', 'page');
  await isOpen(page, 'Worktrees', false);
  await holds('Branches', false);
  // Closed again, it stays closed and says what it holds; nothing on the page changes.
  await heading(page, 'Branches').click();
  await isOpen(page, 'Branches', false);
  await holds('Branches', true);
  await holds('Worktrees', false);
  await expect(page).toHaveURL(/branch=feature$/);

  // A link in the page to a pull request or a worktree does the same for theirs.
  const detail = page.getByRole('region', { name: 'Selected item' });
  await detail.getByRole('link', { name: /#7/ }).first().click();
  await expect(page).toHaveURL(/pull=7$/);
  await isOpen(page, 'Pull requests', true);
  await isOpen(page, 'Branches', false);
  await holds('Branches', false);
  // Back on the branch, its group opens again, and the group of the pull request does not close by itself.
  await list.getByRole('link', { name: /^#7/ }).focus();
  await page.goBack();
  await expect(page).toHaveURL(/branch=feature$/);
  await isOpen(page, 'Branches', true);
  await isOpen(page, 'Pull requests', true);
  await expect(list.getByRole('link', { name: /^#7/ })).toBeFocused();
  // Closed by hand while the page shows something else, it opens again when the page comes back to the pull request.
  await heading(page, 'Pull requests').click();
  await isOpen(page, 'Pull requests', false);
  await holds('Pull requests', false);
  await page.goForward();
  await isOpen(page, 'Pull requests', true);
  await page.goto('/alice/app?tab=sessions&worktree=scratch&machine=laptop');
  await isOpen(page, 'Worktrees', true);

  // None of it changed what is remembered, and opening one by hand does.
  await list.getByRole('link', { name: /^All sessions/ }).click();
  await expect(page).toHaveURL(/show=all$/);
  for (const [name, open] of [['Worktrees', true], ['Branches', false], ['Pull requests', false]] as const) { await isOpen(page, name, open); await holds(name, false); }
  await page.reload();
  for (const name of ['Worktrees', 'Branches', 'Pull requests']) await isOpen(page, name, false);
  await heading(page, 'Worktrees').click();
  await page.reload();
  await isOpen(page, 'Worktrees', true);
  await isOpen(page, 'Branches', false);
  expect(unexpected).toEqual([]);
});

test('nothing in the list at the left moves when the page goes on from an item of a closed group, with many items over the pressed one and few under it', async ({ page }) => {
  // As in a browser that does not keep the place of what is seen by itself.
  await page.addInitScript(() => {
    document.addEventListener('DOMContentLoaded', () => { document.head.append(Object.assign(document.createElement('style'), { textContent: '* { overflow-anchor: none !important; }' })); });
  });
  await page.setViewportSize({ width: 1440, height: 900 });
  await installApiFixture(page, (request) => (request.pathname.endsWith('/remote-git') ? { body: { ...remotePages[''] as object, next: undefined,
    branches: Array.from({ length: 25 }, (_, i) => ({ name: `branch-${i}`, sha: sha('e') })), pulls: [1, 2].map((number) => ({ number, title: `Change ${number}`, state: 'open', head_ref: 'feature', head_sha: sha('c'), base_ref: 'main', commits: [], updated_at: at(50) })) } }
    : fixture('member', [], true)(request)));
  await page.goto('/alice/app?tab=sessions&show=all');
  await heading(page, 'Branches').click();
  await page.goto('/alice/app?tab=sessions&branch=branch-3');
  await isOpen(page, 'Branches', true);
  const pull = page.locator('.app-side').getByRole('link', { name: /Change 1/ });
  await pull.scrollIntoViewIfNeeded();
  const top = async () => {
    await page.evaluate(() => new Promise((done) => { requestAnimationFrame(() => requestAnimationFrame(done)); }));
    return Math.round(await pull.evaluate((element) => element.getBoundingClientRect().top));
  };
  const before = await top();
  await pull.click();
  await expect(pull).toHaveAttribute('aria-current', 'page');
  expect(await top()).toBe(before);
  await page.goBack();
  await expect(page.locator('.app-side').getByRole('link', { name: 'branch-3', exact: true })).toHaveAttribute('aria-current', 'page');
  expect(await top()).toBe(before);
  await expect(pull).toBeFocused();
  // The group stays open until it is closed, and is still remembered as closed.
  await page.locator('.app-side').getByRole('link', { name: /^All sessions/ }).click();
  await expect(page).toHaveURL(/show=all$/);
  await isOpen(page, 'Branches', true);
  await page.reload();
  await isOpen(page, 'Branches', false);
});

test('a group closed in one tab is not opened again by another tab that was open before', async ({ page, context }) => {
  const other = await context.newPage();
  for (const tab of [page, other]) {
    await installApiFixture(tab, twoRepositories);
    await tab.goto('/alice/app?tab=sessions&show=all');
    await isOpen(tab, 'Branches', true);
  }
  await heading(page, 'Worktrees').click();
  await heading(other, 'Branches').click();
  // What the other tab shows does not change by itself.
  await isOpen(other, 'Worktrees', true);
  await isOpen(page, 'Branches', true);
  await page.reload();
  await isOpen(page, 'Worktrees', false);
  await isOpen(page, 'Branches', false);
});

test('without storage in the browser the groups of the list at the left still open and close', async ({ page }) => {
  const errors = capturePageErrors(page);
  await page.addInitScript(() => { Object.defineProperty(window, 'localStorage', { get() { throw new DOMException('blocked', 'SecurityError'); } }); });
  await installApiFixture(page, twoRepositories);
  await page.goto('/alice/app?tab=sessions&show=all');
  await heading(page, 'Branches').click();
  await heading(page, 'Worktrees').click();
  await page.locator('.app-side').getByRole('link', { name: /^On Hold/ }).click();
  await expect(page).toHaveURL(/show=held$/);
  await isOpen(page, 'Branches', false);
  await isOpen(page, 'Worktrees', false);
  expect(errors).toEqual([]);
});

for (const [locale, words] of [['en', en], ['ko', ko]] as const) {
  test.describe(`the list at the left in ${locale}`, () => {
    test.use({ locale });
    test(`in ${locale} the headings of its groups are targets as wide as the list, on a phone too, and hold in both color schemes`, async ({ page }) => {
      await installApiFixture(page, twoRepositories);
      const { worktrees, branches, pulls } = words.anchored;
      for (const width of [1440, 390]) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto('/alice/app?tab=sessions&branch=feature');
        const list = page.locator('.app-side');
        const button = page.locator('#side-menu-button');
        if (width < 1200) await button.click();
        await expect(list.locator('summary')).toHaveCount(4);
        await heading(page, branches).click();
        await isOpen(page, branches, false);
        await expect(heading(page, branches)).toContainText(words.anchored.groupHolds);
        await heading(page, pulls).click();
        // The place of an item, its ends and the height of a row.
        const box = (locator: Locator) => locator.evaluate((element) => { const { left, right, height } = element.getBoundingClientRect(); return { left, right, height }; });
        const row = await box(list.getByRole('link', { name: /^scratch/ }));
        for (const name of [worktrees, branches, pulls, words.dashboard.setupAddress]) expect(await box(heading(page, name)), name).toEqual(row);
        expect(row.height).toBeGreaterThanOrEqual(24);
        for (const colorScheme of ['light', 'dark'] as const) {
          await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
          await expectNoAxeViolations(page, `the list with open and closed groups, ${locale}, ${colorScheme}, ${width}`);
        }
        if (width >= 1200) { await heading(page, pulls).click(); await list.getByRole('link', { name: /^main/ }).waitFor({ state: 'hidden' }); continue; }
        // A heading is no link: the drawer stays open, and Escape closes it as before.
        await expect(list).toBeVisible();
        await page.keyboard.press('Escape');
        await expect(list).toBeHidden();
        await expect(button).toBeFocused();
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      }
    });
  });
}

test.describe('on a phone', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 360, height: 740 } });

  test('a pull request whose title is one long word leaves the page of its merge as wide as the screen', async ({ page }) => {
    const base = fixture('member', [], true);
    const title = 'https://example.com/a/path/without/a/place/to/break/'.repeat(3);
    const first = remotePages[''] as { pulls: object[] };
    const named = { ...first, pulls: first.pulls.map(pull => ({ ...pull, title })) };
    await installApiFixture(page, request => (
      !request.searchParams.has('before') && decodeURIComponent(request.pathname) === '/api/v1/repos/repo/remote-git' ? { body: named } : base(request)));
    await page.goto(`/alice/app?tab=sessions&commit=${sha('e')}`);
    await expect(page.locator('.anchor-use')).toContainText(title);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
  });

  test('a commit picked onto main four times names all of them, and the page stays as wide as the screen', async ({ page }) => {
    const base = fixture('member', [], true);
    const first = remotePages[''] as { branches: { name: string }[]; commits: { sha: string }[] };
    const picks = ['1', '2', '3', '4'];
    // The branch quiet goes on above d with a commit main does not have: it still holds d.
    const picked = { ...first,
      branches: [{ name: 'main', sha: sha('4') }, { name: 'quiet', sha: sha('5') }, ...first.branches.filter(branch => !['main', 'quiet'].includes(branch.name))],
      commits: [remoteCommit('5', 46, 'Quieter change', 'd'), ...picks.map((letter, at) => ({ ...remoteCommit(letter, 41 + at, 'Quiet change', at ? picks[at - 1] : 'e'), copies: [sha('d')] })),
        ...first.commits.map(commit => (commit.sha === sha('d') ? { ...commit, copies: picks.map(sha) } : commit))] };
    await installApiFixture(page, request => (
      !request.searchParams.has('before') && decodeURIComponent(request.pathname) === '/api/v1/repos/repo/remote-git' ? { body: picked } : base(request)));
    for (const address of ['/alice/app?tab=sessions', `/alice/app?tab=sessions&commit=${sha('d')}`]) for (const width of [320, 360, 393]) {
      await page.setViewportSize({ width, height: 740 });
      await page.goto(address);
      const box = page.locator('[data-relation="picked-as"]:visible');
      await expect(box).toHaveText(`Cherry-picked as ${picks.map(letter => letter.repeat(10)).join(', ')}`);
      expect(await page.evaluate(() => document.documentElement.scrollWidth), `${address} at ${width}`).toBe(width);
      // More than one line, each commit whole in the box, and no line that begins with a comma.
      const drawn = await box.evaluate(element => {
        const edge = element.getBoundingClientRect();
        const items = [...element.children].map(child => child.getBoundingClientRect());
        return { inside: items.every(item => item.left >= edge.left && item.right <= edge.right), lines: new Set(items.slice(1).map(item => Math.round(item.top))).size,
          loose: [...element.childNodes].filter(node => node.nodeType === Node.TEXT_NODE && node.textContent!.trim()).length };
      });
      expect(drawn, `${address} at ${width}`).toMatchObject({ inside: true, loose: 0 });
      expect(drawn.lines, `${address} at ${width}`).toBeGreaterThan(1);
    }
  });
});

test('a pull request merged by squash is drawn merged into the commit it became; a merge commit keeps its own line', async ({ page }) => {
  const errors = capturePageErrors(page);
  const base = fixture('member', [], true);
  // Pull request 8 of the branch quiet (d) was merged by squash as f, on top of e.
  const first = remotePages[''] as { branches: unknown[]; pulls: unknown[]; commits: unknown[] };
  const squashed = { ...first,
    branches: [{ name: 'main', sha: sha('f') }, ...first.branches.slice(1)],
    pulls: [{ number: 8, title: 'Quiet change', state: 'merged', head_ref: 'quiet', head_sha: sha('d'), base_ref: 'main', merge_sha: sha('f'), commits: [sha('d')], updated_at: at(58) }, ...first.pulls],
    commits: [remoteCommit('f', 45, 'Quiet change (#8)', 'e'), ...first.commits] };
  const unexpected = await installApiFixture(page, request => (
    !request.searchParams.has('before') && decodeURIComponent(request.pathname) === '/api/v1/repos/repo/remote-git' ? { body: squashed } : base(request)));

  await page.goto('/alice/app?tab=sessions');
  const row = (letter: string) => page.locator('.anchor-commit-row', { has: page.locator(`[data-commit="${sha(letter)}"]`) });
  const squash = row('f');
  await expect(squash.locator('[data-merge="squash"]')).toHaveText('Squash-merged #8 · 1 commit');
  await expect(squash.locator('g[data-node="squash"]')).toHaveCount(1);
  // One commit needs no number in the node.
  await expect(squash.locator('g[data-node="squash"] text')).toHaveCount(0);
  // The branch meets f on a solid line, as a merged branch does, and ends there.
  await expect(squash.locator('path[data-merged]')).toHaveCount(1);
  await expect(squash.locator('path[data-merged]')).toHaveCSS('stroke-dasharray', 'none');
  await expect(page.locator('.anchor-commit-row :is(.ds-cg-link, .ds-cg-pick)')).toHaveCount(0);
  // Pull request 7 was merged by a merge commit: its line is a Git parent, drawn solid, and it says nothing more.
  await expect(row('e').locator('path[data-merged]')).toHaveCount(0);
  await expect(row('e').locator('path')).toHaveCount(1);
  await expect(row('e').locator('path')).toHaveCSS('stroke-dasharray', 'none');
  await expect(row('e').locator('[data-merge]')).toHaveCount(0);
  await expect(row('e').locator('.ds-cg-rel')).toHaveText('#7');

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a branch whose work went on in another pull request is folded under it, and what a force-push replaced under what came after it', async ({ page }) => {
  const errors = capturePageErrors(page);
  const base = fixture('member', [], true);
  // The branch quiet (d) is still there. Its commit was rebased onto e as 1, which pull request 8 merged by squash as f.
  // Pull request 9 was force-pushed from 2 to 3 and then closed.
  const first = remotePages[''] as { branches: unknown[]; pulls: unknown[]; commits: { sha: string }[] };
  const moved = { ...first, complete: true,
    branches: [{ name: 'main', sha: sha('f') }, ...first.branches.slice(1)],
    pulls: [{ number: 9, title: 'Try it', state: 'closed', head_ref: 'try', head_sha: sha('3'), base_ref: 'main', commits: [sha('3')], updated_at: at(58) },
      { number: 8, title: 'Quiet change', state: 'merged', head_ref: 'quiet-2', head_sha: sha('1'), base_ref: 'main', merge_sha: sha('f'), commits: [sha('1')], updated_at: at(58) }, ...first.pulls],
    commits: [remoteCommit('3', 49, 'Try it harder', 'e'), remoteCommit('2', 48, 'Try it', 'e'), remoteCommit('f', 45, 'Quiet change (#8)', 'e'),
      { ...remoteCommit('1', 42, 'Quiet change', 'e'), copies: [sha('d')] }, ...first.commits.map(commit => (commit.sha === sha('d') ? { ...commit, copies: [sha('1')] } : commit))] };
  const pushes = { collectors: [], pushes: [{ branch: 'try', sha: sha('3'), at: at(49), state: 'no_cxt' }, { branch: 'try', sha: sha('2'), at: at(48), state: 'no_cxt' }] };
  const unexpected = await installApiFixture(page, request => {
    const path = decodeURIComponent(request.pathname);
    if (path === '/api/v1/repos/repo/remote-git' && !request.searchParams.has('before')) return { body: moved };
    if (path === '/api/v1/repos/repo/push-origins') return { body: pushes };
    return base(request);
  });

  await page.goto('/alice/app?tab=sessions');
  const row = (letter: string) => page.locator('.anchor-commit-row', { has: page.locator(`[data-commit="${sha(letter)}"]`) });
  const fold = (letter: string) => page.locator(`summary[data-fold="${sha(letter)}"]`);
  // d has no row of its own: it is folded under its copy, with the name of the branch that is still there.
  await expect(row('d')).toHaveCount(0);
  await expect(fold('1')).toHaveText('Quiet change: Branch before the rebase · 1 commit · Branch quiet');
  await expect(row('1').locator('[data-old-line="starts"]')).toHaveCount(1);
  await expect(row('f').locator('path[data-merged]')).toHaveCount(1);
  // Opened, d keeps its name and says what it was rebased as: nothing reads as cherry-picked.
  await fold('1').click();
  await expect(row('d').locator('.ds-cg-branch')).toContainText('quiet');
  await expect(row('d').locator('[data-relation]')).toHaveText(`Rebased as ${'1'.repeat(10)}`);
  await expect(page.locator('[data-relation="picked-as"], [data-relation="picked-from"]')).toHaveCount(0);
  // The version a force-push replaced is under the one after it, which says that its pull request was closed.
  await expect(row('3').locator('[data-pull]')).toContainText('#9 closed, not merged');
  await expect(fold('3')).toHaveText('Try it harder: Branch before the force-push · 1 commit');
  await fold('3').click();
  await expect(row('2').locator('[data-relation]')).toHaveText(`Newer version: ${'3'.repeat(10)}`);
  await row('2').locator('[data-relation] a').click();
  await expect(page).toHaveURL(new URL(`/alice/app?tab=sessions&commit=${sha('3')}`, origin).href);
  await expect(page.getByRole('region', { name: 'Selected item' }).locator('[data-relation="earlier"]')).toHaveText(`Before the force-push: ${'2'.repeat(10)}`);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

// Pull request 7 (b, c) merged by squash as f on top of a, as GitHub merges: f was pushed by GitHub, with no cxt, and so
// was d on the branch quiet. Each commit names the push it came with, as the server sends it.
function squashedRemote() {
  const first = remotePages[''] as { branches: { name: string }[]; commits: { sha: string }[] };
  return { ...first,
    branches: [{ name: 'main', sha: sha('f') }, ...first.branches.filter(branch => branch.name !== 'main')],
    pulls: [{ number: 7, title: 'Fix the parser', state: 'merged', head_ref: 'feature', head_sha: sha('c'), base_ref: 'main', merge_sha: sha('f'), commits: [sha('b'), sha('c')], updated_at: at(57) }],
    commits: [{ ...remoteCommit('f', 45, 'Fix the parser (#7)', 'a'), head: sha('f') },
      ...first.commits.filter(commit => commit.sha !== sha('e')).map(commit => (commit.sha === sha('d') ? { ...commit, head: sha('d') } : commit))] };
}
const squashedPushes = { collectors: [], pushes: [
  { branch: 'main', sha: sha('f'), at: at(46), state: 'no_cxt' }, { branch: 'quiet', sha: sha('d'), at: at(31), state: 'no_cxt' },
] };
function squashFixture(sessions: unknown[] = summaries) {
  const base = fixture('member', [], true);
  return (request: { method: string; pathname: string; searchParams: URLSearchParams }) => {
    const path = decodeURIComponent(request.pathname);
    if (request.method === 'GET' && path === '/api/v1/me') return { body: { id: 'member', username: 'alice', locale: 'en' } };
    if (request.method === 'GET' && path === '/api/v1/repos/repo/anchored-sessions') return { body: sessions };
    if (request.method === 'GET' && path === '/api/v1/repos/repo/remote-git' && !request.searchParams.has('before')) return { body: squashedRemote() };
    if (request.method === 'GET' && path === '/api/v1/repos/repo/push-origins') return { body: squashedPushes };
    return base(request);
  };
}
// What a reader sees of the sessions a row names as coming through a pull request: whether the count is whole, inside
// the line, and whether the pull request it came through is whole, cut with an ellipsis, or not shown at all.
function throughShown(row: Locator) {
  return row.locator('.anchor-commit-meta').evaluate(meta => {
    const count = meta.querySelector('.anchor-through-count')!, pull = meta.querySelector('.anchor-through-pull')!;
    return {
      count: count.scrollWidth <= count.clientWidth && count.getBoundingClientRect().right <= meta.getBoundingClientRect().right + 0.5,
      pull: pull.scrollWidth <= pull.clientWidth ? 'whole' : pull.clientWidth > 0 ? 'cut' : 'hidden',
    };
  });
}

test('a squash commit is listed with the sessions of its pull request\'s commits, and opening it shows them as before', async ({ page }) => {
  const errors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, squashFixture());
  const detail = page.getByRole('region', { name: 'Selected item' });

  await page.goto('/alice/app?tab=sessions');
  const squash = page.locator(`[data-commit="${sha('f')}"]`);
  await expect(squash.locator('.anchor-commit-subject')).toHaveText('Fix the parser (#7)');
  await expect(squash.locator('[data-merge="squash"]')).toHaveText('Squash-merged #7 · 2 commits');
  await expect(squash.locator('[data-through="7"]')).toHaveText('1 session via #7');
  await expect(squash.locator('[data-through="7"]')).toHaveAttribute('title', 'The sessions of the commits of pull request #7, which was merged as this commit. Open the commit to see them.');
  expect(await throughShown(squash)).toEqual({ count: true, pull: 'whole' });
  // On a phone the line still holds all of it.
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await throughShown(squash)).toEqual({ count: true, pull: 'whole' });
  await page.setViewportSize({ width: 1280, height: 720 });
  // A row with sessions says nothing of where it was pushed from; a commit without one does, by the push the server names.
  await expect(squash).not.toContainText('No session');
  await expect(squash.locator('[data-origin]')).toHaveCount(0);
  const quiet = page.locator(`[data-commit="${sha('d')}"]`);
  await expect(quiet).toContainText('No session');
  await expect(quiet.locator('[data-origin="no_cxt"]')).toHaveText('pushed without cxt');
  // The commits of the pull request keep their own segments.
  await expect(page.locator(`[data-commit="${sha('c')}"]`)).toContainText('1 segment');
  await expect(page.locator(`[data-commit="${sha('c')}"] [data-through]`)).toHaveCount(0);

  // Opening the squash commit shows the sessions under the pull request, at the commits that have them, as before.
  await squash.click();
  await expect(page).toHaveURL(new URL(`/alice/app?tab=sessions&commit=${sha('f')}`, origin).href);
  await expect(detail).toContainText('This merge commit has no session of its own. The sessions are on the merged commits below.');
  await expect(detail.locator('[data-segment]')).toHaveCount(0);
  await expect(detail.locator('.anchor-use h3')).toContainText('Merged pull request #7');
  await expect(detail.locator('.anchor-refs li')).toHaveCount(2);
  await expect(detail.locator('.anchor-refs li').first()).toContainText('Claude parent-s · Segment 2');
  await detail.locator('.anchor-refs').getByRole('link', { name: /Segment 2/ }).first().click();
  await expect(page).toHaveURL(new URL('/alice/app?tab=sessions&session=claude%3Aparent-session&segment=2', origin).href);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test.describe('the browser is in Korean', () => {
  test.use({ locale: 'ko-KR' });
  test('in Korean the squash commit says which pull request its sessions came through', async ({ page }) => {
    const errors = capturePageErrors(page);
    const unexpected = await installApiFixture(page, squashFixture());
    await page.goto('/alice/app?tab=sessions');
    const through = page.locator(`[data-commit="${sha('f')}"] [data-through="7"]`);
    await expect(through).toHaveText(`${ko.anchored.throughPull.replace('{number}', '7')} ${ko.anchored.throughCount.replace('{count}', '1')}`);
    await expect(through).toHaveAttribute('title', ko.anchored.throughPullHint.replace('{number}', '7'));
    await expect(page.locator(`[data-commit="${sha('d')}"]`)).toContainText(ko.anchored.noContext);
    await expect(page.locator(`[data-commit="${sha('f')}"]`)).not.toContainText(ko.anchored.noContext);

    expect(errors).toEqual([]);
    expect(unexpected).toEqual([]);
  });
});

// The session that squashed pull request 7 has a segment at f; parent-session and helper-session made its commits.
const squashSessions = [...summaries,
  { provider: 'claude', session_id: 'merge-session', sub: false, revision: 1, body_hash: hash, records: 2, commands: 1, segments: 1, machine: 'laptop',
    started_at: at(44), ended_at: at(45), content: true, updated_at: at(55), uncommitted: { commands: 0, unplaced: true, places: [] },
    commits: [{ sha: sha('f'), segment_no: 1, rule: 'printed-number', subject: 'Fix the parser (#7)', created_at: at(45) }] },
  { provider: 'claude', session_id: 'helper-session', sub: false, revision: 1, body_hash: hash, records: 2, commands: 1, segments: 1, machine: 'laptop',
    started_at: at(19), ended_at: at(21), content: true, updated_at: at(55), uncommitted: { commands: 0, unplaced: true, places: [] },
    commits: [{ sha: sha('c'), segment_no: 1, rule: 'printed-number', subject: 'Fix the parser tests', created_at: at(21) }] },
];
for (const [locale, segment, through] of [
  ['en', '1 segment', '2 sessions via #7'],
  ['ko', ko.anchored.segmentCount.replace('{count}', '1'), `${ko.anchored.throughPull.replace('{number}', '7')} ${ko.anchored.throughCount.replace('{count}', '2')}`],
] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    test(`on a phone, in ${locale}, a squash commit with a session of its own keeps whole the number of sessions that came through its pull request`, async ({ page }) => {
      const errors = capturePageErrors(page);
      const unexpected = await installApiFixture(page, squashFixture(squashSessions));
      await page.setViewportSize({ width: 390, height: 844 });
      await page.goto('/alice/app?tab=sessions');
      const squash = page.locator(`[data-commit="${sha('f')}"]`);
      await expect(squash.locator('.anchor-commit-held > span').first()).toHaveText(segment);
      await expect(squash.locator('[data-through="7"]')).toHaveText(through);
      // The line is too narrow for all of it: the pull request it came through, which the subject names, and then the
      // commit's short name give way, but the number of sessions stays whole and inside the line.
      expect((await throughShown(squash)).count).toBe(true);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);

      expect(errors).toEqual([]);
      expect(unexpected).toEqual([]);
    });
  });
}

test('a member archives a session, finds it only among the archived sessions, and restores it', async ({ page }) => {
  const errors = capturePageErrors(page);
  const reads: string[] = [];
  const unexpected = await installApiFixture(page, fixture('member', reads));
  // The server keeps the mark with the session and lists the session with it.
  const state = { archived: false, writes: [] as boolean[] };
  await page.route('**/api/v1/repos/repo/anchored-sessions**', async route => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    if (request.method() === 'PUT' && pathname.endsWith('/anchored-sessions/claude/parent-session/archive')) {
      state.archived = (request.postDataJSON() as { archived: boolean }).archived;
      state.writes.push(state.archived);
      return route.fulfill({ json: state.archived ? { archived: true, archived_at: at(56) } : { archived: false } });
    }
    if (request.method() === 'GET' && pathname.endsWith('/anchored-sessions')) {
      return route.fulfill({ json: summaries.map(summary => (state.archived && summary.session_id === 'parent-session' ? { ...summary, archived_at: at(56) } : summary)) });
    }
    return route.fallback();
  });
  const url = (search: string) => new URL(`/alice/app${search}`, origin).href;

  await page.goto('/alice/app?tab=sessions&session=claude%3Aparent-session');
  const nav = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' });
  // Read from its beginning, the session is titled by its first prompt; its id stays in the address and on hover.
  await expect(page.locator('.anchor-session-head .anchor-crumb code')).toHaveAttribute('title', 'parent-session');
  await expect(nav.getByRole('link', { name: /Archived sessions/ })).toHaveCount(0);

  // Asking shows what archiving does; nothing is sent before it is confirmed, and it can be called off.
  await page.getByRole('button', { name: 'Archive session' }).click();
  const confirm = page.getByRole('group', { name: 'Archive session' });
  await expect(confirm).toContainText('Nothing of it is removed');
  await confirm.getByRole('button', { name: 'Cancel' }).click();
  await expect(confirm).toHaveCount(0);
  expect(state.writes).toEqual([]);
  await page.getByRole('button', { name: 'Archive session' }).click();
  await confirm.getByRole('button', { name: 'Archive session' }).click();
  await expect(page.locator('.anchor-archived-note')).toContainText('This session is listed only among the archived sessions.');
  expect(state.writes).toEqual([true]);

  // It left the lists: the sessions, and the commits only it made.
  await expect(nav.getByRole('link', { name: /Archived sessions/ })).toContainText('1');
  await nav.getByRole('link', { name: /All sessions/ }).click();
  await expect(page).toHaveURL(url('?tab=sessions&show=all'));
  await expect(nav.getByRole('link', { name: /All sessions/ })).toContainText('1');
  await page.goto('/alice/app?tab=sessions');
  await expect(page.locator('.anchor-commit')).toHaveCount(0);

  // It is opened from the archived sessions, with its conversation, and restored there.
  await nav.getByRole('link', { name: /Archived sessions/ }).click();
  await expect(page).toHaveURL(url('?tab=sessions&show=archived'));
  await page.locator('.anchor-archived').getByRole('link').first().click();
  await expect(page).toHaveURL(url('?tab=sessions&session=claude%3Aparent-session'));
  await expect(page.getByRole('region', { name: 'Conversation' }).getByText('conversation 0', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Restore session' }).click();
  await page.getByRole('group', { name: 'Restore session' }).getByRole('button', { name: 'Restore session' }).click();
  await expect(page.locator('.anchor-archived-note')).toHaveCount(0);
  await expect(nav.getByRole('link', { name: /Archived sessions/ })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Archive session' })).toBeVisible();
  expect(state.writes).toEqual([true, false]);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('two commits are compared: a base is set, and another commit shows what lies between them', async ({ page }) => {
  const errors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, fixture('member', [], true));
  await stubNotes(page);
  // The base commit is opened too: the first segment of the session ends at it.
  await page.route(`**/api/v1/repos/repo/anchored-commits/${sha('a')}`, route => route.fulfill({
    json: [{ provider: 'claude', session_id: 'parent-session', segment_no: 1, rule: 'printed-number', segment: segments[0] }] }));
  const url = (search: string) => new URL(`/alice/app${search}`, origin).href;
  const detail = page.getByRole('region', { name: 'Selected item' });
  const compare = page.getByRole('region', { name: 'Compare' });

  await page.goto(`/alice/app?tab=sessions&commit=${sha('a')}`);
  await detail.getByRole('link', { name: 'Set as compare base' }).click();
  await expect(page).toHaveURL(url(`?tab=sessions&commit=${sha('a')}&base=${sha('a')}`));
  await expect(detail).toContainText('This commit is the compare base.');
  await expect(page.locator(`[data-commit="${sha('a')}"]`)).toContainText('base');

  // Another commit opened from the list is compared with the base: the commits between the two, newest first,
  // each with the segment that explains it, and the same commits marked in the graph.
  await page.locator(`[data-commit="${sha('e')}"]`).click();
  await expect(page).toHaveURL(url(`?tab=sessions&commit=${sha('e')}&base=${sha('a')}`));
  await expect(compare).toContainText('3 commits');
  await expect(compare.locator('.anchor-refs li')).toHaveText([/Merge pull request/, /Fix the parser tests.*parent-s · Segment 2/, /Fix the parser.*parent-s · Segment 2/]);
  await expect(page.locator('.anchor-commit.in')).toHaveCount(3);
  await expect(page.locator(`[data-commit="${sha('d')}"]`)).not.toHaveClass(/\bin\b/);

  // The base stays while other commits are opened, survives a reload, and is cleared on request.
  await page.locator(`[data-commit="${sha('d')}"]`).click();
  await expect(compare).toContainText('1 commit');
  await page.reload();
  await expect(compare.locator('.anchor-refs li')).toHaveText([/Quiet change.*No session/]);
  await detail.getByRole('link', { name: 'Clear compare base' }).click();
  await expect(page).toHaveURL(url(`?tab=sessions&commit=${sha('d')}`));
  await expect(compare).toHaveCount(0);
  await expect(page.locator('.anchor-commit.in')).toHaveCount(0);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('an open sessions tab reads its lists again when the mark of the repository is another one, and not before', async ({ page }) => {
  const errors = capturePageErrors(page);
  const member = fixture('member', []);
  const later = { ...summaries[0], session_id: 'later-session', revision: 1, commits: [], uncommitted: undefined };
  const state = { revision: '1.0.0', sessions: [summaries[0]] as unknown[], marks: 0, lists: 0 };
  const unexpected = await installApiFixture(page, request => {
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/revision') {
      state.marks++;
      return { body: { revision: state.revision } };
    }
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/anchored-sessions') {
      state.lists++;
      return { body: state.sessions };
    }
    return member(request);
  });
  await page.goto('/alice/app?tab=sessions&show=all');
  const all = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' }).getByRole('link', { name: /All sessions/ });
  await expect(all).toContainText('1');
  // Opening the tab reads the lists; what it read by the time it is at rest is where this test starts.
  await page.waitForLoadState('networkidle');
  const opened = { marks: state.marks, lists: state.lists };

  // The tab asks for the mark every few seconds. While the mark stays the
  // same nothing is read again, whatever the server holds by then.
  state.sessions = [summaries[0], later];
  await expect.poll(() => state.marks, { timeout: 20_000 }).toBeGreaterThanOrEqual(opened.marks + 2);
  expect(state.lists).toBe(opened.lists);
  await expect(all).toContainText('1');

  // The mark is another one: the lists are read again, once, and the tab shows what was stored.
  state.revision = '2.0.0';
  await expect(all).toContainText('2', { timeout: 20_000 });
  expect(state.lists).toBe(opened.lists + 1);
  const marks = state.marks;
  await expect.poll(() => state.marks, { timeout: 20_000 }).toBeGreaterThanOrEqual(marks + 2);
  expect(state.lists).toBe(opened.lists + 1);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('an open sessions tab that nobody uses asks for the mark less often, and at once when somebody comes back', async ({ page }) => {
  const errors = capturePageErrors(page);
  const member = fixture('member', []);
  const state = { revision: '1.0.0', marks: 0 };
  const unexpected = await installApiFixture(page, request => {
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/revision') {
      state.marks++;
      return { body: { revision: state.revision } };
    }
    return member(request);
  });
  /** How often the tab asks within a time in which nobody does anything. A step lets the answer of the one before come in. */
  const askedWithin = async (seconds: number) => {
    const before = state.marks;
    for (let at = 0; at < seconds; at += 3) {
      await page.clock.runFor(3_000);
      await page.evaluate(() => fetch('/api/v1/me').then(answer => answer.text()));
    }
    return state.marks - before;
  };
  await page.clock.install();
  await page.goto('/alice/app?tab=sessions&show=all');
  await expect(page.getByRole('navigation', { name: 'Sessions, branches and pull requests' }).getByRole('link', { name: /All sessions/ })).toBeVisible();
  await page.waitForLoadState('networkidle');
  await page.mouse.move(200, 200);
  expect(await askedWithin(30)).toBeGreaterThanOrEqual(9);

  // Nobody has used it for more than five minutes, then for more than half an hour.
  await page.clock.fastForward('06:00');
  await askedWithin(3);
  expect(await askedWithin(60)).toBeLessThanOrEqual(4);
  await page.clock.fastForward('30:00');
  await askedWithin(3);
  expect(await askedWithin(60)).toBeLessThanOrEqual(1);

  // Somebody comes back: the tab asks at once, and every few seconds from then on.
  const left = state.marks;
  await page.mouse.move(300, 300);
  await expect.poll(() => state.marks).toBe(left + 1);
  expect(await askedWithin(30)).toBeGreaterThanOrEqual(9);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a commit without a session says where it was pushed from, and the owner of a failing cxt is told', async ({ page }) => {
  const errors = capturePageErrors(page);
  const member = fixture('member', []);
  const commit = (letter: string, parent: string | undefined, head?: string) => ({
    sha: sha(letter), parents: parent ? [sha(parent)] : [], author_name: 'Alice', authored_at: at(10), committed_at: at(10), subject: `commit ${letter}`, ...(head ? { head: sha(head) } : {}),
  });
  const unexpected = await installApiFixture(page, request => {
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/anchored-sessions') return { body: [] };
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/remote-git') {
      return { body: { default_branch: 'main', synced_at: at(20), branches: [{ name: 'main', sha: sha('1') }], pulls: [],
        // The newest came with a push of its own; the two below it with one push; the oldest with none the server saw.
        commits: [commit('1', '2', '1'), commit('2', '3', '2'), commit('3', '4', '3'), commit('4', '5', '3'), commit('6', '5', '6'), commit('5', undefined)] } };
    }
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/push-origins') {
      return { body: {
        collectors: [
          { by: 'alice', machine: 'laptop', cxt_version: '1.2.3', heard_at: at(30), failing: true, run_error: 'the upload was refused', own: true },
          { by: 'bob', machine: 'desk', heard_at: at(5), failing: false, own: false },
        ],
        pushes: [
          { branch: 'main', sha: sha('1'), at: at(12), state: 'cxt_error', collector: 0, claimed_at: at(13) },
          { branch: 'main', sha: sha('2'), at: at(11), state: 'no_cxt' },
          { branch: 'main', sha: sha('3'), at: at(10), state: 'unknown', waiting: [1] },
          { branch: 'topic', sha: sha('6'), at: at(9), state: 'cxt', collector: 1, claimed_at: at(9) },
        ],
      } };
    }
    return member(request);
  });
  await page.goto('/alice/app?tab=sessions');
  const row = (letter: string) => page.locator(`[data-commit="${sha(letter)}"]`);
  await expect(row('1')).toContainText('No session');
  await expect(row('1').locator('[data-origin]')).toHaveText('cxt failed');
  await expect(row('2').locator('[data-origin]')).toHaveText('pushed without cxt');
  // Two commits that came with one push say the same.
  await expect(row('3').locator('[data-origin]')).toHaveText('origin not known yet');
  await expect(row('4').locator('[data-origin]')).toHaveText('origin not known yet');
  await expect(row('6').locator('[data-origin]')).toHaveText('no agent session');
  // A commit that came with no push the server saw says nothing more.
  await expect(row('5')).toContainText('No session');
  await expect(row('5').locator('[data-origin]')).toHaveCount(0);

  // The member whose cxt failed is told so, with what went wrong.
  const notice = page.locator('[data-own-collector="laptop"]');
  await expect(notice).toContainText('cxt on your computer laptop reported that its last run failed.');
  await expect(notice).toContainText('the upload was refused');
  await expect(notice).toContainText('cxt segments doctor');

  // The commit itself says it in a sentence.
  await row('1').click();
  const failed = page.locator('[data-origin-note="cxt_error"]');
  await expect(failed).toContainText('alice · laptop');
  await expect(failed).toContainText('failed on every run since');
  await expect(failed).toContainText('the upload was refused');
  await row('2').click();
  await expect(page.locator('[data-origin-note="no_cxt"]')).toContainText('a computer where cxt does not run');
  await row('4').click();
  await expect(page.locator('[data-origin-note="unknown"]')).toContainText('bob · desk');
  await row('6').click();
  await expect(page.locator('[data-origin-note="cxt"]')).toContainText('bob · desk');
  await row('5').click();
  await expect(page.locator('[data-origin-note]')).toHaveCount(0);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a commit that many computers may have pushed names two of them, and lists all in a fold', async ({ page }) => {
  const errors = capturePageErrors(page);
  const member = fixture('member', []);
  const ids = ['a', 'b', 'c', 'd', 'e'].map(letter => letter.repeat(20));
  const names: Record<string, string> = {};
  let visitor = false;
  const unexpected = await installApiFixture(page, request => {
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/anchored-sessions') return { body: [] };
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/remote-git') {
      return { body: { default_branch: 'main', synced_at: at(20), branches: [{ name: 'main', sha: sha('1') }], pulls: [],
        commits: [{ sha: sha('1'), parents: [], author_name: 'Alice', authored_at: at(10), committed_at: at(10), subject: 'commit 1', head: sha('1') }] } };
    }
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/push-origins') {
      const collectors = ids.map((id, number) => ({ heard_at: at(number), failing: false, own: false, ...(visitor ? {} : { id, by: number === 3 ? 'bob' : 'alice', own: number !== 3, cloud: `01Cloud${number}`, name: names[id] }) }));
      return { body: { collectors, pushes: [{ branch: 'main', sha: sha('1'), at: at(12), state: 'no_cxt', silent: [0, 1, 2, 3, 4] }] } };
    }
    if (request.method === 'PUT' && request.pathname === `/api/v1/repos/repo/collectors/${ids[2]}/name`) {
      names[ids[2]] = (request.body as { name: string }).name;
      return { body: request.body };
    }
    return member(request);
  });
  await page.goto(`/alice/app?tab=sessions&commit=${sha('1')}`);
  const note = page.locator('[data-origin-note="no_cxt_silent"]');
  // The one heard last was in use nearest to the push.
  await expect(note).toContainText('since: alice · Cloud session 01Cloud4, bob · Cloud session 01Cloud3 and 3 more.');
  await expect(note).not.toContainText('01Cloud2');
  const fold = page.locator('[data-origin-computers="5"]');
  await expect(page.getByRole('button', { name: 'Rename' })).toHaveCount(0);
  await fold.getByText('All 5 computers').click();
  await expect(fold.locator('li')).toHaveCount(5);
  await expect(fold.locator('li').nth(1)).toContainText('Cloud session 01Cloud3 of bob · last heard');
  // The reader's own are renamed in the list, which stays open.
  await expect(fold.getByRole('button', { name: 'Rename' })).toHaveCount(4);
  const own = fold.locator(`li:has([data-collector="${ids[2]}"])`);
  await own.getByRole('button', { name: 'Rename' }).click();
  await own.getByLabel('Name for this computer').fill('Search work');
  await own.getByRole('button', { name: 'Save' }).click();
  await expect(own.locator('strong')).toHaveText('Search work');
  await expectNoAxeViolations(page, 'the list of computers');

  // A visitor is told of no computer whose it is: there is nothing to list.
  visitor = true;
  await page.reload();
  await expect(note).toContainText("since: a member's computer and 4 more.");
  await expect(page.locator('[data-origin-computers]')).toHaveCount(0);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

/** A repository whose newest pushes wait for two computers: the reader's own laptop, and another member's cloud session. */
function waitingFixture(role: string) {
  const laptop = 'a'.repeat(20);
  const cloud = 'b'.repeat(20);
  const state = {
    days: 3, stopped: [] as string[], names: {} as Record<string, string>, writes: [] as { method: string; pathname: string; body?: unknown }[],
  };
  const commit = (letter: string, head: string) => ({ sha: sha(letter), parents: [], author_name: 'Alice', authored_at: at(10), committed_at: at(10), subject: `commit ${letter}`, head: sha(head) });
  const member = fixture(role, []);
  const responder = (request: { method: string; pathname: string; searchParams: URLSearchParams; body?: unknown }) => {
    const collector = request.pathname.match(/^\/api\/v1\/repos\/repo\/collectors\/([0-9a-f]{20})\/(stop-waiting|name)$/);
    if (collector && request.method === 'POST' && collector[2] === 'stop-waiting') {
      state.writes.push(request);
      state.stopped.push(collector[1]);
      return { body: { stopped: true } };
    }
    if (collector && request.method === 'PUT' && collector[2] === 'name') {
      state.writes.push(request);
      state.names[collector[1]] = (request.body as { name: string }).name;
      return { body: request.body };
    }
    if (request.method === 'PUT' && request.pathname === '/api/v1/repos/repo/push-origins/wait') {
      state.writes.push(request);
      state.days = (request.body as { wait_days: number }).wait_days;
      return { body: { wait_days: state.days } };
    }
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/anchored-sessions') return { body: [] };
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/remote-git') {
      return { body: { default_branch: 'main', synced_at: at(20), branches: [{ name: 'main', sha: sha('1') }], pulls: [],
        commits: [commit('1', '1'), commit('2', '2'), commit('3', '3')] } };
    }
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/push-origins') {
      // Once the wait for both computers is stopped, the pushes wait no more, and name them as silent.
      const waiting = [laptop, cloud].map((id, index) => state.stopped.includes(id) ? -1 : index).filter(index => index >= 0);
      const pushes = [sha('1'), sha('2')].map((head, index) => waiting.length > 0
        ? { branch: 'main', sha: head, at: at(12 - index), state: 'unknown', waiting, wait_until: `2031-01-0${5 - index}T03:00:00Z` }
        : { branch: 'main', sha: head, at: at(12 - index), state: 'no_cxt', silent: [0, 1] });
      return { body: {
        wait_days: state.days,
        collectors: [
          { id: laptop, by: 'alice', machine: 'laptop', name: state.names[laptop] || undefined, heard_at: at(5), failing: false, own: true, stopped: state.stopped.includes(laptop) },
          { id: cloud, by: 'bob', cloud: '01Synthe', short_lived: true, heard_at: at(6), failing: false, own: false, stopped: state.stopped.includes(cloud) },
        ],
        pushes: [...pushes, { branch: 'main', sha: sha('3'), at: at(9), state: 'no_cxt' }],
      } };
    }
    return member(request);
  };
  return { state, responder, laptop, cloud };
}

test('the Waiting section lists what waits, stops the wait for a computer, names one, and sets how long', async ({ page }) => {
  const errors = capturePageErrors(page);
  const { state, responder, laptop, cloud } = waitingFixture('owner');
  const unexpected = await installApiFixture(page, responder);
  await page.goto('/alice/app?tab=sessions');
  // The commit rows say what waits, and the Waiting item below On Hold counts the pushes.
  await expect(page.locator(`[data-commit="${sha('1')}"] [data-origin]`)).toHaveText('origin not known yet');
  await expect(page.locator(`[data-commit="${sha('3')}"] [data-origin="no_cxt"]`)).toHaveText('pushed without cxt');
  const nav = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' });
  const item = page.locator('[data-nav="waiting"]');
  const items = nav.locator('.app-side-item');
  await expect(items.nth(1)).toContainText('On Hold');
  await expect(items.nth(2)).toHaveAttribute('data-nav', 'waiting');
  await expect(item.locator('.ds-count [aria-hidden]')).toHaveText('2');
  await expect(item.locator('.ds-count')).toContainText('2 pushes wait');
  await expect(item).not.toHaveAttribute('aria-current', 'page');
  // The Waiting panel is no longer above every view: it is the Waiting item's own.
  await expect(page.getByRole('region', { name: /Waiting/ })).toHaveCount(0);
  await expect(nav).toBeVisible();
  await item.click();
  await expect(page).toHaveURL(new URL('/alice/app?tab=sessions&show=waiting', origin).href);
  await expect(item).toHaveAttribute('aria-current', 'page');
  const section = page.getByRole('region', { name: /Waiting/ });
  await expect(section).toBeVisible();
  await expect(section.locator('[data-waiting-commit]')).toHaveCount(2);
  await expect(section.locator(`[data-waiting-commit="${sha('1')}"]`)).toContainText('wait ends');
  // The computers it waits for: the laptop by its machine, the cloud session by its short identifier, with whose each is.
  const own = section.locator(`li[data-collector="${laptop}"]`);
  const theirs = section.locator(`li[data-collector="${cloud}"]`);
  await expect(own).toContainText('laptop');
  await expect(own).toContainText('of alice');
  await expect(own).toContainText('last heard');
  await expect(theirs).toContainText('Cloud session 01Synthe');
  await expect(theirs).toContainText('short-lived');

  // The owner renames their own laptop; another member's computer offers no rename.
  await expect(theirs.getByRole('button', { name: 'Rename' })).toHaveCount(0);
  await own.getByRole('button', { name: 'Rename' }).click();
  await own.getByLabel('Name for this computer').fill('  Home laptop ');
  await own.getByRole('button', { name: 'Save' }).click();
  await expect(section.locator(`li[data-collector="${laptop}"]`)).toContainText('Home laptop');
  expect(state.writes.at(-1)).toMatchObject({ method: 'PUT', pathname: `/api/v1/repos/repo/collectors/${laptop}/name`, body: { name: 'Home laptop' } });

  // The slider: arrow keys move it a day at a time, and it is saved once it rests.
  const slider = section.getByRole('slider', { name: 'How long a push waits' });
  await expect(slider).toHaveValue('3');
  await expect(section.locator('output')).toHaveText('3 days');
  await slider.focus();
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('ArrowRight');
  await expect(section.locator('output')).toHaveText('5 days');
  await expect.poll(() => state.days).toBe(5);
  expect(state.writes.filter(write => write.pathname.endsWith('/push-origins/wait'))).toHaveLength(1);
  await page.keyboard.press('Home');
  await expect(section.locator('output')).toHaveText('Does not wait');
  await expect.poll(() => state.days).toBe(0);

  // Stopping the wait: the owner may for anyone's computer. Once nothing waits, the section goes, and the commits say
  // honestly that no cxt reported them, naming the computers that stayed silent.
  await theirs.getByRole('button', { name: 'Stop waiting' }).click();
  await expect(section.locator(`li[data-collector="${cloud}"]`)).toHaveCount(0);
  await section.locator(`li[data-collector="${laptop}"]`).getByRole('button', { name: 'Stop waiting' }).click();
  await expect(page.getByRole('region', { name: /Waiting/ })).toHaveCount(0);
  await expect(item.locator('.ds-count')).toContainText('0');
  expect(state.stopped).toEqual([cloud, laptop]);
  await page.locator('.app-tabs').getByRole('link', { name: 'Sessions', exact: true }).click();
  await expect(page.locator(`[data-commit="${sha('1')}"] [data-origin]`)).toHaveText('no cxt reported it');
  await page.locator(`[data-commit="${sha('1')}"]`).click();
  const note = page.locator('[data-origin-note="no_cxt_silent"]');
  await expect(note).toContainText('alice · Home laptop');
  await expect(note).toContainText('bob · Cloud session 01Synthe');
  await expect(note).toContainText('may have come from one of them');
  await expect(note).not.toContainText('does not run');

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a member reads how long a push waits, stops the wait only for their own computer, and the section fits a phone', async ({ page }) => {
  const errors = capturePageErrors(page);
  await page.setViewportSize({ width: 360, height: 760 });
  const { state, responder, laptop, cloud } = waitingFixture('member');
  const unexpected = await installApiFixture(page, responder);
  await page.goto('/alice/app?tab=sessions&show=waiting');
  const section = page.getByRole('region', { name: /Waiting/ });
  await expect(section).toBeVisible();
  const slider = section.getByRole('slider', { name: 'How long a push waits' });
  await expect(slider).toBeDisabled();
  await expect(section).toContainText('Only owners and maintainers of the repository can change this.');
  await expect(section.locator(`li[data-collector="${cloud}"]`).getByRole('button', { name: 'Stop waiting' })).toHaveCount(0);
  await section.locator(`li[data-collector="${laptop}"]`).getByRole('button', { name: 'Stop waiting' }).click();
  await expect.poll(() => state.stopped).toEqual([laptop]);
  await expect(section.locator(`li[data-collector="${laptop}"]`)).toHaveCount(0);
  // Nothing in the section is wider than the phone.
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow).toBeLessThanOrEqual(0);
  const box = await section.boundingBox();
  expect(box && box.x >= 0 && box.x + box.width <= 360).toBeTruthy();
  expect(state.writes.filter(write => write.pathname.endsWith('/push-origins/wait'))).toHaveLength(0);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('while nothing waits, everyone reads how long a push would wait, and a maintainer brings 0 days back up', async ({ page }) => {
  const errors = capturePageErrors(page);
  const { state, responder } = waitingFixture('maintainer');
  // Both computers were stopped: nothing waits.
  state.stopped = ['a'.repeat(20), 'b'.repeat(20)];
  const unexpected = await installApiFixture(page, responder);
  await page.goto('/alice/app?tab=sessions&show=waiting');
  await expect(page.getByRole('region', { name: /Waiting/ })).toHaveCount(0);
  const line = page.locator('[data-wait-line]');
  await expect(line).toContainText('Nothing is waiting · a push without a session waits up to 3 days');
  // Set to 0: nothing will ever wait, and the line still offers the change.
  await line.getByText('Change').click();
  const slider = line.getByRole('slider', { name: 'How long a push waits' });
  await slider.focus();
  await page.keyboard.press('Home');
  await expect.poll(() => state.days).toBe(0);
  await expect(page.locator('[data-wait-line="0"]')).toContainText('does not wait for cxt to report it');
  // The change stays open after it was saved: the same slider raises it again.
  const again = page.locator('[data-wait-line]').getByRole('slider', { name: 'How long a push waits' });
  await again.focus();
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('ArrowRight');
  await expect.poll(() => state.days).toBe(2);
  await expect(page.locator('[data-wait-line="2"]')).toContainText('waits up to 2 days');

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a member reads the wait line without a way to change it, and an archived repository offers no action', async ({ page }) => {
  const errors = capturePageErrors(page);
  const { state, responder, laptop } = waitingFixture('member');
  state.stopped = ['a'.repeat(20), 'b'.repeat(20)];
  let unexpected = await installApiFixture(page, responder);
  await page.goto('/alice/app?tab=sessions&show=waiting');
  await expect(page.locator('[data-wait-line]')).toContainText('waits up to 3 days');
  await expect(page.locator('[data-wait-line]').getByText('Change')).toHaveCount(0);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);

  // The same pushes waiting, in an archived repository owned by the reader: nothing can be stopped, renamed or changed.
  const archived = waitingFixture('owner');
  unexpected = await installApiFixture(page, request => {
    if (request.method === 'GET' && request.pathname === '/api/v1/repositories') {
      return { body: [{ id: 'repository', name: 'app', slug: 'app', owner_username: 'alice', visibility: 'private', effective_role: 'owner', archived: true }] };
    }
    return archived.responder(request);
  });
  await page.goto('/alice/app?tab=sessions&show=waiting');
  const section = page.getByRole('region', { name: /Waiting/ });
  await expect(section).toBeVisible();
  await expect(section.locator(`li[data-collector="${laptop}"]`)).toContainText('laptop');
  await expect(section.getByRole('button', { name: 'Stop waiting' })).toHaveCount(0);
  await expect(section.getByRole('button', { name: 'Rename' })).toHaveCount(0);
  await expect(section.getByRole('slider', { name: 'How long a push waits' })).toBeDisabled();
  expect(archived.state.writes).toEqual([]);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a member is told that the repository is not connected to GitHub and where a maintainer connects it', async ({ page }) => {
  const errors = capturePageErrors(page);
  const connectAt = 'https://example.test/connect/github';
  const state = { role: 'member', revision: '1.0.0', connection: { state: 'not_connected', connect_url: connectAt } as { state: string; connect_url?: string }, asked: 0 };
  const unexpected = await installApiFixture(page, request => {
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/revision') return { body: { revision: state.revision } };
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/github-connection') {
      state.asked++;
      return { body: state.connection };
    }
    return fixture(state.role, [], true)(request);
  });
  await page.goto('/alice/app?tab=sessions&show=all');
  const notice = page.locator('[data-github-connection]');
  await expect(notice).toContainText('CXTHub is not connected to this repository on GitHub');
  await expect(notice).toHaveAttribute('data-github-connection', 'not_connected');
  // A member cannot connect it, and is told whom to ask; a maintainer is given the way there.
  await expect(notice).toContainText('Ask a maintainer of the repository to connect it.');
  await expect(notice.getByRole('link', { name: 'Connect GitHub' })).toHaveCount(0);
  state.role = 'maintainer';
  await page.reload();
  await expect(notice.getByRole('link', { name: 'Connect GitHub' })).toHaveAttribute('href', connectAt);
  state.role = 'member';

  // The answer is read again with everything else the tab shows: once the
  // repository is connected, the notice goes. A server without a GitHub App
  // has nothing to connect, and says nothing either.
  for (const [step, connection] of [{ state: 'connected', connect_url: connectAt }, { state: 'not_connected', connect_url: connectAt }, { state: 'not_configured' }].entries()) {
    state.connection = connection;
    state.revision = `${step + 2}.0.0`;
    await expect(notice).toHaveCount(connection.state === 'not_connected' ? 1 : 0, { timeout: 20_000 });
  }

  // One who only views the repository is not told, and the server is not asked for them.
  state.role = 'viewer';
  state.connection = { state: 'not_connected', connect_url: connectAt };
  const asked = state.asked;
  await page.reload();
  await expect(page.getByText('Sessions are shown as far as they are pushed.')).toBeVisible();
  await page.waitForLoadState('networkidle');
  expect(state.asked).toBe(asked);
  await expect(notice).toHaveCount(0);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('On Hold counts only what the caller can open, also beside hundreds of sub-sessions opened with their parent', async ({ page }) => {
  const errors = capturePageErrors(page);
  const reads: string[] = [];
  const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
  const DAY = 24 * 60;
  const base = { provider: 'claude', revision: 1, body_hash: hash, records: 4, commands: 1, content: true, updated_at: minutesAgo(1), uploader: 'member' };
  const commit = (letter: string, segment: number, minutes: number, subject: string, pushed = false) =>
    ({ sha: sha(letter), segment_no: segment, rule: 'printed-number', subject, created_at: minutesAgo(minutes), on_remote: pushed, open: pushed });
  const part = (ended: number, open: 'whole' | 'none') => ({ commands: 1, started_at: minutesAgo(ended + 5), ended_at: minutesAgo(ended), unplaced: false, places: [], open });
  const sub = (id: string, segment: number, open: boolean, started: number) => ({ ...base, session_id: id, sub: true, parent: 'root-session', segments: 0, commits: [],
    started_at: minutesAgo(started), spawned_in: { segment_no: segment, rule: 'start-time', open }, uncommitted: part(started - 30, open ? 'whole' : 'none') });
  // A sub-session that passed through a branch of its own. No push of that branch opens it: it opens with its parent's
  // commit, and waits with it.
  const ownBranch = { ...sub('sub-own-branch', 4, false, 2 * DAY),
    uncommitted: { ...part(2 * DAY - 30, 'none'), places: [{ worktree: 'app', branch: 'claude/own', rule: 'recorded-by-tool' }] } };
  const listed = [
    // A commit set aside three weeks ago, two that are pushed, one that is not, and the part still being worked on. The
    // remote read lists none of them.
    { ...base, session_id: 'root-session', sub: false, segments: 4, started_at: minutesAgo(25 * DAY), ended_at: minutesAgo(5),
      commits: [commit('5', 1, 20 * DAY, 'Set the old idea aside'), commit('6', 2, 10 * DAY, 'Ship the printer', true), commit('7', 3, 5 * DAY, 'Ship the formatter', true),
        commit('8', 4, 2 * DAY, 'Draft the printer')], uncommitted: part(5, 'none') },
    // Four hundred sub-sessions spawned where their parent is pushed, three where it is not.
    ...Array.from({ length: 400 }, (_, at) => sub(`sub-open-${at}`, at % 2 ? 2 : 3, true, 9 * DAY - at)),
    ...Array.from({ length: 3 }, (_, at) => sub(`sub-waiting-${at}`, 4, false, 3 * DAY - at)),
    ownBranch,
    // Forty-five sessions not pushed for a month.
    ...Array.from({ length: 45 }, (_, at) => ({ ...base, session_id: `old-session-${at}`, sub: false, segments: 0, commits: [], started_at: minutesAgo((31 + at) * DAY),
      uncommitted: part((30 + at) * DAY, 'none') })),
  ];
  const answer = fixture('member', reads, true);
  const unexpected = await installApiFixture(page, request => (decodeURIComponent(request.pathname) === '/api/v1/repos/repo/anchored-sessions' && request.method === 'GET'
    ? { body: listed } : answer(request)));

  await page.goto('/alice/app?tab=sessions&show=held');
  const nav = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' });
  await expect(nav.getByRole('link', { name: /^On Hold/ }).locator('.ds-count')).toHaveText('1');
  const held = page.getByRole('region', { name: 'On Hold' });
  await expect(held).toContainText('Your work the team cannot read yet.');
  await expect(held).toContainText('Work not committed yet opens once it is committed and that commit is pushed');
  // Nothing on the list says that a push of a branch opens a part after the last commit.
  await expect(held).not.toContainText(/push of/);
  const cards = held.locator(':scope > ul.anchor-held > li');
  await expect(cards).toHaveCount(1);
  const card = cards.first();
  await expect(card.locator('[data-held-commit]')).toHaveCount(1);
  await expect(card.locator(`[data-held-commit="${sha('8')}"]`)).toContainText('Draft the printer');
  await expect(card.locator('[data-held-part="claude:root-session"]')).toContainText('still working');
  await expect(held).not.toContainText(/Ship the (printer|formatter)/);
  // No sub-session is an item of its own, not even the one on a branch of its own.
  await expect(held.locator('[data-held-part^="claude:sub-"]')).toHaveCount(0);
  // The sub-sessions that wait with the commit sit under it, folded away.
  const subs = card.locator('[data-held-subs]');
  await expect(subs.locator('summary')).toHaveText('4 sub-sessions wait with this and open with it');
  await expect(subs.locator('.anchor-sub > li').first()).toBeHidden();
  await subs.locator('summary').click();
  await expect(subs.locator('.anchor-sub > li')).toHaveCount(4);
  // What was set aside is folded away and paged: the commit and the 45 old parts, 20 root sessions at a time, each
  // button naming how many it shows.
  const stale = held.locator('[data-held="stale"]');
  await expect(stale.locator('summary').first()).toHaveText('Set aside for 14 days or more 46');
  await expect(stale.locator(':scope > ul.anchor-held > li').first()).toBeHidden();
  await stale.locator('summary').first().click();
  await expect(stale.locator(':scope > ul.anchor-held > li')).toHaveCount(20);
  await expect(stale.locator(':scope > ul.anchor-held > li').first()).toContainText('Set the old idea aside');
  await stale.getByRole('button', { name: 'Show 20 more' }).click();
  await expect(stale.locator(':scope > ul.anchor-held > li')).toHaveCount(40);
  await stale.getByRole('button', { name: 'Show 6 more' }).click();
  await expect(stale.locator(':scope > ul.anchor-held > li')).toHaveCount(46);
  await expect(held.locator('[data-held="stuck"]')).toHaveCount(0);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('On Hold counts a part once its last record is an hour old, while the page stays open and reads nothing new', async ({ page }) => {
  const errors = capturePageErrors(page);
  // The page's clock starts at this machine's time and runs on; the test moves it forward.
  await page.clock.install();
  const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
  // A session on no branch whose last record is 50 minutes old: still being worked on, so not counted yet.
  const listed = [{ provider: 'claude', session_id: 'root-session', sub: false, revision: 1, body_hash: hash, records: 4, commands: 1, segments: 0, content: true,
    updated_at: minutesAgo(49), uploader: 'member', started_at: minutesAgo(60), ended_at: minutesAgo(50), commits: [],
    uncommitted: { commands: 1, started_at: minutesAgo(55), ended_at: minutesAgo(50), unplaced: true, places: [], open: 'none' } }];
  const answer = fixture('member', [], true);
  let lists = 0;
  const unexpected = await installApiFixture(page, request => {
    if (decodeURIComponent(request.pathname) !== '/api/v1/repos/repo/anchored-sessions' || request.method !== 'GET') return answer(request);
    lists++;
    return { body: listed };
  });

  await page.goto('/alice/app?tab=sessions&show=held');
  const badge = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' }).getByRole('link', { name: /^On Hold/ }).locator('.ds-count');
  const part = page.getByRole('region', { name: 'On Hold' }).locator('[data-held-part="claude:root-session"]');
  await expect(badge).toHaveText('0');
  await expect(part).toHaveAttribute('data-held-class', 'in-progress');
  await expect(part).toContainText('still working');
  const read = lists;

  // Eleven minutes on, its last record is an hour old: it counts, and waits to be committed and pushed. The tab reads
  // the list again in that time, which brings the same sessions.
  await page.clock.fastForward('11:00');
  await expect(badge).toHaveText('1');
  await expect(part).toHaveAttribute('data-held-class', 'waiting');
  await expect(part).not.toContainText('still working');
  expect(lists).toBeLessThanOrEqual(read + 1);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('the page of one\'s own session says that teammates cannot read what follows its last commit, once the work rests', async ({ page }) => {
  const errors = capturePageErrors(page);
  await page.clock.install();
  // The session's last record is 50 minutes old: it counts as being worked on.
  const ended = new Date(Date.now() - 50 * 60_000).toISOString();
  const listed = [{ ...summaries[0], uncommitted: { ...summaries[0].uncommitted, started_at: ended, ended_at: ended, open: 'none' } }];
  const whole = { ...session, body: { ...session.body, uncommitted: { ...session.body.uncommitted, turns: [{ first_ordinal: 4, first_event: 25 }] } } };
  const members = [{ repository_id: 'repository', user_id: 'member', role: 'member' }, { repository_id: 'repository', user_id: 'mina-id', role: 'member' }];
  const answer = fixture('member', [], true);
  const unexpected = await installApiFixture(page, request => {
    if (request.method !== 'GET') return answer(request);
    if (request.pathname === '/api/v1/repositories/repository/members') return { body: members };
    if (request.pathname === '/api/v1/repos/repo/anchored-sessions') return { body: listed };
    if (request.pathname === '/api/v1/repos/repo/anchored-sessions/claude/parent-session') return { body: whole };
    return answer(request);
  });

  await page.goto('/alice/app?tab=sessions&session=claude%3Aparent-session&segment=2');
  const row = page.getByRole('region', { name: 'Segments' }).getByRole('listitem').filter({ hasText: 'After the last commit' });
  const divider = page.locator('h4.anchor-divider[data-part="rest"]');
  const notice = page.locator('.anchor-rest-notice');
  await expect(row).toContainText('1 command');
  await expect(row.locator('.ds-b')).toHaveText(['only you']);
  await expect(divider).toHaveText('After the last commit · only you');
  await expect(notice).toHaveCount(0);

  // Eleven minutes on, on the same page: the work rests, and what opens it is said, with a link to the part.
  await page.clock.fastForward('11:00');
  await expect(notice).toHaveText('After the last commit: Teammates cannot read this part. They can once this session commits and you push. You can also write a note at the last commit.');
  await expect(row.locator('.ds-b')).toHaveText(['only you']);
  await notice.getByRole('link', { name: 'After the last commit' }).click();
  await expect(page).toHaveURL(/&segment=rest$/);
  await expect(page.locator('h4.anchor-divider')).toHaveText(['After the last commit · only you']);

  // The other way out leads to the page of the last commit, and back.
  await notice.getByRole('link', { name: 'You can also write a note at the last commit.' }).click();
  await expect(page).toHaveURL(new RegExp(`commit=${sha('c')}`));
  await expect(page.getByRole('article').getByRole('heading', { level: 2, name: 'Fix the parser tests' })).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(/&segment=rest$/);

  // In Korean on a phone it takes the lines it needs, and nothing is wider than the screen.
  await page.setViewportSize({ width: 375, height: 812 });
  for (const [language, texts] of [['en', en], ['ko', ko]] as const) {
    await changeLanguage(page, language);
    await expect(notice).toHaveText(`${texts.anchored.afterLastCommit}: ${texts.anchored.restHeld} ${texts.anchored.restNote}`);
    await expect(divider).toHaveText(`${texts.anchored.afterLastCommit} · ${texts.anchored.heldOnlyYou}`);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
  }

  // Where nobody else has access, nobody has to be told.
  members.pop();
  await page.reload();
  await expect(page.locator('h4.anchor-divider')).toHaveText([/^After the last commit$/]);
  await expect(notice).toHaveCount(0);
  await expect(row.locator('.ds-b')).toHaveCount(0);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

const CLOUD = 'https://claude.ai/code/session_01Synthetic';
const LONG_NAME = 'Read every table of the settings file, also the nested ones that a much older version wrote in another order';
/** The parent session was worked in the cloud and is named by a long subject; its last part was worked on a computer. */
function cloudFixture(others: unknown[] = []) {
  const cloud = { kind: 'cloud', session: CLOUD };
  const [parent] = summaries;
  const named = { ...parent, commits: parent.commits.map((commit) => ({ ...commit, origin: cloud, ...(commit.sha === sha('c') ? { subject: LONG_NAME } : {}) })) };
  const whole = { ...session, body: { ...session.body, segments: session.body.segments.map((segment) => ({ ...segment, origin: cloud })), uncommitted: { ...session.body.uncommitted, origin: { kind: 'local' } } } };
  const base = fixture('member', [], true);
  return (request: { method: string; pathname: string; searchParams: URLSearchParams }) => {
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/anchored-sessions') return { body: [named, ...others] };
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/anchored-sessions/claude/parent-session') return { body: whole };
    return base(request);
  };
}

test('a cloud session goes by its name: in the graph, at a commit, and once above the segments of the session', async ({ page }) => {
  const errors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, cloudFixture());
  for (const width of [1440, 375]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/alice/app?tab=sessions');
    const place = page.locator(`[data-commit="${sha('b')}"] [data-origin="cloud"]`);
    await expect(place).toHaveText(LONG_NAME);
    // One line, cut at its end; the row is a link, so the name is none.
    const cut = await place.evaluate((el) => ({ over: el.scrollWidth > el.clientWidth, lines: el.getClientRects().length, high: el.clientHeight, line: parseFloat(getComputedStyle(el).lineHeight) }));
    expect(cut.over).toBe(true);
    expect(cut.high).toBeLessThan(cut.line * 1.5);
    await expect(place.locator('a')).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await page.goto(`/alice/app?tab=sessions&commit=${sha('b')}`);
    await expect(page.locator('.ds-segsw-row .ds-segsw-name')).toHaveText(LONG_NAME);
    await expect(page.locator('.ds-segsw-row [data-origin]')).toHaveCount(0);
    await page.getByText('About this segment').click();
    await expect(page.locator('.anchor-facts').getByRole('link', { name: LONG_NAME })).toHaveAttribute('href', CLOUD);
    await page.goto('/alice/app?tab=sessions&session=claude%3Aparent-session');
    const parts = page.getByRole('region', { name: 'Segments', exact: true });
    await expect(parts.locator('.anchor-parts-place')).toHaveText(`Worked in: ${LONG_NAME}`);
    await expect(parts.getByRole('link', { name: LONG_NAME })).toHaveCount(1);
    await expect(parts.getByRole('link', { name: LONG_NAME })).toHaveAttribute('title', /opens only for the session's owner/);
    // Only the part that was worked elsewhere says so again.
    await expect(parts.locator('li [data-origin]')).toHaveText(['Claude Code on a computer']);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('at a commit of several sessions, and at the commit that names the session, the graph keeps the kind of place', async ({ page }) => {
  const other = { ...summaries[0], session_id: 'other-session', commits: [{ sha: sha('b'), segment_no: 1, rule: 'printed-number', subject: 'Fix the parser', created_at: at(20), origin: { kind: 'cloud' } }], uncommitted: undefined, segments: 1 };
  await installApiFixture(page, cloudFixture([other]));
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto('/alice/app?tab=sessions');
  await expect(page.locator(`[data-commit="${sha('b')}"] [data-origin]`)).toHaveText(['Cloud session']);
  await expect(page.locator(`[data-commit="${sha('a')}"] [data-origin]`)).toHaveText([LONG_NAME]);
  // The remote calls this commit by another subject than the report does, so the name is still news here.
  await expect(page.locator(`[data-commit="${sha('c')}"] [data-origin]`)).toHaveCount(1);
});

test('a note being written stays when a session explains its commit meanwhile, and a link or another note asks first', async ({ page }) => {
  const errors = capturePageErrors(page);
  const member = fixture('member', [], true);
  const state = { revision: '1.0.0', explained: false };
  const explaining = { ...summaries[0], session_id: 'later-session', uncommitted: undefined, commits: [{ sha: sha('d'), segment_no: 1, rule: 'printed-number', subject: 'Quiet change', created_at: at(30) }] };
  const unexpected = await installApiFixture(page, request => {
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/revision') return { body: { revision: state.revision } };
    if (request.method === 'GET' && request.pathname === '/api/v1/repos/repo/anchored-sessions' && state.explained) return { body: [...summaries, explaining] };
    // What the session and its commit hold does not matter here: they answer as those of the first commit do.
    return member({ ...request, pathname: request.pathname.replace('later-session', 'parent-session').replace(`anchored-commits/${sha('d')}`, `anchored-commits/${sha('b')}`) });
  });
  const notes = await stubNotes(page);
  notes.notes = [{ repo_id: 'repo', id: `note_${'9'.repeat(32)}`, target: { kind: 'commit', commit: sha('d') }, author: 'member', body: 'Applied by hand', created_at: at(31), updated_at: at(31) }];
  const detail = page.getByRole('region', { name: 'Selected item' });
  const text = detail.getByRole('textbox', { name: 'Note text' });
  const question = page.getByRole('dialog', { name: 'Leave without saving?', exact: true });
  const stay = async () => { await question.getByRole('button', { name: 'Stay here', exact: true }).click(); await expect(question).toHaveCount(0); };

  await page.goto(`/alice/app?tab=sessions&commit=${sha('d')}`);
  await detail.getByRole('button', { name: 'Write a note' }).click();
  await text.fill('Made on another computer');
  // Another note is not opened over it.
  await detail.getByRole('button', { name: 'Edit', exact: true }).click();
  await stay();
  await expect(text).toHaveValue('Made on another computer');

  // The older note goes and a session explains the commit: nothing is left here but what is being written.
  notes.notes = [];
  state.explained = true;
  state.revision = '2.0.0';
  await expect(page.locator(`[data-commit="${sha('d')}"]`)).not.toContainText('No session', { timeout: 20_000 });
  await expect(detail.locator('.anchor-note')).toHaveCount(0);
  await expect(text).toHaveValue('Made on another computer');
  await page.getByRole('link', { name: /^Members/ }).click();
  await stay();
  await expect(text).toHaveValue('Made on another computer');
  await page.getByRole('link', { name: /^Members/ }).click();
  await question.getByRole('button', { name: 'Leave without saving', exact: true }).click();
  await expect(page).toHaveURL(/tab=members/);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});
