# Enterprise identity and security delivery

Tracking: #144. No cloud deployment, paid billing or customer IdP activation.

## DNS domain verification

Enterprise owners manage domain claims from Enterprise settings. Administrators
can inspect them; members cannot. Create a challenge, publish the provided TXT
record at `_cxthub-verification.<domain>`, then verify it. Names are exact ASCII
DNS names (punycode is accepted), not URLs or wildcards. A verified parent does
not automatically verify a child, or vice versa.

Challenges last 24 hours. A successful DNS lookup creates a 30-day observation.
Renew by generating a new challenge and checking DNS again. The domain stays
verified until its original expiry while renewal is pending, so people can still
verify with the connection that uses it. Evidence they already have is bound to
the domain's revision, and both steps change it: generating the challenge and a
successful DNS check each require everybody to verify again. While Require SSO is
on, they are refused until they do. The server returns the current state and
deadlines. An expired observation is not ownership proof. Release removes the
active claim, refuses the same evidence and records an audit event; a fresh
challenge can be created later. Each Enterprise may hold at most 20 claims.

This verifies DNS control only. It does not claim that an email belongs to a
person, merge accounts, add members, grant repository access or activate SSO.
No public-domain discovery/login routing is enabled by these records.

DNS calls have a bounded timeout outside the identity transaction. Publication
then rechecks owner authority, the exact challenge/revision, expiry and another
Enterprise's unexpired claim. DNS failure or a stale editor cannot replace an
observation. Claim changes and their audit entries commit together. Simultaneous
owners on separate servers cannot acquire the same exact domain. A record in
DNS cannot replay an old request after rotation or release.

This feature requires PostgreSQL identity transactions. The development FS
adapter reports `domain_verification_unavailable` and does not simulate a global
claim using a process-local lock. Existing FS repository features are unchanged.
The API uses the configured system DNS resolver; DNS provider credentials and
automated DNS record creation are unnecessary. Test DNS responses are injected
through the outbound resolver port, never through a production bypass flag.

## OIDC browser verification

The API can configure an Enterprise OIDC provider and explicitly link an existing
CXTHub account to its signed issuer/subject. This is browser identity verification,
not a new unauthenticated sign-in method. Existing repository grants remain
authoritative; an owner can additionally require this verification for repository
access ([Require SSO and Require MFA](#require-sso-and-require-mfa)). [SCIM provisioning](#scim-provisioning) builds on these bindings.

Operator setup: set `CXT_IDENTITY_ENCRYPTION_KEY` in the API service environment
(or its private `.env`) to a cryptographically random, base64-encoded 32-byte key.
Preserve the same key across API replicas and restarts; keep it out of PostgreSQL,
frontend builds and the MCP environment. No key means the UI reports unavailable;
an invalid configured key fails API startup. Back up the key separately from the
database. Use the staged rotation procedure below; replacing the legacy key
in place makes existing encrypted connections and attempts unreadable.

An Enterprise owner first verifies a company domain, then opens **Identity** and
registers the displayed callback URL with the IdP. Enter the exact HTTPS issuer,
client ID, client secret and supported client authentication method. Configuration
checks discovery and does not assert that client credentials have successfully
logged in. A real authorization flow tests those credentials. Only public HTTPS
provider endpoints on port 443 are supported; private-network IdPs are rejected.

Members of the Enterprise or its organizations can verify their current browser,
and so can a person the enterprise's identity provider provisioned (see
[SCIM provisioning](#scim-provisioning)): their verification is kept only if its
subject is a provisioned identity's `externalId`.
The initial explicit account link requires a CXTHub login within 10 minutes.
Subsequent verification must return the same external subject; matching email
never merges accounts or replaces a binding. Reconfiguration changes the revision
and invalidates earlier session evidence. Disabling retains bindings/audit while
removing the active connection; it grants no access. Moving a binding to a new
external subject is not automatically supported.

Authorization uses S256 PKCE, nonce and `max_age=0`. Signed RS256/ES256 identity
tokens must match the exact issuer, audience/authorized party, nonce, expiry and
recent authentication time. Only `openid` is requested. Access, refresh and ID
tokens are discarded after verification. The server retains minimal issuer/subject
and authentication evidence, with encrypted client credentials and PKCE material.

The initiating browser session, connection revision and membership are rechecked
before state consumption and again after exchange. Concurrent callbacks exchange
only once. State consumption remains durable if the exchange fails; start again
instead of replaying a code. Binding, session evidence and audit commit together.
A different browser, CLI or MCP token gains no approval from this flow. Signed
`amr` values are retained as evidence; only an owner's explicit Require MFA list
turns specific values into a requirement.

The ID token must carry `auth_time`, no more than a minute before the
verification was started; without it the verification is refused. A connection
to a provider that does not send it can be saved, but verifies nobody:

- **Google is not supported over OpenID Connect today.** It sends `auth_time` only
  when asked for it in another way than `max_age`.
- **Microsoft Entra ID does not put `auth_time` into its ID tokens by default.** It
  is an optional claim. Whether adding it is enough has not been tried: the ID token
  may be issued more than a minute away from the sign-in it reports. Use SAML.

CXTHub asks the provider for a new sign-in (`max_age=0`, and ForceAuthn in SAML)
and checks the time the provider states. Whether the person really signed in again
depends on the provider.

Provider discovery, token and key requests have bounded time/body sizes. Every
network connection pins a validated public IP; environment proxies, redirects,
private-address exceptions and insecure issuer/signature bypasses are disabled.
Callback responses never echo provider errors/codes and prohibit caching/referrers.
Reverse-proxy operators must also avoid logging callback query strings.

### Checked providers

| Provider | OpenID Connect | SAML 2.0 |
| --- | --- | --- |
| Okta | not checked | local fixtures only |
| Microsoft Entra ID | refused by default, see above; otherwise not checked | local fixtures only |
| Google Workspace | not supported | not checked; people are expected to have to sign out of Google first |

None has been checked with a real tenant. The local OpenID Connect fixtures are of
a generic provider that always sends `auth_time`.

### When a verification is refused

The browser lands on a page that says what to do, in the person's language:

- The provider's sign-in is older than the request: sign out at the identity
  provider and start again.
- The login to CXTHub is older than ten minutes at a first link: sign in to CXTHub
  again, then start again.
- Anything else: start again, or ask an owner to check the connection.

The address of that page holds one of three fixed codes and, when it is known, the
Enterprise's ID, never what a provider sent. It is not known when an OpenID Connect
provider answers with an error, such as a cancelled sign-in, or when the answer
arrives in another browser. The page then leads to the person's enterprises. The API's log has one line for each refusal,
`identity verification refused: enterprise=<id> protocol=<oidc|saml> reason=<word>`,
with one of these words: `old_company_sign_in`, `no_sign_in_time`, `old_login`,
`provider_refused`, `malformed`, `unknown_attempt`, `invalid_proof`, `not_allowed`,
`changed`, `unavailable`, `internal`. It names no person, assertion or token.
Until a request leads to an attempt this server started, the line says
`enterprise=unknown`, because anybody can send such a request. These lines share an
allowance of 60 a minute for each process; more are not logged.

## CLI and MCP identity approvals

Enterprise **Identity → CLI and MCP identity approvals** lists only the current
browser user's live CLI credentials and individual MCP grants. Select a connection
you recognize after verifying this exact browser with OIDC or SAML within ten
minutes. One approval applies to one credential and one Enterprise. Matching email,
user, client name, token creation time or device label never transfers approval.
CLI selectors are random non-bearer IDs, not display hints or token hashes. Legacy
MCP credentials appear only after a successful refresh upgrade or fresh consent.

An owner can set **Maximum approval duration** from 1 to 24 hours (default 8).
Time starts at the provider's original signed authentication time. The browser's
original expiry, the target credential/grant expiry and any SAML
`SessionNotOnOrAfter` bound it further. Token refresh and repeated approval do not
renew authentication or extend that deadline. Changing the duration invalidates
previous evidence; it does not stretch existing approvals. A shorter credential
expiry captured at approval remains a bound even if the MCP grant later refreshes.

ID-token `exp` and SAML assertion/confirmation `NotOnOrAfter` govern initial
protocol acceptance, not the separately recorded authenticated session lifetime.
All protocol expiry checks still run. In SAML the pending, single-use browser
completion is also capped by the assertion deadline and two minutes. Only a fully
completed, verified flow creates usable evidence. Existing pre-0070 proofs have
no policy/domain provenance and require verification again; they are never
silently extended. The optional IdP session bound is retained independently.
See [OIDC Core §2](https://openid.net/specs/openid-connect-core-1_0.html#IDToken)
and [SAML Core §2.7.2](https://docs.oasis-open.org/security/saml/v2.0/saml-core-2.0-os.pdf).

Approval and audit commit atomically with fresh checks of browser ownership,
membership, identity binding, connection/policy revision, DNS observation and
target lifecycle. Reads recompute validity; they do not trust a stored `approved`
flag. Domain challenge renewal changes provenance and requires new verification.
Revoking an approval preserves the CLI/MCP credential, data, membership and audit.
Revoking the credential itself makes its approval unusable. Browser logout prevents
new approvals; it does not undo approvals already issued to separate credentials.

Apply migration 0070 before the compatible API/MCP binaries. This is PostgreSQL-only
and uses the shared identity transaction; the FS adapter reports unavailable.
No machine token/hash, external subject or bearer proof is returned to the UI.
The UI refreshes on focus, manual refresh and displayed deadlines, without a
periodic polling loop.

This is explicit verification evidence. It changes no repository role. While an
owner keeps Require SSO on, it is also what a CLI or MCP credential needs to reach
the Enterprise's repositories ([Require SSO and Require MFA](#require-sso-and-require-mfa)).
ACR/AMR are retained without inferring MFA. Customer IdP acceptance remains a
separate delivery step. No customer IdP or enforced policy is activated locally.

## Credential assessment and owner recovery preparation

`GET /enterprises/{id}/credential-assessment` evaluates the exact current
credential. Browser evidence, a CLI credential approval, and an MCP grant approval
share the same policy, connection, binding, domain and expiry checks. Refresh does
not renew approval. The REST boundary accepts browser/CLI credentials; the MCP
application boundary can use the same evaluator for an MCP access token. Refresh
tokens and raw identity-provider tokens are not assessment credentials.

Assessment alone is not authorization: it grants no role. Require SSO (below)
applies the same evaluator to repository operations. IP and session restrictions
are separate work. Recovery evidence is never interpreted as federation evidence
or membership. Ordinary role and repository permissions are unchanged.

Migration 0071 adds PostgreSQL-only recovery records. In Enterprise **Identity →
Owner recovery preparation**, a current Enterprise owner with an active browser
session and OIDC/SAML verification within the last ten minutes can:

1. Prepare a 256-bit random code. It appears once, and only its account/Enterprise-
   bound SHA-256 hash is stored. The unconfirmed draft expires after ten minutes
   or browser expiry, whichever comes first.
2. Save the code and re-enter it in the same browser. Confirmation atomically
   replaces the previous code; preparation alone leaves the previous code usable.
3. Replace or revoke the saved code after fresh verification. Revision checks
   reject stale editors in other browser windows.
4. Use the saved code during an identity-provider outage. This still requires an
   authenticated CXTHub browser session and current Enterprise ownership. It
   consumes the code exactly once and records recovery verification for this
   browser for at most ten minutes.

Recovery verification has exactly one use: the explicit identity repair command
that turns Require SSO off ([below](#require-sso-and-require-mfa)), which rechecks
ownership and the evidence inside its transaction and is audited. It passes no
repository gate and cannot turn a policy on or make it stricter. It does not
provide account login recovery when the owner cannot authenticate to CXTHub.

Code consumption, browser-bound recovery evidence and audit commit together under
the shared identity transaction. A server restart or another API replica cannot
replay the code. Audit failure rolls the operation back. Logout, session expiry,
code revocation/replacement and loss of ownership invalidate recovery evidence.
Removing and re-adding ownership cannot revive old codes. GET never returns codes
or hashes; secret responses are `no-store`. The browser keeps a newly prepared code
only in component memory, not persistent storage or React Query mutation data.

The main counterargument is that recovery can become a weaker alternate sign-in
path. This implementation requires an already authenticated owner plus a saved
high-entropy code and grants no repository access. External security notifications
and actual policy repair remain separate work. Recovery designs must retain this
narrow scope when enforcement is added; a global owner bypass is not acceptable.
See [NIST recovery guidance](https://pages.nist.gov/800-63-4/sp800-63b/events/) and
[OWASP MFA recovery guidance](https://cheatsheetseries.owasp.org/cheatsheets/Multifactor_Authentication_Cheat_Sheet.html).
These references inform the design; they are not a compliance certification.

Validation covers real signed OIDC callback → HTTP recovery, stale confirmation,
cross-browser and CLI rejection, code rotation, lease invalidation, concurrent
redemption and ownership loss across PostgreSQL connections, audit rollback,
credential assessment after MCP refresh/revocation, and browser UI transitions.
The positive UI cases use explicit transport fixtures; signed protocol and
transaction behavior are validated separately against PostgreSQL.

## Require SSO and Require MFA

An Enterprise owner turns these on in **Identity → Require SSO**. Owners and
admins see the policy; only owners change it (`GET`/`PUT
/api/v1/enterprises/{id}/access-policy`, migration 0198).

**What it enforces.** While Require SSO is on, every read and write of a
repository owned by one of the Enterprise's organizations needs a credential
whose [credential assessment](#credential-assessment-and-owner-recovery-preparation)
is `verified` for the Enterprise: this exact browser after OIDC or SAML
verification, or a CLI token or MCP connection approved under **CLI and MCP
identity approvals**. The check runs at every repository boundary:

- the REST routes of a repository's content (`/api/v1/repos/{id}/...`, which the
  CLI uses) and of a CXTHub repository (`/api/v1/repositories/{id}/...`), after
  the role check, for the credential that authenticated the request;
- transactional repository writes (sessions, notes, settings, secrets and every
  other write through the repository authority) inside their own transaction,
  so a caller that skipped the delivery check is still refused;
- MCP tools that read a repository, for the MCP access token of the call.

Anything else is refused with `403` and the error code `enterprise_sso_required`
(or `enterprise_mfa_required`), whose `details` carry `enterprise`, `reason` and
`verify_path` (`/enterprises/<slug>?tab=identity`). The web shows a banner with
that link, the CLI prints the full address on its server, and MCP tools answer
the same text. Refused for certain: upload tokens (no verification can be
approved for them), raw identity-provider tokens, another person's credential,
and anyone outside the Enterprise and its organizations, outside collaborators
with a direct repository role included (they cannot verify with the
Enterprise's provider). The check runs only after the role check, so a refusal
never tells someone without a role that a repository or policy exists. What an
anonymous visitor may do in a public repository is not refused; repository lists
and metadata lookups are not gated, so members still see what to verify for.
Personal repositories, and organizations outside an Enterprise, are unaffected.

Approval and verification stay bound to the exact credential, Enterprise,
connection revision, assurance policy revision and domain observation, so
reconfiguring OIDC or SAML, changing the maximum approval duration, renewing the
domain challenge or losing membership refuses the credential again until it is
verified or approved again. Evidence expires at its recorded deadline (at most
the maximum approval duration after the provider's signed authentication).

**Require MFA** (only with Require SSO): the owner lists the accepted signed OIDC
`amr` values and/or SAML authentication context classes, compared exactly
(`mfa` is not `MFA`). Evidence passes only when it carries one of them; nothing
else, such as the presence of `acr`, is read as MFA. The settings show the values
the owner's own verified sign-in carries, to choose from. At most 16 values each.

**Lockout guards.** Any change is made by an Enterprise owner with the exact
credential of the request, under the policy revision they read. The owner's own
credential must pass the policy being saved, so turning Require SSO or Require
MFA on, or narrowing the accepted values, cannot lock the editor out. While
Require SSO is saved on, at least one Enterprise owner must hold a saved
(confirmed) owner recovery code, the activating owner or another
(`owner_recovery_required` otherwise). During an identity-provider outage an
owner redeems that code in an authenticated browser and, within its ten-minute
window, turns Require SSO off; nothing else accepts recovery evidence. Turning
it off from a verified browser needs no recovery.

**Audit.** `enterprise.access_policy.sso_enabled`, `.sso_disabled` and
`.updated` (MFA changes) name the new policy revision;
`enterprise.recovery.policy_repaired` records a repair with recovery evidence;
`enterprise.access_policy.sso_denied` and `.mfa_denied` record a refusal with the
person as actor and the repository as target, at most once an hour per person,
Enterprise and reason across API replicas (and at most once a minute per
process before the database is asked), written outside the refused request's
transaction so that it survives its rollback. They reach audit export and
delivery like every Enterprise event. The MCP server's database account records
no Enterprise audit event: its refusals are refused, not audited.

**Plan lapse.** Turning a policy on or making it stricter is an Enterprise
setting and needs the Enterprise plan. If the plan lapses, the policy **stays
enforced** (the safer choice: a lapse never silently reopens repositories) and
OIDC/SAML sign-in, verification and approvals keep working, so members are not
locked out. Turning the policy off or relaxing it never consults the plan.

**Compatibility.** An Enterprise without a saved policy enforces nothing; each
repository request costs one indexed read. The FS
development adapter has no policy store and enforces nothing. An earlier release
does not enforce a saved policy: turn it off before rolling back.

## SAML browser verification

SAML uses the same API-only `CXT_IDENTITY_ENCRYPTION_KEY` and PostgreSQL identity
transaction boundary as OIDC. It links an existing, recently authenticated
CXTHub account. Neither protocol grants organization/repository membership;
Require SSO can make the verification mandatory for repository access. No customer
IdP is activated by this change.

An owner verifies the company domain, opens **Identity → Configure SAML**, and
registers the displayed entity ID and assertion consumer URL with the IdP. Paste
that provider's exact EntityDescriptor XML with its current signing certificates.
The API pins this metadata; it never downloads certificates or metadata from
assertion-supplied URLs. The owner must update metadata for IdP key rotation.
After saving, import CXTHub's public SP metadata into the IdP to trust our signed
AuthnRequests. Metadata updates preserve the SP key and change the connection
revision, invalidating previous proofs and outstanding requests.

The supported profile is SP-initiated HTTP Redirect request / HTTP POST response,
ForceAuthn, persistent NameID, and exactly one signed plaintext assertion. Issuer,
audience, recipient, destination and request ID must match exactly. Signed
responses must also validate; response signing never substitutes for assertion
signing. Only RSA/ECDSA SHA-256/384/512 signatures and SHA-256/384/512 digests are
accepted. Assertions require fresh authentication and must be unexpired at receipt
and completion. An assertion is accepted until the earliest of its `Conditions`
and `SubjectConfirmationData` `NotOnOrAfter` and ten minutes after its
`IssueInstant`: a provider that states a longer validity, such as Microsoft Entra
ID with an hour or more, does not extend that. Its ID is kept as used past that
time. The provider's entity ID may be an `https`, `http` or `urn` name (Okta's
default begins with `http`); it is compared exactly and never fetched. The
addresses the browser is sent to must be `https`. An authentication
context is retained without inferring that it proves MFA. IdP-initiated login,
transient/email subject identifiers, encrypted assertions, artifact binding,
metadata aggregates and single logout are not supported. Unsupported input fails
closed. XML size/depth, directives, duplicate IDs and ambiguous assertion shapes
are checked before signature verification. Inbound claims use private,
namespace-qualified types and are decoded from the verified assertion subtree.
Protocol attributes must be unqualified; foreign or duplicate identity fields
and nested scalar identities are rejected. Both response and assertion issuance
must be no more than 90 seconds old, with at most one minute of future clock skew.
The vulnerable inbound parser reported in
[GO-2026-6909](https://pkg.go.dev/vuln/GO-2026-6909) is not called. The existing
library remains responsible for outbound AuthnRequests and SP metadata; scanning
continues without vulnerability exceptions or module substitutions.

Cross-site POST cannot rely on the main SameSite=Lax cookie. The ACS endpoint
ignores cookie authority: it validates the signed response against a durable
request, atomically reserves the assertion ID, and stages a proof with a random,
one-use completion ticket for at most two minutes. A 303 redirect then requires
the exact initiating browser credential. Binding, session proof, consumption and
audit commit together after rechecking domain, connection revision, membership
and session. A separate browser or CLI/MCP credential gains no verification.
This exact ACS route is exempt from cookie-CSRF validation because it grants no
cookie authority. Other writes retain the existing Origin/header boundary.

Assertion receipt and completion survive API process restart. Replayed assertion
IDs and repeated callbacks cannot publish a second binding. Raw XML responses
and attributes are discarded. The database retains only identity/authentication
evidence, hashes of state/tickets and replay IDs. Callback pages are no-store and
no-referrer; operators must exclude callback query strings and form bodies from
proxy/access logs. SP signing keys are generated in the API, encrypted at rest,
and never returned. Certificates expire after three years; use the coordinated
signing lifecycle below before expiry. Encryption-key rewrap preserves signing
keys and certificates. Require SSO accepts SAML evidence like OIDC evidence; Require
MFA reads the retained `AuthnContextClassRef` only when the owner lists it.

The assertion must say when the person signed in (`AuthnInstant`), no more than a
minute before the verification was started. A provider that ignores ForceAuthn
reports the older sign-in of its own session, and the verification is refused: sign
out at the identity provider and start again. Google Workspace is expected to need
this; it is not checked with a real tenant.

Choose a Name ID that never changes for a person, such as an employee ID, not the
e-mail address. The account is linked to it: when it changes, the verification is
refused, and when an address is given to somebody else, so is the identity.

Local signed IdP fixtures exercise API/PostgreSQL, duplicate callbacks, wrong
browser, restart, replay and revocation. These fixtures do not replace acceptance
against a customer's real IdP configuration.

## Encryption key rotation and recovery

`CXT_IDENTITY_ENCRYPTION_KEYRING` is API/operator-only JSON with `active` and
`keys` fields. `keys` maps immutable IDs (1–48 ASCII letters, digits, `_`, `-`)
to independent random base64-encoded 32-byte keys; at most 16 IDs are supported.
`legacy` is reserved for `CXT_IDENTITY_ENCRYPTION_KEY`. Unknown fields, duplicate
JSON keys, missing active keys and invalid material fail startup without printing
the supplied configuration. Never put this value in MCP/frontend configuration,
command-line arguments, audit reasons or Git. A key ID is not a secret; its
material must never be replaced under the same ID.

The legacy-only setting remains compatible with existing `v1` ciphertext. A
keyring writer uses `v2`, authenticating its key ID together with the existing
tenant/revision or attempt purpose. An unknown ID, incorrect key, changed header
or ciphertext fails authentication. The rotation workflow never changes external
bindings, memberships, connection revisions, browser proofs or SP certificates.

Use this order for every API replica:

1. Back up PostgreSQL and the exact current keys separately. Rehearse restoring
   both in an isolated environment. Losing all copies of a required key cannot
   be repaired from ciphertext or account email.
2. Roll out keyring-capable code while retaining the legacy setting. Add the new
   key to every replica's read set, with `active` still `legacy`. For example,
   the configuration shape is `{"active":"legacy","keys":{"rotation-1":"<base64 key>"}}`;
   the placeholder is deliberately invalid. Verify every replica before step 3.
3. Change `active` to `rotation-1` on all replicas, retaining the old read key.
   Do not run rewrap while old binaries or old-only readers remain. Existing
   requests may have loaded old ciphertext and still need the old key.
4. Build `go build -tags postgres -o cxt-admin ./cmd/cxt-admin` from `backend`.
   Give this operator process the database DSN and exact API key configuration
   through its private environment. It does not load `.env` automatically or
   print configuration. Run `cxt-admin identity-keys` to inspect up to 100 values.
   Follow each returned `next` cursor with `--after` until `complete` is true.
   Inspection authenticates values but writes neither credentials nor receipts.
   It includes the secrets of deleted enterprises that can still be restored
   (`archived_...`), so use the migration credential: a key they need is counted
   as used, and applying reseals them.
5. Apply with `cxt-admin identity-keys --apply --operation rotation-1 --actor <operator-id> --reason <reason>`.
   Repeat using the returned cursor until complete. Each bounded page commits
   replacements and its audit receipt together. A failed page rolls back; earlier
   completed pages remain valid. If the outcome is unknown, retry the exact same
   operation/cursor/limit/actor/reason to retrieve its receipt. A changed request
   conflicts. No values, plaintext or ciphertext appear in the receipt.
6. Run a fresh inspection from the beginning after all writers have switched.
   New rows may have appeared behind an earlier cursor. `--enterprise <ep_id>`
   can limit a rehearsal or rollout, but that is not a global retirement check.
   Inspect all pages and all Enterprises before considering retirement.
7. Retain old keys while any replica, in-flight request, database backup or
   rollback version needs them. A zero old-key count proves only the inspected
   database view; it cannot certify replica state or backup retention. Remove a
   read key only after those independent conditions are verified. Restoring an
   older backup also requires restoring its matching keys before opening traffic.

The operator command requires the migrated schema. Its audit receipts are stored
in `identity_key_batches`; retries recover committed progress after process
restart. Inspection/apply includes OIDC client secrets, all retained OIDC PKCE
verifiers (including consumed attempts), SAML SP private keys, and the signing
endpoint URLs, signing keys (the replaced one too) and authentication headers
of audit sinks. Unreadable
material stops that page instead of silently omitting it. No deletion or automatic
key generation/retirement occurs. An unavailable backup is a recovery limitation,
not permission to discard a connection or bind a different identity.

## Audit log export

Enterprise owners and admins read the enterprise's audit log in the
**Audit** tab, newest first, loading older events with **Load more**. A
security tool collects the same log over the API, with a credential of one of
those people:

- `GET /api/v1/enterprises/{id}/audit/page?limit=N&cursor=C` answers one page
  (`limit` 1–500, default 100) and `next_cursor` for the next older page.
- `GET /api/v1/enterprises/{id}/audit/export` answers the same page as JSON
  lines (`application/x-ndjson`, not cached), with the next cursor in
  `X-Next-Cursor`. Repeat with that cursor until it is empty.

Pages are ordered by time and event ID, so events with the same time are
neither skipped nor repeated, and events written during an export shift no
later page. The cursor is bound to the enterprise: another enterprise's or an
organization's cursor is refused (422). Ownership or administration is
checked on every page.

The log holds the enterprise's own events: membership, organizations joining
and leaving, domains, OIDC and SAML connections and sign-ins, credential
approvals, owner recovery, and Require SSO changes and refusals. An organization's own log (its members, teams,
repositories and settings) is not included: an enterprise owner reads it only
after joining the organization, which both logs record, as before. Records
name IDs, actions and times only, never secrets, codes or provider tokens.
To have the log delivered to a SIEM as it is written, see
[Audit log delivery](#audit-log-delivery).
## Audit log delivery

An Enterprise owner names one HTTPS endpoint in **Settings → Audit log
delivery**, such as a SIEM's HTTP intake (Splunk HEC, Datadog logs, Sumo Logic
HTTP source), optionally with one header that authenticates to it (for example
`Authorization: Splunk <token>` or `DD-API-KEY: <key>`). Owners and admins see
how delivery goes; only owners change it, send a test batch or stop it.

- **What is sent:** the enterprise's audit events written after the endpoint
  was set, each as one JSON line (the line of the audit export), oldest first,
  in `POST` batches of at most 100 (`Content-Type: application/x-ndjson`).
  Earlier events are in the audit export.
- **At least once:** each event is put in the sink's outbox in the same
  statement that records it, and leaves it only when the endpoint answers 2xx.
  A batch may arrive again after a failure or a lost lease, and a retried
  batch may hold other events than the first attempt: deduplicate by each
  event's `id`. API replicas, and four workers in each, share the work through
  a lease on each sink, so a slow endpoint holds up only its own enterprise.
- **Signature:** every batch carries `X-CXTHub-Signature: t=<unix
  seconds>,v1=<hex HMAC-SHA256>`. `t` is the time the batch was sent; every
  attempt, a retry included, is signed again with its own `t`. The HMAC is
  computed over the ASCII digits of `t`, a `.`, and the exact body bytes; its
  key is the UTF-8 bytes of the whole signing key as shown, `cxtsink_` prefix
  included (no decoding). A receiver recomputes the HMAC, compares it in
  constant time with each `v1` value and accepts the batch if any matches, and
  refuses a `t` more than 300 seconds from its clock. `X-CXTHub-Delivery` (a
  random ID per attempt) and `X-CXTHub-Events` (the number of lines) are not
  signed: use them for logs only, never to deduplicate or to trust a count.
- **Signing key:** the server generates it; it is shown once, when the sink is
  created or the key replaced (**New signing key**). For 24 hours after a
  replacement each batch carries two `v1=` values, under the new key and the
  replaced one, so the receiver can switch keys within that day; then the new
  key alone signs.
- **Failures:** after a failed attempt (any status but 2xx, or no answer) the
  next waits 30 seconds, doubling to at most an hour, longer when the endpoint
  sends `Retry-After` (within the hour). After 10 failures in a row the sink
  shows **Failing**; delivery goes on. The settings page shows the events
  waiting (counted up to 1000, then "1000+"), the last delivery, and the last
  error as a short code (`http_error` with its status, `transport_failed`,
  `blocked_destination`, `invalid_destination`, `secret_unreadable`); the
  endpoint's answer is never stored or logged. A delivered test batch makes a
  waiting sink due at once.
- **Refused batches:** a batch the endpoint refuses with 413, 400 or 422 is
  halved and sent again at once, down to one event; the batch grows back,
  doubling, after each delivery. Audit lines have one shape, so an endpoint
  that refuses one usually refuses all (a wrong index, say): after a single
  event's third refusal, the event after it is sent alone. Only if the
  endpoint accepts that one is the refused event skipped: it leaves the
  outbox, stays in the audit log and its export, and the skip is recorded as
  `enterprise.audit_sink.event_skipped` (the event's ID) and logged for the
  operator. If the endpoint refuses that one too, nothing is skipped: the
  attempt counts as an ordinary failure and the oldest event is tried again.
- **Suspension:** a sink that has failed at least 10 times in a row and
  delivered nothing for 7 days is suspended at its next failure: the waiting
  events are dropped from the outbox, nothing new is queued, and every page of
  the enterprise says so to its owners and admins. The suspension is recorded
  as `enterprise.audit_sink.suspended` and logged for the operator; there is
  no e-mail. The audit log and its export keep every event. An owner resumes
  delivery by saving the sink again, after fixing the endpoint.
- **Removal:** stopping delivery drops the events not yet delivered; they are
  never sent, and stay in the audit log and its export.
- **Connections:** https only, no credentials in the URL, a host in ASCII (an
  internationalised name in its `xn--` form), no redirects followed, five
  seconds per request, and internal and reserved network addresses refused at
  every connection (`blocked_destination`), as for repository webhooks; behind
  NAT64 (`64:ff9b::/96`) or 6to4 the embedded IPv4 address decides. The
  development override `CXT_ALLOW_PRIVATE_WEBHOOK` does not apply to audit
  sinks.
- **Secrets:** the endpoint's URL (its path or query often carries a token),
  the header's value and the signing keys are sealed with the API's identity
  encryption key, bound to the enterprise and the sink's revision, the header
  also to the endpoint's origin (scheme, host and port), and rewrapped by
  `cxt-admin identity-keys` like the identity connections' secrets. None is
  ever returned. The page shows admins the endpoint's origin, and owners also
  a masked hint of its path: at most the first four characters of its first
segment (`/serv…/…?…`). A change may leave the URL
  empty to keep the endpoint. The stored header value is kept only while the
  origin stays the same: moving the endpoint to another host or port needs the
  header's value again (422 otherwise), so a stored credential is never sent
  to another host; so does another header name. Without the key (or on the
  FS development store) the page says delivery is unavailable. If the key
  that sealed the stored values is gone, the sink is replaced whole: the URL,
  the header's value, and a new signing key.
- **Plan:** creating or changing the sink needs the Enterprise subscription
  (402 otherwise). While the plan has lapsed, delivery goes on, and the sink in
  place may get new credentials (the same endpoint and header name); stopping
  it is always allowed.
- **Audit:** changes are recorded without values:
  `enterprise.audit_sink.configured` (the new revision),
  `.endpoint_changed` (the origin), `.header_changed` (the header's name),
  `.signing_key_rotated`, `.tested` and `.removed`.

Apply migration 0193 and run `schemas/db/runtime_rights/0193.sql` before the
compatible API starts: recording any enterprise audit event, SSO sign-ins
included, reads the sinks, so the API refuses to start while its database
account lacks those rights, and names the script. The worker runs in the API
process, which holds the identity key. The API is `GET` and `PUT
/api/v1/enterprises/{id}/audit-sink`, and `POST` `.../audit-sink/test` and
`.../audit-sink/remove`; changes, tests and removals are limited to 10 a
minute per account.

## Retention policy

An Enterprise owner sets a **retention period** for session content in
**Settings → Retention period**: a whole number of days from 30 to 3650. It
applies to the repositories of the enterprise's organizations (an enterprise
owns no repository itself), while they belong to one of them. Owners and
admins see the period, its last run and the legal holds; only owners change
them.

- **What "older than" means.** A session is past the period when its report
  was last uploaded longer ago than the period: the time its uploader's CLI
  last stored the report (`anchored_sessions.updated_at`, set by the first
  upload and by every replacement), not when the conversation began. A session
  that is still being uploaded is never past the period. A report kept after a
  replacement that dropped records is past the period when it was replaced
  longer ago (`replaced_at`). The cutoff is the moment of the run minus the
  period, in UTC.
- **What is deleted.** A session past the period is removed as a removal from
  the server removes it: its report, its commit links, summaries and open
  ranges, the reports of it kept after a replacement, and its conversation
  documents that no other report of the repository names (a document another
  report still names stays). The removal is remembered, with `system` as its
  remover, so no CLI uploads the session again until someone who may allow it
  does. The chunks of a deleted document are freed by the orphan chunk
  cleanup, and bodies kept in the object store (`CXT_DOCUMENT_STORAGE=s3`) are
  queued in `blob_remote_deletions` and deleted by its worker. Nothing is
  deleted by a table delete that skips these paths. Sessions spawned by a
  removed session that are still within the period stay. Commits, notes, the
  repositories and their settings stay.
- **Preview and confirmation.** **Count what would be deleted** counts, before
  anything is saved, the sessions and kept reports that would be deleted at
  the period's first run, and those kept under legal holds. Saving a period
  that deletes more than the one that applies now (a first period, or a
  shorter one) asks the owner to confirm with those counts; the API refuses it
  without `confirm: true` (400 `confirmation_required`).
- **Grace.** Such a period deletes nothing for 7 days after it is saved; until
  then the period that applied when it was saved still applies (none for a
  first period). Saving again within that week a period that deletes no more
  keeps the first deletion where it was. A longer period, or the same one,
  takes effect at once. Removing the period stops deletion at once; what was
  deleted stays deleted.
- **Legal hold.** An owner places a hold on any of the listed repositories.
  While held, no retention deletes what the repository holds (the
  enterprise's, nor the repository's own retention of replaced reports), and
  no one may remove a session of it (409 `legal_hold`). A hold belongs to the
  enterprise that placed it and holds while the repository belongs to one of
  its organizations. Deleting the repository, its organization or the
  enterprise is not blocked by a hold.
- **Runs and limits.** The worker takes one enterprise at a time under a
  10-minute lease, so API replicas and workers never run the same enterprise
  twice. A run removes at most 500 sessions, in batches of 50 with a pause
  between them, and purges the kept reports of at most 50 repositories, within
  2 minutes; an enterprise with more left runs again a minute later, one with
  nothing left an hour later, one with a failure 15 minutes later. A session
  that cannot be removed is left for the next run and does not stop the
  others. The worker runs where the other maintenance runs: in the API process
  (`cxtd serve`) without external workers, else in `cxt-worker`.
- **Plan.** Saving a period that deletes more needs the Enterprise
  subscription (402). Removing or lengthening the period, and placing or
  releasing holds, never do. A period in place keeps deleting while the plan
  has lapsed, as the owner set it.
- **Audit.** `enterprise.retention.set` (the days, the previous period and
  when the period takes effect), `enterprise.retention.removed` (the revision),
  `enterprise.retention.hold_placed` and `.hold_released` (the repository's
  ID), and, by `system`, `enterprise.retention.run` for each run that deleted
  or failed something, with counts only:
  `days=90 sessions=12 replaced_reports=3 repositories=2 failed=0`. Runs that
  delete nothing are not recorded. No session, document or name is recorded.

The API is `GET` and `PUT /api/v1/enterprises/{id}/retention`, `POST
.../retention/preview`, `.../retention/remove` and `.../retention/holds`.
Apply migration 0201 and run `schemas/db/runtime_rights/0201.sql` before the
compatible API starts; see
[Upgrading to 0201](DATABASE_MIGRATIONS.md#upgrading-to-0201).
## IP allowlist

An Enterprise owner keeps a list of networks in **Settings → IP allowlist**.
While it is on, every repository read and write on a repository of one of the
enterprise's organizations — on the web, with `cxt` and through MCP — from an
address outside the list is refused with 403 `enterprise_ip_not_allowed`. The
web, `cxt` and MCP turn it into a message that names the address the server
saw and says what to do (connect from an approved network, or ask an
enterprise owner); `cxt` reports it as `network_not_allowed` (exit code 4) to
automation. Owners and admins see the list and the address CXTHub sees for
their browser; only owners change it.

- **The list:** IPv4 and IPv6 networks in CIDR form, or single addresses (a
  /32 or /128), at most 100, each with an optional one-line description. The
  server masks host bits and keeps the shortest form (`203.0.113.77/24` is
  stored as `203.0.113.0/24`) and drops duplicates. An IPv4 address written in
  IPv6 form (`::ffff:203.0.113.7`), in the list or in a request, is that IPv4
  address. Zones (`fe80::1%eth0`) and networks wholly inside private, loopback,
  link-local, shared (100.64.0.0/10), unique-local or multicast ranges are
  refused: no client of the service is seen there. A network that matches
  every address (`0.0.0.0/0`, `::/0`) is refused unless the owner confirms it
  (422 `ip_allowlist_allow_all` until then), and the confirmation is recorded.
  A list that is on holds at least one network.
- **What it covers:** every route that names a repository the caller may
  reach: its sessions, documents, notes, summaries, pushes and uploads (the
  role-guarded `/api/v1/repos/{id}/...` routes), `cxt` push-origin waits after
  a Git push, settings and secrets, and the signed-in routes under
  `/api/v1/repositories/{id}/...` (settings, members, invitations, transfers,
  notifications, storage, setting requests, team access); and every MCP tool
  call on such a repository. It applies to people's browser sessions, CLI
  credentials, MCP tokens, upload tokens and break-glass reads alike, after
  the ordinary role check, so a caller who may not see a repository learns
  nothing more. Uploads from cloud machines (CI, hosted agents) come from their
  provider's addresses: list those too, or they are refused.
- **What it does not cover:** reads that a public repository gives everyone
  (anyone can make them from anywhere; writes to a public repository are still
  covered); lists of repositories and a repository's public profile (its name
  and description), so a refused member sees which repository refused and why;
  GitHub's webhooks and the GitHub App's own calls, which come from GitHub, not
  from people; PayPal's webhooks; repositories outside the enterprise's
  organizations, personal ones included. Enterprise settings pages stay
  reachable from any address so owners and admins can see why access fails,
  but the list itself can be changed only from inside it (below).
- **Lockout guard:** saving a list that is on and leaves out the saving
  owner's current address — or saving it from an address the server cannot
  determine — is refused with 409 `ip_allowlist_lockout`. The owner can add
  their address (the page offers it), or confirm the list, which is accepted
  only when the owner holds a saved [owner recovery
  code](#credential-assessment-and-owner-recovery-preparation): their way back
  if their network changes. The confirmed save is recorded with the address.
- **Recovering when the owner's network changes:** while a list is in force,
  a save from an address outside it is refused (403
  `enterprise_ip_not_allowed`), whoever sends it. The one exception is an
  owner repair session: the owner redeems their saved recovery code in
  **Identity → Owner recovery preparation**, and for at most ten minutes that
  browser session (not another browser, not a CLI or MCP credential) may save
  the list. The code is consumed; the change is recorded as
  `enterprise.ip_allowlist.repaired` with the address. Another owner inside
  the network can also fix the list. There is no global or operator bypass in
  the product: an enterprise whose every owner lost both their network and
  their recovery code needs the operator to change the database row, which is
  outside the product and not audited by it. Owners of an enterprise without
  OIDC or SAML cannot prepare a recovery code, so they cannot confirm a list
  without their own address at all.
- **Plan:** turning a list on needs the Enterprise subscription (402
  `enterprise_subscription_required`). Changing or turning off a list in place
  does not, so a lapsed plan never strands a restriction nobody may lift; the
  list keeps being enforced while the plan has lapsed.
- **Audit:** `enterprise.ip_allowlist.enabled`, `.disabled` or `.changed`
  (the new revision), `.allow_all_confirmed` (the revision),
  `.lockout_confirmed` and `.repaired` (the address), and `.denied` (the
  account and the address, or `unknown`). Refusals are recorded at most once
  per account and address every ten minutes, on all API replicas together.
  The MCP server's database account is read-only: its refusals are refused
  and logged by the server, but not recorded in the audit log.
- **Failure:** a list that cannot be read refuses the request (503
  `ip_allowlist_unavailable`) rather than letting it through. The FS
  development store keeps no lists: the page says the server cannot, and
  nothing is restricted.

### Which address counts

The address is decided once per request, the same way by the API and the MCP
server, under a trusted-proxy rule set by the operator:

- `CXT_TRUSTED_PROXY_HOPS` is the number of proxies in front of the server
  (0, the default, for none). Each proxy appends the address that connected to
  it to `X-Forwarded-For`, so with N proxies the client's address is the Nth
  entry from the right (all header lines joined in order). Entries further
  left were written by the client and are never read, so a client cannot choose
  its address by sending the header.
- **Two paths.** One count cannot be right for a server that is reached both
  through the web (browser, Vercel's rewrite, then the server's own proxies)
  and directly (`cxt`, MCP clients and webhooks at the API's and MCP server's
  own names, or anyone at their platform names). With
  `CXT_WEB_PROXY_SECRET` set, a request that carries that secret in the
  `X-CXT-Web-Proxy` header is read under `CXT_WEB_PROXY_HOPS`, and every other
  request is direct and read under `CXT_TRUSTED_PROXY_HOPS`, the smaller
  count. Vercel sets the header on its rewrites, and the
  [Cloudflare Worker](../deploy/CLOUDFLARE.md) on what it forwards, replacing any copy a
  browser sent. A direct client does not know the secret, so an entry it
  writes itself is never read, and the servers' own names need not be closed.
- A header with another value, or more than one, leaves the address
  undetermined, and so do Vercel's own headers (`X-Vercel-*`) without the
  secret: under the direct count that address would be Vercel's, shared by
  every visitor of the web. Someone who forges either only refuses themselves.
- `CXT_WEB_PROXY_SECRET` holds one secret, or two separated by a comma while one
  replaces the other; each is 32 to 256 letters, digits, hyphens or
  underscores. They are compared in constant time, and the API and the MCP
  server take the header off every request before anything logs, reports or
  handles it. While `CXT_WEB_PROXY_HOPS` is unset, requests through the web are
  undetermined. Without `CXT_WEB_PROXY_SECRET` one count holds for every
  request, as before.
- The counts are measured, not assumed: see [Setting the client address for IP
  allowlists](../deploy/RENDER.md#setting-the-client-address-for-ip-allowlists).
- The connecting address must be a trusted proxy: one in
  `CXT_TRUSTED_PROXY_CIDRS` (a comma-separated list), or by default in the
  private, loopback, link-local and shared ranges. A request connecting from
  anywhere else did not come through the proxies; its connecting address is
  the client's.
- A chain shorter than N, an entry that is not an IP address, or an address
  that no client of the public service has (private, loopback, link-local,
  shared, unique-local) leaves the address undetermined. An enabled list
  refuses an undetermined address. This is the safe failure of a count that
  ends at a proxy inside the platform. A proxy with a public address, such as
  Vercel's, cannot be told from a client that way: a count that ends at it would
  let "add my address" add the proxy and let everyone in, which is why the web
  has a count of its own.
- An invalid setting stops the API and the MCP server at start, as do a web
  count without a secret and a web count not above the direct one.
- The rule holds only if each count is not higher than the number of proxies
  that really stand on its path: with a higher one the server reads an entry
  the client wrote. The operator checks this with a made-up entry before an
  enterprise turns a list on.
- **When the platform changes its proxies.** `CXT_PRIVATE_PROXY_HOPS` is how many
  of the proxies, nearest to the server, have a private address (0 is a number
  too; unset checks nothing). The entries after the client's must then be public
  addresses followed by exactly that many private ones, on both paths. If the
  platform takes one of its inner proxies away or adds one, addresses become
  undetermined and lists refuse, instead of reading what the client wrote or a
  proxy's address. A public proxy that goes, such as a CDN, is not noticed: the
  client's own address stands in its place. The number must be less than both
  counts, and changes nothing while a count is unset.

The anonymous request allowance keeps its own rule and still never reads
forwarding headers.

## SCIM provisioning

An Enterprise's identity provider provisions people over SCIM 2.0
([RFC 7643](https://www.rfc-editor.org/rfc/rfc7643.html),
[RFC 7644](https://www.rfc-editor.org/rfc/rfc7644.html)). Owners and admins find
it in **Settings → SCIM provisioning**; only owners create and revoke tokens.

**What a provisioned identity is.** The provider creates an identity (a SCIM
User) with a `userName` and an `externalId`: the provider's subject for the
person. It is not an account and grants nothing by itself. A CXTHub account is
linked to it only through the existing verification: when the account's OIDC
or SAML binding in this Enterprise has a verified subject equal to
`externalId`. **Matching e-mail or user name never links an account or creates
a binding**, as for OIDC and SAML. While the identity is active its linked
account is a member of the Enterprise (role member; an account that already
holds a role keeps it). An identity whose subject is already bound links at
once; otherwise the person opens the join page (`/enterprises/<slug>/join`,
shown in settings), signs in to CXTHub and verifies with OIDC or SAML there.
Anyone signed in may start that verification while the Enterprise has an
active identity without an account; it is kept only if the verified subject
is one of those identities, otherwise it is rolled back and leaves no binding.
One account links to at most one identity per Enterprise, and an identity to
one account.

**Deprovisioning.** `active: false` (PATCH or PUT) or DELETE removes the linked
account's access in this Enterprise, in the same transaction as the change and
its audit events:

- its memberships in the Enterprise's organizations, with their teams, and its
  direct grants on those organizations' repositories, so REST, the CLI and MCP
  no longer reach them (organization audit `organization.member.removed`, with
  the token in the reason);
- its membership in the Enterprise (and its owner recovery code);
- the same in what was deleted in the Enterprise and can still be restored
  ([Deleting and restoring](REPOSITORY_ORGANIZATIONS.md#deleting-and-restoring));
  a deleted repository it created goes to another owner
  (`enterprise.scim.deleted_repository_moved`);
- its CLI and MCP identity approvals for the Enterprise
  (`enterprise.credential.revoked` for each).

The account, its personal repositories, its data, its sessions and tokens, and
its OIDC/SAML binding stay; nothing is deleted. Three things are kept on
purpose and recorded as `enterprise.scim.deprovision_kept`: the last owner of
the Enterprise, the last owner of an organization, and the creator of a
repository in one of its organizations (creator access is not a grant to
remove; transfer the repository). Settings show what a deactivated identity's
account still holds, so an owner can resolve it. Reactivation gives back the
Enterprise membership only; organization memberships are given again by their
owners ([SCIM Groups](#scim-groups) do not give any yet). An identity whose `externalId`
changes is deprovisioned from its old account and relinked by the new subject.

**Tokens.** A token (`cxtscim_` and 64 hexadecimal digits) is shown once; only
its SHA-256 hash is stored. An Enterprise holds at most five unrevoked tokens,
each with a name, its creator, its creation and last use (recorded at most once
a minute) and, once revoked, who revoked it. A revoked token never works again,
including a request it authenticated a moment before: every write rechecks the
token in its transaction. A token works only for its own Enterprise's base
URL. Creating a token needs the Enterprise subscription (402); tokens in place
keep provisioning and deprovisioning while the plan has lapsed, and revoking is
always allowed. Token changes are recorded as `enterprise.scim.token_created`
and `.token_revoked`.

**The service.** The base URL is `<origin>/api/v1/scim/v2/enterprises/<enterprise ID>`:

- `Users`: list (`filter` with `userName eq`, `externalId eq` or `id eq`;
  `startIndex`, `count` up to 100), create, get, replace (PUT), PATCH (`add`,
  `replace`, `remove`; with or without a path, all operations or none) and
  DELETE. `userName` is unique without regard to case, `externalId` exactly;
  a repeat answers 409 `uniqueness`.
- `Groups`: see [SCIM Groups](#scim-groups).
- `ServiceProviderConfig`, `ResourceTypes` and `Schemas` describe exactly
  that: patch, filter and ETags supported; bulk, sort and password change not.
- Kept attributes: `userName`, `externalId`, `active`, `displayName`, `name`
  (`formatted`, `givenName`, `familyName`) and `emails`, for display only.
  Other attributes (the enterprise extension, roles, a password) are accepted
  and ignored. `userName` and `externalId` cannot be removed.
- Every resource carries `meta.version` and an `ETag` (`W/"<n>"`); PUT, PATCH
  and DELETE honour `If-Match` (412 when it names another version).
- Errors use the SCIM error format (`application/scim+json`, `status`,
  `scimType`). Bodies are `application/scim+json` or `application/json` up to
  64 KiB (413 beyond). Each Enterprise's service takes 600 requests a minute
  (429 with `Retry-After`). Every resource, discovery included, needs the
  token; session cookies are ignored. Any other resource answers 404.

Audit events (never attribute values): `enterprise.scim.user_provisioned`,
`.user_updated`, `.user_deactivated`, `.user_reactivated`, `.user_deleted`,
`.user_linked`, `.member_added`, `.deprovisioned` and `.deprovision_kept`, with
the token (`scim:<token ID>`) as the actor; a link made by a verification names
the account. A provisioned identity without an account counts as no seat.

**Deleting the Enterprise** ends its SCIM tokens in the same transaction; a
SCIM request running then answers 401 and writes nothing. What else its
identity provider and its settings left stays in the database until the
Enterprise is [restored or deleted for
good](REPOSITORY_ORGANIZATIONS.md#deleting-and-restoring): the provisioned
identities (names, e-mail addresses and links), its groups and who is in them,
the tokens' names and hashes, the IP allowlist and its refusal records, the
retention period and the legal holds. None of it has any effect meanwhile, and
the same person can be provisioned into another Enterprise.

The Enterprise's audit log stays: who did what and when, with the IDs of
accounts, tokens and identities, never an attribute of a provisioned person.
The enforced sign-in policy and the times of its refusals (account IDs only)
stay with the deleted Enterprise's row; they apply to nothing.

This is PostgreSQL-only (the FS development store reports SCIM unavailable).
Apply migration 0200 and run `schemas/db/runtime_rights/0200.sql` before the
compatible API starts; the API refuses to start without those rights, because
every OIDC or SAML verification reads the provisioned identities.

### SCIM Groups

The provider may also send its groups and who is in them (RFC 7643 §4.2).
A group gives access only where an owner mapped it: see [What a group gives
access to](#what-a-group-gives-access-to). Until then it changes nothing for the
people in it.

`Groups` under the same base URL, with the same token, errors, ETags and
allowance as `Users`:

- list (`filter` with `displayName eq`, without regard to case, `externalId eq`
  or `id eq`; `startIndex`, `count` up to 100), create, get, replace (PUT),
  PATCH and DELETE. `displayName` is unique in the Enterprise without regard
  to case, `externalId` exactly; a repeat answers 409 `uniqueness`.
- PATCH takes `add` and `replace` of `displayName`, `externalId` and
  `members`; `remove` of `members[value eq "<id>"]`, of the `members` its
  value lists, or of `members` without a value (everyone). All operations of a
  request or none; repeating what is already so changes nothing.
- A PUT keeps what its body leaves out, so a rename that does not list the
  members does not empty the group; `"members": []` does.
- A member is the `id` of a `User` of this service: provision people before
  their groups. A value that is not one, or a group as a member, answers 400
  and changes nothing. For nested groups, let the provider send the people.
- `excludedAttributes=members`, or `attributes` that do not name `members`,
  leaves the members out of any answer. Excluding only a part of them
  (`members.display`) does not.
- At most 1,000 groups an Enterprise (403 beyond), 5,000 members a group,
  1,000 operations a PATCH and 1 MiB a body. A page of the list ends before
  it holds more than 20,000 members in all; read on from `startIndex` plus
  `itemsPerPage`.

A deactivated identity stays in its groups for as long as the provider says so;
a deleted one leaves them. A deleted Enterprise keeps its groups unused. Audit
events: `enterprise.scim.group_created`, `.group_updated` (name or
`externalId`), `.group_members_changed` (how many joined and left) and
`.group_deleted`, with the group's ID and never its name. Apply migration 0206
and run `schemas/db/runtime_rights/0206.sql` before the compatible API starts;
the API refuses to start without those rights.

**Checked with local fixtures only**, written from the two providers'
documentation: the requests Okta and Microsoft Entra ID send. No real Okta or
Entra tenant has been connected to `Groups`, and Google Workspace has not been
checked at all.

### What a group gives access to

An Enterprise owner who also owns an organization of it maps a group to that
organization, and to one of its teams if they choose. Everyone in the group
whose provisioned identity is active and linked to an account, and who is a
member of the Enterprise, becomes a **member** there. A group never makes or unmakes an owner, admin or maintainer,
and direct repository roles are not touched. A preview says first how many
people a mapping adds, or how many lose access when it is removed.

- **By hand wins.** A membership someone gave by hand is never ended by a
  group. A role changed by hand makes the membership one given by hand.
- **The last source.** A membership a group gave ends when no mapped group
  gives it any more: the person leaves the last such group, the group or the
  mapping is deleted, or the identity is deactivated. Leaving an organization
  ends the person's teams there, those given by hand included.
- **A deactivated identity gets nothing** from any group until it is active
  again. An identity linked later gets its groups' access with the link.
- **Nor does someone removed from the Enterprise.** When an admin removes a
  person from the Enterprise by hand, what groups gave them ends, although the
  provider still lists them. Added again, they get it back.
- **Not removed by hand.** While a mapped group gives a membership, removing
  the person answers 409 `managed_by_group`: take them out of the group or
  remove the mapping.
- **A lapsed plan** stops new mappings (402). Existing ones go on giving and
  ending access, and can be removed.
- A deleted team turns its mappings into mappings of the organization alone.
  An organization that leaves the Enterprise loses its mappings and keeps its
  people, as given by hand; the answer and the audit event say how many
  people of groups that is. A mapping to a deleted organization stays in the
  database and gives nothing.
- A group has at most 20 mappings.

**When a change ends access by mistake.** The settings list each change of the
last 30 days that gave or ended access; changes of one group by one actor
within an hour are one, because some providers send a request per person. An
owner can restore what a change ended in one step, teams given by hand
included, for the organizations they own. The provider's next synchronization
does not end them again: a restored membership stays while no mapped group
gives it. Once a group gives it again, the group manages it again and ends it
when the person leaves. People who are members already, whom the company
deactivated, who are no longer in the Enterprise, or whose team or
organization is gone are skipped and counted. For a GitHub team, so are people
who left the organization by themselves or unlinked their GitHub account; an
active SCIM token does not keep the others out. A change that is still taking
effect answers 409 until it is done. In the settings one button repeats the
request until everything is back and shows how far it came; after a reload it
goes on from there when asked. When one change ends the access of 20
people or more, the Enterprise's owners and admins get an e-mail, if the server
sends e-mail. It goes out once nothing was added to the change for 5 minutes;
because a change takes in new requests for an hour, that can be a little over
an hour after it began. What follows the e-mail is another change.

**Who stayed behind.** A person whose role was changed by hand stays when their
last group stops giving the membership. The settings list them with the group
and the time, until an owner removes or keeps them.

**Large changes take effect in steps.** A change of up to 100 people is one
transaction with the provider's request. A larger one is stored first and
settled in further short transactions, those who lose access first; until their
turn people keep the access they had, although `Groups` already answers the new
members. The request goes on with it for 5 seconds and the API's background
worker finishes it. With 5,000 people, three mappings and a database held to a
tenth of a CPU, that took about 40 seconds, and no step held the lock that all
identity changes share for longer than 1 second (storing the change itself:
1.5 seconds). An undo works in the same steps: when its answer says `more`, the
caller repeats the call. There, everything that change ended (20,000
memberships) was back after 12 calls and a minute.

Audit: the Enterprise's log records `enterprise.group.mapping_created`,
`.mapping_removed`, `.access_changed` (the group, the change and how many
memberships each step gave and ended), `.access_restored`, `.stay_kept` and
`.stay_removed`. Each
organization's log names every person who got or lost a membership
(`organization.member.updated`, `.removed`, `team.member.updated`, `.removed`)
with the group, mapping and change as the reason, and
`organization.group_mapping.created` and `.removed`.

Apply migration 0207 and run `schemas/db/runtime_rights/0207.sql` before the
compatible API starts. Owners map groups, undo changes and settle who stayed
behind under **Access by groups** in the Enterprise's settings; the e-mail links
to the changes there (`/enterprises/{slug}?tab=settings#group-changes`).
**Checked with local fixtures only**, as `Groups` above.

### Identity provider setup

`externalId` must be the subject your OIDC or SAML connection asserts for the
person. Check one person end to end before provisioning everyone: provision
them, open the join page as them, and see the identity become **Linked**.

**Okta** (SCIM 2.0 app integration):

1. In the app integration's **General** tab enable SCIM provisioning. Under
   **Provisioning → Integration** set the SCIM connector base URL to the base
   URL from CXTHub settings, the unique identifier field to `userName`, the
   provisioning actions to push new users and profile updates, and the
   authentication mode to HTTP header with the CXTHub token as the bearer
   token. **Test Connector Configuration** reads `ServiceProviderConfig` and
   lists users.
2. Under **Provisioning → To App** enable Create Users, Update User Attributes
   and Deactivate Users.
3. Map `externalId` to the subject the connection sends. With CXTHub's OIDC
   connection to the same Okta org that is the Okta user ID,
   `user.getInternalProperty("id")`; with SAML it is the value configured as
   the persistent Name ID.
4. To send groups, also enable **Push Groups** among the provisioning actions,
   then choose the groups in the **Push Groups** tab. Okta sends only the
   people the app is assigned to.

**Microsoft Entra ID** (enterprise application, automatic provisioning):

1. Set **Provisioning → Admin credentials**: Tenant URL is the base URL from
   CXTHub settings, Secret Token is the CXTHub token. **Test Connection** looks
   up a random `userName`.
2. In **Mappings → Provision Microsoft Entra ID Users**, map `userPrincipalName`
   to `userName`, keep the default `Switch([IsSoftDeleted], ...)` mapping to
   `active`, and map `objectId` to `externalId` (the default maps
   `mailNickname`, which no protocol subject carries).
3. Use CXTHub's SAML connection for these people, with the Name ID
   (unique user identifier) set to `user.objectid` in the persistent format.
   Entra's OIDC `sub` is pairwise per application and is not the `objectId`,
   so an OIDC verification of an Entra identity does not match `objectId`.
4. Entra sends `active` as the strings `"True"` and `"False"` in PATCH and
   capitalises operations (`Replace`); both are accepted.
5. To send groups, keep **Mappings → Provision Microsoft Entra ID Groups** on
   with `displayName` as the matching attribute, and assign the groups to the
   application. Entra sends the direct members of an assigned group, not those
   of a group inside it. Two groups with one name: the second answers 409.

Not supported yet: access from groups (mapping a group to an organization or a
team), bulk operations, sorting, and attributes beyond those above. Customer IdP
acceptance remains a separate step; the protocol is tested with local fixtures
of the requests Okta and Entra send.

## Remaining implementation slices

The credential foundation now persists a separate MCP authorization per consent,
retains its identity through rotation, and revokes that authorization on refresh
reuse. CLI credentials already have individual stored token hashes. These are
identifiers, not IdP verification or MFA proof. The explicit approval flow above
can attach recent browser evidence to one of these credentials. Issuance and refresh
never copy evidence automatically. See [MCP lifecycle](MCP.md#authentication-and-authorization)
and [OAuth refresh security](https://www.rfc-editor.org/rfc/rfc9700.html#section-4.14.2).

Required SSO, required MFA and the IP allowlist are enforced ([Require SSO and
Require MFA](#require-sso-and-require-mfa), [IP allowlist](#ip-allowlist)). What
is implemented and what remains, by slice:

1. Policy-enforced sign-in is implemented: Require SSO asks for a recent
   verification by the Enterprise's provider. The coordinated SP signing
   lifecycle is implemented too; additional SAML profiles require their own
   interoperability coverage.
2. The external issuer/subject is bound to an explicitly authenticated existing
   account, never on a matching email alone, and credential-specific
   authentication time and MFA evidence reach API, CLI and MCP authorization.
3. SSO and MFA are enforced at reads and transaction-time writes: Require MFA is
   enforced under Require SSO, from the provider's signed claims. One browser's
   verification does not authorize other long-lived tokens, and a recoverable
   owner is required before the policy is turned on. The IP allowlist is
   enforced too; the hosted service offers it, with [the proxies on both paths
   measured](#which-address-counts).
4. SCIM Users are implemented ([SCIM provisioning](#scim-provisioning)): atomic
   PATCH with ETags, deprovisioning that never removes the last owner and
   advertises only supported operations. [SCIM Groups](#scim-groups) are kept;
   mapping them to organizations and teams remains.
5. Retention and durable security-audit delivery are implemented (see
   [Retention policy](#retention-policy) and
   [Audit log delivery](#audit-log-delivery)). Retention defaults preserve
   data: nothing is deleted until an owner saves a period, and billing
   counters never authorize deletion. A restore window for removed sessions
   is not implemented; recovery is from backups.

Protocol references: [OIDC Core](https://openid.net/specs/openid-connect-core-1_0.html),
[SAML profiles](https://docs.oasis-open.org/security/saml/v2.0/saml-profiles-2.0-os.pdf),
[SCIM protocol](https://www.rfc-editor.org/rfc/rfc7644.html). Local protocol fixtures
are required; customer IdP interoperability remains a separate acceptance step.

## SAML request signing lifecycle

Enterprise owners can rotate the SP signing key in **Identity → SAML → Request
signing certificate**. The server reports the current and alternate certificate's
SHA-256 fingerprint, validity dates and expiry state (including a 90-day warning).
Private keys are generated by the API and never returned to the browser.

1. **Prepare new certificate** creates one encrypted alternate key. The current
   key continues signing; public SP metadata advertises both certificates, each
   in its own signing KeyDescriptor. Preparation can be canceled without changing
   the active key. No automatic timer switches or removes keys. Neither ends what
   people verified, their approved CLI and MCP credentials or a sign-in under way:
   these rest on the provider's certificates, not on ours. Activating, restoring
   and retiring end all of them, and so does saving the configuration.
2. Import the updated metadata into the customer's IdP and configure it to trust
   both certificates. The owner must explicitly confirm this before **Activate
   new certificate**. Publishing metadata does not prove the IdP imported it.
3. Activation signs subsequent requests with the new key and retains the previous
   key for rollback. Complete **Verify with SAML** in the same browser. Only the
   authenticated completion of a sign-in begun after the activation records the
   roundtrip; merely receiving an assertion, another credential or a replay
   cannot do so.
4. Before retirement, **Restore previous certificate** returns to the old signer
   if its certificate is still valid and cancels this rotation. It also removes
   the unsuccessful new key from current configuration. To retry, prepare a new
   rotation and update the IdP again. If the previous certificate has expired,
   rollback is rejected; update IdP trust and complete the new flow instead.
5. After a successful roundtrip, **Retire previous key** explicitly removes the
   old private key and certificate from current configuration/metadata. Keep
   independently required backups. Retirement removes the rollback option.

A successful response demonstrates interoperability for that browser flow. It
does **not** prove that the IdP requires request signatures; that provider policy
must be checked independently. No customer IdP is configured during development.

Every lifecycle action checks the owner and editor revision within the identity
transaction and commits its audit together with the state. Failed audit/storage
rolls back the entire transition; stale concurrent requests cannot replace a key.
All transitions invalidate previous attempts/proofs by changing the connection
revision. A current-revision verification mark is saved atomically with browser
binding, attempt consumption and audit. Replays cannot mark a new rotation tested.

IdP metadata can be repaired during rollover: it preserves both SP keys and their
rotation identity while changing the connection revision and clearing the old
verification mark. This avoids lockout if the IdP changes trust mid-rotation.
The metadata endpoint and configuration repair allow an expired SP certificate
so a replacement can be published. New signed login requests still reject expired
or not-yet-valid active certificates. Key-pair validation is never skipped.

Encryption inspection/rewrap includes the prepared or previous alternate key in
`sealed_alternate_key`. Apply schema migration 0068 and deploy the updated operator
with the API before using rollover. An older operator cannot inventory this new
column and must not be used to decide encryption-key retirement. Coordinated
replica rollout, database/keys backup and restore rules remain unchanged.

Reference: [OASIS Metadata Interoperability Profile](https://docs.oasis-open.org/security/saml/Post2.0/sstc-metadata-iop.html)
permits publishing future signing keys for rollover. Customer-specific metadata
import/caching and signature-enforcement settings still require acceptance.
