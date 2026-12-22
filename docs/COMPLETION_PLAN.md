# Enterprise identity and security completion

Baseline: `0f9ffcf`, 2026-09-28. Tracking: #144 and #288.
Cloud provisioning/deployment and paid billing activation are excluded. The
existing repository, organization and Enterprise authority boundaries remain.

## Delivery and acceptance

**Enterprise identity and security.** Add interoperable SAML/OIDC connection
and verified-domain identity binding, SCIM with source-aware deprovisioning,
enforced MFA/IP/session policies and last-owner recovery. Add auditable
retention/deletion/restore controls and security audit delivery. Configuration
alone must never claim enforcement. Existing users, manual grants and unrelated
organizations must survive identity changes. Local protocol/IdP fixtures are
required; actual customer/provider credentials remain a separate verification.

Each logical change gets focused failure-path tests, affected full checks, a
signed PR and green CI. Record measured limitations rather than treating local
tests as cloud certification. Preserve user data and existing Git/provider hooks.

## Design review constraints

- Enterprise membership is not private repository access. Identity federation
  cannot merge accounts merely because emails match, or silently remove manual
  grants. A tenant must not lock out its last recoverable owner.
- Retention defaults preserve data. Policy controls and deletion mechanisms are
  tested with synthetic data; enabling deletion for live data requires a concrete
  policy selected by the administrator. Billing counters never authorize deletion.

## Status

- Enterprise IdP: use local protocol fixtures unless a customer IdP is supplied.
- Enterprise domain verification now has a PostgreSQL transaction boundary,
  owner-managed DNS challenges, audited release and an administration UI.
  Race tests cover competing tenants, owner revocation, rotation and release
  during DNS lookup. This grants no identity or repository authority. Remaining
  federation, provisioning and enforcement slices are in ENTERPRISE_IDENTITY.md;
  the overall Enterprise identity/security plan is not complete.

- OIDC browser verification adds encrypted provider credentials, PKCE/nonce,
  durable single-use attempts and explicit issuer/subject binding to the initiating
  browser session. Existing membership and repository access do not change.
  Mandatory SSO, SAML, CLI/MCP assurance renewal and security policies are not yet
  enabled; detailed boundaries are recorded in ENTERPRISE_IDENTITY.md.

- OIDC PR #304 merged after nine green CI checks.

- SAML browser verification (#307) is implemented with pinned metadata, signed
  requests/assertions, durable replay records and a browser-bound two-step
  callback. Local PostgreSQL and signed protocol fixtures are under validation.
  It is not mandatory SSO, SCIM, policy enforcement or customer IdP acceptance.

- SAML PR #308 merged after nine green CI checks. Browser verification does not
  enable mandatory SSO, CLI/MCP assurance, MFA/IP/session enforcement or
  customer IdP activation.

- Enterprise encryption-key lifecycle #312 adds staged read/write keys and a
  transactional, auditable operator rewrap workflow. It merged in #313 after
  nine green checks. No live IdP or key configuration was activated. Mandatory
  policy, credential assurance, SCIM, retention and security delivery remain
  outstanding.

- SAML signing lifecycle #315 adds owner-confirmed preparation/activation,
  current-revision browser verification before retirement, cancellation and valid
  previous-key rollback. IdP trust repair preserves both keys and resets verification.
  Expired SP certificates do not prevent publishing recovery metadata. Alternate
  keys participate in operator encryption rewrap. No customer IdP or mandatory
  policy is enabled.
- SAML signing lifecycle merged in #316 after nine green CI checks; migration
  0068 belongs to it. No live identity configuration was changed.
- Enterprise prerequisite #320 fixes MCP refresh relationships before credential
  assurance is added: one grant per consent, stable identity through rotation,
  committed replay revocation and audit, separate legacy-token handling, and no
  cross-device SSO inference. This does not enable mandatory SSO/MFA, SCIM,
  retention or external security-audit delivery. Those remain implementation work.
- Prerequisite #320 shipped in #321; independent API/MCP processes use the shared
  PostgreSQL grant state.
- Credential-assurance work #322 adds explicit per-Enterprise CLI/MCP approvals,
  exact browser/credential binding, a revisioned 1–24 hour lifetime (default 8),
  and audit in the identity transaction. Protocol-envelope validity and recorded
  session life are distinct; SAML IdP session limits still apply. Refresh preserves
  original authentication and cannot renew approval. API/UI expose server-computed
  state and non-bearer selectors. Mandatory policy enforcement and recoverable-owner
  activation remain the next security boundary; this feature alone does not
  restrict repository reads/writes or declare SSO/MFA enforced.

- Identity prerequisite #328 adds a shared credential assessment and owner recovery
  preparation/confirmation/redemption. Browser, CLI and MCP evidence keep their
  separate identities and lifetimes. Recovery is one-use, browser-bound, audited
  and invalidated on ownership loss, with no repository or SSO grant. This is not
  mandatory SSO/MFA enforcement or working policy repair: the next slice must
  apply assessment to protected reads/writes and wire narrowly scoped identity
  repair commands with safe last-owner activation. SCIM, retention, external
  security-audit delivery and live customer-provider acceptance remain open.

## Remaining Enterprise slices — deferred (2026-12-06)

On 2026-12-06 the owner deferred the slices below until a customer needs
them. Since then all but SCIM Groups (5) and the restore window of 7 have been
built: Require SSO and Require MFA, which is enforced under Require SSO
(migration 0198), the IP allowlist (0199), SCIM Users (0200) and retention
(0201). There was no report-only step. The list is kept as the plan it was. Taken
up the same day in their own pull requests, and not repeated here: the
enterprise audit log's paged read and export, invoice contracts, and delivery
of the audit log to an HTTPS sink.

Each step is one pull request that ships on its own, smallest first. The
migration names are placeholders: take the next free number when the work
starts.

1. **Access policy, report-only** (M): a per-enterprise record of required
   SSO, the accepted MFA claim values and the IP allowlist (CIDRs). The
   request context carries the credential and the client address. The client
   address comes from a trusted-proxy setting such as
   `CXT_TRUSTED_PROXY_HOPS`; without the setting, an allowlist cannot be
   turned on. The policy records the requests it would refuse and refuses
   nothing. Migration `NNNN_enterprise_access_policies`.
2. **Enforce SSO and MFA** (L): at repository reads and writes over REST, the
   CLI, MCP and Git. Owner recovery codes become the narrow repair path, and
   the last owner is never locked out. No migration. API, MCP and workers
   deploy together; no maintenance window.
3. **Enforce the IP allowlist** (S–M): at the same points. No migration.
4. **SCIM Users** (L): `/scim/v2` Users, ServiceProviderConfig and Schemas, a
   token per enterprise, and a "provisioned" source on membership.
   Deprovisioning removes only what the IdP granted. Migration
   `NNNN_enterprise_scim`.
5. **SCIM Groups** (M–L): groups mapped to organization and team membership.
   The `Groups` service and its tables are built (migration
   `0206_identity_groups`, see
   [SCIM Groups](ENTERPRISE_IDENTITY.md#scim-groups)). So is the server part
   of what they give access to (migration `0207_identity_group_access`, see
   [What a group gives access
   to](ENTERPRISE_IDENTITY.md#what-a-group-gives-access-to)): mappings, access
   given by hand stays, a change can be undone for 30 days, and people a group
   left behind are listed. Next: its settings page. Then GitHub teams and SAML
   group attributes as further sources of the same groups.
6. **Retention preview** (M): the policy and what it would delete; it deletes
   nothing. Migration `NNNN_enterprise_retention`.
7. **Retention deletion** (L): tombstones, a restore window and a purge
   worker. Migration `NNNN_retention_tombstones`. **Needs a maintenance
   window**: migrations run in one transaction (no `CONCURRENTLY`), so the
   index on the session tables blocks writes while it is built.

Slices 6 and 7 shipped together in migration 0201 (see
[Retention policy](ENTERPRISE_IDENTITY.md#retention-policy)): a preview,
confirmation and 7-day grace before the first deletion, legal holds, and a
leased, bounded worker that removes sessions through the removal of a session.
It adds no index on the session tables and no tombstones: a removed session is
remembered, and recovery is from backups; a restore window remains open.

An enforced policy keeps enforcing after the Enterprise plan lapses; only
changes to it are refused, and SSO sign-in is never blocked by a lapse.

Owner decisions as they were put on 2026-12-06, with the recommendation first.
What was built is described in [Enterprise identity](ENTERPRISE_IDENTITY.md).

1. **What "required SSO" means.** Keep the CXTHub sign-in and also require a
   recent company-IdP verification before the enterprise's repositories open,
   as GitHub does; rather than make the IdP the only sign-in.
2. **Who it covers.** Members of the enterprise's organizations. Outside
   collaborators on a single repository are exempt.
3. **MFA.** Trust the IdP's MFA claim; the owner picks the accepted ACR/AMR
   values. CXTHub's own MFA (codes or passkeys) would be a separate, large
   slice.
4. **IdPs to accept first.** Okta and Microsoft Entra ID, then Google
   Workspace for SSO only (it offers no SCIM for custom apps).
5. **SCIM.** Users first, then Groups. Deprovisioning removes IdP-granted
   access and CLI/MCP approvals, and never deletes the CXTHub account or its
   data. A provisioned person counts as a seat only once linked.
6. **Retention.** It may delete conversations and session reports only. It is
   off by default, turned on per enterprise by an owner, at least 30 days, with
   a preview first and a 30-day restore window. It never deletes the audit log,
   which is kept at least one year.
7. **Client address.** The server trusts the client address that Vercel and
   Render forward, with the hop count set by the operator; until it is set, the
   IP allowlist cannot be turned on. As built, the web and direct paths have a
   count each, and an unset count refuses rather than blocks turning a list on
   (see [Which address counts](ENTERPRISE_IDENTITY.md#which-address-counts)).
