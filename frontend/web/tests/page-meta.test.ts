import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { pageFile } from '../scripts/page-files.mjs';
import { ARTICLES, articlePath } from '../src/articles';
import { ARTICLE_HEADS } from '../src/guideHeads';
import { GUIDE_PAGES, guidePath } from '../src/guidePages';
import { parseRoute } from '../src/route';
import { DEFAULT_DESCRIPTION, DEFAULT_TITLE, FIXED_PAGES, pageMeta, SITE_ORIGIN, SITE_PICTURE, UNLISTED_PAGES, type Shown } from '../src/pageMeta';

const meta = (path: string, search = '', shown?: Shown) => pageMeta(parseRoute(path, search), shown)!;

// Public pages: an English title and description, and a canonical address on cxthub.io without the query.
{
  const { data, ...head } = meta('/');
  assert.deepEqual(head, { title: DEFAULT_TITLE, description: DEFAULT_DESCRIPTION, canonical: 'https://cxthub.io/', noindex: false });
  // What the landing page says of the site: whose it is, and its name. Nothing else, such as a rating nobody can look up.
  const organization = { '@id': 'https://cxthub.io/#organization' };
  assert.deepEqual(data, { '@context': 'https://schema.org', '@graph': [
    { '@type': 'Organization', ...organization, name: 'CXTHub', url: 'https://cxthub.io/', logo: 'https://cxthub.io/icon-192.png' },
    { '@type': 'WebSite', '@id': 'https://cxthub.io/#website', name: 'CXTHub', url: 'https://cxthub.io/', publisher: organization },
  ] });
}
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
for (const page of ['/', '/pricing', '/guide', '/legal/terms', '/alex/notes', ...GUIDE_PAGES.map(({ slug }) => guidePath(slug)), ...ARTICLES.map(({ slug }) => articlePath(slug))]) {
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
  // No name holds a dot, and no page stands at these.
  ['/wp-login.php', ''], ['/guide/no-such-article', ''], ['/legal/no-such', ''], ['/legal/privacy/2026-12-31', ''], ['/a/b/c/d', ''],
] as const) {
  const m = meta(path, search);
  assert.equal(m.noindex, true, `${path}${search} must be noindex`);
  assert.equal(m.canonical, null, `${path}${search} must have no canonical`);
}
assert.equal(meta('/alex/private', '', 'signIn').noindex, true);
assert.equal(meta('/', '', 'signIn').title, 'Sign in · CXTHub');
// Nor is an address at which the server knows nothing.
for (const path of ['/nobody', '/alex/nothing', '/enterprises/nothing']) {
  const { title, canonical, noindex } = meta(path, '', 'nothing');
  assert.deepEqual([title, canonical, noindex], ['Page not found · CXTHub', null, true], path);
}
assert.equal(meta('/acme/a.b').canonical, 'https://cxthub.io/acme/a.b', 'the name of a repository may hold a dot');

// The pages with a fixed address: the sitemap names the same ones, and each has a file that says what it is without running
// the app, as the previews of a link read it.
const sitemap = readFileSync('public/sitemap.xml', 'utf8');
assert.deepEqual([...sitemap.matchAll(/<loc>([^<]*)<\/loc>/g)].map((match) => match[1]).sort(), ['/', ...FIXED_PAGES].map((path) => SITE_ORIGIN + path).sort());
const index = readFileSync('index.html', 'utf8');
const content = (html: string, key: string) => [...html.matchAll(new RegExp(`<meta (?:name|property)="${key}" content="([^"]*)" />`, 'g'))].map((match) => match[1]);
for (const path of ['/', ...FIXED_PAGES]) {
  const { title, description, canonical, noindex, type, picture } = meta(path);
  assert.equal(noindex, false, path);
  const html = pageFile(index, meta(path));
  assert.equal(/<title>([^<]*)<\/title>/.exec(html)?.[1], title);
  for (const key of ['og:title', 'twitter:title']) assert.deepEqual(content(html, key), [title], `${path}: ${key}`);
  for (const key of ['description', 'og:description', 'twitter:description']) assert.deepEqual(content(html, key), [description], `${path}: ${key}`);
  assert.deepEqual(content(html, 'og:url'), [canonical]);
  assert.ok(html.includes(`<link rel="canonical" href="${canonical}" />`) && !html.includes('No canonical link'));
  // An article is one, with a picture of its own; the others have the site's.
  assert.equal(type === 'article' && picture !== undefined, ARTICLES.some(({ slug }) => articlePath(slug) === path), path);
  assert.deepEqual([content(html, 'og:type'), content(html, 'og:image'), content(html, 'og:image:alt')], [[type ?? 'website'], [(picture ?? SITE_PICTURE).address], [(picture ?? SITE_PICTURE).alt]], path);
  // Everything else is the page every address gets.
  const rest = (page: string) => page.split('\n').filter((line) => !/<title>|canonical|"og:(url|type|image|image:alt)"|"(og:|twitter:)?(title|description)"|application\/ld\+json/.test(line));
  assert.deepEqual(rest(html), rest(index), path);
}
// Those that are not indexed have a file too, which says so, and the sitemap does not name them.
for (const path of UNLISTED_PAGES) {
  const html = pageFile(index, meta(path));
  assert.ok(html.includes(`<title>${meta(path).title}</title>`) && !sitemap.includes(path), path);
  assert.deepEqual([content(html, 'robots'), content(html, 'og:url'), html.includes('rel="canonical"')], [['noindex'], [], false], path);
}
assert.ok(pageFile(index, { title: 'A "<b>" & c', description: '$& $1', canonical: 'https://cxthub.io/x' }).includes('<title>A &quot;&lt;b&gt;&quot; &amp; c</title>'));
assert.deepEqual(content(pageFile(index, { title: 'a', description: '$& $1', canonical: 'https://cxthub.io/x' }), 'description'), ['$&amp; $1']);
for (const [what, changed, named] of [
  ['a line that is missing', index.replace('og:title', 'og:other'), /og:title/],
  ['a line that is there twice', index.replace('<title>', '<title>a</title><title>'), /title/],
  ['an address of its own', index.replace('</head>', '<link rel="canonical" href="https://cxthub.io/" /></head>'), /canonical/],
] as const) assert.throws(() => pageFile(changed, meta('/pricing')), named, `${what} in index.html fails the build`);

// What an article is, for a search engine: CXTHub wrote it, and it stands under the guide.
for (const { slug } of ARTICLES) {
  const { title, description } = ARTICLE_HEADS[slug];
  const page = meta(articlePath(slug));
  const [json] = [...pageFile(index, page).matchAll(/<script type="application\/ld\+json">([^<]*)<\/script>/g)].map((match) => match[1]);
  const [article, places] = JSON.parse(json)['@graph'];
  assert.deepEqual([article['@type'], article.headline, article.description, article.mainEntityOfPage], ['Article', title, description, page.canonical]);
  assert.equal(article.image, `${page.canonical}.png`);
  assert.deepEqual([article.author, article.publisher].map((who) => [who['@type'], who.name]), [['Organization', 'CXTHub'], ['Organization', 'CXTHub']]);
  assert.ok(article.datePublished <= article.dateModified && sitemap.includes(`<loc>${page.canonical}</loc><lastmod>${article.dateModified}</lastmod>`), slug);
  assert.equal(places['@type'], 'BreadcrumbList');
  assert.deepEqual(places.itemListElement.map(({ position, item }: { position: number; item: string }) => [position, item]), [[1, `${SITE_ORIGIN}/`], [2, `${SITE_ORIGIN}/guide`], [3, page.canonical]]);
}
// A page of the guide stands under it too, and says so.
for (const { slug } of GUIDE_PAGES) {
  const page = meta(guidePath(slug));
  const [json] = [...pageFile(index, page).matchAll(/<script type="application\/ld\+json">([^<]*)<\/script>/g)].map((match) => match[1]);
  const [places, ...more] = JSON.parse(json)['@graph'];
  assert.deepEqual([places['@type'], more], ['BreadcrumbList', []]);
  assert.deepEqual(places.itemListElement.map(({ position, item }: { position: number; item: string }) => [position, item]), [[1, `${SITE_ORIGIN}/`], [2, `${SITE_ORIGIN}/guide`], [3, page.canonical]]);
}
assert.ok(pageFile(index, { ...meta('/pricing'), data: { a: '</script><b>' } }).includes('{"a":"\\u003c/script>\\u003cb>"}'), 'no text ends the script');

// The file of an article or of a page of the guide holds its text in the place of the page for readers without JavaScript.
{
  const written = pageFile(index, meta('/guide/claude-code-to-codex'), { body: '<main>$& the text</main>' });
  assert.ok(written.includes('<div id="root"><main>$& the text</main></div>') && !written.includes('class="static-fallback"'));
  assert.ok(written.includes('<script src="/before-text.js"></script>'));
}
// Those of the landing page and of the prices hold it hidden, beside the line that says what is missing without scripts.
{
  const written = pageFile(index, meta('/pricing'), { body: '<main>$& the text</main>', waiting: true });
  assert.match(written, /<div id="root"><div class="static-fallback"><main>\$& the text<\/main><p>The CXTHub web app needs JavaScript\.[^<]*<\/p><\/div><\/div>/);
  assert.ok(!written.includes('/before-text.js') && !written.includes('<h1>CXTHub'), 'nothing is drawn before the app, and the short text is gone');
  assert.throws(() => pageFile(index.replace('web app needs', 'web app wants'), meta('/pricing'), { body: '<main></main>', waiting: true }), /missing without scripts/);
}
// Vite's own file goes out for every other address: it names none, and says nothing that is only true of the landing page.
assert.ok(!/canonical" href|"og:url"|"robots"|ld\+json/.test(index));

// The picture of a link: a whole address, and the size the tags give.
const picture = readFileSync('public/link-preview.png');
assert.deepEqual([content(index, 'og:image'), content(index, 'og:image:alt')], [[SITE_PICTURE.address], [SITE_PICTURE.alt]]);
assert.equal(SITE_PICTURE.address, `${SITE_ORIGIN}/link-preview.png`);
assert.deepEqual([content(index, 'og:image:type'), content(index, 'twitter:card')], [['image/png'], ['summary_large_image']]);
assert.deepEqual([picture.readUInt32BE(16), picture.readUInt32BE(20)].map(String), [content(index, 'og:image:width')[0], content(index, 'og:image:height')[0]]);
assert.ok(picture.length < 300_000, 'some do not show a larger one');

// Each article has one with its title on it. The script that draws them keeps the titles it drew.
const again = 'draw it: node scripts/link-preview.mjs articles';
assert.deepEqual(JSON.parse(readFileSync('scripts/article-pictures.json', 'utf8')), Object.fromEntries(Object.entries(ARTICLE_HEADS).map(([slug, { title }]) => [slug, title])), again);
assert.deepEqual(readdirSync('public/guide').sort(), ARTICLES.map(({ slug }) => `${slug}.png`).sort(), again);
let all = 0;
for (const { slug } of ARTICLES) {
  const drawn = readFileSync(`public/guide/${slug}.png`);
  assert.equal(drawn.toString('latin1', 1, 4), 'PNG', slug);
  assert.deepEqual([drawn.readUInt32BE(16), drawn.readUInt32BE(20)], [1200, 630], slug);
  assert.ok(drawn.length < 60_000, `${slug}: ${drawn.length} bytes`);
  all += drawn.length;
}
assert.ok(all < 1_000_000, `${all} bytes: they are kept in the repository`);
