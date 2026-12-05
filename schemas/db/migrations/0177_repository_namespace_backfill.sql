-- 0177: every repository belongs to a space.
--
-- A repository's space is owner_namespace_id: the personal space of a user or
-- the space of an organization. Repositories made before spaces existed kept
-- it NULL and were found by their address alone (owner_username and slug,
-- with repository_path_aliases). Everything that works per space skipped
-- them: storage accounting (0044 counts only repositories with a space), the
-- plan of the space and its limit, the billing page, the check of who may
-- manage a plan, and repository transfers (a request records its source
-- space).
--
-- Each such repository is given the personal space of the user its address
-- names (owner_username): the space an address cxthub.io/<user>/<repository>
-- already stands for. An organization's address is never on a repository
-- without a space, because organization repositories were always made in
-- their organization's space. The address stays as it is; the trigger of 0054
-- also reserves it under the space's key, so it keeps resolving both ways.
--
-- The migration stops, changing nothing, when a repository without a space
-- names a user that has no personal space, or no user at all: the operator
-- makes that space first (the server makes one when that user signs in or
-- makes a repository) and applies again.
--
-- Storage starts counting at once: the trigger of 0044 on owner_namespace_id
-- reconciles each space a repository joins, in this transaction, so its
-- account holds the repository's payloads when the migration commits.
DO $$
DECLARE missing text;
BEGIN
  SELECT string_agg(r.owner_username || '/' || r.slug, ', ' ORDER BY r.owner_username, r.slug)
    INTO missing
    FROM repositories r
   WHERE NULLIF(r.owner_namespace_id, '') IS NULL
     AND NOT EXISTS (
       SELECT 1 FROM users u JOIN namespaces n ON n.kind = 'user' AND n.user_id = u.id
        WHERE u.username = r.owner_username);
  IF missing IS NOT NULL THEN
    RAISE EXCEPTION 'repositories without a space name users without a personal space: %', missing
      USING HINT = 'make those personal spaces first, then apply again';
  END IF;
END $$;

UPDATE repositories r
   SET owner_namespace_id = n.id
  FROM users u
  JOIN namespaces n ON n.kind = 'user' AND n.user_id = u.id
 WHERE NULLIF(r.owner_namespace_id, '') IS NULL
   AND u.username = r.owner_username;
