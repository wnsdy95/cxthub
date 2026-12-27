import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { pageFile } from '../scripts/page-files.mjs';
import { parseRoute } from '../src/route';
import { DEFAULT_DESCRIPTION, DEFAULT_TITLE, FIXED_PAGES, pageMeta, SITE_ORIGIN } from '../src/pageMeta';

const meta = (path: string, search = '', signInShown = false) => pageMeta(parseRoute(path, search), signInShown);

// Public pages: an English title and description, and a canonical address on cxthub.io without the query.
assert.deepEqual(meta('/'), { title: DEFAULT_TITLE, description: DEFAULT_DESCRIPTION, canonical: 'https://cxthub.io/', noindex: false });
assert.equal(meta('/pricing').canonical, 'https://cxthub.io/pricing');
assert.equal(meta('/pricing').title, 'Pricing · CXTHub');
assert.equal(meta('/legal/terms').canonical, 'https://cxthub.io/legal/terms');
assert.equal(meta('/legal/refund').title, 'Refund Policy · CXTHub');
assert.equal(meta('/legal/privacy').title, 'Privacy Policy · CXTHub');
assert.equal(meta('/legal/privacy').canonical, 'https://cxthub.io/legal/privacy');
assert.deepEqual(meta('/alex/notes', '?tab=sessions&session=claude:abc'), {
  title: 'alex/notes · CXTHub',
  description: 'Read the Claude Code and Codex sessions behind the commits of alex/notes on CXTHub.',
  canonical: 'https://cxthub.io/alex/notes',
  noindex: false,
});
assert.equal(meta('/alex').canonical, 'https://cxthub.io/alex');
assert.equal(meta('/guide').canonical, 'https://cxthub.io/guide');
for (const page of ['/', '/pricing', '/guide', '/legal/terms', '/alex/notes']) {
  const { title, description } = meta(page);
  assert.ok(description.length >= 50 && description.length <= 170, `${page}: description length ${description.length}`);
  assert.ok(title.length <= 70, `${page}: title length ${title.length}`);
  // English only.
  assert.ok(/^[\x20-\x7e\u00b7\u2014]+$/.test(title + description), `${page}: non-English text`);
}

// Screens for one signed-in person, and the sign-in card drawn over a page, are not indexed and name no canonical address.
for (const [path, search] of [
  ['/settings/account', ''], ['/settings/billing', ''], ['/settings/deletions', ''], ['/settings/organizations/new', ''], ['/settings/repositories/new', ''],
  ['/settings/requests/r1', ''], ['/invite/ci_0123', ''], ['/login/device', '?code=ABCD'], ['/login/email', '?mode=resetPassword&oobCode=abc'], ['/connect/github', ''],
  ['/connect/mcp', '?request=x'], ['/w/0123456789abcdef', ''], ['/enterprises/acme/join', ''], ['/settings', ''],
  ['/alex/notes', '?tab=settings'], ['/alex/notes', '?tab=members'], ['/alex/notes', '?tab=connections'],
] as const) {
  const m = meta(path, search);
  assert.equal(m.noindex, true, `${path}${search} must be noindex`);
  assert.equal(m.canonical, null, `${path}${search} must have no canonical`);
}
assert.equal(meta('/alex/private', '', true).noindex, true);
assert.equal(meta('/', '', true).title, 'Sign in · CXTHub');

// The pages with a fixed address: the sitemap names the same ones, and each has a file that says what it is without running
// the app, as the previews of a link read it.
const sitemap = readFileSync('public/sitemap.xml', 'utf8');
assert.deepEqual([...sitemap.matchAll(/<loc>([^<]*)<\/loc>/g)].map((match) => match[1]).sort(), ['/', ...FIXED_PAGES].map((path) => SITE_ORIGIN + path).sort());
const index = readFileSync('index.html', 'utf8');
const content = (html: string, key: string) => [...html.matchAll(new RegExp(`<meta (?:name|property)="${key}" content="([^"]*)" />`, 'g'))].map((match) => match[1]);
for (const path of FIXED_PAGES) {
  const { title, description, canonical, noindex } = meta(path);
  assert.equal(noindex, false, path);
  const html = pageFile(index, meta(path));
  assert.equal(/<title>([^<]*)<\/title>/.exec(html)?.[1], title);
  for (const key of ['og:title', 'twitter:title']) assert.deepEqual(content(html, key), [title], `${path}: ${key}`);
  for (const key of ['description', 'og:description', 'twitter:description']) assert.deepEqual(content(html, key), [description], `${path}: ${key}`);
  assert.deepEqual(content(html, 'og:url'), [canonical]);
  assert.ok(html.includes(`<link rel="canonical" href="${canonical}" />`) && !html.includes('No canonical link'));
  // Everything else, the picture among it, is the page every address gets.
  const rest = (page: string) => page.split('\n').filter((line) => !/<title>|canonical|"og:url"|"(og:|twitter:)?(title|description)"/.test(line));
  assert.deepEqual(rest(html), rest(index), path);
}
assert.ok(pageFile(index, { title: 'A "<b>" & c', description: '$& $1', canonical: 'https://cxthub.io/x' }).includes('<title>A &quot;&lt;b&gt;&quot; &amp; c</title>'));
assert.deepEqual(content(pageFile(index, { title: 'a', description: '$& $1', canonical: 'https://cxthub.io/x' }), 'description'), ['$&amp; $1']);
for (const [what, changed, named] of [
  ['a line that is missing', index.replace('og:title', 'og:other'), /og:title/],
  ['a line that is there twice', index.replace('<title>', '<title>a</title><title>'), /title/],
  ['an address of its own', index.replace('</head>', '<link rel="canonical" href="https://cxthub.io/" /></head>'), /canonical/],
] as const) assert.throws(() => pageFile(changed, meta('/pricing')), named, `${what} in index.html fails the build`);

// The picture of a link: a whole address, and the size the tags give.
const picture = readFileSync('public/link-preview.png');
assert.deepEqual(content(index, 'og:image'), [`${SITE_ORIGIN}/link-preview.png`]);
assert.deepEqual([content(index, 'og:image:type'), content(index, 'twitter:card')], [['image/png'], ['summary_large_image']]);
assert.equal(content(index, 'og:image:alt').length, 1);
assert.deepEqual([picture.readUInt32BE(16), picture.readUInt32BE(20)].map(String), [content(index, 'og:image:width')[0], content(index, 'og:image:height')[0]]);
assert.ok(picture.length < 300_000, 'some do not show a larger one');
