import { defineConfig, loadEnv, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import { sentryVitePlugin } from '@sentry/vite-plugin';

// cxt web UI build.
// During development, /api requests are proxied to the backend cxtd → the browser must communicate from the same origin (localhost:5173).
// This ensures HttpOnly session cookies operate as first-party (SameSite=Lax) and CORS is not required.
// The proxy target can be changed to VITE_DEV_PROXY (default 127.0.0.1:8907).
const mcpTarget = process.env.VITE_DEV_MCP_PROXY ?? 'http://127.0.0.1:8908';
const proxyTarget = process.env.VITE_DEV_PROXY ?? 'http://127.0.0.1:8907';

/** index.html names the app's file, which start.ts asks for: the browser reads both at once, not one after the other. */
const preloadApp: Plugin = {
  name: 'cxt-preload-app',
  transformIndexHtml: {
    order: 'post',
    handler(_html, { bundle }) {
      const app = Object.values(bundle ?? {}).find((file) => file.type === 'chunk' && file.facadeModuleId?.endsWith('/src/main.tsx'));
      return app ? [{ tag: 'link', attrs: { rel: 'modulepreload', crossorigin: true, href: `/${app.fileName}` }, injectTo: 'head' }] : [];
    },
  },
};

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '');
  // The release is the commit Vercel builds. Without one (a local build) there is no release.
  const release = env.VERCEL_GIT_COMMIT_SHA?.trim() ?? '';
  // Source maps are produced and uploaded only by a build that has the token to upload them. Without it, which is
  // every fork and every local build, no map is produced at all.
  const uploadSourceMaps = Boolean(env.SENTRY_AUTH_TOKEN?.trim());
  return {
    plugins: [
      react(),
      preloadApp,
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
