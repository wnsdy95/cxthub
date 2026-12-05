-- 0184: a session report that a report dropping records replaced is kept,
-- with the conversation it named, for a while, so that an operator can
-- recover the session.
--
-- A session's report is replaced whole when its uploader's CLI sends it
-- again, and the conversation documents the earlier report named that no
-- report names any more are deleted with the replacement. A CLI that read
-- the session's records only in part sends a report that leaves out records
-- the earlier one held: cxt 0.3.3 did on 2026-11-28, after a tool began a
-- session's file anew. Such a report is still taken (the server cannot tell
-- which reading is right), and the report it replaces is kept here as it was
-- stored. The server takes a report to drop records when it holds fewer
-- records, or when a record the earlier report named at the end of one of its
-- ranges is named at an earlier position, or another record is named in its
-- place (domain.AnchoredRecordsDropped). Any other replacement keeps nothing
-- and deletes at once what it no longer names, as before.
--
-- While a row names a document, the document counts as in use: no
-- replacement or removal of another session deletes it. No reader is given a
-- kept report or a document only it names; the stored report says what the
-- session is. A row is kept with no time limit unless the CXTHub repository
-- the session belongs to (repos.repository_id) has a retention period:
-- repositories.replaced_report_retention_days, a whole number of days from 1
-- to 3650 that a manager of the repository sets, NULL by default. With a
-- period, the server's maintenance deletes each row replaced longer ago than
-- that period, and then each document it named that no stored report and no
-- other kept report names; the period is read at each run, so a change
-- applies at the next one. Removing the session from the server deletes its
-- rows at once, with the documents only they named, and the rows go with
-- their repository through the foreign key.
--
-- The documents stay in repo_blobs until then, so their bytes keep counting
-- toward the space's storage (0044) as they did before the replacement.
--
-- The columns are those of anchored_sessions that the export reads, the
-- revision of the replacing report and when it replaced this one. It only
-- adds a table and a column that is NULL in every row; it changes no row.
CREATE TABLE anchored_session_replaced_reports (
    repo_id      TEXT        NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    provider     TEXT        NOT NULL CHECK (provider IN ('claude', 'codex')),
    session_id   TEXT        NOT NULL CHECK (session_id ~ '^[A-Za-z0-9._-]{1,128}$'),
    revision     BIGINT      NOT NULL CHECK (revision >= 1),
    uploader     TEXT        NOT NULL CHECK (btrim(uploader) <> ''),
    body         JSONB       NOT NULL,
    body_hash    TEXT        NOT NULL CHECK (body_hash ~ '^sha256:[0-9a-f]{64}$'),
    created_at   TIMESTAMPTZ NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL,
    archived_at  TIMESTAMPTZ,
    archived_by  TEXT        NOT NULL DEFAULT '',
    replaced_at  TIMESTAMPTZ NOT NULL,
    replaced_by  BIGINT      NOT NULL,
    PRIMARY KEY (repo_id, provider, session_id, revision),
    CONSTRAINT anchored_session_replaced_reports_archive_mark CHECK ((archived_at IS NULL) = (archived_by = '')),
    CONSTRAINT anchored_session_replaced_reports_replacement CHECK (replaced_by > revision)
);

-- The maintenance finds, in each repository, what was replaced longest ago.
CREATE INDEX anchored_session_replaced_reports_replaced ON anchored_session_replaced_reports (repo_id, replaced_at);

-- How long the server keeps the replaced reports of a CXTHub repository's
-- sessions, in days; NULL keeps them with no time limit. Adding a column
-- with no default rewrites no row, but it takes the table's ACCESS EXCLUSIVE
-- lock until the migration commits, and the CHECK makes it read every row of
-- repositories under that lock to check it (about 15 ms for 400,000 rows).
ALTER TABLE repositories ADD COLUMN replaced_report_retention_days INTEGER
    CONSTRAINT repositories_replaced_report_retention_days CHECK (replaced_report_retention_days BETWEEN 1 AND 3650);
