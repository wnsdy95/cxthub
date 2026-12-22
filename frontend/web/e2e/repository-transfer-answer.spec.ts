import { expect, test, type Locator, type Page, type Route } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';

// Answering a repository transfer request, and asking for one. Accepting moves the repository and its storage in
// one transaction that took two minutes for a large one: the pressed button says it is waiting, nothing can be sent
// twice, the page waits however long the server takes, and "already answered" is the end of it, not an error.

const alice = { id: 'alice-id', username: 'alice', name: 'Alice', nickname: 'Alice', email: 'alice@example.test', locale: 'en' };

function transfer(over: Record<string, unknown> = {}) {
  return { id: 'rt_in', repository_id: 'ws_app', repository_name: 'app', source_namespace_id: 'ns_bob', source_slug: 'bob', repository_slug: 'app',
    destination_namespace_id: 'ns_alice', destination_slug: 'alice', destination_kind: 'user', status: 'pending', created_by: 'bob-id',
    created_at: '2026-12-01T09:00:00Z', expires_at: '2027-12-08T09:00:00Z', updated_at: '2026-12-01T09:00:00Z', can_answer: true, can_cancel: false, ...over };
}

/** A request the test answers when it chooses: it is held until `answer` is called. */
function held() {
  let answer!: (status: number, body: unknown) => void;
  const answered = new Promise<{ status: number; body: unknown }>((resolve) => { answer = (status, body) => resolve({ status, body }); });
  return { answer, answered };
}

/** Alice's own profile with one incoming request; the answers to it are held, and counted. */
async function inboxFixture(page: Page) {
  const state = { incoming: [transfer()] as ReturnType<typeof transfer>[], posts: [] as string[], listReads: 0, reply: held() };
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { body: alice };
    if (pathname === '/api/v1/public/namespaces/alice') return { body: { kind: 'user', user: { name: 'Alice', username: 'alice', created_at: '2026-01-01T00:00:00Z' }, repositories: [] } };
    if (pathname === '/api/v1/repositories') return { body: [] };
    if (pathname === '/api/v1/me/repository-transfers') {
      state.listReads++;
      return { body: { incoming: state.incoming, outgoing: [] } };
    }
    return undefined;
  });
  // Registered after the fixture, so it sees the answers first.
  await page.route(/\/api\/v1\/repository-transfers\/[^/]+\/(accept|decline|cancel)$/, async (route: Route) => {
    state.posts.push(`${route.request().method()} ${new URL(route.request().url()).pathname}`);
    const { status, body } = await state.reply.answered;
    await route.fulfill({ status, contentType: typeof body === 'string' ? 'text/html' : 'application/json', body: typeof body === 'string' ? body : JSON.stringify(body) });
  });
  return { state, unexpected };
}

/** Two presses in one task: the second comes before React can draw the button disabled. */
async function pressTwice(button: Locator) {
  await button.evaluate((element) => { (element as HTMLButtonElement).click(); (element as HTMLButtonElement).click(); });
}

const row = (page: Page) => page.getByRole('listitem').filter({ hasText: 'Request to move bob/app to alice' });

test('Accept says Waiting…, is sent once, waits however long the move takes, and "already answered" just ends it', async ({ page }) => {
  const errors = capturePageErrors(page);
  await page.clock.install();
  const { state, unexpected } = await inboxFixture(page);
  await page.goto('/alice');
  const accept = row(page).getByRole('button', { name: 'Accept and move', exact: true });
  await expect(accept).toBeEnabled();

  await accept.click();
  const question = page.getByRole('dialog', { name: /^Move bob\/app/ });
  expect(state.posts, 'nothing is sent before the question is answered').toEqual([]);
  await pressTwice(question.getByRole('button', { name: 'Accept and move', exact: true }));
  await expect(question).toHaveCount(0);
  await expect(row(page).getByRole('button', { name: 'Waiting…', exact: true })).toBeDisabled();
  await expect(row(page).getByRole('button', { name: 'Decline', exact: true })).toBeDisabled();
  await expect(row(page)).toHaveAttribute('aria-busy', 'true');
  await expect(row(page).getByText('Moving a large repository can take a few minutes. Keep this tab open', { exact: false })).toBeVisible();
  expect(state.posts).toEqual(['POST /api/v1/repository-transfers/rt_in/accept']);

  // Ten minutes pass with no answer: still waiting, nothing sent again, nothing called an error.
  await page.clock.fastForward('10:00');
  await expect(row(page).getByRole('button', { name: 'Waiting…', exact: true })).toBeDisabled();
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(state.posts).toHaveLength(1);

  // An earlier answer (a reload, a proxy that gave up) moved it meanwhile: the list is read again and the request leaves it.
  const readsBefore = state.listReads;
  state.incoming = [];
  state.reply.answer(409, { error: { code: 'conflict', message: 'conflict: the transfer request was already answered' } });
  await expect(page.getByRole('heading', { name: 'Repository transfer requests', exact: true })).toHaveCount(0);
  expect(state.listReads).toBeGreaterThan(readsBefore);
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(state.posts).toHaveLength(1);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('Decline says Declining…, is sent once; a real failure shows the error and gives the buttons back', async ({ page }) => {
  const errors = capturePageErrors(page);
  const { state, unexpected } = await inboxFixture(page);
  await page.goto('/alice');
  await pressTwice(row(page).getByRole('button', { name: 'Decline', exact: true }));
  await expect(row(page).getByRole('button', { name: 'Declining…', exact: true })).toBeDisabled();
  await expect(row(page).getByRole('button', { name: 'Accept and move', exact: true })).toBeDisabled();
  await expect(row(page)).toHaveAttribute('aria-busy', 'true');
  await expect(row(page).getByText('Keep this tab open', { exact: false })).toHaveCount(0);
  expect(state.posts).toEqual(['POST /api/v1/repository-transfers/rt_in/decline']);

  const failed = state.reply;
  state.reply = held();
  failed.answer(502, '<html><body>502 Bad Gateway</body></html>');
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(row(page).getByRole('button', { name: 'Decline', exact: true })).toBeEnabled();
  await expect(row(page).getByRole('button', { name: 'Accept and move', exact: true })).toBeEnabled();
  await expect(row(page)).not.toHaveAttribute('aria-busy');
  expect(state.posts).toHaveLength(1);

  // Pressed again, it goes through, and the answered request leaves the list.
  await row(page).getByRole('button', { name: 'Decline', exact: true }).click();
  await expect(row(page).getByRole('button', { name: 'Declining…', exact: true })).toBeDisabled();
  state.incoming = [];
  state.reply.answer(200, transfer({ status: 'declined', can_answer: false }));
  await expect(page.getByRole('heading', { name: 'Repository transfer requests', exact: true })).toHaveCount(0);
  expect(state.posts).toEqual(['POST /api/v1/repository-transfers/rt_in/decline', 'POST /api/v1/repository-transfers/rt_in/decline']);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('a conflict other than "already answered" is shown, and the request stays to be answered', async ({ page }) => {
  const errors = capturePageErrors(page);
  const { state, unexpected } = await inboxFixture(page);
  await page.goto('/alice');
  await row(page).getByRole('button', { name: 'Accept and move', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Accept and move', exact: true }).click();
  await expect(row(page).getByRole('button', { name: 'Waiting…', exact: true })).toBeDisabled();
  state.reply.answer(409, { error: { code: 'conflict', message: 'conflict: the destination already has a repository at this address' } });
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(row(page).getByRole('button', { name: 'Accept and move', exact: true })).toBeEnabled();
  await expect(row(page).getByRole('button', { name: 'Decline', exact: true })).toBeEnabled();
  expect(state.posts).toHaveLength(1);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('Send transfer request says Sending… and is sent once', async ({ page }) => {
  const errors = capturePageErrors(page);
  const repository = { id: 'repo-notes', owner_username: 'alice', owner_namespace_id: 'ns-alice', name: 'notes', slug: 'notes', visibility: 'private',
    owner_id: alice.id, effective_role: 'owner', created_at: '2026-11-02T09:00:00Z' };
  let open: unknown = null;
  const posts: unknown[] = [];
  const reply = held();
  const unexpected = await installApiFixture(page, ({ method, pathname, searchParams }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { body: alice };
    if (pathname === '/api/v1/repositories') return { body: [repository] };
    if (pathname === '/api/v1/repos') return { body: [{ id: `code-${searchParams.get('repository')}`, default_branch: 'main', remote_url: '', description: '', topics: [] }] };
    if (/\/repositories\/[^/]+\/members$/.test(pathname)) return { body: [{ user_id: alice.id, role: 'owner', user: alice }] };
    if (/\/repositories\/[^/]+\/invites$/.test(pathname)) return { body: [] };
    if (pathname === `/api/v1/repositories/${repository.id}/transfer-request`) return { body: { request: open } };
    const resource = pathname.match(/^\/api\/v1\/repos\/[^/]+\/(.+)$/)?.[1];
    if (resource && (resource.startsWith('settings/') || resource === 'secrets')) return { body: null };
    return undefined;
  });
  await page.route(`**/api/v1/repositories/${repository.id}/transfer-requests`, async (route) => {
    posts.push(route.request().postDataJSON());
    const { status, body } = await reply.answered;
    await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
  });
  await page.goto('/alice/notes?tab=settings');
  await page.getByRole('button', { name: 'Send transfer request', exact: true }).click();
  const box = page.getByRole('group', { name: 'Request a repository transfer', exact: true });
  // Escape forgets what was typed, as in every other box of the danger zone.
  await page.getByLabel('Destination creator', { exact: true }).fill('mina');
  await page.keyboard.press('Escape');
  await expect(box).toHaveCount(0);
  await page.getByRole('button', { name: 'Send transfer request', exact: true }).click();
  await expect(page.getByLabel('Destination creator', { exact: true })).toHaveValue('');
  await page.getByLabel('Destination creator', { exact: true }).fill('bob');
  await page.getByLabel('Ask bob to take alice/notes. Its address changes when they accept', { exact: true }).check();
  await pressTwice(box.getByRole('button', { name: 'Send transfer request', exact: true }));
  await expect(page.getByRole('button', { name: 'Sending…', exact: true })).toBeDisabled();
  expect(posts).toEqual([{ destination: 'bob', expected_namespace_id: 'ns-alice', expected_slug: 'notes' }]);

  const request = transfer({ id: 'rt_out', repository_id: repository.id, source_namespace_id: 'ns-alice', source_slug: 'alice', repository_slug: 'notes',
    destination_namespace_id: 'ns_bob', destination_slug: 'bob', created_by: alice.id, can_answer: false, can_cancel: true });
  open = request;
  reply.answer(201, request);
  await expect(page.getByText('Waiting for bob to accept', { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Cancel request', exact: true })).toBeEnabled();
  expect(posts).toHaveLength(1);
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});
