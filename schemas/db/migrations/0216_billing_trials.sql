-- 0216: free trials of the paid plans.
--
-- Run schemas/db/runtime_rights/0216.sql right after this migration. The
-- release that adds it starts no trial yet; the one that does refuses to
-- start without those rights.
--
-- A trial is an operator row of billing_subscriptions with the plan ID
-- 'trial'. A repository, a space or an enterprise has one trial, and an
-- account one of each plan. The rows are never deleted, so one that ended
-- counts, and the two indexes decide between two starts at the same moment.
--
-- billing_trial_answers holds what a person answered when starting a trial:
-- the last answers only, deleted 12 months later and with the account. The
-- server checks them against its lists; the table checks only their form, so
-- that a list may change without a migration.
--
-- marketing_consents holds one row each time a person gives their consent to
-- advertising by e-mail or takes it back; the latest counts. It keeps which
-- words they answered to, and goes with the account.
--
-- What it locks: billing_subscriptions, SHARE while each index is built.

SET LOCAL lock_timeout='5s';

CREATE UNIQUE INDEX billing_subscriptions_one_trial_per_subject ON billing_subscriptions (subject_kind, subject_id)
    WHERE provider = 'operator' AND plan_id = 'trial';
CREATE UNIQUE INDEX billing_subscriptions_one_trial_per_account ON billing_subscriptions (created_by, tier)
    WHERE provider = 'operator' AND plan_id = 'trial';

CREATE TABLE billing_trial_answers (
    account_id    TEXT        PRIMARY KEY CHECK (btrim(account_id) <> ''),
    name          TEXT        NOT NULL CHECK (btrim(name) <> '' AND char_length(name) <= 100),
    job_level     TEXT        NOT NULL CHECK (job_level ~ '^[a-z0-9_]{1,40}$'),
    role          TEXT        NOT NULL CHECK (role ~ '^[a-z0-9_]{1,40}$'),
    company_size  TEXT        NOT NULL CHECK (company_size ~ '^[a-z0-9_]{1,40}$'),
    purposes      TEXT[]      NOT NULL CHECK (cardinality(purposes) BETWEEN 1 AND 20),
    purpose_other TEXT        CHECK (purpose_other IS NULL OR (char_length(purpose_other) <= 100 AND 'other' = ANY (purposes))),
    answered_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX billing_trial_answers_age ON billing_trial_answers (answered_at);

CREATE TABLE marketing_consents (
    account_id TEXT        NOT NULL CHECK (btrim(account_id) <> ''),
    changed_at TIMESTAMPTZ NOT NULL,
    consented  BOOLEAN     NOT NULL,
    wording    TEXT        NOT NULL CHECK (wording ~ '^[a-z0-9_-]{1,40}$'),
    PRIMARY KEY (account_id, changed_at)
);
