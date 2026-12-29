// The landing page, the prices, each article and each page of the guide as HTML, for the file of its address (page-files.mjs).
// The component that draws it in the app draws it here too, in Node: it is bundled as the unit tests are (run-unit-tests.mjs).
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const root = fileURLToPath(new URL('..', import.meta.url));
const LOGO = '/the-logo-of-this-build.svg';

/** What a build is told that changes the words of these pages: where the terms and the refund policy are, and whom to ask. */
const TOLD = ['VITE_BILLING_TERMS_URL', 'VITE_BILLING_REFUND_URL', 'VITE_BILLING_CONTACT_URL'];

/**
 * Gives `(route, logo) => html`, or undefined for a page that has no text in its file. `route` is as src/route.ts reads the
 * address; `logo` is the address the build gave the logo of the bar, and `env` what the build was told.
 */
export async function staticPages(env = {}) {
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
      define: { 'import.meta.env': JSON.stringify(Object.fromEntries(TOLD.map((name) => [name, env[name]]))), 'process.env.NODE_ENV': '"production"' },
      plugins: [{ name: 'logo', setup: ({ onLoad }) => onLoad({ filter: /\.svg$/ }, () => ({ contents: LOGO, loader: 'text' })) }],
    });
    const { articleHtml, guideHtml, landingHtml, pricingHtml } = createRequire(import.meta.url)(outfile);
    const htmlOf = (route) => {
      if (route === null) return landingHtml();
      if (route.kind === 'pricing') return pricingHtml();
      if (route.kind === 'guide') return guideHtml(route.page);
      if (route.kind === 'article') return articleHtml(route.slug, readFileSync(path.join(root, 'src/articles', `${route.slug}.md`), 'utf8'));
      return undefined;
    };
    return async (route, logo) => (await htmlOf(route))?.replaceAll(LOGO, logo);
  } finally {
    rmSync(folder, { recursive: true, force: true });
  }
}
