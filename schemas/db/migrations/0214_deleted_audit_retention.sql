-- 0214: the audit log of what is deleted for good is kept for one year.
--
-- Run schemas/db/runtime_rights/0214.sql right after this migration and
-- before starting the API of this release, which refuses to start without
-- that right.
--
-- An organization or enterprise that is deleted for good leaves its audit log
-- behind. The maintenance of deleted repositories erases it one year after
-- that (deletions.state_at of a final deletion), a batch at a time, with the
-- function made here. The year is part of the function: the server's account
-- can erase nothing sooner, and still has no right to delete audit events.
-- What is there, waits for its restore or was restored is never erased, nor
-- what the logs of an organization or enterprise that is still there say
-- about something deleted.
--
-- It creates one function. It changes, reads and locks no table.
SET LOCAL lock_timeout='5s';

-- Erases at most at_most events of each of the two logs, and says how many
-- it erased. 0 means that none is left for now.
CREATE FUNCTION cxt_erase_final_audit(at_most integer) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  over text[];
  of_organizations bigint;
  of_enterprises bigint;
BEGIN
  IF at_most IS NULL OR at_most < 1 OR at_most > 1000 THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'a batch erases 1 to 1000 events';
  END IF;
  -- Nothing is deleted for good under a legal hold. One that is there all the
  -- same keeps the whole deletion's logs.
  SELECT coalesce(array_agg(d.id), '{}') INTO over FROM deletions d
   WHERE d.state = 'final' AND d.kind <> 'repository' AND d.state_at < now() - interval '1 year'
     AND NOT EXISTS (SELECT 1 FROM repository_legal_holds h JOIN repositories w ON w.id = h.repository_id
           LEFT JOIN namespaces n ON n.id = w.owner_namespace_id
           JOIN deletion_subjects s ON s.deletion_id = d.id
            AND ((s.kind = 'repository' AND s.subject_id = w.id) OR (s.kind = 'organization' AND s.subject_id = n.organization_id)
              OR (s.kind = 'enterprise' AND s.subject_id = h.enterprise_id)));
  DELETE FROM organization_audit_events WHERE id IN (
    SELECT a.id FROM deletion_subjects s JOIN organizations o ON o.id = s.subject_id AND o.deleted_at IS NOT NULL
      JOIN organization_audit_events a ON a.organization_id = o.id
     WHERE s.kind = 'organization' AND s.deletion_id = ANY (over) LIMIT at_most);
  GET DIAGNOSTICS of_organizations = ROW_COUNT;
  -- An event that the enterprise's audit log delivery still has to send goes
  -- after it was sent, or with the delivery (cxt_drop_final_audit_sinks).
  DELETE FROM enterprise_audit_events WHERE id IN (
    SELECT a.id FROM deletion_subjects s JOIN enterprises e ON e.id = s.subject_id AND e.deleted_at IS NOT NULL
      JOIN enterprise_audit_events a ON a.enterprise_id = e.id
     WHERE s.kind = 'enterprise' AND s.deletion_id = ANY (over)
       AND NOT EXISTS (SELECT 1 FROM enterprise_audit_outbox q WHERE q.event_id = a.id) LIMIT at_most);
  GET DIAGNOSTICS of_enterprises = ROW_COUNT;
  RETURN of_organizations + of_enterprises;
END
$$;
REVOKE ALL ON FUNCTION cxt_erase_final_audit(integer) FROM PUBLIC;
