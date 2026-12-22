-- 0208: a deleted repository, organization or enterprise can be restored.
--
-- Run schemas/db/runtime_rights/0208.sql right after this migration: the
-- API does not start without it.
--
-- One deletion is one row of deletions, however much went with it: an
-- enterprise with its organizations and their repositories is deleted and
-- restored as one. cxt_archive_deletion copies, before anything is taken
-- away, every row the deletion takes away into deletion_records, whole and
-- as it is stored: a sealed secret stays sealed. The release functions of
-- 0196 then delete them as before, so that every way in stays closed by the
-- absence of the rows. cxt_restore_deletion puts them back.
--
-- The server's accounts have no right on the three tables: only the
-- functions here read and write them.
--
-- What is not copied is gone at once: invites and invitations, break-glass
-- grants, join requests, pending notifications, sign-in attempts, sessions,
-- replays and assurances, repair sessions, unsaved recovery codes, and the
-- GitHub team members, which the synchronization fills again. What nothing
-- reads for a deleted enterprise stays where it is: SCIM people and their
-- revoked tokens, identity groups with their mappings and changes, the IP, access and
-- retention policies, legal holds and the audit sink.
--
-- A deletion waits. The server decides by the date of the deletion when it
-- can be deleted for good and when that happens by itself, and moves it to
-- finalizing (cxt_finalize_deletion) under the lock a restore takes too; only
-- then does the purge of 0196 delete its content, and cxt_finish_deletion
-- what else it left. A legal hold refuses that, not a restore.
--
-- repositories.storage_waived leaves what a repository holds out of its
-- space's storage; the server sets and clears it (cxt_waive_deletion_storage).
--
-- What was deleted before this migration and still has its content becomes a
-- waiting deletion that only the account that deleted it can restore, as its
-- owner: its members and settings are gone. The creator of a repository comes
-- back with it. What lost content already is finalized. The migration adds four tables, replaces one view and one
-- function of the storage count, and changes the rows of deleted
-- repositories only.

SET LOCAL lock_timeout='5s';

CREATE TABLE deletions (
    id          TEXT PRIMARY KEY CHECK (btrim(id) <> ''),
    kind        TEXT NOT NULL CHECK (kind IN ('repository', 'organization', 'enterprise')),
    subject_id  TEXT NOT NULL,
    name        TEXT NOT NULL,
    deleted_by  TEXT NOT NULL,
    deleted_at  TIMESTAMPTZ NOT NULL,
    state       TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'restored', 'finalizing', 'final')),
    state_at    TIMESTAMPTZ NOT NULL,
    -- Deleted before 0208: members and settings were not archived.
    bare        BOOLEAN NOT NULL DEFAULT false,
    -- Why and by whom it is deleted for good.
    final_cause TEXT NOT NULL DEFAULT '' CHECK (final_cause IN ('', 'request', 'operator', 'expired', 'parent', 'before')),
    final_by    TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX deletions_open_subject ON deletions (kind, subject_id) WHERE state IN ('waiting', 'finalizing');

-- Everything one deletion deleted, its subject among it.
CREATE TABLE deletion_subjects (
    deletion_id TEXT NOT NULL REFERENCES deletions (id) ON DELETE CASCADE,
    kind        TEXT NOT NULL CHECK (kind IN ('repository', 'organization', 'enterprise')),
    subject_id  TEXT NOT NULL,
    PRIMARY KEY (deletion_id, kind, subject_id)
);
CREATE INDEX deletion_subjects_subject ON deletion_subjects (kind, subject_id);

-- The e-mails that tell the owners about a deletion, sent as
-- setting_change_emails (0187) are. The server's account reads and writes it.
CREATE TABLE deletion_emails (
    deletion_id  TEXT        NOT NULL REFERENCES deletions (id) ON DELETE CASCADE,
    kind         TEXT        NOT NULL CHECK (kind IN ('deleted', 'ready', 'last', 'final')),
    recipient_id TEXT        NOT NULL CHECK (btrim(recipient_id) <> ''),
    message      JSONB       NOT NULL,
    state        TEXT        NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'sending', 'retrying', 'accepted', 'attention')),
    attempts     INTEGER     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    queued_at    TIMESTAMPTZ NOT NULL,
    next_attempt TIMESTAMPTZ NOT NULL,
    accepted_at  TIMESTAMPTZ,
    PRIMARY KEY (deletion_id, kind, recipient_id)
);
CREATE INDEX deletion_emails_due ON deletion_emails (next_attempt) WHERE state IN ('queued', 'retrying', 'sending');

-- A deletion for good at the end of the year, or by the operator, is
-- recorded in the organization's audit log too, and no account did it.
-- enterprise_audit_events never asked for one.
ALTER TABLE organization_audit_events DROP CONSTRAINT IF EXISTS enterprise_audit_events_actor_id_fkey;
ALTER TABLE organization_audit_events DROP CONSTRAINT IF EXISTS organization_audit_events_actor_id_fkey;

ALTER TABLE repositories ADD COLUMN storage_waived BOOLEAN NOT NULL DEFAULT false;

CREATE TABLE deletion_records (
    deletion_id TEXT   NOT NULL REFERENCES deletions (id) ON DELETE CASCADE,
    seq         BIGINT GENERATED ALWAYS AS IDENTITY,
    table_name  TEXT   NOT NULL,
    record      JSONB  NOT NULL,
    PRIMARY KEY (deletion_id, seq)
);
CREATE INDEX deletion_records_person ON deletion_records ((record ->> 'user_id')) WHERE record ? 'user_id';

-- Copies the rows of a table that meet a condition on $2, an array of keys.
CREATE FUNCTION cxt_archive_rows(archived_id text, held text, condition text, keys text[]) RETURNS void
LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
  EXECUTE format('INSERT INTO deletion_records (deletion_id, table_name, record) SELECT $1, %L, to_jsonb(t) FROM %I t WHERE %s', held, held, condition)
    USING archived_id, keys;
END
$$;

CREATE FUNCTION cxt_archive_deletion(archived_id text, archived_kind text, archived_subject text, archived_name text, actor text, archived_at timestamptz,
  repository_ids text[], organization_ids text[]) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  enterprise_ids text[] := CASE WHEN archived_kind = 'enterprise' THEN ARRAY[archived_subject] ELSE '{}' END;
  namespace_ids text[];
  handles text[];
BEGIN
  IF NOT archived_subject = ANY (CASE archived_kind WHEN 'repository' THEN repository_ids WHEN 'organization' THEN organization_ids ELSE enterprise_ids END) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'the deletion does not name its subject';
  END IF;
  IF (SELECT count(*) FROM repositories WHERE id = ANY (repository_ids) AND deleted_at IS NULL) <> cardinality(repository_ids)
     OR (SELECT count(*) FROM organizations WHERE id = ANY (organization_ids) AND deleted_at IS NULL) <> cardinality(organization_ids)
     OR (SELECT count(*) FROM enterprises WHERE id = ANY (enterprise_ids) AND deleted_at IS NULL) <> cardinality(enterprise_ids) THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'what is archived is not there or is deleted already';
  END IF;
  INSERT INTO deletions (id, kind, subject_id, name, deleted_by, deleted_at, state_at)
    VALUES (archived_id, archived_kind, archived_subject, archived_name, actor, archived_at, archived_at);
  INSERT INTO deletion_subjects (deletion_id, kind, subject_id)
    SELECT archived_id, 'repository', unnest(repository_ids)
    UNION ALL SELECT archived_id, 'organization', unnest(organization_ids)
    UNION ALL SELECT archived_id, 'enterprise', unnest(enterprise_ids);
  -- A hold of an enterprise the organization has left holds nothing; what it
  -- would hold once the links are gone could not be told any more.
  DELETE FROM repository_legal_holds h USING repositories w
   WHERE w.id = h.repository_id AND w.id = ANY (repository_ids)
     AND NOT EXISTS (SELECT 1 FROM namespaces n JOIN enterprise_organizations eo ON eo.organization_id = n.organization_id
                      WHERE n.id = w.owner_namespace_id AND eo.enterprise_id = h.enterprise_id);
  SELECT coalesce(array_agg(namespace_id), '{}') INTO namespace_ids FROM organizations WHERE id = ANY (organization_ids);
  -- The old addresses of repositories that moved out of an organization, as
  -- cxt_release_deleted_organization finds them.
  SELECT coalesce(array_agg('handle:' || slug), '{}') INTO handles FROM (
    SELECT slug FROM namespaces WHERE id = ANY (namespace_ids)
    UNION SELECT slug FROM namespace_aliases WHERE namespace_id = ANY (namespace_ids)) held;

  PERFORM cxt_archive_rows(archived_id, 'enterprises', 'id = ANY ($2)', enterprise_ids);
  PERFORM cxt_archive_rows(archived_id, 'enterprise_memberships', 'enterprise_id = ANY ($2)', enterprise_ids);
  PERFORM cxt_archive_rows(archived_id, 'enterprise_slug_aliases', 'enterprise_id = ANY ($2)', enterprise_ids);
  PERFORM cxt_archive_rows(archived_id, 'enterprise_domains', 'enterprise_id = ANY ($2)', enterprise_ids);
  PERFORM cxt_archive_rows(archived_id, 'enterprise_oidc_connections', 'enterprise_id = ANY ($2)', enterprise_ids);
  PERFORM cxt_archive_rows(archived_id, 'enterprise_saml_connections', 'enterprise_id = ANY ($2)', enterprise_ids);
  PERFORM cxt_archive_rows(archived_id, 'enterprise_federation_identities', 'enterprise_id = ANY ($2)', enterprise_ids);
  PERFORM cxt_archive_rows(archived_id, 'enterprise_assurance_policies', 'enterprise_id = ANY ($2)', enterprise_ids);
  -- A saved recovery code is kept (its hash is what is stored): with
  -- Require SSO on, it may be the owners' only way in.
  PERFORM cxt_archive_rows(archived_id, 'enterprise_owner_recovery', 'enterprise_id = ANY ($2)', enterprise_ids);
  -- A code that was only shown, never saved, is not.
  UPDATE deletion_records SET record = jsonb_set(record, '{record}', record -> 'record' || '{"PendingHash": "", "PendingSession": "", "PendingUntil": null}')
   WHERE deletion_id = archived_id AND table_name = 'enterprise_owner_recovery';
  PERFORM cxt_archive_rows(archived_id, 'organizations', 'id = ANY ($2)', organization_ids);
  PERFORM cxt_archive_rows(archived_id, 'namespaces', 'id = ANY ($2)', namespace_ids);
  PERFORM cxt_archive_rows(archived_id, 'namespace_aliases', 'namespace_id = ANY ($2)', namespace_ids);
  PERFORM cxt_archive_rows(archived_id, 'enterprise_organizations', 'organization_id = ANY ($2)', organization_ids);
  PERFORM cxt_archive_rows(archived_id, 'organization_policies', 'organization_id = ANY ($2)', organization_ids);
  PERFORM cxt_archive_rows(archived_id, 'organization_memberships', 'organization_id = ANY ($2)', organization_ids);
  PERFORM cxt_archive_rows(archived_id, 'teams', 'organization_id = ANY ($2)', organization_ids);
  PERFORM cxt_archive_rows(archived_id, 'team_memberships', 'organization_id = ANY ($2)', organization_ids);
  PERFORM cxt_archive_rows(archived_id, 'identity_group_grants', 'organization_id = ANY ($2)', organization_ids);
  PERFORM cxt_archive_rows(archived_id, 'github_connections', 'id = ANY ($2)', namespace_ids);
  PERFORM cxt_archive_rows(archived_id, 'repositories', 'id = ANY ($2)', repository_ids);
  UPDATE repositories SET storage_waived = true WHERE id = ANY (repository_ids);
  PERFORM cxt_archive_rows(archived_id, 'memberships', 'repository_id = ANY ($2)', repository_ids);
  PERFORM cxt_archive_rows(archived_id, 'team_repository_grants', 'repository_id = ANY ($2)', repository_ids);
  PERFORM cxt_archive_rows(archived_id, 'repository_path_aliases', 'repository_id = ANY ($2)', repository_ids);
  PERFORM cxt_archive_rows(archived_id, 'repository_path_aliases', 'namespace_key = ANY ($2) AND NOT EXISTS (SELECT 1 FROM deletion_subjects s WHERE s.deletion_id = $1 AND s.kind = ''repository'' AND s.subject_id = t.repository_id)',
    namespace_ids || handles);
  -- A binding of a deleted repository in the GitHub connection of a space
  -- that stays.
  INSERT INTO deletion_records (deletion_id, table_name, record)
    SELECT archived_id, 'github_binding', jsonb_build_object('namespace_id', c.id, 'installation', c.body #> '{installation,id}', 'binding', b)
      FROM github_connections c CROSS JOIN LATERAL jsonb_array_elements(CASE jsonb_typeof(c.body -> 'bindings') WHEN 'array' THEN c.body -> 'bindings' ELSE '[]' END) b
     WHERE NOT c.id = ANY (namespace_ids) AND b ->> 'repository_id' = ANY (repository_ids);
END
$$;

-- Puts the archived rows of a table back that meet a condition on r, the
-- row, and answers how many it left out: a row whose account is gone, or
-- whose place was taken meanwhile. What the accounts in without held is not
-- put back and not counted. A column added since the deletion takes
-- its default.
CREATE FUNCTION cxt_restore_rows(restored_id text, held text, condition text, without text[]) RETURNS bigint
LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
  columns text;
  archived bigint;
  back bigint;
BEGIN
  SELECT count(*) INTO archived FROM deletion_records WHERE deletion_id = restored_id AND table_name = held
    AND NOT coalesce(record ->> 'user_id', '') = ANY (without);
  IF archived = 0 THEN
    RETURN 0;
  END IF;
  SELECT string_agg(quote_ident(a.attname), ', ' ORDER BY a.attnum) INTO columns
    FROM pg_attribute a
   WHERE a.attrelid = ('public.' || quote_ident(held))::regclass AND a.attnum > 0 AND NOT a.attisdropped AND a.attgenerated = ''
     AND EXISTS (SELECT 1 FROM deletion_records d WHERE d.deletion_id = restored_id AND d.table_name = held AND d.record ? a.attname);
  IF EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = ('public.' || quote_ident(held))::regclass AND attname = 'user_id' AND NOT attisdropped) THEN
    condition := condition || ' AND NOT r.user_id = ANY ($2) AND EXISTS (SELECT 1 FROM users u WHERE u.id = r.user_id)';
  END IF;
  EXECUTE format('INSERT INTO %I (%s) SELECT %s FROM (SELECT (jsonb_populate_record(NULL::%I, d.record)).* FROM deletion_records d WHERE d.deletion_id = $1 AND d.table_name = %L ORDER BY d.seq) r WHERE %s ON CONFLICT DO NOTHING',
    held, columns, columns, held, held, condition) USING restored_id, without;
  GET DIAGNOSTICS back = ROW_COUNT;
  RETURN archived - back;
END
$$;

-- Restores a waiting deletion under the names it had, or those new_names
-- gives by ID, without the accounts in without, and answers how many rows of which table it left out. A name
-- taken meanwhile fails with unique_violation.
CREATE FUNCTION cxt_restore_deletion(restored_id text, new_names jsonb, without text[], restored_at timestamptz) RETURNS jsonb
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  current_state text;
  left_out jsonb := '{}';
  missing bigint;
  step record;
  new_owner text;
BEGIN
  SELECT state INTO current_state FROM deletions WHERE id = restored_id FOR UPDATE;
  IF current_state IS DISTINCT FROM 'waiting' THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'the deletion is not waiting';
  END IF;
  -- The space above comes first: a repository returns into its
  -- organization, an organization into its enterprise.
  IF EXISTS (SELECT 1 FROM deletion_subjects s JOIN repositories r ON r.id = s.subject_id JOIN namespaces n ON n.id = r.owner_namespace_id
              WHERE s.deletion_id = restored_id AND s.kind = 'repository' AND n.deleted_at IS NOT NULL
                AND NOT EXISTS (SELECT 1 FROM deletion_subjects o WHERE o.deletion_id = restored_id AND o.kind = 'organization' AND o.subject_id = n.organization_id))
     OR EXISTS (SELECT 1 FROM deletion_records d JOIN enterprises e ON e.id = d.record ->> 'enterprise_id'
                 WHERE d.deletion_id = restored_id AND d.table_name = 'enterprise_organizations' AND e.deleted_at IS NOT NULL
                   AND NOT EXISTS (SELECT 1 FROM deletion_subjects s WHERE s.deletion_id = restored_id AND s.kind = 'enterprise' AND s.subject_id = e.id)) THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'the space above it is deleted';
  END IF;

  IF EXISTS (SELECT 1 FROM deletion_records d JOIN enterprise_slug_aliases a
                ON a.slug = coalesce(new_names ->> (d.record ->> 'id'), d.record ->> 'slug') AND a.enterprise_id <> d.record ->> 'id'
              WHERE d.deletion_id = restored_id AND d.table_name = 'enterprises') THEN
    RAISE EXCEPTION USING ERRCODE = '23505', MESSAGE = 'the enterprise''s name is taken';
  END IF;
  UPDATE enterprises e SET deleted_at = NULL, slug = named.slug, record = jsonb_set(e.record, '{slug}', to_jsonb(named.slug))
    FROM (SELECT record ->> 'id' AS id, coalesce(new_names ->> (record ->> 'id'), record ->> 'slug') AS slug
            FROM deletion_records WHERE deletion_id = restored_id AND table_name = 'enterprises') named
   WHERE e.id = named.id;
  UPDATE namespaces n SET deleted_at = NULL, slug = named.slug
    FROM (SELECT record ->> 'id' AS id, coalesce(new_names ->> (record ->> 'organization_id'), record ->> 'slug') AS slug
            FROM deletion_records WHERE deletion_id = restored_id AND table_name = 'namespaces') named
   WHERE n.id = named.id;
  UPDATE organizations o SET deleted_at = NULL, slug = n.slug
    FROM deletion_subjects s, namespaces n
   WHERE s.deletion_id = restored_id AND s.kind = 'organization' AND o.id = s.subject_id AND n.id = o.namespace_id;

  -- Parents first. The old addresses come before the repositories, whose
  -- trigger reserves the current one again.
  FOR step IN SELECT * FROM (VALUES
      (1, 'enterprise_memberships', 'true'),
      (2, 'enterprise_slug_aliases', 'NOT EXISTS (SELECT 1 FROM enterprises e WHERE e.slug = r.slug)'),
      (3, 'enterprise_domains', 'true'),
      (4, 'enterprise_oidc_connections', 'true'),
      (5, 'enterprise_saml_connections', 'true'),
      (6, 'enterprise_federation_identities', 'true'),
      (7, 'enterprise_assurance_policies', 'true'),
      (8, 'enterprise_owner_recovery', 'true'),
      (9, 'namespace_aliases', 'NOT EXISTS (SELECT 1 FROM namespaces n WHERE n.slug = r.slug) AND NOT EXISTS (SELECT 1 FROM users u WHERE u.username = r.slug)'),
      (10, 'enterprise_organizations', 'EXISTS (SELECT 1 FROM enterprises e WHERE e.id = r.enterprise_id AND e.deleted_at IS NULL)'),
      (11, 'organization_policies', 'true'),
      (12, 'organization_memberships', 'true'),
      (13, 'teams', 'true'),
      (14, 'team_memberships', 'true'),
      (15, 'github_connections', 'true'),
      (16, 'memberships', 'true'),
      (17, 'team_repository_grants', 'EXISTS (SELECT 1 FROM teams t WHERE t.id = r.team_id)'),
      (18, 'repository_path_aliases', 'true'),
      (19, 'identity_group_grants', 'EXISTS (SELECT 1 FROM organization_memberships m WHERE m.organization_id = r.organization_id AND m.user_id = r.user_id)')
    ) AS steps (position, held, condition) ORDER BY position LOOP
    missing := cxt_restore_rows(restored_id, step.held, step.condition, without);
    IF missing > 0 THEN
      left_out := left_out || jsonb_build_object(step.held, missing);
    END IF;
  END LOOP;

  IF EXISTS (SELECT 1 FROM deletion_subjects s WHERE s.deletion_id = restored_id AND s.kind = 'organization'
              AND NOT EXISTS (SELECT 1 FROM organization_memberships m WHERE m.organization_id = s.subject_id AND m.role = 'owner'))
     OR EXISTS (SELECT 1 FROM deletion_subjects s WHERE s.deletion_id = restored_id AND s.kind = 'enterprise'
              AND NOT EXISTS (SELECT 1 FROM enterprise_memberships m WHERE m.enterprise_id = s.subject_id AND m.role = 'owner')) THEN
    RAISE EXCEPTION USING ERRCODE = '23514', MESSAGE = 'what is restored needs an owner';
  END IF;

  -- A domain another enterprise has verified meanwhile is not verified any
  -- more here.
  UPDATE enterprise_domains d SET verified_until = '0001-01-01T00:00:00Z',
         record = d.record || '{"verified_at": "0001-01-01T00:00:00Z", "verified_until": "0001-01-01T00:00:00Z"}'
    FROM deletion_subjects s
   WHERE s.deletion_id = restored_id AND s.kind = 'enterprise' AND d.enterprise_id = s.subject_id
     AND EXISTS (SELECT 1 FROM enterprise_domains taken WHERE taken.domain = d.domain AND taken.enterprise_id <> d.enterprise_id AND taken.verified_until > restored_at);
  -- Where the visibility follows GitHub the repository comes back private
  -- until the next synchronization says otherwise.
  UPDATE repositories r SET deleted_at = NULL, deleted_by = NULL, storage_waived = false, slug = named.slug, webhook_url = named.webhook_url,
         owner_username = coalesce((SELECT n.slug FROM namespaces n WHERE n.id = r.owner_namespace_id), named.owner_username),
         visibility = CASE WHEN r.gh_visibility_sync THEN 'private' ELSE r.visibility END,
         gh_synced_at = CASE WHEN r.gh_visibility_sync THEN NULL ELSE r.gh_synced_at END
    FROM (SELECT record ->> 'id' AS id, coalesce(new_names ->> (record ->> 'id'), record ->> 'slug') AS slug,
                 record ->> 'webhook_url' AS webhook_url, record ->> 'owner_username' AS owner_username
            FROM deletion_records WHERE deletion_id = restored_id AND table_name = 'repositories') named
   WHERE r.id = named.id AND r.purged_at IS NULL;
  -- The creator is an owner of a repository without a membership. In an
  -- organization's one whose creator is left out, another owner of it
  -- becomes that, or else the organization's first owner.
  FOR step IN SELECT w.id, n.organization_id FROM deletion_records d
      JOIN repositories w ON w.id = d.record ->> 'id' JOIN namespaces n ON n.id = w.owner_namespace_id
     WHERE d.deletion_id = restored_id AND d.table_name = 'repositories' AND n.organization_id IS NOT NULL
       AND (w.owner_id = ANY (without) OR NOT EXISTS (SELECT 1 FROM users u WHERE u.id = w.owner_id)) LOOP
    new_owner := cxt_deletion_heir(step.id, step.organization_id, without);
    IF new_owner IS NULL THEN
      RAISE EXCEPTION USING ERRCODE = '23514', MESSAGE = 'what is restored needs an owner';
    END IF;
    UPDATE repositories SET owner_id = new_owner WHERE id = step.id;
    INSERT INTO memberships (repository_id, user_id, role, created_at) VALUES (step.id, new_owner, 'owner', restored_at)
      ON CONFLICT (repository_id, user_id) DO UPDATE SET role = 'owner';
  END LOOP;
  -- A binding returns when its connection is still the same installation's
  -- and binds neither the repository nor its GitHub repository again.
  missing := 0;
  FOR step IN SELECT record FROM deletion_records WHERE deletion_id = restored_id AND table_name = 'github_binding' ORDER BY seq LOOP
    UPDATE github_connections c
       SET body = jsonb_set(jsonb_set(c.body, '{bindings}', (CASE jsonb_typeof(c.body -> 'bindings') WHEN 'array' THEN c.body -> 'bindings' ELSE '[]' END) || jsonb_build_array(step.record -> 'binding')),
                  '{generation}', to_jsonb((c.body ->> 'generation')::bigint + 1))
     WHERE c.id = step.record ->> 'namespace_id' AND c.body #> '{installation,id}' = step.record -> 'installation'
       AND NOT EXISTS (SELECT 1 FROM github_connections other CROSS JOIN LATERAL jsonb_array_elements(CASE jsonb_typeof(other.body -> 'bindings') WHEN 'array' THEN other.body -> 'bindings' ELSE '[]' END) b
                        WHERE b ->> 'repository_id' = step.record #>> '{binding,repository_id}' OR other.id = c.id AND b -> 'external_id' = step.record #> '{binding,external_id}');
    IF NOT FOUND THEN
      missing := missing + 1;
    END IF;
  END LOOP;
  IF missing > 0 THEN
    left_out := left_out || jsonb_build_object('github_binding', missing);
  END IF;

  DELETE FROM deletion_records WHERE deletion_id = restored_id;
  -- What was not sent yet is not true any more, and nothing reads the rest.
  DELETE FROM deletion_emails WHERE deletion_id = restored_id;
  UPDATE deletions SET state = 'restored', state_at = restored_at WHERE id = restored_id;
  RETURN left_out;
END
$$;

-- The organization and the enterprise a deletion belongs to: an enterprise
-- as the archive has it, or, for a repository or a restored organization, as
-- it is now.
CREATE FUNCTION cxt_deletion_parents(child text) RETURNS TABLE (organization_id text, enterprise_id text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT o.id, CASE d.kind WHEN 'enterprise' THEN d.subject_id ELSE coalesce(
           (SELECT r.record ->> 'enterprise_id' FROM deletion_records r WHERE r.deletion_id = d.id AND r.table_name = 'enterprise_organizations' LIMIT 1),
           (SELECT eo.enterprise_id FROM enterprise_organizations eo WHERE eo.organization_id = o.id)) END
    FROM deletions d
    LEFT JOIN repositories w ON d.kind = 'repository' AND w.id = d.subject_id
    LEFT JOIN namespaces n ON n.id = w.owner_namespace_id
    CROSS JOIN LATERAL (SELECT CASE d.kind WHEN 'repository' THEN n.organization_id WHEN 'organization' THEN d.subject_id END AS id) o
   WHERE d.id = child
$$;

-- The roles that decide who may restore a deletion or delete it for good:
-- those in what stays are the live ones, those in what was deleted the
-- archived ones. With only_deletion or only_account NULL, those of all. Of a
-- bare one nothing else was kept than who deleted it, so beside them only the
-- live owners of the organization, or the user of the personal space, that a
-- repository belongs to decide.
CREATE FUNCTION cxt_deletion_roles(only_deletion text, only_account text)
RETURNS TABLE (deletion_id text, user_id text, organization_role text, enterprise_role text, repository_role text, personal boolean, in_enterprise boolean, deleted_it boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  WITH d AS (
    SELECT x.id, x.kind, x.bare, x.deleted_by, n.user_id AS space_user, p.organization_id, p.enterprise_id
      FROM deletions x CROSS JOIN LATERAL cxt_deletion_parents(x.id) p
      LEFT JOIN repositories w ON x.kind = 'repository' AND w.id = x.subject_id
      LEFT JOIN namespaces n ON n.id = w.owner_namespace_id
     WHERE x.state IN ('waiting', 'finalizing') AND (only_deletion IS NULL OR x.id = only_deletion)
  ), held AS (
    SELECT d.id, m.user_id, m.role AS organization_role, NULL::text AS enterprise_role, NULL::text AS repository_role, false AS personal
      FROM d JOIN organization_memberships m ON m.organization_id = d.organization_id WHERE d.kind = 'repository'
    UNION ALL SELECT d.id, r.record ->> 'user_id', r.record ->> 'role', NULL, NULL, false
      FROM d JOIN deletion_records r ON r.deletion_id = d.id AND r.table_name = 'organization_memberships' WHERE d.kind = 'organization'
    UNION ALL SELECT d.id, m.user_id, NULL, m.role, NULL, false
      FROM d JOIN enterprise_memberships m ON m.enterprise_id = d.enterprise_id WHERE d.kind <> 'enterprise'
    UNION ALL SELECT d.id, r.record ->> 'user_id', NULL, r.record ->> 'role', NULL, false
      FROM d JOIN deletion_records r ON r.deletion_id = d.id AND r.table_name = 'enterprise_memberships' WHERE d.kind = 'enterprise'
    UNION ALL SELECT d.id, r.record ->> 'user_id', NULL, NULL, r.record ->> 'role', false
      FROM d JOIN deletion_records r ON r.deletion_id = d.id AND r.table_name = 'memberships' WHERE d.kind = 'repository'
    UNION ALL SELECT d.id, m.user_id, NULL, NULL, r.record ->> 'role', false
      FROM d JOIN deletion_records r ON r.deletion_id = d.id AND r.table_name = 'team_repository_grants'
             JOIN team_memberships m ON m.team_id = r.record ->> 'team_id' WHERE d.kind = 'repository'
    UNION ALL SELECT d.id, r.record ->> 'owner_id', NULL, NULL, 'owner', false
      FROM d JOIN deletion_records r ON r.deletion_id = d.id AND r.table_name = 'repositories' WHERE d.kind = 'repository'
    UNION ALL SELECT d.id, d.space_user, NULL, NULL, NULL, true FROM d WHERE d.space_user IS NOT NULL
  )
  SELECT d.id, h.user_id, max(h.organization_role), max(h.enterprise_role),
         CASE WHEN bool_or(h.repository_role = 'owner') THEN 'owner' ELSE max(h.repository_role) END,
         bool_or(h.personal), bool_or(d.enterprise_id IS NOT NULL), bool_or(h.user_id = d.deleted_by)
    FROM held h JOIN d ON d.id = h.id JOIN users u ON u.id = h.user_id
   WHERE (only_account IS NULL OR h.user_id = only_account) AND (NOT d.bare OR h.user_id = d.deleted_by OR h.organization_role = 'owner' OR h.personal)
   GROUP BY d.id, h.user_id
$$;

-- What became of the space a deletion belongs to: 'waiting' while it is
-- deleted and can be restored, 'gone' when it is deleted for good, and ''
-- while it is there or when there is none.
CREATE FUNCTION cxt_deletion_above(child text) RETURNS text
LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  SELECT coalesce((SELECT CASE WHEN bool_or(EXISTS (SELECT 1 FROM deletion_subjects s JOIN deletions p ON p.id = s.deletion_id AND p.state = 'waiting'
                                                     WHERE s.kind = above.kind AND s.subject_id = above.id)) THEN 'waiting' WHEN count(*) > 0 THEN 'gone' END
    FROM (SELECT 'organization' AS kind, n.organization_id AS id FROM deletions d JOIN repositories w ON w.id = d.subject_id JOIN namespaces n ON n.id = w.owner_namespace_id
           WHERE d.id = child AND d.kind = 'repository' AND n.deleted_at IS NOT NULL
          UNION ALL SELECT 'enterprise', e.id FROM deletions d JOIN deletion_records r ON r.deletion_id = d.id AND r.table_name = 'enterprise_organizations'
            JOIN enterprises e ON e.id = r.record ->> 'enterprise_id' WHERE d.id = child AND d.kind = 'organization' AND e.deleted_at IS NOT NULL) above), '')
$$;

-- Who takes the place of the creator of an organization's repository that is
-- deleted or just restored: another owner of it, or else the organization's
-- first owner, as they are or as the archive has them. NULL when there is
-- nobody.
CREATE FUNCTION cxt_deletion_heir(in_repository text, in_organization text, without text[]) RETURNS text
LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  WITH archived AS (
    SELECT r.table_name, r.record FROM deletion_subjects s JOIN deletions d ON d.id = s.deletion_id AND d.state IN ('waiting', 'finalizing')
      JOIN deletion_records r ON r.deletion_id = d.id AND r.table_name IN ('memberships', 'organization_memberships') AND r.record ->> 'role' = 'owner'
     WHERE s.kind = 'repository' AND s.subject_id = in_repository OR s.kind = 'organization' AND s.subject_id = in_organization
  )
  SELECT heir.user_id FROM (
    SELECT m.user_id, 1 AS rank, m.created_at AS since FROM memberships m WHERE m.repository_id = in_repository AND m.role = 'owner'
    UNION ALL SELECT a.record ->> 'user_id', 1, (a.record ->> 'created_at')::timestamptz FROM archived a WHERE a.table_name = 'memberships' AND a.record ->> 'repository_id' = in_repository
    UNION ALL SELECT m.user_id, 2, m.created_at FROM organization_memberships m WHERE m.organization_id = in_organization AND m.role = 'owner'
    UNION ALL SELECT a.record ->> 'user_id', 2, (a.record ->> 'created_at')::timestamptz FROM archived a WHERE a.table_name = 'organization_memberships' AND a.record ->> 'organization_id' = in_organization
  ) heir JOIN users u ON u.id = heir.user_id
   WHERE NOT heir.user_id = ANY (without) ORDER BY heir.rank, heir.since, heir.user_id LIMIT 1
$$;

-- Takes a person's direct access out of the repositories of these deletions,
-- all of organizations. One they created goes to its heir at once, for it
-- cannot be transferred while it is deleted; without an heir they keep it.
-- The answer names those repositories, with the heir or ''.
CREATE FUNCTION cxt_forget_archived_repositories(open_ids text[], person text) RETURNS TABLE (repository_id text, heir text)
LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
  created record;
  kept text[] := '{}';
BEGIN
  FOR created IN SELECT r.deletion_id, w.id, n.organization_id, w.deleted_at FROM deletion_records r JOIN repositories w ON w.id = r.record ->> 'id' JOIN namespaces n ON n.id = w.owner_namespace_id
     WHERE r.deletion_id = ANY (open_ids) AND r.table_name = 'repositories' AND r.record ->> 'owner_id' = person ORDER BY w.id LOOP
    repository_id := created.id;
    heir := coalesce(cxt_deletion_heir(created.id, created.organization_id, ARRAY[person]), '');
    IF heir = '' THEN
      kept := kept || created.id;
    ELSE
      UPDATE repositories w SET owner_id = heir WHERE w.id = created.id;
      UPDATE deletion_records r SET record = r.record || jsonb_build_object('owner_id', heir)
       WHERE r.deletion_id = created.deletion_id AND r.table_name = 'repositories' AND r.record ->> 'id' = created.id;
      UPDATE deletion_records r SET record = r.record || '{"role": "owner"}'
       WHERE r.deletion_id = created.deletion_id AND r.table_name = 'memberships' AND r.record ->> 'repository_id' = created.id AND r.record ->> 'user_id' = heir;
      IF NOT FOUND THEN
        INSERT INTO deletion_records (deletion_id, table_name, record) VALUES (created.deletion_id, 'memberships',
          jsonb_build_object('repository_id', created.id, 'user_id', heir, 'role', 'owner', 'created_at', created.deleted_at));
      END IF;
    END IF;
    RETURN NEXT;
  END LOOP;
  DELETE FROM deletion_records r WHERE r.deletion_id = ANY (open_ids) AND r.table_name = 'memberships' AND r.record ->> 'user_id' = person
    AND NOT r.record ->> 'repository_id' = ANY (kept);
END
$$;

-- Someone taken out of an organization with their direct access to its
-- repositories (OffboardOrganizationMember, "revoke") loses it in its
-- deleted repositories too.
CREATE FUNCTION cxt_forget_archived_access(in_organization text, person text) RETURNS TABLE (kind text, id text, heir text)
LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT 'repository', f.repository_id, f.heir FROM cxt_forget_archived_repositories(
    ARRAY(SELECT d.id FROM deletions d JOIN repositories w ON w.id = d.subject_id JOIN namespaces n ON n.id = w.owner_namespace_id
           WHERE d.kind = 'repository' AND d.state IN ('waiting', 'finalizing') AND n.organization_id = in_organization), person) f
$$;

-- A deprovisioned account of an enterprise that is there loses what it had
-- in what was deleted on its own in it: repositories, and organizations with
-- theirs. As in what is there, the last owner of an organization stays; the
-- answer names those with ''.
CREATE FUNCTION cxt_forget_archived_account(in_enterprise text, person text) RETURNS TABLE (kind text, id text, heir text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  organization_ids text[] := ARRAY(SELECT eo.organization_id FROM enterprise_organizations eo WHERE eo.enterprise_id = in_enterprise
    UNION SELECT d.subject_id FROM deletions d JOIN deletion_records r ON r.deletion_id = d.id AND r.table_name = 'enterprise_organizations' AND r.record ->> 'enterprise_id' = in_enterprise
           WHERE d.kind = 'organization' AND d.state IN ('waiting', 'finalizing'));
  open_ids text[] := ARRAY(SELECT d.id FROM deletions d JOIN repositories w ON w.id = d.subject_id JOIN namespaces n ON n.id = w.owner_namespace_id
      WHERE d.kind = 'repository' AND d.state IN ('waiting', 'finalizing') AND n.organization_id = ANY (organization_ids)
    UNION SELECT d.id FROM deletions d WHERE d.kind = 'organization' AND d.state IN ('waiting', 'finalizing') AND d.subject_id = ANY (organization_ids));
  last_in text[] := ARRAY(SELECT r.record ->> 'organization_id' FROM deletion_records r
    WHERE r.deletion_id = ANY (open_ids) AND r.table_name = 'organization_memberships' AND r.record ->> 'user_id' = person AND r.record ->> 'role' = 'owner'
      AND NOT EXISTS (SELECT 1 FROM deletion_records o JOIN users u ON u.id = o.record ->> 'user_id' WHERE o.deletion_id = r.deletion_id AND o.table_name = 'organization_memberships'
                       AND o.record ->> 'role' = 'owner' AND o.record ->> 'user_id' <> person));
BEGIN
  RETURN QUERY SELECT 'repository', f.repository_id, f.heir FROM cxt_forget_archived_repositories(open_ids, person) f;
  DELETE FROM deletion_records r WHERE r.deletion_id = ANY (open_ids) AND r.record ->> 'user_id' = person
    AND r.table_name IN ('organization_memberships', 'team_memberships', 'identity_group_grants')
    AND NOT EXISTS (SELECT 1 FROM deletions d WHERE d.id = r.deletion_id AND d.subject_id = ANY (last_in));
  RETURN QUERY SELECT 'organization', o, '' FROM unnest(last_in) o;
END
$$;

-- The deletions inside another: what was deleted on its own before the space
-- above it was goes for good with that space.
CREATE FUNCTION cxt_deletion_family(family_of text) RETURNS SETOF text
LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  WITH own AS (SELECT family_of AS id),
  organizations_in AS (
    SELECT DISTINCT o.id FROM deletions o JOIN deletion_records r ON r.deletion_id = o.id AND r.table_name = 'enterprise_organizations'
      JOIN deletion_subjects s ON s.deletion_id = family_of AND s.kind = 'enterprise' AND s.subject_id = r.record ->> 'enterprise_id'
     WHERE o.kind = 'organization' AND o.state = 'waiting'),
  above AS (SELECT id FROM own UNION SELECT id FROM organizations_in)
  SELECT id FROM above
  UNION
  SELECT x.id FROM deletions x JOIN repositories w ON w.id = x.subject_id JOIN namespaces n ON n.id = w.owner_namespace_id
    JOIN deletion_subjects s ON s.kind = 'organization' AND s.subject_id = n.organization_id JOIN above ON above.id = s.deletion_id
   WHERE x.kind = 'repository' AND x.state = 'waiting'
$$;

CREATE FUNCTION cxt_deletion_repositories(deletion text) RETURNS SETOF text
LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  SELECT s.subject_id FROM cxt_deletion_family(deletion) f JOIN deletion_subjects s ON s.deletion_id = f AND s.kind = 'repository'
$$;

-- What a deletion holds, for its owners: its names and which of them are
-- taken, the accounts a restore brings back, and the legal holds that keep
-- it.
CREATE FUNCTION cxt_read_deletion(read_id text) RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT jsonb_build_object('id', d.id, 'kind', d.kind, 'subject_id', d.subject_id, 'name', d.name, 'deleted_by', d.deleted_by, 'deleted_at', d.deleted_at,
    'state', d.state, 'bare', d.bare,
    'parent_deleted', cxt_deletion_above(d.id) <> '',
    'names', coalesce((SELECT jsonb_agg(jsonb_build_object('id', x.id, 'kind', x.kind, 'name', x.slug, 'taken', x.taken) ORDER BY x.kind, x.slug) FROM (
      SELECT r.record ->> 'id' AS id, 'enterprise' AS kind, r.record ->> 'slug' AS slug,
             EXISTS (SELECT 1 FROM enterprises e WHERE e.slug = r.record ->> 'slug') OR EXISTS (SELECT 1 FROM enterprise_slug_aliases a WHERE a.slug = r.record ->> 'slug') AS taken
        FROM deletion_records r WHERE r.deletion_id = d.id AND r.table_name = 'enterprises'
      UNION ALL SELECT r.record ->> 'organization_id', 'organization', r.record ->> 'slug',
             EXISTS (SELECT 1 FROM namespaces n WHERE n.slug = r.record ->> 'slug') OR EXISTS (SELECT 1 FROM namespace_aliases a WHERE a.slug = r.record ->> 'slug') OR EXISTS (SELECT 1 FROM users u WHERE u.username = r.record ->> 'slug')
        FROM deletion_records r WHERE r.deletion_id = d.id AND r.table_name = 'namespaces'
      UNION ALL SELECT r.record ->> 'id', 'repository', r.record ->> 'slug',
             d.kind = 'repository' AND EXISTS (SELECT 1 FROM repository_path_aliases a WHERE a.namespace_key = r.record ->> 'owner_namespace_id' AND a.path = r.record ->> 'slug')
        FROM deletion_records r WHERE r.deletion_id = d.id AND r.table_name = 'repositories') x), '[]'),
    'people', coalesce((SELECT jsonb_agg(jsonb_build_object('user_id', p.id, 'username', u.username, 'name', u.name, 'role', p.role) ORDER BY p.role <> 'owner', u.username) FROM (
      -- The role in what was deleted; whoever only has one in something inside
      -- it is a member. The creator of a repository is an owner of it
      -- without a membership.
      SELECT coalesce(r.record ->> 'user_id', r.record ->> 'owner_id') AS id,
             CASE WHEN bool_or(own.is AND coalesce(r.record ->> 'role', 'owner') = 'owner') THEN 'owner' WHEN bool_or(own.is AND r.record ->> 'role' = 'admin') THEN 'admin' ELSE 'member' END AS role
        FROM deletion_records r CROSS JOIN LATERAL (SELECT CASE d.kind WHEN 'repository' THEN r.table_name IN ('memberships', 'repositories') ELSE r.table_name = d.kind || '_memberships' END AS is) own
       WHERE r.deletion_id = d.id AND r.table_name IN ('enterprise_memberships', 'organization_memberships', 'memberships', 'repositories')
       GROUP BY 1) p JOIN users u ON u.id = p.id), '[]'),
    'holds', coalesce((SELECT jsonb_agg(jsonb_build_object('repository_id', h.repository_id, 'enterprise_id', h.enterprise_id) ORDER BY h.repository_id)
      FROM repository_legal_holds h JOIN cxt_deletion_repositories(d.id) x ON x = h.repository_id), '[]'))
    FROM deletions d WHERE d.id = read_id
$$;

-- The deletions that wait, for the work their age brings.
CREATE FUNCTION cxt_waiting_deletions(after_id text, at_most integer)
RETURNS TABLE (id text, kind text, subject_id text, name text, deleted_by text, deleted_at timestamptz, waived boolean, held boolean, above text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT d.id, d.kind, d.subject_id, d.name, d.deleted_by, d.deleted_at,
         EXISTS (SELECT 1 FROM deletion_subjects s JOIN repositories w ON w.id = s.subject_id WHERE s.deletion_id = d.id AND s.kind = 'repository' AND w.storage_waived),
         EXISTS (SELECT 1 FROM repository_legal_holds h JOIN cxt_deletion_repositories(d.id) x ON x = h.repository_id),
         cxt_deletion_above(d.id)
    FROM deletions d WHERE d.state = 'waiting' AND d.id > after_id ORDER BY d.id LIMIT at_most
$$;

-- Leaves the content of a deletion out of its spaces' storage, or counts it
-- again, and answers the spaces to count.
CREATE FUNCTION cxt_waive_deletion_storage(changed_id text, waived boolean) RETURNS SETOF text
LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  WITH changed AS (
    UPDATE repositories w SET storage_waived = waived FROM deletion_subjects s JOIN deletions d ON d.id = s.deletion_id AND d.state = 'waiting'
     WHERE s.deletion_id = changed_id AND s.kind = 'repository' AND w.id = s.subject_id AND w.storage_waived <> waived RETURNING w.owner_namespace_id)
  SELECT DISTINCT owner_namespace_id FROM changed WHERE owner_namespace_id IS NOT NULL
$$;

-- Decides that a waiting deletion, with those inside it, is deleted for
-- good. False: a legal hold keeps it.
CREATE FUNCTION cxt_finalize_deletion(final_id text, cause text, actor text, final_at timestamptz) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  family text[];
BEGIN
  IF NOT EXISTS (SELECT 1 FROM deletions WHERE id = final_id AND state = 'waiting' FOR UPDATE) THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'the deletion is not waiting';
  END IF;
  SELECT array_agg(f) INTO family FROM cxt_deletion_family(final_id) f;
  PERFORM 1 FROM deletions WHERE id = ANY (family) ORDER BY id FOR UPDATE;
  IF EXISTS (SELECT 1 FROM repository_legal_holds h JOIN deletion_subjects s ON s.kind = 'repository' AND s.subject_id = h.repository_id WHERE s.deletion_id = ANY (family)) THEN
    RETURN false;
  END IF;
  UPDATE deletions SET state = 'finalizing', state_at = final_at, final_cause = CASE WHEN id = final_id THEN cause ELSE 'parent' END, final_by = actor
   WHERE id = ANY (family) AND state = 'waiting';
  RETURN true;
END
$$;

-- Releases the legal holds on a waiting deletion that belong to enterprises
-- actor owns, or owned when they were deleted; all of them for the operator,
-- who is actor NULL.
CREATE FUNCTION cxt_release_deletion_holds(held_id text, actor text) RETURNS TABLE (repository_id text, enterprise_id text)
LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  DELETE FROM repository_legal_holds h USING cxt_deletion_repositories(held_id) x
   WHERE h.repository_id = x AND EXISTS (SELECT 1 FROM deletions d WHERE d.id = held_id AND d.state = 'waiting')
     AND (actor IS NULL
       OR EXISTS (SELECT 1 FROM enterprise_memberships m WHERE m.enterprise_id = h.enterprise_id AND m.user_id = actor AND m.role = 'owner')
       OR EXISTS (SELECT 1 FROM deletion_records r JOIN deletions d ON d.id = r.deletion_id AND d.state = 'waiting' AND NOT d.bare
                   WHERE r.table_name = 'enterprise_memberships' AND r.record ->> 'enterprise_id' = h.enterprise_id AND r.record ->> 'user_id' = actor AND r.record ->> 'role' = 'owner'))
  RETURNING h.repository_id, h.enterprise_id
$$;

-- The next repository whose content goes for good.
CREATE FUNCTION cxt_next_final_repository(after_id text) RETURNS TABLE (id text, deleted_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT w.id, w.deleted_at FROM deletions d JOIN deletion_subjects s ON s.deletion_id = d.id AND s.kind = 'repository' JOIN repositories w ON w.id = s.subject_id
   WHERE d.state = 'finalizing' AND w.deleted_at IS NOT NULL AND w.purged_at IS NULL AND w.id > after_id ORDER BY w.id LIMIT 1
$$;

-- Ends one deletion whose repositories hold nothing any more: deletes the
-- archive and what a deleted enterprise left. NULL: none is ready.
CREATE FUNCTION cxt_finish_deletion() RETURNS text
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  done text;
  gone text[];
BEGIN
  -- An e-mail about the end goes with its sending; one a server without a
  -- mailer never sends goes here.
  DELETE FROM deletion_emails WHERE kind = 'final' AND queued_at < now() - interval '30 days';
  SELECT d.id INTO done FROM deletions d
   WHERE d.state = 'finalizing' AND NOT EXISTS (SELECT 1 FROM deletion_subjects s JOIN repositories w ON w.id = s.subject_id
           WHERE s.deletion_id = d.id AND s.kind = 'repository' AND w.purged_at IS NULL)
   ORDER BY d.id LIMIT 1 FOR UPDATE SKIP LOCKED;
  IF done IS NULL THEN
    RETURN NULL;
  END IF;
  SELECT coalesce(array_agg(subject_id), '{}') INTO gone FROM deletion_subjects WHERE deletion_id = done AND kind = 'enterprise';
  DELETE FROM enterprise_scim_users WHERE enterprise_id = ANY (gone);
  UPDATE enterprise_scim_tokens SET name = 'deleted', token_hash = 'tkh_' || encode(sha256(convert_to(id, 'UTF8')), 'hex'),
         revoked_at = coalesce(revoked_at, now()), revoked_by = coalesce(revoked_by, 'system') WHERE enterprise_id = ANY (gone);
  DELETE FROM identity_group_pending WHERE enterprise_id = ANY (gone);
  DELETE FROM identity_group_changes WHERE enterprise_id = ANY (gone);
  DELETE FROM identity_group_grants WHERE enterprise_id = ANY (gone);
  DELETE FROM identity_groups WHERE enterprise_id = ANY (gone);
  DELETE FROM enterprise_access_denials WHERE enterprise_id = ANY (gone);
  DELETE FROM enterprise_access_policies WHERE enterprise_id = ANY (gone);
  DELETE FROM enterprise_ip_denials WHERE enterprise_id = ANY (gone);
  DELETE FROM enterprise_ip_policies WHERE enterprise_id = ANY (gone);
  DELETE FROM enterprise_retention_policies WHERE enterprise_id = ANY (gone);
  DELETE FROM repository_legal_holds WHERE enterprise_id = ANY (gone);
  DELETE FROM identity_group_mappings g USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND g.organization_id = s.subject_id;
  DELETE FROM identity_group_ended g USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND g.organization_id = s.subject_id;
  DELETE FROM setting_change_emails e USING setting_change_requests q, deletion_subjects s WHERE e.request_id = q.id AND s.deletion_id = done AND s.kind = q.kind AND s.subject_id = q.target_id;
  DELETE FROM setting_change_requests q USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = q.kind AND s.subject_id = q.target_id;
  DELETE FROM deletion_records WHERE deletion_id = done;
  -- Only what says that it is deleted for good may still be on its way.
  DELETE FROM deletion_emails WHERE deletion_id = done AND (kind <> 'final' OR state IN ('accepted', 'attention'));
  UPDATE deletions SET state = 'final', name = '', state_at = now() WHERE id = done;
  RETURN done;
END
$$;

-- Deletes the audit sink of each enterprise deleted for good once its outbox
-- is delivered, or at once when it is suspended.
CREATE FUNCTION cxt_drop_final_audit_sinks(dropped_at timestamptz) RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  WITH dropped AS (
    DELETE FROM enterprise_audit_sinks k USING deletions d
     WHERE d.kind = 'enterprise' AND d.subject_id = k.enterprise_id AND d.state = 'final'
       AND (k.lease_until IS NULL OR k.lease_until < dropped_at)
       AND (k.suspended_at IS NOT NULL OR NOT EXISTS (SELECT 1 FROM enterprise_audit_outbox o WHERE o.enterprise_id = k.enterprise_id))
    RETURNING 1)
  SELECT count(*) FROM dropped
$$;

-- The sealed secrets in the archive, for the rotation of their key
-- (cxt-admin identity-keys). The server's accounts may not execute these.
CREATE FUNCTION cxt_archived_secrets() RETURNS TABLE (kind text, enterprise_id text, revision text, sealed text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT 'archived_oidc', record ->> 'enterprise_id', record #>> '{record,revision}', record ->> 'sealed_secret' FROM deletion_records WHERE table_name = 'enterprise_oidc_connections'
  UNION ALL SELECT 'archived_saml_key', record ->> 'enterprise_id', record #>> '{record,revision}', record ->> 'sealed_key' FROM deletion_records WHERE table_name = 'enterprise_saml_connections'
  UNION ALL SELECT 'archived_saml_other', record ->> 'enterprise_id', record #>> '{record,rotation,id}', record ->> 'sealed_alternate_key' FROM deletion_records
   WHERE table_name = 'enterprise_saml_connections' AND (record #> '{record,rotation}' IS NOT NULL OR record ->> 'sealed_alternate_key' <> '')
$$;

CREATE FUNCTION cxt_reseal_archived(sealed_kind text, archived_enterprise text, old_value text, new_value text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  held text := CASE sealed_kind WHEN 'archived_oidc' THEN 'sealed_secret' WHEN 'archived_saml_key' THEN 'sealed_key' WHEN 'archived_saml_other' THEN 'sealed_alternate_key' END;
BEGIN
  IF held IS NULL OR new_value = '' THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'not a sealed value of the archive';
  END IF;
  UPDATE deletion_records SET record = jsonb_set(record, ARRAY[held], to_jsonb(new_value))
   WHERE record ->> 'enterprise_id' = archived_enterprise AND record ->> held = old_value
     AND table_name = CASE sealed_kind WHEN 'archived_oidc' THEN 'enterprise_oidc_connections' ELSE 'enterprise_saml_connections' END;
  RETURN FOUND;
END
$$;

REVOKE ALL ON FUNCTION cxt_archive_rows(text, text, text, text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION cxt_restore_rows(text, text, text, text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION cxt_archive_deletion(text, text, text, text, text, timestamptz, text[], text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION cxt_restore_deletion(text, jsonb, text[], timestamptz) FROM PUBLIC;

-- The storage count leaves out a repository whose storage is waived.
CREATE OR REPLACE VIEW storage_source_objects AS
SELECT d.namespace_id,
    'blob:'::text || b.hash AS object_key,
    COALESCE(m.stored_bytes, octet_length(b.bytes)::bigint) AS bytes
   FROM ( SELECT DISTINCT w.owner_namespace_id AS namespace_id,
            rb.hash
           FROM repo_blobs rb
             JOIN repos r ON r.id = rb.repo_id
             JOIN repositories w ON w.id = r.repository_id
          WHERE w.owner_namespace_id IS NOT NULL AND w.visibility IS DISTINCT FROM 'public'::text AND NOT w.storage_waived AND NOT (EXISTS ( SELECT 1
                   FROM storage_kept_blobs k
                  WHERE k.repo_id = rb.repo_id AND k.kind = rb.kind AND k.hash = rb.hash))) d
     JOIN blobs b ON b.hash = d.hash
     LEFT JOIN blob_remote_bodies m ON m.hash = b.hash
UNION ALL
 SELECT w.owner_namespace_id AS namespace_id,
    'secrets:'::text || s.repo_id AS object_key,
    octet_length(s.data::text)::bigint AS bytes
   FROM repo_secrets s
     JOIN repos r ON r.id = s.repo_id
     JOIN repositories w ON w.id = r.repository_id
  WHERE w.owner_namespace_id IS NOT NULL AND w.visibility IS DISTINCT FROM 'public'::text AND NOT w.storage_waived
UNION ALL
 SELECT w.owner_namespace_id AS namespace_id,
    (('defaults:'::text || s.repo_id) || ':'::text) || s.kind AS object_key,
    octet_length(s.data::text)::bigint AS bytes
   FROM repo_settings s
     JOIN repos r ON r.id = s.repo_id
     JOIN repositories w ON w.id = r.repository_id
  WHERE w.owner_namespace_id IS NOT NULL AND w.visibility IS DISTINCT FROM 'public'::text AND NOT w.storage_waived
UNION ALL
 SELECT w.owner_namespace_id AS namespace_id,
    (((('session:'::text || s.repo_id) || ':'::text) || s.provider) || ':'::text) || s.session_id AS object_key,
    octet_length(s.body::text)::bigint AS bytes
   FROM anchored_sessions s
     JOIN repos r ON r.id = s.repo_id
     JOIN repositories w ON w.id = r.repository_id
  WHERE w.owner_namespace_id IS NOT NULL AND w.visibility IS DISTINCT FROM 'public'::text AND NOT w.storage_waived
UNION ALL
 SELECT w.owner_namespace_id AS namespace_id,
    (('note:'::text || s.repo_id) || ':'::text) || s.id AS object_key,
    octet_length(s.body::text)::bigint AS bytes
   FROM anchored_notes s
     JOIN repos r ON r.id = s.repo_id
     JOIN repositories w ON w.id = r.repository_id
  WHERE w.owner_namespace_id IS NOT NULL AND w.visibility IS DISTINCT FROM 'public'::text AND NOT w.storage_waived;

CREATE OR REPLACE FUNCTION public.cxt_storage_refresh_key(ns text, obj text, why text)
 RETURNS void
 LANGUAGE plpgsql
AS $function$
DECLARE size bigint;
BEGIN
 IF ns IS NULL THEN RETURN; END IF;
 INSERT INTO storage_accounts(namespace_id) VALUES(ns) ON CONFLICT DO NOTHING;
 PERFORM 1 FROM storage_accounts WHERE namespace_id=ns FOR UPDATE;
 IF obj LIKE 'blob:%' THEN
 SELECT coalesce((SELECT m.stored_bytes FROM blob_remote_bodies m WHERE m.hash=b.hash), octet_length(b.bytes)) INTO size
 FROM blobs b WHERE b.hash=substr(obj,6) AND EXISTS (SELECT 1 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id JOIN repositories w ON w.id=r.repository_id WHERE rb.hash=b.hash AND w.owner_namespace_id=ns
   AND w.visibility IS DISTINCT FROM 'public' AND NOT w.storage_waived
   AND NOT EXISTS (SELECT 1 FROM storage_kept_blobs k WHERE k.repo_id=rb.repo_id AND k.kind=rb.kind AND k.hash=rb.hash));
 ELSIF obj LIKE 'defaults:%' THEN
 SELECT octet_length(s.data::text) INTO size FROM repo_settings s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE s.repo_id=substr(obj,10,71) AND s.kind=split_part(obj,':',4) AND w.owner_namespace_id=ns
   AND w.visibility IS DISTINCT FROM 'public' AND NOT w.storage_waived;
 ELSE SELECT octet_length(s.data::text) INTO size FROM repo_secrets s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE s.repo_id=substr(obj,9) AND w.owner_namespace_id=ns
   AND w.visibility IS DISTINCT FROM 'public' AND NOT w.storage_waived;
 END IF;
 size:=coalesce(size,0);
 -- Re-encoding an already owned immutable object must not disable reads.
 PERFORM cxt_storage_apply(ns,obj,size,why,why='payload.representation');
END $function$;

DO $revoke$
DECLARE name text;
BEGIN
  FOREACH name IN ARRAY ARRAY['cxt_deletion_parents(text)', 'cxt_deletion_roles(text, text)', 'cxt_read_deletion(text)', 'cxt_deletion_family(text)', 'cxt_deletion_above(text)', 'cxt_deletion_heir(text, text, text[])', 'cxt_forget_archived_repositories(text[], text)', 'cxt_forget_archived_access(text, text)', 'cxt_forget_archived_account(text, text)', 'cxt_deletion_repositories(text)', 'cxt_waiting_deletions(text, integer)',
    'cxt_waive_deletion_storage(text, boolean)', 'cxt_finalize_deletion(text, text, text, timestamptz)', 'cxt_release_deletion_holds(text, text)', 'cxt_next_final_repository(text)',
    'cxt_finish_deletion()', 'cxt_drop_final_audit_sinks(timestamptz)', 'cxt_archived_secrets()', 'cxt_reseal_archived(text, text, text, text)'] LOOP
    EXECUTE format('REVOKE ALL ON FUNCTION public.%s FROM PUBLIC', name);
  END LOOP;
END
$revoke$;

-- What was deleted before this migration. What one deletion took with it
-- carries its time to the microsecond. The names come from the audit log,
-- which has them for organizations and their repositories, or else from the
-- display name; a restore can choose others.
DO $before$
DECLARE
  one record;
  deletion text;
  orgs text[];
  spaces text[];
  repos_in text[];
BEGIN
  FOR one IN
    SELECT 1 AS rank, 'enterprise' AS kind, e.id, e.deleted_at,
           (SELECT a.actor_id FROM enterprise_audit_events a WHERE a.enterprise_id = e.id AND a.action = 'enterprise.deleted' ORDER BY a.created_at DESC LIMIT 1) AS actor,
           coalesce(e.record ->> 'name', '') AS name
      FROM enterprises e WHERE e.deleted_at IS NOT NULL
    UNION ALL SELECT 2, 'organization', o.id, o.deleted_at,
           (SELECT a.actor_id FROM organization_audit_events a WHERE a.organization_id = o.id AND a.action = 'organization.deleted' ORDER BY a.created_at DESC LIMIT 1),
           coalesce((SELECT a.reason FROM organization_audit_events a WHERE a.organization_id = o.id AND a.action = 'organization.deleted' ORDER BY a.created_at DESC LIMIT 1), o.name)
      FROM organizations o WHERE o.deleted_at IS NOT NULL
    UNION ALL SELECT 3, 'repository', w.id, w.deleted_at, w.deleted_by, w.name FROM repositories w WHERE w.deleted_at IS NOT NULL
    ORDER BY 1, 3
  LOOP
    CONTINUE WHEN EXISTS (SELECT 1 FROM deletion_subjects s WHERE s.kind = one.kind AND s.subject_id = one.id);
    deletion := 'del_' || md5(one.id);
    orgs := CASE one.kind WHEN 'organization' THEN ARRAY[one.id]
      WHEN 'enterprise' THEN ARRAY(SELECT o.id FROM organizations o JOIN enterprise_audit_events a ON a.enterprise_id = one.id AND a.action = 'organization.deleted' AND a.target_id = o.id WHERE o.deleted_at = one.deleted_at)
      ELSE '{}' END;
    spaces := ARRAY(SELECT namespace_id FROM organizations WHERE id = ANY (orgs));
    repos_in := CASE one.kind WHEN 'repository' THEN ARRAY[one.id]
      ELSE ARRAY(SELECT w.id FROM repositories w WHERE w.owner_namespace_id = ANY (spaces) AND w.deleted_at = one.deleted_at) END;
    CONTINUE WHEN one.kind = 'repository' AND EXISTS (SELECT 1 FROM repositories WHERE id = one.id AND purged_at IS NOT NULL);
    INSERT INTO deletions (id, kind, subject_id, name, deleted_by, deleted_at, state_at, bare) VALUES (deletion, one.kind, one.id, one.name, coalesce(one.actor, 'system'), one.deleted_at, one.deleted_at, true);
    INSERT INTO deletion_subjects (deletion_id, kind, subject_id)
      SELECT deletion, one.kind, one.id UNION SELECT deletion, 'organization', unnest(orgs) UNION SELECT deletion, 'repository', unnest(repos_in);
    IF EXISTS (SELECT 1 FROM repositories WHERE id = ANY (repos_in) AND purged_at IS NOT NULL) THEN
      UPDATE deletions SET state = 'finalizing', final_cause = 'before' WHERE id = deletion;
      CONTINUE;
    END IF;
    INSERT INTO deletion_records (deletion_id, table_name, record)
      SELECT deletion, held, record || jsonb_build_object('slug', coalesce(nullif(trim(both '-' from lower(regexp_replace(label, '[^A-Za-z0-9]+', '-', 'g'))), ''), 'restored-' || left(md5(record ->> 'id'), 12)))
        FROM (
          SELECT 'enterprises' AS held, to_jsonb(e) AS record, one.name AS label FROM enterprises e WHERE one.kind = 'enterprise' AND e.id = one.id
          UNION ALL SELECT 'organizations', to_jsonb(o), coalesce((SELECT a.reason FROM organization_audit_events a WHERE a.organization_id = o.id AND a.action = 'organization.deleted' ORDER BY a.created_at DESC LIMIT 1), o.name)
            FROM organizations o WHERE o.id = ANY (orgs)
          UNION ALL SELECT 'namespaces', to_jsonb(n), coalesce((SELECT a.reason FROM organization_audit_events a WHERE a.organization_id = n.organization_id AND a.action = 'organization.deleted' ORDER BY a.created_at DESC LIMIT 1), o.name)
            FROM namespaces n JOIN organizations o ON o.namespace_id = n.id WHERE n.id = ANY (spaces)) subject;
    INSERT INTO deletion_records (deletion_id, table_name, record)
      SELECT deletion, 'repositories', to_jsonb(w) || jsonb_build_object('slug', coalesce(
               (SELECT nullif(split_part(a.reason, '/', 2), '') FROM organization_audit_events a WHERE a.action = 'repository.deleted' AND a.target_id = w.id ORDER BY a.created_at DESC LIMIT 1),
               nullif(trim(both '-' from lower(regexp_replace(w.name, '[^A-Za-z0-9_]+', '-', 'g'))), ''), 'restored-' || left(md5(w.id), 12)))
        FROM repositories w WHERE w.id = ANY (repos_in);
    INSERT INTO deletion_records (deletion_id, table_name, record)
      SELECT deletion, held, jsonb_build_object(key, id, 'user_id', one.actor, 'role', 'owner', 'created_at', one.deleted_at)
        FROM (SELECT 'enterprise_memberships' AS held, 'enterprise_id' AS key, one.id AS id WHERE one.kind = 'enterprise'
              UNION ALL SELECT 'organization_memberships', 'organization_id', unnest(orgs)
              UNION ALL SELECT 'memberships', 'repository_id', unnest(repos_in)) owned
       WHERE one.actor IS NOT NULL;
    IF one.kind = 'enterprise' THEN
      INSERT INTO deletion_records (deletion_id, table_name, record)
        SELECT deletion, 'enterprise_organizations', jsonb_build_object('organization_id', unnest(orgs), 'enterprise_id', one.id);
    END IF;
    UPDATE repositories SET storage_waived = true WHERE id = ANY (repos_in);
    UPDATE storage_accounts SET reconcile_after = now() WHERE namespace_id IN (SELECT owner_namespace_id FROM repositories WHERE id = ANY (repos_in));
  END LOOP;
END
$before$;
