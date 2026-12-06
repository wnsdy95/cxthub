# Telemetry

CXTHub can report errors and performance timings of its own servers and web
app to [Sentry](https://sentry.io), so the people who run it can find and fix
faults, and the web app can count page views in [PostHog](https://posthog.com),
so they can see which pages are used. Both are **off unless an operator turns
them on**: a build or a process with none of the variables below set sends
nothing, loads no third-party code and makes no network call. A fork or a
self-hosted server stays silent by leaving them unset.

The hosted service at cxthub.io shows people's AI conversations, private
repository names and access tokens. None of that may reach a telemetry
service, and the code is written so that it cannot: what is sent is a short
list of fields, and anything not on the list is dropped. Reviewers should
treat a change that adds to a list as a change to this page's promises.

## What is sent

### Servers (`cxtd`, `cxt-mcp`, `cxt-worker`)

- **Errors.** A panic in a request, in one of `cxtd`'s background workers or
  in the main goroutine of a process; an error that ends the process; and any
  request a route answers with status 500 or more. The error text is redacted
  first (below).
- **Performance.** One trace for each sampled request: its duration and
  status. A trace is named by the **route pattern** the server matched, for
  example `GET /api/v1/repositories/{repositoryID}`, never by the path.
  A request that matched no route is named `<METHOD> (unmatched route)`.
- **Where it ran.** The service (`cxtd`, `cxt-mcp` or `cxt-worker`), the
  environment, the release (the commit Render deployed), the request ID the
  server gave the request (a random value that also appears in the server's
  own log), and the operating system and Go runtime.
- The health checks (`/healthz`, `/api/v1/health`) are not traced.

### Web app

- **Errors.** Uncaught errors, unhandled promise rejections, and errors the
  app's error boundary catches while drawing a page. The boundary shows the
  visitor a plain "Something went wrong" page with a button to reload.
- **Performance.** Page loads and navigations (with web vitals) and the
  requests the page makes, named by **route template** (`/:owner/:repo`,
  `/invite/:token`, `/api/v1/repos/*`), never by address.
- **Where it ran.** The environment, the release (the commit Vercel built),
  the browser and operating system, and the page's route template.
- **Breadcrumbs.** The method, status and route template of requests and
  navigations that came before an error. No console output and no clicks.

## What is never sent

- **Request or response bodies**, query strings, URL fragments, cookies,
  authorization headers or any header except the method and the content type
  (servers) or the browser's user-agent (web).
- **Paths.** Owner, repository, session and invitation names and identifiers
  are in paths, so paths are reduced to route patterns before anything is
  sent. The test suite fails if `/alice/private-repo/sessions/abc` appears
  anywhere in an event or a trace (`backend/internal/telemetry`,
  `frontend/web/tests/error-tracking-scrub.test.ts`).
- **Users.** No account ID, name, e-mail address or IP address is attached;
  the SDKs are told not to infer one (`infer_ip: never`), and the server's host
  name is replaced by the service name.
- **Conversation content, document titles, the browser's page title, the
  referrer, console output, local variables or source lines.** (The same
  holds for product analytics, below.)
- **Session Replay, logs, profiling, the user-feedback widget, release-health
  sessions, commit authors.** None is turned on.
- **Source maps are not served.** They are uploaded to Sentry at build time
  only, and not written to the site.

### How it is enforced

Both sides use allow-lists. An event, trace, span or breadcrumb is rebuilt from
the fields on the list; what is not on it is dropped.

- Servers: `backend/internal/telemetry/scrub.go`. `Handle` wraps each
  service's `http.ServeMux` itself, so the mux's matched pattern names what is
  reported. A caller cannot start or force a trace: the `sentry-trace` and
  `baggage` request headers are dropped before the request is handled.
- Web: `frontend/web/src/telemetry/scrub.ts`. Route templates come from the
  app's own router (`parseRoute`) through `routeTemplate.ts`; a route added
  to the router without a template fails to compile.

Error text is also redacted (`redact.go`, `redactText.ts`): tokens and keys,
URLs, repository addresses (`owner/repository`, with or without the host,
including this deployment's own host from `CXT_PUBLIC_URL`), e-mail addresses,
IP addresses, long hexadecimal identifiers (repository IDs are hashes),
database connection settings, the values a database error names, and quoted
text. The server's answers to the web app, which name what was asked for, are
reported by status and code only.

**Limit.** Redaction works on patterns. A bare word in an error text, such as a
user name written alone, cannot be recognized. Server errors do not normally
carry one, since errors that name what was asked for are answered with a
status below 500 and not reported, but a reviewer adding an error message to a
path that can answer 500 should not put a user-supplied name in it.

## Configuration

Every ID and key comes from an environment variable. None has a default value.

### Servers (Render)

| Variable | Purpose |
|---|---|
| `SENTRY_DSN` | Where to report. Unset or empty: reporting is off and nothing is initialized. |
| `SENTRY_ENVIRONMENT` | `production` on the hosted service. Default `development`. |
| `SENTRY_TRACES_SAMPLE_RATE` | Optional, 0 to 1. Default 0.1 when the environment is `production`, otherwise 1.0. 0 turns tracing off. |
| `RENDER_GIT_COMMIT` | Set by Render; the release. Not set by hand. |

Set them on each service that should report: the API, the MCP service and, when
it runs, the worker. The variables are read after the `.env` file, like the
rest of the server's settings (`.env.example`).

### Web (Vercel build)

| Variable | Purpose |
|---|---|
| `VITE_SENTRY_DSN` | Where the page reports. Unset or empty: the Sentry code is not in the build, and the page loads nothing from Sentry. |
| `VITE_SENTRY_ENVIRONMENT` | `production` on the hosted site. Default `development`. Traces are sampled at 0.1 in production, 1.0 elsewhere. |
| `SENTRY_AUTH_TOKEN` | A build-time secret that lets the build upload source maps (organization `cxthub`, project `cxthub-frontend`). Without it no source map is made. The maps are deleted after the upload and never served. Never prefix it with `VITE_`. |
| `VERCEL_GIT_COMMIT_SHA` | Set by Vercel; the release. Not set by hand. |
| `VITE_POSTHOG_KEY`, `VITE_POSTHOG_HOST` | Product analytics. **Both** must be set: the project key, and the host as an HTTPS origin (`https://us.i.posthog.com` or `https://eu.i.posthog.com`, no path). Either unset: the PostHog code is not in the build and the page loads nothing from PostHog. |

A DSN is not a secret: it only lets a client send events, and every page that
reports shows it. Keep `SENTRY_AUTH_TOKEN` secret. No DSN or token belongs in
the repository, in a test, in an issue or in a pull request.

### Content Security Policy

When `VITE_SENTRY_DSN` is set, `frontend/web/vercel.mjs` adds the origin of the
DSN (for example `https://o<org>.ingest.us.sentry.io`) to `connect-src`, and
fails the deployment if the value is not a Sentry DSN. When `VITE_POSTHOG_KEY`
and `VITE_POSTHOG_HOST` are set it adds the PostHog host's origin, and fails
the deployment if the host is not an HTTPS origin. Nothing else in the policy
changes (PostHog loads no script, so `script-src` stays as it is). With none of
them set the policy is as before.

### Cross-origin requests

The web app does not ask the API to take Sentry's trace headers
(`tracePropagationTargets: []`), so the API's CORS allow-list needs no
`sentry-trace` or `baggage`. Distributed tracing from the page to the API
would need both added to `Access-Control-Allow-Headers` in
`backend/internal/adapters/delivery/http/server.go` and the targets set in
`frontend/web/src/telemetry/sentry.ts`.

## Product analytics (PostHog)

One event is sent: a **page view**, when the visitor opens a page of the web
app and each time its path changes. It carries the page's **route template**
(`/:owner/:repo`, `/pricing`), never its address; the query, the fragment and
the document title are not sent, and a referrer on another site is reduced to
that site's origin. The rest of an event is the browser and system family
(`Chrome`, `Linux`, `Desktop`), the SDK's version, and random identifiers of the
visit and the page view.

- **Cookieless, with no project setting.** `persistence: 'memory'`: the
  visitor's identity lives in the page for one page load. No cookie and no
  `localStorage` or `sessionStorage` entry is written, so each page load is a
  new anonymous visitor.
- **No person.** `person_profiles: 'identified_only'`, and `identify` is never
  called, so no person profile exists and nothing is set on a person.
- **Do Not Track is respected** (`respect_dnt`): with the header, nothing is
  sent.
- **Off:** autocapture, page-leave events, rage and dead clicks, heatmaps,
  exception capture, web vitals, Session Recording, surveys, product tours,
  conversations, web experiments, feature flags and remote configuration, the
  toolbar, URL fragments, referrer and campaign storage, and loading any script
  from PostHog (`disable_external_dependency_loading`).
- **Enforced** by `frontend/web/src/telemetry/analyticsScrub.ts`, a
  `before_send` allow-list: any event but a page view is dropped, a page view
  is rebuilt from the listed properties, and every address in it is a route
  template. The test fails if `/alice/private-repo`, a query value, a fragment
  or a title appears in what is sent
  (`frontend/web/tests/analytics-scrub.test.ts`).

No custom event is sent today. **Candidate events for later**, each to be
added only with the same review: sign-up completed and checkout started (their
properties would be fixed values, such as the plan, never a name or an
identifier).

In the PostHog project, turn on **Discard client IP data**: the SDK's `ip`
option no longer has an effect, and the address a request came from is stored
unless the project is told not to.

## Operating the Sentry project

- Turn on **Prevent Storing of IP Addresses** in each project's settings. The
  SDKs infer none, but Sentry stores the address a request came from unless
  told not to.
- Keep **Data Scrubbing** and **Use Default Scrubbers** on. They are a third
  line behind the two above.
- Use an organization auth token, not a personal one, for
  `SENTRY_AUTH_TOKEN`, and rotate it if a build log may have shown it.

