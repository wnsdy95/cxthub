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
	// quota refuses for a used-up quota.
	quota bool
	sent  []domain.EmailMessage
	// ids are the provider's IDs of what was sent, by address.
	ids map[string]string
	// keys are the texts sent under each idempotency key.
	keys map[string]string
}

func (m *deletionMailbox) Send(_ context.Context, key string, message domain.EmailMessage) (string, error) {
	if m.down {
		return "", &outbound.EmailDeliveryError{Reason: "refused"}
	}
	if m.quota {
		return "", &outbound.EmailDeliveryError{Reason: "daily_quota_exceeded", Retryable: true, Refused: true, Quota: true, RetryAfter: time.Hour}
	}
	if m.ids == nil {
		m.ids, m.keys = map[string]string{}, map[string]string{}
	}
	if text, ok := m.keys[key]; ok && text != message.Text {
		return "", &outbound.EmailDeliveryError{Reason: "idempotency_conflict"}
	}
	m.keys[key] = message.Text
	m.sent = append(m.sent, message)
	id := domain.NewID("mail_")
	m.ids[message.To[0]] = id
	return id, nil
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
	f.passAt(time.Now())
}

func (f *deletionFlow) passAt(now time.Time) {
	f.t.Helper()
	if err := f.worker.Process(f.ctx, now.UTC()); err != nil {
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

// noticeUntil is until when the last notice just sent says a restore is possible.
func (f *deletionFlow) noticeUntil() time.Time {
	f.t.Helper()
	for _, m := range f.mail.sent {
		if _, rest, ok := strings.Cut(m.Text, "You can still restore it until "); ok {
			until, _, _ := strings.Cut(rest, ".")
			at, err := time.Parse("January 2, 2006, 3:04 PM UTC", until)
			if err != nil {
				f.t.Fatal(err)
			}
			return at
		}
	}
	f.t.Fatal("no last notice was sent")
	return time.Time{}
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
	if got := f.mail.take(f.owner.Email); got != "An organization was deleted on CXTHub" {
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
	if got := f.mail.take(f.owner.Email); got != "An organization was deleted for good" {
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
	f.exec(`UPDATE deletion_emails SET queued_at=now()-interval '31 days' WHERE deletion_id=$1`, d.ID)
	f.pass()
	until := f.noticeUntil()
	if got := f.mail.take(f.owner.Email); got != "Last notice: a deleted organization will be deleted for good" {
		t.Fatalf("the notice after the provider came back: %q", got)
	}
	// The owner can restore it as long as the notice says, which is a month.
	month := domain.DeletionEnds(d.DeletedAt.AddDate(-2, 0, 0), time.Now())
	if ends := f.waiting().FinalBy; until.After(ends) || month.Sub(until) > 5*time.Minute || ends.Sub(until) > 5*time.Minute {
		t.Fatalf("the notice says until %s, a month from now is %s, and it is deleted for good on %s", until, month, ends)
	}
	f.pass()
	if got := f.state(d.ID); got != "waiting:" {
		t.Fatalf("deleted for good right after the notice: %s", got)
	}
	f.exec(`UPDATE deletion_emails SET queued_at=now()-interval '32 days', accepted_at=now()-interval '32 days' WHERE deletion_id=$1 AND kind='last'`, d.ID)
	f.pass()
	if got := f.state(d.ID); got != "finalizing:expired" {
		t.Fatalf("a year and a month after the notice: %s", got)
	}
	if got := f.text(`SELECT actor_id||':'||reason FROM organization_audit_events WHERE organization_id=$1 AND action='organization.deleted_for_good'`, f.org.ID); got != "system:deleted for good one year after the deletion" {
		t.Errorf("the audit event: %s", got)
	}
}

// A last notice that bounced is no notice. The address gets no other, a new
// one does at once, and the month counts from the notice that arrived.
func TestPGDeletionWaitsForANoticeThatArrives(t *testing.T) {
	f := newDeletionFlow(t)
	outcome := func(kind domain.EmailOutcomeKind) {
		t.Helper()
		if err := f.st.PutEmailOutcome(f.ctx, domain.EmailOutcome{ProviderID: f.mail.ids[f.owner.Email], Outcome: kind, At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	const notice = "Last notice: a deleted organization will be deleted for good"
	d := f.deleteOrganization()
	f.pass()
	f.age(d.ID, 11, 5)
	// A used-up quota costs no attempt.
	f.mail.quota = true
	f.mail.take("")
	f.pass()
	if got := f.text(`SELECT state||':'||attempts||':'||key_round FROM deletion_emails WHERE deletion_id=$1 AND kind='last'`, d.ID); got != "queued:0:1" {
		t.Fatalf("after a used-up quota: %s", got)
	}
	f.mail.quota = false
	f.exec(`UPDATE deletion_emails SET next_attempt=now() WHERE deletion_id=$1`, d.ID)
	f.pass()
	for _, m := range f.mail.sent {
		if (m.Subject == notice) != (m.Priority == domain.EmailUrgent) {
			t.Fatalf("%q has priority %d", m.Subject, m.Priority)
		}
	}
	if got := f.mail.take(f.owner.Email); got != notice {
		t.Fatalf("the notice: %q", got)
	}
	if f.waiting().EmailRefused {
		t.Fatal("refused before the provider said so")
	}
	outcome(domain.EmailBounced)
	if !f.waiting().EmailRefused {
		t.Fatal("the owner does not hear that their address refused the notice")
	}
	f.age(d.ID, 14, 0)
	f.exec(`UPDATE deletion_emails SET accepted_at=now()-interval '90 days', queued_at=now()-interval '90 days' WHERE deletion_id=$1`, d.ID)
	f.pass()
	if got, mail := f.state(d.ID), f.mail.take(f.owner.Email); got != "waiting:" || mail != "" {
		t.Fatalf("after a notice that bounced: %s, sent %q", got, mail)
	}
	// The owner corrects the address.
	f.owner.Email = "corrected-" + f.owner.Email
	f.exec(`UPDATE users SET email=$2 WHERE id=$1`, f.owner.ID, f.owner.Email)
	if f.waiting().EmailRefused {
		t.Fatal("still refused with another address")
	}
	f.pass()
	if got := f.mail.take(f.owner.Email); got != notice {
		t.Fatalf("the notice to the new address: %q", got)
	}
	// It failed at the provider: sent again to the same address in a month.
	outcome(domain.EmailFailed)
	f.pass()
	if got := f.mail.take(f.owner.Email); got != "" {
		t.Fatalf("sent again at once: %q", got)
	}
	f.exec(`UPDATE deletion_emails SET queued_at=now()-interval '31 days' WHERE deletion_id=$1`, d.ID)
	f.pass()
	if got := f.mail.take(f.owner.Email); got != notice {
		t.Fatalf("the notice a month after it failed: %q", got)
	}
	// One its reader called spam arrived.
	outcome(domain.EmailComplained)
	f.pass()
	if got := f.state(d.ID); got != "waiting:" {
		t.Fatalf("less than a month after the notice: %s", got)
	}
	f.exec(`UPDATE deletion_emails SET queued_at=now()-interval '32 days', accepted_at=now()-interval '32 days' WHERE deletion_id=$1 AND kind='last'`, d.ID)
	f.pass()
	if got := f.state(d.ID); got != "finalizing:expired" {
		t.Fatalf("a month after a notice that arrived: %s", got)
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

// While its organization waits, a repository deleted before it waits too,
// even past its own year and with its last notice sent, and nobody is
// written to about it. Its month begins when the organization is back, with a
// new notice, also on the day of the first one.
func TestPGDeletionWaitsWithTheSpaceAbove(t *testing.T) {
	f := newDeletionFlow(t)
	if err := f.s.DeleteRepository(f.ctx, f.owner.ID, f.repo.ID, f.org.Slug+"/"+f.repo.Slug); err != nil {
		t.Fatal(err)
	}
	inner := f.waiting()
	f.age(inner.ID, 11, 20)
	f.passAt(time.Now().Add(-3 * time.Hour))
	if got := f.mail.take(f.owner.Email); !strings.Contains(got, "Last notice: ") {
		t.Fatalf("the last notice: %q", got)
	}
	if err := f.s.DeleteOrganization(f.ctx, f.owner.ID, f.org.ID, f.org.Slug); err != nil {
		t.Fatal(err)
	}
	f.pass()
	f.mail.take("")
	f.exec(`UPDATE deletion_emails SET accepted_at=now()-interval '40 days' WHERE deletion_id=$1`, inner.ID)
	f.age(inner.ID, 14, 0)
	f.pass()
	if got, mail := f.state(inner.ID), f.mail.take(f.owner.Email); got != "waiting:" || mail != "" {
		t.Fatalf("inside a deletion that waits: %s, %q", got, mail)
	}
	if err := f.s.DeleteForGood(f.ctx, f.owner.ID, inner.ID, inner.Name); !errors.Is(err, domain.ErrDeletionParent) {
		t.Fatalf("for good before its organization: %v", err)
	}
	outer := f.text(`SELECT id FROM deletions WHERE subject_id=$1 AND state='waiting'`, f.org.ID)
	if _, err := f.s.RestoreDeletion(f.ctx, f.owner.ID, outer, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.pass()
	f.pass()
	if got, mail := f.state(inner.ID), f.mail.take(f.owner.Email); got != "waiting:" || !strings.Contains(mail, "Last notice: ") {
		t.Fatalf("after the organization is back: %s, %q", got, mail)
	}
	if ends := f.waiting().FinalBy; ends.Before(time.Now().AddDate(0, 0, 27)) {
		t.Fatalf("the list says %s", ends)
	}
}

// The migration can find a repository whose organization is deleted for good
// already. Nobody can restore it, so it does not wait.
func TestPGDeletionAfterTheSpaceAboveIsGone(t *testing.T) {
	f := newDeletionFlow(t)
	if err := f.s.DeleteRepository(f.ctx, f.owner.ID, f.repo.ID, f.org.Slug+"/"+f.repo.Slug); err != nil {
		t.Fatal(err)
	}
	inner := f.waiting()
	if err := f.s.DeleteOrganization(f.ctx, f.owner.ID, f.org.ID, f.org.Slug); err != nil {
		t.Fatal(err)
	}
	outer := f.text(`SELECT id FROM deletions WHERE subject_id=$1`, f.org.ID)
	f.exec(`UPDATE deletions SET state='final', final_cause='before' WHERE id=$1`, outer)
	f.pass()
	if got := f.state(inner.ID); got != "waiting:" {
		t.Fatalf("within its three months: %s", got)
	}
	f.age(inner.ID, domain.DeletionGraceMonths, 1)
	f.pass()
	if got := f.state(inner.ID); got != "finalizing:parent" {
		t.Fatalf("after three months: %s", got)
	}
}

// What the e-mails say goes with the deletion: no row is left once the last
// one is sent, nor after a restore.
func TestPGDeletionEmailsAreNotKept(t *testing.T) {
	f := newDeletionFlow(t)
	rows := func(id string) string {
		return f.text(`SELECT count(*)::text FROM deletion_emails WHERE deletion_id=$1`, id)
	}
	d := f.deleteOrganization()
	f.pass()
	if got := rows(d.ID); got == "0" {
		t.Fatal("no e-mail about the deletion")
	}
	if _, err := f.s.RestoreDeletion(f.ctx, f.owner.ID, d.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := rows(d.ID); got != "0" {
		t.Fatalf("%s e-mails after the restore", got)
	}
	d = f.deleteOrganization()
	f.pass()
	f.age(d.ID, domain.DeletionGraceMonths, 0)
	if err := f.s.DeleteForGood(f.ctx, f.owner.ID, d.ID, d.Name); err != nil {
		t.Fatal(err)
	}
	f.purge(f.repo.ID)
	for f.state(d.ID) != "final:request" {
		if id, err := f.st.FinishDeletion(f.ctx); err != nil || id == "" {
			t.Fatal(id, err)
		}
	}
	if got := rows(d.ID); got != "1" {
		t.Fatalf("%s e-mails wait after the end, want the last one", got)
	}
	f.pass()
	if got, mail := rows(d.ID), f.mail.take(f.owner.Email); got != "0" || !strings.HasSuffix(mail, "deleted for good") {
		t.Fatalf("%s e-mails are left, sent %q", got, mail)
	}
}

// Who leaves the organization and loses the direct access loses it in the
// deleted repositories too, and one they created goes to another owner;
// "retain" keeps it.
func TestPGLeavingAnOrganizationAndItsDeletedRepositories(t *testing.T) {
	f := newDeletionFlow(t)
	f.exec(`INSERT INTO memberships(repository_id,user_id,role,created_at) VALUES($1,$2,'owner',now())`, f.repo.ID, f.other.ID)
	second := f.user("flow-second")
	join := func(user domain.User, role domain.OrganizationRole) {
		t.Helper()
		if err := f.s.UpdateOrganizationMember(f.ctx, f.owner.ID, f.org.ID, user.ID, role); err != nil {
			t.Fatal(err)
		}
	}
	join(second, domain.OrganizationOwner)
	if err := f.s.DeleteRepository(f.ctx, f.owner.ID, f.repo.ID, f.org.Slug+"/"+f.repo.Slug); err != nil {
		t.Fatal(err)
	}
	d := f.waiting()
	sees := func(user domain.User) bool {
		t.Helper()
		views, err := f.s.ListDeletions(f.ctx, user.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(views) == 1
	}
	leave := func(user domain.User, access string) {
		t.Helper()
		if err := f.s.OffboardOrganizationMember(f.ctx, second.ID, f.org.ID, user.ID, access); err != nil {
			t.Fatal(err)
		}
	}
	leave(f.other, "retain")
	if !sees(f.other) {
		t.Fatal("retained access is gone")
	}
	join(f.other, domain.OrganizationMember)
	leave(f.other, "revoke")
	if sees(f.other) {
		t.Fatal("a former member still sees the deletion")
	}
	if _, err := f.s.RestoreDeletion(f.ctx, f.other.ID, d.ID, nil, nil); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a former member restores: %v", err)
	}
	leave(f.owner, "revoke")
	if sees(f.owner) {
		t.Fatal("the creator who left still sees the deletion")
	}
	f.age(d.ID, domain.DeletionGraceMonths, 1)
	if err := f.s.DeleteForGood(f.ctx, f.owner.ID, d.ID, d.Name); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the creator who left deletes it for good: %v", err)
	}
	if got := f.text(`SELECT reason FROM organization_audit_events WHERE organization_id=$1 AND target_id=$2 AND action='organization.member.removed'`, f.org.ID, f.owner.ID); !strings.Contains(got, "went to another owner: 1") {
		t.Errorf("the audit event: %q", got)
	}
	views, err := f.s.ListDeletions(f.ctx, second.ID)
	if err != nil || len(views) != 1 {
		t.Fatal(views, err)
	}
	for _, person := range views[0].People {
		if person.UserID == f.other.ID || person.UserID == f.owner.ID || person.Role != "owner" {
			t.Fatalf("the list shows more than the new owner: %+v", views[0].People)
		}
	}
	if _, err := f.s.RestoreDeletion(f.ctx, second.ID, d.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, user := range []domain.User{f.owner, f.other} {
		if role, ok := f.s.RoleOf(f.ctx, f.repo.ID, user.ID); ok {
			t.Errorf("%s is %s after the restore", user.Username, role)
		}
	}
	if got := f.text(`SELECT owner_id FROM repositories WHERE id=$1`, f.repo.ID); got != second.ID {
		t.Errorf("the repository belongs to %s", got)
	}
}

// An organization's list shows the role in the organization: the creator of
// one of its repositories is a member. Left out of the restore, they are no
// owner of the repository any more.
func TestPGDeletionPeopleAndTheCreator(t *testing.T) {
	f := newDeletionFlow(t)
	f.exec(`UPDATE repositories SET owner_id=$2 WHERE id=$1`, f.repo.ID, f.other.ID)
	f.exec(`INSERT INTO memberships(repository_id,user_id,role,created_at) VALUES($1,$2,'owner',now())`, f.repo.ID, f.other.ID)
	d := f.deleteOrganization()
	roles := map[string]string{}
	for _, person := range d.People {
		roles[person.UserID] = person.Role
	}
	if len(roles) != 2 || roles[f.owner.ID] != "owner" || roles[f.other.ID] != "member" {
		t.Fatalf("the people: %v", roles)
	}
	if _, err := f.s.RestoreDeletion(f.ctx, f.owner.ID, d.ID, nil, []string{f.owner.ID}); !errors.Is(err, domain.ErrDeletionNoOwner) {
		t.Fatalf("restored with a repository's creator alone: %v", err)
	}
	if _, err := f.s.RestoreDeletion(f.ctx, f.owner.ID, d.ID, nil, []string{f.other.ID}); err != nil {
		t.Fatal(err)
	}
	if role, ok := f.s.RoleOf(f.ctx, f.repo.ID, f.other.ID); ok {
		t.Errorf("the creator who was left out is %s", role)
	}
	if got := f.text(`SELECT owner_id FROM repositories WHERE id=$1`, f.repo.ID); got != f.owner.ID {
		t.Errorf("the repository belongs to %s", got)
	}
}

// Whoever could delete a repository deletes it for good after the three
// months, its admins too; of an organization or enterprise only an owner. The
// audit logs name who did it, and only owners are told by e-mail.
func TestPGWhoDeletesForGood(t *testing.T) {
	f := newDeletionFlow(t)
	enterpriseOwner, enterpriseAdmin := f.user("ent-owner"), f.user("ent-admin")
	organizationAdmin, repositoryOwner, maintainer := f.user("org-admin"), f.user("repo-owner"), f.user("maintainer")
	enterprise, err := f.s.CreateEnterprise(f.ctx, enterpriseOwner, "Final", "final-"+suffix())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.PutEnterpriseMember(f.ctx, domain.EnterpriseMembership{EnterpriseID: enterprise.ID, UserID: enterpriseAdmin.ID, Role: domain.EnterpriseAdmin, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	for user, role := range map[string]domain.OrganizationRole{enterpriseOwner.ID: domain.OrganizationMember, enterpriseAdmin.ID: domain.OrganizationMember,
		organizationAdmin.ID: domain.OrganizationAdmin, maintainer.ID: domain.OrganizationMember} {
		if err := f.s.UpdateOrganizationMember(f.ctx, f.owner.ID, f.org.ID, user, role); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.st.SetOrganizationEnterprise(f.ctx, f.org.ID, enterprise.ID); err != nil {
		t.Fatal(err)
	}
	sees := func(user domain.User, id string) (listed, final bool) {
		t.Helper()
		views, err := f.s.ListDeletions(f.ctx, user.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, view := range views {
			if view.ID == id {
				return true, view.CanDeleteForGood
			}
		}
		return false, false
	}
	deleted := func(name string) (domain.Repository, string, string) {
		t.Helper()
		repo := f.repository(f.owner, f.org, name)
		for user, role := range map[string]domain.MemberRole{repositoryOwner.ID: domain.RoleOwner, maintainer.ID: domain.RoleMaintainer, f.other.ID: domain.RoleMember} {
			if err := f.st.AddMember(f.ctx, domain.Membership{RepositoryID: repo.ID, UserID: user, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.s.DeleteRepository(f.ctx, f.owner.ID, repo.ID, f.org.Slug+"/"+repo.Slug); err != nil {
			t.Fatal(err)
		}
		return repo, f.text(`SELECT id FROM deletions WHERE subject_id=$1`, repo.ID), f.org.Slug + "/" + repo.Slug
	}
	for role, person := range map[string]domain.User{"organization owner": f.owner, "repository owner": repositoryOwner, "organization admin": organizationAdmin,
		"enterprise owner": enterpriseOwner, "enterprise admin": enterpriseAdmin} {
		repo, id, name := deleted("by-" + strings.ReplaceAll(role, " ", "-"))
		if err := f.s.DeleteForGood(f.ctx, person.ID, id, name); !errors.Is(err, domain.ErrDeletionTooEarly) {
			t.Errorf("%s, before the three months: %v", role, err)
		}
		f.age(id, domain.DeletionGraceMonths, 1)
		if listed, final := sees(person, id); !listed || !final {
			t.Errorf("%s: listed %v, may delete it for good %v", role, listed, final)
		}
		for _, refused := range []domain.User{maintainer, f.other} {
			if listed, _ := sees(refused, id); listed {
				t.Errorf("%s sees the deletion", refused.Username)
			}
			if err := f.s.DeleteForGood(f.ctx, refused.ID, id, name); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("%s deletes it for good: %v", refused.Username, err)
			}
		}
		f.pass()
		f.mail.sent = nil
		if err := f.s.DeleteForGood(f.ctx, person.ID, id, name); err != nil {
			t.Errorf("%s: %v", role, err)
		}
		if got := f.state(id) + ":" + f.text(`SELECT final_by FROM deletions WHERE id=$1`, id); got != "finalizing:request:"+person.ID {
			t.Errorf("%s: %s", role, got)
		}
		for _, log := range []string{`organization_audit_events WHERE action='repository.deleted_for_good' AND target_id=$1`, `enterprise_audit_events WHERE action='repository.deleted_for_good' AND target_id=$1`} {
			if got := f.text(`SELECT coalesce(string_agg(actor_id,','),'') FROM `+log, repo.ID); got != person.ID {
				t.Errorf("%s: the audit log names %q: %s", role, got, log)
			}
		}
		f.pass()
		told := map[string]bool{}
		for _, message := range f.mail.sent {
			told[message.To[0]] = true
		}
		for _, owner := range []domain.User{f.owner, repositoryOwner, enterpriseOwner} {
			if !told[owner.Email] {
				t.Errorf("%s: the owner %s is not told", role, owner.Username)
			}
		}
		if len(told) != 3 {
			t.Errorf("%s: told %v", role, told)
		}
	}

	// The role counts when the button is pressed, not when the page was
	// opened, and an admin cannot ask the operator to do it earlier.
	_, id, name := deleted("lost-role")
	request := OperatorDeletion{ID: id, Confirm: name, Meeting: time.Now().UTC().Format(time.DateOnly), AskedBy: organizationAdmin.ID}
	if _, err := f.s.DeleteForGoodByOperator(f.ctx, request); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("asked by an admin: %v", err)
	}
	f.age(id, domain.DeletionGraceMonths, 1)
	if _, final := sees(organizationAdmin, id); !final {
		t.Error("the admin may not delete it for good")
	}
	if err := f.s.UpdateOrganizationMember(f.ctx, f.owner.ID, f.org.ID, organizationAdmin.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DeleteForGood(f.ctx, organizationAdmin.ID, id, name); !errors.Is(err, domain.ErrNotFound) || f.state(id) != "waiting:" {
		t.Errorf("an admin who is none any more: %v, %s", err, f.state(id))
	}
	if _, err := f.s.RestoreDeletion(f.ctx, enterpriseAdmin.ID, id, nil, nil); err != nil {
		t.Errorf("an admin restores: %v", err)
	}

	// The organization, then the enterprise: owners only.
	if err := f.s.UpdateOrganizationMember(f.ctx, f.owner.ID, f.org.ID, organizationAdmin.ID, domain.OrganizationAdmin); err != nil {
		t.Fatal(err)
	}
	for _, space := range []struct {
		id, name string
		delete   func() error
		refused  []domain.User
	}{
		{f.org.ID, f.org.Slug, func() error { return f.s.DeleteOrganization(f.ctx, enterpriseOwner.ID, f.org.ID, f.org.Slug) }, []domain.User{organizationAdmin, enterpriseAdmin, f.owner}},
		{enterprise.ID, enterprise.Slug, func() error { return f.s.DeleteEnterprise(f.ctx, enterpriseOwner.ID, enterprise.ID, enterprise.Slug) }, []domain.User{enterpriseAdmin}},
	} {
		if err := space.delete(); err != nil {
			t.Fatal(err)
		}
		id := f.text(`SELECT id FROM deletions WHERE subject_id=$1`, space.id)
		f.age(id, domain.DeletionGraceMonths, 1)
		for _, person := range space.refused {
			if err := f.s.DeleteForGood(f.ctx, person.ID, id, space.name); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("%s: %s deletes it for good: %v", space.name, person.Username, err)
			}
		}
		if err := f.s.DeleteForGood(f.ctx, enterpriseOwner.ID, id, space.name); err != nil {
			t.Errorf("%s: its owner: %v", space.name, err)
		}
	}
}

// A deprovisioned account loses what it had in what was deleted on its own
// in the enterprise, except as the last owner of an organization.
func TestPGDeprovisionedAccountAndWhatIsDeleted(t *testing.T) {
	f := newRestoreFixture(t)
	owner, person, org, ep := f.team.owner, f.member, f.team.organization, f.enterprise.ID
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(f.ctx, query, args...); err != nil {
			t.Fatal(query, err)
		}
	}
	exec(`UPDATE memberships SET role='owner' WHERE repository_id=$1 AND user_id=$2`, f.repo.ID, person.ID)
	if err := f.s.DeleteRepository(f.ctx, owner.ID, f.repo.ID, org.Slug+"/"+f.repo.Slug+"-new"); err != nil {
		t.Fatal(err)
	}
	deprovision := func(user string) {
		t.Helper()
		if err := f.s.withIdentity(f.ctx, func(ctx context.Context) error {
			return f.s.deprovisionSCIMAccount(ctx, ep, scimActor{audit: owner.ID, account: owner.ID}, "identity", user)
		}); err != nil {
			t.Fatal(err)
		}
	}
	archived := func(subject, user string) string {
		return f.one(`SELECT count(*)::text FROM deletion_records r JOIN deletions d ON d.id=r.deletion_id WHERE d.subject_id=$1 AND r.record->>'user_id'=$2`, subject, user)
	}
	if archived(f.repo.ID, person.ID) == "0" {
		t.Fatal("the fixture archived nothing of the person")
	}
	exec(`UPDATE repositories SET owner_id=$2 WHERE id=$1`, f.repo.ID, person.ID)
	exec(`UPDATE deletion_records r SET record=record||jsonb_build_object('owner_id',$2::text) FROM deletions d WHERE d.id=r.deletion_id AND d.subject_id=$1 AND r.table_name='repositories'`, f.repo.ID, person.ID)
	// The organization too, on its own, with the person as another owner.
	exec(`UPDATE organization_memberships SET role='owner' WHERE organization_id=$1 AND user_id=$2`, org.ID, person.ID)
	if err := f.s.DeleteOrganization(f.ctx, owner.ID, org.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	if archived(org.ID, person.ID) == "0" {
		t.Fatal("the fixture archived nothing of the person's organization")
	}
	deprovision(person.ID)
	for _, subject := range []string{f.repo.ID, org.ID} {
		if got := archived(subject, person.ID); got != "0" {
			t.Errorf("%s keeps %s rows of the person", subject, got)
		}
	}
	if views, err := f.s.ListDeletions(f.ctx, person.ID); err != nil || len(views) != 0 {
		t.Errorf("the person sees %+v %v", views, err)
	}
	if got := f.one(`SELECT owner_id FROM repositories WHERE id=$1`, f.repo.ID); got != owner.ID {
		t.Errorf("the repository the person created belongs to %s", got)
	}
	if got := f.one(`SELECT count(*)::text FROM enterprise_audit_events WHERE enterprise_id=$1 AND action='enterprise.scim.deleted_repository_moved' AND target_id=$2`, ep, "repository:"+f.repo.ID+":"+owner.ID); got != "1" {
		t.Errorf("%s audit events name the repository's new owner", got)
	}
	deprovision(owner.ID)
	if archived(org.ID, owner.ID) == "0" {
		t.Error("the organization's last owner is gone")
	}
	if got := f.one(`SELECT count(*)::text FROM enterprise_audit_events WHERE enterprise_id=$1 AND action='enterprise.scim.deprovision_kept' AND target_id=$2`, ep, "organization:"+org.ID+":"+owner.ID); got != "1" {
		t.Errorf("%s audit events name the kept owner", got)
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
	// Held beyond the year it sends no notice; the month of the notice
	// begins after the release.
	mail := &deletionMailbox{}
	if err := f.s.ConfigureInvitationEmail(mail, "CXTHub <noreply@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	worker, _ := f.s.DeletionWorker()
	pass := func() (state string, notices int) {
		t.Helper()
		if err := worker.Process(f.ctx, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		for sent := true; sent; {
			var err error
			if sent, err = worker.Send(f.ctx); err != nil {
				t.Fatal(err)
			}
		}
		for _, message := range mail.sent {
			if message.To[0] == f.team.owner.Email && strings.HasPrefix(message.Subject, "Last notice: ") {
				notices++
			}
		}
		mail.sent = nil
		return f.one(`SELECT state FROM deletions WHERE id=$1`, d.ID), notices
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE deletions SET deleted_at=deleted_at-interval '30 months' WHERE id=$1`, d.ID); err != nil {
		t.Fatal(err)
	}
	if state, notices := pass(); state != "waiting" || notices != 0 {
		t.Fatalf("held for thirty months: %s, %d notices", state, notices)
	}
	if released, err := f.s.ReleaseDeletionHolds(f.ctx, owner, d.ID); err != nil || released != 1 {
		t.Fatalf("released: %d %v", released, err)
	}
	if state, notices := pass(); state != "waiting" || notices != 1 {
		t.Fatalf("after the release: %s, %d notices", state, notices)
	}
	if state, _ := pass(); state != "waiting" {
		t.Fatalf("right after the notice: %s", state)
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
	for _, script := range []string{"0181", "0193", "0196", "0208", "0214"} {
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
	f.exec(`UPDATE deletions SET state_at=now()-interval '13 months' WHERE id=$1`, d.ID)
	if erased, err := st.EraseDeletedAudit(f.ctx); err != nil || erased == 0 {
		t.Fatal(erased, err)
	}
}
