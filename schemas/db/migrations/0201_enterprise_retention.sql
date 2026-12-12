SET LOCAL lock_timeout='5s';

-- 0201: an Enterprise owner can set a retention period for the session
-- content of the repositories of the enterprise's organizations, and place a
-- legal hold on a repository that pauses the deletion of what it holds.
--
-- enterprise_retention_policies holds at most one period per enterprise:
-- retention_days, a whole number of days from 30 to 3650. A session's report
-- is past the period when it was last uploaded (anchored_sessions.updated_at:
-- the time its uploader's CLI last stored it, by a first upload or a
-- replacement) longer ago than the period; a report kept after a replacement
-- (anchored_session_replaced_reports) is past it when it was replaced
-- (replaced_at) longer ago. The worker removes such a session as a removal
-- from the server does: its report, its commit links, summaries and open
-- ranges, its kept reports, and its conversation documents that no other
-- report of the repository names, and remembers the removal so that no CLI
-- uploads it again. The chunk bodies of a deleted document are freed by the
-- orphan chunk cleanup, and an object store's bodies are queued in
-- blob_remote_deletions (0197) when their blobs rows go.
--
-- effective_at is when retention_days starts to delete. A period set where
-- there was none, or a shorter one, takes effect seven days after it is
-- saved; until then previous_days, the period that applied when it was
-- saved (NULL for none), still applies. A longer period, or the same one,
-- takes effect at once, as it deletes no more. Removing the row stops
-- deletion at once. next_run_at and lease_until let the API replicas share
-- the runs: a replica takes the lease of one due enterprise, runs bounded
-- batches, and writes the next run and what it deleted (last_run_*).
--
-- repository_legal_holds lists the repositories whose content no retention
-- deletes, the enterprise's or the repository's own retention of replaced
-- reports (0184), and that no one may remove a session of. A hold belongs to
-- the enterprise that placed it and applies while the repository belongs to
-- one of its organizations. It goes with its repository or its enterprise.
--
-- Both tables are new and empty: creating them and their foreign keys takes
-- short locks on enterprises and repositories (SHARE ROW EXCLUSIVE: their
-- writes wait, their reads do not), bounded by lock_timeout. No row changes.
CREATE TABLE enterprise_retention_policies (
    enterprise_id     TEXT        PRIMARY KEY REFERENCES enterprises (id) ON DELETE CASCADE,
    revision          TEXT        NOT NULL CHECK (revision ~ '^rt_[0-9a-f]{32}$'),
    retention_days    INTEGER     NOT NULL CHECK (retention_days BETWEEN 30 AND 3650),
    previous_days     INTEGER     CHECK (previous_days BETWEEN 30 AND 3650),
    effective_at      TIMESTAMPTZ NOT NULL,
    set_by            TEXT        NOT NULL CHECK (btrim(set_by) <> ''),
    set_at            TIMESTAMPTZ NOT NULL,
    next_run_at       TIMESTAMPTZ NOT NULL,
    lease_until       TIMESTAMPTZ,
    last_run_at       TIMESTAMPTZ,
    last_run_sessions INTEGER     NOT NULL DEFAULT 0 CHECK (last_run_sessions >= 0),
    last_run_reports  INTEGER     NOT NULL DEFAULT 0 CHECK (last_run_reports >= 0),
    last_run_failed   INTEGER     NOT NULL DEFAULT 0 CHECK (last_run_failed >= 0),
    CONSTRAINT enterprise_retention_previous CHECK (previous_days IS NULL OR previous_days > retention_days)
);

-- The worker takes the enterprise whose run is due first.
CREATE INDEX enterprise_retention_policies_due ON enterprise_retention_policies (next_run_at);

CREATE TABLE repository_legal_holds (
    repository_id TEXT        PRIMARY KEY REFERENCES repositories (id) ON DELETE CASCADE,
    enterprise_id TEXT        NOT NULL REFERENCES enterprises (id) ON DELETE CASCADE,
    held_by       TEXT        NOT NULL CHECK (btrim(held_by) <> ''),
    held_at       TIMESTAMPTZ NOT NULL
);

CREATE INDEX repository_legal_holds_enterprise ON repository_legal_holds (enterprise_id);
