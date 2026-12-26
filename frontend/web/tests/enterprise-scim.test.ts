import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ENTERPRISE_FEATURES } from '../src/billing';
import { SCIM_ACTIVE_TOKENS, scimActiveTokens, scimRemainingAccess } from '../src/enterpriseSCIM';
import { enterpriseJoinPath, parseRoute } from '../src/route';
import { translate } from '../src/i18n';

test('what a deactivated identity still holds is said in words, in both languages', () => {
  assert.deepEqual(scimRemainingAccess('enterprise:owner'), { key: 'enterpriseSCIM.remaining_enterprise', values: { role: 'owner' } });
  assert.deepEqual(scimRemainingAccess('organization:acme:owner'), { key: 'enterpriseSCIM.remaining_organization', values: { name: 'acme', role: 'owner' } });
  assert.deepEqual(scimRemainingAccess('repository:acme/api:creator'), { key: 'enterpriseSCIM.remaining_repository', values: { name: 'acme/api' } });
  assert.equal(scimRemainingAccess('later:thing').key, 'enterpriseSCIM.remaining_other');
  for (const locale of ['en', 'ko'] as const) {
    const item = scimRemainingAccess('organization:acme:owner');
    const text = translate(locale, item.key, item.values);
    assert.ok(text.includes('acme') && text.includes('owner'), `${locale}: ${text}`);
  }
});

test('an enterprise holds five unrevoked tokens', () => {
  const token = (revoked?: string) => ({ id: 't', enterprise_id: 'e', name: 'n', created_by: 'u', created_at: '', revoked_at: revoked });
  assert.equal(SCIM_ACTIVE_TOKENS, 5);
  assert.equal(scimActiveTokens({ tokens: [token(), token('2026-12-01T00:00:00Z'), token()] }), 2);
  assert.equal(scimActiveTokens(undefined), 0);
});

test('a refused verification has a page, whatever the code, and the list of enterprises keeps its address', () => {
  assert.deepEqual(parseRoute('/settings/enterprises', '?enterprise=ent_1&refused=old_company_sign_in'), { kind: 'verificationRefused', reason: 'old_company_sign_in', enterprise: 'ent_1' });
  assert.deepEqual(parseRoute('/settings/enterprises', '?refused=old_login'), { kind: 'verificationRefused', reason: 'old_login' });
  assert.deepEqual(parseRoute('/settings/enterprises', '?refused=%3Cb%3Enew'), { kind: 'verificationRefused', reason: 'failed' });
  assert.deepEqual(parseRoute('/settings/enterprises', ''), { kind: 'account', section: 'enterprises' });
  assert.deepEqual(parseRoute('/settings/organizations', '?refused=failed'), { kind: 'account', section: 'organizations' });
});

test('the join page has its own address, and SCIM is no longer coming', () => {
  assert.equal(enterpriseJoinPath('acme corp'), '/enterprises/acme%20corp/join');
  assert.deepEqual(parseRoute('/enterprises/acme/join', ''), { kind: 'enterpriseJoin', slug: 'acme' });
  assert.deepEqual(parseRoute('/enterprises/acme', ''), { kind: 'enterprise', slug: 'acme' });
  assert.deepEqual(parseRoute('/enterprises/acme/other', ''), { kind: 'notFound' });
  assert.equal(ENTERPRISE_FEATURES.find((feature) => feature.key === 'scim')?.ready, true);
});
