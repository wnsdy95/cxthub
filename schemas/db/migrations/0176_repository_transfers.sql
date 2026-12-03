-- 0176: a repository moves to another creator by request and acceptance.
--
-- The creator of a repository is the account or organization whose name is in
-- its address (cxthub.io/<creator>/<repository>). Moving a repository to
-- another creator used to happen at once and needed authority over both
-- spaces. Now the creator side asks (a personal repository's user, an owner
-- of the organization of an organization repository) and the destination
-- answers (the user, or any owner of the destination organization). Only an
-- acceptance moves the repository; the move is the one the server made
-- before: direct collaborators stay, and the old address keeps resolving
-- through repository_path_aliases.
--
-- A row is one request. status is pending until it is accepted, declined,
-- cancelled by the creator side, or found past expires_at (seven days after
-- created_at) and marked expired. A repository has at most one pending
-- request, which the partial unique index enforces however two requests
-- arrive. source_namespace_id and repository_slug are the address the request
-- was made for; acceptance refuses a repository that has left it.
-- resolved_by is the account that accepted, declined or cancelled it.
-- record holds the whole request as the server reads it back.
--
-- It changes no row and destroys nothing.
CREATE TABLE repository_transfers (
    id                       TEXT        PRIMARY KEY CHECK (id ~ '^rt_[0-9a-f]{32}$'),
    repository_id            TEXT        NOT NULL REFERENCES repositories (id),
    source_namespace_id      TEXT        NOT NULL REFERENCES namespaces (id),
    repository_slug          TEXT        NOT NULL CHECK (btrim(repository_slug) <> ''),
    destination_namespace_id TEXT        NOT NULL REFERENCES namespaces (id),
    status                   TEXT        NOT NULL CHECK (status IN ('pending', 'accepted', 'declined', 'cancelled', 'expired')),
    created_by               TEXT        NOT NULL CHECK (btrim(created_by) <> ''),
    resolved_by              TEXT        NOT NULL DEFAULT '',
    created_at               TIMESTAMPTZ NOT NULL,
    expires_at               TIMESTAMPTZ NOT NULL,
    updated_at               TIMESTAMPTZ NOT NULL,
    record                   JSONB       NOT NULL,
    CHECK (expires_at > created_at),
    CHECK (updated_at >= created_at),
    CHECK (source_namespace_id <> destination_namespace_id),
    CHECK ((status IN ('accepted', 'declined', 'cancelled')) = (resolved_by <> ''))
);

-- One open request per repository.
CREATE UNIQUE INDEX repository_transfers_one_pending ON repository_transfers (repository_id) WHERE status = 'pending';

-- The requests a space sent and the ones it received, read by the people of
-- either side.
CREATE INDEX repository_transfers_source ON repository_transfers (source_namespace_id, updated_at);
CREATE INDEX repository_transfers_destination ON repository_transfers (destination_namespace_id, updated_at);
