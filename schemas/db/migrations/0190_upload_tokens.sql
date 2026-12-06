-- 0190: upload tokens. A signed-in person makes one in account settings for
-- a computer that cannot sign in (a cloud agent's container, a CI job), so
-- that cxt there uploads the sessions its tools record, as that person, and
-- does nothing else.
--
-- An upload_tokens row is one token: its account (user_id), the name its
-- owner gave it, the SHA-256 of its secret (token_hash, as sessions keep
-- theirs) and the secret's last eight characters (hint). The secret itself
-- is never stored. last_used_at and last_machine say when it was last used
-- and what the computer called itself, written down at most once a minute.
-- A revoked token keeps its row with revoked_at set, as the record of what
-- was made; the server never deletes from the table.
--
-- The table is new and empty: the migration takes no lock on an existing
-- table, rewrites nothing and runs in milliseconds at any database size.
CREATE TABLE upload_tokens (
    id           TEXT        PRIMARY KEY CHECK (id ~ '^upt_[0-9a-f]{32}$'),
    user_id      TEXT        NOT NULL CHECK (btrim(user_id) <> ''),
    name         TEXT        NOT NULL CHECK (btrim(name) <> '' AND char_length(name) <= 80),
    token_hash   TEXT        NOT NULL UNIQUE CHECK (token_hash ~ '^tkh_[0-9a-f]{64}$'),
    hint         TEXT        NOT NULL CHECK (char_length(hint) = 8),
    created_at   TIMESTAMPTZ NOT NULL,
    last_used_at TIMESTAMPTZ,
    last_machine TEXT        NOT NULL DEFAULT '' CHECK (octet_length(last_machine) <= 64),
    revoked_at   TIMESTAMPTZ
);
CREATE INDEX upload_tokens_live ON upload_tokens (user_id, created_at DESC) WHERE revoked_at IS NULL;
