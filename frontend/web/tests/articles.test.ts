import assert from 'node:assert/strict';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { test } from 'node:test';
import { FILES, plain, readArticle, type ArticleBlock } from '../src/articleText';
import { ARTICLES, articlePath } from '../src/articles';
import { ARTICLE_HEADS } from '../src/guideHeads';
import { articleHtml } from '../src/components/StaticPages';
import type { MarkdownInline } from '../src/markdownPresentation';
import { parseRoute } from '../src/route';

const source = (slug: string) => readFileSync(`src/articles/${slug}.md`, 'utf8');
const parts = (block: ArticleBlock): MarkdownInline[] => {
  if (block.type === 'paragraph') return block.children;
  if (block.type === 'list') return block.items.flatMap((item) => item.children);
  if (block.type === 'under') return [{ type: 'text', text: block.title }];
  return block.type === 'table' ? [...block.head, ...block.rows.flat()].flat() : [];
};
const hrefs = (inline: readonly MarkdownInline[]): string[] => inline.flatMap((part) => [...(part.type === 'link' ? [part.href] : []), ...('children' in part ? hrefs(part.children) : [])]);

test('every text in the folder is an article with an address, and the other way round', () => {
  assert.deepEqual(readdirSync('src/articles').sort(), ARTICLES.map(({ slug }) => `${slug}.md`).sort());
  for (const { slug } of ARTICLES) assert.deepEqual(parseRoute(articlePath(slug), ''), { kind: 'article', slug });
  assert.notEqual(parseRoute('/guide/no-such-article', '')?.kind, 'article');
});

for (const { slug } of ARTICLES) {
  const { title } = ARTICLE_HEADS[slug];
  test(`${slug}: its heading, its answer, who checked it, and sections with addresses of their own`, () => {
    const text = readArticle(source(slug));
    assert.equal(text.title, title);
    assert.ok(plain(text.lead).length > 80);
    assert.match(plain(text.byline), /^Written by the maker of CXTHub\. (?:Checked|Tested) on \d{1,2}(?: and \d{1,2})? \w+ \d{4} with /);
    const ids = text.sections.flatMap(({ id, blocks }) => [id, ...blocks.flatMap((block) => (block.type === 'under' ? [block.id] : []))]);
    assert.ok(text.sections.length >= 3 && ids.every((id) => /^[a-z0-9-]+$/.test(id)));
    assert.equal(new Set([...ids, 'article-title', 'doc-outline-title', 'root']).size, ids.length + 3);
    for (const { title: heading, blocks } of text.sections) assert.ok(blocks.length, heading);
  });

  test(`${slug}: what was only for whoever makes the page is not in it, and links within the site lead to a page`, () => {
    const text = readArticle(source(slug));
    assert.doesNotMatch(source(slug), /For the page|Title tag|Searches/);
    const links = text.sections.flatMap(({ blocks }) => blocks.flatMap((block) => hrefs(parts(block))));
    const own = links.filter((href) => href.startsWith('https://cxthub.io/')).map((href) => new URL(href));
    assert.ok(own.length, 'the next one to read');
    for (const { pathname, search, hash } of own) {
      if (pathname.startsWith(FILES)) {
        assert.ok(statSync(`public${pathname}`, { throwIfNoEntry: false })?.isFile(), `${pathname} is a file of the site`);
        continue;
      }
      assert.ok(['article', 'guide', 'pricing', 'landing', 'legal'].includes(parseRoute(pathname, search)?.kind ?? ''), pathname);
      assert.ok(pathname !== '/guide' || !hash, `${hash} has a page of its own`);
    }
    assert.ok(!own.some(({ pathname }) => pathname === articlePath(slug)), 'not to itself');
    // The default shell of a Mac runs a comment that is pasted into it, and what follows does not wait for what it asks.
    for (const block of text.sections.flatMap(({ blocks }) => blocks)) if (block.type === 'pre' && block.language === 'bash') assert.doesNotMatch(block.text, /^\s*#/m);
    for (const block of text.sections.flatMap(({ blocks }) => blocks)) if (block.type === 'pre' && block.language === 'json') assert.doesNotThrow(() => JSON.parse(block.text));
    // An address in code is no link: nobody can follow it.
    assert.doesNotMatch(source(slug), /`\/guide\//);
  });

  test(`${slug}: the file of its address holds all of it`, async () => {
    const html = await articleHtml(slug, source(slug));
    const text = readArticle(source(slug));
    const read = (markup: string) => markup.replaceAll('&#x27;', "'").replaceAll('&quot;', '"').replaceAll('&lt;', '<').replaceAll('&gt;', '>').replaceAll('&amp;', '&');
    const words = read(html.replace(/<[^>]+>/g, ' ')).replace(/\s+/g, ' ');
    // What a reader copies has its lines without the styles of the page too.
    const typed = [...html.matchAll(/<pre>(.*?)<\/pre>/gs)].map(([, inside]) => read(inside.replace(/<[^>]+>/g, '')).split('\n').map((line) => line.trim()).join('\n').trim());
    assert.deepEqual(typed, text.sections.flatMap(({ blocks }) => blocks.flatMap((block) => (block.type === 'pre' ? [block.text.split('\n').map((line) => line.trim()).join('\n').trim()] : []))));
    const said = (value: string) => assert.ok(words.replaceAll(' ', '').includes(value.replace(/\s+/g, '')), value);
    said(text.title);
    // Each part by itself: a link that leaves the site has a mark behind it.
    for (const part of [...text.lead, ...text.byline]) said(plain([part]));
    for (const { title: heading, id, blocks } of text.sections) {
      said(heading);
      assert.ok(html.includes(`<a href="#${id}">`) && html.includes(`<h2 id="${id}">`), id);
      for (const block of blocks) if (block.type === 'under') assert.ok(html.includes(`<a href="#${block.id}">`) && html.includes(`<h3 id="${block.id}">`), block.id);
      for (const block of blocks) for (const part of block.type === 'pre' ? [block.text] : parts(block).map((each) => plain([each]))) said(part);
    }
    assert.equal(html.split('<h1').length, 2);
    for (const other of ARTICLES) if (other.slug !== slug) assert.ok(html.includes(`href="${articlePath(other.slug)}"`), other.slug);
    assert.ok(html.includes('href="/guide"'));
  });
}

test('a text of another form is refused', () => {
  for (const wrong of ['', '# A title\n\nAn answer.\n\n## A section\n\nText.', '# A title\n\nAn answer.\n\n*Checked.*\n\nText without a section.', '# A title\n\nAn answer.\n\n*Checked.*\n\n### A smaller one without a section', '# A title\n\nAn answer.\n\n*Checked.*\n\n## A section\n\n#### One smaller still', '# A title\n\nAn answer.\n\n*Checked.*\n\n## A section\n\n- An item\n\n  ```bash\n  cxt status\n  ```']) {
    assert.throws(() => readArticle(wrong), wrong);
  }
  const [section] = readArticle('# A title\n\nAn answer.\n\n*Checked.*\n\n## It is `one`, isn’t it?\n\nText.\n\n### And a `smaller` one').sections;
  assert.equal(section.id, 'it-is-one-isn-t-it');
  assert.deepEqual(section.blocks.at(-1), { type: 'under', id: 'and-a-smaller-one', title: 'And a smaller one' });
});
