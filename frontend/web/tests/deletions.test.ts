// Settings > Deleted: what can be done with a deletion and why not, what the list says about it, and the requests.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider } from '../src/i18n/index.tsx';
import { api, ApiError } from '../src/api.ts';
import { Deletions } from '../src/components/Deletions.tsx';
import { chosenNames, deletionErrorKey, finalBlock, leftOutUnasked, namesReady, ownerStays, planPayment, plansUntil, refusedNames, restoreBlock, type Deletion, type DeletionPlan } from '../src/deletions.ts';

const owner = { user_id: 'u1', username: 'alice', name: 'Alice', role: 'owner' };
const member = { user_id: 'u2', username: 'bob', name: '', role: 'member' };
const deletion: Deletion = {
  id: 'del_1', kind: 'organization', subject_id: 'ent_1', name: 'acme', deleted_by: 'u1', deleted_at: '2020-01-10T09:00:00Z', state: 'waiting',
  bare: false, parent_deleted: false, names: [{ id: 'ent_1', kind: 'organization', name: 'acme', taken: false }, { id: 'ws_1', kind: 'repository', name: 'app', taken: false }],
  people: [owner, member], holds: [], final_from: '2020-04-10T09:00:00Z', final_by: '2099-01-10T09:00:00Z',
  storage_counted: false, can_delete_for_good: true, access_refused: false, can_release_holds: false, email_refused: false, plans: [],
};
const plan: DeletionPlan = { kind: 'organization', name: 'acme', tier: 'pro', until: '2099-03-03T12:00:00Z', renews: true };
const hold = { repository_id: 'ws_1', enterprise_id: 'ep_1' };
const from = Date.parse(deletion.final_from);

function render(...deletions: Deletion[]): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  client.setQueryData(['deletions'], { deletions });
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, createElement(Deletions))));
}
const disabled = (html: string, label: string) => new RegExp(`<button[^>]* disabled=""[^>]*>${label}<`).test(html);

test('deleting for good opens with its time, for who may, without a hold', () => {
  assert.equal(finalBlock(deletion, from - 1), 'early');
  assert.equal(finalBlock(deletion, from), undefined);
  assert.equal(finalBlock({ ...deletion, final_from: '' }, from), 'early', 'an unreadable time has not passed');
  assert.equal(finalBlock({ ...deletion, can_delete_for_good: false }, from), 'right');
  assert.equal(finalBlock({ ...deletion, holds: [hold] }, from), 'held');
  assert.equal(finalBlock({ ...deletion, holds: [hold] }, from - 1), 'held', 'the hold outlasts the date');
});

test('restoring needs no date and works under a hold', () => {
  assert.equal(restoreBlock({ ...deletion, holds: [hold], can_delete_for_good: false }), undefined);
  assert.equal(restoreBlock({ ...deletion, state: 'finalizing', parent_deleted: true }), 'finalizing');
  assert.equal(restoreBlock({ ...deletion, access_refused: true }), 'access');
  assert.equal(restoreBlock({ ...deletion, parent_deleted: true }), 'parent');
  assert.equal(finalBlock({ ...deletion, parent_deleted: true }, from), 'parent');
});

test('one owner stays; who owns a repository through its organization is for the server to say', () => {
  assert.equal(ownerStays(deletion, new Set()), true);
  assert.equal(ownerStays(deletion, new Set(['u2'])), true);
  assert.equal(ownerStays(deletion, new Set(['u1'])), false);
  assert.equal(ownerStays({ ...deletion, kind: 'repository' }, new Set(['u1'])), true);
  assert.equal(ownerStays({ ...deletion, people: [] }, new Set()), true);
});

test('a refused name is marked only where it is known which one it is', () => {
  const [organization, repository] = deletion.names;
  const list = (...taken: string[]) => ({ ...deletion, names: [organization, repository].map((name) => ({ ...name, taken: taken.includes(name.id) })) });
  assert.deepEqual(refusedNames(list('ent_1'), {}), ['ent_1'], 'taken since the list was read');
  assert.deepEqual(refusedNames(list('ent_1'), { ent_1: 'acme-2' }), ['ent_1'], 'the only new name');
  assert.deepEqual(refusedNames(list('ent_1', 'ws_1'), { ent_1: 'acme-2' }), ['ws_1'], 'another one was taken on the way');
  assert.deepEqual(refusedNames(list('ent_1', 'ws_1'), { ent_1: 'acme-2', ws_1: 'app-2' }), [], 'one of two: the server does not say which');
  assert.deepEqual(refusedNames(list(), {}), [], 'the list could not be read again');
});

test('a payment goes on unless the account that pays has no access or is left out', () => {
  assert.equal(planPayment(plan, new Set(['u2'])), 'renews', 'they have access through the space above');
  const paid = { ...plan, renews_with: 'u2' };
  assert.equal(planPayment(paid, new Set(['u1'])), 'renews');
  assert.equal(planPayment(paid, new Set(['u2'])), 'payerLeftOut');
  assert.equal(planPayment({ ...plan, renews: false }, new Set()), 'ends');
  assert.equal(planPayment({ ...plan, renews: false, payer_gone: true }, new Set()), 'payerGone');
});

test('the list says until when the paid plans come back', () => {
  const grant = { ...plan, until: null, renews: false };
  assert.equal(plansUntil({ ...deletion, plans: [grant] }), undefined);
  assert.equal(plansUntil({ ...deletion, plans: [grant, plan, { ...plan, kind: 'repository', until: '2099-02-01T12:00:00Z' }] }), '2099-02-01T12:00:00Z');
  assert.match(render({ ...deletion, plans: [plan] }), /Its paid plan comes back if it is restored before Mar 3, 2099/);
  // The plan of something inside is not the plan of what is on the row.
  const inside = render({ ...deletion, plans: [{ ...plan, kind: 'repository', name: 'acme/api' }] });
  assert.match(inside, /The paid plan of acme\/api comes back if it is restored before Mar 3, 2099/);
  assert.doesNotMatch(inside, /Its paid plan/);
  assert.doesNotMatch(render(deletion), /paid plan/);
});

test('a taken name needs a new one, and only those are sent', () => {
  const taken = { ...deletion, names: [{ ...deletion.names[0], taken: true }, deletion.names[1]] };
  assert.equal(namesReady(deletion, {}), true);
  assert.equal(namesReady(taken, {}), false);
  assert.equal(namesReady(taken, { ent_1: '  ' }), false);
  assert.equal(namesReady(taken, { ent_1: 'acme-2' }), true);
  assert.deepEqual(chosenNames(taken, { ent_1: ' acme-2 ', ws_1: 'x' }), { ent_1: 'acme-2' });
});

test('what the reader took out themselves is not reported as left out', () => {
  const restored = (left_out: Record<string, number>) => ({ kind: 'organization' as const, subject_id: 'ent_1', left_out });
  assert.equal(leftOutUnasked(restored({}), 0), false);
  assert.equal(leftOutUnasked(restored({ organization_members: 1 }), 0), true);
  assert.equal(leftOutUnasked(restored({ organization_members: 1 }), 1), false);
  assert.equal(leftOutUnasked(restored({ github_binding: 1 }), 1), true);
});

test('the list says why a button cannot be used', () => {
  const ready = render(deletion);
  assert.match(ready, /Deleted on Jan 10, 2020/);
  assert.match(ready, /If nobody decides, it is deleted for good on Jan 10, 2099/);
  assert.match(ready, /2 people get access back/);
  assert.match(ready, /@alice · Owner/);
  assert.match(ready, /Comes back with it: 1 item</);
  assert.equal(disabled(ready, 'Restore'), false);
  assert.equal(disabled(ready, 'Delete for good'), false);

  const early = render({ ...deletion, final_from: '2099-01-01T12:00:00Z' });
  assert.match(early, /Can be deleted for good from Jan 1, 2099/);
  assert.equal(disabled(early, 'Restore'), false);
  assert.equal(disabled(early, 'Delete for good'), true);

  const held = render({ ...deletion, holds: [hold], can_release_holds: true });
  assert.match(held, /Kept by a legal hold/);
  assert.match(held, /Release the legal hold/);
  assert.doesNotMatch(held, /If nobody decides/, 'a hold stops the year');
  assert.equal(disabled(held, 'Restore'), false);
  assert.equal(disabled(held, 'Delete for good'), true);
  assert.doesNotMatch(render({ ...deletion, holds: [hold] }), /Release the legal hold/);

  // The server decides who may; the page does not look at a role.
  const refusedFinal = render({ ...deletion, can_delete_for_good: false });
  assert.match(refusedFinal, /You cannot delete it for good, but you can restore it/);
  assert.equal(disabled(refusedFinal, 'Restore'), false);
  assert.equal(disabled(refusedFinal, 'Delete for good'), true);

  const parent = render({ ...deletion, parent_deleted: true });
  assert.match(parent, /Restore that first/);
  assert.equal(disabled(parent, 'Restore'), true);

  const refused = render({ ...deletion, access_refused: true, people: [] });
  assert.match(refused, /access policy does not allow/);
  assert.equal(disabled(refused, 'Restore'), true);

  const final = render({ ...deletion, state: 'finalizing' });
  assert.match(final, /It cannot be restored/);
  assert.doesNotMatch(final, /<button/);
});

test('a repository says whether it counts toward storage, and an empty list says so', () => {
  assert.match(render({ ...deletion, kind: 'repository' }), /does not count toward storage/);
  assert.match(render({ ...deletion, kind: 'repository', storage_counted: true }), /It counts toward storage/);
  assert.doesNotMatch(render(deletion), /toward storage/);
  assert.match(render(), /Nothing is deleted/);
});

test('the refusals have a sentence, other errors keep the usual one', () => {
  for (const code of ['deletion_too_early', 'deletion_held', 'deletion_parent', 'deletion_decided', 'deletion_name_taken', 'deletion_no_owner']) {
    assert.ok(deletionErrorKey(new ApiError('x', code, 409)), code);
  }
  assert.equal(deletionErrorKey(new ApiError('x', 'forbidden', 403)), undefined);
  assert.equal(deletionErrorKey(new ApiError('x', 'toString', 500)), undefined);
  assert.equal(deletionErrorKey(new Error('x')), undefined);
});

test('the requests go to the deletion with what was chosen', async () => {
  const previous = globalThis.fetch;
  const calls: unknown[][] = [];
  globalThis.fetch = async (input, init) => {
    calls.push([init?.method, String(input).replace(/^.*\/api\/v1/, ''), init?.body ? JSON.parse(String(init.body)) : undefined]);
    return new Response(null, { status: 202 });
  };
  try {
    await api.restoreDeletion('del_1', { ent_1: 'acme-2' }, ['u2']);
    await api.deleteForGood('del_1', 'acme');
    await api.releaseDeletionHolds('del_1');
  } finally { globalThis.fetch = previous; }
  assert.deepEqual(calls, [
    ['POST', '/deletions/del_1/restore', { names: { ent_1: 'acme-2' }, without: ['u2'] }],
    ['DELETE', '/deletions/del_1', { confirm: 'acme' }],
    ['DELETE', '/deletions/del_1/legal-holds', undefined]]);
});
