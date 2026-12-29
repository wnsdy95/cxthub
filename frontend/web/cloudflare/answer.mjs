// What the Worker answers. Cloudflare serves the files of the build itself and calls the Worker for the addresses of
// `run_worker_first` in wrangler.jsonc and for those that are no file.
import { parseRoute } from '../src/route.ts';

// The form the servers accept (backend/internal/adapters/delivery/clientaddress), as in vercel.mjs.
const PROXY_SECRET = /^[A-Za-z0-9_-]{32,256}$/;

// Headers that name a client's address. The visitor can write each of them, so none is passed on; Cloudflare itself writes
// CF-Connecting-IP.
const ADDRESS_HEADERS = ['X-Forwarded-For', 'Forwarded', 'X-Real-IP', 'True-Client-IP'];

export async function answer(request, env, site, send = fetch) {
  const url = new URL(request.url);
  // Paths match in any letter case, as on Vercel.
  const path = url.pathname.toLowerCase();

  const location = site.redirects[path];
  if (location) return own(site, 307, '', { Location: location });

  const rule = site.forwarded.find((entry) => path === entry.path || (entry.below && path.startsWith(`${entry.path}/`)));
  if (rule) return forward(request, url, rule, env.CXT_WEB_PROXY_SECRET, site, send);

  // A file that is there never comes here. The page is no answer for a missing one, and nobody may remember that it is missing:
  // a rollback can bring it back.
  if (path.startsWith('/assets/')) return own(site, 404, 'Not found\n');

  // Any other address is a page of the app, which reads the address itself. One that can be nobody's, by the app's own rules, is
  // not found, and says so to those that do not run the app. Whether a name is taken only the servers know: they are not asked.
  const page = await env.ASSETS.fetch(new Request(new URL(site.page, url), request));
  return page.status === 200 && parseRoute(url.pathname, url.search)?.kind === 'notFound' ? new Response(page.body, { status: 404, headers: page.headers }) : page;
}

async function forward(request, url, rule, secret, site, send) {
  // Without the secret the servers could not tell the visitor's address from Cloudflare's, so nothing is forwarded.
  if (!PROXY_SECRET.test(secret ?? '')) {
    console.error('CXT_WEB_PROXY_SECRET is missing or not in the form the servers accept');
    return own(site, 503, 'The website is not set up completely\n');
  }
  const target = new URL(rule.origin);
  target.pathname = rule.path + url.pathname.slice(rule.path.length);
  target.search = url.search;

  const forwarded = new Request(target, request);
  const visitor = request.headers.get('CF-Connecting-IP');
  for (const name of ADDRESS_HEADERS) forwarded.headers.delete(name);
  if (visitor) forwarded.headers.set('X-Forwarded-For', visitor);
  forwarded.headers.set(site.proxyHeader, secret);

  let response;
  try {
    // A redirect is the browser's to follow: it carries cookies to set, and the secret must not go where it points. An answer
    // is one person's: Cloudflare would keep one whose address ends like a file's, such as .js, for everybody.
    response = await send(forwarded, { redirect: 'manual', cache: 'no-store' });
  } catch (error) {
    console.error(`no answer from ${rule.origin}: ${error?.name}`);
    return own(site, 502, 'The server cannot be reached\n');
  }
  const answered = new Response(response.body, response);
  for (const [key, value] of site.headers) answered.headers.set(key, value);
  return answered;
}

/** An answer of the web host's own. It is not in the form of the servers' errors, so the app knows that they did not answer. */
function own(site, status, text, headers = {}) {
  return new Response(text || null, {
    status,
    headers: { ...(text ? { 'Content-Type': 'text/plain; charset=utf-8' } : {}), 'Cache-Control': 'no-store', ...Object.fromEntries(site.headers), ...headers },
  });
}
