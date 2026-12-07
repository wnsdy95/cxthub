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

test('an organization its enterprise no longer covers tells the refund in the past tense', () => {
  const gone = space({ subject: { kind: 'namespace', id: 'ns_gone' }, kind: 'organization', slug: 'gone', name: 'gone',
    coverage_refund: { subscription_id: 'I-gone', ended_at: '2026-12-07T09:00:00Z', state: 'refunded', currency: 'USD', paid_cents: 1000, refund_cents: 774 } });
  const shown = render([gone]);
  assert.ok(shown.includes('$7.74'), 'the amount refunded is shown');
  assert.match(shown, /was on its enterprise(&#x27;|')s Enterprise plan from/, 'the past tense is told');
  assert.ok(!shown.includes('covers this organization since'), 'the present tense is not told');
});
  const present = translate('en', 'billing.coverageRefund_refunded', { date: '', amount: '$7.74' });
  assert.ok(shown.includes('$7.74'), 'the amount refunded is shown');
  assert.ok(shown.includes(past.split('{date}').join('').slice(-40).replace(/'/g, '&#x27;')) || shown.includes(past.slice(-40)), 'the past tense is told');
  assert.ok(!shown.includes('covers this organization since'), 'the present tense is not told');
  assert.ok(present.length > 0);
});
