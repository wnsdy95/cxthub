-- 0187: a person who may not change a setting of a repository or an
-- organization asks the people who may, by e-mail.
--
-- A setting_change_requests row is one ask: who asked (requester_id), which
-- setting of which repository or organization (kind, target_id, setting), the
-- value asked for, and when. organization_id is the organization of the
-- target (empty for a personal repository): requests are counted per target
-- and per organization to limit them. record holds the whole request, the requester's
-- note included, as the server reads it back. A request changes nothing; it
-- stays as the record of the ask, so no account deletes from the table.
--
-- A setting_change_emails row is the e-mail that tells one recipient of a
-- request about it, queued in the same transaction as the request and sent by
-- the same worker loop as invitation e-mail (state, next_attempt and record
-- as in invitation_emails). The recipient's address is in record only, never
-- in an answer to the requester.
--
-- Both tables are new and empty: the migration takes no lock on an existing
-- table, rewrites nothing and runs in milliseconds at any database size.
CREATE TABLE setting_change_requests (
    id           TEXT        PRIMARY KEY CHECK (id ~ '^scr_[0-9a-f]{32}$'),
    kind         TEXT        NOT NULL CHECK (kind IN ('repository', 'organization')),
    target_id    TEXT        NOT NULL CHECK (btrim(target_id) <> ''),
    organization_id TEXT     NOT NULL DEFAULT '',
    requester_id TEXT        NOT NULL CHECK (btrim(requester_id) <> ''),
    setting      TEXT        NOT NULL CHECK (btrim(setting) <> ''),
    value        TEXT        NOT NULL CHECK (btrim(value) <> ''),
    created_at   TIMESTAMPTZ NOT NULL,
    record       JSONB       NOT NULL
);
CREATE INDEX setting_change_requests_target ON setting_change_requests (kind, target_id, created_at);
CREATE INDEX setting_change_requests_organization ON setting_change_requests (organization_id, created_at)
    WHERE organization_id <> '';

CREATE TABLE setting_change_emails (
    request_id   TEXT        NOT NULL REFERENCES setting_change_requests (id),
    recipient_id TEXT        NOT NULL CHECK (btrim(recipient_id) <> ''),
    state        TEXT        NOT NULL CHECK (state IN ('queued', 'sending', 'retrying', 'accepted', 'attention', 'cancelled')),
    next_attempt TIMESTAMPTZ NOT NULL,
    record       JSONB       NOT NULL,
    PRIMARY KEY (request_id, recipient_id)
);
CREATE INDEX setting_change_emails_recipient ON setting_change_emails (recipient_id);
CREATE INDEX setting_change_emails_due ON setting_change_emails (next_attempt, request_id, recipient_id)
    WHERE state IN ('queued', 'retrying', 'sending');
