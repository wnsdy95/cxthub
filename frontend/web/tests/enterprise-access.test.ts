import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { ApiError, enterpriseAccessRefusal } from '../src/api.ts';
import { errorText } from '../src/accountText.ts';
import { translate, I18nProvider, type MsgKey, type Vars } from '../src/i18n/index.tsx';
import { ENTERPRISE_FEATURES } from '../src/billing.ts';
import { useUiStore } from '../src/store.ts';
import { EnterpriseAccessNotice } from '../src/components/EnterpriseAccessBanner.tsx';
import { acceptedValues } from '../src/components/EnterpriseAccessPolicy.tsx';

const refused = (code: string, details?: Record<string, unknown>) => new ApiError('server text', code, 403, undefined, details);

test('a Require SSO refusal names its Enterprise and a same-site verification page, nothing else', () => {
  const details = { enterprise: 'acme', reason: 'sso', verify_path: '/enterprises/acme?tab=identity' };
  assert.deepEqual(enterpriseAccessRefusal(refused('enterprise_sso_required', details)), { enterprise: 'acme', reason: 'sso', verifyPath: '/enterprises/acme?tab=identity' });
  assert.equal(enterpriseAccessRefusal(refused('enterprise_mfa_required', details))?.reason, 'mfa');
  assert.equal(enterpriseAccessRefusal(refused('forbidden', details)), undefined);
  assert.equal(enterpriseAccessRefusal(refused('enterprise_sso_required', { ...details, verify_path: 'https://evil.example/enterprises/acme' })), undefined);
  assert.equal(enterpriseAccessRefusal(refused('enterprise_sso_required', { ...details, verify_path: '//evil.example/enterprises/' })), undefined);
  assert.equal(enterpriseAccessRefusal(refused('enterprise_sso_required')), undefined);
  assert.equal(enterpriseAccessRefusal(new Error('enterprise_sso_required')), undefined);
});

test('a refusal reads as the policy, in both languages, not as a missing permission', () => {
  const error = refused('enterprise_mfa_required', { enterprise: 'acme', verify_path: '/enterprises/acme?tab=identity' });
  assert.match(errorText((key: MsgKey, vars?: Vars) => translate('en', key, vars), error), /requires multi-factor sign-in/);
  assert.equal(errorText((key: MsgKey, vars?: Vars) => translate('ko', key, vars), refused('enterprise_sso_required', { enterprise: 'acme', verify_path: '/enterprises/acme?tab=identity' })), translate('ko', 'enterpriseAccess.refusedSSO', { enterprise: 'acme' }));
});

test('the banner links to the verification page', () => {
  const html = renderToStaticMarkup(createElement(I18nProvider, null, createElement(EnterpriseAccessNotice, { refusal: { enterprise: 'acme', reason: 'sso', verifyPath: '/enterprises/acme?tab=identity' }, onDismiss: () => {} })));
  assert.match(html, /role="alert"/);
  assert.match(html, /href="\/enterprises\/acme\?tab=identity"/);
  assert.match(html, /acme/);
});

test('any refused query or mutation is kept for the banner until dismissed', () => {
  useUiStore.getState().setEnterpriseAccess({ enterprise: 'acme', reason: 'mfa', verifyPath: '/enterprises/acme?tab=identity' });
  assert.equal(useUiStore.getState().enterpriseAccess?.reason, 'mfa');
  useUiStore.getState().setEnterpriseAccess(null);
  assert.equal(useUiStore.getState().enterpriseAccess, null);
});

test('accepted MFA values are one per line, trimmed and without repeats', () => {
  assert.deepEqual(acceptedValues(' mfa \n\nhwk\nmfa\n'), ['mfa', 'hwk']);
  assert.deepEqual(acceptedValues(''), []);
});

test('Required SSO and MFA are claimed; the IP allowlist not until the hosted service can use it', () => {
  assert.equal(ENTERPRISE_FEATURES.find((f) => f.key === 'requiredSso')?.ready, true);
  assert.equal(ENTERPRISE_FEATURES.find((f) => f.key === 'mfa')?.ready, true);
  assert.equal(ENTERPRISE_FEATURES.find((f) => f.key === 'ipAllowlist')?.ready, false);
});
