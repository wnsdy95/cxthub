// The profile page's reads: the name in one request, and the heatmap asked before
// /me answers but kept under the viewer /me then names.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { QueryClient } from '@tanstack/react-query';
import { ApiError, api } from '../src/api.ts';
import { meQuery } from '../src/hooks.ts';
import { earlyTokenActivityQuery, sectionMayAsk, tokenActivityKey } from '../src/components/TokenActivity.tsx';

type Answer = { status?: number; body?: unknown; text?: string };

/** Answers fetch from `answer` while `run` runs, and lists what was asked, in order. */
async function withFetch<T>(answer: (path: string) => Answer | Promise<Answer>, run: (asked: string[]) => Promise<T>): Promise<T> {
  const asked: string[] = [];
  const original = globalThis.fetch;
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const path = String(input);
    asked.push(path);
    const reply = await answer(path);
    if (reply.text !== undefined) return new Response(reply.text, { status: reply.status ?? 200, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
    return new Response(JSON.stringify(reply.body ?? null), { status: reply.status ?? 200, headers: { 'Content-Type': 'application/json' } });
  }) as typeof fetch;
  try {
    return await run(asked);
  } finally {
    globalThis.fetch = original;
  }
}

const profile = { user: { name: 'Alice', username: 'alice', created_at: '2026-01-01T00:00:00Z' }, repositories: [] };
const organization = { id: 'org-1', name: 'Acme', slug: 'acme', created_at: '2026-01-01T00:00:00Z', repositories: [] };
const notFound: Answer = { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };
// What Go's router answers for a path no route has: a server from before the namespace read.
const noRoute: Answer = { status: 404, text: '404 page not found\n' };

test('a person is one request, and nothing is asked about organizations', async () => {
  await withFetch(() => ({ body: { kind: 'user', ...profile } }), async (asked) => {
    assert.deepEqual(await api.publicNamespace('alice'), { kind: 'user', ...profile });
    assert.deepEqual(asked, ['/api/v1/public/namespaces/alice']);
  });
});

test('an organization is one request too', async () => {
  await withFetch(() => ({ body: { kind: 'organization', ...organization } }), async (asked) => {
    assert.deepEqual(await api.publicNamespace('acme'), { kind: 'organization', ...organization });
    assert.deepEqual(asked, ['/api/v1/public/namespaces/acme']);
  });
});

test('a name nobody holds is the server not_found, with no older reads after it', async () => {
  await withFetch(() => notFound, async (asked) => {
    await assert.rejects(api.publicNamespace('nobody'), (error) => error instanceof ApiError && error.status === 404 && error.code === 'not_found');
    assert.deepEqual(asked, ['/api/v1/public/namespaces/nobody']);
  });
  // A server error is the page's error, not a reason to ask the older reads.
  await withFetch(() => ({ status: 500, body: { error: { code: 'internal', message: 'internal server error' } } }), async (asked) => {
    await assert.rejects(api.publicNamespace('alice'), (error) => error instanceof ApiError && error.status === 500);
    assert.equal(asked.length, 1);
  });
});

test('a server from before the namespace read is asked the two older reads, organization first', async () => {
  const older = (answers: Record<string, Answer>) => (path: string) => (path.includes('/public/namespaces/') ? noRoute : answers[path] ?? notFound);
  await withFetch(older({ '/api/v1/public/users/alice': { body: profile } }), async (asked) => {
    assert.deepEqual(await api.publicNamespace('alice'), { kind: 'user', ...profile });
    assert.deepEqual(asked, ['/api/v1/public/namespaces/alice', '/api/v1/public/organizations/alice', '/api/v1/public/users/alice']);
  });
  await withFetch(older({ '/api/v1/public/organizations/acme': { body: organization }, '/api/v1/public/users/acme': { body: profile } }), async () => {
    assert.deepEqual(await api.publicNamespace('acme'), { kind: 'organization', ...organization }, 'the organization, as the page has always shown it');
  });
  await withFetch(older({}), async (asked) => {
    await assert.rejects(api.publicNamespace('nobody'), (error) => error instanceof ApiError && error.status === 404);
    assert.equal(asked.length, 3);
  });
});

// --- The heatmap read sent before /me answers.

const TZ = 'Asia/Seoul';
const activity = { measure: 'output_tokens', view: 'uploader', tz: TZ, from: '2025-12-02', to: '2026-12-01', days: [{ date: '2026-11-30', tokens: 12 }], total: 12, hidden: false };
const alice = { id: 'alice-id', username: 'alice', name: 'Alice', email: 'alice@example.test' };
const isActivity = (path: string) => path.startsWith('/api/v1/public/users/alice/token-activity?');
const client = () => new QueryClient({ defaultOptions: { queries: { retry: false } } });

test('the heatmap is asked before /me answers, once, and kept under the account /me names', async () => {
  let answerMe!: () => void;
  const meAnswered = new Promise<void>((resolve) => (answerMe = resolve));
  await withFetch(async (path) => {
    if (path === '/api/v1/me') {
      await meAnswered;
      return { body: alice };
    }
    return isActivity(path) ? { body: activity } : notFound;
  }, async (asked) => {
    const queries = client();
    // The page's own /me (Root) and the early read run at once: still one /me.
    const me = queries.fetchQuery(meQuery);
    const early = queries.fetchQuery(earlyTokenActivityQuery(queries, 'alice', TZ));
    await new Promise((resolve) => setTimeout(resolve, 10));
    assert.equal(asked.filter(isActivity).length, 1, 'asked while /me has not answered');
    assert.equal(queries.getQueryData(tokenActivityKey('alice', TZ, undefined)), undefined);
    answerMe();
    await me;
    assert.equal(await early, 'alice-id');
    assert.deepEqual(asked.filter((path) => path === '/api/v1/me'), ['/api/v1/me']);
    assert.deepEqual(queries.getQueryData(tokenActivityKey('alice', TZ, 'alice-id')), activity);
    assert.equal(queries.getQueryData(tokenActivityKey('alice', TZ, undefined)), undefined, 'never under the anonymous key');
    assert.equal(asked.filter(isActivity).length, 1);
  });
});

test('a visitor whom /me refuses gets the answer under the anonymous key, and never under an account', async () => {
  await withFetch((path) => (path === '/api/v1/me' ? { status: 401, body: { error: { code: 'unauthorized', message: 'no session' } } } : isActivity(path) ? { body: { ...activity, view: 'open' } } : notFound), async () => {
    const queries = client();
    assert.equal(await queries.fetchQuery(earlyTokenActivityQuery(queries, 'alice', TZ)), 'anonymous');
    assert.equal((queries.getQueryData(tokenActivityKey('alice', TZ, undefined)) as { view: string }).view, 'open');
    assert.equal(queries.getQueryData(tokenActivityKey('alice', TZ, 'alice-id')), undefined);
  });
});

test('an account /me already answered, or already refused, is not asked again', async () => {
  await withFetch((path) => (isActivity(path) ? { body: activity } : notFound), async (asked) => {
    const queries = client();
    queries.setQueryData(meQuery.queryKey, alice);
    assert.equal(await queries.fetchQuery(earlyTokenActivityQuery(queries, 'alice', TZ)), 'alice-id');
    assert.ok(!asked.includes('/api/v1/me'));
  });
  await withFetch((path) => (path === '/api/v1/me' ? { status: 401, body: {} } : isActivity(path) ? { body: { ...activity, view: 'open' } } : notFound), async (asked) => {
    const queries = client();
    await queries.fetchQuery(meQuery).catch(() => undefined);
    assert.equal(await queries.fetchQuery(earlyTokenActivityQuery(queries, 'alice', TZ)), 'anonymous');
    assert.deepEqual(asked.filter((path) => path === '/api/v1/me'), ['/api/v1/me']);
  });
});

test('the early read has a key no account ID can name', () => {
  const key = earlyTokenActivityQuery(client(), 'alice', TZ).queryKey;
  assert.deepEqual(key.slice(0, 4), tokenActivityKey('alice', TZ, undefined).slice(0, 4), 'under the profile, so its edits refresh it');
  assert.equal(typeof key[4], 'object');
});

test('once the early read failed, the section waits for the name and asks again only for a person', () => {
  const failed = { isFetching: false, isError: true };
  const answered = { isFetching: false, isError: false };
  // An organization's name and an unknown one answer the early read 404: that is their answer.
  assert.equal(sectionMayAsk('pending', false, failed), false);
  assert.equal(sectionMayAsk('other', false, failed), false);
  assert.equal(sectionMayAsk('person', false, failed), true, "a person's page still gets its read");
  // With the early read answered, or never sent because /me was known first, the section asks alongside the name.
  assert.equal(sectionMayAsk('pending', false, answered), true);
  assert.equal(sectionMayAsk('pending', true, answered), false, 'not before /me answers');
  assert.equal(sectionMayAsk('person', false, { isFetching: true, isError: false }), false, 'not while the early read files its answer');
  assert.equal(sectionMayAsk('other', false, answered), false);
});
