// Vercel keeps one public origin while forwarding API and MCP/OAuth requests
// to independent services. Missing or identical origins fail the deployment.
export function normalizeApiOrigin(raw, name = 'CXT_API_ORIGIN') {
  const value = raw?.trim();
  if (!value) {
    throw new Error(`${name} is required for a deployment of the web`);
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

/** The request header in which the rewrites to the API and MCP servers prove that a request came through the web. */
export const WEB_PROXY_HEADER = 'X-CXT-Web-Proxy';

// CXT_WEB_PROXY_SECRET is optional. It has the form the servers accept (backend/internal/adapters/delivery/clientaddress);
// a value they would refuse fails the deployment. The error never repeats it.
export function hasWebProxySecret(raw) {
  const value = raw?.trim();
  if (!value) return false;
  if (value !== raw || !/^[A-Za-z0-9_-]{32,256}$/.test(value)) {
    throw new Error('CXT_WEB_PROXY_SECRET must be one secret of 32 to 256 letters, digits, hyphens or underscores, without a line break at its end');
  }
  return true;
}

// Vercel adds a request header to a rewrite only in the lower-level `routes` form, which replaces redirects, rewrites and
// headers together. withWebProxySecret writes the same configuration in that form, as Vercel itself compiles it (redirects,
// response headers, files, then rewrites), and sets the header on each rewrite to another service. A path matches in any
// letter case, as in the other form: /MCP and /Install answer like /mcp and /install. A route with `caseSensitive` would not.
// `set` replaces a value the browser sent. The secret is named, not written: Vercel fills it in for each request from the
// deployment's environment, so it is in neither the configuration nor the build output.
//
// This form also says what the other cannot: a file of /assets/ that is not there is answered 404 with `no-store`. The
// header rule comes before the files, so it gives that answer the year meant for the files, and a browser that asked for
// a file of an older build would still hold it missing once a rollback brings that build back. In Vercel's router as it
// was published (`vercel dev`, CLI 32), a later route replaces a header an earlier one with `continue` set.
const PATH_PARAMETER = '/:path*';
const PATH_PARAMETER_PATTERN = '(?:/((?:[^/]+?)(?:/(?:[^/]+?))*))?';
const escapePath = (path) => path.replaceAll('.', '\\.');

export function withWebProxySecret({ redirects, rewrites, headers }) {
  const header = {
    type: 'request.headers',
    op: 'set',
    target: { key: WEB_PROXY_HEADER },
    args: '$CXT_WEB_PROXY_SECRET',
    env: ['CXT_WEB_PROXY_SECRET'],
  };
  return {
    routes: [
      ...redirects.map(({ source, destination }) => ({
        src: `^${escapePath(source)}$`,
        headers: { Location: destination },
        status: 307,
      })),
      ...headers.map((entry) => ({
        src: `^${entry.source}$`,
        headers: Object.fromEntries(entry.headers.map(({ key, value }) => [key, value])),
        continue: true,
      })),
      { handle: 'filesystem' },
      { src: '^/assets/(.*)$', status: 404, headers: { 'Cache-Control': 'no-store' } },
      ...rewrites.map(({ source, destination }) => {
        if (!destination.startsWith('https://')) return { src: `^${source}$`, dest: destination, check: true };
        const prefix = source.endsWith(PATH_PARAMETER);
        return {
          src: prefix ? `^${escapePath(source.slice(0, -PATH_PARAMETER.length))}${PATH_PARAMETER_PATTERN}$` : `^${escapePath(source)}$`,
          dest: prefix ? destination.replace(PATH_PARAMETER, '/$1') : destination,
          check: true,
          transforms: [header],
        };
      }),
    ],
  };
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

  const settings = {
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
      // The landing page has the file every host serves for "/". Any other address that is no file is a page of the app, which
      // reads the address itself: its file names no address and holds none of the landing page's text (scripts/page-files.mjs).
      { source: '/', destination: '/index.html' },
      { source: '/((?!assets/).*)', destination: '/_app.html' },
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
        // name: browsers keep them for a year without asking again. The pages are not under /assets/ and
        // keep Vercel's default, revalidated on every visit, so a deployment is seen at once. A missing file gets
        // this header too, which only the form with the proxy secret can undo (withWebProxySecret).
        source: '/assets/(.*)',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=31536000, immutable' }],
      },
    ],
  };
  return hasWebProxySecret(process.env.CXT_WEB_PROXY_SECRET) ? withWebProxySecret(settings) : settings;
}

export const config = createVercelConfig();
