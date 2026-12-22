import { expect, test } from '@playwright/test';
import { capturePageErrors } from './api-fixture';
import type { SAMLConnection } from '../src/federation';
import type { CredentialAssurancesView, EnterpriseAccessPolicyInput, EnterpriseAccessPolicyView } from '../src/federation';

test('credential approvals require recent verification, isolate a target and recover from stale state', async ({ page }, testInfo) => {
 test.skip(!process.env.CXT_E2E_FULLSTACK, 'requires PostgreSQL identity API');
 const errors = capturePageErrors(page); const origin = 'http://127.0.0.1:4174';
 const headers = { Origin: origin, 'X-Cxt-CSRF': '1' }; const client = page.context().request;
 const suffix = `${Date.now()}-${testInfo.retry}`;
 expect((await client.post('/api/v1/auth/session', { headers: { ...headers, Authorization: `Bearer dev:assurance-${suffix}@example.test:Assurance` } })).ok()).toBeTruthy();
 await client.patch('/api/v1/me', { headers, data: { locale: 'en' } });
 const e = await (await client.post('/api/v1/enterprises', { headers, data: { name: 'Assurance Group', slug: `assurance-${suffix}` } })).json();
 for (let i = 0; i < 2; i++) expect((await client.post('/api/v1/me/cli-tokens', { headers })).ok()).toBeTruthy();
 const endpoint = `/api/v1/enterprises/${e.id}/credential-assurances`;
 const inventory = await client.get(endpoint); expect(inventory.ok()).toBeTruthy();
 let view = await inventory.json() as CredentialAssurancesView;
 expect(view.credentials).toHaveLength(2); expect(view.browser_proof).toBeUndefined();
 expect(new Set(view.credentials.map(c => c.id)).size).toBe(2);
 for (const c of view.credentials) expect(c.id).toMatch(/^cred_[0-9a-f]{32}$/);
 expect(JSON.stringify(view)).not.toContain('tkh_');
 await page.setViewportSize({ width: 1280, height: 1200 });
 await page.goto(`/enterprises/${e.slug}?tab=identity`);
 const section = page.getByRole('region', { name: 'CLI and MCP identity approvals' });
 await expect(section.getByRole('button', { name: 'Approve this connection' }).first()).toBeDisabled();
 await section.getByText('Maximum approval duration', { exact: true }).click();
 await section.getByLabel('Hours', { exact: true }).fill('1');
 await section.getByRole('button', { name: 'Save duration and invalidate previous approvals' }).click();
 await expect.poll(async () => ((await (await client.get(endpoint)).json()) as CredentialAssurancesView).policy?.max_age_hours).toBe(1);
 view = await (await client.get(endpoint)).json() as CredentialAssurancesView;
 // UI transitions use an explicit transport fixture. Signed SAML approval
 // and mutation/race authorization are exercised against real PostgreSQL in Go.
 const proof = { protocol: 'saml' as const, connection_revision: 'sc_fixture', policy_revision: view.policy!.revision };
 view.browser_proof = proof; view.approval_available_until = new Date(Date.now() + 60_000).toISOString();
 await page.route(`**${endpoint}`, route => route.fulfill({ json: view }));
 const target = view.credentials[0].id; const sibling = view.credentials[1].id; let stale = true;
 await page.route(`**${endpoint}/${target}`, async route => {
  expect(route.request().method()).toBe('POST'); expect(route.request().postDataJSON()).toEqual(proof);
  if (stale) { delete view.browser_proof; await route.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'Verification changed. Refresh and verify again.' } } }); return; }
  view.credentials[0] = { ...view.credentials[0], state: 'approved', protocol: 'saml', authenticated_at: new Date().toISOString(), verified_until: new Date(Date.now() + 3_600_000).toISOString() };
  await route.fulfill({ json: { status: 'approved' } });
 });
 await page.route(`**${endpoint}/${target}/revoke`, async route => {
  view.credentials[0] = { ...view.credentials[0], state: 'revoked' }; await route.fulfill({ json: { status: 'revoked' } });
 });
 await page.reload();
 const row = section.locator(`li[data-credential="${target}"]`);
 await row.getByRole('button', { name: 'Approve this connection' }).click();
 await expect(section.getByRole('alert')).toContainText('Verification changed');
 await expect(row.getByRole('button', { name: 'Approve this connection' })).toBeDisabled();
 stale = false; view.browser_proof = proof;
 await section.getByRole('button', { name: 'Refresh connections' }).click();
 await row.getByRole('button', { name: 'Approve this connection' }).click();
 await expect(row).toContainText('Identity approved');
 await expect(section.locator(`li[data-credential="${sibling}"]`)).toContainText('Not approved');
 await row.getByRole('button', { name: 'Revoke approval' }).click();
 await expect(row).toContainText('Approval revoked');
 await page.setViewportSize({ width: 390, height: 844 });
 await section.scrollIntoViewIfNeeded();
 expect(await section.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
 await section.screenshot({ path: testInfo.outputPath('credential-assurances.png') });
 expect(errors).toEqual([]);
});

test('identity UI reports availability and clears secrets after a revisioned save', async ({ page }, testInfo) => {
 test.skip(!process.env.CXT_E2E_FULLSTACK, 'requires real base identity API');
 await page.setViewportSize({ width: 1280, height: 1400 });
 const errors = capturePageErrors(page); const origin = 'http://127.0.0.1:4174';
 const headers = { Origin: origin, 'X-Cxt-CSRF': '1' }; const owner = page.context().request;
 const suffix = `${Date.now()}-${testInfo.retry}`;
 expect((await owner.post('/api/v1/auth/session', { headers: { ...headers, Authorization: `Bearer dev:oidc-owner-${suffix}@example.test:Identity` } })).ok()).toBeTruthy();
 await owner.patch('/api/v1/me', { headers, data: { locale: 'en' } });
 const e = await (await owner.post('/api/v1/enterprises', { headers, data: { name: 'Identity Group', slug: `identity-${suffix}` } })).json();
 await page.goto(`/enterprises/${e.slug}?tab=identity`);
 const section = page.getByRole('region', { name: 'OpenID Connect identity' });
 await expect(section).toContainText('Your operator has not enabled identity connections yet.');
 await expect(section.getByRole('button', { name: 'Verify with identity provider' })).toHaveCount(0);
 // UI interaction fixtures only. Signed callbacks, authorization and replay use
 // the real provider adapter/API/PostgreSQL in flow_pg_test.go.
 const endpoint = `/api/v1/enterprises/${e.id}/oidc`;
 let connection: Record<string, string> | undefined;
 let submitted: Record<string, string> | undefined;
 await page.route(`**${endpoint}`, async (route) => {
  if (route.request().method() === 'POST') {
   submitted = route.request().postDataJSON();
   expect(submitted!.revision).toBe('');
   expect(submitted!.client_secret).toBe('synthetic-browser-secret');
   connection = { enterprise_id: e.id, domain: submitted!.domain, issuer: submitted!.issuer, client_id: submitted!.client_id, auth_method: submitted!.auth_method, revision: 'oc_fixture' };
  }
  await route.fulfill({ json: { available: true, configured: Boolean(connection), callback_uri: `${origin}/api/v1/auth/enterprise/oidc/callback`, connection, linked: false } });
 });
 await page.reload();
 await section.getByText('Configure OpenID Connect', { exact: true }).click();
 await section.getByLabel('Verified company domain', { exact: true }).fill('example.test');
 await section.getByLabel('Issuer URL', { exact: true }).fill('https://issuer.example.test');
 await section.getByLabel('Client ID', { exact: true }).fill('fixture-client');
 await section.getByLabel('Client secret', { exact: true }).fill('synthetic-browser-secret');
 await section.getByRole('button', { name: 'Save identity connection' }).click();
 await expect(section).toContainText('https://issuer.example.test');
 await section.getByText('Configure OpenID Connect', { exact: true }).click();
 await expect(section.getByLabel('Client secret', { exact: true })).toHaveValue('');
 await expect(section).toContainText('This browser session has not been verified.');
 await expect(page.locator('.enterprise-identity-intro')).toContainText('Single sign-on becomes required only once an owner turns on Require SSO below.');
 await section.screenshot({ path: testInfo.outputPath('enterprise-identity.png') });
 expect(submitted?.domain).toBe('example.test');
 expect(errors).toEqual([]);
});

test('SAML settings keep metadata edits revisioned and show supported scope', async ({ page }, testInfo) => {
 test.skip(!process.env.CXT_E2E_FULLSTACK, 'requires real base identity API');
 await page.setViewportSize({ width: 1280, height: 1400 });
 const errors = capturePageErrors(page); const origin = 'http://127.0.0.1:4174';
 const headers = { Origin: origin, 'X-Cxt-CSRF': '1' }; const owner = page.context().request;
 const suffix = `${Date.now()}-${testInfo.retry}`;
 expect((await owner.post('/api/v1/auth/session', { headers: { ...headers, Authorization: `Bearer dev:saml-owner-${suffix}@example.test:SAML` } })).ok()).toBeTruthy();
 await owner.patch('/api/v1/me', { headers, data: { locale: 'en' } });
 const e = await (await owner.post('/api/v1/enterprises', { headers, data: { name: 'SAML Group', slug: `saml-${suffix}` } })).json();
 await page.goto(`/enterprises/${e.slug}?tab=identity`);
 const section = page.getByRole('region', { name: 'SAML 2.0 identity' });
 await expect(section).toContainText('Your operator has not enabled identity connections yet.');
 const endpoint = `/api/v1/enterprises/${e.id}/saml`;
 let connection: SAMLConnection | undefined; let submitted: Record<string, string> | undefined;
 await page.route(`**${endpoint}`, async route => {
  if (route.request().method() === 'POST') {
   submitted = route.request().postDataJSON();
   expect(submitted!.revision).toBe('');
   connection = { enterprise_id: e.id, domain: submitted!.domain, issuer: 'https://idp.example.test', revision: 'sc_fixture', certificate: 'synthetic-public-certificate' };
  }
  await route.fulfill({ json: { available: true, configured: Boolean(connection), connection, entity_id: `${origin}/api/v1/auth/enterprise/saml/${e.id}/metadata`, acs: `${origin}/api/v1/auth/enterprise/saml/${e.id}/acs`, linked: false } });
 });
 await page.reload(); await section.getByText('Configure SAML', { exact: true }).click();
 await section.getByLabel('Verified company domain', { exact: true }).fill('example.test');
 await section.getByLabel('Identity provider metadata XML').fill('<EntityDescriptor>synthetic UI fixture</EntityDescriptor>');
 await section.getByRole('button', { name: 'Save identity connection' }).click();
 await expect(section).toContainText('https://idp.example.test');
 await section.getByText('Configure SAML', { exact: true }).click();
 await expect(section.getByLabel('Identity provider metadata XML')).toHaveValue('');
 await expect(section).toContainText('Unsolicited login, encrypted assertions and single logout are not supported.');
 await expect(section.getByRole('link', { name: 'Open service provider metadata' })).toHaveAttribute('href', `${origin}/api/v1/auth/enterprise/saml/${e.id}/metadata`);
 let revision = 0;
 await page.route(`**${endpoint}/signing`, async route => {
  const input = route.request().postDataJSON(); expect(input.revision).toBe(connection!.revision);
  connection = { ...connection!, revision: `sc_signing_${++revision}` };
  if (input.action === 'prepare') connection.rotation = { id: 'sr_fixture', state: 'prepared', certificate: 'next-public', created_at: new Date().toISOString() };
  else if (input.action === 'activate') {
   expect(input.trust_confirmed).toBe(true);
   connection.certificate = 'next-public';
   connection.rotation = { ...connection.rotation!, state: 'active', certificate: 'old-public', activated_at: new Date().toISOString() };
  } else if (input.action === 'retire') { expect(connection.rotation?.verified_at).toBeTruthy(); delete connection.rotation; }
  else throw new Error(`Unexpected action ${input.action}`);
  await route.fulfill({ json: { available: true, configured: true, connection, entity_id: `${origin}/api/v1/auth/enterprise/saml/${e.id}/metadata`, acs: `${origin}/api/v1/auth/enterprise/saml/${e.id}/acs`, linked: false } });
 });
 const signing = section.getByRole('region', { name: 'Request signing certificate' });
 await signing.getByRole('button', { name: 'Prepare new certificate' }).click();
 await expect(signing.getByRole('button', { name: 'Activate new certificate' })).toBeDisabled();
 await signing.getByRole('checkbox').check();
 await signing.getByRole('button', { name: 'Activate new certificate' }).click();
 await expect(signing.getByRole('button', { name: 'Retire previous key' })).toBeDisabled();
 await expect(signing.getByRole('button', { name: 'Restore previous certificate' })).toBeEnabled();
 // This simulates the query after the real signed callback, exercised in PG tests.
 connection!.rotation!.verified_at = new Date().toISOString();
 await page.reload();
 await expect(signing).toContainText('This does not prove that the provider enforces request signatures.');
 await signing.getByRole('button', { name: 'Retire previous key' }).click();
 await page.getByRole('dialog', { name: 'Retire the previous key?', exact: true }).getByRole('button', { name: 'Retire previous key', exact: true }).click();
 await expect(signing.getByRole('button', { name: 'Prepare new certificate' })).toBeVisible();
 expect(connection!.rotation).toBeUndefined();
 await section.screenshot({ path: testInfo.outputPath('enterprise-saml.png') });
 expect(submitted?.metadata).toContain('synthetic UI fixture'); expect(errors).toEqual([]);
});

test('owner recovery confirms saved codes, rejects stale state and never restores a displayed secret', async ({ page }, testInfo) => {
 test.skip(!process.env.CXT_E2E_FULLSTACK, 'requires PostgreSQL identity API');
 const errors = capturePageErrors(page); const headers = { Origin: 'http://127.0.0.1:4174', 'X-Cxt-CSRF': '1' };
 const client = page.context().request; const suffix = `${Date.now()}-${testInfo.retry}`;
 expect((await client.post('/api/v1/auth/session', { headers: { ...headers, Authorization: `Bearer dev:recovery-${suffix}@example.test:Recovery` } })).ok()).toBeTruthy();
 await client.patch('/api/v1/me', { headers, data: { locale: 'en' } });
 const e = await (await client.post('/api/v1/enterprises', { headers, data: { name: 'Recovery Group', slug: `recovery-${suffix}` } })).json();
 const root = `/api/v1/enterprises/${e.id}`; const endpoint = `${root}/owner-recovery`;
 const initial = await client.get(endpoint); expect(initial.ok()).toBeTruthy();
 let view = await initial.json(); expect(view.ready).toBe(false);
 expect((await client.post(`${endpoint}/prepare`, { headers, data: { revision: view.revision } })).status()).toBe(401);
 await page.goto(`/enterprises/${e.slug}?tab=identity`);
 const section = page.getByRole('region', { name: 'Owner recovery preparation' });
 await expect(section.getByRole('button', { name: 'Prepare recovery code', exact: true })).toBeDisabled();
 // Explicit UI transport fixture: the real signed login + recovery lifecycle
 // and PostgreSQL serialization/rollback are independently tested in Go.
 const secret = 'cxt-recovery-' + 'z'.repeat(43); let fresh = true; let stale = true;
 await page.route(`**${root}/credential-assessment`, route => route.fulfill({ json: fresh ? { state: 'verified', protocol: 'oidc', authenticated_at: new Date().toISOString(), verified_until: new Date(Date.now() + 3_600_000).toISOString() } : { state: 'verification_changed' } }));
 await page.route(`**${endpoint}`, route => route.fulfill({ json: view }));
 await page.route(`**${endpoint}/prepare`, async route => {
  expect(route.request().postDataJSON()).toEqual({ revision: view.revision });
  view = { ...view, revision: 'or_prepared', pending_until: new Date(Date.now() + 600_000).toISOString() };
  await route.fulfill({ headers: { 'Cache-Control': 'no-store' }, json: { revision: view.revision, code: secret, pending_until: view.pending_until } });
 });
 await page.route(`**${endpoint}/confirm`, async route => {
  expect(route.request().postDataJSON()).toEqual({ revision: 'or_prepared', code: secret });
  if (stale) { await route.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'Recovery changed. Refresh and try again.' } } }); return; }
  view = { available: true, revision: 'or_ready', state: 'ready', ready: true };
  await route.fulfill({ json: { status: 'saved' } });
 });
 await page.route(`**${endpoint}/redeem`, async route => {
  expect(route.request().postDataJSON()).toEqual({ code: secret });
  view = { available: true, revision: 'or_consumed', state: 'consumed', ready: false, repair_until: new Date(Date.now() + 600_000).toISOString() };
  await route.fulfill({ json: view });
 });
 await page.reload();
 await section.getByRole('button', { name: 'Prepare recovery code', exact: true }).click();
 await expect(section.locator('.recovery-code')).toHaveText(secret);
 await section.getByLabel('Re-enter the saved new code').fill(secret);
 await section.getByRole('button', { name: 'Confirm saved code' }).click();
 await expect(section.getByRole('alert')).toContainText('Recovery changed');
 await expect(section.getByRole('status').first()).toContainText('No confirmed recovery code');
 stale = false;
 await section.getByRole('button', { name: 'Confirm saved code' }).click();
 await expect(section.getByRole('status').first()).toContainText('A saved recovery code is ready');
 await expect(section.locator('.recovery-code')).toHaveCount(0);
 fresh = false; await page.reload();
 await expect(section.getByRole('button', { name: 'Prepare replacement code' })).toBeDisabled();
 await expect(section.locator('.recovery-code')).toHaveCount(0);
 await section.getByText('Use a saved recovery code', { exact: true }).click();
 await section.getByLabel('Saved recovery code', { exact: true }).fill(secret);
 await section.getByRole('button', { name: 'Use code and verify recovery' }).click();
 await expect(section.getByRole('status').first()).toContainText('Recovery code used');
 await expect(section.getByLabel('Saved recovery code', { exact: true })).toHaveValue('');
 await expect(section).toContainText('Recovery verification for this browser expires:');
 expect(await page.evaluate(value => JSON.stringify([localStorage, sessionStorage]).includes(value), secret)).toBe(false);
 await page.setViewportSize({ width: 390, height: 844 }); await section.scrollIntoViewIfNeeded();
 expect(await section.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
 await section.screenshot({ path: testInfo.outputPath('owner-recovery.png') });
 expect(errors).toEqual([]);
});

test('Require SSO is changed only from a verified browser, with recovery in place, and says what it enforces', async ({ page }, testInfo) => {
 test.skip(!process.env.CXT_E2E_FULLSTACK, 'requires PostgreSQL identity API');
 const errors = capturePageErrors(page); const headers = { Origin: 'http://127.0.0.1:4174', 'X-Cxt-CSRF': '1' };
 const client = page.context().request; const suffix = `${Date.now()}-${testInfo.retry}`;
 expect((await client.post('/api/v1/auth/session', { headers: { ...headers, Authorization: `Bearer dev:access-${suffix}@example.test:Access` } })).ok()).toBeTruthy();
 await client.patch('/api/v1/me', { headers, data: { locale: 'en' } });
 const e = await (await client.post('/api/v1/enterprises', { headers, data: { name: 'Access Group', slug: `access-${suffix}` } })).json();
 const endpoint = `/api/v1/enterprises/${e.id}/access-policy`;
 const initial = await client.get(endpoint); expect(initial.ok()).toBeTruthy();
 let view = await initial.json() as EnterpriseAccessPolicyView;
 expect(view.policy.require_sso).toBe(false); expect(view.credential.state).toBe('unverified');
 // The real server refuses activation from an unverified browser.
 expect((await client.put(endpoint, { headers, data: { revision: view.policy.revision, require_sso: true, require_mfa: false, accepted_amr: [], accepted_acr: [] } })).status()).toBe(403);
 await page.goto(`/enterprises/${e.slug}?tab=identity`);
 const section = page.getByRole('region', { name: 'Require SSO' });
 await expect(section.getByRole('status')).toContainText('Require SSO is off.');
 await expect(section).toContainText('This browser is not verified for this Enterprise');
 await expect(section).toContainText('an owner must save a recovery code');
 await expect(section.getByRole('button', { name: 'Save policy' })).toBeDisabled();
 // Explicit UI transport fixture: verification, MFA evidence and the lockout
 // guards are exercised against real PostgreSQL in Go.
 view = { ...view, credential: { state: 'verified', protocol: 'oidc' }, evidence_amr: ['pwd', 'mfa'], recovery_ready: true, recoverable_owners: 1 };
 let saved: EnterpriseAccessPolicyInput | undefined;
 await page.route(`**${endpoint}`, async route => {
  if (route.request().method() === 'PUT') {
   saved = route.request().postDataJSON() as EnterpriseAccessPolicyInput;
   view = { ...view, policy: { ...view.policy, revision: 'ap_saved', require_sso: saved.require_sso, require_mfa: saved.require_mfa, accepted_amr: saved.accepted_amr, accepted_acr: saved.accepted_acr }, credential_mfa: saved.require_mfa };
  }
  await route.fulfill({ headers: { 'Cache-Control': 'no-store' }, json: view });
 });
 await page.reload();
 await expect(section).toContainText('This browser passes the policy.');
 await expect(section.getByText('pwd, mfa')).toBeVisible();
 await expect(section).toContainText('Owners with a saved recovery code: 1.');
 await section.getByLabel('Require SSO for repository access').check();
 await section.getByLabel('Also require multi-factor sign-in').check();
 await section.getByLabel('Accepted OIDC amr values (one per line)').fill(' mfa \nmfa\nhwk');
 await section.getByRole('button', { name: 'Save policy' }).click();
 await expect(page.getByRole('dialog')).toContainText('CLI tokens and MCP connections'); expect(saved).toBeUndefined();
 await page.getByRole('dialog').getByRole('button', { name: 'Save policy' }).click();
 await expect(section.getByRole('status').first()).toContainText('Require SSO is on.');
 expect(saved).toMatchObject({ require_sso: true, require_mfa: true, accepted_amr: ['mfa', 'hwk'], accepted_acr: [] });
 expect(saved?.revision).toBeTruthy();
 await page.setViewportSize({ width: 390, height: 844 }); await section.scrollIntoViewIfNeeded();
 expect(await section.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
 await section.screenshot({ path: testInfo.outputPath('require-sso.png') });
 expect(errors).toEqual([]);
});
