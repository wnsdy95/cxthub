SET LOCAL lock_timeout='5s';
-- 0196: repositories, organizations and enterprises can be deleted (the
-- owner's decision of 2026-12-07).
--
-- A deleted repository, organization, enterprise or namespace keeps its row
-- as a tombstone: deleted_at says when it was deleted, and the server answers
-- 404 for it from then on. Its name is scrubbed in the same transaction
-- (a namespace or enterprise slug becomes deleted-<id>, which no real slug
-- can be since a slug has no underscore; a repository's slug and owner handle
-- become empty, and so does its webhook URL, which may hold a secret), so the
-- name can be used again at once. Audit events, billing rows and the storage
-- ledgers stay with the tombstone as history.
--
-- repositories.deleted_by is the user who deleted it, and purged_at says the
-- maintenance has deleted its content: the repos rows (the content store) of
-- a deleted repository, and everything they hold, are deleted a batch at a
-- time afterwards, so the deletion itself never waits on the space's storage
-- row for long. The partial index finds the repositories left to purge.
--
-- The rows that grant something on a deleted thing (memberships, teams,
-- policies, invites, aliases, enterprise connections and their sealed
-- secrets) are deleted in the deletion transaction. The server's runtime
-- account deletes some of these tables already; the rest it may not delete,
-- so the deletion goes through the SECURITY DEFINER functions below, which
-- run with the rights of the account that applied this migration and each
-- refuse a repository, organization or enterprise that is not deleted:
--
--   cxt_release_deleted_repository(id)    the aliases (old addresses),
--     invites (an invite to several repositories moves to another of them),
--     break-glass grants, team grants, memberships and pending
--     notifications of a deleted repository. Called after the slug is
--     scrubbed, since the reservation trigger keeps the old address then.
--   cxt_release_deleted_organization(id)  the memberships, teams, policies,
--     break-glass grants, namespace aliases, the old addresses kept under its
--     namespace and slugs (of repositories that moved out too), GitHub
--     connection, enterprise link, join requests and invitations of a
--     deleted organization whose repositories are all deleted. Called before
--     the slug is scrubbed, since it reads the slug.
--   cxt_release_deleted_enterprise(id)    the memberships, organization
--     links, slug aliases, domains, OIDC, SAML and federation rows, owner
--     recovery, assurances, join requests and invitations of a deleted
--     enterprise with no organization left. The audit sink stays until the
--     audit outbox is delivered; the maintenance then deletes it.
--   cxt_purge_deleted_repo_rows(repo, n)  up to n rows that a repos row of a
--     deleted repository holds, one table at a time, children first; it
--     answers how many it deleted (0 when none is left). The blobs go before,
--     through the store, which keeps every blob another repository holds.
--   cxt_purge_deleted_repo(repo)          the repos row itself once it holds
--     nothing; another repository's alias that names it as its context
--     forgets it.
--
-- No other caller is allowed: execution is revoked from PUBLIC, and
-- schemas/db/runtime_rights/0196.sql grants it to the accounts that write
-- repos, as for 0181.
--
-- The last-owner triggers of organizations and enterprises now let the
-- memberships of a deleted organization or enterprise go.
--
-- Locks: each ALTER TABLE adds a nullable column with no default (no row is
-- rewritten) under the table's ACCESS EXCLUSIVE lock, held until commit; the
-- index reads repositories once. Each wait is bounded by lock_timeout.

ALTER TABLE repositories
    ADD COLUMN deleted_at TIMESTAMPTZ,
    ADD COLUMN deleted_by TEXT,
    ADD COLUMN purged_at TIMESTAMPTZ;
ALTER TABLE organizations ADD COLUMN deleted_at TIMESTAMPTZ;
ALTER TABLE enterprises ADD COLUMN deleted_at TIMESTAMPTZ;
ALTER TABLE namespaces ADD COLUMN deleted_at TIMESTAMPTZ;

CREATE INDEX repositories_unpurged_tombstones ON repositories (id)
    WHERE deleted_at IS NOT NULL AND purged_at IS NULL;

CREATE OR REPLACE FUNCTION cxt_require_organization_owner() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    checked_organization_id TEXT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        checked_organization_id := OLD.organization_id;
    ELSE
        checked_organization_id := NEW.organization_id;
    END IF;

    PERFORM pg_advisory_xact_lock(hashtextextended(checked_organization_id, 1));
    -- Cascading Enterprise deletion removes memberships intentionally, and a
    -- deleted organization (0196) keeps none.
    IF NOT EXISTS (SELECT 1 FROM organizations WHERE id = checked_organization_id AND deleted_at IS NULL) THEN
        RETURN NULL;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM organization_memberships
        WHERE organization_id = checked_organization_id AND role = 'owner'
    ) THEN
        RAISE EXCEPTION 'enterprise % must retain at least one owner', checked_organization_id
            USING ERRCODE = 'unique_violation';
    END IF;
    RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION cxt_require_enterprise_account_owner() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE eid text;
BEGIN
 eid:=COALESCE(NEW.enterprise_id,OLD.enterprise_id);
 PERFORM pg_advisory_xact_lock(hashtextextended(eid,2));
 IF EXISTS(SELECT 1 FROM enterprises WHERE id=eid AND deleted_at IS NULL) AND NOT EXISTS(SELECT 1 FROM enterprise_memberships WHERE enterprise_id=eid AND role='owner') THEN
  RAISE EXCEPTION 'enterprise requires an owner' USING ERRCODE='23514';
 END IF;
 RETURN NULL;
END $$;

CREATE FUNCTION cxt_release_deleted_repository(released_id text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM repositories WHERE id = released_id AND deleted_at IS NOT NULL AND slug = '') THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'the repository is not deleted';
  END IF;
  DELETE FROM repository_path_aliases WHERE repository_id = released_id;
  -- An invite to several repositories (from the ownership migration) loses
  -- only this one: an invite made for it moves to the first of its other
  -- targets still there, and goes only when none is left.
  DELETE FROM repository_invite_targets WHERE repository_id = released_id;
  UPDATE invites i SET repository_id = moved.repository_id
    FROM (SELECT DISTINCT ON (t.token) t.token, t.repository_id
            FROM repository_invite_targets t
            JOIN invites v ON v.token = t.token AND v.repository_id = released_id
            JOIN repositories r ON r.id = t.repository_id AND r.deleted_at IS NULL
           ORDER BY t.token, t.repository_id) moved
   WHERE i.token = moved.token;
  DELETE FROM repository_invite_targets t USING invites i
   WHERE i.token = t.token AND i.repository_id = released_id;
  DELETE FROM invites WHERE repository_id = released_id;
  DELETE FROM organization_break_glass_grants WHERE repository_id = released_id;
  DELETE FROM team_repository_grants WHERE repository_id = released_id;
  DELETE FROM memberships WHERE repository_id = released_id;
  DELETE FROM notification_outbox WHERE repository_id = released_id;
END
$$;

CREATE FUNCTION cxt_release_deleted_organization(released_id text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  released_namespace text;
  released_slug text;
BEGIN
  SELECT o.namespace_id, n.slug INTO released_namespace, released_slug
    FROM organizations o JOIN namespaces n ON n.id = o.namespace_id
   WHERE o.id = released_id AND o.deleted_at IS NOT NULL AND n.deleted_at IS NOT NULL;
  IF NOT FOUND THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'the organization is not deleted';
  END IF;
  -- Its slug is read here, so it is released before the slug is scrubbed.
  IF released_slug = 'deleted-' || released_namespace THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'release the organization before its slug is scrubbed';
  END IF;
  IF EXISTS (SELECT 1 FROM repositories WHERE owner_namespace_id = released_namespace AND deleted_at IS NULL) THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'the organization still has a repository';
  END IF;
  DELETE FROM teams WHERE organization_id = released_id;
  DELETE FROM organization_memberships WHERE organization_id = released_id;
  DELETE FROM organization_policies WHERE organization_id = released_id;
  DELETE FROM organization_break_glass_grants WHERE organization_id = released_id;
  DELETE FROM github_team_members WHERE namespace_id = released_namespace OR organization_id = released_id;
  DELETE FROM github_connections WHERE id = released_namespace;
  -- The old addresses of repositories that moved out of the organization
  -- stay under its namespace and under handle:<slug> for its slug and every
  -- slug it had (0054), and would lead to them from an organization that
  -- takes the name again. A slug is unique across users, namespaces and
  -- namespace aliases, so these keys are this organization's alone.
  DELETE FROM repository_path_aliases
   WHERE namespace_key = released_namespace
      OR namespace_key = 'handle:' || released_slug
      OR namespace_key IN (SELECT 'handle:' || slug FROM namespace_aliases WHERE namespace_id = released_namespace);
  DELETE FROM namespace_aliases WHERE namespace_id = released_namespace;
  DELETE FROM enterprise_join_requests WHERE organization_id = released_id;
  DELETE FROM enterprise_organizations WHERE organization_id = released_id;
  DELETE FROM invitation_emails WHERE invitation_id IN
    (SELECT id FROM collaboration_invites WHERE kind = 'organization' AND space_id = released_id);
  DELETE FROM collaboration_invites WHERE kind = 'organization' AND space_id = released_id;
END
$$;

CREATE FUNCTION cxt_release_deleted_enterprise(released_id text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM enterprises WHERE id = released_id AND deleted_at IS NOT NULL) THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'the enterprise is not deleted';
  END IF;
  IF EXISTS (SELECT 1 FROM enterprise_organizations eo JOIN organizations o ON o.id = eo.organization_id
              WHERE eo.enterprise_id = released_id AND o.deleted_at IS NULL) THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'the enterprise still has an organization';
  END IF;
  DELETE FROM enterprise_join_requests WHERE enterprise_id = released_id;
  DELETE FROM enterprise_organizations WHERE enterprise_id = released_id;
  DELETE FROM enterprise_memberships WHERE enterprise_id = released_id;
  DELETE FROM enterprise_slug_aliases WHERE enterprise_id = released_id;
  DELETE FROM enterprise_domains WHERE enterprise_id = released_id;
  DELETE FROM enterprise_oidc_attempts WHERE enterprise_id = released_id;
  DELETE FROM enterprise_oidc_connections WHERE enterprise_id = released_id;
  DELETE FROM enterprise_saml_replays WHERE enterprise_id = released_id;
  DELETE FROM enterprise_saml_attempts WHERE enterprise_id = released_id;
  DELETE FROM enterprise_saml_connections WHERE enterprise_id = released_id;
  DELETE FROM enterprise_federation_sessions WHERE enterprise_id = released_id;
  DELETE FROM enterprise_federation_identities WHERE enterprise_id = released_id;
  DELETE FROM enterprise_credential_assurances WHERE enterprise_id = released_id;
  DELETE FROM enterprise_assurance_policies WHERE enterprise_id = released_id;
  DELETE FROM enterprise_owner_repair_sessions WHERE enterprise_id = released_id;
  DELETE FROM enterprise_owner_recovery WHERE enterprise_id = released_id;
  DELETE FROM invitation_emails WHERE invitation_id IN
    (SELECT id FROM collaboration_invites WHERE kind = 'enterprise' AND space_id = released_id);
  DELETE FROM collaboration_invites WHERE kind = 'enterprise' AND space_id = released_id;
END
$$;

CREATE FUNCTION cxt_purge_deleted_repo_rows(purged_repo text, batch_limit integer) RETURNS integer
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  held text;
  removed integer;
BEGIN
  IF batch_limit IS NULL OR batch_limit < 1 OR batch_limit > 1000 THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'the batch is 1 to 1000 rows';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM repos r JOIN repositories w ON w.id = r.repository_id
                  WHERE r.id = purged_repo AND w.deleted_at IS NOT NULL) THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'the repository is not deleted';
  END IF;
  -- Children first: the tables whose foreign key to repos goes through
  -- another table (session commits, summaries, publications and usage, read
  -- preparations, pull commits, ledger ids) come before it, so that no batch
  -- cascades to more rows than it names.
  FOREACH held IN ARRAY ARRAY[
    'anchored_session_replaced_reports', 'anchored_session_removals', 'anchored_notes',
    'anchored_session_commits', 'anchored_session_summaries', 'anchored_session_publications',
    'anchored_session_usage', 'anchored_sessions', 'doc_read_block_preparations_v3',
    'doc_finalization_jobs', 'remote_git_pull_commits', 'remote_git_pulls', 'remote_git_commits',
    'remote_git_branches', 'remote_git_pushes', 'remote_git_state', 'reported_collectors',
    'reported_worktrees', 'claimed_pushes', 'branch_ledger_ids', 'branch_lifetimes',
    'repository_revisions', 'repository_catalog_state', 'repo_secrets', 'repo_settings'] LOOP
    EXECUTE format('DELETE FROM %I WHERE ctid = ANY(ARRAY(SELECT ctid FROM %I WHERE repo_id = $1 LIMIT $2))', held, held)
      USING purged_repo, batch_limit;
    GET DIAGNOSTICS removed = ROW_COUNT;
    IF removed > 0 THEN
      RETURN removed;
    END IF;
  END LOOP;
  RETURN 0;
END
$$;

CREATE FUNCTION cxt_purge_deleted_repo(purged_repo text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM repos r JOIN repositories w ON w.id = r.repository_id
                  WHERE r.id = purged_repo AND w.deleted_at IS NOT NULL) THEN
    RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'the repository is not deleted';
  END IF;
  IF EXISTS (SELECT 1 FROM repo_blobs WHERE repo_id = purged_repo)
     OR EXISTS (SELECT 1 FROM repo_secrets WHERE repo_id = purged_repo)
     OR EXISTS (SELECT 1 FROM repo_settings WHERE repo_id = purged_repo) THEN
    RETURN false;
  END IF;
  UPDATE repository_path_aliases SET context_repo_id = NULL WHERE context_repo_id = purged_repo;
  DELETE FROM repos WHERE id = purged_repo;
  RETURN true;
END
$$;

REVOKE ALL ON FUNCTION cxt_release_deleted_repository(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION cxt_release_deleted_organization(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION cxt_release_deleted_enterprise(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION cxt_purge_deleted_repo_rows(text, integer) FROM PUBLIC;
REVOKE ALL ON FUNCTION cxt_purge_deleted_repo(text) FROM PUBLIC;
