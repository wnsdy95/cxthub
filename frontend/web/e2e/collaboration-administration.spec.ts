import { expect, test } from '@playwright/test';
import { capturePageErrors, joinOrganization } from './api-fixture';

test('base access, namespace rename, repository move and audit use the real server', async ({page,playwright},testInfo)=>{
 test.skip(!process.env.CXT_E2E_FULLSTACK,'requires real backend');
 const errors=capturePageErrors(page);const origin='http://127.0.0.1:4174';
 const headers={Origin:origin,'X-Cxt-CSRF':'1'};const owner=page.context().request;
 const guest=await playwright.request.newContext({baseURL:origin,extraHTTPHeaders:headers});const suffix=`${Date.now()}-${testInfo.retry}`;
 try{
  for(const [api,email] of [[owner,`admin-owner-${suffix}@example.test`],[guest,`admin-guest-${suffix}@example.test`]] as const){expect((await api.post('/api/v1/auth/session',{headers:{...headers,Authorization:`Bearer dev:${email}:Administration`}})).ok()).toBeTruthy();}
  await owner.patch('/api/v1/me',{headers,data:{locale:'en'}});
  const member=await(await guest.get('/api/v1/me')).json();
  const source=await(await owner.post('/api/v1/organizations',{headers,data:{name:'Source Organization',slug:`source-${suffix}`}})).json();
  const target=await(await owner.post('/api/v1/organizations',{headers,data:{name:'Target Organization',slug:`target-${suffix}`}})).json();
  await joinOrganization(owner,guest,source.id,'@'+member.username,'member',headers);
  const repo=await(await owner.post(`/api/v1/organizations/${source.id}/repositories`,{headers,data:{name:'API'}})).json();
  expect(await(await guest.get('/api/v1/repositories')).json()).toEqual([]);
  await page.goto(`/${source.slug}`);
  await page.getByRole('link',{name:'Policies',exact:true}).click();
  // Hold the real successful response after the server commits. An edit made
  // now used to be overwritten by the delayed mutation success callback.
  let releaseSave!: () => void;
  const savedResponse = new Promise<void>(resolve => { releaseSave = resolve; });
  let firstSave = true;
  await page.route(`**/api/v1/organizations/${source.id}/policy`, async route => {
   if (route.request().method() !== 'PATCH' || !firstSave) { await route.continue(); return; }
   firstSave = false;
   const response = await route.fetch();
   await savedResponse;
   await route.fulfill({ response });
  });
  await page.getByRole('combobox',{name:'Base repository permission',exact:true}).selectOption('puller');
  await page.getByRole('button',{name:'Save',exact:true}).click();
  await expect.poll(async()=>(await(await guest.get('/api/v1/repositories')).json())[0]?.effective_role).toBe('puller');
  await expect(page.getByRole('combobox',{name:'Base repository permission',exact:true})).toBeDisabled();
  releaseSave();
  await expect(page.getByRole('combobox',{name:'Base repository permission',exact:true})).toBeEnabled();
  await page.getByRole('combobox',{name:'Base repository permission',exact:true}).selectOption('');
  await page.getByRole('button',{name:'Save',exact:true}).click();
  await expect.poll(async()=>(await(await guest.get('/api/v1/repositories')).json()).length).toBe(0);
  await page.getByRole('link',{name:'Settings',exact:true}).click();
  const next=`renamed-${suffix}`;
  await page.locator('li',{hasText:'Change organization address'}).getByRole('button',{name:'Change',exact:true}).click();
  await page.getByLabel('New address',{exact:true}).fill(next);
  await page.getByLabel(`Change the address from ${source.slug} to ${next}`,{exact:true}).check();
  await page.getByRole('button',{name:'Change organization address',exact:true}).click();
  await expect(page).toHaveURL(new RegExp(`/${next}$`));
  const old=await owner.get(`/api/v1/public/repositories/${source.slug}/${repo.slug}`);expect(old.ok(),await old.text()).toBeTruthy();
  await page.goto(`/${next}/${repo.slug}?tab=settings`);
  // The creator side asks; nothing moves until the destination accepts.
  await page.getByRole('button',{name:'Send transfer request',exact:true}).click();
  const transfer=page.getByRole('group',{name:'Request a repository transfer',exact:true});
  await transfer.getByLabel('Destination creator',{exact:true}).fill(target.slug);
  await page.getByLabel(`Ask ${target.slug} to take ${next}/${repo.slug}. Its address changes when they accept`,{exact:true}).check();
  await transfer.getByRole('button',{name:'Send transfer request',exact:true}).click();
  await expect(page.getByText(`Waiting for ${target.slug} to accept`)).toBeVisible();
  const waiting=(await(await owner.get(`/api/v1/repositories`)).json()).find((item:{id:string})=>item.id===repo.id);
  expect(waiting.owner_namespace_id).toBe(source.namespace_id);
  // An owner of the destination organization accepts from the list on their profile.
  const me=await(await owner.get('/api/v1/me')).json();
  await page.goto(`/${me.username}`);
  await page.getByRole('button',{name:'Accept and move',exact:true}).click();
  await page.getByRole('dialog').getByRole('button',{name:'Accept and move',exact:true}).click();
  await expect(page).toHaveURL(new RegExp(`/${target.slug}/${repo.slug}\\?tab=settings$`));
  const moved=(await(await owner.get(`/api/v1/repositories`)).json()).find((item:{id:string})=>item.id===repo.id);
  expect(moved.id).toBe(repo.id);expect(moved.owner_namespace_id).toBe(target.namespace_id);
  await page.goto(`/${target.slug}`);
  await page.getByRole('link',{name:'Audit log',exact:true}).click();
  await expect(page.locator('main .ds-rows')).toContainText('Moved a repository to another creator');
  await expect(page.locator('main .ds-rows')).toContainText('req_');
  const [download]=await Promise.all([page.waitForEvent('download'),page.getByRole('button',{name:'Export loaded records (JSONL)',exact:true}).click()]);
  expect(download.suggestedFilename()).toBe('organization-audit.jsonl');
  const exported=await owner.get(`/api/v1/organizations/${target.id}/audit/export?limit=1`);
  expect(exported.ok(),await exported.text()).toBeTruthy();expect(JSON.parse((await exported.text()).trim()).action).toBe('repository.transferred');
  await page.screenshot({path:testInfo.outputPath('organization-audit.png'),fullPage:true});expect(errors).toEqual([]);
 }finally{await guest.dispose();}
});
