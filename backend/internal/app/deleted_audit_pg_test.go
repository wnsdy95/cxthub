//go:build postgres

package app

import (
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// eraseDeletedAudit erases until nothing is left and says how many events went.
func eraseDeletedAudit(t *testing.T, f *deletionFlow) int {
	t.Helper()
	total := 0
	for {
		erased, err := f.st.EraseDeletedAudit(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if erased == 0 {
			return total
		}
		total += erased
	}
}

// The audit log of an organization goes a year after it was deleted for good,
// and not before: not while it is there, waits for a restore or was restored,
// and not in the first year. A legal hold keeps it.
func TestPGDeletedAuditIsErasedAYearAfterTheEnd(t *testing.T) {
	f := newDeletionFlow(t)
	events := func() string {
		t.Helper()
		return f.text(`SELECT count(*)::text FROM organization_audit_events WHERE organization_id=$1`, f.org.ID)
	}
	kept := func(when string) {
		t.Helper()
		before := events()
		eraseDeletedAudit(t, f)
		if after := events(); before == "0" || after != before {
			t.Fatalf("%s: %s events of %s are left", when, after, before)
		}
	}
	f.exec(`INSERT INTO organization_audit_events(id,organization_id,actor_id,action,target_type,target_id,reason,created_at)
		SELECT 'aud_old_'||n||'_'||$1, $1, $2, 'organization.updated', 'organization', $1, '', now()-interval '5 years' FROM generate_series(1,1100) n`, f.org.ID, f.owner.ID)
	kept("while it is there")
	// Settings of its repository that must not outlive it.
	f.exec(`UPDATE repositories SET visibility='public', secrets_policy='owner', settings_policy='members', gh_visibility_sync=true, gh_synced_at=now(), archived=true,
		public_role='puller', replaced_report_retention_days=30 WHERE id=$1`, f.repo.ID)
	named := func(when string) {
		t.Helper()
		if name := f.text(`SELECT name FROM organizations WHERE id=$1`, f.org.ID); name != f.org.Name {
			t.Errorf("%s the organization is called %q", when, name)
		}
	}
	d := f.deleteOrganization()
	named("while it waits")
	f.exec(`UPDATE deletions SET state_at=state_at-interval '3 years' WHERE id=$1`, d.ID)
	kept("while it waits")
	if _, err := f.s.RestoreDeletion(f.ctx, f.owner.ID, d.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE deletions SET state_at=state_at-interval '3 years' WHERE id=$1`, d.ID)
	kept("after a restore")
	named("after a restore")

	d = f.deleteOrganization()
	f.age(d.ID, domain.DeletionGraceMonths, 0)
	if err := f.s.DeleteForGood(f.ctx, f.owner.ID, d.ID, d.Name); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE deletions SET state_at=state_at-interval '3 years' WHERE id=$1`, d.ID)
	kept("while its content goes")
	f.purge(f.repo.ID)
	for f.state(d.ID) != "final:request" {
		if id, err := f.st.FinishDeletion(f.ctx); err != nil || id == "" {
			t.Fatalf("not finished: %q %v, %s", id, err, f.state(d.ID))
		}
	}
	kept("on the day it is deleted for good")
	if left := f.text(`SELECT o.name||o.logo||w.name||concat_ws(',',nullif(w.visibility,'private'),nullif(w.secrets_policy,''),nullif(w.settings_policy,''),nullif(w.gh_visibility_sync,false),
		w.gh_synced_at,nullif(w.archived,false),w.public_role,w.replaced_report_retention_days) FROM organizations o, repositories w WHERE o.id=$1 AND w.id=$2`, f.org.ID, f.repo.ID); left != "" {
		t.Errorf("%q is left of the names and settings", left)
	}
	f.exec(`UPDATE deletions SET state_at=now()-interval '1 year'+interval '1 hour' WHERE id=$1`, d.ID)
	kept("an hour before the year is over")

	f.exec(`UPDATE deletions SET state_at=now()-interval '1 year'-interval '1 hour' WHERE id=$1`, d.ID)
	enterprise := f.text(`INSERT INTO enterprises(id,slug,deleted_at,record) SELECT 'ep_hold_'||$1, 'ep-hold-'||lower(right($1,12)), NULL, '{}' RETURNING id`, f.org.ID)
	t.Cleanup(func() {
		f.exec(`DELETE FROM repository_legal_holds WHERE enterprise_id=$1`, enterprise)
		f.exec(`DELETE FROM enterprises WHERE id=$1`, enterprise)
	})
	f.exec(`INSERT INTO repository_legal_holds(repository_id,enterprise_id,held_by,held_at) VALUES($1,$2,$3,now())`, f.repo.ID, enterprise, f.owner.ID)
	kept("under a legal hold")
	f.exec(`DELETE FROM repository_legal_holds WHERE enterprise_id=$1`, enterprise)

	others := f.text(`SELECT count(*)::text FROM organization_audit_events WHERE organization_id<>$1`, f.org.ID)
	had := events()
	eraseDeletedAudit(t, f)
	if got := events(); got != "0" {
		t.Fatalf("%s of %s events are left after the year", got, had)
	}
	if now := f.text(`SELECT count(*)::text FROM organization_audit_events WHERE organization_id<>$1`, f.org.ID); now != others {
		t.Errorf("the other organizations had %s events, now %s", others, now)
	}
	if again := eraseDeletedAudit(t, f); again != 0 {
		t.Errorf("%d more were erased", again)
	}
}

// With an enterprise go its own log and those of its organizations. What it
// still has to deliver to the owner's log service is erased after that.
func TestPGDeletedEnterpriseAuditIsErased(t *testing.T) {
	f := newRestoreFixture(t)
	if _, err := f.pool.Exec(f.ctx, `DELETE FROM repository_legal_holds WHERE enterprise_id=$1`, f.enterprise.ID); err != nil {
		t.Fatal(err)
	}
	f.deleteEnterprise()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	id := f.one(`SELECT id FROM deletions WHERE kind='enterprise' AND subject_id=$1`, f.enterprise.ID)
	exec(`UPDATE repositories w SET purged_at=now() FROM deletion_subjects s WHERE s.deletion_id=$1 AND s.kind='repository' AND s.subject_id=w.id`, id)
	exec(`SELECT cxt_blank_final_names($1)`, id)
	if left := f.one(`SELECT (SELECT string_agg(k, ',' ORDER BY k) FROM jsonb_object_keys(record) k)||':'||(record->>'name')||':'||(record->>'slug'=slug)::text||':'||
		(SELECT count(*) FROM deletion_subjects s LEFT JOIN organizations o ON o.id=s.subject_id LEFT JOIN repositories w ON w.id=s.subject_id
		  WHERE s.deletion_id=$2 AND coalesce(o.name, w.name, '')<>'')::text FROM enterprises WHERE id=$1`, f.enterprise.ID, id); left != "created_at,created_by,id,name,slug::true:0" {
		t.Errorf("left of the enterprise is %q", left)
	}
	exec(`UPDATE deletions SET state='final', name='', state_at=now()-interval '13 months' WHERE kind='enterprise' AND subject_id=$1`, f.enterprise.ID)
	left := func() (enterprise, organizations string) {
		t.Helper()
		return f.one(`SELECT count(*)::text FROM enterprise_audit_events WHERE enterprise_id=$1`, f.enterprise.ID),
			f.one(`SELECT count(*)::text FROM organization_audit_events a JOIN deletion_subjects s ON s.kind='organization' AND s.subject_id=a.organization_id
				JOIN deletions d ON d.id=s.deletion_id AND d.kind='enterprise' AND d.subject_id=$1`, f.enterprise.ID)
	}
	if enterprise, organizations := left(); enterprise == "0" || organizations == "0" {
		t.Fatalf("the fixture has %s and %s events", enterprise, organizations)
	}
	exec(`INSERT INTO enterprise_audit_sinks(enterprise_id,revision,origin,url_hint,sealed_url,sealed_secret,next_attempt,created_by,created_at,updated_at)
		VALUES($1,'as_'||repeat('0',32),'https://logs.example.test','','sealed','sealed',now(),'system',now(),now()) ON CONFLICT DO NOTHING`, f.enterprise.ID)
	exec(`INSERT INTO enterprise_audit_outbox(event_id,enterprise_id,created_at) SELECT id,enterprise_id,created_at FROM enterprise_audit_events
		WHERE enterprise_id=$1 ORDER BY created_at DESC, id LIMIT 1 ON CONFLICT DO NOTHING`, f.enterprise.ID)
	waiting := f.one(`SELECT count(*)::text FROM enterprise_audit_outbox WHERE enterprise_id=$1`, f.enterprise.ID)
	erase := func() {
		t.Helper()
		for {
			if erased, err := f.st.EraseDeletedAudit(f.ctx); err != nil {
				t.Fatal(err)
			} else if erased == 0 {
				return
			}
		}
	}
	erase()
	if enterprise, organizations := left(); waiting == "0" || enterprise != waiting || organizations != "0" {
		t.Fatalf("%s wait to be delivered; left are %s and %s", waiting, enterprise, organizations)
	}
	exec(`DELETE FROM enterprise_audit_outbox WHERE enterprise_id=$1`, f.enterprise.ID)
	erase()
	if enterprise, _ := left(); enterprise != "0" {
		t.Fatalf("%s events are left", enterprise)
	}
}
