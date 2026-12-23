-- 0212: GitHub teams as groups that give access.
--
-- Run schemas/db/runtime_rights/0212.sql right after this migration and
-- before starting the API of this release, which refuses to start without
-- those rights.
--
-- A GitHub team is a row of identity_groups with the source 'github', of the
-- organization connected to GitHub. Its members are the numbers of GitHub
-- accounts; a person counts by the account they verified, and only once they
-- agreed to it.
--
-- identity_group_leavers names who left an organization by themselves. Its
-- GitHub teams do not add them again until they accept an invitation or come
-- back. A deletion leaves these rows as they are, so that a restore does not
-- add anybody who had left.
--
-- identity_group_changes says where the change came from. Until now that was
-- always the identity provider ('scim'). Two causes are new: the GitHub
-- organization cannot be read any more ('source_lost'), and a person unlinked
-- their GitHub account ('account_unlinked').
--
-- One function of 0208, last replaced by 0211, is replaced again: what is
-- deleted for good takes its GitHub teams, their changes and its leavers with
-- it. Replacing it keeps its owner and rights.
--
-- What it locks: organizations and users, SHARE ROW EXCLUSIVE for the foreign
-- keys; identity_group_changes, ACCESS EXCLUSIVE, while its rows of 30 days
-- are checked against the new conditions.
SET LOCAL lock_timeout='5s';

CREATE TABLE identity_group_leavers (
  organization_id text NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
  user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  left_at timestamptz NOT NULL,
  PRIMARY KEY (organization_id, user_id)
);
CREATE INDEX identity_group_leavers_user ON identity_group_leavers (user_id);

ALTER TABLE identity_group_changes ADD COLUMN source text NOT NULL DEFAULT 'scim' CHECK (source IN ('scim', 'github', 'saml'));
ALTER TABLE identity_group_changes DROP CONSTRAINT identity_group_changes_cause_check;
ALTER TABLE identity_group_changes ADD CONSTRAINT identity_group_changes_cause_check
  CHECK (cause IN ('members', 'group_deleted', 'mapping_created', 'mapping_removed', 'identity', 'organization_restored', 'source_lost', 'account_unlinked'));

-- As in 0211, and with what GitHub teams left.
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
  -- The GitHub teams of an organization, what they changed, and who left it.
  DELETE FROM identity_group_changes c USING identity_groups g, deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND g.organization_id = s.subject_id AND c.group_id = g.id;
  DELETE FROM identity_groups g USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND g.organization_id = s.subject_id;
  DELETE FROM identity_group_leavers l USING deletion_subjects s WHERE s.deletion_id = done AND s.kind = 'organization' AND l.organization_id = s.subject_id;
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
