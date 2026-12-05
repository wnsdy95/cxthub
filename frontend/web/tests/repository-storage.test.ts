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

test('a repository its space covers shows no limit of its own', () => {
  const shown = render([
    space({ subject: { kind: 'namespace', id: 'ns_acme' }, kind: 'organization', slug: 'acme', name: 'Acme', entitlement: { tier: 'pro', quantity: 1, storage_bytes: 100 * GiB },
      storage: { plan: 'pro', current_bytes: GiB, limit_bytes: 100 * GiB, state: 'active' } }),
    space({ subject: { kind: 'repository', id: 'ws_api' }, kind: 'repository', slug: 'acme/api', name: 'api', parent: { kind: 'namespace', id: 'ns_acme' }, covered_by: 'pro' }),
  ]);
  const start = shown.indexOf('>acme/api</code>');
  assert.ok(start > 0);
  assert.doesNotMatch(shown.slice(start), /role="meter"/, 'the organization holds the limit');
});

test('an organization its enterprise covers shows the Enterprise plan and how the rest of its own plan was refunded', () => {
  const org = (state: 'pending' | 'refunded' | 'none' | 'manual') => space({ subject: { kind: 'namespace', id: `ns_${state}` }, kind: 'organization', slug: state, name: state,
    covered_by: 'enterprise', entitlement: { tier: 'enterprise', quantity: 1, storage_bytes: 0 },
    coverage_refund: { subscription_id: `I-${state}`, ended_at: '2026-12-05T09:00:00Z', state, currency: 'USD', paid_cents: 2400, refund_cents: 1600 } });
  const shown = render([org('pending'), org('refunded'), org('none'), org('manual')]);
  for (const state of ['pending', 'refunded', 'none', 'manual'] as const) {
    const said = (['en', 'ko'] as const).some((locale) => shown.includes(translate(locale, `billing.coverageRefund_${state}`, { date: '', amount: '$16.00' }).split('{date}').join('').slice(-30)));
    assert.ok(said, `the ${state} refund is told`);
  }
  assert.match(shown, /\$16\.00/, 'the amount refunded is shown');
});
