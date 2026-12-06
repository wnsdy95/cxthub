-- 0189: delivery of an enterprise's audit log to an external sink. An
-- enterprise owner names one HTTPS endpoint (a SIEM's HTTP intake, such as
-- Splunk HEC or Datadog's), optionally with one header that authenticates to
-- it; the server sends the enterprise's audit events there in batches of JSON
-- lines, each batch signed with HMAC-SHA256 under a key the server generated
-- and showed the owner once.
--
-- enterprise_audit_sinks holds the endpoint and its delivery state. The
-- header's value and the signing key are sealed with the API's identity
-- encryption key (CXT_IDENTITY_ENCRYPTION_KEY or its keyring), bound to the
-- enterprise and the sink's revision, and take part in cxt-admin
-- identity-keys rotation. revision changes with every configuration change.
-- A delivery holds a lease (lease_id, lease_until) so that one API replica
-- sends an enterprise's batch at a time; failures, next_attempt and the last_*
-- columns record the backoff and what the endpoint last answered.
--
-- enterprise_audit_outbox names the events still to deliver. The row is
-- written in the same statement as the audit event, while the enterprise has
-- a sink, and deleted once the endpoint has accepted it (at least once:
-- a batch may be delivered again after a failure or a lost lease). Removing
-- the sink deletes its outbox; the events stay in the audit log.
CREATE TABLE enterprise_audit_sinks (
    enterprise_id     TEXT        PRIMARY KEY REFERENCES enterprises (id),
    revision          TEXT        NOT NULL CHECK (revision ~ '^as_[0-9a-f]{32}$'),
    url               TEXT        NOT NULL CHECK (url ~ '^https://[^[:space:]]+$' AND length(url) <= 2048),
    header_name       TEXT        NOT NULL DEFAULT '' CHECK (header_name ~ '^([A-Za-z0-9!#$%&''*+.^_`|~-]{1,64})?$'),
    sealed_header     TEXT        NOT NULL DEFAULT '',
    sealed_secret     TEXT        NOT NULL CHECK (sealed_secret <> ''),
    failures          INTEGER     NOT NULL DEFAULT 0 CHECK (failures >= 0),
    next_attempt      TIMESTAMPTZ NOT NULL,
    lease_id          TEXT        NOT NULL DEFAULT '',
    lease_until       TIMESTAMPTZ,
    last_attempt_at   TIMESTAMPTZ,
    last_delivered_at TIMESTAMPTZ,
    last_status       INTEGER,
    last_error        TEXT        NOT NULL DEFAULT '' CHECK (last_error ~ '^[a-z0-9_]{0,64}$'),
    created_by        TEXT        NOT NULL CHECK (btrim(created_by) <> ''),
    created_at        TIMESTAMPTZ NOT NULL,
    updated_at        TIMESTAMPTZ NOT NULL,
    CHECK ((header_name = '') = (sealed_header = ''))
);

CREATE INDEX enterprise_audit_sinks_due ON enterprise_audit_sinks (next_attempt);

CREATE TABLE enterprise_audit_outbox (
    event_id      TEXT        PRIMARY KEY REFERENCES enterprise_audit_events (id),
    enterprise_id TEXT        NOT NULL REFERENCES enterprise_audit_sinks (enterprise_id) ON DELETE CASCADE,
    created_at    TIMESTAMPTZ NOT NULL
);

CREATE INDEX enterprise_audit_outbox_order ON enterprise_audit_outbox (enterprise_id, created_at, event_id);
