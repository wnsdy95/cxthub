import assert from 'node:assert/strict';
import { anchoredPath, parseRoute, resolvedRepositoryTab, type AnchoredSelection } from '../src/route';

const repository = { id: 'repository-1', owner_username: 'alice', slug: 'cxthub' };
const sha = 'a'.repeat(40);
const selections: [AnchoredSelection | undefined, string][] = [
  [undefined, '/alice/cxthub?tab=sessions'],
  [{ kind: 'all' }, '/alice/cxthub?tab=sessions&show=all'],
  [{ kind: 'held' }, '/alice/cxthub?tab=sessions&show=held'],
  [{ kind: 'waiting' }, '/alice/cxthub?tab=sessions&show=waiting'],
  [{ kind: 'archived' }, '/alice/cxthub?tab=sessions&show=archived'],
  [{ kind: 'search', query: 'parser fix #7' }, '/alice/cxthub?tab=sessions&q=parser+fix+%237'],
  [{ kind: 'commit', sha }, `/alice/cxthub?tab=sessions&commit=${sha}`],
  [{ kind: 'commit', sha, base: 'b'.repeat(40) }, `/alice/cxthub?tab=sessions&commit=${sha}&base=${'b'.repeat(40)}`],
  [{ kind: 'commit', sha, base: sha }, `/alice/cxthub?tab=sessions&commit=${sha}&base=${sha}`],
  [{ kind: 'branch', name: 'feature/login page' }, '/alice/cxthub?tab=sessions&branch=feature%2Flogin+page'],
  [{ kind: 'worktree', name: 'app' }, '/alice/cxthub?tab=sessions&worktree=app'],
  [{ kind: 'pull', number: 571 }, '/alice/cxthub?tab=sessions&pull=571'],
  [{ kind: 'worktree', name: 'app', machine: 'work laptop' }, '/alice/cxthub?tab=sessions&worktree=app&machine=work+laptop'],
  [{ kind: 'session', provider: 'claude', id: '0f4b3c2a-1d5e' }, '/alice/cxthub?tab=sessions&session=claude%3A0f4b3c2a-1d5e'],
  [{ kind: 'session', provider: 'codex', id: 'thread_1', segment: 3 }, '/alice/cxthub?tab=sessions&session=codex%3Athread_1&segment=3'],
  [{ kind: 'session', provider: 'codex', id: 'thread_1', rest: true }, '/alice/cxthub?tab=sessions&session=codex%3Athread_1&segment=rest'],
  // A search hit leads to its message, and the address keeps how the conversation is shown.
  [{ kind: 'session', provider: 'claude', id: 'abc', segment: 6, event: 4120 }, '/alice/cxthub?tab=sessions&session=claude%3Aabc&segment=6&event=4120'],
  [{ kind: 'session', provider: 'claude', id: 'abc', event: 0, view: 'all' }, '/alice/cxthub?tab=sessions&session=claude%3Aabc&event=0&view=all'],
  [{ kind: 'session', provider: 'claude', id: 'abc', view: 'prompts' }, '/alice/cxthub?tab=sessions&session=claude%3Aabc&view=prompts'],
];
for (const [selection, path] of selections) {
  assert.equal(anchoredPath(repository, selection), path);
  const [pathname, search] = path.split('?');
  assert.deepEqual(parseRoute(pathname, `?${search}`), { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'sessions', ...(selection ? { anchored: selection } : {}) },
    `${path} reads back as the selection it was built from`);
}
assert.equal(anchoredPath({ id: 'repository-1', owner_username: '', slug: '' }, { kind: 'all' }), '/w/repository-1?tab=sessions&show=all');
assert.deepEqual(parseRoute('/w/repository-1', `?tab=sessions&commit=${sha}`), { kind: 'repositoryId', id: 'repository-1', tab: 'sessions', anchored: { kind: 'commit', sha } });

// A value that is not well formed selects nothing; it never reaches a request.
for (const search of [
  '?tab=sessions&commit=abc', `?tab=sessions&commit=${sha.toUpperCase()}`, '?tab=sessions&session=claude', '?tab=sessions&session=other:abc',
  '?tab=sessions&session=claude:a/b', `?tab=sessions&session=claude:${'x'.repeat(129)}`, '?tab=sessions&branch=', '?tab=sessions&worktree=a%0Ab', '?tab=sessions&show=everything', '?tab=sessions&q=', '?tab=sessions&q=%20%20', `?tab=sessions&q=${'x'.repeat(257)}`, '?tab=sessions&pull=0', '?tab=sessions&pull=1e3',
]) {
  assert.deepEqual(parseRoute('/alice/cxthub', search), { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'sessions' }, search);
}
assert.deepEqual(parseRoute('/alice/cxthub', '?tab=sessions&session=claude:abc&event=-1&view=chat'),
  { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'sessions', anchored: { kind: 'session', provider: 'claude', id: 'abc' } },
  'an event that is no index and a view that is the default are dropped');
assert.deepEqual(parseRoute('/alice/cxthub', '?tab=sessions&session=claude:abc&segment=0'),
  { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'sessions', anchored: { kind: 'session', provider: 'claude', id: 'abc' } }, 'segments are numbered from one');
assert.deepEqual(parseRoute('/alice/cxthub', `?tab=sessions&commit=${sha}&base=abc`),
  { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'sessions', anchored: { kind: 'commit', sha } }, 'a compare base that is not a commit number is dropped');
// The beginning of a commit's number opens the search for it; fewer than seven digits are not one.
for (const short of ['abc1234', 'ABC12345', 'a'.repeat(39)]) {
  assert.deepEqual(parseRoute('/alice/cxthub', `?tab=sessions&commit=${short}&base=${sha}`),
    { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'sessions', anchored: { kind: 'search', query: short } }, short);
}
for (const none of ['abc123', 'abc123g', 'a'.repeat(41)]) {
  assert.deepEqual(parseRoute('/alice/cxthub', `?tab=sessions&commit=${none}`), { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'sessions' }, none);
}
assert.deepEqual(parseRoute('/alice/cxthub', `?tab=sessions&base=${sha}`), { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'sessions' }, 'a base alone selects nothing');
assert.deepEqual(parseRoute('/alice/cxthub', `?tab=members&commit=${sha}`), { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'members' }, 'only the sessions tab holds a selection');
// The sessions tab is where an address without a tab leads, with its selection.
assert.deepEqual(parseRoute('/alice/cxthub', ''), { kind: 'repository', username: 'alice', slug: 'cxthub' });
assert.deepEqual(parseRoute('/alice/cxthub', `?commit=${sha}`), { kind: 'repository', username: 'alice', slug: 'cxthub', anchored: { kind: 'commit', sha } });
assert.equal(resolvedRepositoryTab(parseRoute('/alice/cxthub', '')), 'sessions');
assert.equal(resolvedRepositoryTab(parseRoute('/w/repository-1', '')), 'sessions');
assert.equal(resolvedRepositoryTab(parseRoute('/alice/cxthub', '?tab=settings')), 'settings');
assert.equal(resolvedRepositoryTab(parseRoute('/alice', '')), undefined);
// Addresses of the two tabs that no longer exist still lead somewhere: the earlier On Hold tab to the list of the
// same name inside the sessions tab, the earlier Context tab (and any tab name that is not known) to the sessions tab.
assert.deepEqual(parseRoute('/alice/cxthub', `?tab=onhold&commit=${sha}`), { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'sessions', anchored: { kind: 'held' } });
assert.deepEqual(parseRoute('/alice/cxthub', '?tab=context'), { kind: 'repository', username: 'alice', slug: 'cxthub' });
assert.deepEqual(parseRoute('/alice/cxthub', `?tab=context&commit=${sha}`), { kind: 'repository', username: 'alice', slug: 'cxthub', anchored: { kind: 'commit', sha } });
assert.deepEqual(parseRoute('/alice/cxthub', '?tab=unknown'), { kind: 'repository', username: 'alice', slug: 'cxthub' });
// The repository's details are a view of the sessions tab, and an open commit names the segment that is read.
for (const selection of [
  { kind: 'details' },
  { kind: 'commit', sha, segment: { provider: 'claude', id: 'abc', no: 2 }, view: 'prompts' },
  { kind: 'commit', sha, segment: { provider: 'codex', id: 'abc', no: 1 } },
] as AnchoredSelection[]) {
  const [path, search] = anchoredPath({ username: 'alice', slug: 'cxthub' }, selection).split('?');
  const route = parseRoute(path, `?${search}`);
  assert.deepEqual(route && 'anchored' in route ? route.anchored : undefined, selection);
}
for (const malformed of ['claude:abc', 'claude:abc:0', 'other:abc:1', '2']) {
  assert.deepEqual(parseRoute('/alice/cxthub', `?tab=sessions&commit=${sha}&segment=${malformed}&view=chat`),
    { kind: 'repository', username: 'alice', slug: 'cxthub', tab: 'sessions', anchored: { kind: 'commit', sha } }, malformed);
}
console.log('sessions tab routes: one selection in the address, read back exactly, malformed values dropped, earlier tab addresses still lead somewhere');
