-- 0200: SCIM 2.0 provisioning for an enterprise (RFC 7643, RFC 7644).
--
-- Run schemas/db/runtime_rights/0200.sql right after this migration and
-- before starting the API of this release: completing an OIDC or SAML
-- verification reads enterprise_scim_users (a verified subject that an
-- identity provider provisioned joins the enterprise), so that API checks its
-- account's rights on both tables at start and refuses to start without them.
--
-- enterprise_scim_tokens holds the bearer tokens an enterprise owner creates
-- for the identity provider. A token is shown once; only its SHA-256 hash is
-- kept. A revoked token stays listed (revoked_at, revoked_by) and never works
-- again. last_used_at records the last request it authenticated, at most once
-- a minute.
--
-- enterprise_scim_users holds the people the identity provider provisioned:
-- a provisioned identity, not an account. external_id is the identity
-- provider's subject for the person, user_name the provider's user name
-- (unique per enterprise without regard to case, as RFC 7643 defines it).
-- record keeps the other attributes the provider sent (display name, name,
-- e-mail addresses) for display only: no attribute, e-mail included, ever
-- links an account. linked_user_id names the CXTHub account whose OIDC or
-- SAML binding in this enterprise has that same subject; it is set only by
-- such a verified binding. The account is a member of the enterprise only
-- while the identity is active. version counts changes (the resource's ETag).
-- deprovisioned_at records the last time an identity's access was removed.
--
-- Both tables are new and empty: no existing row is changed and no lock is
-- taken on an existing table.
CREATE TABLE enterprise_scim_tokens (
  id text PRIMARY KEY CHECK (id ~ '^scimtok_[0-9a-f]{32}$'),
  enterprise_id text NOT NULL REFERENCES enterprises(id),
  token_hash text NOT NULL UNIQUE CHECK (token_hash ~ '^tkh_[0-9a-f]{64}$'),
  name text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
  created_by text NOT NULL,
  created_at timestamptz NOT NULL,
  last_used_at timestamptz,
  revoked_at timestamptz,
  revoked_by text,
  CHECK ((revoked_at IS NULL) = (revoked_by IS NULL))
);
CREATE INDEX enterprise_scim_tokens_enterprise ON enterprise_scim_tokens (enterprise_id, created_at);

CREATE TABLE enterprise_scim_users (
  id text PRIMARY KEY CHECK (id ~ '^scimu_[0-9a-f]{32}$'),
  enterprise_id text NOT NULL REFERENCES enterprises(id),
  external_id text NOT NULL CHECK (length(external_id) BETWEEN 1 AND 512),
  user_name text NOT NULL CHECK (length(user_name) BETWEEN 1 AND 256),
  user_name_key text NOT NULL CHECK (user_name_key = lower(user_name)),
  active boolean NOT NULL,
  record jsonb NOT NULL,
  version bigint NOT NULL CHECK (version > 0),
  linked_user_id text REFERENCES users(id) ON DELETE SET NULL,
  linked_at timestamptz,
  deprovisioned_at timestamptz,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  UNIQUE (enterprise_id, external_id),
  UNIQUE (enterprise_id, user_name_key),
  UNIQUE (enterprise_id, linked_user_id)
);
CREATE INDEX enterprise_scim_users_list ON enterprise_scim_users (enterprise_id, created_at, id);
