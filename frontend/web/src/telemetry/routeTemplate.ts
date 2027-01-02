// What reporting may say about where a visitor is: the route template of the address, never the address.
//
// Owner names, repository names, session and invitation identifiers and tokens are all parts of paths, and
// of queries. A template keeps what the router matched on and names the rest: "/:owner/:repo".
import { articlePath } from '../articles';
import { guidePath } from '../guidePages';
import { privacyEditionPath } from '../privacyEditions';
import { parseRoute, type Route } from '../route';

/** What an address no route matches is called. It says nothing about the address. */
export const UNMATCHED_ROUTE = '/*';

/**
 * The query of a link that was chosen by what a person answered about themselves ("Where to begin", BillingTrial.tsx). The
 * page it leads to would tell the answer, so an address with it is in no event of the analytics, also after a reload or in
 * another tab, and error tracking calls it only the guide.
 */
export const UNTOLD = 'from=trial';

/** Whether an address, or its query alone, has that mark. */
export const isUntold = (address: unknown): boolean => typeof address === 'string' && /^[^#]*[?&]from=trial(?:[&#]|$)/.test(address);

/** The API's own prefix. Its paths are reported by their first segment: "/api/v1/repos/*". */
const API_PREFIX = '/api/v1/';

/** The path of an address given as a path, with a query or a hash, or as an absolute URL. Never throws. */
function pathOf(address: string): string {
  let value = address.trim();
  const scheme = /^[a-z][a-z0-9+.-]*:\/\/[^/?#]*/i.exec(value);
  if (scheme) value = value.slice(scheme[0].length);
  else if (/^[a-z][a-z0-9+.-]*:/i.test(value) && !value.startsWith('/')) return '';
  const end = value.search(/[?#]/);
  return end === -1 ? value : value.slice(0, end);
}

function templateOfRoute(route: Route): string {
  if (route === null) return '/';
  switch (route.kind) {
    case 'repositoryCreate': return '/settings/repositories/new';
    case 'account': return `/settings/${route.section}${route.create ? '/new' : ''}`;
    case 'githubConnections': return '/connect/github';
    case 'repository': return '/:owner/:repo';
    case 'repositoryId': return '/w/:id';
    case 'user': return '/:username';
    case 'enterprise': return '/enterprises/:slug';
    case 'enterpriseJoin': return '/enterprises/:slug/join';
    case 'verificationRefused': return '/settings/enterprises';
    case 'invite': return '/invite/:token';
    case 'settingRequest': return '/settings/requests/:id';
    case 'device': return '/login/device';
    case 'accountEmail': return '/login/email';
    case 'mcpConsent': return '/connect/mcp';
    case 'pricing': return '/pricing';
    // One of the names in guidePages.ts, articles.ts or privacyEditions.ts, never what a visitor typed.
    case 'guide': return guidePath(route.page);
    case 'article': return articlePath(route.slug);
    case 'legal': return route.edition ? privacyEditionPath(route.edition) : `/legal/${route.doc}`;
    case 'notFound': return UNMATCHED_ROUTE;
  }
}

/**
 * The route template of an address: the path of the app's own routes by what the router matches
 * ("/:owner/:repo", "/invite/:token"), the API's by its first segment ("/api/v1/repos/*"), anything else by
 * {@link UNMATCHED_ROUTE}. The query, the hash, the host and any credentials in the address are dropped. Of an address
 * with the mark of {@link UNTOLD} it says only that it is in the guide.
 *
 * It is read from the router's own parse of the path, never from the text of the path, so a new route
 * is a compile error here until it has a template.
 */
export function routeTemplate(address: string): string {
  if (isUntold(address)) return guidePath();
  const path = pathOf(address);
  // What was reduced before stays what it is: every other template is an address of its own route.
  if (path === UNMATCHED_ROUTE) return UNMATCHED_ROUTE;
  if (path.startsWith(API_PREFIX) || path === API_PREFIX.slice(0, -1)) {
    const first = path.slice(API_PREFIX.length).split('/').filter(Boolean)[0];
    return first && /^[a-z][a-z0-9-]{0,40}$/.test(first) ? `${API_PREFIX}${first}/*` : `${API_PREFIX}*`;
  }
  // The query is never given to the router: it holds session identifiers, search text and codes.
  return templateOfRoute(parseRoute(path, ''));
}

/**
 * The tab a repository page shows, read from its address by the router: a page view names it, since the route
 * template drops the query that holds it. A repository address that names no tab shows the sessions tab. Any other
 * page has none.
 */
export function routeTab(path: string, search: string): 'sessions' | 'members' | 'connections' | 'settings' | undefined {
  const route = parseRoute(pathOf(path), search);
  if (route?.kind !== 'repository' && route?.kind !== 'repositoryId') return undefined;
  return route.tab ?? 'sessions';
}
