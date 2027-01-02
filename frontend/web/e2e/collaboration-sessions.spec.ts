import { createHash } from 'node:crypto';
import { expect, test, type APIRequestContext } from '@playwright/test';
import { capturePageErrors } from './api-fixture';

const contentHash = (text: string) => `sha256:${createHash('sha256').update(text).digest('hex')}`;
/** JSON with its keys in order, as the server hashes a conversation. */
const inOrder = (value: unknown): string => JSON.stringify(value, (_, held) => (held && typeof held === 'object' && !Array.isArray(held)
  ? Object.fromEntries(Object.entries(held).sort(([a], [b]) => (a < b ? -1 : 1))) : held));

interface Said { text: string; at: string }
/** Uploads a session as cxt does: its conversation, then the report, which says from which message on and since when something was said in it. */
async function report(client: APIRequestContext, headers: Record<string, string>, repo: string, said: Said[]) {
  const cir = {
    envelope: { cir_version: '1', source_provider: 'claude', source_model: '', captured_at: '', cwd: '', git_branch: '', session_origin_id: '', fidelity: '' },
    events: said.map(({ text, at }, seq) => ({ kind: 'message', seq, ts: at, role: seq % 2 ? 'assistant' : 'user', blocks: [{ type: 'text', text }] })),
  };
  const doc = contentHash(inOrder(cir)), last = said.length - 1;
  const stored = await client.post(`/api/v1/repos/${repo}/push/objects`, { headers, data: { docs: [{ hash: doc, cir }] } });
  expect(stored.ok(), await stored.text()).toBeTruthy();
  const saved = await client.put(`/api/v1/repos/${repo}/anchored-sessions/claude/session-1`, { headers, data: {
    rule_version: 1, sub: false, scope: 'working-folder', started_at: said[0].at, ended_at: said[last].at, records: said.length, commands: 0, copied_records: 0, segments: [],
    uncommitted: { first: 'm0', last: `m${last}`, first_ordinal: 0, last_ordinal: last, commands: 0, started_at: said[0].at, ended_at: said[last].at, events: said.length, places: [], unplaced: true },
    said: said.flatMap(({ at }, place) => (place % 2 ? [] : [{ first_ordinal: place, ...(place ? { first_event: place } : {}), from: at }])),
    content: { events: said.length, parts: [{ doc, events: said.length }] },
  } });
  expect(saved.ok(), await saved.text()).toBeTruthy();
}

test('what is said after a member turned it on is read by a teammate before the push, and by nobody once it is off', async ({ page, browser }, testInfo) => {
  test.skip(!process.env.CXT_E2E_FULLSTACK, 'requires the real development backend');
  const errors = capturePageErrors(page), origin = 'http://127.0.0.1:4174', headers = { Origin: origin, 'X-Cxt-CSRF': '1' };
  const suffix = `${Date.now()}-${testInfo.retry}`, author = page.context().request;
  const teammate = await browser.newContext({ baseURL: origin }), reader = teammate.request;
  try {
    for (const [client, name] of [[author, 'Alex'], [reader, 'Mina']] as const) {
      expect((await client.post(`${origin}/api/v1/auth/session`, { headers: { ...headers, Authorization: `Bearer dev:${name.toLowerCase()}-${suffix}@example.test:${name}` } })).ok()).toBeTruthy();
      expect((await client.patch(`${origin}/api/v1/me`, { headers, data: { locale: 'en' } })).ok()).toBeTruthy();
    }
    const repository = await (await author.post(`${origin}/api/v1/repositories`, { headers, data: { name: 'Settings' } })).json();
    const mina = await (await reader.get('/api/v1/me')).json();
    const invite = await (await author.post(`${origin}/api/v1/repositories/${repository.id}/invites`, { headers, data: { email: mina.email, role: 'member', expires_in_days: 1 } })).json();
    expect((await reader.post(`/api/v1/invites/${invite.token}/accept`, { headers, data: {} })).ok()).toBeTruthy();
    const path = `/${repository.owner_username}/${repository.slug}`, repo = contentHash(`${new URL(origin).host}${path}`.toLowerCase());
    const registered = await author.post(`${origin}/api/v1/repos`, { headers, data: { id: repo, remote_url: `${origin}${path}`, default_branch: 'main' } });
    expect(registered.ok(), await registered.text()).toBeTruthy();

    const earlier = [{ text: 'Try the old parser first', at: new Date(Date.now() - 3_600_000).toISOString() }, { text: 'The old parser drops comments', at: new Date(Date.now() - 3_590_000).toISOString() }];
    await report(author, headers, repo, earlier);
    // Off at first: a teammate is not told that there is a session.
    const session = `${path}?tab=sessions&session=claude%3Asession-1`;
    const other = await teammate.newPage(), otherErrors = capturePageErrors(other);
    expect(await (await reader.get(`/api/v1/repos/${repo}/anchored-sessions`)).json()).toEqual([]);

    await page.goto(`${path}?tab=sessions&show=held`);
    const toggle = page.getByRole('switch', { name: 'Show teammates what is not pushed yet' });
    await expect(toggle).toHaveAttribute('aria-checked', 'false');
    await toggle.click();
    await expect(page.locator('.anchor-share')).toHaveAttribute('data-share', 'on');
    // What was said until then stays closed, also when the session is sent again.
    await report(author, headers, repo, earlier);
    expect(await (await reader.get(`/api/v1/repos/${repo}/anchored-sessions`)).json()).toEqual([]);

    const now = new Date().toISOString();
    await report(author, headers, repo, [...earlier, { text: 'Now keep the comments', at: now }, { text: 'The new parser keeps them', at: now }]);
    await other.goto(session);
    await expect(other.getByText('Now keep the comments')).toBeVisible();
    await expect(other.getByText('The new parser keeps them')).toBeVisible();
    await expect(other.locator('.anchor-shared')).toHaveText(/^Session of .+\. You read what is pushed, and what was said from .+ on, which .+ shows teammates\.$/);
    await expect(other.locator('[data-left-out="before"]')).toHaveText('The beginning of this part is not shown.');
    await expect(other.getByText('old parser')).toHaveCount(0);
    expect((await reader.get(`/api/v1/repos/${repo}/anchored-sessions/claude/session-1/events?offset=0`)).status()).toBe(404);
    // Its author sees it said of the end of the part.
    await expect(page.locator('[data-share-mark]')).toHaveText(['teammates can read the end'], { timeout: 20_000 });

    await toggle.click();
    await expect(page.locator('.anchor-share')).toHaveAttribute('data-share', 'off');
    await expect(page.locator('[data-share-mark]')).toHaveCount(0);
    // The teammate's tab was open all the time: the words leave it.
    await expect(other.getByText('Now keep the comments')).toHaveCount(0, { timeout: 20_000 });
    await expect(other.getByText('The new parser keeps them')).toHaveCount(0);
    expect((await reader.get(`/api/v1/repos/${repo}/anchored-sessions/claude/session-1`)).status()).toBe(404);
    expect((await reader.get(`/api/v1/repos/${repo}/anchored-sessions/claude/session-1/events?offset=2`)).status()).toBe(404);
    expect(await (await reader.get(`/api/v1/repos/${repo}/anchored-sessions`)).json()).toEqual([]);
    // Turned on again, what was said before that stays closed.
    await toggle.click();
    await expect(page.locator('.anchor-share')).toHaveAttribute('data-share', 'on');
    expect((await reader.get(`/api/v1/repos/${repo}/anchored-sessions/claude/session-1`)).status()).toBe(404);
    expect(errors).toEqual([]);
    expect(otherErrors).toEqual([]);
  } finally { await teammate.close(); }
});
