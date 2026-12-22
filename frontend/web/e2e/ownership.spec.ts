import { expect, test } from '@playwright/test';
import { capturePageErrors, joinOrganization } from './api-fixture';

test('organization owner administers an admin-created private repository and loses inheritance after demotion', async ({ page, playwright }, testInfo) => {
 test.skip(!process.env.CXT_E2E_FULLSTACK, 'requires the real development backend');
 const errors = capturePageErrors(page);
 const origin = 'http://127.0.0.1:4174';
 const headers = { Origin: origin, 'X-Cxt-CSRF': '1' };
 const owner = page.context().request;
 const admin = await playwright.request.newContext({ baseURL: origin, extraHTTPHeaders: headers });
 const suffix = `${Date.now()}-${testInfo.retry}`;
 try {
  expect((await owner.post('/api/v1/auth/session', {headers:{...headers, Authorization:`Bearer dev:org-owner-${suffix}@example.test:Organization Owner`}})).ok()).toBeTruthy();
  const me = await (await owner.get('/api/v1/me')).json();
  expect((await owner.patch('/api/v1/me', {headers,data:{locale:'en'}})).ok()).toBeTruthy();
  expect((await admin.post('/api/v1/auth/session', {headers:{Authorization:`Bearer dev:org-admin-${suffix}@example.test:Organization Admin`}})).ok()).toBeTruthy();
  const teammate = await (await admin.get('/api/v1/me')).json();
  const org = await (await owner.post('/api/v1/organizations', {headers,data:{name:'Owner Access',slug:`owner-access-${suffix}`}})).json();
  // Nobody is added directly: the teammate is invited and accepts.
  expect((await owner.patch(`/api/v1/organizations/${org.id}/members/${teammate.id}`,{headers,data:{role:'admin'}})).status()).toBe(409);
  await joinOrganization(owner, admin, org.id, '@'+teammate.username, 'admin', headers);
  const response = await admin.post(`/api/v1/organizations/${org.id}/repositories`,{data:{name:'private-api'}});
  expect(response.ok(),await response.text()).toBeTruthy();
  const repo = await response.json();
  expect(repo.owner_id).toBe(teammate.id);
  const inherited = (await (await owner.get('/api/v1/repositories')).json()).find((r: {id:string}) => r.id===repo.id);
  expect(inherited.effective_role).toBe('owner');
  expect(inherited.can_transfer_ownership).toBe(true);
  await page.goto(`/${org.slug}/${repo.slug}?tab=settings`);
  await expect(page.getByText('Change URL (slug)',{exact:true})).toBeVisible();
  await expect(page.getByText('Change the primary owner',{exact:true})).toBeVisible();
  expect((await owner.patch(`/api/v1/repositories/${repo.id}`,{headers,data:{secrets_policy:'owner'}})).ok()).toBeTruthy();
  await page.screenshot({path:testInfo.outputPath('organization-owner-settings.png'),fullPage:true});
  // Give another person ownership first, then demote the original owner.
  expect((await owner.patch(`/api/v1/organizations/${org.id}/members/${teammate.id}`,{headers,data:{role:'owner'}})).ok()).toBeTruthy();
  await page.goto(`/${org.slug}`);
  await page.getByRole('link',{ name: 'Members', exact: true }).click();
  await page.getByRole('combobox',{name:`Change ${me.name}'s organization role`}).selectOption('member');
  await expect.poll(async () => (await (await owner.get('/api/v1/repositories')).json()).length).toBe(0);
  await page.getByRole('link',{name:'Repositories',exact:true}).click();
  await expect(page.locator('.ds-card',{hasText:'private-api'}).getByRole('link')).toHaveCount(0);
  expect((await owner.patch(`/api/v1/repositories/${repo.id}`,{headers,data:{secrets_policy:'members'}})).status()).toBe(403);
  expect((await owner.get(`/api/v1/public/repositories/${org.slug}/${repo.slug}`)).status()).toBe(404);
  expect(errors).toEqual([]);
 } finally { await admin.dispose(); }
});

test('real server enforces organization teams and enterprise policy through the browser', async ({ page, playwright }, testInfo) => {
 test.skip(!process.env.CXT_E2E_FULLSTACK, 'requires the real development backend');
 const errors = capturePageErrors(page);
 const origin = 'http://127.0.0.1:4174';
 const headers = { Origin: origin, 'X-Cxt-CSRF': '1' };
 const owner = page.context().request;
 const member = await playwright.request.newContext({ baseURL: origin, extraHTTPHeaders: headers });
 const suffix = `${Date.now()}-${testInfo.retry}`;
 try {
  const login = await owner.post('/api/v1/auth/session', {headers:{...headers, Authorization:`Bearer dev:ownership-${suffix}@example.test:Ownership Owner`}});
  expect(login.ok(), await login.text()).toBeTruthy();
  const me = await (await owner.get('/api/v1/me')).json();
  expect((await owner.patch('/api/v1/me', {headers,data:{locale:'en'}})).ok()).toBeTruthy();
  expect((await member.post('/api/v1/auth/session', {headers:{Authorization:`Bearer dev:teammate-${suffix}@example.test:Team Member`}})).ok()).toBeTruthy();
  const teammate = await (await member.get('/api/v1/me')).json();
  const created = await owner.post('/api/v1/organizations', {headers,data:{name:'Acme Engineering',slug:`acme-${suffix}`}});
  expect(created.ok(), await created.text()).toBeTruthy();
  const org = await created.json();
  await joinOrganization(owner, member, org.id, '@'+teammate.username, 'member', headers);
  const createdRepo = await owner.post(`/api/v1/organizations/${org.id}/repositories`,{headers,data:{name:'Backend'}});
  expect(createdRepo.ok(),await createdRepo.text()).toBeTruthy();
  const repo = await createdRepo.json();
  expect(repo.effective_role).toBe('owner');
  expect(await (await member.get('/api/v1/repositories')).json()).toEqual([]);
  await page.goto(`/${org.slug}`);
  await expect(page.locator('.acct-cols h1')).toHaveText('Acme Engineering');
  await page.getByRole('link',{name:'Teams',exact:true}).click();
  await page.locator('summary',{hasText:'Create team'}).click();
  await page.getByLabel('Team name',{exact:true}).fill('Backend');
  await page.getByLabel('Team slug',{exact:true}).fill('backend');
  await page.getByRole('button',{name:'Create team',exact:true}).click();
  await expect(page.locator('#team-name')).toHaveText('Backend');
  await page.getByText('Edit team details', {exact:true}).click();
  const edit = page.locator('section[aria-labelledby="team-name"] details');
  await edit.getByLabel('Team name', {exact:true}).fill('Platform');
  await edit.getByLabel('Description', {exact:true}).fill('API and storage');
  await edit.getByRole('button', {name:'Save',exact:true}).click();
  await expect(page.locator('#team-name')).toHaveText('Platform');
  await page.getByRole('combobox',{name:'Select an organization member'}).selectOption(teammate.id);
  await page.getByRole('button',{name:'Add member',exact:true}).click();
  await expect(page.locator('section[aria-labelledby="team-members"] .ds-rows').first()).toContainText('Team Member');
  await page.getByRole('combobox',{name:'Select a repository you administer'}).selectOption(repo.id);
  await page.getByRole('button',{name:'Grant access',exact:true}).click();
  await expect.poll(async()=> (await (await member.get('/api/v1/repositories')).json())[0]?.effective_role).toBe('member');
  expect((await member.get(`/api/v1/public/repositories/${org.slug}/${repo.slug}`)).ok()).toBeTruthy();
  await page.screenshot({path:testInfo.outputPath('organization-teams.png'),fullPage:true});
  await page.locator('section[aria-labelledby="team-members"] .ds-rows').first().getByRole('button',{name:'Remove Team Member',exact:true}).click();
  await page.getByRole('dialog',{name:'Remove Team Member from this team?',exact:true}).getByRole('button',{name:'Remove',exact:true}).click();
  await expect.poll(async()=> (await (await member.get('/api/v1/repositories')).json()).length).toBe(0);
  expect((await member.get(`/api/v1/public/repositories/${org.slug}/${repo.slug}`)).status()).toBe(404);

  // Direct grants require an explicit removal decision; team removal alone
  // must not revoke an independently granted collaborator role.
  const invitation = await owner.post(`/api/v1/repositories/${repo.id}/invites`, {headers,data:{email:teammate.email,role:'puller',expires_in_days:1}});
  expect(invitation.ok(),await invitation.text()).toBeTruthy();
  const invite = await invitation.json();
  const accepted = await member.post(`/api/v1/invites/${invite.token}/accept`,{data:{}});
  expect(accepted.ok(),await accepted.text()).toBeTruthy();
  await page.getByRole('link',{ name: 'Members', exact: true }).click();
  await page.locator('section[aria-labelledby="organization-members"] li').filter({hasText:'Team Member'}).getByRole('button',{name:/^Remove/}).click();
  const removal = page.locator('form').filter({has:page.getByRole('combobox',{name:'Direct repository access',exact:true})});
  await expect(removal.getByRole('button',{name:'Remove',exact:true})).toBeDisabled();
  await page.getByRole('combobox',{name:'Direct repository access',exact:true}).selectOption('revoke');
  await removal.getByRole('button',{name:'Remove',exact:true}).click();
  await expect(page.locator('section[aria-labelledby="organization-members"] li').filter({hasText:'Team Member'})).toHaveCount(0);
  await expect.poll(async()=> (await (await member.get('/api/v1/repositories')).json()).length).toBe(0);

  await page.goto(`/${me.username}`);
  await page.getByRole('button', { name: /, Profile menu$/ }).click();
  await page.getByRole('link', { name: 'My enterprises', exact: true }).click();
  await page.getByRole('link', { name: 'Create enterprise', exact: true }).click();
  const createForm = page.locator('.account-main .ds-form');
  await createForm.getByLabel('Enterprise name',{exact:true}).fill('Acme Group');
  await createForm.getByLabel('URL slug',{exact:true}).fill(`group-${suffix}`);
  await createForm.getByRole('button',{name:'Create',exact:true}).click();
  await expect(page.locator('.acct-cols h1')).toHaveText('Acme Group');
  await expect(page).toHaveURL(new RegExp(`/enterprises/group-${suffix}$`));
  // An owner of both sides asks by the organization's slug, and it joins at once.
  await page.getByLabel('Organization slug',{exact:true}).fill(org.slug);
  await page.getByRole('button',{name:'Ask to join',exact:true}).click();
  await expect(page.locator('.enterprise-organizations')).toContainText('Acme Engineering');
  await expect(page.locator('.enterprise-usage')).toContainText('Acme Engineering');
  await page.getByRole('link',{name:'Shared policies',exact:true}).click();
  await page.getByLabel('Allow public repositories',{exact:true}).uncheck();
  await page.getByRole('button',{name:'Save',exact:true}).click();
  await expect.poll(async()=> (await (await owner.get(`/api/v1/organizations/${org.id}/effective-policy`)).json()).allow_public_repositories).toBe(false);
  expect((await owner.patch(`/api/v1/repositories/${repo.id}`,{headers,data:{visibility:'public'}})).status()).toBe(403);
  await page.screenshot({path:testInfo.outputPath('enterprise-policies.png'),fullPage:true});
  expect(errors).toEqual([]);
 } finally { await member.dispose(); }
});
