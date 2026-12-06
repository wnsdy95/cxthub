-- 0189: how long a push nobody claimed waits for the collectors that may
-- still claim it, and which collectors it waits for.
--
-- A push that came without a session waits only for the collectors that were
-- heard from in the week before it and not since, and for at most a number of
-- days the repository chooses: repos.push_origin_wait_days, a whole number of
-- days from 0 to 30, 3 by default; 0 does not wait. Someone may stop waiting
-- for one collector in a repository (reported_collectors.stopped_at and
-- stopped_by); the collector's next report clears the stop.
--
-- A collector in a cloud session is told apart by its session rather than by
-- its machine, whose name every cloud session shares: cloud_provider and
-- cloud_session name the session, cloud_transcript the identifier its
-- conversation is uploaded under, and its machine column holds
-- "cloud-session:<provider>:<session>". short_lived says the computer goes
-- away with its session. A row from before keeps the empty values. The
-- server deletes a short-lived collector not heard from for 30 days when
-- another collector of its repository reports; the rights script of 0189
-- lets the server's writing account delete from reported_collectors.
--
-- collector_names holds the name a member gave one of their collectors. It
-- belongs to the member's account, not to a repository: the same name shows
-- in every repository the collector reports to.
--
-- It adds columns with constant defaults, which rewrites no row, and one
-- empty table. The CHECKs read every row of reported_collectors and repos
-- under the lock the migration holds until it commits.
ALTER TABLE reported_collectors
    ADD COLUMN short_lived BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN cloud_provider TEXT NOT NULL DEFAULT '' CHECK (cloud_provider IN ('', 'claude')),
    ADD COLUMN cloud_session TEXT NOT NULL DEFAULT ''
        CHECK (cloud_session = '' OR cloud_session ~ '^cse_[A-Za-z0-9]{1,64}$'),
    ADD COLUMN cloud_transcript TEXT NOT NULL DEFAULT ''
        CHECK (cloud_transcript = '' OR cloud_transcript ~ '^[A-Za-z0-9._-]{1,128}$'),
    ADD COLUMN stopped_at TIMESTAMPTZ,
    ADD COLUMN stopped_by TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT reported_collectors_cloud
        CHECK ((cloud_provider = '') = (cloud_session = '') AND (cloud_session <> '' OR cloud_transcript = '')),
    ADD CONSTRAINT reported_collectors_stop CHECK ((stopped_at IS NULL) = (stopped_by = ''));

ALTER TABLE repos ADD COLUMN push_origin_wait_days SMALLINT NOT NULL DEFAULT 3
    CHECK (push_origin_wait_days BETWEEN 0 AND 30);

CREATE TABLE collector_names (
    account    TEXT        NOT NULL CHECK (btrim(account) <> ''),
    machine    TEXT        NOT NULL CHECK (octet_length(machine) <= 256),
    name       TEXT        NOT NULL CHECK (name <> '' AND octet_length(name) <= 80),
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (account, machine)
);
