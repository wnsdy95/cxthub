// Vercel keeps one public origin while forwarding API and MCP/OAuth requests
// to independent services. Missing or identical origins fail the deployment.
export function normalizeApiOrigin(raw, name = 'CXT_API_ORIGIN') {
  const value = raw?.trim();
  if (!value) {
    throw new Error(`${name} is required for a Vercel deployment`);
  }

  const parsed = new URL(value);
  if (
    parsed.protocol !== 'https:' ||
    !(/^https:\/\/[a-z0-9.-]+(?::[0-9]+)?\/?$/i.test(value)) ||
    !parsed.hostname.includes('.') ||
    parsed.username ||
    parsed.password ||
    parsed.pathname !== '/' ||
    (parsed.search || value.includes('?')) ||
    parsed.hash
  ) {
    throw new Error(`${name} must be an HTTPS service origin without credentials, path, query or fragment`);
  }
  return parsed.origin;
}

export function normalizeFirebaseWebConfig(env) {
  const apiKey = env.VITE_FIREBASE_API_KEY?.trim();
  const authDomain = env.VITE_FIREBASE_AUTH_DOMAIN?.trim().toLowerCase();
  const projectId = env.VITE_FIREBASE_PROJECT_ID?.trim();

  if (
    !apiKey ||
    apiKey.length < 20 ||
    /\s/.test(apiKey) ||
    apiKey.toLowerCase().startsWith('replace-with-')
  ) {
    throw new Error('VITE_FIREBASE_API_KEY must be a real Firebase Web API key');
  }
  if (!authDomain || !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$/.test(authDomain)) {
    throw new Error('VITE_FIREBASE_AUTH_DOMAIN must be a DNS hostname without a scheme or path');
  }
  if (!projectId || !/^[a-z][a-z0-9-]{4,28}[a-z0-9]$/.test(projectId)) {
    throw new Error('VITE_FIREBASE_PROJECT_ID must be a Firebase/GCP project ID');
  }

  return { apiKey, authDomain, projectId };
}

// Error tracking reports to the origin its DSN names (https://<key>@o<org>.ingest.us.sentry.io/<project>), and the
// browser may connect to it only if the policy below says so. A build without VITE_SENTRY_DSN reports nothing and
// adds nothing to the policy; a DSN that is not one fails the deployment, since it would be blocked silently.
export function sentryIngestOrigin(raw, name = 'VITE_SENTRY_DSN') {
  const value = raw?.trim();
  if (!value) return null;
  let parsed;
  try {
    parsed = new URL(value);
  } catch {
    throw new Error(`${name} must be a Sentry DSN such as https://<key>@o<org>.ingest.us.sentry.io/<project>`);
  }
  if (
    parsed.protocol !== 'https:' ||
    !parsed.username ||
    parsed.password ||
    !parsed.hostname.includes('.') ||
    !/^\/(?:[A-Za-z0-9_.-]+\/)*[0-9]+$/.test(parsed.pathname) ||
    parsed.search ||
    parsed.hash
  ) {
    throw new Error(`${name} must be a Sentry DSN such as https://<key>@o<org>.ingest.us.sentry.io/<project>`);
  }
  return parsed.origin;
}

// Product analytics sends to the PostHog host the build names (VITE_POSTHOG_HOST, with VITE_POSTHOG_KEY): an HTTPS origin,
// such as https://us.i.posthog.com. As with error tracking, a value that is not one fails the deployment, since the browser
// would block it silently, and the origin is added to connect-src only when the key is set too, which is when the page sends.
export function posthogHostOrigin(raw, name = 'VITE_POSTHOG_HOST') {
  const value = raw?.trim();
  if (!value) return null;
  const invalid = () => new Error(`${name} must be an HTTPS PostHog host origin such as https://us.i.posthog.com`);
  let parsed;
  try {
    parsed = new URL(value);
  } catch {
    throw invalid();
  }
  if (
    parsed.protocol !== 'https:' ||
    parsed.username ||
    parsed.password ||
    !parsed.hostname.includes('.') ||
    parsed.pathname !== '/' ||
    parsed.search ||
    parsed.hash
  ) {
    throw invalid();
  }
  return parsed.origin;
}

/** The install scripts in distrib/, served from the main branch of the public repository. */
export const INSTALL_SCRIPTS = ['install', 'install.ps1'];
export const INSTALL_SCRIPT_ORIGIN = 'https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib';

function createVercelConfig() {
  const apiOrigin = normalizeApiOrigin(process.env.CXT_API_ORIGIN);
  const mcpOrigin = normalizeApiOrigin(process.env.CXT_MCP_ORIGIN, 'CXT_MCP_ORIGIN');
  if (apiOrigin === mcpOrigin) throw new Error('API and MCP must use independent service origins');
  normalizeFirebaseWebConfig(process.env);
  // Origins the page reports to, besides Firebase's: each is added to connect-src and to nothing else.
  const analyticsHost = posthogHostOrigin(process.env.VITE_POSTHOG_HOST);
  const reportingOrigins = [
    sentryIngestOrigin(process.env.VITE_SENTRY_DSN),
    process.env.VITE_POSTHOG_KEY?.trim() ? analyticsHost : null,
  ].filter(Boolean);

  return {
    // The install scripts, at short addresses: `curl -fsSL https://cxthub.io/install | sh` and
    // `irm https://cxthub.io/install.ps1 | iex`. Vercel applies redirects before any rewrite, so the catch-all below
    // never answers these two with the app's HTML. They are temporary (307) and lead to the files in distrib/ on main,
    // which stay the one copy; curl -L and PowerShell's irm follow them.
    redirects: INSTALL_SCRIPTS.map((name) => ({ source: `/${name}`, destination: `${INSTALL_SCRIPT_ORIGIN}/${name}`, permanent: false })),
    rewrites: [
      { source: '/api/v1/oauth/requests/:path*', destination: `${mcpOrigin}/api/v1/oauth/requests/:path*` },
      { source: '/api/:path*', destination: `${apiOrigin}/api/:path*` },
      { source: '/mcp', destination: `${mcpOrigin}/mcp` },
      { source: '/oauth/:path*', destination: `${mcpOrigin}/oauth/:path*` },
      { source: '/.well-known/:path*', destination: `${mcpOrigin}/.well-known/:path*` },
      { source: '/((?!assets/).*)', destination: '/index.html' },
    ],
    headers: [
      {
        source: '/(.*)',
        headers: [
          {
            key: 'Content-Security-Policy',
            value:
              `default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; script-src 'self' https://apis.google.com/js/api.js https://apis.google.com/_/scs/abc-static/; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:; connect-src 'self' https://*.googleapis.com https://securetoken.googleapis.com https://identitytoolkit.googleapis.com${reportingOrigins.map((origin) => ` ${origin}`).join('')}; frame-src https://*.firebaseapp.com https://accounts.google.com; upgrade-insecure-requests`,
          },
          { key: 'X-Content-Type-Options', value: 'nosniff' },
          { key: 'X-Frame-Options', value: 'DENY' },
          { key: 'Referrer-Policy', value: 'strict-origin-when-cross-origin' },
          { key: 'Permissions-Policy', value: 'camera=(), microphone=(), geolocation=()' },
        ],
      },
      {
        // Vite names each file it writes under /assets/ after its content, so a new build never reuses a
        // name: browsers keep them for a year without asking again. index.html is not under /assets/ and
        // keeps Vercel's default, revalidated on every visit, so a deployment is seen at once.
        source: '/assets/(.*)',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=31536000, immutable' }],
      },
    ],
  };
}

export const config = createVercelConfig();
