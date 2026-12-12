//go:build postgres

package store

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// retentionReportBody is a valid stored report naming one conversation, and
// its hash.
func retentionReportBody(t *testing.T, doc domain.ContentHash) ([]byte, domain.ContentHash) {
	t.Helper()
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2,
		Content: &domain.AnchoredContent{Events: 2, Parts: []domain.AnchoredContentPart{{Doc: doc, Events: 2}}},
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
			Commits: []domain.AnchoredCommit{{SHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Rule: domain.AnchoredLinkPrintedNumber}}}},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := body.Hash()
	if err != nil {
		t.Fatal(err)
	}
	return raw, hash
}

// A session past an enterprise's retention period, whose chunk bodies were
// moved to the object store, is removed by the retention worker through the
// removal of a session: its conversation's grant goes, the orphan chunk
// cleanup then frees the chunks, and every moved body is queued in
// blob_remote_deletions, whose worker deletes the objects. The session that
// is within the period keeps its moved bodies.
func TestPGEnterpriseRetentionQueuesMovedBodies(t *testing.T) {
	fixture := newMoverFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	var uploader string
	if err := st.pool.QueryRow(ctx, `SELECT uploader FROM anchored_sessions WHERE repo_id=$1 AND session_id='cold-session'`, string(repo)).Scan(&uploader); err != nil {
		t.Fatal(err)
	}
	for _, session := range []struct {
		id  string
		doc domain.ContentHash
	}{{"cold-session", fixture.cold.Hash()}, {"hot-session", fixture.hot.Hash()}} {
		raw, hash := retentionReportBody(t, session.doc)
		if _, err := st.pool.Exec(ctx, `UPDATE anchored_sessions SET body=$3::jsonb, body_hash=$4 WHERE repo_id=$1 AND session_id=$2`, string(repo), session.id, string(raw), string(hash)); err != nil {
			t.Fatal(err)
		}
	}
	if moved := fixture.move(t, false); moved.Moved != len(fixture.coldChunks) {
		t.Fatalf("the mover moved %+v", moved)
	}

	// The repository moves into an organization of an enterprise.
	now := time.Now().UTC()
	enterprise := domain.Enterprise{ID: domain.NewID("ep_"), Name: "Retention", Slug: "retention-" + domain.NewID("")[:8], Policy: domain.DefaultEnterprisePolicy(), CreatedBy: uploader, CreatedAt: now}
	if err := st.CreateEnterprise(ctx, enterprise, domain.EnterpriseMembership{EnterpriseID: enterprise.ID, UserID: uploader, Role: domain.EnterpriseOwner, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	organization := domain.Organization{ID: domain.NewID("ent_"), NamespaceID: domain.NewID("ns_"), Name: "Retention Org", Slug: "retention-org-" + domain.NewID("")[:8], CreatedBy: uploader, CreatedAt: now}
	policy := domain.DefaultOrganizationPolicy(organization.ID)
	policy.UpdatedBy, policy.UpdatedAt = uploader, now
	if err := st.CreateOrganization(ctx, organization,
		domain.Namespace{ID: organization.NamespaceID, Slug: organization.Slug, Kind: domain.NamespaceOrganization, OrganizationID: organization.ID, CreatedAt: now},
		domain.OrganizationMembership{OrganizationID: organization.ID, UserID: uploader, Role: domain.OrganizationOwner, CreatedAt: now}, policy,
		domain.OrganizationAuditEvent{ID: domain.NewID("aud_"), OrganizationID: organization.ID, ActorID: uploader, Action: "organization.created", TargetType: "organization", TargetID: organization.ID, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetOrganizationEnterprise(ctx, organization.ID, enterprise.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `UPDATE repositories SET owner_namespace_id=$2 WHERE id=$1`, fixture.repository, organization.NamespaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `DELETE FROM blob_remote_deletions`); err != nil {
		t.Fatal(err)
	}

	// 30 days, in effect since an hour ago: the cold session (60 days) is
	// past it, the hot one is not.
	if err := st.PutEnterpriseRetention(ctx, domain.EnterpriseRetention{EnterpriseID: enterprise.ID, Revision: domain.NewID("rt_"), Days: 30,
		EffectiveAt: now.Add(-time.Hour), SetBy: uploader, SetAt: now.Add(-8 * 24 * time.Hour), NextRunAt: now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	worker, err := app.NewRetentionWorker(app.RetentionWorkerConfig{Metadata: st, Blobs: st, Repositories: st})
	if err != nil {
		t.Fatal(err)
	}
	// Other tests' enterprises in the same database are not this one's.
	if _, err := st.pool.Exec(ctx, `UPDATE enterprise_retention_policies SET next_run_at=now()+interval '1 day' WHERE enterprise_id<>$1`, enterprise.ID); err != nil {
		t.Fatal(err)
	}
	if runs, err := worker.Process(ctx); err != nil || runs != 1 {
		t.Fatalf("the worker ran %d: %v", runs, err)
	}
	var cold, hot, remembered bool
	if err := st.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM anchored_sessions WHERE repo_id=$1 AND session_id='cold-session'),
 EXISTS (SELECT 1 FROM anchored_sessions WHERE repo_id=$1 AND session_id='hot-session'),
 EXISTS (SELECT 1 FROM anchored_session_removals WHERE repo_id=$1 AND session_id='cold-session' AND removed_by='system')`, string(repo)).Scan(&cold, &hot, &remembered); err != nil {
		t.Fatal(err)
	}
	if cold || !hot || !remembered {
		t.Fatalf("after the run: cold %v, hot %v, removal remembered %v", cold, hot, remembered)
	}
	if have, err := st.HasDocs(ctx, repo, []domain.ContentHash{fixture.cold.Hash(), fixture.hot.Hash()}); err != nil || len(have) != 1 || have[0] != fixture.hot.Hash() {
		t.Fatalf("documents after the run: %v %v", have, err)
	}
	var event string
	if err := st.pool.QueryRow(ctx, `SELECT target_id FROM enterprise_audit_events WHERE enterprise_id=$1 AND action='enterprise.retention.run' AND actor_id='system'`, enterprise.ID).Scan(&event); err != nil ||
		event != "days=30 sessions=1 replaced_reports=0 repositories=1 failed=0" {
		t.Fatalf("the run's audit event: %q %v", event, err)
	}

	// The orphan chunk cleanup frees the chunks after its grace, and every
	// moved body of the removed session is queued; the hot session's stay.
	fixture.sweep(t, repo)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	if swept := fixture.sweep(t, repo); swept.Bodies != len(fixture.coldChunks) {
		t.Fatalf("the cleanup freed %+v, want %d bodies", swept, len(fixture.coldChunks))
	}
	var queued, hotQueued int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE hash=ANY($1::text[])), count(*) FILTER (WHERE hash=ANY($2::text[])) FROM blob_remote_deletions`,
		strs(fixture.coldChunks), strs(fixture.hotChunks)).Scan(&queued, &hotQueued); err != nil || queued != len(fixture.coldChunks) || hotQueued != 0 {
		t.Fatal("queued deletions", queued, hotQueued, err)
	}
	if report, err := st.DeleteQueuedDocumentBodies(ctx, 1000); err != nil || report.Failed != 0 {
		t.Fatalf("the deletion pass did %+v: %v", report, err)
	}
	for _, chunk := range fixture.coldChunks {
		if fixture.bodies.holds(chunk) {
			t.Fatalf("object %s was not deleted", chunk)
		}
	}
}
