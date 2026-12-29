# The web on Cloudflare Workers

The web runs on Cloudflare Workers, and can run on Vercel. Both are built from the
same source and the same rules: `frontend/web/vercel.mjs` is the only place where a
route or a security header is written, and `npm run build:cloudflare` writes the
same rules in Cloudflare's forms. A rule it cannot write fails the build. The
API and the MCP server stay on [Render](RENDER.md).

| File in `frontend/web` | What it does |
|---|---|
| `wrangler.jsonc` | The Worker's name, its files, and the addresses that call the Worker before the files |
| `cloudflare/site.mjs` | Reads the rules of `vercel.mjs` |
| `cloudflare/answer.mjs`, `cloudflare/worker.mjs` | The Worker: forwards the servers' addresses, answers pages, missing files and `/install` |
| `scripts/build-cloudflare.mjs` | The build. Writes `dist/_headers`, `dist/_redirects` and `cloudflare/site.json` |
| `scripts/check-cloudflare.mjs` | `npm run check:cloudflare`: runs all of it in Cloudflare's own runtime, on this computer |

The landing page, pricing, the guide, the legal pages and the files of the build
are answered without the Worker and are free. Every request to the servers, and
every other page that is opened or reloaded, calls the Worker once. The free plan
allows 100,000 such calls a day, counted from midnight UTC. Above that, until the
next midnight, only those pages and the files are still answered: any other page
shows Cloudflare's own error, and a page that is already open says that the server
cannot be reached. An open Sessions page asks once every three seconds while
somebody uses it, which is 1,200 calls an hour, and once a minute when nobody has
for half an hour, so look at the Worker's **Metrics** now and then. The paid plan
has no such limit. See [Cloudflare's limits](https://developers.cloudflare.com/workers/platform/limits/).

`/` is answered with `dist/index.html`, the file of the landing page. The Worker
answers every address that is no file with `dist/_app.html`, which names no
address, and with the status 404 if no page of the app can stand there
([why there are two](../docs/ARCHITECTURE.md#language-and-search)).

## Set it up

1. In Cloudflare, under **Workers & Pages**, create a Worker from the
   repository `cxthub-frontend`, with the name `cxthub-web`:

   | Setting | Value |
   |---|---|
   | Production branch | `main`, and no builds for other branches |
   | Build command | `npm run build:cloudflare` |
   | Deploy command | `npx wrangler deploy` |
   | Build variable `NODE_VERSION` | `22` |
   | Other build variables | Those of [the web in RENDER.md](RENDER.md#provision), step 5, **without** `CXT_WEB_PROXY_SECRET`; the build refuses it. `SENTRY_AUTH_TOKEN` as a secret |

   Use the `*.onrender.com` names for `CXT_API_ORIGIN` and `CXT_MCP_ORIGIN`:
   names in the web's own zone would depend on that zone's settings.
2. Under the Worker's **Settings > Variables and Secrets**, enter
   `CXT_WEB_PROXY_SECRET` with the type **Secret**. Its value is the one the API
   and the MCP server have; without one, make it as [step 1 of the client
   address](RENDER.md#setting-the-client-address-for-ip-allowlists) says. The
   Worker forwards nothing until it is there: pages load, and every request to
   the servers answers 503. It stays through later deployments.
3. Open the Worker's `workers.dev` address. Each deployment turns it off, so that
   the web answers under one name: turn it on for this check under **Settings >
   Domains & Routes**. Pages, files and reading public repositories
   work there. Signing in does not: the servers take a change only from their
   `CXT_PUBLIC_URL`.
4. If an enterprise has its IP allowlist on, measure before the domain moves:
   send the requests of [step 3 of the client
   address](RENDER.md#setting-the-client-address-for-ip-allowlists) to
   `/api/v1/health` and `/mcp` of the `workers.dev` address, and compare each
   `hops` with the `CXT_WEB_PROXY_HOPS` of that service. If one differs, unset the
   counts of both services right before step 5 below, and set the new ones after
   it: until then lists refuse everyone instead of reading a wrong address. Lists
   without IPv6 ranges need them now, see [What to know](#what-to-know).

## Move the domain

A Worker answers on a domain whose DNS is at Cloudflare. Move the DNS first and
the web after it, so that each step can be taken back alone.

1. If DNSSEC is on at the registrar, turn it off there and wait a day. Find out
   who receives the domain's mail: forwarding that the present DNS host does by
   itself, and its URL redirects, end with the change of the nameservers and need
   a replacement first.
2. Add the domain to Cloudflare (**Domains > Onboard a domain**). Compare every
   record with the present DNS host by hand: the scan does not find all of them.
   Mail depends on `MX`, `TXT` (`_dmarc`, `*._domainkey`, SPF) and the records
   of the sending subdomain. Set **all** records to **DNS only**, the web's own
   included, so that nothing changes yet. `api` and `mcp` stay DNS only for good:
   a proxy there would change the [client address](RENDER.md#setting-the-client-address-for-ip-allowlists).
3. Before the nameservers change, set for the domain:

   | Setting | Value | Why |
   |---|---|---|
   | SSL/TLS > Edge Certificates > Always Use HTTPS | On | Otherwise `http://` is answered as it is |
   | Security > Settings > Browser integrity check | Off | It refuses programs by their name |
   | Security > Settings > Bot fight mode | Off | The same, with a question that `cxt` cannot answer |
   | Security > Settings > Email Address Obfuscation | Off | It adds a script to the pages |
   | Security > Settings > Replace insecure JavaScript libraries | Off | It rewrites pages |
   | SSL/TLS > Edge Certificates > Automatic HTTPS Rewrites | Off | It rewrites pages |
   | Speed > Settings > Content Optimization > Speed Brain | Off | It has browsers load pages that nobody opened |
   | Network > Network Error Logging | Off | It has browsers send reports that the privacy policy does not name |
   | Caching > Configuration > Browser Cache TTL | Respect Existing Headers | Any other value replaces the time the pages give themselves |
   | Web Analytics, in the account, and Speed > Real user monitoring | No site for this domain, and **Disable completely** | It adds a script that the privacy policy does not name |

   Then add a rule under **Security > Security rules > Create rule > Custom
   rules**: the hostname equals `<domain>`, action **Skip**, and only **All
   managed rules** to skip. Cloudflare's managed rules read what people send, and
   a commit's title or a note about code can hold an example that such a rule takes
   for an attack. The protection against floods of requests stays on.
4. Enter Cloudflare's two nameservers at the registrar and wait until the domain
   is **Active** and **SSL/TLS > Edge Certificates** shows an active certificate
   for it. The web is still served by the earlier host. Send one mail to the
   domain and one from the sending subdomain, and see both arrive.
5. On the Worker's **Domains** tab, add the route `<domain>/*` and let it **fail
   closed**. It has no effect while the domain's
   record is DNS only. Then change that record, the domain's own `A` or `CNAME`,
   from **DNS only** to **Proxied**: from then on the Worker answers. The name
   always has an address, so nobody finds the site gone in between. (A custom
   domain would need the record deleted first, and resolvers remember a missing
   name.) Give `www` no route: the web would answer on a second name, where the
   servers refuse every change. If it is in use, proxy its record and add a
   redirect rule to the domain itself.
   Cloudflare turns real user monitoring on by itself when the record becomes
   proxied, so look at that setting again now: `curl -s https://<domain>/ | grep
   cloudflareinsights` must print nothing.
6. Check what [step 1 of the client
   address](RENDER.md#setting-the-client-address-for-ip-allowlists) lists, sign
   in, and compare the address that **Settings > IP allowlist** shows with your
   own, which may be an IPv6 address: `curl -4` and `curl -6` of
   `https://<domain>/cdn-cgi/trace` name both. An address that is neither means
   that the number of proxies differs: unset the counts of both services and
   measure again.

**To go back:** change the domain's record to **DNS only** again. The earlier host
answers within minutes, so leave its project and the record's value as they are
until the Worker has run for a few days. Then disconnect the project from the
repository, change the record to a placeholder that leads nowhere, still proxied
(`A` `192.0.2.0`, or `AAAA` `100::`; `www` can be a `CNAME` to the domain itself),
and, if DNSSEC was on, turn it on in Cloudflare under **DNS > Settings** and enter
the `DS` record it shows at the registrar.
From then on, going back also takes the project connected again and a new build of it:
see [Vercel, the other possible host](../docs/REPOSITORY_DISTRIBUTION.md#vercel-the-other-possible-host).

## What to know

- **The visitor's address.** The Worker replaces `X-Forwarded-For` with the
  address Cloudflare saw (`CF-Connecting-IP`) and drops the other headers that
  name one. Cloudflare then adds an address of its own between the Worker and
  Render, where Vercel added one too.
- **IPv6.** Cloudflare answers on IPv6 as well. An allowlist that holds only
  IPv4 ranges refuses a visitor who arrives over IPv6.
- **Logs.** `observability` is off, so Cloudflare stores no request and no
  address for us. `npx wrangler tail` shows requests as they happen.
- **Rolling back a release:** the Worker's **Deployments** page. A rollback
  brings back the files, the Worker and the value the secret had in that version.
  After a rollback past a change of `CXT_WEB_PROXY_SECRET`, enter the present
  value again.
