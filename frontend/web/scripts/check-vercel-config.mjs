import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';
import ts from 'typescript';
import { OTHER_PAGES } from './page-files.mjs';

const configSource = ts.createSourceFile(
  'vercel.mjs',
  readFileSync(new URL('../vercel.mjs', import.meta.url), 'utf8'),
  ts.ScriptTarget.Latest,
  true,
  ts.ScriptKind.JS,
);
const configDeclaration = configSource.statements
  .filter((statement) => ts.isVariableStatement(statement)
    && statement.modifiers?.some((modifier) => modifier.kind === ts.SyntaxKind.ExportKeyword))
  .flatMap((statement) => statement.declarationList.declarations)
  .find((declaration) => declaration.name.getText(configSource) === 'config');
assert.ok(configDeclaration?.initializer && ts.isCallExpression(configDeclaration.initializer),
  'environment-dependent config must be evaluated as a unit, not partially extracted as a literal',
);

process.env.CXT_API_ORIGIN = 'https://cxthub-api.onrender.com';
process.env.CXT_MCP_ORIGIN = 'https://cxthub-mcp.onrender.com';
process.env.VITE_FIREBASE_API_KEY = 'AIzaSyExampleFirebaseWebApiKey123456';
process.env.VITE_FIREBASE_AUTH_DOMAIN = 'example-firebase-project.firebaseapp.com';
process.env.VITE_FIREBASE_PROJECT_ID = 'example-firebase-project';
delete process.env.CXT_WEB_PROXY_SECRET;
const { WEB_PROXY_HEADER, config, normalizeApiOrigin, normalizeFirebaseWebConfig, posthogHostOrigin, sentryIngestOrigin } = await import('../vercel.mjs');

const serializedConfig = JSON.parse(JSON.stringify(config));
assert.deepEqual(serializedConfig, config);
const bundled = await build({
  entryPoints: [fileURLToPath(new URL('../vercel.mjs', import.meta.url))],
  bundle: true,
  platform: 'node',
  format: 'esm',
  packages: 'external',
  target: 'node20',
  write: false,
});
const bundledURL = `data:text/javascript;base64,${Buffer.from(bundled.outputFiles[0].text).toString('base64')}`;
const compiled = spawnSync(process.execPath, ['--input-type=module', '-e',
  `const { config } = await import(${JSON.stringify(bundledURL)}); process.stdout.write(JSON.stringify(config));`,
], { env: { ...process.env }, encoding: 'utf8' });
assert.equal(compiled.status, 0, compiled.stderr);
assert.deepEqual(JSON.parse(compiled.stdout), serializedConfig,
  'Vercel-style bundling and isolated evaluation must preserve the complete configuration');
for (const [index, rewrite] of serializedConfig.rewrites.entries()) {
  assert.equal(typeof rewrite.source, 'string', `rewrites[${index}].source`);
  assert.equal(typeof rewrite.destination, 'string', `rewrites[${index}].destination`);
  assert.ok(rewrite.destination.length > 0, `rewrites[${index}].destination must not be empty`);
}

// The install scripts: two temporary redirects to the files in distrib/ on main. Vercel applies redirects before
// rewrites, so the catch-all rewrite to the app, which would match both addresses, never answers them.
assert.deepEqual(config.redirects, [
  { source: '/install', destination: 'https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install', permanent: false },
  { source: '/install.ps1', destination: 'https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1', permanent: false },
]);
// The web app's own export has no distrib/; beside the rest of the repository, each redirect names a file there.
const distrib = new URL('../../../distrib/', import.meta.url);
for (const redirect of config.redirects) {
  if (existsSync(distrib)) assert.ok(existsSync(new URL(redirect.source.slice(1), distrib)), `${redirect.source} leads to a file in distrib/`);
  assert.ok(!config.rewrites.some((rewrite) => rewrite.source === redirect.source), `${redirect.source} is not also rewritten`);
}
const catchAll = new RegExp(`^${config.rewrites.at(-1).source}$`);
assert.ok(catchAll.test('/install') && catchAll.test('/install.ps1'),
  'the catch-all rewrite matches the install addresses, which is why they must be redirects');
if (existsSync(distrib)) assert.ok(readFileSync(new URL('install', distrib), 'utf8').startsWith('#!'), 'distrib/install is a script');

assert.deepEqual(config.rewrites.slice(0, 5), [
  { source: '/api/v1/oauth/requests/:path*', destination: 'https://cxthub-mcp.onrender.com/api/v1/oauth/requests/:path*' },
  { source: '/api/:path*', destination: 'https://cxthub-api.onrender.com/api/:path*' },
  { source: '/mcp', destination: 'https://cxthub-mcp.onrender.com/mcp' },
  { source: '/oauth/:path*', destination: 'https://cxthub-mcp.onrender.com/oauth/:path*' },
  { source: '/.well-known/:path*', destination: 'https://cxthub-mcp.onrender.com/.well-known/:path*' },
]);
// The landing page has a file of its own. Every other address that is no file gets one that is not the landing page's: it would
// name "/" as the canonical address of a profile, and hold its text on a settings page (scripts/page-files.mjs).
assert.deepEqual(config.rewrites.slice(5), [
  { source: '/', destination: '/index.html' },
  { source: '/((?!assets/).*)', destination: `/${OTHER_PAGES}` },
]);
const securityHeaders = config.headers.find((entry) => entry.source === '/(.*)').headers;
const policy = securityHeaders.find((header) => header.key === 'Content-Security-Policy').value;
const directives = new Map(policy.split(';').filter((part) => part.trim()).map((part) => {
  const [name, ...sources] = part.trim().split(/\s+/);
  return [name, sources];
}));
assert.deepEqual(directives.get('script-src'), [
  "'self'",
  'https://apis.google.com/js/api.js',
  'https://apis.google.com/_/scs/abc-static/',
], 'Firebase popup bootstrap and iframe modules need narrow script sources');
assert.deepEqual(directives.get('default-src'), ["'self'"]);
assert.deepEqual(directives.get('object-src'), ["'none'"]);
assert.deepEqual(directives.get('base-uri'), ["'none'"]);
assert.deepEqual(directives.get('frame-ancestors'), ["'none'"]);
assert.deepEqual(directives.get('form-action'), ["'self'"]);
assert.deepEqual(directives.get('frame-src'), [
  'https://*.firebaseapp.com', 'https://accounts.google.com',
]);
// Without a Sentry DSN the policy lets the page connect to Firebase and to itself only.
assert.deepEqual(directives.get('connect-src'), [
  "'self'", 'https://*.googleapis.com', 'https://securetoken.googleapis.com', 'https://identitytoolkit.googleapis.com',
], 'a build without VITE_SENTRY_DSN adds nothing to connect-src');
// With one, the origin of its DSN is added to connect-src and to no other directive, and the script policy stays narrow.
function policyWithEnv(extra) {
  const result = spawnSync(process.execPath, ['--input-type=module', '-e',
    "const { config } = await import('./vercel.mjs'); process.stdout.write(config.headers[0].headers.find((h) => h.key === 'Content-Security-Policy').value);",
  ], { cwd: new URL('..', import.meta.url), env: { ...process.env, VITE_SENTRY_DSN: '', VITE_POSTHOG_KEY: '', VITE_POSTHOG_HOST: '', ...extra }, encoding: 'utf8' });
  return result;
}
const policyWith = (dsn) => policyWithEnv({ VITE_SENTRY_DSN: dsn });
const withSentry = policyWith(' https://examplekey@o123456.ingest.us.sentry.io/4510000000000001 ');
assert.equal(withSentry.status, 0, withSentry.stderr);
assert.equal(withSentry.stdout, policy.replace("https://identitytoolkit.googleapis.com;", 'https://identitytoolkit.googleapis.com https://o123456.ingest.us.sentry.io;'),
  'the DSN adds its origin to connect-src and changes nothing else');
assert.ok(!withSentry.stdout.includes('examplekey'), 'the key of a DSN is never put in a header');
assert.equal(policyWith('').stdout, policy, 'an empty VITE_SENTRY_DSN is no DSN');
for (const invalid of [
  'not a url',
  'http://examplekey@o123456.ingest.us.sentry.io/4510000000000001',
  'https://o123456.ingest.us.sentry.io/4510000000000001',
  'https://examplekey:secret@o123456.ingest.us.sentry.io/4510000000000001',
  'https://examplekey@localhost/1',
  'https://examplekey@o123456.ingest.us.sentry.io/project-name',
  'https://examplekey@o123456.ingest.us.sentry.io/1?x=1',
]) {
  const failed = policyWith(invalid);
  assert.notEqual(failed.status, 0, `${invalid} must fail the deployment`);
  assert.ok(failed.stderr.includes('VITE_SENTRY_DSN'), 'the failure names the variable');
  assert.ok(!failed.stderr.includes('secret'), 'the failure does not repeat a credential');
}
// Product analytics: the PostHog host is added to connect-src when both its key and host are set, and to nothing else.
const withAnalytics = policyWithEnv({ VITE_POSTHOG_KEY: 'phc_examplekey', VITE_POSTHOG_HOST: ' https://us.i.posthog.com/ ' });
assert.equal(withAnalytics.status, 0, withAnalytics.stderr);
assert.equal(withAnalytics.stdout, policy.replace('https://identitytoolkit.googleapis.com;', 'https://identitytoolkit.googleapis.com https://us.i.posthog.com;'),
  'the PostHog host adds its origin to connect-src and changes nothing else');
assert.ok(!withAnalytics.stdout.includes('phc_examplekey'), 'the key of a project is never put in a header');
const withBoth = policyWithEnv({ VITE_SENTRY_DSN: 'https://examplekey@o123456.ingest.us.sentry.io/4510000000000001', VITE_POSTHOG_KEY: 'phc_examplekey', VITE_POSTHOG_HOST: 'https://eu.i.posthog.com' });
assert.equal(withBoth.status, 0, withBoth.stderr);
assert.equal(withBoth.stdout, policy.replace('https://identitytoolkit.googleapis.com;', 'https://identitytoolkit.googleapis.com https://o123456.ingest.us.sentry.io https://eu.i.posthog.com;'));
// Without a key the page sends nothing, so the policy is left alone; a host that is not one still fails the deployment.
assert.equal(policyWithEnv({ VITE_POSTHOG_HOST: 'https://us.i.posthog.com' }).stdout, policy, 'a host alone adds nothing');
assert.equal(policyWithEnv({ VITE_POSTHOG_KEY: 'phc_examplekey' }).stdout, policy, 'a key alone adds nothing');
for (const invalid of [
  'not a url',
  'http://us.i.posthog.com',
  'https://us.i.posthog.com/ingest',
  'https://us.i.posthog.com/?x=1',
  'https://us.i.posthog.com/#x',
  'https://user:secret@us.i.posthog.com',
  'https://localhost',
]) {
  for (const key of ['', 'phc_examplekey']) {
    const failed = policyWithEnv({ VITE_POSTHOG_KEY: key, VITE_POSTHOG_HOST: invalid });
    assert.notEqual(failed.status, 0, `${invalid} must fail the deployment`);
    assert.ok(failed.stderr.includes('VITE_POSTHOG_HOST'), 'the failure names the variable');
    assert.ok(!failed.stderr.includes('secret') && !failed.stderr.includes('phc_examplekey'), 'the failure repeats no credential');
  }
}
assert.equal(posthogHostOrigin(undefined), null);
assert.equal(posthogHostOrigin('https://eu.i.posthog.com/'), 'https://eu.i.posthog.com');
assert.equal(sentryIngestOrigin(undefined), null);
assert.equal(sentryIngestOrigin('https://examplekey@sentry.example.com:8443/7'), 'https://sentry.example.com:8443');
// Only the build output Vite names by content is kept for good; everything else, the pages first,
// keeps Vercel's revalidated default. A file under public/assets/ would be copied there unnamed by
// content and kept stale for a year.
const cacheRules = config.headers.filter((entry) => entry.headers.some((header) => header.key.toLowerCase() === 'cache-control'));
assert.deepEqual(cacheRules.map((entry) => entry.source), ['/assets/(.*)'], 'only /assets/ sets Cache-Control');
assert.deepEqual(cacheRules[0].headers, [{ key: 'Cache-Control', value: 'public, max-age=31536000, immutable' }]);
assert.ok(!existsSync(new URL('../public/assets', import.meta.url)), 'public/assets/ would be served under the immutable rule without content names');
const viteConfig = readFileSync(new URL('../vite.config.ts', import.meta.url), 'utf8');
assert.ok(!/assetsDir|assetFileNames|entryFileNames|chunkFileNames/.test(viteConfig), 'the build must keep writing content-named files under assets/');

// The web's proxy secret. Without it the configuration has no `routes`; with it, `routes` alone, with the header on the
// five rewrites to the servers and nowhere else, and every address answered as before.
assert.deepEqual(Object.keys(config).sort(), ['headers', 'redirects', 'rewrites']);
function configWithSecret(secret) {
  return spawnSync(process.execPath, ['--input-type=module', '-e',
    "const { config } = await import('./vercel.mjs'); process.stdout.write(JSON.stringify(config));",
  ], { cwd: new URL('..', import.meta.url), env: { ...process.env, CXT_WEB_PROXY_SECRET: secret }, encoding: 'utf8' });
}
assert.deepEqual(JSON.parse(configWithSecret('').stdout), serializedConfig, 'an empty secret is no secret');
const webProxySecret = 'examplesecret-'.repeat(3);
const signed = configWithSecret(webProxySecret);
assert.equal(signed.status, 0, signed.stderr);
assert.ok(!signed.stdout.includes(webProxySecret), 'the secret is named in the configuration, never written into it');
const signedConfig = JSON.parse(signed.stdout);
assert.deepEqual(Object.keys(signedConfig), ['routes'], 'routes replace the other forms: none is left beside them');
const { routes } = signedConfig;
const expectedTransform = [{
  type: 'request.headers', op: 'set', target: { key: WEB_PROXY_HEADER }, args: '$CXT_WEB_PROXY_SECRET', env: ['CXT_WEB_PROXY_SECRET'],
}];
for (const route of routes) {
  if (route.handle) continue;
  assert.ok(!('caseSensitive' in route), `${route.src} matches in any letter case, as Vercel matches redirects, rewrites and headers`);
  assert.deepEqual(route.transforms, route.dest?.startsWith('https://') ? expectedTransform : undefined, `${route.src}: the header goes to the servers only`);
}
// The routes Vercel's own compiler (@vercel/routing-utils, getTransformedRoutes) makes of the configuration without the
// secret, but for groups around a whole pattern that match nothing more, and one route more: a missing file of /assets/.
const pathParameter = '(?:/((?:[^/]+?)(?:/(?:[^/]+?))*))?';
const headersOf = (entry) => Object.fromEntries(entry.headers.map(({ key, value }) => [key, value]));
assert.deepEqual(routes.map(({ transforms, ...route }) => route), [
  { src: '^/install$', headers: { Location: config.redirects[0].destination }, status: 307 },
  { src: '^/install\\.ps1$', headers: { Location: config.redirects[1].destination }, status: 307 },
  { src: '^/(.*)$', headers: headersOf(config.headers[0]), continue: true },
  { src: '^/assets/(.*)$', headers: headersOf(config.headers[1]), continue: true },
  { handle: 'filesystem' },
  { src: '^/assets/(.*)$', status: 404, headers: { 'Cache-Control': 'no-store' } },
  { src: `^/api/v1/oauth/requests${pathParameter}$`, dest: 'https://cxthub-mcp.onrender.com/api/v1/oauth/requests/$1', check: true },
  { src: `^/api${pathParameter}$`, dest: 'https://cxthub-api.onrender.com/api/$1', check: true },
  { src: '^/mcp$', dest: 'https://cxthub-mcp.onrender.com/mcp', check: true },
  { src: `^/oauth${pathParameter}$`, dest: 'https://cxthub-mcp.onrender.com/oauth/$1', check: true },
  { src: `^/\\.well-known${pathParameter}$`, dest: 'https://cxthub-mcp.onrender.com/.well-known/$1', check: true },
  { src: '^/$', dest: '/index.html', check: true },
  { src: '^/((?!assets/).*)$', dest: '/_app.html', check: true },
]);
const patternOf = (route) => new RegExp(route.src, 'i');
const routeOf = (path) => routes.slice(routes.findIndex((entry) => entry.handle) + 1).find((entry) => patternOf(entry).test(path));
const destinationOf = (path) => {
  const route = routeOf(path);
  return route?.dest && path.replace(patternOf(route), route.dest);
};
for (const [path, destination] of [
  ['/api/v1/health', 'https://cxthub-api.onrender.com/api/v1/health'],
  ['/api/v1/oauth/requests/abc', 'https://cxthub-mcp.onrender.com/api/v1/oauth/requests/abc'],
  ['/mcp', 'https://cxthub-mcp.onrender.com/mcp'],
  ['/oauth/token', 'https://cxthub-mcp.onrender.com/oauth/token'],
  ['/.well-known/oauth-protected-resource/mcp', 'https://cxthub-mcp.onrender.com/.well-known/oauth-protected-resource/mcp'],
  ['/xwell-known/a', '/_app.html'],
  ['/apis', '/_app.html'],
  ['/', '/index.html'],
  ['/index', '/_app.html'],
  ['/acme/repository', '/_app.html'],
  ['/settings/account', '/_app.html'],
  ['/invite/ci_0123', '/_app.html'],
  ['/assets/missing.js', undefined],
  ['/API/v1/health', 'https://cxthub-api.onrender.com/api/v1/health'],
  ['/MCP', 'https://cxthub-mcp.onrender.com/mcp'],
  ['/.WELL-KNOWN/oauth-protected-resource/mcp', 'https://cxthub-mcp.onrender.com/.well-known/oauth-protected-resource/mcp'],
  ['/Assets/missing.js', undefined],
]) assert.equal(destinationOf(path), destination, path);
assert.equal(routeOf('/assets/missing.js').status, 404);
assert.equal(routeOf('/assets/missing.js').headers['Cache-Control'], 'no-store', 'browsers must not keep that a file is missing');
for (const invalid of ['short', `${webProxySecret} `, `${webProxySecret}\n`, `${webProxySecret},${webProxySecret}`, `${webProxySecret}$`, 'x'.repeat(257)]) {
  const failed = configWithSecret(invalid);
  assert.notEqual(failed.status, 0, 'a secret the servers would refuse must fail the deployment');
  assert.ok(failed.stderr.includes('CXT_WEB_PROXY_SECRET must be') && !failed.stderr.includes(webProxySecret), 'the failure names the variable and not its value');
}

assert.equal(normalizeApiOrigin('https://api.example.com'), 'https://api.example.com');
assert.equal(normalizeApiOrigin('https://cxthub-mcp.onrender.com/'), 'https://cxthub-mcp.onrender.com');

assert.equal(
  normalizeApiOrigin(' https://cxtd-123456789.asia-northeast3.run.app/ '),
  'https://cxtd-123456789.asia-northeast3.run.app',
);

for (const invalid of [
  undefined,
  '',
  'http://cxtd-123456789.asia-northeast3.run.app',
  'https://localhost',
  'https://service.example/#fragment',
  'https://service.example/?',
  'https://user:pass@cxtd-123456789.asia-northeast3.run.app',
  'https://cxtd-123456789.asia-northeast3.run.app/api',
  'https://cxtd-123456789.asia-northeast3.run.app/?query=1',
]) {
  assert.throws(() => normalizeApiOrigin(invalid));
}

assert.deepEqual(
  normalizeFirebaseWebConfig({
    VITE_FIREBASE_API_KEY: ' AIzaSyExampleFirebaseWebApiKey123456 ',
    VITE_FIREBASE_AUTH_DOMAIN: 'EXAMPLE-FIREBASE-PROJECT.FIREBASEAPP.COM',
    VITE_FIREBASE_PROJECT_ID: 'example-firebase-project',
  }),
  {
    apiKey: 'AIzaSyExampleFirebaseWebApiKey123456',
    authDomain: 'example-firebase-project.firebaseapp.com',
    projectId: 'example-firebase-project',
  },
);

for (const invalid of [
  {},
  {
    VITE_FIREBASE_API_KEY: 'short',
    VITE_FIREBASE_AUTH_DOMAIN: 'example-firebase-project.firebaseapp.com',
    VITE_FIREBASE_PROJECT_ID: 'example-firebase-project',
  },
  {
    VITE_FIREBASE_API_KEY: 'replace-with-firebase-web-api-key',
    VITE_FIREBASE_AUTH_DOMAIN: 'example-firebase-project.firebaseapp.com',
    VITE_FIREBASE_PROJECT_ID: 'example-firebase-project',
  },
  {
    VITE_FIREBASE_API_KEY: 'AIzaSyExampleFirebaseWebApiKey123456',
    VITE_FIREBASE_AUTH_DOMAIN: 'https://example-firebase-project.firebaseapp.com/path',
    VITE_FIREBASE_PROJECT_ID: 'example-firebase-project',
  },
  {
    VITE_FIREBASE_API_KEY: 'AIzaSyExampleFirebaseWebApiKey123456',
    VITE_FIREBASE_AUTH_DOMAIN: 'example-firebase-project.firebaseapp.com',
    VITE_FIREBASE_PROJECT_ID: '../wrong',
  },
]) {
  assert.throws(() => normalizeFirebaseWebConfig(invalid));
}

for (const name of [
  'CXT_API_ORIGIN',
  'CXT_MCP_ORIGIN',
  'VITE_FIREBASE_API_KEY',
  'VITE_FIREBASE_AUTH_DOMAIN',
  'VITE_FIREBASE_PROJECT_ID',
]) {
  const result = spawnSync(process.execPath, ['--input-type=module', '-e', "import('./vercel.mjs')"], {
    cwd: new URL('..', import.meta.url), env: { ...process.env, [name]: '' }, encoding: 'utf8',
  });
  assert.notEqual(result.status, 0, `missing ${name} must fail deployment`);
  assert.ok(result.stderr.includes(name), `missing ${name} must report its name`);
}

const colocated = spawnSync(process.execPath, ['--input-type=module', '-e', "import('./vercel.mjs')"], {
  cwd: new URL('..', import.meta.url),
  env: { ...process.env, CXT_MCP_ORIGIN: process.env.CXT_API_ORIGIN },
  encoding: 'utf8',
});
assert.notEqual(colocated.status, 0, 'co-located MCP origin must fail deployment');
assert.match(colocated.stderr, /API and MCP must use independent service origins/);

console.log('✓ Vercel config: dynamic export boundary · bundled evaluation · complete rewrites · independent origins · Firebase auth · immutable assets · web proxy secret · fail-closed');
