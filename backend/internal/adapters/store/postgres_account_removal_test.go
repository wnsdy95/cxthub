//go:build postgres

package store

import (
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// accountColumnsKept are the columns that name an account and stay when it
// is deleted, with the reason.
var accountColumnsKept = map[string]string{
	"anchored_notes.author": "history of a repository", "anchored_sessions.uploader": "history of a repository", "anchored_sessions.archived_by": "history of a repository",
	"anchored_session_removals.removed_by": "history of a repository", "anchored_session_removals.uploader": "history of a repository",
	"anchored_session_replaced_reports.archived_by": "history of a repository", "anchored_session_replaced_reports.replaced_by": "history of a repository",
	"anchored_session_replaced_reports.uploader": "history of a repository", "anchored_session_usage.uploader": "history of a repository",
	"remote_git_commits.author_email": "Git's own, of the repository", "remote_git_commits.author_name": "Git's own, of the repository",
	"billing_contract_events.actor": "payments", "billing_contract_invoices.paid_recorded_by": "payments", "billing_contract_invoices.recorded_by": "payments",
	"billing_contract_invoices.voided_by": "payments", "billing_contracts.created_by": "payments", "billing_subscriptions.created_by": "payments",
	"organization_audit_events.actor_id": "audit log", "enterprise_audit_events.actor_id": "audit log",
	"deletions.deleted_by": "who did it, by ID", "deletions.final_by": "who did it, by ID", "enterprise_audit_sinks.created_by": "who did it, by ID",
	"enterprise_ip_policies.updated_by": "who did it, by ID", "enterprise_join_requests.asked_by": "who did it, by ID", "enterprise_join_requests.created_by": "who did it, by ID",
	"enterprise_join_requests.resolved_by": "who did it, by ID", "enterprise_retention_policies.set_by": "who did it, by ID", "enterprise_scim_tokens.created_by": "who did it, by ID",
	"enterprise_scim_tokens.revoked_by": "who did it, by ID", "identity_group_changes.account": "who did it, by ID", "identity_group_changes.actor": "who did it, by ID",
	"identity_group_changes.undone_by": "who did it, by ID", "identity_group_mappings.created_by": "who did it, by ID", "invites.created_by": "who did it, by ID",
	"organization_policies.updated_by": "who did it, by ID", "organizations.created_by": "who did it, by ID", "repository_legal_holds.held_by": "who did it, by ID",
	"repository_transfers.created_by": "who did it, by ID", "repository_transfers.resolved_by": "who did it, by ID", "reported_collectors.stopped_by": "who did it, by ID",
	"repositories.deleted_by": "who did it, by ID", "repositories.owner_id": "live ones are deleted or refuse it", "repositories.owner_username": "emptied",
	"claimed_pushes.account": "history of a repository", "claimed_pushes.machine": "emptied", "users.email": "emptied", "users.username": "emptied", "users.nickname": "emptied",
	"namespaces.user_id": "keeps the emptied space", "enterprise_scim_users.linked_user_id": "the link is cut", "enterprise_scim_users.user_name": "the company's directory",
	// Of migration 0213.
	"identity_group_sources.account_id": "an organization at GitHub, no person",
}

// A migration that adds a column naming an account, an address or a computer
// decides what the deletion of an account does with it.
func TestPGEveryTableThatNamesAnAccountIsDecided(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	deleted := map[string]bool{}
	for _, kind := range accountDeletedRows {
		deleted[kind.table] = true
	}
	rows, err := fixture.store.pool.Query(fixture.ctx, `SELECT DISTINCT c.relname::text, a.attname::text FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
		WHERE c.relkind IN ('r','p') AND c.relnamespace='public'::regnamespace AND (
		  a.attname ~ '(^|_)(user|user_id|user_name|username|nickname|account|account_id|actor|actor_id|uploader|author|author_name|author_email|email|recipient_id|requester_id|owner_id|person|machine|last_machine)$|_by$'
		  OR EXISTS (SELECT 1 FROM pg_constraint k WHERE k.contype='f' AND k.conrelid=c.oid AND k.confrelid='users'::regclass AND a.attnum=ANY(k.conkey)))`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			t.Fatal(err)
		}
		if !deleted[table] && accountColumnsKept[table+"."+column] == "" {
			t.Errorf("%s.%s names an account: decide in accountDeletedRows, or here, what its deletion does with it", table, column)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// The purge of a repository deleted for good reaches object storage: the
// objects of its moved bodies are queued for deletion, but not one that
// another repository holds.
func TestPGDeletedRepositoryPurgeQueuesMovedBodies(t *testing.T) {
	fixture := newMoverFixture(t)
	st, ctx := fixture.store, fixture.ctx
	if moved := fixture.move(t, false); moved.Moved != len(fixture.coldChunks) {
		t.Fatalf("the mover moved %+v", moved)
	}
	var owner string
	if err := st.pool.QueryRow(ctx, `SELECT user_id FROM namespaces WHERE id=$1`, fixture.namespace).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	user, err := st.GetUser(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	identity := app.NewIdentityService(nil, st)
	kept, err := identity.CreateRepository(ctx, user, "kept-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	keptStore := domain.HashContent([]byte("kept " + kept.ID))
	if _, err := st.PutRepo(ctx, domain.Repo{ID: keptStore, RepositoryID: kept.ID}); err != nil {
		t.Fatal(err)
	}
	shared, gone := fixture.coldChunks[0], fixture.coldChunks[1:]
	if _, err := st.pool.Exec(ctx, `INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'chunk',$2)`, string(keptStore), string(shared)); err != nil {
		t.Fatal(err)
	}
	doomed, err := st.GetRepository(ctx, fixture.repository)
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.DeleteRepository(ctx, owner, doomed.ID, user.Username+"/"+doomed.Slug); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `DELETE FROM blob_remote_deletions`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `UPDATE deletions SET state='finalizing' WHERE subject_id=$1`, doomed.ID); err != nil {
		t.Fatal(err)
	}
	for batches := 0; ; batches++ {
		var purged bool
		if err := st.pool.QueryRow(ctx, `SELECT purged_at IS NOT NULL FROM repositories WHERE id=$1`, fixture.repository).Scan(&purged); err != nil {
			t.Fatal(err)
		}
		if purged {
			break
		}
		if batches > 500 {
			t.Fatal("the repository was not purged")
		}
		if _, err := st.PurgeNextDeletedRepository(ctx, ""); err != nil {
			t.Fatal(err)
		}
	}
	var queued, sharedQueued, sharedKept int
	if err := st.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM blob_remote_deletions WHERE hash=ANY($1::text[])),
		(SELECT count(*) FROM blob_remote_deletions WHERE hash=$2), (SELECT count(*) FROM blob_remote_bodies WHERE hash=$2)`, strs(gone), string(shared)).Scan(&queued, &sharedQueued, &sharedKept); err != nil {
		t.Fatal(err)
	}
	if queued != len(gone) || sharedQueued != 0 || sharedKept != 1 {
		t.Fatalf("queued %d of %d objects; the shared one queued %d, kept %d", queued, len(gone), sharedQueued, sharedKept)
	}
	if report, err := st.DeleteQueuedDocumentBodies(ctx, 1000); err != nil || report.Failed != 0 {
		t.Fatalf("the deletion pass did %+v: %v", report, err)
	}
	if !fixture.bodies.holds(shared) || fixture.bodies.holds(gone[0]) {
		t.Fatal("the bucket lost the shared object or keeps one of the deleted repository")
	}
}
