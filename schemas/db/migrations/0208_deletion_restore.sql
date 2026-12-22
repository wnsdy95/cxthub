-- 0208: a deleted repository, organization or enterprise can be restored.
--
-- Run schemas/db/runtime_rights/0208.sql right after this migration: until
-- then deleting fails with "permission denied for function
-- cxt_archive_deletion", and nothing is deleted.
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
-- reads for a deleted enterprise stays where it is: SCIM people and tokens,
-- identity groups with their mappings and changes, the IP, access and
-- retention policies, legal holds and the audit sink.
--
-- It adds three empty tables and changes no row.

CREATE TABLE deletions (
    id          TEXT PRIMARY KEY CHECK (btrim(id) <> ''),
    kind        TEXT NOT NULL CHECK (kind IN ('repository', 'organization', 'enterprise')),
    subject_id  TEXT NOT NULL,
    name        TEXT NOT NULL,
    deleted_by  TEXT NOT NULL,
    deleted_at  TIMESTAMPTZ NOT NULL,
    state       TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'restored', 'finalizing', 'final')),
    state_at    TIMESTAMPTZ NOT NULL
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

CREATE TABLE deletion_records (
    deletion_id TEXT   NOT NULL REFERENCES deletions (id) ON DELETE CASCADE,
    seq         BIGINT GENERATED ALWAYS AS IDENTITY,
    table_name  TEXT   NOT NULL,
    record      JSONB  NOT NULL,
    PRIMARY KEY (deletion_id, seq)
);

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
  UPDATE repositories r SET deleted_at = NULL, deleted_by = NULL, slug = named.slug, webhook_url = named.webhook_url,
         owner_username = coalesce((SELECT n.slug FROM namespaces n WHERE n.id = r.owner_namespace_id), named.owner_username),
         visibility = CASE WHEN r.gh_visibility_sync THEN 'private' ELSE r.visibility END,
         gh_synced_at = CASE WHEN r.gh_visibility_sync THEN NULL ELSE r.gh_synced_at END
    FROM (SELECT record ->> 'id' AS id, coalesce(new_names ->> (record ->> 'id'), record ->> 'slug') AS slug,
                 record ->> 'webhook_url' AS webhook_url, record ->> 'owner_username' AS owner_username
            FROM deletion_records WHERE deletion_id = restored_id AND table_name = 'repositories') named
   WHERE r.id = named.id AND r.purged_at IS NULL;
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
  UPDATE deletions SET state = 'restored', state_at = restored_at WHERE id = restored_id;
  RETURN left_out;
END
$$;

REVOKE ALL ON FUNCTION cxt_archive_rows(text, text, text, text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION cxt_restore_rows(text, text, text, text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION cxt_archive_deletion(text, text, text, text, text, timestamptz, text[], text[]) FROM PUBLIC;
REVOKE ALL ON FUNCTION cxt_restore_deletion(text, jsonb, text[], timestamptz) FROM PUBLIC;
