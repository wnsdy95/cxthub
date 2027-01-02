import assert from 'node:assert/strict';
import { UNMATCHED_ROUTE, routeTemplate } from '../src/telemetry/routeTemplate';

// A route is reported by its template, never by its address: owner names, repository names, identifiers and
// tokens are paths and queries.
const cases: Array<[string, string]> = [
  ['/', '/'],
  ['', '/'],
  ['/alice', '/:username'],
  ['/alice/private-repo', '/:owner/:repo'],
  ['/alice/private-repo/', '/:owner/:repo'],
  ['/alice/private-repo?tab=sessions&session=claude:sess-4f3a9c&q=secret#fragment', '/:owner/:repo'],
  ['/alice/private-repo?tab=sessions&commit=0123456789012345678901234567890123456789&segment=claude:sess-4f3a9c:2&view=prompts', '/:owner/:repo'],
  ['/alice/private-repo?tab=sessions&show=details', '/:owner/:repo'],
  ['/alice/private-repo?tab=settings', '/:owner/:repo'],
  ['https://cxthub.io/alice/private-repo?token=abc123#x', '/:owner/:repo'],
  ['https://user:pass@cxthub.io/alice/private-repo', '/:owner/:repo'],
  ['//alice/private-repo', '/:owner/:repo'],
  ['/w/0123456789abcdef', '/w/:id'],
  ['/invite/ci_0123456789abcdef0123456789abcdef', '/invite/:token'],
  ['/invite/some-token?x=1', '/invite/:token'],
  ['/enterprises/acme', '/enterprises/:slug'],
  ['/enterprises/acme/join', '/enterprises/:slug/join'],
  ['/settings/account', '/settings/account'],
  ['/settings/organizations/new', '/settings/organizations/new'],
  ['/settings/repositories/new', '/settings/repositories/new'],
  ['/settings/requests/req_0123', '/settings/requests/:id'],
  ['/login/device?code=ABCD-EFGH', '/login/device'],
  ['/login/email?mode=resetPassword&oobCode=abc123&apiKey=secret&lang=ko', '/login/email'],
  ['/connect/github', '/connect/github'],
  ['/connect/mcp?request=req_0123', '/connect/mcp'],
  ['/pricing', '/pricing'],
  ['/guide', '/guide'],
  ['/guide/setup?utm_source=x#repository', '/guide/setup'],
  ['/guide/claude-code-to-codex?utm_source=x#attach-by-hand', '/guide/claude-code-to-codex'],
  ['/guide/no-such-article', UNMATCHED_ROUTE],
  ['/legal/terms', '/legal/terms'],
  ['/legal/refund?x=1', '/legal/refund'],
  ['/legal/privacy', '/legal/privacy'],
  ['/legal/privacy/2027-01-01?lang=ko', '/legal/privacy/2027-01-01'],
  ['/legal/privacy/2026-12-31', UNMATCHED_ROUTE],
  // An address no route matches says nothing about itself.
  ['/legal/secret-document', UNMATCHED_ROUTE],
  ['/alice/private-repo/extra/segments/here', UNMATCHED_ROUTE],
  ['/api-private/anything', '/:owner/:repo'],
  ['/settings/unknown-private-name', UNMATCHED_ROUTE],
  ['/settings/%2e%2e', UNMATCHED_ROUTE],
  ['/alice/%E0%A4%A', UNMATCHED_ROUTE],
  ['mailto:alice@example.com', '/'],
  ['javascript:alert(1)', '/'],
  // The API is reported by its first segment.
  ['/api/v1/repos/0123456789abcdef/anchored-sessions/claude/sess-4f3a9c/events?cursor=secret', '/api/v1/repos/*'],
  ['http://localhost:5173/api/v1/public/repositories/alice/private-repo', '/api/v1/public/*'],
  ['/api/v1/me', '/api/v1/me/*'],
  ['/api/v1/', '/api/v1/*'],
  ['/api/v1/Alice%20Private/x', '/api/v1/*'],
  ['/api/v1/' + 'a'.repeat(80), '/api/v1/*'],
];
for (const [address, template] of cases) {
  assert.equal(routeTemplate(address), template, `routeTemplate(${JSON.stringify(address)})`);
  // A page view is given the template, which is reduced once more before it leaves.
  assert.equal(routeTemplate(template), template, `the template ${template} is its own`);
}

// Nothing of an address survives into its template, whatever the shape.
const secrets = ['alice', 'private-repo', 'sess-4f3a9c', 'abc123', 'secret', 'fragment', 'ABCD', 'pass'];
for (const address of cases.map(([from]) => from).filter((from) => !from.startsWith('/api-private'))) {
  const template = routeTemplate(address);
  for (const secret of secrets) {
    if (address.includes(secret) && !['/settings/account'].includes(address)) {
      assert.ok(!template.includes(secret), `template ${template} of ${address} holds ${secret}`);
    }
  }
}
console.log('route template: ok');
