-- Enforced Enterprise identity policy: Require SSO, and Require MFA with the
-- signed OIDC amr values or SAML authentication context classes an owner
-- accepts. require_sso repeats the record's field so that the repository
-- authorization read, which runs on every repository request, joins only the
-- policies that enforce something. Rows go with their Enterprise.
CREATE TABLE enterprise_access_policies (
    enterprise_id text PRIMARY KEY REFERENCES enterprises(id) ON DELETE CASCADE,
    require_sso boolean NOT NULL DEFAULT false,
    record jsonb NOT NULL,
    CHECK (record->>'enterprise_id' = enterprise_id),
    CHECK ((record->>'require_sso')::boolean = require_sso)
);
CREATE INDEX enterprise_access_policies_enforced_idx
    ON enterprise_access_policies(enterprise_id) WHERE require_sso;

-- When a person's refusal under the policy was last written to the
-- Enterprise audit log, for each reason ('sso' or 'mfa'), so that repeated
-- refusals are audited at most once an hour across API replicas.
CREATE TABLE enterprise_access_denials (
    enterprise_id text NOT NULL REFERENCES enterprises(id) ON DELETE CASCADE,
    user_id text NOT NULL REFERENCES users(id),
    reason text NOT NULL CHECK (reason IN ('sso', 'mfa')),
    recorded_at timestamptz NOT NULL,
    PRIMARY KEY (enterprise_id, user_id, reason)
);
