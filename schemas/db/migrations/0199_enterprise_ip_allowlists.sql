-- 0199: an enterprise's IP allowlist. While it is on, repository reads and
-- writes (REST, CLI and MCP) on a repository of one of the enterprise's
-- organizations are refused, with enterprise_ip_not_allowed, to a client
-- whose address is outside the list; reads a public repository grants to
-- everyone are not restricted. Only enterprise owners change the list.
--
-- Run schemas/db/runtime_rights/0199.sql right after this migration and
-- before starting the API and the MCP server of this release: both read
-- enterprise_ip_policies on every repository request, and refuse to start
-- without the right to.
--
-- enterprise_ip_policies holds the list: entries is a JSON array of
-- {"cidr": "<canonical network>", "label": "<description>"}, at most 100,
-- each network masked and in its shortest form (an IPv4-mapped IPv6 network
-- is stored as its IPv4 network). The server checks the form; the schema
-- checks the bounds. revision changes with every save, so a stale editor is
-- refused. A list that is on holds at least one network.
--
-- enterprise_ip_denials keeps, for each account and address the list
-- refused, when that refusal was last recorded in the enterprise audit log,
-- so a client that retries in a loop records one event per ten minutes, on
-- every API replica together. Rows older than a day are deleted as new
-- refusals are recorded.
CREATE TABLE enterprise_ip_policies (
    enterprise_id TEXT        PRIMARY KEY REFERENCES enterprises (id) ON DELETE CASCADE,
    revision      TEXT        NOT NULL CHECK (revision ~ '^ipp_[0-9a-f]{32}$'),
    enabled       BOOLEAN     NOT NULL DEFAULT false,
    entries       JSONB       NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(entries) = 'array' AND jsonb_array_length(entries) <= 100),
    updated_by    TEXT        NOT NULL CHECK (btrim(updated_by) <> ''),
    updated_at    TIMESTAMPTZ NOT NULL,
    CHECK (NOT enabled OR jsonb_array_length(entries) >= 1)
);

CREATE TABLE enterprise_ip_denials (
    enterprise_id TEXT        NOT NULL REFERENCES enterprises (id) ON DELETE CASCADE,
    actor_id      TEXT        NOT NULL CHECK (btrim(actor_id) <> '' AND length(actor_id) <= 256),
    address       TEXT        NOT NULL CHECK (length(address) BETWEEN 1 AND 64),
    recorded_at   TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (enterprise_id, actor_id, address)
);

CREATE INDEX enterprise_ip_denials_age ON enterprise_ip_denials (enterprise_id, recorded_at);
