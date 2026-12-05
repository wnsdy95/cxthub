-- 0180: a repository can take over the old address of a repository that
-- moved away.
--
-- When a repository is renamed or moved, its old address stays reserved for it
-- in repository_path_aliases (0054): the old address keeps leading to it, and
-- no other repository can be given that address. A namespace's owner may now
-- give such an old address to a new or renamed repository of the namespace, as
-- on GitHub: the old address then leads to the new repository, and stops
-- leading to the one that moved.
--
-- The server's runtime account reads and inserts aliases (the reservation
-- trigger runs as the account that writes repositories) but deletes none. It
-- releases an old address through cxt_release_repository_path, which runs with
-- the rights of the account that applied this migration and deletes only an
-- old address: the alias rows at the given namespace keys and path whose
-- repository has another address now. The address a repository has now is
-- never released: the function refuses it. It answers how many rows it
-- deleted. No other caller is allowed: execution is revoked from PUBLIC, and
-- schemas/db/runtime_rights/0180.sql grants it to the accounts that write repos.
--
-- It changes no row and destroys nothing.
CREATE FUNCTION cxt_release_repository_path(release_keys text[], release_path text) RETURNS integer
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  released integer;
BEGIN
  IF release_keys IS NULL OR cardinality(release_keys) = 0 OR COALESCE(release_path, '') = '' THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'no address to release';
  END IF;
  IF EXISTS (
    SELECT 1 FROM repository_path_aliases a JOIN repositories r ON r.id = a.repository_id
     WHERE a.namespace_key = ANY(release_keys) AND a.path = release_path
       AND r.slug = release_path
       AND (COALESCE(NULLIF(r.owner_namespace_id, ''), 'handle:' || r.owner_username) = a.namespace_key
            OR 'handle:' || r.owner_username = a.namespace_key)) THEN
    RAISE EXCEPTION USING ERRCODE = '23505', MESSAGE = 'this is the address a repository has now';
  END IF;
  DELETE FROM repository_path_aliases WHERE namespace_key = ANY(release_keys) AND path = release_path;
  GET DIAGNOSTICS released = ROW_COUNT;
  RETURN released;
END
$$;

REVOKE ALL ON FUNCTION cxt_release_repository_path(text[], text) FROM PUBLIC;
