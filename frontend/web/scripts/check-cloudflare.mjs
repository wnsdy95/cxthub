// The Cloudflare form of the web host, asked for real: the Worker, wrangler.jsonc and the files of the build run in Cloudflare's
// own runtime on this computer, in front of two stand-ins for the servers. vercel.mjs is checked by check-vercel-config.mjs; here
// the two hosts must answer alike.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';
import { headersFile, redirectsFile, siteOf } from '../cloudflare/site.mjs';
import { OTHER_PAGES } from './page-files.mjs';

const root = fileURLToPath(new URL('..', import.meta.url));
Object.assign(process.env, {
  CXT_API_ORIGIN: 'https://api.example.com',
  CXT_MCP_ORIGIN: 'https://mcp.example.com',
  VITE_FIREBASE_API_KEY: 'AIzaSyExampleFirebaseWebApiKey123456',
  VITE_FIREBASE_AUTH_DOMAIN: 'example-firebase-project.firebaseapp.com',
  VITE_FIREBASE_PROJECT_ID: 'example-firebase-project',
  VITE_SENTRY_DSN: 'https://examplekey@o123456.ingest.us.sentry.io/4510000000000001',
  VITE_POSTHOG_KEY: 'phc_examplekey',
  VITE_POSTHOG_HOST: 'https://us.i.posthog.com',
  // Nothing here asks the internet.
  WRANGLER_SEND_METRICS: 'false',
  CLOUDFLARE_CF_FETCH_ENABLED: 'false',
});
delete process.env.CXT_WEB_PROXY_SECRET;
// With a proxy set, the local runtime asks through Node instead of by itself.
for (const name of ['HTTP_PROXY', 'HTTPS_PROXY', 'ALL_PROXY']) { delete process.env[name]; delete process.env[name.toLowerCase()]; }
const { WEB_PROXY_HEADER, config, hasWebProxySecret } = await import('../vercel.mjs');

// The rules, as they are written.
const site = siteOf(config, WEB_PROXY_HEADER);
assert.deepEqual(site.forwarded, [
  { path: '/api/v1/oauth/requests', below: true, origin: 'https://mcp.example.com' },
  { path: '/api', below: true, origin: 'https://api.example.com' },
  { path: '/mcp', below: false, origin: 'https://mcp.example.com' },
  { path: '/oauth', below: true, origin: 'https://mcp.example.com' },
  { path: '/.well-known', below: true, origin: 'https://mcp.example.com' },
]);
assert.deepEqual(site.headers, [
  ...config.headers[0].headers.map(({ key, value }) => [key, value]),
  ['Strict-Transport-Security', 'max-age=63072000'],
]);
assert.equal(`${site.page}.html`, `/${OTHER_PAGES}`, 'the Worker gives a page of the app the file the build writes for it');
assert.deepEqual(site.redirects, Object.fromEntries(config.redirects.map(({ source, destination }) => [source, destination])));
for (const [change, what] of [
  [{ rewrites: [{ source: '/new/:id', destination: 'https://api.example.com/new/:id' }, ...config.rewrites] }, 'a pattern'],
  [{ rewrites: [{ source: '/new', destination: 'https://api.example.com/other' }, ...config.rewrites] }, 'another path at the server'],
  [{ rewrites: config.rewrites.slice(0, -1) }, 'no rule for the pages'],
  [{ rewrites: config.rewrites.toSpliced(-2, 1) }, 'no rule for the landing page'],
  [{ rewrites: [...config.rewrites.slice(0, -1), { ...config.rewrites.at(-1), destination: '/index.html' }] }, "the landing page's file for every address"],
  [{ headers: [...config.headers, { source: '/new', headers: [] }] }, 'headers for one more address'],
  [{ redirects: [{ source: '/new', destination: '/', permanent: true }] }, 'a permanent redirect'],
  [{ routes: [] }, 'the form with the secret'],
]) assert.throws(() => siteOf({ ...config, ...change }, WEB_PROXY_HEADER), /cannot write this rule/, `${what} must fail the build, not be left out`);
assert.throws(() => headersFile({ ...site, headers: [['X-Long', 'x'.repeat(2000)]] }), /2,000/);

// Every address the servers answer calls the Worker before the files and the pages. So do the pages of an account named "index".
const settings = JSON.parse(readFileSync(join(root, 'wrangler.jsonc'), 'utf8').replace(/^\s*\/\/.*$/gm, '').replace(/ \/\/ .*$/gm, ''));
assert.deepEqual([...settings.assets.run_worker_first].sort(),
  ['/index', '/index/*', ...site.forwarded.filter(({ path }) => !path.startsWith('/api/')).flatMap(({ path, below }) => (below ? [path, `${path}/*`] : [path]))].sort());
assert.equal(settings.observability.enabled, false, 'no log of the requests: the privacy policy names none');

// The build stops before it starts when a setting is missing, and when the secret is in the wrong place.
const buildWith = (env) => spawnSync(process.execPath, ['scripts/build-cloudflare.mjs'], { cwd: root, env: { ...process.env, ...env }, encoding: 'utf8' });
const proxySecret = 'examplesecret-'.repeat(3);
for (const [env, name] of [[{ CXT_API_ORIGIN: '' }, 'CXT_API_ORIGIN'], [{ VITE_SENTRY_DSN: 'no' }, 'VITE_SENTRY_DSN'], [{ CXT_WEB_PROXY_SECRET: proxySecret }, 'CXT_WEB_PROXY_SECRET']]) {
  const failed = buildWith(env);
  assert.notEqual(failed.status, 0, `${name} must fail the build`);
  assert.ok(failed.stderr.includes(name) && !failed.stderr.includes(proxySecret), 'the failure names the variable and not its value');
  assert.equal(failed.stdout, '', 'nothing was built');
}

// Two servers that note what reaches them.
const received = [];
const server = (name) => new Promise((resolve) => {
  const listening = createServer((request, response) => {
    const chunks = [];
    request.on('data', (chunk) => chunks.push(chunk)).on('end', () => {
      received.push({ name, method: request.method, url: request.url, headers: request.headers, body: Buffer.concat(chunks).toString() });
      const path = new URL(request.url, 'http://server').pathname;
      if (path === '/oauth/authorize') {
        response.writeHead(303, { Location: 'https://elsewhere.example.com/consent?x=1', 'Set-Cookie': ['a=1; HttpOnly; Path=/', 'b=2; Secure'] }).end();
      } else if (path === '/api/v1/none') response.writeHead(204).end();
      else if (path === '/api/v1/same') response.writeHead(304, { ETag: '"x"' }).end();
      else if (path === '/api/v1/packed') {
        response.writeHead(200, { 'Content-Type': 'application/json', 'Content-Encoding': 'gzip' }).end(gzipSync('{"packed":true}'));
      } else {
        response.writeHead(path === '/api/v1/refused' ? 403 : 200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store', 'Referrer-Policy': 'no-referrer' })
          .end(JSON.stringify({ server: name }));
      }
    });
  });
  listening.listen(0, '127.0.0.1', () => resolve(listening));
});
const servers = { 'https://api.example.com': await server('api'), 'https://mcp.example.com': await server('mcp') };
const originOf = (origin) => `http://127.0.0.1:${servers[origin].address().port}`;
const local = { ...site, forwarded: site.forwarded.map((rule) => ({ ...rule, origin: originOf(rule.origin) })) };

// A project like the one Cloudflare builds, with a small build in it.
const project = mkdtempSync(join(tmpdir(), 'cxt-web-cloudflare-'));
for (const folder of ['dist/assets', 'dist/data', 'dist/guide', 'dist/legal/privacy']) mkdirSync(join(project, folder), { recursive: true });
cpSync(join(root, 'cloudflare'), join(project, 'cloudflare'), { recursive: true });
symlinkSync(join(root, 'src'), join(project, 'src'), 'junction');
cpSync(join(root, 'wrangler.jsonc'), join(project, 'wrangler.jsonc'));
symlinkSync(join(root, 'node_modules'), join(project, 'node_modules'), 'junction');
for (const [path, text] of Object.entries({
  'cloudflare/site.json': JSON.stringify(local),
  'dist/_headers': headersFile(local),
  'dist/_redirects': redirectsFile(local),
  // As scripts/page-files.mjs writes them: the landing page, the file of every address without one of its own, and the public
  // pages with a fixed address.
  'dist/index.html': '<!doctype html><title>the landing</title>',
  [`dist/${OTHER_PAGES}`]: '<!doctype html><title>the page</title>',
  'dist/pricing.html': '<!doctype html><title>the prices</title>',
  'dist/legal/terms.html': '<!doctype html><title>the terms</title>',
  // Pages beside a folder of their name.
  'dist/legal/privacy.html': '<!doctype html><title>the policy</title>',
  'dist/legal/privacy/2027-01-01.html': '<!doctype html><title>its first version</title>',
  'dist/guide.html': '<!doctype html><title>the guide</title>',
  'dist/guide/an-article.html': '<!doctype html><title>an article</title>',
  'dist/robots.txt': 'User-agent: *\n',
  // A file that an article offers.
  'dist/data/numbers.zip': 'PK\x05\x06',
  'dist/assets/app-abc.js': 'export {};\n',
})) writeFileSync(join(project, path), text);

// As `wrangler dev` runs it: the requests of the Worker go out from Cloudflare's runtime itself. Its createTestHarness sends them
// through Node, where a redirect the Worker would pass on is followed.
const { unstable_startWorker: startWorker } = await import('wrangler');
const start = async (secret) => {
  writeFileSync(join(project, '.dev.vars'), secret === undefined ? '' : `CXT_WEB_PROXY_SECRET=${JSON.stringify(secret)}\n`);
  const worker = await startWorker({
    config: join(project, 'wrangler.jsonc'),
    dev: { server: { hostname: '127.0.0.1', port: 0 }, inspector: false, watch: false, persist: false, logLevel: 'none' },
  });
  return { worker, url: await worker.url };
};
let web;
try {
  web = await start(proxySecret);
  const ask = async (path, init = {}) => {
    received.length = 0;
    const response = await fetch(web.url.origin + path, { redirect: 'manual', ...init });
    return { response, status: response.status, headers: response.headers, body: await response.text(), reached: received.map(({ name, url }) => `${name} ${url}`) };
  };
  const opened = { headers: { 'Sec-Fetch-Mode': 'navigate' } };
  const securityHeaders = (answered, path) => {
    for (const [key, value] of site.headers) assert.equal(answered.headers.get(key), value, `${path}: ${key}`);
  };

  // Pages and files, opened in a browser and asked for by a program.
  for (const [status, paths] of [
    [200, ['/acme/repository', '/acme/repository?tab=commits', '/Pricing', '/apis', '/xwell-known/a', '/index', '/index/', '/index/index?tab=members', '/acme/index', '/acme/a.b', '/acme/', '//acme',
      '/settings/account', '/invite/ci_0123', '/login/device?code=A', '/w/0123', '/no-such-name']],
    // What no page of the app has for an address, and no name of an account.
    [404, ['/legal', '/legal/', '/legal/no-such', '/legal/privacy/2026-12-31', '/guide/no-such-article', '/pricing/more', '/mcp/more', '/a/b/c/d', '/wp-login.php', '/.env', '/settings/none', '/%E0%A4%A']],
  ]) {
    for (const path of paths) {
      for (const init of [{}, opened]) {
        const page = await ask(path, init);
        assert.deepEqual([page.status, page.body.includes('the page'), page.reached], [status, true, []], path);
        securityHeaders(page, path);
        assert.equal(page.headers.get('Cache-Control'), 'public, max-age=0, must-revalidate', `${path}: a deployment is seen at once`);
      }
    }
  }
  // A browser that holds such a page asks whether it is still the same.
  const known = (await ask('/a/b/c/d')).headers.get('ETag');
  assert.ok(known);
  assert.equal((await ask('/a/b/c/d', { headers: { 'If-None-Match': known } })).status, 304);
  for (const [path, title] of [['/', 'the landing'], ['/?utm_source=x', 'the landing'], ['/pricing', 'the prices'], ['/pricing?plan=pro', 'the prices'], ['/legal/terms', 'the terms'], ['/legal/privacy', 'the policy'], ['/legal/privacy/2027-01-01', 'its first version'], ['/legal/privacy/2027-01-01?lang=ko', 'its first version'], ['/guide', 'the guide'], ['/guide/an-article', 'an article'], ['/guide/an-article?utm_source=x', 'an article'], ['/_app', 'the page']]) {
    const page = await ask(path, opened);
    assert.deepEqual([page.status, page.body.includes(title), page.reached], [200, true, []], path);
    securityHeaders(page, path);
    assert.equal(page.headers.get('Cache-Control'), 'public, max-age=0, must-revalidate', path);
  }
  for (const [path, page] of [['/index.html', '/'], ['/_app.html', '/_app'], ['/pricing/', '/pricing'], ['/pricing.html', '/pricing'], ['/guide/', '/guide'], ['/guide.html', '/guide'], ['/guide/an-article/', '/guide/an-article'], ['/legal/privacy/', '/legal/privacy'], ['/legal/privacy/2027-01-01/', '/legal/privacy/2027-01-01']]) {
    const other = await ask(path, opened);
    assert.deepEqual([other.status, other.headers.get('Location')], [307, page], `${path}: one address for a page`);
  }
  const file = await ask('/robots.txt');
  assert.equal(file.body, 'User-agent: *\n');
  securityHeaders(file, '/robots.txt');
  const data = await ask('/data/numbers.zip', opened);
  assert.deepEqual([data.status, data.body, data.headers.get('Content-Type'), data.reached], [200, 'PK\x05\x06', 'application/zip', []]);
  securityHeaders(data, '/data/numbers.zip');
  const asset = await ask('/assets/app-abc.js');
  assert.equal(asset.status, 200);
  assert.match(asset.headers.get('Content-Type'), /javascript/);
  assert.equal(asset.headers.get('Cache-Control'), 'public, max-age=31536000, immutable');
  securityHeaders(asset, '/assets/app-abc.js');
  for (const path of ['/assets/missing.js', '/Assets/app-abc.js']) {
    const missing = await ask(path);
    assert.deepEqual([missing.status, missing.headers.get('Cache-Control'), missing.reached], [404, 'no-store', []], path);
    assert.ok(!missing.body.includes('the page'), 'the page is no answer for a missing file');
    securityHeaders(missing, path);
  }
  for (const path of ['/_headers', '/_redirects', '/cloudflare/site.json', '/wrangler.jsonc']) {
    const hidden = await ask(path);
    assert.ok(!hidden.body.includes('Content-Security-Policy') && !hidden.body.includes('127.0.0.1') && !hidden.body.includes('raw.githubusercontent'), `${path} is not served`);
  }

  // The install scripts.
  for (const [path, name] of [['/install', 'install'], ['/install.ps1', 'install.ps1'], ['/Install', 'install']]) {
    const redirect = await ask(path);
    assert.deepEqual([redirect.status, redirect.headers.get('Location')], [307, `https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/${name}`], path);
  }

  // What the servers answer, and which of the two. The prefix is sent in lower case; the rest stays as it was written.
  for (const [path, reached] of [
    ['/api/v1/health', 'api /api/v1/health'],
    ['/api', 'api /api'],
    ['/api/v1/oauth/requests/abc', 'mcp /api/v1/oauth/requests/abc'],
    ['/api/v1/oauth/requestsabc', 'api /api/v1/oauth/requestsabc'],
    ['/mcp', 'mcp /mcp'],
    ['/oauth/token', 'mcp /oauth/token'],
    ['/.well-known/oauth-protected-resource/mcp', 'mcp /.well-known/oauth-protected-resource/mcp'],
    ['/API/v1/Health?q=A%2Fb&x=%EA%B0%80', 'api /api/v1/Health?q=A%2Fb&x=%EA%B0%80'],
    ['/MCP', 'mcp /mcp'],
    ['/.WELL-KNOWN/a', 'mcp /.well-known/a'],
    ['/api/v1/a%2Fb%20c//d', 'api /api/v1/a%2Fb%20c//d'],
    ['/api//elsewhere.example.com/x', 'api /api//elsewhere.example.com/x'],
    ['/api/../oauth/token', 'mcp /oauth/token'],
    ['/api/v1/files/app.js', 'api /api/v1/files/app.js'],
  ]) {
    const answered = await ask(path);
    assert.deepEqual([answered.status, answered.reached], [200, [reached]], path);
    assert.equal(answered.headers.get('Cache-Control'), 'no-store', `${path}: the server's own header stays`);
    securityHeaders(answered, path);
  }
  // Signing in and consent are opened as pages: still the servers'.
  for (const path of ['/api/v1/identity/saml/x/start', '/oauth/consent', '/.well-known/a']) assert.equal((await ask(path, opened)).reached.length, 1, path);

  // The request arrives as the browser sent it, but for what proves the way it came.
  const sent = await ask('/api/v1/things?a=1', {
    method: 'POST',
    body: '{"name":"\uac00"}',
    headers: {
      'Content-Type': 'application/json', Origin: 'https://web.example.com', Referer: 'https://web.example.com/x', Cookie: 'cxt_session=s1; other=2',
      Authorization: 'Bearer t', 'X-Cxt-CSRF': '1',
      [WEB_PROXY_HEADER]: 'made-up', 'X-Forwarded-For': '192.0.2.1, 192.0.2.2', Forwarded: 'for=192.0.2.1', 'X-Real-IP': '192.0.2.1', 'True-Client-IP': '192.0.2.1',
    },
  });
  assert.equal(sent.status, 200);
  const [arrived] = received;
  assert.deepEqual([arrived.method, arrived.url, arrived.body], ['POST', '/api/v1/things?a=1', '{"name":"\uac00"}']);
  for (const [key, value] of Object.entries({
    'content-type': 'application/json', origin: 'https://web.example.com', referer: 'https://web.example.com/x', cookie: 'cxt_session=s1; other=2',
    authorization: 'Bearer t', 'x-cxt-csrf': '1', [WEB_PROXY_HEADER.toLowerCase()]: proxySecret,
    host: new URL(originOf('https://api.example.com')).host,
  })) assert.equal(arrived.headers[key], value, key);
  assert.ok(arrived.headers['x-forwarded-for'], 'the address Cloudflare saw is passed on');
  assert.ok(!JSON.stringify(arrived.headers).includes('192.0.2.'), 'no address the visitor wrote');

  // Answers pass as they are.
  const consent = await ask('/oauth/authorize?client=1', opened);
  assert.deepEqual([consent.status, consent.headers.get('Location'), consent.headers.getSetCookie(), consent.reached.length],
    [303, 'https://elsewhere.example.com/consent?x=1', ['a=1; HttpOnly; Path=/', 'b=2; Secure'], 1], 'a redirect is not followed, and each cookie is set');
  assert.equal((await ask('/api/v1/none', { method: 'DELETE' })).status, 204);
  assert.equal((await ask('/api/v1/same', { headers: { 'If-None-Match': '"x"' } })).status, 304);
  assert.equal((await ask('/api/v1/packed')).body, '{"packed":true}');
  assert.equal((await ask('/api/v1/refused')).status, 403);
  const head = await ask('/api/v1/health', { method: 'HEAD' });
  assert.deepEqual([head.status, head.body, received[0].method], [200, '', 'HEAD']);

  // A server that is not there: an answer that is not in our servers' form.
  await new Promise((resolve) => { servers['https://mcp.example.com'].close(resolve); servers['https://mcp.example.com'].closeAllConnections(); });
  const gone = await ask('/mcp');
  assert.deepEqual([gone.status, gone.headers.get('Cache-Control'), gone.headers.get('Content-Type')], [502, 'no-store', 'text/plain; charset=utf-8']);
  securityHeaders(gone, '/mcp without a server');
  await web.worker.dispose();

  // Without the secret, or with one the servers would refuse, nothing reaches them. The pages stay.
  for (const secret of [undefined, 'short', `${proxySecret}\n`]) {
    web = await start(secret);
    assert.throws(() => { if (!hasWebProxySecret(secret)) throw new Error('none'); }, 'vercel.mjs refuses it too');
    const refused = await ask('/api/v1/health');
    assert.deepEqual([refused.status, refused.reached], [503, []]);
    assert.ok(!refused.body.includes('examplesecret'));
    assert.equal((await ask('/acme/repository')).status, 200);
    await web.worker.dispose();
  }
  web = undefined;
} finally {
  await web?.worker.dispose().catch(() => {});
  for (const listening of Object.values(servers)) { listening.close(); listening.closeAllConnections(); }
  rmSync(project, { recursive: true, force: true });
}
console.log('✓ Cloudflare: same rules as vercel.mjs · files and pages · missing assets · ordered forwarding · visitor address · secret · redirects and cookies · fail-closed');
