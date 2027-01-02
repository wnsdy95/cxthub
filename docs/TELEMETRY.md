# Telemetry

CXTHub can report errors and performance timings of its own servers and web
app to [Sentry](https://sentry.io), so the people who run it can find and fix
faults, and the web app can count page views and a few product events in
[PostHog](https://posthog.com), so they can see which pages and steps are used. Both are **off unless an operator turns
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
- **Performance.** Page loads and navigations (with web vitals: their numbers,
  not the element they were measured on) and the requests the page makes, named
  by **route template** (`/:owner/:repo`, `/invite/:token`, `/api/v1/repos/*`),
  never by address.
- **Where it ran.** The environment, the release (the commit the web host built),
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

### Web (build on Vercel or Cloudflare)

| Variable | Purpose |
|---|---|
| `VITE_SENTRY_DSN` | Where the page reports. Unset or empty: the Sentry code is not in the build, and the page loads nothing from Sentry. |
| `VITE_SENTRY_ENVIRONMENT` | `production` on the hosted site. Default `development`. Traces are sampled at 0.1 in production, 1.0 elsewhere. |
| `SENTRY_AUTH_TOKEN` | A build-time secret that lets the build upload source maps (organization `cxthub`, project `cxthub-frontend`). Without it no source map is made. The maps are deleted after the upload and never served. Never prefix it with `VITE_`. |
| `VERCEL_GIT_COMMIT_SHA`, `WORKERS_CI_COMMIT_SHA` | Set by Vercel, or by Cloudflare; the release. Not set by hand. |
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

The web app sends **page views**, the **product events** listed below and,
from the date below, **web vitals**, and nothing else. Events are sent from
the web app only; the servers send none.

A page view is sent when the visitor opens a page, each time its path
changes, and when a repository page changes tab. Every event carries the
page's **route template** (`/:owner/:repo`, `/pricing`), never its address;
the query, the fragment and the document title are not sent, and a referrer
on another site is reduced to that site's origin.
The rest of an event is the browser and system family (`Chrome`, `Linux`,
`Desktop`), the SDK's version, random identifiers of the visit and the page
view, and, for a product event, the properties listed for it.

### Location

PostHog derives an approximate location from the connection an event
arrives on (its GeoIP enrichment, `$geoip_*`), and the IP address is
discarded (**Discard client IP data**, below). The web app sends no location
of its own. The privacy policy and the terms say so.

- **Events from 20 December 2026 on** keep only the **country** (and its
  continent), the **region** (first-level subdivision) and the **time zone**:
  a transformation in the PostHog project drops every other `$geoip_*`
  property, and its `$set` and `$set_once` copies.
- **Events recorded before then** may also hold an approximate city-level
  location (city, postal code, coordinates). PostHog cannot remove single
  properties from stored events, so they stay until they expire under the
  project's retention period (one year on the current plan, and PostHog's
  cleanup can take up to about two more months).

### Web vitals

From the date the collection begins (below), every visitor's page loads
report web vitals (`$web_vitals`): LCP, CLS, FCP, INP and TTFB, each with its
value, delta, rating (`good`, `needs-improvement`, `poor`), navigation type
and the page's route template. Attribution, which would name page elements,
and network timing are off; the metric's own ID, the navigation URL and its
entries are dropped. The observers are bundled with the SDK's chunk
(`posthog-js/dist/web-vitals`), so nothing is fetched from PostHog. Do Not
Track and Global Privacy Control turn them off with everything else.

### Clicks and heatmaps (with consent)

From the date the collection begins (below), a visitor who accepted the banner
also sends:

- **clicks** (`$autocapture`): `click`, `submit` and `change` events;
- **rage clicks** (`$rageclick`) and **dead clicks** (`$dead_click`, a click
  after which nothing changed on the page);
- **heatmaps** (`$$heatmap`): click positions with the viewport's size.

Each carries only:

- the kind of DOM event;
- the path of the clicked element as tags and positions among siblings
  (`button:nth-child="2"nth-of-type="1";section:…`);
- the page's route template;
- a heatmap's points (x, y, whether the element was fixed, and the kind of
  point), keyed by route template;
- a dead click's timings.

Never sent: an element's text, classes, id, link target or other attributes,
copied text, or a field's value. The SDK masks text and attribute names at
the source (`mask_all_text`, `mask_all_element_attributes`, no copied text, no
field values), and `analyticsScrub.ts` rebuilds each event from what is
listed, whatever the SDK sends.

Without consent, after it is withdrawn, and before the date, none of these
events leaves the page: the scrubber drops them at once, and the SDK's
observers are stopped. The dead-click observer is bundled with the SDK's chunk
(`posthog-js/dist/dead-clicks-autocapture`), so nothing is fetched from
PostHog.

Neither these nor the recording below run, consent or not, while the page
shows one of these, because the place of a click there, or the shape of what is
shown, would say what a person answered. They go on once it is gone:

- the form that starts a trial, with its questions and the checkbox for the
  consent to advertising by e-mail;
- "Where to begin" in Settings > Billing, two or three pages of the guide
  chosen in the browser from those answers;
- the switch for advertising by e-mail in the account settings.

What is answered and ticked there goes to CXTHub's own API and is in no event.
A page of the guide that was opened from "Where to begin" would tell the
answer too. Its address is marked (`?from=trial`): it has no page view, no
event is sent while the visitor is on it, also after a reload or in another
tab, and no later event names it as where the visit came from or began. An
error report and the timings of such a page call it only `/guide`.

### Masked session recording (with consent)

From the same date, a visitor who accepted the banner is also recorded: a
masked session recording (`$snapshot`) of how they moved through the page.
It is the same consent as clicks and heatmaps, and starts and stops with
them.

What a recording keeps:

- the page's layout: element tags, classes, layout styles and SVG drawing.
  Class names come from the app's code, never from what a visitor stores;
- the app's own style sheets, as the recorder writes them out in place of their
  links. The sheet of another origin, which an extension of the visitor's may
  have added, is masked;
- the pointer, clicks, scrolling and the viewport's size.

What a recording masks or drops:

- **Text:** every text, including the title, becomes asterisks of the same
  length.
- **Inputs:** everything typed is masked.
- **Attributes:** every attribute that does not lay the page out is masked:
  links, image sources, titles, labels, `data-*`, values, placeholders, and
  any style with an address or a quote.
- **Addresses:** every address (the page's, and each change of page) is its
  route template.
- **Everything else is dropped:** console logs, network requests, headers and
  bodies, canvas, fonts, style-sheet edits, JSON-LD, and every custom or
  plugin event but the change of page.

The SDK masks text, inputs and attributes at the source (`maskTextSelector:
'*'`, `maskAllInputs`, `maskAttributeFn`). `analyticsScrub.ts` then rebuilds
each rrweb event from what is listed (`scrubSnapshot`), whatever the SDK
sends. Events are left uncompressed so that it can, and each request is packed
with gzip after it. The page is taken whole once when the recording starts,
then only its changes.

The recorder (`posthog-js/dist/posthog-recorder`) is a separate chunk of this
site, fetched only when a consenting visitor's recording starts. The page asks
PostHog for no configuration: `posthog.ts` gives the SDK the few remote-config
answers it would otherwise fetch (recording allowed; autocapture, dead clicks
and heatmaps as configured). Declining stops the recording at once, and any
batch still queued is dropped.

For PostHog to keep the recordings, session replay must be turned on in the
project. The masking above is set in the page and takes precedence over the
project's own masking settings.

### When the new collection begins

Web vitals, and the clicks, heatmaps and masked screen recording that the
terms describe for visitors who consent, begin on the date the current terms
and the privacy policy are both in effect (the later of `LEGAL_EFFECTIVE_DATE`
and `PRIVACY_EFFECTIVE_DATE` in `frontend/web/src/legal.ts`), at midnight in
Seoul (`frontend/web/src/telemetry/collectionStart.ts`). A build
merged and deployed earlier collects none of it until then. The page reads
the date when it loads.

### Event taxonomy

**Naming.** Events and properties are `snake_case`. An event is
`object_action`: the object first, then a past-tense verb for what has
happened (`repository_created`, `checkout_failed`). A property value is a fixed
lower-case word or a boolean.

**Never sent:** e-mail addresses, names of people, repositories, files or
organizations, paths, search text, any free text, and any identifier
(account, repository, session, subscription or invitation). Every property is
one of the fixed values below; a value that is not listed is dropped.

**Shared property** (on every product event): `locale` — `en` or `ko`, the
language of the page. PostHog's own `$pathname` and `$current_url` are the
route template.

**Page view** (`$pageview`): `locale`, as above, and on a repository page
`tab` — `sessions`, `members`, `connections` or `settings` (the route
template drops the query that names it; an address without one shows the
sessions tab). A page view is sent for each new path and for each change of
tab on the same repository page.

**Error category** (`error_category`, on failures): `cancelled` (the visitor
stopped it), `refused` (401 or 403, or the browser refused a redirect),
`client` (another 4xx), `server` (5xx), `network`, `unknown`. It never carries
the error's text.

| Event | When | Properties |
|---|---|---|
| `signup_completed` | An e-mail sign-up was accepted (the verification e-mail is on its way), or a first sign-in with Google or GitHub created the account. The server says which sign-in created an account (`account_created` in its answer to `POST /api/v1/auth/session`). | `method`: `email`, `google`, `github` |
| `login_completed` | A sign-in finished and the session started. | `method`: `email`, `google`, `github`; `new_account`: whether this sign-in created the account (for e-mail, the first sign-in after verification) |
| `repository_created` | A CXTHub repository was created from the web app. | `owner_type`: `personal`, `organization`; `visibility`: `private`, `public` |
| `github_connected` | GitHub sent the browser back to `/connect/github` after a connection. | `result`: `success`, `pending` (an organization owner must approve), `failure`; `error_category` |
| `github_repository_paired` | A GitHub repository was linked to a CXTHub repository, or unlinked. | `result`: `success`, `failure`; `action`: `paired`, `unpaired` (events before this property was added are pairings); `error_category` |
| `setup_command_copied` | A `cxt setup` command or the setup address was copied. | `surface`: `sessions_empty`, `connections_empty`, `setup_guide`, `setup_address`, `github_setup` and `github_setup_again` (the two steps on `/connect/github`); `result`: `copied`, `selected` (the browser did not allow copying, so the text was selected) |
| `conversation_opened` | A conversation was opened in the sessions tab (once per conversation, not per message picked in it). | `provider`: `claude`, `codex`; `to_event`: whether it opened at a message (a search hit or a link to one) |
| `search_performed` | A search of the sessions tab answered. | `result`: `success`, `failure`; `has_results`: boolean; `error_category` |
| `fork_started` | The "Fork from this commit" box was opened. | `has_conversations`: whether a conversation can be continued from the commit |
| `fork_completed` | A fork command was copied from that box. The fork itself runs in `cxt` on the visitor's computer, which the web app does not see. | `fork_kind`: `branch`, `conversation` |
| `checkout_started` | A plan's checkout form was submitted. | `plan`: `basic`, `pro`, `enterprise`; `billing_period`: `monthly`, `annual`; `subject_type`: `repository`, `space`, `enterprise` |
| `checkout_completed` | PayPal sent the browser back and the server confirmed the subscription. | `plan`; `billing_period` |
| `checkout_failed` | Checkout did not finish. | `stage`: `start` (the server refused to start it), `redirect` (the browser refused to go to PayPal), `approval` (the visitor cancelled at PayPal), `confirm` (the server could not confirm it); `error_category` |
| `trial_started` | The server started a free trial. What was answered in its form is not sent, nor whether advertising was agreed to. | `plan`: `basic`, `pro`; `subject_type`: `repository`, `space` |
| `trial_failed` | The server did not start one. | `plan`; `error_category` |
| `plan_changed` | The server accepted a cancellation, or a change of seats or bundles (PayPal may still ask the subscriber to approve the change). | `plan`; `change`: `cancelled`, `quantity_changed` |
| `auth_opened` | The sign-in card opened, or switched between sign-in and sign-up. | `mode`: `login`, `signup`; `source`: `header`, `hero`, `cta_bottom`, `pricing_plan`, `profile`, `gate` (a page that needs an account), `switch` |
| `login_failed` | A sign-in did not finish. A step that asks for more (verify the address, give one, link the other provider) is not counted. | `method`: `email`, `google`, `github`; `error_category` (a closed popup is `cancelled`, refused credentials `refused`) |
| `signup_failed` | An e-mail sign-up was refused. | `method`: `email`; `error_category` |
| `verification_email_resent` | The verification e-mail was asked for again. | `result`; `error_category` |
| `logout_completed` | The visitor signed out. | `surface`: `account_menu`, `device_page` |
| `device_approved` | A `cxt login` device code was approved on `/login/device`, or the approval failed. | `result`; `error_category` |
| `mcp_app_changed` | An MCP application's request was approved or declined, or the application was revoked. | `action`: `approved`, `declined`, `revoked`; `result`; `error_category` |
| `token_changed` | A CLI token, upload token or web session was created or revoked. | `token_type`: `cli`, `upload`, `web_session`, `scim`; `action`: `created`, `revoked`; `result`; `error_category` |
| `command_copied` | Any other command or value was copied. | `command`: `install_unix`, `install_windows`, `login` (`cxt login <token>`), `upload_token`, `upload_token_env`, `upload_script`, `segments_remove`, `invitation_link`; `result`: `copied`, `selected` |
| `github_connect_started` | The browser left for GitHub to connect. | `surface`: `identity` (the account's GitHub identity), `owner` (an installation on a personal or organization owner) |
| `github_account_linked` | GitHub was linked to the account as a sign-in method. | `result`; `error_category` |
| `plan_selected` | A plan was chosen on `/pricing`: its button, or, signed in, a place to buy it for in the list the button opens. | `plan`: `free`, `basic`, `pro`, `enterprise`; `billing_period`; `signed_in`: boolean |
| `billing_period_toggled` | The monthly/annual switch on `/pricing` changed. | `billing_period` |
| `contact_clicked` | The contact link for a custom contract was followed. | `surface`: `pricing`, `billing` |
| `profile_changed` | A profile setting was saved. One event per field changed. | `field`: `username`, `nickname`, `avatar`, `token_activity`, `computer_name`; `result`; `error_category` |
| `invitation_changed` | An invitation was created, resent, withdrawn, accepted or declined. | `scope`: `repository`, `organization`, `enterprise`; `action`: `created`, `resent`, `cancelled`, `accepted`, `declined`; `result`: `success`, `failure`; `error_category` |
| `member_changed` | A member's role changed, a member was removed, or an enterprise member was assigned to or unassigned from an organization. | `scope`; `action`: `role_changed`, `removed`, `assigned`, `unassigned`; `role`, the new role, only on a role change: `viewer`, `puller`, `member`, `maintainer`, `owner`, `admin`; `result`: `success`, `failure`; `error_category` |
| `team_changed` | An organization team was created, edited or deleted, or a member was added to or removed from it. | `action`: `created`, `updated`, `deleted`, `member_added`, `member_removed`; `result`: `success`, `failure`; `error_category` |
| `space_created` | An organization or enterprise was created. | `kind`: `organization`, `enterprise`; `result`: `success`, `failure`; `error_category` |
| `space_deleted` | A repository, organization or enterprise was deleted. | `kind`: `repository`, `organization`, `enterprise`; `result`: `success`, `failure`; `error_category` |
| `space_renamed` | A repository, organization or enterprise address changed. | `kind`; `result`: `success`, `failure`; `error_category` |
| `repository_setting_changed` | A repository setting was saved. | `setting`: `visibility`, `archived`, `secrets_policy`, `settings_policy`, `public_role`, `webhook`, `github_visibility_sync`, `about`, `agent_settings`, `secrets`; `value`, only for `visibility` (`private`, `public`) and `archived` (`true`, `false`); `result`: `success`, `failure`; `error_category` |
| `repository_transferred` | A repository transfer was requested, accepted or declined, or a repository was moved to another person. A withdrawn request is not counted. | `to`: `user`, `organization`; `action`: `requested`, `accepted`, `declined`, `completed`; `result`: `success`, `failure`; `error_category` |
| `join_request_changed` | A request for an organization to join an enterprise was sent, accepted, declined or withdrawn. | `direction`: `to_enterprise` (the organization asked), `to_organization` (the enterprise asked); `action`: `requested`, `accepted`, `declined`, `cancelled`; `result`: `success`, `failure`; `error_category` |
| `enterprise_setting_changed` | An enterprise owner changed sign-in, provisioning, domains, retention, audit delivery, network, access or recovery settings, the profile or the policies. | `setting`: `saml`, `oidc`, `scim`, `domain`, `retention`, `legal_hold`, `audit_sink`, `ip_allowlist`, `access_policy`, `credential_assurance`, `owner_recovery`, `groups`, `profile`, `policy`; `action`: `configured`, `removed`, `verified`, `tested`, `enabled`, `disabled`, `requested`, `released`, `approved`, `revoked`, `redeemed`; `result`: `success`, `failure`; `error_category` |
| `organization_setting_changed` | An organization's profile or policy was saved. | `setting`: `profile`, `policy`; `result`: `success`, `failure`; `error_category` |
| `setting_change_requested` | A member asked the owners to change a setting. | `scope`: `repository`, `organization`; `result`: `success`, `failure`; `error_category` |
| `sessions_view_changed` | The sessions tab switched to another list or commit (not the first one shown, a conversation or a search). | `selection`: `all`, `held`, `waiting`, `archived`, `commit`, `compare`, `branch`, `worktree`, `pull` |
| `note_changed` | A note on a commit or session was added, edited or deleted. | `action`: `created`, `edited`, `deleted`; `result`: `success`, `failure`; `error_category` |
| `session_archived` | A session was archived or restored. | `action`: `archived`, `restored`; `result`: `success`, `failure`; `error_category` |
| `collector_changed` | A computer reporting pushes was named, or its wait was changed or stopped. | `action`: `named`, `stopped_waiting`, `wait_changed`; `result`: `success`, `failure`; `error_category` |

The events and their properties are defined once, in
`frontend/web/src/telemetry/events.ts`; `track()` only accepts what is listed
there, and the scrubber reads the same list. Change this table with it.

### Activation funnel (our own database)

The steps after the web funnel, from connecting GitHub to a first `cxt`
upload, coming back and a paid plan, are not PostHog events. Nothing about
them leaves the server; they are counted in our own database by the read-only
statements of
[`activation_funnel.sql`](../schemas/db/maintenance/activation_funnel.sql).
They print only daily or weekly counts, percentages and medians, never an
account, repository, session, subscription or installation ID, a name or an
e-mail. Their numbers cannot be joined to a PostHog funnel, which has no
account or repository identifiers.

| Statement | What it counts |
|-----------|----------------|
| F0 | When it ran, and how many accounts were left out. |
| F1 | Accounts whose first upload happened each day, and how long after sign-up it came. |
| F2 | Of the accounts created each week, how many uploaded within seven days. |
| F3 | Repositories whose first upload happened each day, and how long after the repository was created it came. One whose first upload came from an account left out is left out too. |
| F4 | The sign-up funnel: of the accounts created each week, how many reached each step below within seven days. |
| F5 | From sign-up to a payment: of the accounts created each week, how many have opened a checkout, started a plan and reached its first payment by now, however long it took. |
| F6 | Checkouts opened each week, by plan and billing interval: how many started, had a free first month, reached the first payment, were cancelled since, run now, or are on hold (suspended after a failed payment, paused with a deleted space, or ended by a plan above it that covers it). |

F1 to F3 cover the last 90 days, F4 to F6 the last 12 weeks. An upload is a
row in `anchored_sessions`: `uploader` is the account (`users.id`) that sent
it and `created_at` is when the server first took it (a later revision keeps
it).

In F4, steps are counted whatever their order: someone invited into a
repository joins it before connecting GitHub, and both still count.

| Step | Table and column | When it counts |
|------|------------------|----------------|
| `signed_up` | `users.created_at` | Every account in the week. |
| `connected_github` | `github_requests`: `body->>'ActorID'`, `body->>'Consumed'`, `body->>'ExpiresAt'` | The account left for GitHub to link its identity or connect an installation, and GitHub sent it back (`Consumed`). The request keeps no start time; it expires ten minutes after it starts, so the step's time is `ExpiresAt` minus ten minutes. |
| `joined_repository` | `memberships.created_at` | The account created a CXTHub repository (it becomes its owner) or was added to one. |
| `set_up_cxt` | `sessions.created_at` where `kind = 'cli'`; `upload_tokens.created_at` | The first `cxt login` approved on `/login/device`, or the first upload token, whichever came first. |
| `first_upload` | `anchored_sessions.created_at`, `uploader` | The account's first upload. |
| `came_back` | `anchored_sessions.created_at`, `uploader` | An upload of another session on a later day (Seoul time) than the first upload. |
| `started_plan` | `billing_subscriptions.activated_at`, `created_by` | The first plan the account bought became active at PayPal, for its own space, an organization, a repository or an enterprise. |

A plan that started is not yet a payment: a monthly plan of the launch
promotion has its first month free. F5 and F6 therefore also count
`reached_first_payment`: at the start of the plan, or, after a free month, a
month later, once that month is over and PayPal gives a billing date past the
second month's start.
Only plans made in PayPal's live environment are counted, never one from its
sandbox or one the operator granted.

#### Running it

[`render-activation-funnel.yaml`](../deploy/render-activation-funnel.yaml)
runs the statements from inside the database's private network, as the account
`cxthub-api` uses, with the IP allow list closed. Create a Blueprint from the
file, run its one cron job, read the counts in the job's logs, remove the
job's `CXT_POSTGRES_DSN`, then delete the job. Never open the database to the
internet to count.

`MEASURE_EXCLUDED_ACCOUNTS`, asked for when the Blueprint is created, takes
the usernames or account IDs to leave out, separated by spaces: the operator's
own account and test accounts. F0 says how many of them it found; the names
are not printed.

On another server, run the file on any connection to its database; it changes
nothing:

```bash
psql "$CXT_POSTGRES_DSN" -X -P pager=off \
  -c "SET cxthub.excluded_accounts = '{alex,sam-test}'" \
  -f schemas/db/maintenance/activation_funnel.sql
```

While few people use the service, a count of one or two can point to a
person. Keep the output to those who operate it.

What they cannot see:

- **Removed sessions.** Removing a session deletes its row and keeps only a
  tombstone without the upload time (`anchored_session_removals`). An account
  or repository whose first session was removed shows its earliest remaining
  upload instead, and one with no session left does not appear.
- **Deleted repositories.** Their sessions go with them.
- **Deleted accounts.** A deleted account still counts as a sign-up and with
  the plans it bought. Its GitHub connection, memberships and `cxt` sign-ins
  are gone, so those steps no longer show for it, and it can be left out only
  by its account ID.
- **The latest weeks.** In F2 and F4, accounts created less than seven days ago
  have not had their seven days yet, so the latest week reads low. In F5 every
  recent week does: a payment after a free month comes a month later.
- **Revoked `cxt login` tokens.** Revoking one deletes its row, so an account
  whose only CLI token was revoked shows `set_up_cxt` only through an upload
  token.
- **GitHub outside the connect flow.** Signing up or in with GitHub as the
  sign-in provider is not a connection. Only a connect request started from
  CXTHub is counted, and it is counted once GitHub sends the browser back,
  even if linking then failed.
- **Repository access through an organization or team.** Only a direct
  membership (`memberships`) counts as `joined_repository`.
- **A re-upload is not a return.** A later revision of the same session keeps
  its first time, so `came_back` needs another session.
- **What PayPal took.** The server keeps no list of payments.
  `reached_first_payment` says that the first payment fell due while the plan
  was running, not that it succeeded or was never refunded. A plan whose space
  was deleted and restored in its free month can count although PayPal moved
  its first payment to a later date. Revenue is in PayPal's own reports.
- **Custom contracts.** An enterprise that pays by invoice has a plan the
  operator recorded, which is not counted here.

Times are grouped by the day in Seoul, the same day the terms use.

### Consent and storage

- **No cookie, ever.** The SDK never writes one.
- **Until the visitor answers: nothing is stored.** `persistence` is
  `'memory'`: the anonymous identity lives in the page for one page load, and
  each page load is a new anonymous visitor.
- **After Decline: nothing is sent.** The SDK is not loaded. If it already runs
  in the page, or in another tab of the browser, it stops at once, and events
  it had not sent yet, failed requests it would try again and events of the
  page waiting for it are dropped (`runAnalytics` in `analytics.ts`,
  `setSending` in `posthog.ts`). Accepting later starts it again.
- **With consent: one anonymous ID in `localStorage`**, so that a funnel can
  span visits. `persistence` becomes `'localStorage'`; posthog-js keeps one
  entry, `ph_<project key>_posthog` (the random anonymous `distinct_id` and
  `$device_id`, and SDK bookkeeping), plus a companion in `sessionStorage` for
  the current visit. No URL, referrer or person property is stored there.
- **The choice** is kept in `localStorage` under `cxt.analytics-consent`
  (`granted` or `denied`). The banner (`ConsentBanner.tsx`, in English and
  Korean) says in short what is sent without an answer, what consent adds, how
  long it is kept and what Decline does, links to section 8 of the privacy
  policy, and offers Accept and Decline; the **Analytics choice** link at the foot
  of the home, pricing and legal pages, and in the terms' personal-data
  article, shows it again.
- **Withdrawing** (Decline after Accept) also switches back to `'memory'`,
  calls `posthog.reset()` for a new anonymous ID, and removes every `ph_*` and
  `__ph_*` key from `localStorage` and `sessionStorage`.
- **Takes effect at once.** posthog-js 1.458 migrates its stored properties
  when `persistence` changes through `set_config`
  (`PostHogPersistence.update_config`): memory to localStorage keeps the
  current anonymous ID and writes it; localStorage to memory clears the entry
  and its `sessionStorage` companion. Checked in a browser against a local
  capture endpoint: the same ID across reloads after Accept, no event and no
  `ph_` key after Decline, no banner and no event with Global Privacy Control.
  If an SDK update changes this, re-check it before relying on it.
- **No person.** `person_profiles: 'identified_only'`, and `identify` is never
  called, so no person profile exists and nothing is set on a person.
- **Do Not Track and Global Privacy Control are respected** (`respect_dnt`,
  which posthog-js applies to both): with either, nothing is sent, and the
  banner is not shown.
- **Clicks, heatmaps and the masked recording need the same consent** as the
  stored ID (see Clicks and heatmaps, and Masked session recording).
  Accepting turns them on in the page; declining turns them off at once.
- **Off:** page-leave events, exception capture, web vitals and (for a
  consenting visitor) clicks, heatmaps and the masked recording until the
  date above, surveys, product tours,
  conversations, web experiments, feature flags and remote configuration, the
  toolbar, URL fragments, referrer and campaign storage, and loading any script
  from PostHog (`disable_external_dependency_loading`).

### How it is enforced

`frontend/web/src/telemetry/analyticsScrub.ts` is a `before_send` allow-list:

- an event that is neither a page view, web vitals, a click or heatmap event
  nor listed in `events.ts` is dropped;
- click and heatmap events are dropped without consent; with it, they keep
  only tags and positions, the route template and heatmap points (see Clicks
  and heatmaps);
- recording batches are dropped without consent; with it, each rrweb event
  is rebuilt with masked text, layout attributes only and route templates (see
  Masked session recording);
- web vitals keep, for each listed metric, only its numbers, rating,
  navigation type and route template;
- an event is rebuilt from the listed SDK properties, with every address a
  route template;
- a product event keeps only the properties `events.ts` lists **for that
  event**, and only with a listed value; anything else (a name, a path, an
  identifier, a value of the wrong type) is dropped;
- nothing is set on a person (`$set`, `$set_once`, `$unset` are dropped).

`frontend/web/tests/analytics-scrub.test.ts` fails if `/alice/private-repo`, a
query value, a fragment, a title, an e-mail address or a property that is not
listed appears in what is sent; `analytics-web-vitals.test.ts` does the same
for web vitals and covers the start date; `analytics-interactions.test.ts`
does the same for clicks and heatmaps, and `analytics-replay.test.ts` for
recordings, with the SDK's masking bypassed; `analytics-consent.test.ts` covers
the choice and the privacy signals, and `analytics-decline.test.ts` that
nothing is loaded or sent after Decline. `e2e/analytics-trial.spec.ts` fills in
the form that starts a trial, with consent, turns the switch for advertising and
opens a page from "Where to begin", and fails if a click, a heatmap, a
recording or an answer leaves meanwhile, or if any request names that page,
those of error reports and timings included. `e2e/analytics-payload.spec.ts` runs the
app's PostHog setup in Chromium on a page full of private-looking text,
clicks, types, rage-clicks, dead-clicks, changes the page and moves to another
address through it, and fails if any of that text reaches the requests
(recordings included), if a click, heatmap or recording leaves without
consent, or if one leaves after consent is withdrawn. It also fails if any
request leaves after Decline, a waiting batch, a repeated request and those of
a page that is left included.

The Content Security Policy is unchanged: events go to the same PostHog host,
and no script is loaded from it.

In the PostHog project, turn on **Discard client IP data**: the SDK's `ip`
option no longer has an effect, and the address a request came from is stored
unless the project is told not to. GeoIP still fills `$geoip_*` with it on
(checked). Keep the project's transformation that drops every `$geoip_*`
property except the country and continent codes and names, the first
subdivision's code and name and the time zone (see Location).

## Operating the Sentry project

- Turn on **Prevent Storing of IP Addresses** in each project's settings. The
  SDKs infer none, but Sentry stores the address a request came from unless
  told not to.
- Keep **Data Scrubbing** and **Use Default Scrubbers** on. They are a third
  line behind the two above.
- Use an organization auth token, not a personal one, for
  `SENTRY_AUTH_TOKEN`, and rotate it if a build log may have shown it.

