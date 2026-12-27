// A limit within a day is shown with its hour, because the date alone promises too much or too little (SPEC.md
// section 1, "Dates and limits"). What happens by itself on a day keeps the date alone.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider } from '../src/i18n/index.tsx';
import { formatDate, formatDateTime } from '../src/accountText.ts';
import { DEFAULT_CATALOG, type BillingSpace, type BillingSubscription } from '../src/billing.ts';
import { BillingSettings } from '../src/components/BillingSettings.tsx';
import { JoinRequests } from '../src/components/EnterpriseJoins.tsx';
import { RepositoryTransferInbox, TransferNamespace } from '../src/components/NamespaceAdministration.tsx';
import { Pricing } from '../src/components/Pricing.tsx';
import { SecretsPanel } from '../src/components/SecretsPanel.tsx';
import { RepositoryStorageNotice, RepositoryStorageView } from '../src/components/RepositoryStorage.tsx';
import type { EnterpriseJoinRequest, Repository, RepositoryTransfer } from '../src/types.ts';

const GiB = 1024 ** 3;
const AT = '2099-01-02T16:43:00Z';
const alice = { id: 'u_alice', username: 'alice', name: 'Alice', email: 'alice@example.test' };

function render(element: ReactElement, data: [unknown[], unknown][] = []): string {
  Object.defineProperty(globalThis, 'navigator', { value: { languages: ['en'] }, configurable: true });
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  client.setQueryData(['me'], alice);
  for (const [key, value] of data) client.setQueryData(key, value);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element)));
}

/** How often AT stands in the text: with its hour, and as the date alone. The date is the beginning of both. */
function shown(html: string) {
  const all = html.split(formatDate(AT, 'en')).length - 1, hours = html.split(formatDateTime(AT, 'en')).length - 1;
  return { hours, dates: all - hours };
}

const space = (over: Partial<BillingSpace>): BillingSpace => ({ subject: { kind: 'namespace', id: 'ns_acme' }, kind: 'organization', slug: 'acme', name: 'Acme',
  entitlement: { tier: 'free', quantity: 1, storage_bytes: 0 }, subscription: null, next_billing_at: null, ends_at: null, pending_approval: false, payer_left: false,
  promotion_eligible: false, storage: { plan: '', current_bytes: 0, limit_bytes: 0, state: 'metering' }, ...over } as BillingSpace);
const billing = (over: Partial<BillingSpace>) => render(createElement(BillingSettings), [[['billing'], { promotion_until: AT, spaces: [space(over)] }]]);
const paid = (tier: 'pro' | 'enterprise', shortfall: string | null) => ({ entitlement: { tier, quantity: 1, storage_bytes: 0 }, people: 40, required_quantity: 4, next_billing_at: null,
  subscription: { provider: 'paypal', subscription_id: 'I-1', tier, interval: 'monthly', quantity: 1, status: 'ACTIVE', shortfall_due_at: shortfall } as BillingSubscription });

test('until when uploads are taken past the limit', () => {
  const storage = { scope: 'repository' as const, plan: 'free' as const, current_bytes: 3 * GiB, limit_bytes: GiB, state: 'grace' as const, repository_bytes: 3 * GiB, space_visible: true, can_upgrade: true, grace_until: AT, grace_limit_bytes: 10 * GiB };
  assert.deepEqual(shown(render(createElement(RepositoryStorageView, { storage, isPublic: false }))), { hours: 1, dates: 0 }, 'in the settings of the repository');
  assert.deepEqual(shown(render(createElement(RepositoryStorageNotice, { storage }))), { hours: 1, dates: 0 }, 'on its page');
  assert.deepEqual(shown(render(createElement(RepositoryStorageNotice, { storage: { ...storage, scope: 'space', plan: 'pro' } }))), { hours: 1, dates: 0 }, 'when the space has the limit');
  assert.deepEqual(shown(billing({ storage })), { hours: 1, dates: 0 }, 'under Billing');
});

test('until when a request can be answered', () => {
  const transfer = { id: 'rt_1', repository_id: 'ws_1', repository_name: 'app', source_namespace_id: 'ns_alice', source_slug: 'alice', repository_slug: 'app', destination_namespace_id: 'ns_bob', destination_slug: 'bob',
    destination_kind: 'user', status: 'pending', created_by: alice.id, created_at: '2098-12-26T16:43:00Z', updated_at: '2098-12-26T16:43:00Z', expires_at: AT, can_answer: false, can_cancel: true } as RepositoryTransfer;
  const repository = { id: 'ws_1', name: 'app', slug: 'app', owner_username: 'alice', owner_id: alice.id, owner_namespace_id: 'ns_alice', visibility: 'private' } as Repository;
  assert.deepEqual(shown(render(createElement(TransferNamespace, { repository }), [[['organizations'], []], [['repository-transfer', 'ws_1'], { request: transfer }]])), { hours: 1, dates: 0 }, 'a repository offered to another creator');
  assert.deepEqual(shown(render(createElement(RepositoryTransferInbox), [[['repository-transfers'], { incoming: [{ ...transfer, can_answer: true }], outgoing: [{ ...transfer, id: 'rt_2' }] }]])), { hours: 2, dates: 0 }, 'received and sent');
  const join = { id: 'jr_1', enterprise_id: 'ep_1', enterprise_slug: 'acme-group', enterprise_name: 'Acme Group', organization_id: 'org_1', organization_slug: 'acme', organization_name: 'Acme', asked_by: 'organization',
    status: 'pending', created_by: 'u_mina', created_at: '2098-12-26T16:43:00Z', updated_at: '2098-12-26T16:43:00Z', expires_at: AT, can_answer: true, can_cancel: false } as EnterpriseJoinRequest;
  assert.deepEqual(shown(render(createElement(JoinRequests, { enterpriseId: 'ep_1' }), [[['enterpriseJoins'], { incoming: [join], sent: [] }]])), { hours: 1, dates: 0 }, 'an organization that asks to join');
});

test('until when the settings of an enterprise can change, and until when the launch offer applies', () => {
  const enterprise = { kind: 'enterprise' as const, subject: { kind: 'enterprise' as const, id: 'ep_1' } };
  assert.deepEqual(shown(billing({ ...enterprise, enterprise_settings: { open: true, grace_until: AT } as BillingSpace['enterprise_settings'] })), { hours: 1, dates: 0 }, 'without a subscription');
  assert.deepEqual(shown(billing({ ...enterprise, ...paid('enterprise', AT) })), { hours: 1, dates: 0 }, 'with too few bundles');
  const pricing = render(createElement(Pricing, {}), [[['billing-plans'], { ...DEFAULT_CATALOG, promotion_until: AT }]]);
  assert.deepEqual(shown(pricing), { hours: 1, dates: 0 });
});

test('a moment that has passed is not called the next payment', () => {
  const PAST = '2026-12-01T16:43:00Z', NEXT = { next_billing_at: AT };
  const late = billing({ kind: 'enterprise', subject: { kind: 'enterprise', id: 'ep_1' }, ...paid('enterprise', PAST), ...NEXT });
  assert.ok(late.includes('until then the enterprise&#x27;s settings cannot change'), 'the settings are locked by now');
  const seats = billing({ ...paid('pro', PAST), ...NEXT });
  assert.ok(seats.includes(`before the next payment (${formatDate(AT, 'en')})`), 'seats are asked for before the payment that comes next');
  for (const html of [late, seats]) assert.ok(!html.includes(formatDate(PAST, 'en')));
});

test('what happens by itself keeps the date alone', () => {
  assert.deepEqual(shown(billing({ ...paid('pro', null), people: 1, required_quantity: 1, next_billing_at: AT })), { hours: 0, dates: 2 }, 'the next payment, first on the page and at its plan');
  assert.deepEqual(shown(billing({ ...paid('pro', AT) })), { hours: 0, dates: 1 }, 'too few seats lock nothing: only the payment has a day');
  assert.deepEqual(shown(billing({ entitlement: { tier: 'pro', quantity: 1, storage_bytes: 0 }, ends_at: AT })), { hours: 0, dates: 1 }, 'the end of a cancelled plan');
});

test('the day secrets were saved is written like every other date', () => {
  const html = render(createElement(SecretsPanel, { repoId: 'r1', canWrite: true, nameOf: (id: string) => id }), [[['secrets', 'r1'], { revision: 'r-1', fingerprint: 'a1b2c3', updated_at: AT }]]);
  assert.deepEqual(shown(html), { hours: 0, dates: 1 });
  assert.ok(!html.includes(AT.slice(0, 10)));
});
