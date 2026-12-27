//go:build postgres

package http

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal/paypaltest"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// pauseMail keeps what the buyers would be told.
type pauseMail struct{ sent []domain.EmailMessage }

func (m *pauseMail) Send(_ context.Context, _ string, message domain.EmailMessage) (string, error) {
	m.sent = append(m.sent, message)
	return domain.NewID("mail_"), nil
}

// pauseFlow is a repository on Basic whose owner deletes and restores it.
type pauseFlow struct {
	*billingPG
	mail  *pauseMail
	owner domain.User
	token string
	repo  domain.Repository
	name  string
	sub   string
	until time.Time
}

func newPauseFlow(t *testing.T) *pauseFlow {
	t.Helper()
	f := &pauseFlow{billingPG: newBillingPG(t, time.Now().Add(-time.Hour)), mail: &pauseMail{}}
	f.billing.SetPauseNotices(f.ids)
	if err := f.ids.ConfigureInvitationEmail(f.mail, "CXTHub <noreply@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	// Other tests' pauses belong to other stand-ins.
	f.exec(`UPDATE billing_pauses SET state='done' WHERE state<>'done'`)
	f.exec(`DELETE FROM notice_emails`)
	f.owner, f.token = f.login("paused")
	repo, err := f.ids.CreateRepository(f.ctx, f.owner, "paid-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	f.repo, f.name = repo, f.owner.Username+"/"+repo.Slug
	f.sub = f.subscribe(f.token, repositoryOf(repo.ID), "basic", "monthly", 0)
	f.until = *f.stored(f.sub).CurrentPeriodEnd
	return f
}

func (f *billingPG) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(f.ctx, query, args...); err != nil {
		f.t.Fatal(query, err)
	}
}

func (f *pauseFlow) delete() string {
	f.t.Helper()
	if status, out := f.deleteSpace("/api/v1/repositories/"+f.repo.ID, f.token, f.name); status != http.StatusNoContent {
		f.t.Fatalf("deletion: %d %v", status, out)
	}
	return f.deletion()
}

func (f *pauseFlow) deletion() string {
	f.t.Helper()
	views, err := f.ids.ListDeletions(f.ctx, f.owner.ID)
	if err != nil || len(views) != 1 {
		f.t.Fatalf("the owner's deletions: %+v %v", views, err)
	}
	return views[0].ID
}

func (f *pauseFlow) plans() []domain.DeletionPlan {
	f.t.Helper()
	views, err := f.ids.ListDeletions(f.ctx, f.owner.ID)
	if err != nil || len(views) != 1 || views[0].Plans == nil {
		f.t.Fatalf("the owner's deletions: %+v %v", views, err)
	}
	return views[0].Plans
}

func (f *pauseFlow) restore(id string) {
	f.t.Helper()
	if _, err := f.ids.RestoreDeletion(f.ctx, f.owner.ID, id, nil, nil); err != nil {
		f.t.Fatal("restore: ", err)
	}
}

// pass runs the worker with everything due now, whenever it was.
func (f *pauseFlow) pass() error {
	f.t.Helper()
	f.exec(`UPDATE billing_pauses SET next_attempt=now()-interval '1 second', leased_until=NULL WHERE state<>'done'`)
	return f.billing.ProcessPauses(f.ctx)
}

func (f *pauseFlow) mustPass() {
	f.t.Helper()
	if err := f.pass(); err != nil {
		f.t.Fatal("the worker: ", err)
	}
}

// ends moves the end of the period paid for.
func (f *pauseFlow) ends(at time.Time) {
	f.t.Helper()
	f.exec(`UPDATE billing_pauses SET period_end=$2 WHERE subscription_id=$1`, f.sub, at)
	f.exec(`UPDATE billing_subscriptions SET current_period_end=$2 WHERE subscription_id=$1`, f.sub, at)
}

func (f *pauseFlow) state() string {
	f.t.Helper()
	var state string
	if err := f.db.QueryRow(f.ctx, `SELECT state FROM billing_pauses WHERE subscription_id=$1 ORDER BY created_at DESC LIMIT 1`, f.sub).Scan(&state); err != nil {
		f.t.Fatal(err)
	}
	return state
}

// noAccess is why a buyer's payments do not go on, when that is why.
const noAccess = "You no longer have access to it, so your payment does not go on."

func (f *pauseFlow) mails() []string {
	f.t.Helper()
	worker, ok := f.ids.NoticeEmailWorker()
	if !ok {
		f.t.Fatal("no notice worker")
	}
	for {
		sent, err := worker.Send(f.ctx)
		if err != nil {
			f.t.Fatal(err)
		}
		if !sent {
			break
		}
	}
	var texts []string
	for _, m := range f.mail.sent {
		texts = append(texts, m.Subject+"\n"+m.Text)
	}
	return texts
}

// expect checks the state of the pause, PayPal's status, and whether the plan
// gives anything now.
func (f *pauseFlow) expect(when, state string, atPayPal domain.BillingStatus, entitles bool) {
	f.t.Helper()
	stored := f.stored(f.sub)
	if got := f.state(); got != state || f.fake.Subscription(f.sub).Status != atPayPal || stored.Entitles(time.Now()) != entitles {
		f.t.Fatalf("%s: %s, at PayPal %s, entitles %t; want %s, %s, %t: %+v", when, got, f.fake.Subscription(f.sub).Status, stored.Entitles(time.Now()), state, atPayPal, entitles, stored)
	}
}

func (f *pauseFlow) changes(name string) int {
	return f.fake.Requests["POST /v1/billing/subscriptions/"+f.sub+"/"+name]
}

func (f *pauseFlow) event(kind string) {
	f.t.Helper()
	if status, out := f.webhook(paypaltest.Event(domain.NewID("WH-"), "BILLING.SUBSCRIPTION."+kind, f.sub, true)); status != 200 {
		f.t.Fatalf("webhook %s: %d %v", kind, status, out)
	}
}

// Restored within the period paid for, the plan entitles at once until the
// same day, and the payments go on at PayPal with the next one on that day.
// The buyer is told once.
func TestPGPauseRestoreInTimeGoesOn(t *testing.T) {
	f := newPauseFlow(t)
	id := f.delete()
	f.expect("deleted", "paused", domain.BillingSuspended, false)
	plans := f.plans()
	if len(plans) != 1 || plans[0].Tier != domain.BillingTierBasic || plans[0].Kind != domain.SpaceRepository || plans[0].Name != f.name ||
		!plans[0].Renews || plans[0].Until == nil || !plans[0].Until.Equal(f.until) || plans[0].RenewsWith != "" {
		t.Fatalf("the plans a restore brings back: %+v", plans)
	}
	// What the server's own suspension sends back changes nothing, and
	// neither does the periodic work.
	f.event("SUSPENDED")
	f.exec(`UPDATE billing_subscriptions SET updated_at=now()-interval '7 hours' WHERE subscription_id=$1`, f.sub)
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Log("the periodic pass: ", err)
	}
	f.mustPass()
	f.expect("after the periodic work", "paused", domain.BillingSuspended, false)
	f.restore(id)
	f.expect("restored", "activating", domain.BillingSuspended, true)
	f.event("SUSPENDED")
	f.expect("a late webhook", "activating", domain.BillingSuspended, true)
	if err := f.billing.ProcessPauses(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.expect("the worker", "done", domain.BillingActive, true)
	f.event("ACTIVATED")
	f.mustPass()
	stored := f.stored(f.sub)
	if stored.EndedAt != nil || stored.Status != domain.BillingActive || !stored.CurrentPeriodEnd.Equal(f.until) || f.changes("activate") != 1 || f.changes("cancel") != 0 {
		t.Fatalf("after the restore: %+v, activated %d", stored, f.changes("activate"))
	}
	mails := f.mails()
	if len(mails) != 1 || !strings.Contains(mails[0], "Payments continue for a restored repository\nThe plan of "+f.name+" goes on") || !strings.Contains(mails[0], "Next payment: "+f.until.UTC().Format("January 2, 2006")) {
		t.Fatalf("the buyer's e-mails: %v", mails)
	}
	if s := f.mustSpace(f.token, repositoryOf(f.repo.ID)); s.Entitlement.Tier != domain.BillingTierBasic {
		t.Fatalf("the restored repository's plan: %+v", s)
	}
}

// The period ends while it is deleted: the worker cancels at PayPal, and a
// restore comes back without a plan, also one that is faster than the worker.
func TestPGPausePeriodEndsFirst(t *testing.T) {
	for _, workerFirst := range []bool{true, false} {
		f := newPauseFlow(t)
		id := f.delete()
		f.ends(time.Now().Add(-time.Minute))
		if plans := f.plans(); len(plans) != 0 {
			t.Fatalf("plans whose period is over: %+v", plans)
		}
		if workerFirst {
			f.mustPass()
			f.expect("the period is over", "done", domain.BillingCancelled, false)
		}
		f.restore(id)
		f.mustPass()
		f.expect("restored too late", "done", domain.BillingCancelled, false)
		if f.changes("activate") != 0 || len(f.mails()) != 0 || f.stored(f.sub).EndedAt == nil {
			t.Fatal("something went on after the period")
		}
	}
}

// Deleted for good, the payments are cancelled before the content goes.
func TestPGPauseDeletedForGood(t *testing.T) {
	f := newPauseFlow(t)
	id := f.delete()
	f.exec(`UPDATE deletions SET deleted_at=now()-interval '4 months' WHERE id=$1`, id)
	if err := f.ids.DeleteForGood(f.ctx, f.owner.ID, id, f.name); err != nil {
		t.Fatal(err)
	}
	f.expect("decided", "cancelling", domain.BillingSuspended, false)
	// From just before this one: other tests' repositories may wait too.
	next := func() bool {
		t.Helper()
		var n int
		if err := f.db.QueryRow(f.ctx, `SELECT count(*) FROM cxt_next_final_repository($2) WHERE id=$1`, f.repo.ID, f.repo.ID[:len(f.repo.ID)-1]).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	if next() {
		t.Fatal("the content goes before the payments are cancelled")
	}
	f.fake.LoseAnswers = map[string]bool{"cancel": true}
	if err := f.pass(); err == nil {
		t.Fatal("a lost answer is no error")
	}
	f.fake.LoseAnswers = nil
	f.mustPass()
	f.expect("cancelled", "done", domain.BillingCancelled, false)
	if !next() || len(f.mails()) != 0 {
		t.Fatal("the content does not go after the payments are cancelled")
	}
}

// PayPal does what it is asked and its answer is lost, or the process stops,
// at each step.
func TestPGPauseLostAnswersAndStops(t *testing.T) {
	f := newPauseFlow(t)
	// The suspension's answer is lost: nothing is deleted, and it goes on.
	f.fake.LoseAnswers = map[string]bool{"suspend": true, "activate": true}
	if status, out := f.deleteSpace("/api/v1/repositories/"+f.repo.ID, f.token, f.name); status != http.StatusBadGateway {
		t.Fatalf("a lost suspension: %d %v", status, out)
	}
	f.fake.LoseAnswers = nil
	f.mustPass()
	f.expect("after a lost suspension", "done", domain.BillingActive, true)
	// The process stops after the suspension, before the deletion: the
	// worker waits for the commit, then lets it go on.
	if paused, err := f.billing.PauseForDeletion(f.ctx, f.sub, domain.BillingPause{DeletionID: domain.NewID("del_"), Kind: domain.SpaceRepository, Name: f.name}); err != nil || !paused {
		t.Fatal(paused, err)
	}
	if err := f.billing.ProcessPauses(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.expect("before the commit", "suspending", domain.BillingSuspended, true)
	// Another deletion meanwhile is asked to wait.
	if status, out := f.deleteSpace("/api/v1/repositories/"+f.repo.ID, f.token, f.name); status != http.StatusConflict || !strings.Contains(errorMessage(out), "try again") {
		t.Fatalf("a second deletion: %d %v", status, out)
	}
	f.mustPass()
	f.expect("a stopped deletion", "done", domain.BillingActive, true)
	if len(f.mails()) != 0 {
		t.Fatal("a buyer was told about a deletion that did not happen")
	}
	// Restored, and PayPal is down: the plan entitles, and it goes on later
	// without a second activation.
	f.restore(f.delete())
	f.fake.Down = true
	if err := f.pass(); err == nil {
		t.Fatal("PayPal down is no error")
	}
	f.fake.Down = false
	f.expect("PayPal down", "activating", domain.BillingSuspended, true)
	before := f.changes("activate")
	f.fake.LoseAnswers = map[string]bool{"activate": true}
	if err := f.pass(); err == nil {
		t.Fatal("a lost activation is no error")
	}
	f.fake.LoseAnswers = nil
	f.mustPass()
	f.expect("a lost activation", "done", domain.BillingActive, true)
	if f.changes("activate") != before+1 || len(f.mails()) != 1 {
		t.Fatalf("activated %d times, %d e-mails", f.changes("activate")-before, len(f.mail.sent))
	}
}

// PayPal does not answer until the period is over: the plan is kept for 72
// hours. What PayPal says then decides: payments that go on do, and suspended
// ones are never activated any more.
func TestPGPauseSilentPayPalAfterThePeriod(t *testing.T) {
	begin := func(lost bool) *pauseFlow {
		f := newPauseFlow(t)
		f.restore(f.delete())
		if lost {
			f.fake.LoseAnswers = map[string]bool{"activate": true}
			if err := f.pass(); err == nil {
				t.Fatal("a lost activation is no error")
			}
			f.fake.LoseAnswers = nil
		}
		return f
	}
	silent := func(f *pauseFlow, ends time.Time) {
		f.ends(ends)
		f.fake.Down = true
		_ = f.pass()
		f.fake.Down = false
	}
	f := begin(true)
	silent(f, time.Now().Add(-71*time.Hour))
	f.expect("71 hours after, activated", "activating", domain.BillingActive, true)
	f.mustPass()
	f.expect("it was activated in time", "done", domain.BillingActive, true)
	f = begin(false)
	silent(f, time.Now().Add(-71*time.Hour))
	f.expect("71 hours after", "activating", domain.BillingSuspended, true)
	f.mustPass()
	f.expect("too late to activate", "done", domain.BillingCancelled, false)
	f = begin(false)
	silent(f, time.Now().Add(-73*time.Hour))
	f.expect("73 hours after", "cancelling", domain.BillingSuspended, false)
	f.mustPass()
	f.expect("PayPal is back", "done", domain.BillingCancelled, false)
	if f.changes("activate") != 0 {
		t.Fatal("activated after it was given up")
	}
}

// With the next payment less than an hour away the payments do not go on any
// more: the plan stays for the rest of the period.
func TestPGPauseNextPaymentIsNear(t *testing.T) {
	f := newPauseFlow(t)
	id := f.delete()
	f.ends(time.Now().Add(50 * time.Minute))
	if plans := f.plans(); len(plans) != 1 || plans[0].Renews {
		t.Fatalf("the plans: %+v", plans)
	}
	f.restore(id)
	f.mustPass()
	f.expect("restored in the last hour", "done", domain.BillingCancelled, true)
	// Restored before, and the worker comes too late.
	f = newPauseFlow(t)
	f.restore(f.delete())
	f.ends(time.Now().Add(50 * time.Minute))
	f.mustPass()
	f.expect("the worker in the last hour", "done", domain.BillingCancelled, true)
	if mails := f.mails(); f.changes("activate") != 0 || len(mails) != 1 || !strings.Contains(mails[0], "is not renewed") || strings.Contains(mails[0], noAccess) {
		t.Fatalf("activated %d times, e-mails %v", f.changes("activate"), mails)
	}
	// A deletion that failed ends no plan, also when the payment fell due
	// meanwhile: PayPal skips it and gives the next regular date.
	f = newPauseFlow(t)
	due := time.Now().Add(-26 * time.Hour).UTC().Truncate(time.Second)
	f.fake.SetNextBilling(f.sub, due)
	if paused, err := f.billing.PauseForDeletion(f.ctx, f.sub, domain.BillingPause{DeletionID: domain.NewID("del_"), Kind: domain.SpaceRepository, Name: f.name}); err != nil || !paused {
		t.Fatal(paused, err)
	}
	f.mustPass()
	f.expect("not deleted after all", "done", domain.BillingActive, true)
	if next := f.stored(f.sub).CurrentPeriodEnd; next == nil || !next.Equal(due.AddDate(0, 1, 0)) {
		t.Fatalf("the next payment is on %v, want a month after %v", next, due)
	}
}

// PayPal would charge before the period ends: suspended again, the plan
// stays, and the operator decides; without an answer it is cancelled when
// the period is over.
func TestPGPauseEarlyPaymentWaitsForTheOperator(t *testing.T) {
	early := time.Now().Add(48 * time.Hour)
	begin := func() (*pauseFlow, string) {
		f := newPauseFlow(t)
		f.fake.ActivatedNextBilling = &early
		f.restore(f.delete())
		f.mustPass()
		f.expect("an early payment", "attention", domain.BillingSuspended, true)
		var id string
		if err := f.db.QueryRow(f.ctx, `SELECT id FROM billing_pauses WHERE subscription_id=$1 AND state='attention'`, f.sub).Scan(&id); err != nil {
			t.Fatal(err)
		}
		f.mustPass()
		f.expect("still waiting", "attention", domain.BillingSuspended, true)
		if !f.stored(f.sub).CurrentPeriodEnd.Equal(f.until) {
			t.Fatal("the period paid for changed")
		}
		return f, id
	}
	f, id := begin()
	if _, err := app.DecideBillingPause(f.ctx, f.st, id, true, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	f.mustPass()
	f.expect("activate again", "done", domain.BillingActive, true)
	if _, err := app.DecideBillingPause(f.ctx, f.st, id, true, time.Now().UTC()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("decided twice: ", err)
	}
	f, id = begin()
	if _, err := app.DecideBillingPause(f.ctx, f.st, id, false, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	f.expect("cancel", "cancelling", domain.BillingSuspended, true)
	f.mustPass()
	f.expect("cancelled", "done", domain.BillingCancelled, true)
	f, id = begin()
	f.ends(time.Now().Add(50 * time.Minute))
	if _, err := app.DecideBillingPause(f.ctx, f.st, id, true, time.Now().UTC()); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("activated with the next payment due: ", err)
	}
	f.ends(time.Now().Add(-time.Minute))
	f.mustPass()
	f.expect("no answer", "done", domain.BillingCancelled, false)
}

// What the buyer and PayPal do meanwhile.
func TestPGPauseChangesAtPayPalMeanwhile(t *testing.T) {
	// Cancelled by the buyer while it is deleted: until the period ends,
	// without renewal.
	f := newPauseFlow(t)
	id := f.delete()
	f.fake.SetStatus(f.sub, domain.BillingCancelled)
	f.event("CANCELLED")
	f.expect("cancelled while deleted", "paused", domain.BillingCancelled, false)
	if plans := f.plans(); len(plans) != 1 || plans[0].Renews {
		t.Fatalf("a cancelled plan: %+v", plans)
	}
	f.restore(id)
	f.mustPass()
	f.expect("restored", "done", domain.BillingCancelled, true)
	if f.changes("activate") != 0 {
		t.Fatal("a cancelled subscription was activated")
	}
	// And after the restore, before the worker.
	f = newPauseFlow(t)
	f.restore(f.delete())
	f.fake.SetStatus(f.sub, domain.BillingCancelled)
	f.event("CANCELLED")
	f.mustPass()
	f.expect("cancelled after the restore", "done", domain.BillingCancelled, true)
	// Active at PayPal while it is deleted: suspended again, not cancelled.
	f = newPauseFlow(t)
	id = f.delete()
	f.fake.SetStatus(f.sub, domain.BillingActive)
	f.event("ACTIVATED")
	if err := f.billing.ProcessPauses(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.expect("active while deleted", "paused", domain.BillingSuspended, false)
	f.restore(id)
	f.mustPass()
	f.expect("restored after that", "done", domain.BillingActive, true)
	// Suspended by PayPal before: a restore does not activate it, and the
	// end of the period cancels it.
	f = newPauseFlow(t)
	f.fake.SetStatus(f.sub, domain.BillingSuspended)
	f.event("SUSPENDED")
	id = f.delete()
	if plans := f.plans(); len(plans) != 0 {
		t.Fatalf("a plan that gave nothing: %+v", plans)
	}
	f.restore(id)
	f.mustPass()
	f.expect("suspended before", "done", domain.BillingSuspended, false)
	if stored := f.stored(f.sub); stored.EndedAt != nil || stored.Status != domain.BillingSuspended {
		t.Fatalf("not as before the deletion: %+v", stored)
	}
	f.delete()
	f.ends(time.Now().Add(-time.Minute))
	f.mustPass()
	f.expect("suspended before, period over", "done", domain.BillingCancelled, false)
}

// Who pays for what was deleted sees its plan on the billing page and cancels
// it there: nobody manages it any more, and PayPal's own page offers no
// cancellation of a suspended subscription. Nobody else can.
func TestPGPauseBuyerCancelsWhileDeleted(t *testing.T) {
	f := newPauseFlow(t)
	subject := repositoryOf(f.repo.ID)
	_, stranger := f.login("stranger")
	paused := func(token string) []domain.BillingPausedPlan {
		t.Helper()
		out := f.overview(token)
		if out.Paused == nil {
			t.Fatal("no list of paused plans")
		}
		if _, managed := space(out, subject); managed && len(out.Paused) > 0 {
			t.Fatal("what is deleted is still managed")
		}
		return out.Paused
	}
	cancel := func(token string) (int, map[string]any) {
		t.Helper()
		return f.call(http.MethodPost, "/api/v1/billing/cancel", token, map[string]any{"subject": subject}, nil)
	}
	if plans := paused(f.token); len(plans) != 0 {
		t.Fatalf("nothing is deleted yet: %+v", plans)
	}
	id := f.delete()
	plans := paused(f.token)
	if len(plans) != 1 || plans[0].Subject != subject || plans[0].Kind != domain.SpaceRepository || plans[0].Name != f.name || plans[0].Tier != domain.BillingTierBasic ||
		plans[0].Interval != domain.BillingMonthly || plans[0].Quantity != 1 || plans[0].Until == nil || !plans[0].Until.Equal(f.until) || !plans[0].Renews {
		t.Fatalf("the buyer's paused plans: %+v", plans)
	}
	if plans := paused(stranger); len(plans) != 0 {
		t.Fatalf("a stranger sees %+v", plans)
	}
	if status, out := cancel(stranger); status != http.StatusForbidden || f.changes("cancel") != 0 {
		t.Fatalf("a stranger's cancellation: %d %v", status, out)
	}
	// PayPal does not answer: nothing changes, and it can be tried again.
	f.fake.Down = true
	if status, out := cancel(f.token); status != http.StatusBadGateway {
		t.Fatalf("a cancellation without PayPal: %d %v", status, out)
	}
	f.fake.Down = false
	f.expect("PayPal was down", "paused", domain.BillingSuspended, false)
	for _, when := range []string{"cancelled", "cancelled again"} {
		if status, out := cancel(f.token); status != http.StatusOK {
			t.Fatalf("%s: %d %v", when, status, out)
		}
		f.expect(when, "paused", domain.BillingCancelled, false)
		if plans := paused(f.token); len(plans) != 1 || plans[0].Renews || !plans[0].Until.Equal(f.until) {
			t.Fatalf("%s: %+v", when, plans)
		}
	}
	// PayPal's own message about it changes nothing any more.
	f.event("CANCELLED")
	if plans := f.plans(); len(plans) != 1 || plans[0].Renews {
		t.Fatalf("what a restore brings back: %+v", plans)
	}
	f.restore(id)
	f.mustPass()
	f.expect("restored", "done", domain.BillingCancelled, true)
	if f.changes("activate") != 0 || len(paused(f.token)) != 0 {
		t.Fatal("something of the pause is left")
	}
	// Suspended by PayPal before the deletion: a restore brings no plan back,
	// and it can be cancelled all the same.
	f = newPauseFlow(t)
	subject = repositoryOf(f.repo.ID)
	f.fake.SetStatus(f.sub, domain.BillingSuspended)
	f.event("SUSPENDED")
	id = f.delete()
	if plans := paused(f.token); len(plans) != 1 || plans[0].Renews || !plans[0].SuspendedBefore {
		t.Fatalf("suspended before the deletion: %+v", plans)
	}
	if status, out := cancel(f.token); status != http.StatusOK {
		t.Fatalf("suspended before the deletion: %d %v", status, out)
	}
	f.expect("suspended before, cancelled", "paused", domain.BillingCancelled, false)
	if plans := paused(f.token); len(plans) != 1 || plans[0].Renews || plans[0].SuspendedBefore {
		t.Fatalf("suspended before, cancelled: %+v", plans)
	}
	f.restore(id)
	f.mustPass()
	f.expect("suspended before, cancelled and restored", "done", domain.BillingCancelled, true)
	// The period is over: there is nothing to cancel, and nothing is shown.
	f = newPauseFlow(t)
	subject = repositoryOf(f.repo.ID)
	f.delete()
	f.ends(time.Now().Add(50 * time.Minute))
	if plans := paused(f.token); len(plans) != 1 || plans[0].Renews {
		t.Fatalf("in the last hour: %+v", plans)
	}
	f.ends(time.Now().Add(-time.Minute))
	if plans := paused(f.token); len(plans) != 0 {
		t.Fatalf("after the period: %+v", plans)
	}
}

// Who bought the plan of an organization cancels it, not the owner who
// deleted it; what is deleted for good is not on the page any more.
func TestPGPauseOnlyTheBuyerCancels(t *testing.T) {
	f := newPauseFlow(t)
	org, subject := f.organization(f.owner, "Bought Org")
	buyer, buyerToken := f.login("payer")
	if err := f.ids.UpdateOrganizationMember(f.ctx, f.owner.ID, org.ID, buyer.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	f.sub = f.subscribe(buyerToken, subject, "pro", "monthly", 0)
	if err := f.ids.DeleteOrganization(f.ctx, f.owner.ID, org.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	if mine, theirs := f.overview(f.token).Paused, f.overview(buyerToken).Paused; len(mine) != 0 || len(theirs) != 1 || theirs[0].Kind != domain.SpaceOrganization || theirs[0].Name != org.Slug || theirs[0].Quantity != 2 {
		t.Fatalf("the owner's %+v, the buyer's %+v", mine, theirs)
	}
	body := map[string]any{"subject": subject}
	if status, out := f.call(http.MethodPost, "/api/v1/billing/cancel", f.token, body, nil); status != http.StatusForbidden {
		t.Fatalf("the owner who does not pay: %d %v", status, out)
	}
	if status, out := f.call(http.MethodPost, "/api/v1/billing/cancel", buyerToken, body, nil); status != http.StatusOK {
		t.Fatalf("the buyer: %d %v", status, out)
	}
	f.expect("cancelled by the buyer", "paused", domain.BillingCancelled, false)
	f.exec(`UPDATE billing_pauses SET state='cancelling' WHERE subscription_id=$1`, f.sub)
	if plans := f.overview(buyerToken).Paused; len(plans) != 0 {
		t.Fatalf("deleted for good: %+v", plans)
	}
}

// A payment PayPal reports of what is deleted is told to the operator, also
// when the subscription was cancelled since: one that was due when it was
// deleted, and that PayPal took a moment later.
func TestPGPausePaymentWhileDeleted(t *testing.T) {
	f := newPauseFlow(t)
	pay := func() string {
		t.Helper()
		var logged bytes.Buffer
		log.SetOutput(&logged)
		defer log.SetOutput(os.Stderr)
		if status, out := f.webhook(paypaltest.Event(domain.NewID("WH-"), "PAYMENT.SALE.COMPLETED", f.sub, true)); status != http.StatusOK {
			t.Fatalf("webhook: %d %v", status, out)
		}
		return logged.String()
	}
	if logged := pay(); strings.Contains(logged, "reported a payment") {
		t.Fatal("a payment that is due: ", logged)
	}
	f.delete()
	if logged := pay(); !strings.Contains(logged, "operator alert: PayPal reported a payment of subscription "+f.sub) {
		t.Fatal("a payment while it is deleted: ", logged)
	}
	f.expect("after the payment", "paused", domain.BillingSuspended, false)
	f.ends(time.Now().Add(-time.Minute))
	f.mustPass()
	f.expect("the period is over", "done", domain.BillingCancelled, false)
	if logged := pay(); !strings.Contains(logged, "which ended here on ") {
		t.Fatal("a payment after the cancellation: ", logged)
	}
	// While the deletion still stops the payments, before it is committed.
	f = newPauseFlow(t)
	if paused, err := f.billing.PauseForDeletion(f.ctx, f.sub, domain.BillingPause{DeletionID: domain.NewID("del_"), Kind: domain.SpaceRepository, Name: f.name}); err != nil || !paused {
		t.Fatal(paused, err)
	}
	if logged := pay(); !strings.Contains(logged, "operator alert: PayPal reported a payment of subscription "+f.sub+" while what it pays for was being deleted") {
		t.Fatal("a payment during the deletion: ", logged)
	}
}

// Deleted again before the payments went on, it is paused as before.
func TestPGPauseDeletedAgainAtOnce(t *testing.T) {
	f := newPauseFlow(t)
	f.restore(f.delete())
	id := f.delete()
	f.expect("deleted again", "paused", domain.BillingSuspended, false)
	if plans := f.plans(); len(plans) != 1 || !plans[0].Renews || !plans[0].Until.Equal(f.until) {
		t.Fatalf("the plans: %+v", plans)
	}
	f.restore(id)
	f.mustPass()
	f.expect("restored again", "done", domain.BillingActive, true)
	if len(f.mails()) != 1 {
		t.Fatalf("e-mails: %d", len(f.mail.sent))
	}
}

// The account that pays does not come back: the plan stays until the period
// ends, nothing more is charged, and the buyer is told.
func TestPGPauseBuyerWithoutAccess(t *testing.T) {
	f := newPauseFlow(t)
	org, subject := f.organization(f.owner, "Paused Org")
	buyer, buyerToken := f.login("payer")
	if err := f.ids.UpdateOrganizationMember(f.ctx, f.owner.ID, org.ID, buyer.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	f.sub = f.subscribe(buyerToken, subject, "pro", "monthly", 0)
	remove := func() string {
		t.Helper()
		if err := f.ids.DeleteOrganization(f.ctx, f.owner.ID, org.ID, org.Slug); err != nil {
			t.Fatal(err)
		}
		plans := f.plans()
		if len(plans) != 1 || !plans[0].Renews || plans[0].RenewsWith != buyer.ID || plans[0].Tier != domain.BillingTierPro || plans[0].Name != org.Slug {
			t.Fatalf("the plans: %+v", plans)
		}
		return f.deletion()
	}
	// With the buyer, everything goes on.
	f.restore(remove())
	f.mustPass()
	f.expect("the buyer is back", "done", domain.BillingActive, true)
	// Without, it does not.
	if _, err := f.ids.RestoreDeletion(f.ctx, f.owner.ID, remove(), nil, []string{buyer.ID}); err != nil {
		t.Fatal(err)
	}
	f.expect("the buyer is left out", "cancelling", domain.BillingSuspended, true)
	f.mustPass()
	f.expect("not renewed", "done", domain.BillingCancelled, true)
	mails := f.mails()
	if len(mails) != 2 || !strings.Contains(mails[1], "is not renewed") || !strings.Contains(mails[1], noAccess) {
		t.Fatalf("the buyer's e-mails: %v", mails)
	}
}

// lostReads fails the reads of roles while it is told to.
type lostReads struct {
	*store.PostgresStore
	lost bool
}

var errLostRead = errors.New("the database went away")

func (s *lostReads) RepositoryOrganizationAccess(ctx context.Context, id, actor string) (domain.OrganizationRepositoryAccess, error) {
	if s.lost {
		return domain.OrganizationRepositoryAccess{}, errLostRead
	}
	return s.PostgresStore.RepositoryOrganizationAccess(ctx, id, actor)
}

func (s *lostReads) GetOrganizationMembership(ctx context.Context, organization, account string) (domain.OrganizationMembership, error) {
	if s.lost {
		return domain.OrganizationMembership{}, errLostRead
	}
	return s.PostgresStore.GetOrganizationMembership(ctx, organization, account)
}

// Whether the buyer still has access is never guessed: when it cannot be
// read, nothing is restored and nothing is cancelled.
func TestPGPauseAccessCannotBeRead(t *testing.T) {
	f := newPauseFlow(t)
	reads := &lostReads{PostgresStore: f.st}
	ids := app.NewIdentityService(nil, reads)
	ids.SetSpaceDeletionBilling(f.billing)
	check := func(id string) {
		t.Helper()
		reads.lost = true
		if _, err := ids.RestoreDeletion(f.ctx, f.owner.ID, id, nil, nil); !errors.Is(err, errLostRead) {
			t.Fatal("a restore without knowing: ", err)
		}
		reads.lost = false
		f.expect("the failed restore", "paused", domain.BillingSuspended, false)
		if f.deletion() != id {
			t.Fatal("restored all the same")
		}
		if _, err := ids.RestoreDeletion(f.ctx, f.owner.ID, id, nil, nil); err != nil {
			t.Fatal(err)
		}
		f.mustPass()
		f.expect("restored", "done", domain.BillingActive, true)
		if f.changes("cancel") != 0 {
			t.Fatal("cancelled")
		}
	}
	check(f.delete())
	org, subject := f.organization(f.owner, "Unread Org")
	f.sub = f.subscribe(f.token, subject, "pro", "monthly", 0)
	if err := f.ids.DeleteOrganization(f.ctx, f.owner.ID, org.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	check(f.deletion())
}

// Any role is access, also one through the space above, and also a smaller
// one than before. An account that was removed before the deletion has none.
func TestPGPauseBuyerAccessCriterion(t *testing.T) {
	f := newPauseFlow(t)
	org, _ := f.organization(f.owner, "Criterion Org")
	buyer, buyerToken := f.login("payer")
	if err := f.ids.UpdateOrganizationMember(f.ctx, f.owner.ID, org.ID, buyer.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	repo, err := f.ids.CreateOrganizationRepository(f.ctx, f.owner, org.ID, "criterion")
	if err != nil {
		t.Fatal(err)
	}
	f.repo, f.name = repo, org.Slug+"/criterion"
	f.sub = f.subscribe(buyerToken, repositoryOf(repo.ID), "basic", "monthly", 0)
	if err := f.ids.UpdateOrganizationMember(f.ctx, f.owner.ID, org.ID, buyer.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	base := func(role string) {
		t.Helper()
		f.exec(`UPDATE organization_policies SET default_repository_role=$2 WHERE organization_id=$1`, org.ID, role)
	}
	check := func(when string, renews bool, with string) string {
		t.Helper()
		id := f.delete()
		if plans := f.plans(); len(plans) != 1 || plans[0].Renews != renews || plans[0].PayerGone == renews || plans[0].RenewsWith != with {
			t.Fatalf("%s: %+v", when, plans)
		}
		return id
	}
	// Demoted to a member, whom the organization gives a role in every
	// repository: leaving them out changes nothing about that.
	base("viewer")
	if _, err := f.ids.RestoreDeletion(f.ctx, f.owner.ID, check("a member", true, ""), nil, []string{buyer.ID}); err != nil {
		t.Fatal(err)
	}
	f.mustPass()
	f.expect("a member", "done", domain.BillingActive, true)
	// The organization stops giving one while the repository is deleted.
	id := check("a member again", true, "")
	base("")
	if plans := f.plans(); len(plans) != 1 || plans[0].Renews {
		t.Fatalf("a member without a role: %+v", plans)
	}
	f.restore(id)
	f.mustPass()
	f.expect("a member without a role", "done", domain.BillingCancelled, true)
	if mails := f.mails(); len(mails) != 2 || !strings.Contains(mails[1], noAccess) {
		t.Fatalf("the buyer's e-mails: %v", mails)
	}
	// Removed before the deletion.
	f.exec(`UPDATE organization_policies SET default_repository_role='viewer' WHERE organization_id=$1`, org.ID)
	other, err := f.ids.CreateOrganizationRepository(f.ctx, f.owner, org.ID, "left")
	if err != nil {
		t.Fatal(err)
	}
	f.repo, f.name = other, org.Slug+"/left"
	f.sub = f.subscribe(f.token, repositoryOf(other.ID), "basic", "monthly", 0)
	f.exec(`UPDATE billing_subscriptions SET created_by=$2 WHERE subscription_id=$1`, f.sub, buyer.ID)
	f.exec(`DELETE FROM organization_memberships WHERE organization_id=$1 AND user_id=$2`, org.ID, buyer.ID)
	f.restore(check("removed before", false, ""))
	f.mustPass()
	f.expect("removed before", "done", domain.BillingCancelled, true)
}

// A grant of the operator comes back until its own end, and one that ended
// meanwhile does not.
func TestPGPauseOperatorGrant(t *testing.T) {
	f := newPauseFlow(t)
	for _, over := range []bool{false, true} {
		org, subject := f.organization(f.owner, "Granted Org")
		until := time.Now().UTC().AddDate(0, 2, 0)
		grant, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: subject, Actor: "test-operator", Until: &until}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if err := f.ids.DeleteOrganization(f.ctx, f.owner.ID, org.ID, org.Slug); err != nil {
			t.Fatal(err)
		}
		f.sub = grant.SubscriptionID
		if plans := f.plans(); len(plans) != 1 || plans[0].Renews || plans[0].Until == nil {
			t.Fatalf("a grant: %+v", plans)
		}
		if over {
			f.ends(time.Now().Add(-time.Minute))
		}
		f.restore(f.deletion())
		f.mustPass()
		stored, err := f.st.GetBillingSubscription(f.ctx, domain.BillingProviderOperator, grant.SubscriptionID)
		if err != nil || stored.Entitles(time.Now()) == over || !over && (stored.Status != domain.BillingActive || stored.EndedAt != nil) {
			t.Fatalf("the grant (over %t): %+v %v", over, stored, err)
		}
	}
}

// A plan above covers it when it comes back: a repository's Basic is not
// renewed and stays until its period ends, and an organization's Pro ends at
// once with its refund, as without a deletion.
func TestPGPauseCoveredAfterTheRestore(t *testing.T) {
	f := newPauseFlow(t)
	org, space := f.organization(f.owner, "Covering Org")
	repo, err := f.ids.CreateOrganizationRepository(f.ctx, f.owner, org.ID, "covered")
	if err != nil {
		t.Fatal(err)
	}
	f.sub, f.repo, f.name = f.subscribe(f.token, repositoryOf(repo.ID), "basic", "monthly", 0), repo, org.Slug+"/covered"
	id := f.delete()
	pro := f.subscribe(f.token, space, "pro", "monthly", 0)
	f.restore(id)
	if err := f.billing.StopCoveredRenewals(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.expect("covered by Pro", "done", domain.BillingCancelled, true)
	f.mustPass()
	if f.changes("activate") != 0 || len(f.mails()) != 0 {
		t.Fatal("a covered plan was activated")
	}
	// The organization is in an enterprise that buys Enterprise while the
	// organization is deleted.
	enterprise, err := f.ids.CreateEnterprise(f.ctx, f.owner, "Covering", "covering-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ids.LinkEnterpriseOrganization(f.ctx, f.owner.ID, enterprise.ID, org.ID, true); err != nil {
		t.Fatal(err)
	}
	f.sub = pro
	if err := f.ids.DeleteOrganization(f.ctx, f.owner.ID, org.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	f.expect("deleted", "paused", domain.BillingSuspended, false)
	f.subscribe(f.token, enterpriseOf(enterprise.ID), "enterprise", "monthly", 1)
	f.expect("the enterprise's plan began", "paused", domain.BillingSuspended, false)
	f.restore(f.deletion())
	if err := f.billing.EndCoveredPlans(f.ctx, nil); err != nil {
		t.Fatal(err)
	}
	f.mustPass()
	f.expect("covered by Enterprise", "done", domain.BillingCancelled, false)
	var refund string
	if err := f.db.QueryRow(f.ctx, `SELECT state FROM billing_coverage_refunds WHERE subscription_id=$1`, pro).Scan(&refund); err != nil || refund != "pending" {
		t.Fatal("the refund: ", refund, err)
	}
	if f.changes("activate") != 0 || len(f.mails()) != 0 {
		t.Fatal("a covered plan was activated")
	}
}

// An enterprise takes the plans of everything in it with it, and brings them
// back. While the worker has one of them, a restore is asked to wait.
func TestPGPauseEveryPlanOfAnEnterprise(t *testing.T) {
	f := newPauseFlow(t)
	enterprise, err := f.ids.CreateEnterprise(f.ctx, f.owner, "Paused Group", "paused-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	var subs []string
	for _, slug := range []string{"one", "two"} {
		org, _ := f.organization(f.owner, "In Group")
		if err := f.ids.LinkEnterpriseOrganization(f.ctx, f.owner.ID, enterprise.ID, org.ID, true); err != nil {
			t.Fatal(err)
		}
		repo, err := f.ids.CreateOrganizationRepository(f.ctx, f.owner, org.ID, slug)
		if err != nil {
			t.Fatal(err)
		}
		subs = append(subs, f.subscribe(f.token, repositoryOf(repo.ID), "basic", "monthly", 0))
	}
	if err := f.ids.DeleteEnterprise(f.ctx, f.owner.ID, enterprise.ID, enterprise.Slug); err != nil {
		t.Fatal(err)
	}
	for _, f.sub = range subs {
		f.expect("deleted", "paused", domain.BillingSuspended, false)
	}
	if plans := f.plans(); len(plans) != 2 {
		t.Fatalf("the plans: %+v", plans)
	}
	id := f.deletion()
	f.exec(`UPDATE billing_pauses SET leased_until=now()+interval '1 minute' WHERE subscription_id=$1`, subs[1])
	if _, err := f.ids.RestoreDeletion(f.ctx, f.owner.ID, id, nil, nil); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("a restore while the worker has a plan: ", err)
	}
	for _, f.sub = range subs {
		f.expect("the refused restore", "paused", domain.BillingSuspended, false)
	}
	f.exec(`UPDATE billing_pauses SET leased_until=NULL WHERE subscription_id=$1`, subs[1])
	f.restore(id)
	f.mustPass()
	for _, f.sub = range subs {
		f.expect("restored", "done", domain.BillingActive, true)
	}
}

// The owners' e-mail about a deletion names the plan, and the hour until when a
// restore lets it go on, only when one can. Of plans of what is in it, it says only that there
// are any, on the same condition.
func TestPGPauseOwnersEmail(t *testing.T) {
	f := newPauseFlow(t)
	told := func(id string) string {
		t.Helper()
		var text string
		if err := f.db.QueryRow(f.ctx, `SELECT message->>'text' FROM deletion_emails WHERE deletion_id=$1 AND kind='deleted' AND recipient_id=$2`, id, f.owner.ID).Scan(&text); err != nil {
			t.Fatal(err)
		}
		return text
	}
	id := f.delete()
	if text, until := told(id), f.until.UTC().Format("January 2, 2006, 3:04 PM UTC"); !strings.Contains(text, "Its Basic plan is paused") || !strings.Contains(text, "before "+until+", the plan goes on") || !strings.Contains(text, "Paid until: "+until+"\n") {
		t.Fatalf("a plan that can go on: %s", text)
	}
	f.restore(id)
	f.mustPass()
	// Cancelled before, it does not renew.
	if status, out := f.call("POST", "/api/v1/billing/cancel", f.token, map[string]any{"subject": repositoryOf(f.repo.ID)}, nil); status != http.StatusOK {
		t.Fatalf("cancel: %d %v", status, out)
	}
	if text := told(f.delete()); strings.Contains(text, " plan ") {
		t.Fatalf("a cancelled plan: %s", text)
	}
	// Something in it has a plan.
	const inner = " in it has a paid plan of its own"
	for _, c := range []struct {
		name          string
		own           bool // the organization has one too
		cancelled     bool // before the deletion
		says, without []string
	}{
		{"one in it", false, false, []string{"At least one repository" + inner, "while the organization is deleted"}, []string{"Its ", "Paid until", "/paid"}},
		{"one of its own and one in it", true, false, []string{"Its Pro plan is paused", "Paid until: ", "At least one repository" + inner}, []string{"/paid"}},
		{"one in it that cannot go on any more", false, true, nil, []string{" plan "}},
	} {
		f = newPauseFlow(t)
		org, space := f.organization(f.owner, "Holds A Plan")
		repo, err := f.ids.CreateOrganizationRepository(f.ctx, f.owner, org.ID, "paid")
		if err != nil {
			t.Fatal(err)
		}
		f.sub = f.subscribe(f.token, repositoryOf(repo.ID), "basic", "monthly", 0)
		if c.cancelled {
			if status, out := f.call("POST", "/api/v1/billing/cancel", f.token, map[string]any{"subject": repositoryOf(repo.ID)}, nil); status != http.StatusOK {
				t.Fatalf("cancel: %d %v", status, out)
			}
		}
		if c.own {
			f.subscribe(f.token, space, "pro", "monthly", 0)
		}
		if err := f.ids.DeleteOrganization(f.ctx, f.owner.ID, org.ID, org.Slug); err != nil {
			t.Fatal(err)
		}
		if state := f.state(); state != "paused" {
			t.Fatalf("%s: the plan in it is %s", c.name, state)
		}
		text := told(f.deletion())
		for _, want := range c.says {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q: %s", c.name, want, text)
			}
		}
		for _, not := range c.without {
			if strings.Contains(text, not) {
				t.Errorf("%s has %q: %s", c.name, not, text)
			}
		}
	}
	// An organization and a repository in an enterprise.
	f = newPauseFlow(t)
	enterprise, err := f.ids.CreateEnterprise(f.ctx, f.owner, "Holds Plans", "holds-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	for _, own := range []bool{true, false} {
		org, space := f.organization(f.owner, "In It")
		if !own {
			repo, err := f.ids.CreateOrganizationRepository(f.ctx, f.owner, org.ID, "paid")
			if err != nil {
				t.Fatal(err)
			}
			f.subscribe(f.token, repositoryOf(repo.ID), "basic", "monthly", 0)
		} else {
			f.subscribe(f.token, space, "pro", "monthly", 0)
		}
		if err := f.ids.LinkEnterpriseOrganization(f.ctx, f.owner.ID, enterprise.ID, org.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.ids.DeleteEnterprise(f.ctx, f.owner.ID, enterprise.ID, enterprise.Slug); err != nil {
		t.Fatal(err)
	}
	if text := told(f.deletion()); !strings.Contains(text, "At least one organization or repository"+inner) || strings.Contains(text, "Its ") {
		t.Fatalf("plans in an enterprise: %s", text)
	}
}
