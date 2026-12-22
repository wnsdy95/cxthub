-- 0213: reading the GitHub teams that give access.
--
-- Run schemas/db/runtime_rights/0213.sql right after this migration and
-- before starting the API of this release, which refuses to start without
-- those rights.
--
-- The server reads the mapped GitHub teams of an organization every few
-- minutes. identity_group_sources holds one row for each organization that
-- has one: the GitHub organization its teams belong to (account_id), the last
-- complete read, when the next is due, and the generation of the connection
-- that was read, which a webhook counts up so that the teams are read at
-- once. lost_at is set while the teams cannot be read, with the reason, and
-- ended_at once what they gave ended for that. The row goes with the
-- organization's last mapped team. A deletion leaves it, and a restore starts
-- its times afresh.
--
-- One function of 0208, last replaced by 0212, is replaced again: what is
-- deleted for good takes this row with it. Replacing it keeps its owner and
-- rights.
--
-- What it locks: organizations, SHARE ROW EXCLUSIVE for the foreign key.
SET LOCAL lock_timeout='5s';

CREATE TABLE identity_group_sources (
  organization_id text PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
  account_id bigint NOT NULL,
  read_at timestamptz NOT NULL,
  next_read_at timestamptz NOT NULL,
  read_generation bigint,
  lost_at timestamptz,
  lost_reason text CHECK (lost_reason IN ('disconnected', 'suspended', 'removed', 'refused', 'unreachable')),
  ended_at timestamptz,
  CHECK ((lost_at IS NULL) = (lost_reason IS NULL)),
  CHECK (ended_at IS NULL OR lost_at IS NOT NULL)
);
CREATE INDEX identity_group_sources_due ON identity_group_sources (next_read_at);

-- As in 0212, and with the row of the organization's GitHub teams.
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
  DELETE FROM deletion_records WHERE deletion_id = done;
  -- Only what says that it is deleted for good may still be on its way.
  DELETE FROM deletion_emails WHERE deletion_id = done AND (kind <> 'final' OR state IN ('accepted', 'attention'));
  UPDATE deletions SET state = 'final', name = '', state_at = now() WHERE id = done;
  RETURN done;
END
$$;
