-- 0211: the plans a deletion paused.
--
-- Run schemas/db/runtime_rights/0211.sql right after this migration and
-- before starting the API of this release, which refuses to start without
-- those rights.
--
-- Until now a deletion cancelled every paid plan of what it deleted. From now
-- on it suspends the payments at PayPal, and a restore within the period paid
-- for lets the plan and its payments go on. billing_pauses holds one row for
-- each plan a deletion stopped, written before PayPal is asked, so that a
-- worker finishes what a stopped process or a silent PayPal left half done.
-- A row stays as history, without the name, once its state is done.
--
-- What was deleted before this migration has no rows: its plans were
-- cancelled, and it comes back without them.
--
-- Two functions of 0208 are replaced: the content of what is deleted for good
-- stays until its payments are cancelled at PayPal. Replacing them keeps their
-- owner and rights.
--
-- What it locks: deletions, SHARE ROW EXCLUSIVE for the trigger.

SET LOCAL lock_timeout='5s';

CREATE TABLE billing_pauses (
    id              TEXT        PRIMARY KEY CHECK (btrim(id) <> ''),
    provider        TEXT        NOT NULL,
    subscription_id TEXT        NOT NULL,
    -- The deletion's ID is made before PayPal is asked, so the deletion may
    -- not be there yet, or never: no foreign key.
    deletion_id     TEXT        NOT NULL,
    kind            TEXT        NOT NULL CHECK (kind IN ('repository', 'organization', 'enterprise')),
    name            TEXT        NOT NULL DEFAULT '',
    state           TEXT        NOT NULL CHECK (state IN ('suspending', 'paused', 'activating', 'attention', 'cancelling', 'done')),
    -- It ran when it was deleted, so it goes on with a restore.
    renews          BOOLEAN     NOT NULL,
    -- When a restore brought the plan back.
    restored_at     TIMESTAMPTZ,
    -- The operator accepted the next billing time PayPal gave.
    forced          BOOLEAN     NOT NULL DEFAULT false,
    period_end      TIMESTAMPTZ,
    -- The ended_at the deletion set on the subscription: a restore clears
    -- that one and no other.
    ended_at        TIMESTAMPTZ,
    -- When the worker looks at it next; NULL: not by itself.
    next_attempt    TIMESTAMPTZ,
    leased_until    TIMESTAMPTZ,
    alerted_at      TIMESTAMPTZ,
    attempts        INTEGER     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    last_error      TEXT        NOT NULL DEFAULT '',
    version         BIGINT      NOT NULL DEFAULT 1,
    created_at      TIMESTAMPTZ NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL,
    FOREIGN KEY (provider, subscription_id) REFERENCES billing_subscriptions (provider, subscription_id)
);
CREATE UNIQUE INDEX billing_pauses_open ON billing_pauses (provider, subscription_id) WHERE state <> 'done';
CREATE INDEX billing_pauses_due ON billing_pauses (next_attempt) WHERE state <> 'done';
CREATE INDEX billing_pauses_deletion ON billing_pauses (deletion_id);

-- Whatever decides that a deletion is deleted for good, its payments are
-- cancelled. A grant of the operator has none.
CREATE FUNCTION cxt_cancel_paused_billing() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE billing_pauses SET state = CASE WHEN provider = 'paypal' THEN 'cancelling' ELSE 'done' END, name = '',
         next_attempt = CASE WHEN provider = 'paypal' THEN now() END, version = version + 1, updated_at = now()
   WHERE deletion_id = NEW.id AND state = 'paused';
  RETURN NULL;
END
$$;
REVOKE ALL ON FUNCTION cxt_cancel_paused_billing() FROM PUBLIC;
CREATE TRIGGER cancel_paused_billing AFTER UPDATE OF state ON deletions
  FOR EACH ROW WHEN (NEW.state = 'finalizing' AND OLD.state IS DISTINCT FROM NEW.state) EXECUTE FUNCTION cxt_cancel_paused_billing();

-- As in 0208, and only once the payments are cancelled.
CREATE OR REPLACE FUNCTION cxt_next_final_repository(after_id text) RETURNS TABLE (id text, deleted_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT w.id, w.deleted_at FROM deletions d JOIN deletion_subjects s ON s.deletion_id = d.id AND s.kind = 'repository' JOIN repositories w ON w.id = s.subject_id
   WHERE d.state = 'finalizing' AND w.deleted_at IS NOT NULL AND w.purged_at IS NULL AND w.id > after_id
     AND NOT EXISTS (SELECT 1 FROM billing_pauses p WHERE p.deletion_id = d.id AND p.state = 'cancelling')
   ORDER BY w.id LIMIT 1
$$;

-- As in 0208, and only once the payments are cancelled.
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
