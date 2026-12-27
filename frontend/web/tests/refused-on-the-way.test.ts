import assert from 'node:assert/strict';
import { test } from 'node:test';
import { api, ApiError } from '../src/api';

const repo = `sha256:${'a'.repeat(64)}`;
const text = 'launch.json now reads ${env:HOME}';
const blocked = () => new Response('<!DOCTYPE html><title>Blocked</title>', { status: 403, headers: { 'Content-Type': 'text/html; charset=UTF-8' } });
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json; charset=utf-8' } });
const unpack = async (body: BodyInit) => JSON.parse(await new Response((await new Response(body).blob()).stream().pipeThrough(new DecompressionStream('gzip'))).text());

/** Runs `use` with a server behind a firewall that refuses every request it can read. */
async function behind(answer: (url: string, options: RequestInit) => Response, use: () => Promise<unknown>): Promise<{ requests: [string, RequestInit][]; result?: unknown; error?: unknown }> {
  const originalFetch = globalThis.fetch;
  const requests: [string, RequestInit][] = [];
  globalThis.fetch = async (url, options) => {
    requests.push([String(url), options!]);
    return answer(String(url), options!);
  };
  try { return { requests, result: await use() }; } catch (error) { return { requests, error }; } finally { globalThis.fetch = originalFetch; }
}
const packed = (options: RequestInit) => new Headers(options.headers).get('Content-Encoding') === 'gzip';

test('a write that something on the way refused goes once more, packed', async () => {
  const { requests, result } = await behind((_, options) => (packed(options) ? json(200, { id: 'n1' }) : blocked()),
    () => api.createAnchoredNote(repo, { commit: 'b'.repeat(40) } as never, text));
  assert.deepEqual(result, { id: 'n1' });
  assert.equal(requests.length, 2);
  const [url, options] = requests[1]!;
  assert.equal(url, requests[0]![0]);
  assert.equal(options.method, 'POST');
  assert.equal(options.credentials, 'include');
  const headers = new Headers(options.headers);
  assert.equal(headers.get('Content-Type'), 'application/json');
  assert.equal(headers.get('X-Cxt-CSRF'), '1');
  assert.deepEqual(await unpack(options.body!), JSON.parse(requests[0]![1].body as string));
});

test('what our server answers is final, and a refusal of both forms is the first one', async () => {
  const write = () => api.createAnchoredNote(repo, { commit: 'b'.repeat(40) } as never, text);
  const forbidden = await behind(() => json(403, { error: { code: 'forbidden', message: 'synthetic' } }), write);
  assert.equal(forbidden.requests.length, 1);
  assert.equal((forbidden.error as ApiError).code, 'forbidden');

  const second = await behind((_, options) => (packed(options) ? json(422, { error: { code: 'validation', message: 'synthetic' } }) : blocked()), write);
  assert.equal(second.requests.length, 2);
  assert.equal((second.error as ApiError).code, 'validation');

  const before = json(400, { error: { code: 'bad_request', message: "invalid character '\\x1f' looking for beginning of value" } });
  for (const again of [blocked(), before]) {
    const { requests, error } = await behind((_, options) => (packed(options) ? again : blocked()), write);
    assert.equal(requests.length, 2);
    assert.equal((error as ApiError).status, 403);
    assert.equal((error as ApiError).code, '');
  }
});

test('a search refused for its words is asked in an encoded form', async () => {
  const words = '${env:HOME} caf\u00e9 \uc694';
  const { requests, result } = await behind((url) => (url.includes('q64=') ? json(200, { hits: [] }) : blocked()), () => api.anchoredSearch(repo, words));
  assert.deepEqual(result, { hits: [] });
  assert.equal(requests.length, 2);
  const encoded = new URL(requests[1]![0], 'https://cxthub.io').searchParams.get('q64')!;
  assert.match(encoded, /^[A-Za-z0-9_-]+$/);
  assert.equal(Buffer.from(encoded, 'base64url').toString('utf8'), words);

  const old = await behind((url) => (url.includes('q64=') ? json(422, { error: { code: 'validation', message: 'synthetic' } }) : blocked()), () => api.anchoredSearch(repo, words));
  assert.equal((old.error as ApiError).status, 403);
  const busy = await behind((url) => (url.includes('q64=') ? json(503, { error: { code: 'resource_overloaded', message: 'synthetic' } }) : blocked()), () => api.anchoredSearch(repo, words));
  assert.equal((busy.error as ApiError).code, 'resource_overloaded');
  const own = await behind(() => json(403, { error: { code: 'forbidden', message: 'synthetic' } }), () => api.anchoredSearch(repo, words));
  assert.equal(own.requests.length, 1);
});
