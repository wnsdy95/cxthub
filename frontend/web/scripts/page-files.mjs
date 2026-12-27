// A file for each public page whose address is fixed: the same page as index.html, with its own title, description and
// canonical address in it. src/pageMeta.ts writes them again when the app runs; these files are for those that read a page
// without running it, which is every chat and network that shows a preview of a link.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';

const escaped = (text) => text.replaceAll('&', '&amp;').replaceAll('"', '&quot;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');

/** index.html with the head of another page. A line of the head that is not there, or is there twice, fails the build. */
export function pageFile(html, { title, description, canonical }) {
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
  ];
  const page = lines.reduce((written, [pattern, text]) => put(written, pattern, text), html);
  for (const own of ['rel="canonical"', 'property="og:url"']) {
    if (page.split(own).length !== 2) throw new Error(`index.html must not have ${own}: it is served for every other address`);
  }
  return page;
}

/** `pages` are the heads by address: /legal/terms becomes legal/terms.html, which a host serves at the address without the ending. */
export function pageFiles(pages) {
  return {
    name: 'cxt-page-files',
    apply: 'build',
    writeBundle({ dir }) {
      const html = readFileSync(path.join(dir, 'index.html'), 'utf8');
      for (const [address, meta] of Object.entries(pages)) {
        const file = path.join(dir, `${address.slice(1)}.html`);
        mkdirSync(path.dirname(file), { recursive: true });
        writeFileSync(file, pageFile(html, meta));
      }
    },
  };
}
