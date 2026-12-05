-- 0180: an organization joins an enterprise by request and acceptance.
--
-- Joining used to need one account that owned both the enterprise and the
-- organization. Now either side asks (an owner of the enterprise, or an owner
-- of the organization) and the other side answers (any owner of it); the side
-- that asked may cancel. Only an acceptance joins them, with the checks a
-- join made before (the organization is in no other enterprise, and the
-- enterprise's policy admits it). Leaving is not a request: an owner or admin
-- of the enterprise removes an organization, which then has the Free plan.
--
-- A row is one request. status is pending until it is accepted, declined,
-- cancelled by the side that asked, or found past expires_at (seven days
-- after created_at) and marked expired. An organization and an enterprise
-- have at most one pending request between them, which the partial unique
-- index enforces however two requests arrive; one enterprise's request does
-- not keep another from asking, so that asking tells nothing of the
-- organization's other requests. asked_by is the side that asked. resolved_by is the
-- account that accepted, declined or cancelled it. record holds the whole
-- request as the server reads it back.
--
-- It changes no row and destroys nothing.
CREATE TABLE enterprise_join_requests (
    id              TEXT        PRIMARY KEY CHECK (id ~ '^ej_[0-9a-f]{32}$'),
    enterprise_id   TEXT        NOT NULL REFERENCES enterprises (id),
    organization_id TEXT        NOT NULL REFERENCES organizations (id),
    asked_by        TEXT        NOT NULL CHECK (asked_by IN ('enterprise', 'organization')),
    status          TEXT        NOT NULL CHECK (status IN ('pending', 'accepted', 'declined', 'cancelled', 'expired')),
    created_by      TEXT        NOT NULL CHECK (btrim(created_by) <> ''),
    resolved_by     TEXT        NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL,
    expires_at      TIMESTAMPTZ NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL,
    record          JSONB       NOT NULL,
    CHECK (expires_at > created_at),
    CHECK (updated_at >= created_at),
    CHECK ((status IN ('accepted', 'declined', 'cancelled')) = (resolved_by <> ''))
);

-- One open request between an organization and an enterprise.
CREATE UNIQUE INDEX enterprise_join_requests_one_pending ON enterprise_join_requests (organization_id, enterprise_id) WHERE status = 'pending';

-- The requests an enterprise or an organization sent and received, read by
-- the owners of either side.
CREATE INDEX enterprise_join_requests_enterprise ON enterprise_join_requests (enterprise_id, updated_at);
CREATE INDEX enterprise_join_requests_organization ON enterprise_join_requests (organization_id, updated_at);
