// The text of each article and of each page of the guide as HTML, for the file of its address (page-files.mjs). The component
// that draws it in the app draws it here too, in Node: it is bundled as the unit tests are (run-unit-tests.mjs).
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const root = fileURLToPath(new URL('..', import.meta.url));
const LOGO = '/the-logo-of-this-build.svg';

/**
 * Gives `(route, logo) => html` for a guide or an article, as src/route.ts reads its address; `logo` is the address the build
 * gave the logo of the bar.
 */
export async function staticPages() {
  const folder = mkdtempSync(path.join(tmpdir(), 'cxt-web-pages-'));
  try {
    const outfile = path.join(folder, 'pages.cjs');
    await build({
      absWorkingDir: root,
      entryPoints: ['src/components/StaticPages.tsx'],
      bundle: true,
      format: 'cjs',
      platform: 'node',
      target: 'node20',
      logLevel: 'error',
      outfile,
      define: { 'import.meta.env': '{}', 'process.env.NODE_ENV': '"production"' },
      plugins: [{ name: 'logo', setup: ({ onLoad }) => onLoad({ filter: /\.svg$/ }, () => ({ contents: LOGO, loader: 'text' })) }],
    });
    const { articleHtml, guideHtml } = createRequire(import.meta.url)(outfile);
    return async (route, logo) => (route.kind === 'guide' ? await guideHtml(route.page)
      : await articleHtml(route.slug, readFileSync(path.join(root, 'src/articles', `${route.slug}.md`), 'utf8'))).replaceAll(LOGO, logo);
  } finally {
    rmSync(folder, { recursive: true, force: true });
  }
}
