-- 0215: what is deleted for good keeps no display name and no settings.
--
-- The rows of a deleted organization, enterprise and repository stay, because
-- billing rows and audit logs point at them. Their address was already
-- released when they were deleted, but the display name stayed, and with it
-- the logo, the policies in the record of an enterprise, and the settings of a
-- repository, such as its visibility. The end of a deletion now removes these: the row keeps its
-- identifiers, its dates and who created, owned and deleted it. What waits for a restore keeps
-- everything.
--
-- It creates one function, replaces cxt_finish_deletion, and does the same
-- for what was deleted for good before. It locks only those rows. It needs no
-- rights script: only cxt_finish_deletion, which the server may execute
-- since 0208, calls the new function.
SET LOCAL lock_timeout='5s';

CREATE FUNCTION cxt_blank_final_names(ended text) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  UPDATE organizations o SET name = '', logo = '' FROM deletion_subjects s
   WHERE s.deletion_id = ended AND s.kind = 'organization' AND s.subject_id = o.id AND o.deleted_at IS NOT NULL;
  UPDATE enterprises e SET record = jsonb_build_object('id', e.id, 'name', '', 'slug', e.slug,
           'created_at', e.record -> 'created_at', 'created_by', e.record -> 'created_by') FROM deletion_subjects s
   WHERE s.deletion_id = ended AND s.kind = 'enterprise' AND s.subject_id = e.id AND e.deleted_at IS NOT NULL;
  UPDATE repositories w SET name = '', visibility = 'private', secrets_policy = '', settings_policy = '', gh_visibility_sync = false,
         gh_synced_at = NULL, archived = false, public_role = NULL, replaced_report_retention_days = NULL
    FROM deletion_subjects s
   WHERE s.deletion_id = ended AND s.kind = 'repository' AND s.subject_id = w.id AND w.purged_at IS NOT NULL;
$$;
REVOKE ALL ON FUNCTION cxt_blank_final_names(text) FROM PUBLIC;

-- cxt_finish_deletion of 0213, with the names.
CREATE OR REPLACE FUNCTION cxt_finish_deletion() RETURNS text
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
     AND NOT EXISTS (SELECT 1 FROM billing_pauses p WHERE p.deletion_id = d.id AND p.state = 'cancelling')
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
  -- The GitHub teams of an organization, what they changed, who left it, and
  -- how reading the teams went.
  DELETE FROM identity_group_changes c USING identity_groups g, deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND g.organization_id = s.subject_id AND c.group_id = g.id;
  DELETE FROM identity_groups g USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND g.organization_id = s.subject_id;
  DELETE FROM identity_group_leavers l USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND l.organization_id = s.subject_id;
  DELETE FROM identity_group_sources o USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND o.organization_id = s.subject_id;
  DELETE FROM identity_group_mappings g USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND g.organization_id = s.subject_id;
  DELETE FROM identity_group_ended g USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND g.organization_id = s.subject_id;
  DELETE FROM setting_change_emails e USING setting_change_requests q, deletion_subjects s WHERE e.request_id = q.id AND s.deletion_id = done AND s.kind = q.kind AND s.subject_id = q.target_id;
  DELETE FROM setting_change_requests q USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = q.kind AND s.subject_id = q.target_id;
  -- The rows that stay for billing and the audit logs name nothing any more.
  PERFORM cxt_blank_final_names(done);
  DELETE FROM deletion_records WHERE deletion_id = done;
  -- Only what says that it is deleted for good may still be on its way.
  DELETE FROM deletion_emails WHERE deletion_id = done AND (kind <> 'final' OR state IN ('accepted', 'attention'));
  UPDATE deletions SET state = 'final', name = '', state_at = now() WHERE id = done;
  RETURN done;
END
$$;

-- What was deleted for good before this migration. A repository that was
-- purged before 0208 is in no deletion.
SELECT cxt_blank_final_names(id) FROM deletions WHERE state = 'final';
UPDATE repositories SET name = '', visibility = 'private', secrets_policy = '', settings_policy = '', gh_visibility_sync = false,
         gh_synced_at = NULL, archived = false, public_role = NULL, replaced_report_retention_days = NULL
 WHERE purged_at IS NOT NULL AND name <> '';
