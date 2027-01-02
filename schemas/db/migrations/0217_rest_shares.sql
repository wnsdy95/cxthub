SET LOCAL lock_timeout='5s';

-- 0217: a person shows teammates what is not pushed yet.
--
-- Run schemas/db/runtime_rights/0217.sql right after this migration: the API
-- and MCP of this release do not start without it.
--
-- rest_shares holds one row for a person and a repository whose sessions
-- teammates may read before they are pushed, from since on. A row whose
-- ended_at is set is off: a change of the repository or of the person's
-- membership ended it, and the row stays so that the person can be told. A
-- person who turns it off has no row. No row, and a row that has ended, show
-- nothing.
--
-- since is the server's time. A row that ended and is turned on again gets a
-- new one: what was said in between stays closed.
--
-- anchored_sessions.clock_ahead_ns keeps, in nanoseconds, the most the earlier
-- reports of a session seemed to end after they arrived: at least by so much
-- the clock behind their times runs ahead. since is compared with those times,
-- and a report that came later than its last record shows less of it. 0 for
-- what is stored so far: when the server replaces a report, it adds what that
-- one shows.
--
-- The triggers end the rows in the transaction of the change, so that no
-- writer can leave one behind:
--   * a repository that becomes public, is archived, is deleted or moves to
--     another space ends every row there;
--   * a person who leaves a repository, an organization or a team ends their
--     own rows in the repositories that membership gave them, and a team that
--     loses a repository ends those of its members there. These two run
--     before the row goes: deleting a team deletes its members and its grants
--     one after the other, and whichever is first finds the other still there.
-- A role that ends in another way (a lower base role, a GitHub team that
-- lapses) ends no row; the server asks for the role at every read.
--
-- A sixth trigger, on rest_shares itself, moves the mark that open pages
-- follow (repository_revisions.evidence) whenever a row ends: a teammate's
-- open page then reads again within seconds and loses what is closed. The
-- server moves that mark itself when a person turns it on or off.
--
-- The functions run with the rights of the account that applied the
-- migration: whoever deletes a membership needs no right on rest_shares.
--
-- Locks: one new table and six triggers, five of them on existing tables, a short SHARE ROW EXCLUSIVE lock on
-- repositories, memberships, organization_memberships, team_memberships and
-- team_repository_grants, and a short ACCESS EXCLUSIVE lock on
-- anchored_sessions for its new column. No row is read or written.

CREATE TABLE rest_shares (
    repo_id  TEXT        NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    account  TEXT        NOT NULL CHECK (btrim(account) <> ''),
    since    TIMESTAMPTZ NOT NULL,
    ended_at TIMESTAMPTZ,
    PRIMARY KEY (repo_id, account)
);
CREATE INDEX rest_shares_account ON rest_shares (account);

-- In the order of the repositories, so that two changes at once do not wait
-- for each other.
CREATE FUNCTION cxt_rest_shares_ended() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  INSERT INTO repository_revisions (repo_id, graph, pending, evidence)
  SELECT DISTINCT now_row.repo_id, 0, 0, 1
    FROM now_rows now_row JOIN old_rows old_row USING (repo_id, account)
   WHERE now_row.ended_at IS NOT NULL AND old_row.ended_at IS NULL
   ORDER BY now_row.repo_id
  ON CONFLICT (repo_id) DO UPDATE SET evidence = repository_revisions.evidence + 1;
  RETURN NULL;
END
$$;
REVOKE ALL ON FUNCTION cxt_rest_shares_ended() FROM PUBLIC;

CREATE TRIGGER rest_shares_ended AFTER UPDATE ON rest_shares
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS now_rows FOR EACH STATEMENT
    EXECUTE FUNCTION cxt_rest_shares_ended();

ALTER TABLE anchored_sessions ADD COLUMN clock_ahead_ns BIGINT NOT NULL DEFAULT 0;

CREATE FUNCTION cxt_end_rest_shares_of_repository() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE rest_shares SET ended_at = clock_timestamp()
   WHERE ended_at IS NULL AND repo_id IN (SELECT id FROM repos WHERE repository_id = NEW.id);
  RETURN NULL;
END
$$;
REVOKE ALL ON FUNCTION cxt_end_rest_shares_of_repository() FROM PUBLIC;

CREATE TRIGGER end_rest_shares_of_repository AFTER UPDATE ON repositories FOR EACH ROW
    WHEN ((NEW.visibility = 'public' AND OLD.visibility IS DISTINCT FROM 'public')
       OR (NEW.archived AND NOT OLD.archived)
       OR (NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL)
       OR NEW.owner_namespace_id IS DISTINCT FROM OLD.owner_namespace_id
       OR (NEW.owner_namespace_id IS NULL AND NEW.owner_id IS DISTINCT FROM OLD.owner_id))
    EXECUTE FUNCTION cxt_end_rest_shares_of_repository();

CREATE FUNCTION cxt_end_rest_shares_of_member() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE rest_shares SET ended_at = clock_timestamp()
   WHERE ended_at IS NULL AND account = OLD.user_id
     AND repo_id IN (SELECT id FROM repos WHERE repository_id = OLD.repository_id);
  RETURN NULL;
END
$$;
REVOKE ALL ON FUNCTION cxt_end_rest_shares_of_member() FROM PUBLIC;

CREATE TRIGGER end_rest_shares_of_member AFTER DELETE ON memberships FOR EACH ROW
    EXECUTE FUNCTION cxt_end_rest_shares_of_member();

CREATE FUNCTION cxt_end_rest_shares_of_organization_member() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE rest_shares SET ended_at = clock_timestamp()
   WHERE ended_at IS NULL AND account = OLD.user_id
     AND repo_id IN (SELECT r.id FROM organizations o
                       JOIN repositories w ON w.owner_namespace_id = o.namespace_id
                       JOIN repos r ON r.repository_id = w.id
                      WHERE o.id = OLD.organization_id);
  RETURN NULL;
END
$$;
REVOKE ALL ON FUNCTION cxt_end_rest_shares_of_organization_member() FROM PUBLIC;

CREATE TRIGGER end_rest_shares_of_organization_member AFTER DELETE ON organization_memberships FOR EACH ROW
    EXECUTE FUNCTION cxt_end_rest_shares_of_organization_member();

CREATE FUNCTION cxt_end_rest_shares_of_team_member() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE rest_shares SET ended_at = clock_timestamp()
   WHERE ended_at IS NULL AND account = OLD.user_id
     AND repo_id IN (SELECT r.id FROM team_repository_grants g
                       JOIN repos r ON r.repository_id = g.repository_id
                      WHERE g.team_id = OLD.team_id);
  RETURN OLD;
END
$$;
REVOKE ALL ON FUNCTION cxt_end_rest_shares_of_team_member() FROM PUBLIC;

CREATE TRIGGER end_rest_shares_of_team_member BEFORE DELETE ON team_memberships FOR EACH ROW
    EXECUTE FUNCTION cxt_end_rest_shares_of_team_member();

CREATE FUNCTION cxt_end_rest_shares_of_team_grant() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE rest_shares SET ended_at = clock_timestamp()
   WHERE ended_at IS NULL
     AND account IN (SELECT user_id FROM effective_team_memberships WHERE team_id = OLD.team_id)
     AND repo_id IN (SELECT id FROM repos WHERE repository_id = OLD.repository_id);
  RETURN OLD;
END
$$;
REVOKE ALL ON FUNCTION cxt_end_rest_shares_of_team_grant() FROM PUBLIC;

CREATE TRIGGER end_rest_shares_of_team_grant BEFORE DELETE ON team_repository_grants FOR EACH ROW
    EXECUTE FUNCTION cxt_end_rest_shares_of_team_grant();
