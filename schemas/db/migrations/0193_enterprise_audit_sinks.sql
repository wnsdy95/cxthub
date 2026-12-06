-- 0193: delivery of an enterprise's audit log to an external sink. An
-- enterprise owner names one HTTPS endpoint (a SIEM's HTTP intake, such as
-- Splunk HEC or Datadog's), optionally with one header that authenticates to
-- it; the server sends the enterprise's audit events there in batches of JSON
-- lines, each batch signed with HMAC-SHA256 under a key the server generated
-- and showed the owner once.
--
-- Run schemas/db/runtime_rights/0193.sql right after this migration and
-- before starting the API of this release: recording any enterprise audit
-- event, SSO sign-ins included, reads enterprise_audit_sinks, so that API
-- checks its account's rights on both tables at start and refuses to start
-- without them.
--
-- enterprise_audit_sinks holds the endpoint and its delivery state. The
-- endpoint's URL (its path or query often carries a token), the header's
-- value and the signing keys are sealed with the API's identity encryption
-- key (CXT_IDENTITY_ENCRYPTION_KEY or its keyring), bound to the enterprise
-- and the sink's revision, the header also to the endpoint's origin, and take
-- part in cxt-admin identity-keys rotation. Only the origin (scheme, the
-- host in lower-case ASCII, and the port) and a masked hint of the path are
-- kept in clear, for display.
-- revision changes with every configuration change. previous_secret signs
-- along with the new key for a day after the key is replaced.
--
-- A delivery holds a lease (lease_id, lease_until) so that one API replica
-- sends an enterprise's batch at a time; failures, failing_since,
-- next_attempt and the last_* columns record the backoff and what the
-- endpoint last answered. batch_limit shrinks when the endpoint refuses a
-- batch as too large or malformed, and rejections counts the refusals of a
-- single event. After three, refused_event names it and the event after it
-- is sent alone: the refused event is skipped only if the endpoint accepts
-- that one; otherwise the endpoint is at fault and the count starts again. A
-- sink failing for 7 days, at least 10 times in a row, is suspended
-- (suspended_at): nothing more is queued for it until an owner saves it
-- again.
--
-- enterprise_audit_outbox names the events still to deliver. The row is
-- written in the same statement as the audit event, while the enterprise has
-- a sink that is not suspended, and deleted once the endpoint has accepted it
-- (at least once: a batch may be delivered again after a failure or a lost
-- lease). Removing or suspending the sink deletes its outbox; the events stay
-- in the audit log and its export.
CREATE TABLE enterprise_audit_sinks (
    enterprise_id          TEXT        PRIMARY KEY REFERENCES enterprises (id),
    revision               TEXT        NOT NULL CHECK (revision ~ '^as_[0-9a-f]{32}$'),
    origin                 TEXT        NOT NULL CHECK (origin ~ '^https://[][a-z0-9.:-]+$' AND length(origin) <= 300),
    url_hint               TEXT        NOT NULL CHECK (length(url_hint) <= 64),
    sealed_url             TEXT        NOT NULL CHECK (sealed_url <> ''),
    header_name            TEXT        NOT NULL DEFAULT '' CHECK (header_name ~ '^([A-Za-z0-9!#$%&''*+.^_`|~-]{1,64})?$'),
    sealed_header          TEXT        NOT NULL DEFAULT '',
    sealed_secret          TEXT        NOT NULL CHECK (sealed_secret <> ''),
    sealed_previous_secret TEXT        NOT NULL DEFAULT '',
    previous_secret_until  TIMESTAMPTZ,
    failures               INTEGER     NOT NULL DEFAULT 0 CHECK (failures >= 0),
    failing_since          TIMESTAMPTZ,
    next_attempt           TIMESTAMPTZ NOT NULL,
    batch_limit            INTEGER     NOT NULL DEFAULT 100 CHECK (batch_limit BETWEEN 1 AND 100),
    rejections             INTEGER     NOT NULL DEFAULT 0 CHECK (rejections >= 0),
    refused_event          TEXT        NOT NULL DEFAULT '',
    suspended_at           TIMESTAMPTZ,
    lease_id               TEXT        NOT NULL DEFAULT '',
    lease_until            TIMESTAMPTZ,
    last_attempt_at        TIMESTAMPTZ,
    last_delivered_at      TIMESTAMPTZ,
    last_status            INTEGER,
    last_error             TEXT        NOT NULL DEFAULT '' CHECK (last_error ~ '^[a-z0-9_]{0,64}$'),
    created_by             TEXT        NOT NULL CHECK (btrim(created_by) <> ''),
    created_at             TIMESTAMPTZ NOT NULL,
    updated_at             TIMESTAMPTZ NOT NULL,
    CHECK ((header_name = '') = (sealed_header = '')),
    CHECK ((sealed_previous_secret = '') = (previous_secret_until IS NULL))
);

CREATE INDEX enterprise_audit_sinks_due ON enterprise_audit_sinks (next_attempt) WHERE suspended_at IS NULL;

CREATE TABLE enterprise_audit_outbox (
    event_id      TEXT        PRIMARY KEY REFERENCES enterprise_audit_events (id),
    enterprise_id TEXT        NOT NULL REFERENCES enterprise_audit_sinks (enterprise_id) ON DELETE CASCADE,
    created_at    TIMESTAMPTZ NOT NULL
);

CREATE INDEX enterprise_audit_outbox_order ON enterprise_audit_outbox (enterprise_id, created_at, event_id);
