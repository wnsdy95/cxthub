//go:build postgres

package app

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// deletionMailbox is a mail provider that keeps what it accepts, and
// refuses everything while down.
type deletionMailbox struct {
	down bool
	sent []domain.EmailMessage
}

func (m *deletionMailbox) Send(_ context.Context, _ string, message domain.EmailMessage) (string, error) {
	if m.down {
		return "", &outbound.EmailDeliveryError{Reason: "refused"}
	}
	m.sent = append(m.sent, message)
	return "id", nil
}

// take answers the subjects of what one address got since the last call.
func (m *deletionMailbox) take(address string) string {
	var subjects []string
	for _, message := range m.sent {
		if message.To[0] == address {
			subjects = append(subjects, message.Subject)
		}
	}
	m.sent = nil
	return strings.Join(subjects, "|")
}

type deletionFlow struct {
	*spaceDeletionFixture
	mail   *deletionMailbox
	worker *DeletionWorker
	owner  domain.User
	other  domain.User
	org    domain.Organization
	repo   domain.Repository
}

func newDeletionFlow(t *testing.T) *deletionFlow {
	t.Helper()
	f := &deletionFlow{spaceDeletionFixture: newSpaceDeletionPG(t), mail: &deletionMailbox{}}
	if err := f.s.ConfigureInvitationEmail(f.mail, "CXTHub <noreply@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	f.owner, f.other = f.user("flow-owner"), f.user("flow-member")
	f.org = f.organization(f.owner, "flow-"+suffix())
	if err := f.s.UpdateOrganizationMember(f.ctx, f.owner.ID, f.org.ID, f.other.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	f.repo = f.repository(f.owner, f.org, "content")
	// Other tests' deletions are none of this one's e-mails.
	f.exec(`UPDATE deletions SET state='final' WHERE state='waiting'`)
	f.exec(`DELETE FROM deletion_emails`)
	worker, ok := f.s.DeletionWorker()
	if !ok {
		t.Fatal("no deletion worker")
	}
	f.worker = worker
	return f
}

// waiting is the one deletion the owner sees.
func (f *deletionFlow) waiting() DeletionView {
	f.t.Helper()
	views, err := f.s.ListDeletions(f.ctx, f.owner.ID)
	if err != nil || len(views) != 1 {
		f.t.Fatalf("the owner's deletions: %+v %v", views, err)
	}
	return views[0]
}

// age dates the deletion back, and pass does one pass of the worker and
// sends what is due.
func (f *deletionFlow) age(id string, months, days int) {
	f.t.Helper()
	f.exec(`UPDATE deletions SET deleted_at=((now() AT TIME ZONE 'UTC') - make_interval(months=>$2, days=>$3)) AT TIME ZONE 'UTC' WHERE id=$1`, id, months, days)
}

func (f *deletionFlow) pass() {
	f.t.Helper()
	if err := f.worker.Process(f.ctx, time.Now().UTC()); err != nil {
		f.t.Fatal(err)
	}
	for {
		sent, err := f.worker.Send(f.ctx)
		if err != nil {
			f.t.Fatal(err)
		}
		if !sent {
			return
		}
	}
}

func (f *deletionFlow) state(id string) string {
	return f.text(`SELECT state||':'||final_cause FROM deletions WHERE id=$1`, id)
}

func (f *deletionFlow) deleteOrganization() DeletionView {
	f.t.Helper()
	if err := f.s.DeleteOrganization(f.ctx, f.owner.ID, f.org.ID, f.org.Slug); err != nil {
		f.t.Fatal(err)
	}
	return f.waiting()
}

// A repository that stays in its space is left out of the storage count for
// three months, counted from then on, and counted after a restore.
func TestPGDeletedRepositoryAndTheStorageCount(t *testing.T) {
	f := newDeletionFlow(t)
	f.exec(`INSERT INTO repos(id,remote_url,default_branch,team,repository_id,created_at) VALUES($1,$2,'main','{}',$3,now())`, "sha256:"+domain.NewID("")+domain.NewID(""), "https://example.test/"+f.repo.ID, f.repo.ID)
	f.exec(`INSERT INTO repo_settings(repo_id,kind,data) SELECT id,'claude','{"a":"bcdefgh"}' FROM repos WHERE repository_id=$1`, f.repo.ID)
	stored := func() string {
		return f.text(`SELECT coalesce((SELECT current_bytes FROM storage_accounts WHERE namespace_id=$1),0)::text`, f.org.NamespaceID)
	}
	full := stored()
	if full == "0" {
		t.Fatal("the fixture stores nothing")
	}
	remove := func() DeletionView {
		t.Helper()
		if err := f.s.DeleteRepository(f.ctx, f.owner.ID, f.repo.ID, f.org.Slug+"/"+f.repo.Slug); err != nil {
			t.Fatal(err)
		}
		return f.waiting()
	}
	d := remove()
	if got := stored(); got != "0" || d.StorageCounted {
		t.Fatalf("counted after the deletion: %s, %v", got, d.StorageCounted)
	}
	if _, err := f.s.RestoreDeletion(f.ctx, f.owner.ID, d.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got != full {
		t.Fatalf("counted after the restore: %s, want %s", got, full)
	}
	d = remove()
	f.age(d.ID, domain.DeletionGraceMonths, 1)
	f.mail.take("")
	f.pass()
	if got := stored(); got != full || !f.waiting().StorageCounted {
		t.Fatalf("counted after three months: %s, want %s", got, full)
	}
	// The e-mail about the deletion that was restored is not sent any more.
	if got := f.mail.sent; len(got) != 2 || !strings.Contains(got[1].Text, "counts towards your storage again") {
		t.Fatalf("the e-mail after three months: %+v", got)
	}
	if err := f.s.DeleteForGood(f.ctx, f.owner.ID, d.ID, f.org.Slug+"/"+f.repo.Slug); err != nil {
		t.Fatal(err)
	}
	f.purge(f.repo.ID)
	if got := stored(); got != "0" {
		t.Fatalf("counted after it was deleted for good: %s", got)
	}
}

// Only who could delete it sees a deletion; before three months it cannot be
// deleted for good, afterwards it can, once, and then not be restored.
func TestPGDeletingForGood(t *testing.T) {
	f := newDeletionFlow(t)
	d := f.deleteOrganization()
	f.pass()
	if got := f.mail.take(f.owner.Email); got != "CXTHub: organization deleted" {
		t.Errorf("the owner's e-mails: %q", got)
	}
	if views, err := f.s.ListDeletions(f.ctx, f.other.ID); err != nil || len(views) != 0 {
		t.Errorf("a member sees %+v %v", views, err)
	}
	if err := f.s.DeleteForGood(f.ctx, f.other.ID, d.ID, d.Name); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a member deletes for good: %v", err)
	}
	if _, err := f.s.RestoreDeletion(f.ctx, f.other.ID, d.ID, nil, nil); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a member restores: %v", err)
	}
	if err := f.s.DeleteForGood(f.ctx, f.owner.ID, d.ID, d.Name); !errors.Is(err, domain.ErrDeletionTooEarly) || !strings.Contains(err.Error(), d.FinalFrom.Format("2006-01-02")) {
		t.Errorf("too early: %v", err)
	}
	f.age(d.ID, domain.DeletionGraceMonths, 0)
	if err := f.s.DeleteForGood(f.ctx, f.owner.ID, d.ID, "something else"); !errors.Is(err, domain.ErrConfirmationMismatch) {
		t.Errorf("another name: %v", err)
	}
	if err := f.s.DeleteForGood(f.ctx, f.owner.ID, d.ID, d.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RestoreDeletion(f.ctx, f.owner.ID, d.ID, nil, nil); !errors.Is(err, domain.ErrDeletionDecided) {
		t.Errorf("restored while it is deleted for good: %v", err)
	}
	f.purge(f.repo.ID)
	for f.state(d.ID) != "final:request" {
		if id, err := f.st.FinishDeletion(f.ctx); err != nil || id == "" {
			t.Fatalf("not finished: %q %v, %s", id, err, f.state(d.ID))
		}
	}
	if got := f.text(`SELECT count(*)::text FROM deletion_records WHERE deletion_id=$1`, d.ID); got != "0" {
		t.Errorf("%s archived rows are left", got)
	}
	f.pass()
	if got := f.mail.take(f.owner.Email); got != "CXTHub: organization deleted for good" {
		t.Errorf("the owner's e-mails: %q", got)
	}
	if got := f.text(`SELECT string_agg(action||'/'||actor_id, ',') FROM organization_audit_events WHERE organization_id=$1 AND action LIKE '%for_good'`, f.org.ID); got != "organization.deleted_for_good/"+f.owner.ID {
		t.Errorf("the audit log: %s", got)
	}
}

// After a year it is deleted for good by itself, but only a month after the
// provider accepted the notice.
func TestPGDeletionAfterAYear(t *testing.T) {
	f := newDeletionFlow(t)
	d := f.deleteOrganization()
	f.age(d.ID, 10, 25)
	f.pass()
	f.mail.take("")
	f.mail.down = true
	f.age(d.ID, 13, 0)
	f.pass()
	f.pass()
	if got := f.state(d.ID); got != "waiting:" {
		t.Fatalf("deleted for good without a notice: %s", got)
	}
	f.mail.down = false
	f.exec(`UPDATE deletion_emails SET queued_at=now()-interval '8 days' WHERE deletion_id=$1`, d.ID)
	f.pass()
	if got := f.mail.take(f.owner.Email); got != "CXTHub: a deleted organization is deleted for good soon" {
		t.Fatalf("the notice after the provider came back: %q", got)
	}
	f.pass()
	if got := f.state(d.ID); got != "waiting:" {
		t.Fatalf("deleted for good right after the notice: %s", got)
	}
	f.exec(`UPDATE deletion_emails SET accepted_at=now()-interval '32 days' WHERE deletion_id=$1 AND kind='last'`, d.ID)
	f.pass()
	if got := f.state(d.ID); got != "finalizing:expired" {
		t.Fatalf("a year and a month after the notice: %s", got)
	}
	if got := f.text(`SELECT actor_id||':'||reason FROM organization_audit_events WHERE organization_id=$1 AND action='organization.deleted_for_good'`, f.org.ID); got != "system:deleted for good one year after the deletion" {
		t.Errorf("the audit event: %s", got)
	}
}

// When no owner has an account any more, the end of the year needs no
// notice.
func TestPGDeletionAfterAYearWithoutOwners(t *testing.T) {
	f := newDeletionFlow(t)
	d := f.deleteOrganization()
	f.exec(`UPDATE deletion_records SET record=record||'{"user_id":"u_gone"}' WHERE deletion_id=$1 AND table_name='organization_memberships' AND record->>'role'='owner'`, d.ID)
	f.age(d.ID, 11, 20)
	f.pass()
	if got := f.state(d.ID); got != "waiting:" {
		t.Fatalf("before the year ended: %s", got)
	}
	f.age(d.ID, 12, 1)
	f.pass()
	if got := f.state(d.ID); got != "finalizing:expired" {
		t.Fatalf("after the year: %s", got)
	}
}

// A repository deleted before its organization cannot come back before it,
// and goes for good with it.
func TestPGDeletionInsideAnother(t *testing.T) {
	f := newDeletionFlow(t)
	if err := f.s.DeleteRepository(f.ctx, f.owner.ID, f.repo.ID, f.org.Slug+"/"+f.repo.Slug); err != nil {
		t.Fatal(err)
	}
	inner := f.waiting()
	if err := f.s.DeleteOrganization(f.ctx, f.owner.ID, f.org.ID, f.org.Slug); err != nil {
		t.Fatal(err)
	}
	// Both are listed, the repository as one that has to wait.
	both := func() (outer DeletionView) {
		t.Helper()
		views, err := f.s.ListDeletions(f.ctx, f.owner.ID)
		if err != nil || len(views) != 2 || views[0].Kind != domain.SpaceOrganization || views[1].ID != inner.ID || !views[1].ParentDeleted {
			t.Fatalf("the owner sees %+v %v", views, err)
		}
		return views[0]
	}
	outer := both()
	if _, err := f.s.RestoreDeletion(f.ctx, f.owner.ID, inner.ID, nil, nil); !errors.Is(err, domain.ErrDeletionParent) {
		t.Fatalf("the repository before its organization: %v", err)
	}
	restore := func(id string) error {
		return f.s.withIdentity(f.ctx, func(ctx context.Context) error {
			_, err := f.st.RestoreDeletion(ctx, id, nil, nil, time.Now())
			return err
		})
	}
	if err := restore(inner.ID); err == nil {
		t.Fatal("the repository came back without its organization")
	}
	if _, err := f.s.RestoreDeletion(f.ctx, f.owner.ID, outer.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.waiting(); got.ID != inner.ID {
		t.Fatalf("after the organization is back the owner sees %+v", got)
	}
	if err := f.s.DeleteOrganization(f.ctx, f.owner.ID, f.org.ID, f.org.Slug); err != nil {
		t.Fatal(err)
	}
	outer = both()
	f.age(outer.ID, domain.DeletionGraceMonths, 0)
	if err := f.s.DeleteForGood(f.ctx, f.owner.ID, outer.ID, outer.Name); err != nil {
		t.Fatal(err)
	}
	if got := f.state(inner.ID); got != "finalizing:parent" {
		t.Fatalf("the repository deleted before: %s", got)
	}
}

// Of a restore and a final deletion at the same moment exactly one happens,
// whole.
func TestPGRestoreAgainstDeletingForGood(t *testing.T) {
	f := newDeletionFlow(t)
	for range 4 {
		d := f.deleteOrganization()
		f.age(d.ID, domain.DeletionGraceMonths, 0)
		restored, final := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := f.s.RestoreDeletion(f.ctx, f.owner.ID, d.ID, nil, nil)
			restored <- err
		}()
		go func() { final <- f.s.DeleteForGood(f.ctx, f.owner.ID, d.ID, d.Name) }()
		restoreErr, finalErr := <-restored, <-final
		if (restoreErr == nil) == (finalErr == nil) {
			t.Fatalf("restore: %v, for good: %v", restoreErr, finalErr)
		}
		_, err := f.st.GetRepository(f.ctx, f.repo.ID)
		if (err == nil) != (restoreErr == nil) {
			t.Fatalf("the repository after restore %v: %v", restoreErr, err)
		}
		if restoreErr != nil {
			if got := f.state(d.ID); got != "finalizing:request" {
				t.Fatalf("the deletion: %s", got)
			}
			f.org = f.organization(f.owner, "flow-"+suffix())
			f.repo = f.repository(f.owner, f.org, "content")
			f.exec(`UPDATE deletions SET state='final' WHERE id=$1`, d.ID)
		}
	}
}

// A legal hold refuses every final deletion but not a restore, and an owner
// of the deleted enterprise releases it.
func TestPGDeletionUnderALegalHold(t *testing.T) {
	f := newRestoreFixture(t)
	owner := f.team.owner.ID
	f.deleteEnterprise()
	list := func() DeletionView {
		t.Helper()
		views, err := f.s.ListDeletions(f.ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		for _, view := range views {
			if view.SubjectID == f.enterprise.ID {
				return view
			}
		}
		t.Fatalf("the owner does not see it: %+v", views)
		return DeletionView{}
	}
	d := list()
	if len(d.Holds) != 1 || !d.CanReleaseHolds {
		t.Fatalf("the hold: %+v %v", d.Holds, d.CanReleaseHolds)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE deletions SET deleted_at=deleted_at-interval '4 months' WHERE id=$1`, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DeleteForGood(f.ctx, owner, d.ID, d.Name); !errors.Is(err, domain.ErrDeletionHeld) {
		t.Fatalf("deleted for good under a hold: %v", err)
	}
	if _, err := f.s.RestoreDeletion(f.ctx, owner, d.ID, nil, nil); err != nil {
		t.Fatalf("restored under a hold: %v", err)
	}
	if held := f.one(`SELECT count(*)::text FROM repository_legal_holds WHERE enterprise_id=$1`, f.enterprise.ID); held != "1" {
		t.Errorf("holds after the restore: %s", held)
	}
	f.deleteEnterprise()
	d = list()
	if released, err := f.s.ReleaseDeletionHolds(f.ctx, owner, d.ID); err != nil || released != 1 {
		t.Fatalf("released: %d %v", released, err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE deletions SET deleted_at=deleted_at-interval '4 months' WHERE id=$1`, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DeleteForGood(f.ctx, owner, d.ID, d.Name); err != nil {
		t.Fatal(err)
	}
}

// The operator deletes for good before the three months are over, for
// someone who may decide about it, and says so in the audit log.
func TestPGOperatorDeletesForGoodEarly(t *testing.T) {
	f := newDeletionFlow(t)
	d := f.deleteOrganization()
	request := OperatorDeletion{ID: d.ID, Confirm: d.Name, Meeting: time.Now().UTC().Format(time.DateOnly), AskedBy: f.other.ID}
	if _, err := f.s.DeleteForGoodByOperator(f.ctx, request); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("asked by a member: %v", err)
	}
	request.AskedBy = f.owner.ID
	if _, err := f.s.DeleteForGoodByOperator(f.ctx, request); err != nil {
		t.Fatal(err)
	}
	if got := f.state(d.ID); got != "finalizing:operator" {
		t.Fatal(got)
	}
	if got := f.text(`SELECT actor_id||':'||reason FROM organization_audit_events WHERE organization_id=$1 AND action='organization.deleted_for_good'`, f.org.ID); !strings.HasPrefix(got, "operator:deleted for good by the operator, asked by "+f.owner.ID) {
		t.Errorf("the audit event: %s", got)
	}
	if _, err := f.s.DeleteForGoodByOperator(f.ctx, request); !errors.Is(err, domain.ErrDeletionDecided) {
		t.Fatalf("twice: %v", err)
	}
}

// The API's account has no right on the archive: deleting, listing,
// restoring and deleting for good work with the rights scripts alone.
func TestPGRestoreWithTheRightsOfTheServersAccount(t *testing.T) {
	f := newDeletionFlow(t)
	role := "cxt_restore_" + suffix()
	f.exec(`CREATE ROLE ` + role)
	t.Cleanup(func() { f.db.Exec(context.Background(), `DROP OWNED BY `+role+`; DROP ROLE `+role) })
	f.exec(`GRANT USAGE ON SCHEMA public TO ` + role)
	f.exec(`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO ` + role)
	f.exec(`GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO ` + role)
	f.exec(`REVOKE ALL ON deletions, deletion_subjects, deletion_records, deletion_emails, enterprise_audit_sinks FROM ` + role)
	for _, script := range []string{"0181", "0193", "0196", "0208"} {
		raw, err := os.ReadFile("../../../schemas/db/runtime_rights/" + script + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		f.exec(string(raw))
	}
	dsn, err := url.Parse(collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	query := dsn.Query()
	query.Set("role", role)
	dsn.RawQuery = query.Encode()
	st, err := store.NewPostgresStore(f.ctx, dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	server := NewIdentityService(nil, st)
	if err := server.ConfigureInvitationEmail(f.mail, "CXTHub <noreply@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	remove := func() DeletionView {
		t.Helper()
		if err := server.DeleteOrganization(f.ctx, f.owner.ID, f.org.ID, f.org.Slug); err != nil {
			t.Fatal(err)
		}
		views, err := server.ListDeletions(f.ctx, f.owner.ID)
		if err != nil || len(views) != 1 {
			t.Fatalf("%+v %v", views, err)
		}
		return views[0]
	}
	d := remove()
	if _, err := server.RestoreDeletion(f.ctx, f.owner.ID, d.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	d = remove()
	f.age(d.ID, domain.DeletionGraceMonths, 1)
	worker, _ := server.DeletionWorker()
	if err := worker.Process(f.ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if sent, err := worker.Send(f.ctx); err != nil || !sent {
		t.Fatal(sent, err)
	}
	if err := server.DeleteForGood(f.ctx, f.owner.ID, d.ID, d.Name); err != nil {
		t.Fatal(err)
	}
	for f.text(`SELECT (purged_at IS NOT NULL)::text FROM repositories WHERE id=$1`, f.repo.ID) != "true" {
		if purge, err := st.PurgeNextDeletedRepository(f.ctx, ""); err != nil || purge.Repository == "" {
			t.Fatal(purge, err)
		}
	}
	for f.state(d.ID) != "final:request" {
		if id, err := st.FinishDeletion(f.ctx); err != nil || id == "" {
			t.Fatal(id, err)
		}
	}
	if _, err := st.DropDeletedEnterpriseAuditSinks(f.ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
}
