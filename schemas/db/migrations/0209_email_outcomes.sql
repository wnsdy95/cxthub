-- 0209: what became of the e-mails the mail provider accepted.
--
-- Run schemas/db/runtime_rights/0209.sql right after this migration and
-- before starting the API of this release, which refuses to start without
-- those rights.
--
-- "Accepted" means that the provider took an e-mail, not that it arrived. Its
-- webhook tells the rest, by the ID it gave when it accepted: email_outcomes
-- keeps the newest event of each. An event can come before the ID is stored
-- with the e-mail, so it is kept on its own and looked up when it matters. It
-- holds no address and no text of the provider.
--
-- notice_emails is a queue for the e-mails that had none: that an audit sink
-- was suspended, and that a change of a group ended many people's access.
-- Until now each was sent once and lost when the provider refused it. A row
-- goes 30 days after its last attempt.
--
-- deletion_emails follows the retry rules of the other queues from now on.
-- Its new columns are what those rules remember, so 0208's rows need no
-- change.
--
-- What it locks: deletion_emails, ACCESS EXCLUSIVE without a rewrite.

SET LOCAL lock_timeout='5s';

CREATE TABLE email_outcomes (
    provider_id TEXT        PRIMARY KEY CHECK (btrim(provider_id) <> ''),
    outcome     TEXT        NOT NULL CHECK (outcome IN ('delivered', 'bounced', 'complained', 'suppressed', 'failed')),
    occurred_at TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX email_outcomes_received ON email_outcomes (received_at);

CREATE TABLE notice_emails (
    id           TEXT        PRIMARY KEY CHECK (btrim(id) <> ''),
    state        TEXT        NOT NULL CHECK (state IN ('queued', 'sending', 'retrying', 'accepted', 'attention')),
    next_attempt TIMESTAMPTZ NOT NULL,
    record       JSONB       NOT NULL
);
CREATE INDEX notice_emails_due ON notice_emails (next_attempt, id) WHERE state IN ('queued', 'retrying', 'sending');

ALTER TABLE deletion_emails
    ADD COLUMN reason        TEXT    NOT NULL DEFAULT '',
    ADD COLUMN provider_id   TEXT    NOT NULL DEFAULT '',
    ADD COLUMN first_attempt TIMESTAMPTZ,
    ADD COLUMN unanswered    BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN key_round     INTEGER NOT NULL DEFAULT 0 CHECK (key_round >= 0);
