-- 0207: what an identity provider's groups give access to.
--
-- Run schemas/db/runtime_rights/0207.sql right after this migration and
-- before starting the API of this release: every change of an organization's
-- or a team's members marks identity_group_grants, so that API checks its
-- account's rights on these tables at start and refuses to start without
-- them.
--
-- An enterprise owner who also owns the organization maps a group to that
-- organization, and to one of its teams if they choose
-- (identity_group_mappings). A mapped group makes its people members, never
-- more: no owner, admin or maintainer. A mapping to an organization that was
-- deleted since is kept and gives nothing, so team_id is no foreign key: the
-- teams go with the organization. Deleting a team alone empties it.
--
-- identity_group_grants records each membership that a group gave: team_id
-- null is the organization's, otherwise the team's. Only a recorded
-- membership is ever ended by a group, and only when no mapped group gives it
-- any more. A membership someone else gave has no row here, and one whose
-- role was changed by hand has manual_at: neither is ended by a group. A
-- person of the second kind who left the last group that gave the
-- membership has left_at, until an owner removes or keeps them. One that an
-- undo restored has restored_at: it stays although no group gives it, until a
-- mapped group gives it again and so manages it again. The rows go with the
-- membership they record.
--
-- identity_group_changes holds one row for each change of a group or a
-- mapping that gave or ended access. Changes of one group, with one cause and
-- actor, within an hour share a row, because a provider may send one request
-- per person. identity_group_ended names the memberships a change ended,
-- those of teams given by hand included (by_hand), so that an owner can
-- restore them for 30 days.
--
-- identity_group_pending queues the people whose access a change may alter.
-- The server works it off in bounded steps, those who may lose access first,
-- so that no change holds the lock on all identity changes for long. Its
-- change names the enterprise and an account that is gone gets nothing, so
-- only the change is a foreign key: a large group queues thousands of rows.
--
-- organization_memberships gets an index of its owners: the check that an
-- organization keeps one runs for every changed row, and without the index
-- each run may read all of the organization's members.
--
-- The new tables are empty. Their foreign keys take a SHARE ROW EXCLUSIVE
-- lock on enterprises, organizations, organization_memberships,
-- team_memberships and users until the migration commits, which waits for
-- writes to those tables and not for reads. No existing row is changed.
SET LOCAL lock_timeout='5s';

CREATE TABLE identity_group_mappings (
  id text PRIMARY KEY CHECK (id ~ '^idgmap_[0-9a-f]{32}$'),
  enterprise_id text NOT NULL REFERENCES enterprises(id),
  group_id text NOT NULL REFERENCES identity_groups(id) ON DELETE CASCADE,
  organization_id text NOT NULL REFERENCES organizations(id),
  team_id text,
  created_by text NOT NULL,
  created_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX identity_group_mappings_target ON identity_group_mappings (group_id, organization_id, (coalesce(team_id, '')));
CREATE INDEX identity_group_mappings_enterprise ON identity_group_mappings (enterprise_id);
CREATE INDEX identity_group_mappings_organization ON identity_group_mappings (organization_id, team_id);

CREATE TABLE identity_group_grants (
  enterprise_id text NOT NULL REFERENCES enterprises(id),
  organization_id text NOT NULL,
  team_id text,
  user_id text NOT NULL,
  given_at timestamptz NOT NULL,
  manual_at timestamptz,
  left_at timestamptz,
  left_group text,
  restored_at timestamptz,
  FOREIGN KEY (organization_id, user_id) REFERENCES organization_memberships(organization_id, user_id) ON DELETE CASCADE,
  FOREIGN KEY (team_id, user_id) REFERENCES team_memberships(team_id, user_id) ON DELETE CASCADE,
  CHECK (left_at IS NULL OR manual_at IS NOT NULL)
);
CREATE UNIQUE INDEX identity_group_grants_membership ON identity_group_grants (organization_id, user_id, (coalesce(team_id, '')));
CREATE INDEX identity_group_grants_team ON identity_group_grants (team_id, user_id) WHERE team_id IS NOT NULL;
CREATE INDEX identity_group_grants_person ON identity_group_grants (enterprise_id, user_id);

CREATE TABLE identity_group_changes (
  id text PRIMARY KEY CHECK (id ~ '^idgchg_[0-9a-f]{32}$'),
  enterprise_id text NOT NULL REFERENCES enterprises(id),
  group_id text NOT NULL,
  group_name text NOT NULL,
  mapping_id text,
  cause text NOT NULL CHECK (cause IN ('members', 'group_deleted', 'mapping_created', 'mapping_removed', 'identity', 'organization_restored')),
  actor text NOT NULL,
  account text NOT NULL,
  created_at timestamptz NOT NULL,
  given bigint NOT NULL DEFAULT 0 CHECK (given >= 0),
  ended bigint NOT NULL DEFAULT 0 CHECK (ended >= 0),
  -- When it last took somebody in or changed access. The owners are told of
  -- a large loss once that is some minutes ago; what follows after the e-mail
  -- is another change.
  changed_at timestamptz NOT NULL,
  notified_at timestamptz,
  -- An undo works in steps: when it began, how many memberships it had to
  -- settle and how many are left.
  undo_started_at timestamptz,
  undo_total bigint NOT NULL DEFAULT 0 CHECK (undo_total >= 0),
  undo_left bigint NOT NULL DEFAULT 0 CHECK (undo_left >= 0),
  undone_at timestamptz,
  undone_by text,
  CHECK ((undone_at IS NULL) = (undone_by IS NULL))
);
CREATE INDEX identity_group_changes_recent ON identity_group_changes (enterprise_id, created_at DESC, id);
CREATE INDEX identity_group_changes_age ON identity_group_changes (created_at);

CREATE TABLE identity_group_ended (
  change_id text NOT NULL REFERENCES identity_group_changes(id) ON DELETE CASCADE,
  organization_id text NOT NULL,
  team_id text,
  user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  by_hand boolean NOT NULL,
  ended_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX identity_group_ended_membership ON identity_group_ended (change_id, organization_id, user_id, (coalesce(team_id, '')));
CREATE INDEX identity_group_ended_user ON identity_group_ended (user_id);

CREATE TABLE identity_group_pending (
  enterprise_id text NOT NULL,
  user_id text NOT NULL,
  change_id text NOT NULL REFERENCES identity_group_changes(id) ON DELETE CASCADE,
  ends boolean NOT NULL,
  queued_at timestamptz NOT NULL,
  PRIMARY KEY (enterprise_id, user_id, change_id)
);
CREATE INDEX identity_group_pending_change ON identity_group_pending (change_id);

CREATE INDEX organization_memberships_owners ON organization_memberships (organization_id) WHERE role = 'owner';
