-- 0172: the token usage of each session, for the token activity a person's
-- profile shows, and that person's choice whether other viewers see it.
--
-- A session's usage is what its uploader's CLI counted from the tool's own
-- records: the tokens of each message, once per message, in 15-minute slots
-- of UTC time. Every offset a clock uses today is a multiple of 15 minutes,
-- so a slot never straddles a local midnight and the server can add slots up
-- into the days of any viewer's zone. Within a slot the CLI splits again at
-- every point the session can be opened at (a segment boundary, the start of
-- the uncommitted part, a turn), and first_ordinal and last_ordinal are the
-- positions, among the session's own records, of the first and last message
-- a row counts. A row is therefore inside one range that publication can
-- open, and open says whether it is: whether every record it counts lies in
-- the merged ranges the session's publication holds, as content access opens
-- them. The server keeps open right whenever the usage or the publication
-- changes.
--
-- The rows are derived data: a session's rows are replaced whole on each
-- upload, and they go with the session (and with the repository) through the
-- foreign key. uploader is the session's uploader, copied so that one
-- person's rows are found without reading every repository; a session's
-- uploader never changes. estimated is false for everything a CLI counted; it
-- is there for a later estimate of sessions uploaded before this, which needs
-- no further migration.
CREATE TABLE anchored_session_usage (
    repo_id            TEXT        NOT NULL,
    provider           TEXT        NOT NULL,
    session_id         TEXT        NOT NULL,
    uploader           TEXT        NOT NULL CHECK (btrim(uploader) <> ''),
    slot               TIMESTAMPTZ NOT NULL CHECK (extract(epoch FROM slot) % 900 = 0),
    first_ordinal      INTEGER     NOT NULL CHECK (first_ordinal >= 0),
    last_ordinal       INTEGER     NOT NULL CHECK (last_ordinal >= first_ordinal),
    output_tokens      BIGINT      NOT NULL CHECK (output_tokens >= 0),
    input_tokens       BIGINT      NOT NULL CHECK (input_tokens >= 0),
    cache_write_tokens BIGINT      NOT NULL CHECK (cache_write_tokens >= 0),
    cache_read_tokens  BIGINT      NOT NULL CHECK (cache_read_tokens >= 0),
    messages           INTEGER     NOT NULL CHECK (messages >= 0),
    estimated          BOOLEAN     NOT NULL DEFAULT false,
    open               BOOLEAN     NOT NULL DEFAULT false,
    PRIMARY KEY (repo_id, provider, session_id, slot, first_ordinal),
    FOREIGN KEY (repo_id, provider, session_id) REFERENCES anchored_sessions(repo_id, provider, session_id) ON DELETE CASCADE
);

-- One person's rows of the repositories a viewer may open, over a range of
-- slots.
CREATE INDEX anchored_session_usage_uploader ON anchored_session_usage (uploader, repo_id, slot);

-- The parents of a session are looked up by their key when the read leaves
-- out a session whose parent, or a parent's parent, is archived; the primary
-- key of anchored_sessions serves that.

-- Whether other viewers see the person's token activity. The profile user
-- always sees their own. The default is the one the server's code assumes
-- (domain.DefaultShowTokenActivity); the two are changed together.
ALTER TABLE users ADD COLUMN show_token_activity BOOLEAN NOT NULL DEFAULT true;
