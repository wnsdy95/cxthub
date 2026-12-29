import { readFileSync } from 'node:fs';
import { defineConfig, loadEnv } from 'vite';
import react from '@vitejs/plugin-react';
import { sentryVitePlugin } from '@sentry/vite-plugin';
import { articlePages } from './scripts/article-pages.mjs';
import { firstLoad } from './scripts/first-load.mjs';
import { pageFiles } from './scripts/page-files.mjs';
import { ARTICLES, articlePath } from './src/articles.ts';
import { FIXED_PAGES, pageMeta } from './src/pageMeta.ts';
import { parseRoute } from './src/route.ts';

// cxt web UI build.
// During development, /api requests are proxied to the backend cxtd → the browser must communicate from the same origin (localhost:5173).
// This ensures HttpOnly session cookies operate as first-party (SameSite=Lax) and CORS is not required.
// The proxy target can be changed to VITE_DEV_PROXY (default 127.0.0.1:8907).
const mcpTarget = process.env.VITE_DEV_MCP_PROXY ?? 'http://127.0.0.1:8908';
const proxyTarget = process.env.VITE_DEV_PROXY ?? 'http://127.0.0.1:8907';

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '');
  // The release is the commit the web host builds: Vercel names it in the first, Cloudflare in the second. Without one (a local
  // build) there is no release.
  const release = env.VERCEL_GIT_COMMIT_SHA?.trim() || env.WORKERS_CI_COMMIT_SHA?.trim() || '';
  // Source maps are produced and uploaded only by a build that has the token to upload them. Without it, which is
  // every fork and every local build, no map is produced at all.
  const uploadSourceMaps = Boolean(env.SENTRY_AUTH_TOKEN?.trim());
  return {
    plugins: [
      react(),
      firstLoad(),
      pageFiles(Object.fromEntries(FIXED_PAGES.map((address) => [address, pageMeta(parseRoute(address, ''))])), async () => {
        const htmlOf = await articlePages();
        const bodies = new Map(ARTICLES.map(({ slug }) => [articlePath(slug), (logo: string) => htmlOf(slug, logo)]));
        const links = ARTICLES.map(({ slug, title }) => [articlePath(slug), title]);
        return async (address, logo) => (address === '/guide' ? { links } : { body: await bodies.get(address)?.(logo) });
      }),
      // After every other plugin, as Sentry's guide asks.
      ...(uploadSourceMaps
        ? [sentryVitePlugin({
            org: 'cxthub',
            project: 'cxthub-frontend',
            authToken: env.SENTRY_AUTH_TOKEN,
            release: {
              ...(release ? { name: release } : {}),
              // The SDK is given the release when it starts (VITE_SENTRY_RELEASE); the plugin need not write it
              // into the bundle as well. No commits or deploys are sent: commit authors are not Sentry's to have.
              inject: false,
              setCommits: false,
              deploy: false,
            },
            // The maps are read from memory, uploaded, and never written to dist: they are not served.
            sourcemaps: { delete: true },
            // The plugin sends its own usage data to Sentry unless told not to.
            telemetry: false,
          })]
        : []),
    ],
    define: {
      // Always defined, so that a build without a DSN (or a PostHog key and host) knows it has none and leaves the SDK out of
      // the bundle.
      'import.meta.env.VITE_SENTRY_DSN': JSON.stringify(env.VITE_SENTRY_DSN?.trim() ?? ''),
      'import.meta.env.VITE_SENTRY_RELEASE': JSON.stringify(release),
      'import.meta.env.VITE_POSTHOG_KEY': JSON.stringify(env.VITE_POSTHOG_KEY?.trim() ?? ''),
      'import.meta.env.VITE_POSTHOG_HOST': JSON.stringify(env.VITE_POSTHOG_HOST?.trim() ?? ''),
      // Read again by an open page (src/serverStatus.ts). A file that is not JSON fails the build.
      'import.meta.env.VITE_PLANNED_MAINTENANCE': JSON.stringify(JSON.parse(readFileSync(new URL('public/maintenance.json', import.meta.url), 'utf8'))),
    },
    build: { sourcemap: uploadSourceMaps ? 'hidden' : false },
    server: {
      port: 5173,
      proxy: {
        '^/api/v1/oauth/requests/': { target: mcpTarget, changeOrigin: true },
        '^/api(?:/|$)': { target: proxyTarget, changeOrigin: true },
        '^/mcp(?:\\?|$)': { target: mcpTarget, changeOrigin: true },
        '^/oauth(?:/|$)': { target: mcpTarget, changeOrigin: true },
        '^/\\.well-known/': { target: mcpTarget, changeOrigin: true },
      },
    },
  };
});
