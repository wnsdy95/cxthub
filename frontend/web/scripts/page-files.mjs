// A file for each public page whose address is fixed: the same page as index.html, with its own title, description and
// canonical address in it. src/pageMeta.ts writes them again when the app runs; these files are for those that read a page
// without running it, which is every chat and network that shows a preview of a link. The file of an article holds its whole
// text too (src/components/ArticleStatic.tsx): it is read before the app is there, and by those that never run it.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';

const escaped = (text) => text.replaceAll('&', '&amp;').replaceAll('"', '&quot;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');

/**
 * index.html with the head of another page. A line of the head that is not there, or is there twice, fails the build. `body` is
 * what stands in the page until the app is drawn, in place of the short text for readers without JavaScript; `links` are added
 * to the links of that text, as `[address, title]`.
 */
export function pageFile(html, { title, description, canonical, data }, { body, links = [] } = {}) {
  const put = (page, pattern, text) => {
    const found = page.split(pattern).length - 1;
    if (found !== 1) throw new Error(`index.html has ${found} times what each page writes for itself: ${pattern}`);
    return page.replace(pattern, () => text);
  };
  const lines = [
    [/<title>[^<]*<\/title>/, `<title>${escaped(title)}</title>`],
    [/<!-- No canonical link or og:url here:[^>]*-->/, `<link rel="canonical" href="${escaped(canonical)}" />\n    <meta property="og:url" content="${escaped(canonical)}" />`],
    ...[['name', 'description', description], ['property', 'og:title', title], ['property', 'og:description', description], ['name', 'twitter:title', title], ['name', 'twitter:description', description]]
      .map(([attribute, key, text]) => [new RegExp(`<meta ${attribute}="${key}" content="[^"]*" />`), `<meta ${attribute}="${key}" content="${escaped(text)}" />`]),
    // A browser runs no script of this type, so the content security policy does not ask about it.
    ...(data ? [[/(?=\n {2}<\/head>)/, `\n    <script type="application/ld+json">${JSON.stringify(data).replaceAll('<', '\\u003c')}</script>`]] : []),
    ...(body ? [
      [/<div class="static-fallback">[^]*?\n {4}<\/div>(?=<\/div>)/, body],
      // Drawn at once, so as the app will draw it from the start; and no button that only the app answers without it.
      [/(?=\n {2}<\/head>)/, '\n    <script src="/before-text.js"></script>\n    <noscript><style>.copy-btn{display:none}</style></noscript>'],
    ] : []),
    ...(links.length ? [[/(?<=\n *<li><a href="\/guide">[^<]*<\/a><\/li>)/, links.map(([address, name]) => `\n        <li><a href="${escaped(address)}">${escaped(name)}</a></li>`).join('')]] : []),
  ];
  const page = lines.reduce((written, [pattern, text]) => put(written, pattern, text), html);
  for (const own of ['rel="canonical"', 'property="og:url"']) {
    if (page.split(own).length !== 2) throw new Error(`index.html must not have ${own}: it is served for every other address`);
  }
  return page;
}

/**
 * `pages` are the heads by address: /legal/terms becomes legal/terms.html, which a host serves at the address without the
 * ending. `contents` is asked once for a function that gives what else the file of an address holds (pageFile), given the
 * address and that of the logo.
 */
export function pageFiles(pages, contents) {
  return {
    name: 'cxt-page-files',
    apply: 'build',
    async writeBundle({ dir }, bundle) {
      const html = readFileSync(path.join(dir, 'index.html'), 'utf8');
      const logo = Object.keys(bundle).find((name) => /(?:^|\/)cxt-mark-dark-theme-[^/]+\.svg$/.test(name));
      if (!logo) throw new Error('the build has no logo for the bar of an article: cxt-mark-dark-theme.svg');
      const contentOf = await contents();
      for (const [address, meta] of Object.entries(pages)) {
        const file = path.join(dir, `${address.slice(1)}.html`);
        mkdirSync(path.dirname(file), { recursive: true });
        writeFileSync(file, pageFile(html, meta, await contentOf(address, `/${logo}`)));
      }
    },
  };
}
