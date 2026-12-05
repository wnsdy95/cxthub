// A repository moves to another creator by request and acceptance, the Korean words keep the creator (the name in a
// repository's address) apart from the owner role, and the billing page lists the repositories an account owns in
// spaces it does not manage.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider } from '../src/i18n/index.tsx';
import { ko } from '../src/i18n/locales/ko.ts';
import { en } from '../src/i18n/locales/en.ts';
import { RepositoryTransferInbox, TransferNamespace } from '../src/components/NamespaceAdministration.tsx';
import { BillingSettings } from '../src/components/BillingSettings.tsx';
import type { BillingSpace } from '../src/billing.ts';
import { primaryOwnerLabelKey } from '../src/accountText.ts';
import type { Repository, RepositoryTransfer } from '../src/types.ts';

const alice = { id: 'alice-id', username: 'alice', name: 'Alice', email: 'alice@example.com' };

function render(element: ReactElement, data: [unknown[], unknown][] = []): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  client.setQueryData(['me'], alice);
  for (const [key, value] of data) client.setQueryData(key, value);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element)));
}

const repository = { id: 'ws_1', name: 'app', slug: 'app', owner_username: 'alice', owner_id: alice.id, owner_namespace_id: 'ns_alice',
  visibility: 'private', created_at: '2026-11-01T09:00:00Z' } as Repository;

function transfer(over: Partial<RepositoryTransfer> = {}): RepositoryTransfer {
  return { id: 'rt_1', repository_id: 'ws_1', repository_name: 'app', source_namespace_id: 'ns_alice', source_slug: 'alice', repository_slug: 'app',
    destination_namespace_id: 'ns_bob', destination_slug: 'bob', destination_kind: 'user', status: 'pending', created_by: alice.id,
    created_at: '2026-12-01T09:00:00Z', expires_at: '2026-12-08T09:00:00Z', updated_at: '2026-12-01T09:00:00Z', can_answer: false, can_cancel: true, ...over };
}

// Written as escapes, because Korean text lives only in ko.ts.
const CREATOR = '\uC0DD\uC131\uC790';
const OWNER = '\uC18C\uC720\uC790';

test('the creator side asks for a transfer and sees it waiting; nothing moves until the destination accepts', () => {
  const asking = render(createElement(TransferNamespace, { repository }), [[['organizations'], []], [['repository-transfer', 'ws_1'], { request: null }]]);
  assert.match(asking, /Request a repository transfer/);
  assert.match(asking, /Nothing moves until they accept/);
  assert.match(asking, /the old address keeps working on the web, the API, MCP and cxt setup/);
  assert.match(asking, /Destination creator/);
  assert.match(asking, /<button type="button" disabled="">Send transfer request<\/button>/, 'nothing to send before a destination is named and confirmed');

  const waiting = render(createElement(TransferNamespace, { repository }), [[['organizations'], []], [['repository-transfer', 'ws_1'], { request: transfer() }]]);
  assert.match(waiting, /Waiting for bob to accept/);
  assert.match(waiting, />Cancel request</);
  assert.doesNotMatch(waiting, /Send transfer request/, 'one open request per repository');

  const declined = render(createElement(TransferNamespace, { repository }), [[['organizations'], []], [['repository-transfer', 'ws_1'], { request: transfer({ status: 'declined', can_cancel: false }) }]]);
  assert.match(declined, /bob declined the last transfer request/);
  assert.match(declined, /Send transfer request/);

  // Someone who does not speak for the creator sees no transfer at all.
  const other = render(createElement(TransferNamespace, { repository: { ...repository, owner_username: 'carol', owner_namespace_id: 'ns_carol' } }), [[['organizations'], []]]);
  assert.equal(other, '');
});

test('the recipient sees incoming requests with accept and decline, and the sender sees the answer', () => {
  const shown = render(createElement(RepositoryTransferInbox), [[['repository-transfers'], {
    incoming: [transfer({ id: 'rt_in', destination_slug: 'alice', source_slug: 'bob', can_answer: true, can_cancel: false })],
    outgoing: [transfer({ id: 'rt_out', status: 'declined', can_cancel: false })],
  }]]);
  assert.match(shown, /Repository transfer requests/);
  assert.match(shown, /Request to move bob\/app to alice/);
  assert.match(shown, />Accept and move</);
  assert.match(shown, />Decline</);
  assert.match(shown, /You asked to move alice\/app to bob/);
  assert.match(shown, /<small>Declined<\/small>/);
  assert.doesNotMatch(shown.slice(shown.indexOf('You asked')), /Cancel request/, 'an answered request cannot be withdrawn');
  assert.equal(render(createElement(RepositoryTransferInbox), [[['repository-transfers'], { incoming: [], outgoing: [] }]]), '', 'nothing to show');
});

test('the creator is the name in the address; the owner is a role', () => {
  assert.ok(ko.namespace.destination.includes(CREATOR) && !ko.namespace.destination.includes(OWNER));
  assert.ok(ko.createMenu.owner.includes(CREATOR));
  assert.ok(ko.github.allOwners.includes(CREATOR));
  // In the transfer texts an owner is only ever the role: the owners of an organization, who may accept, and the
  // owners and primary owner of the repository, named where the acceptance says what becomes of them.
  for (const [key, value] of Object.entries(ko.namespace)) {
    if (key !== 'transferHint' && key !== 'acceptConfirm') assert.ok(!String(value).includes(OWNER), `namespace.${key}: ${value}`);
  }
  // Where a text named the holder of an address an owner, it now names the creator.
  for (const value of [ko.settings.transferWarn, ko.organization.removalHint, ko.github.repositoriesHint, ko.createMenu.notAllowed]) {
    assert.ok(value.includes(CREATOR), value);
    for (const phrase of ['\uC0C8 \uC18C\uC720\uC790', '\uB2E4\uB978 \uC18C\uC720\uC790', '\uC774\uC804\uD560 \uC18C\uC720\uC790', '\uC18C\uC720\uC790\uC758 \uC8FC\uC18C']) {
      assert.ok(!value.includes(phrase), value);
    }
  }
  // The owner role keeps its word.
  assert.ok(ko.accountRoles.repository_owner.includes(OWNER));
  assert.equal(en.namespace.destination, 'Destination creator');
  assert.equal(en.createMenu.owner, 'Creator');
  assert.match(en.settings.transferWarn, /creator/);
  // The person recorded on an organization repository is its primary owner, not its creator: the organization is.
  const PRIMARY = '\uB300\uD45C';
  assert.ok(ko.dashboard.ownerPrimary.includes(PRIMARY) && !ko.dashboard.ownerPrimary.includes(CREATOR));
  assert.ok(ko.dashboard.ownerCreator.includes(CREATOR));
  for (const value of [ko.settings.transferTitle, ko.settings.transfer]) {
    assert.ok(value.includes(PRIMARY + ' ' + OWNER) && !value.includes('\uC18C\uC720\uAD8C'), value);
  }
  assert.equal(en.settings.transferTitle, 'Change the primary owner');
  assert.doesNotMatch(en.settings.transferWarn, /moves at once/);
});

test('the member list calls the primary owner the creator only in a personal repository', () => {
  const owner = (username: string) => ({ user_id: 'u1', role: 'owner', user: { id: 'u1', username, name: 'U', email: 'u@example.com' } });
  assert.equal(primaryOwnerLabelKey({ owner_username: 'alice' }, owner('alice')), 'dashboard.ownerCreator');
  assert.equal(primaryOwnerLabelKey({ owner_username: 'acme' }, owner('alice')), 'dashboard.ownerPrimary');
  assert.equal(en.dashboard.ownerPrimary, 'owner · primary');
});

test('accepting says what becomes of the people, the primary owner and the GitHub connections', () => {
  assert.match(en.namespace.acceptConfirm, /keep their roles, owners included, and you can change or remove them/);
  assert.match(en.namespace.acceptConfirm, /If its primary owner is not one of yours, you become it/);
  assert.match(en.namespace.acceptConfirm, /GitHub connections made elsewhere end/);
  assert.match(en.namespace.transferHint, /GitHub connections made outside the new creator end/);
  for (const value of [ko.namespace.acceptConfirm, ko.namespace.transferHint]) assert.ok(value.includes('GitHub'), value);
});

test('the billing page lists repositories owned in other spaces, once, under their own heading', () => {
  const space = (over: Partial<BillingSpace>): BillingSpace => ({ subject: { kind: 'namespace', id: 'ns_alice' }, kind: 'user', slug: 'alice', name: 'Alice',
    entitlement: { tier: 'free', quantity: 1, storage_bytes: 0 }, subscription: null, next_billing_at: null, ends_at: null, pending_approval: false,
    payer_left: false, promotion_eligible: false, storage: { plan: '', current_bytes: 0, limit_bytes: 0, state: 'metering' }, ...over } as BillingSpace);
  const shown = render(createElement(BillingSettings), [[['billing'], { promotion_until: '2027-01-01T00:00:00Z', spaces: [
    space({}),
    space({ subject: { kind: 'repository', id: 'ws_own' }, kind: 'repository', slug: 'alice/notes', name: 'notes', parent: { kind: 'namespace', id: 'ns_alice' } }),
    space({ subject: { kind: 'repository', id: 'ws_else' }, kind: 'repository', slug: 'acme/api', name: 'api', parent: { kind: 'namespace', id: 'ns_acme' }, elsewhere: true }),
  ] }]]);
  assert.match(shown, /Repositories of other creators/);
  assert.match(shown, /Every owner of a repository can pay for and manage its plan/);
  const elsewhere = shown.slice(shown.indexOf('Repositories of other creators'));
  assert.match(elsewhere, /<code id="billing-space-repository-ws_else">acme\/api<\/code>/);
  assert.doesNotMatch(elsewhere, /alice\/notes/, 'a repository of a space the account manages stays under it');
  assert.equal(shown.split('acme/api</code>').length - 1, 1, 'listed once');
});

test('a transfer shows what it moves: the creator side the repository’s size, the destination whether it fits', () => {
  const GiB = 1024 ** 3;
  const asking = render(createElement(TransferNamespace, { repository }), [[['organizations'], []], [['repository-transfer', 'ws_1'], { request: null, repository_bytes: 3 * GiB }]]);
  assert.match(asking, /This repository holds 3 GiB/);
  const inbox = (incoming: RepositoryTransfer) => render(createElement(RepositoryTransferInbox), [[['repository-transfers'], { incoming: [incoming], outgoing: [] }]]);
  const tooBig = inbox(transfer({ id: 'rt_big', destination_slug: 'acme', can_answer: true, can_cancel: false, repository_bytes: 30 * GiB, destination_bytes: 80 * GiB, destination_limit_bytes: 100 * GiB }));
  assert.match(tooBig, /It brings 30 GiB\. This space holds 80 GiB of 100 GiB\./);
  assert.match(tooBig, /would take this space past its limit \(100 GiB\), and is refused/);
  const fits = inbox(transfer({ id: 'rt_fits', destination_slug: 'acme', can_answer: true, can_cancel: false, repository_bytes: GiB / 2, destination_bytes: GiB, destination_limit_bytes: 100 * GiB }));
  assert.doesNotMatch(fits, /is refused/);
  const free = inbox(transfer({ id: 'rt_free', destination_slug: 'alice', can_answer: true, can_cancel: false, repository_bytes: 2 * GiB, destination_bytes: 0, destination_limit_bytes: 0 }));
  assert.match(free, /It brings 2 GiB\. This space holds 0 GiB\./);
  assert.match(free, /more than 1 GiB/);
});
