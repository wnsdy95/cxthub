// The text of each article as HTML, for the file of its address (page-files.mjs). The component that draws it in the app
// draws it here too, in Node: it is bundled as the unit tests are (run-unit-tests.mjs).
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const root = fileURLToPath(new URL('..', import.meta.url));
const LOGO = '/the-logo-of-this-build.svg';

/** Gives `(slug, logo) => html`; `logo` is the address the build gave the logo of the bar. */
export async function articlePages() {
  const folder = mkdtempSync(path.join(tmpdir(), 'cxt-web-articles-'));
  try {
    const outfile = path.join(folder, 'articles.cjs');
    await build({
      absWorkingDir: root,
      entryPoints: ['src/components/ArticleStatic.tsx'],
      bundle: true,
      format: 'cjs',
      platform: 'node',
      target: 'node20',
      logLevel: 'error',
      outfile,
      define: { 'import.meta.env': '{}', 'process.env.NODE_ENV': '"production"' },
      plugins: [{ name: 'logo', setup: ({ onLoad }) => onLoad({ filter: /\.svg$/ }, () => ({ contents: LOGO, loader: 'text' })) }],
    });
    const { articleHtml } = createRequire(import.meta.url)(outfile);
    return async (slug, logo) => (await articleHtml(slug, readFileSync(path.join(root, 'src/articles', `${slug}.md`), 'utf8'))).replaceAll(LOGO, logo);
  } finally {
    rmSync(folder, { recursive: true, force: true });
  }
}
