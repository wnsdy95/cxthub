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
-- A user named so who has no personal space yet gets one first, as 0037 gave
-- every user of its time and as the server does when a user signs in or makes
-- a repository: id 'ns_' || md5('user:' || user id), slug the username. The
-- migration stops, changing nothing, when a repository without a space names
-- no user, or a user whose name another space (an organization or an
-- enterprise) holds: the operator settles that address and applies again.
--
-- Storage starts counting at once: the trigger of 0044 on owner_namespace_id
-- reconciles each space a repository joins, in this transaction, so its
-- account holds the repository's payloads when the migration commits.
INSERT INTO namespaces (id, slug, kind, user_id)
SELECT DISTINCT 'ns_' || md5('user:' || u.id), u.username, 'user', u.id
  FROM repositories r
  JOIN users u ON u.username = r.owner_username
 WHERE NULLIF(r.owner_namespace_id, '') IS NULL
   AND u.username <> ''
   AND NOT EXISTS (SELECT 1 FROM namespaces n WHERE n.kind = 'user' AND n.user_id = u.id)
ON CONFLICT DO NOTHING;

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
    RAISE EXCEPTION 'repositories without a space name no user with a personal space: %', missing
      USING HINT = 'the address names no user, or another space holds that name; settle it, then apply again';
  END IF;
END $$;

UPDATE repositories r
   SET owner_namespace_id = n.id
  FROM users u
  JOIN namespaces n ON n.kind = 'user' AND n.user_id = u.id
 WHERE NULLIF(r.owner_namespace_id, '') IS NULL
   AND u.username = r.owner_username;
