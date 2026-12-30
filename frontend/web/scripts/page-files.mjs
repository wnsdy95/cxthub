// The files a host serves for the pages. Vite writes index.html; every address without a file of its own gets it as OTHER_PAGES:
// it says nothing about where it is, since it stands for a profile, a repository, the settings and an address nobody knows
// alike. index.html itself, which a host serves for "/", becomes the file of the landing page. So each public page whose
// address is fixed has a file with its own title, description and canonical address in it. src/pageMeta.ts writes them again
// when the app runs; these files are for those that read a page without running it, which is every chat and network that shows
// a preview of a link, and some that search. They hold the whole text of the page too, but for the legal ones
// (src/components/StaticPages.tsx).
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';

/** No account can have this name, so the file stands in nobody's way. */
export const OTHER_PAGES = '_app.html';

const escaped = (text) => text.replaceAll('&', '&amp;').replaceAll('"', '&quot;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');
const FALLBACK = /<div class="static-fallback">[^]*?\n {4}<\/div>(?=<\/div>)/;
const NEEDS_SCRIPTS = /<p>The CXTHub web app needs JavaScript\.[^<]*<\/p>/;

// Drawn at once, so as the app will draw it from the start; and no button that only the app answers without it.
const SHOWN = '<script src="/before-text.js"></script>\n    <noscript><style>.copy-btn{display:none}</style></noscript>';
// Without scripts the page stands as the app draws it, and not as the short text of index.html does. What only the app answers
// is left out, and a line at the top says what is missing.
const WAITING = '<noscript><style>.static-fallback{display:flex;flex-direction:column;max-width:none;margin:0;padding:0;font:inherit}.static-fallback>p{order:-1;margin:0;padding:.75rem 1rem;text-align:center}.static-fallback :is(button,fieldset){display:none}</style></noscript>';

/**
 * index.html with the head of another page. A line of the head that is not there, or is there twice, fails the build. `body` is
 * the page itself, in place of the short text for readers without JavaScript. An article or a page of the guide is shown until
 * the app has drawn it again; one that is `waiting`, which the app draws in the reader's language and for who is signed in, is
 * only for those who run no scripts. A page without a canonical address is not indexed, and its file says so.
 */
export function pageFile(html, { title, description, canonical, data, type, picture }, { body, waiting = false } = {}) {
  const put = (page, pattern, text) => {
    const found = page.split(pattern).length - 1;
    if (found !== 1) throw new Error(`index.html has ${found} times what each page writes for itself: ${pattern}`);
    return page.replace(pattern, () => text);
  };
  const [needsScripts] = NEEDS_SCRIPTS.exec(html) ?? [];
  if (waiting && !needsScripts) throw new Error(`index.html does not say what is missing without scripts: ${NEEDS_SCRIPTS}`);
  const lines = [
    [/<title>[^<]*<\/title>/, `<title>${escaped(title)}</title>`],
    [/<!-- No canonical link or og:url here:[^>]*-->/, canonical === null ? '<meta name="robots" content="noindex" />' : `<link rel="canonical" href="${escaped(canonical)}" />\n    <meta property="og:url" content="${escaped(canonical)}" />`],
    ...[
      ['name', 'description', description], ['property', 'og:title', title], ['property', 'og:description', description], ['name', 'twitter:title', title], ['name', 'twitter:description', description],
      ...(type ? [['property', 'og:type', type]] : []),
      ...(picture ? [['property', 'og:image', picture.address], ['property', 'og:image:alt', picture.alt]] : []),
    ].map(([attribute, key, text]) => [new RegExp(`<meta ${attribute}="${key}" content="[^"]*" />`), `<meta ${attribute}="${key}" content="${escaped(text)}" />`]),
    // A browser runs no script of this type, so the content security policy does not ask about it.
    ...(data ? [[/(?=\n {2}<\/head>)/, `\n    <script type="application/ld+json">${JSON.stringify(data).replaceAll('<', '\\u003c')}</script>`]] : []),
    ...(body ? [
      [FALLBACK, waiting ? `<div class="static-fallback">${body}${needsScripts}</div>` : body],
      [/(?=\n {2}<\/head>)/, `\n    ${waiting ? WAITING : SHOWN}`],
    ] : []),
  ];
  const page = lines.reduce((written, [pattern, text]) => put(written, pattern, text), html);
  for (const own of ['rel="canonical"', 'property="og:url"']) {
    if (page.split(own).length !== (canonical === null ? 1 : 2)) throw new Error(`index.html must not have ${own}: it is served for every other address`);
  }
  return page;
}

/**
 * `pages` are the heads by address: / becomes index.html, and /legal/terms legal/terms.html, which a host serves at the address
 * without the ending. `contents` is asked once for a function that gives what else the file of an address holds (pageFile),
 * given the address and that of the logo.
 */
export function pageFiles(pages, contents) {
  return [{
    name: 'cxt-page-files',
    apply: 'build',
    async writeBundle({ dir }, bundle) {
      const html = readFileSync(path.join(dir, 'index.html'), 'utf8');
      const logo = Object.keys(bundle).find((name) => /(?:^|\/)cxt-mark-dark-theme-[^/]+\.svg$/.test(name));
      if (!logo) throw new Error('the build has no logo for the bar of an article: cxt-mark-dark-theme.svg');
      if (!pages['/']) throw new Error('"/" has no head: its file would be the one of every other address');
      writeFileSync(path.join(dir, OTHER_PAGES), html);
      const contentOf = await contents();
      for (const [address, meta] of Object.entries(pages)) {
        const file = path.join(dir, address === '/' ? 'index.html' : `${address.slice(1)}.html`);
        mkdirSync(path.dirname(file), { recursive: true });
        writeFileSync(file, pageFile(html, meta, await contentOf(address, `/${logo}`)));
      }
    },
  }, {
    // `vite preview` answers an address without a file with index.html. As both hosts do, it gives the other one.
    name: 'cxt-other-pages',
    configurePreviewServer: ({ middlewares }) => () => {
      middlewares.use((request, _response, next) => {
        const [address] = request.originalUrl.split('?');
        if (request.url === '/index.html' && address !== '/' && address !== '/index.html') request.url = `/${OTHER_PAGES}`;
        next();
      });
    },
  }];
}
