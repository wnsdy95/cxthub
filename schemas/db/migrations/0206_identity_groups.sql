-- 0206: groups of an identity provider, and who is in them (SCIM Groups,
-- RFC 7643 §4.2).
--
-- Run schemas/db/runtime_rights/0206.sql right after this migration and
-- before starting the API of this release: deleting a provisioned identity
-- takes it out of its groups, and deleting an enterprise deletes its groups,
-- so that API checks its account's rights on both tables at start and
-- refuses to start without them.
--
-- A group is what another service says: it gives nobody access to anything
-- here. identity_groups holds one row per group. source is where the group
-- comes from ('scim' is the only one this release writes; 'github' and 'saml'
-- are the names the other two sources will use) and source_id the group's
-- identifier there, compared exactly: SCIM's externalId, which a provider
-- may leave out, the other sources' own identifier, which they may not. A
-- group belongs to the enterprise whose identity provider names it, or, for
-- GitHub, to the organization connected to GitHub. A SCIM group's display
-- name is unique in its enterprise without regard to case, because an
-- identity provider finds a group again by it. version counts changes (the
-- resource's ETag), members included.
--
-- identity_group_members holds a group's members by the source's own name
-- for them, not by account: for SCIM the provisioned identity's ID
-- (enterprise_scim_users.id). It is not a foreign key, because each source
-- names people in its own way; the server deletes a member in the
-- transaction that deletes the identity.
--
-- Both tables are new and empty: no existing row is changed. Their foreign
-- keys take a SHARE ROW EXCLUSIVE lock on enterprises and organizations
-- until the migration commits, which waits for writes to those two tables
-- and not for reads.
SET LOCAL lock_timeout='5s';

CREATE TABLE identity_groups (
  id text PRIMARY KEY CHECK (id ~ '^idgrp_[0-9a-f]{32}$'),
  source text NOT NULL CHECK (source IN ('scim', 'github', 'saml')),
  enterprise_id text REFERENCES enterprises(id),
  organization_id text REFERENCES organizations(id),
  source_id text CHECK (length(source_id) BETWEEN 1 AND 512),
  display_name text NOT NULL CHECK (length(display_name) BETWEEN 1 AND 256),
  version bigint NOT NULL CHECK (version > 0),
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  CHECK (CASE WHEN source = 'github' THEN organization_id IS NOT NULL AND enterprise_id IS NULL
              ELSE enterprise_id IS NOT NULL AND organization_id IS NULL END),
  CHECK (source = 'scim' OR source_id IS NOT NULL)
);
CREATE UNIQUE INDEX identity_groups_enterprise_source ON identity_groups (enterprise_id, source, source_id) WHERE enterprise_id IS NOT NULL;
CREATE UNIQUE INDEX identity_groups_organization_source ON identity_groups (organization_id, source, source_id) WHERE organization_id IS NOT NULL;
CREATE UNIQUE INDEX identity_groups_scim_name ON identity_groups (enterprise_id, lower(display_name)) WHERE source = 'scim';
CREATE INDEX identity_groups_list ON identity_groups (enterprise_id, source, created_at, id) WHERE enterprise_id IS NOT NULL;

CREATE TABLE identity_group_members (
  group_id text NOT NULL REFERENCES identity_groups(id) ON DELETE CASCADE,
  subject text NOT NULL CHECK (length(subject) BETWEEN 1 AND 512),
  added_at timestamptz NOT NULL,
  PRIMARY KEY (group_id, subject)
);
CREATE INDEX identity_group_members_subject ON identity_group_members (subject);
