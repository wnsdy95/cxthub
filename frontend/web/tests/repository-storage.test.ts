import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate } from '../src/i18n/index.tsx';
import { BillingSettings } from '../src/components/BillingSettings.tsx';
import type { BillingSpace } from '../src/billing.ts';
import type { User } from '../src/types.ts';

const GiB = 1024 ** 3;
const alice = { id: 'u_alice', username: 'alice', name: 'Alice', email: 'alice@example.test' } as User;

function render(spaces: BillingSpace[]): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  client.setQueryData(['me'], alice);
  client.setQueryData(['billing'], { promotion_until: '2027-01-01T00:00:00Z', spaces });
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, createElement(BillingSettings))));
}

function space(over: Partial<BillingSpace>): BillingSpace {
  return { subject: { kind: 'namespace', id: 'ns_alice' }, kind: 'user', slug: 'alice', name: 'Alice',
    entitlement: { tier: 'free', quantity: 1, storage_bytes: 0 }, subscription: null, next_billing_at: null, ends_at: null, pending_approval: false,
    payer_left: false, promotion_eligible: false, storage: { plan: '', current_bytes: 0, limit_bytes: 0, state: 'metering' }, ...over } as BillingSpace;
}

test('each repository of a space shows what it holds against its own limit, and a grace while it lasts', () => {
  const shown = render([
    space({}),
    space({ subject: { kind: 'repository', id: 'ws_free' }, kind: 'repository', slug: 'alice/free', name: 'free', parent: { kind: 'namespace', id: 'ns_alice' },
      storage: { plan: 'free', current_bytes: GiB / 2, limit_bytes: GiB, state: 'active' } }),
    space({ subject: { kind: 'repository', id: 'ws_old' }, kind: 'repository', slug: 'alice/old', name: 'old', parent: { kind: 'namespace', id: 'ns_alice' },
      storage: { plan: 'free', current_bytes: 3 * GiB, limit_bytes: GiB, state: 'grace', grace_until: '2026-12-11T00:00:00Z', grace_limit_bytes: 10 * GiB } }),
    space({ subject: { kind: 'repository', id: 'ws_full' }, kind: 'repository', slug: 'alice/full', name: 'full', parent: { kind: 'namespace', id: 'ns_alice' },
      storage: { plan: 'free', current_bytes: GiB, limit_bytes: GiB, state: 'read_only' } }),
  ]);
  const row = (slug: string) => {
    const start = shown.indexOf(`>${slug}</code>`);
    const next = shown.indexOf('billing-repository-head', start + 1);
    return shown.slice(start, next < 0 ? undefined : next);
  };
  assert.match(row('alice/free'), /role="meter"[^>]*aria-valuemax="1073741824"/, 'Free counts against 1 GiB');
  const grace = (locale: 'en' | 'ko') => translate(locale, 'billing.grace', { date: '', limit: '10 GiB' }).split('{date}')[0];
  const old = row('alice/old');
  assert.ok(old.includes('10 GiB'), 'the grace names its limit');
  assert.ok(old.includes(grace('en').slice(-20)) || old.includes(grace('ko').slice(-20)), 'the grace is shown');
  assert.doesNotMatch(row('alice/free'), /10 GiB/, 'no grace without one');
  assert.ok(row('alice/full').includes('class="warn-red"'), 'a full repository says it takes no new uploads');
});

test('a repository its space covers shows no limit of its own, nor a Basic to buy', () => {
  const shown = render([
    space({ subject: { kind: 'namespace', id: 'ns_acme' }, kind: 'organization', slug: 'acme', name: 'Acme', entitlement: { tier: 'pro', quantity: 3, storage_bytes: 30 * GiB },
      storage: { plan: 'pro', current_bytes: GiB, limit_bytes: 30 * GiB, state: 'active' } }),
    space({ subject: { kind: 'repository', id: 'ws_api' }, kind: 'repository', slug: 'acme/api', name: 'api', parent: { kind: 'namespace', id: 'ns_acme' }, covered_by: 'pro' }),
  ]);
  const start = shown.indexOf('>acme/api</code>');
  assert.ok(start > 0);
  assert.doesNotMatch(shown.slice(start), /role="meter"/, 'the organization holds the limit');
  assert.doesNotMatch(shown.slice(start), /Subscribe to Basic/, 'Pro covers it');
});

test('a repository of a space with the operator\'s plan buys nothing of its own', () => {
  const shown = render([
    space({ subject: { kind: 'namespace', id: 'ns_team' }, kind: 'organization', slug: 'team', name: 'Team',
      storage: { plan: 'team', current_bytes: GiB, limit_bytes: 5 * GiB, state: 'active' } }),
    space({ subject: { kind: 'repository', id: 'ws_ops' }, kind: 'repository', slug: 'team/ops', name: 'ops', parent: { kind: 'namespace', id: 'ns_team' }, covered_by: 'operator' }),
  ]);
  const row = shown.slice(shown.indexOf('>team/ops</code>'));
  assert.ok(row.includes(translate('en', 'billing.coveredBy_operator')) || row.includes(translate('ko', 'billing.coveredBy_operator')), 'the operator\'s plan covers it');
  assert.doesNotMatch(row, /role="meter"|Subscribe to Basic/);
});

test('a repository on Basic counts against 10 GiB, whatever its seats, and offers no second Basic', () => {
  const shown = render([
    space({}),
    space({ subject: { kind: 'repository', id: 'ws_basic' }, kind: 'repository', slug: 'alice/basic', name: 'basic', parent: { kind: 'namespace', id: 'ns_alice' },
      entitlement: { tier: 'basic', quantity: 5, storage_bytes: 10 * GiB }, people: 5, required_quantity: 5, next_billing_at: '2027-01-01T00:00:00Z',
      subscription: { provider: 'paypal', subscription_id: 'I-B', subject: { kind: 'repository', id: 'ws_basic' }, created_by: 'u_alice', tier: 'basic', interval: 'annual', quantity: 5,
        status: 'ACTIVE', current_period_end: '2027-01-01T00:00:00Z', promo: true, activated_at: '2026-12-06T00:00:00Z', shortfall_due_at: null,
        created_at: '2026-12-06T00:00:00Z', updated_at: '2026-12-06T00:00:00Z' },
      storage: { plan: 'basic', current_bytes: 3 * GiB, limit_bytes: 10 * GiB, state: 'active' } }),
  ]);
  const row = shown.slice(shown.indexOf('>alice/basic</code>'));
  assert.match(row, /role="meter"[^>]*aria-valuemax="10737418240"/, 'Basic counts against 10 GiB');
  assert.doesNotMatch(row, /Subscribe to Basic/, 'an active Basic is not bought twice');
  assert.doesNotMatch(row, /billing-shortfall/, 'five seats cover five writers');
  assert.match(row, /type="number"[^>]*value="5"/, 'its seats can be changed');
});

