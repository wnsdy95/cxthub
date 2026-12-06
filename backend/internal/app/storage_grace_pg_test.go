//go:build postgres

package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// graceOf reads an account's grace: how much more than its limit it may hold,
// and until when.
func (f repositoryStorage) graceOf(table, key, id string) (int64, *time.Time) {
	f.t.Helper()
	var bytes int64
	var until *time.Time
	if err := f.db.QueryRow(systemTestContext(), `SELECT grace_bytes, grace_until FROM `+table+` WHERE `+key+`=$1`, id).Scan(&bytes, &until); err != nil {
		f.t.Fatal(err)
	}
	return bytes, until
}

func aboutAWeek(t *testing.T, until *time.Time) {
	t.Helper()
	if until == nil {
		t.Fatal("no grace")
	}
	if left := time.Until(*until); left < (domain.StorageGraceDays*24-1)*time.Hour || left > (domain.StorageGraceDays*24+1)*time.Hour {
		t.Fatalf("the grace ends in %s, want %d days", left, domain.StorageGraceDays)
	}
}

// Billing's first limit on a repository that holds more than it may hold up
// to 10 times the limit for 7 days instead of being refused at once; the
// repository's owners see it in its storage. Past 10 times it, uploads are
// refused. A running grace is kept, at 10 times the new limit, when the plan
// changes while the repository is still past it. A lower plan later gives no
// new grace.
func TestPGRepositoryPastItsFirstLimitHasAGrace(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	owner, _ := billingStoreUser(t, f.ids, "grace-first")
	x, err := f.ids.CreateRepository(ctx, owner, "grace-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	a := f.bind(x.ID)
	note := func() error {
		return f.exec(`INSERT INTO anchored_notes(repo_id,id,author,target_kind,created_at,body) VALUES ($1,$2,$3,'commit',now(),$4::jsonb)`,
			string(a), "note_"+noteID(), owner.ID, `{"text":"`+strings.Repeat("x", 200)+`"}`)
	}
	// It holds 3 GiB with no limit of its own (billing is off, or its space's
	// Pro covered it), then gets Free.
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:grace-fill',$2,'test',true)`, x.ID, 3*domain.GiB)
	f.must(`SELECT cxt_billing_put_repository_policy($1,'free',$2)`, x.ID, domain.GiB)
	bytes, until := f.graceOf("storage_repository_accounts", "repository_id", x.ID)
	if bytes != 9*domain.GiB {
		t.Fatalf("grace %d bytes, want 9 GiB above Free's 1 GiB", bytes)
	}
	aboutAWeek(t, until)
	storage, err := f.ids.RepositoryStorage(ctx, owner.ID, x.ID)
	if err != nil || storage.State != "grace" || storage.LimitBytes != domain.GiB || storage.GraceLimitBytes != domain.RepositoryGraceBytes || storage.GraceUntil == nil {
		t.Fatalf("the repository's storage in its grace: %+v %v", storage, err)
	}
	if err := f.ids.RequireStorageWritable(ctx, a); err != nil {
		t.Fatalf("an upload during the grace was refused before it was read: %v", err)
	}
	if err := note(); err != nil {
		t.Fatalf("an upload during the grace: %v", err)
	}
	// Up to 10 times the limit, not past it.
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:grace-fill',$2,'test',true)`, x.ID, 10*domain.GiB-f.repository(x.ID)+3*domain.GiB-64)
	if err := note(); err == nil || !strings.Contains(err.Error(), "repository storage limit reached") {
		t.Fatalf("an upload past 10 times Free during the grace: %v", err)
	}
	// Basic while still past its 10 GiB: the grace runs on, to its end, at
	// 10 times Basic.
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:grace-fill',$2,'test',true)`, x.ID, 12*domain.GiB)
	f.must(`SELECT cxt_billing_put_repository_policy($1,'basic',$2)`, x.ID, 10*domain.GiB)
	if kept, keptUntil := f.graceOf("storage_repository_accounts", "repository_id", x.ID); kept != 90*domain.GiB || keptUntil == nil || !keptUntil.Equal(*until) {
		t.Fatalf("the grace on Basic: %d until %v, want 90 GiB until %v", kept, keptUntil, until)
	}
	// After the grace, a lower plan gives no new one: Basic ending puts Free
	// on it, and it takes no upload that grows it.
	f.must(`UPDATE storage_repository_accounts SET grace_until=clock_timestamp()-interval '1 second' WHERE repository_id=$1`, x.ID)
	f.must(`SELECT cxt_billing_put_repository_policy($1,'free',$2)`, x.ID, domain.GiB)
	if bytes, _ := f.graceOf("storage_repository_accounts", "repository_id", x.ID); bytes != 0 {
		t.Fatalf("Basic ending gave a grace of %d bytes", bytes)
	}
	if err := f.ids.RequireStorageWritable(ctx, a); !errors.Is(err, domain.ErrStorageLimit) {
		t.Fatalf("past Free after its grace: %v", err)
	}
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:grace-fill',0,'test',true)`, x.ID)
}

// The storage worker's first measurement of a repository with a plan, or of
// a space with one, that finds it past its limit gives it 7 days at up to 10
// times the limit. A repository on Basic gets 10 times Basic's 10 GiB.
func TestPGFirstMeasurementPastTheLimitHasAGrace(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	owner, personal := billingStoreUser(t, f.ids, "grace-measure")
	free, err := f.ids.CreateRepository(ctx, owner, "grace-free-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	basic, err := f.ids.CreateRepository(ctx, owner, "grace-basic-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	f.must(`SELECT cxt_billing_put_repository_policy($1,'free',$2)`, free.ID, domain.GiB)
	f.must(`SELECT cxt_billing_put_repository_policy($1,'basic',$2)`, basic.ID, 10*domain.GiB)
	// As the worker finds them when it first measures them: past their
	// limits (what it measured is in current_bytes when it settles them).
	for id, held := range map[string]int64{free.ID: 2 * domain.GiB, basic.ID: 11 * domain.GiB} {
		f.must(`UPDATE storage_repository_accounts SET measured=false, current_bytes=$2 WHERE repository_id=$1`, id, held)
		f.must(`SELECT cxt_storage_settle_repository_measure($1)`, id)
	}
	for id, want := range map[string]int64{free.ID: 9 * domain.GiB, basic.ID: 90 * domain.GiB} {
		bytes, until := f.graceOf("storage_repository_accounts", "repository_id", id)
		if bytes != want {
			t.Fatalf("repository %s: grace %d, want %d", id, bytes, want)
		}
		aboutAWeek(t, until)
	}
	// A space on Pro past its seats' storage when first measured.
	f.must(`SELECT cxt_billing_put_policy($1,'pro',$2)`, personal.ID, 10*domain.GiB)
	f.must(`UPDATE storage_accounts SET measured=false, current_bytes=$2 WHERE namespace_id=$1`, personal.ID, 15*domain.GiB)
	f.must(`SELECT cxt_storage_settle_space_measure($1)`, personal.ID)
	bytes, until := f.graceOf("storage_accounts", "namespace_id", personal.ID)
	if bytes != 90*domain.GiB {
		t.Fatalf("a space on Pro: grace %d, want 90 GiB", bytes)
	}
	aboutAWeek(t, until)
	// One within its limit gets none.
	f.must(`UPDATE storage_repository_accounts SET measured=false, current_bytes=$2, grace_bytes=0, grace_until=NULL WHERE repository_id=$1`, free.ID, domain.GiB/2)
	f.must(`SELECT cxt_storage_settle_repository_measure($1)`, free.ID)
	if bytes, until := f.graceOf("storage_repository_accounts", "repository_id", free.ID); bytes != 0 || until != nil {
		t.Fatalf("a repository within Free got a grace: %d %v", bytes, until)
	}
	for _, id := range []string{free.ID, basic.ID} {
		f.must(`SELECT cxt_storage_repository_reconcile($1)`, id)
	}
	f.must(`SELECT cxt_storage_reconcile($1)`, personal.ID)
}

// A space that buys Pro with fewer seats than what it holds has a grace, and
// billing's periodic pass, which puts the same plan again every few minutes,
// keeps it (before 0190 it wrote the plan again with no grace). More seats
// keep the running grace while it is still past them, and end it once they
// cover it; Pro ending takes the space's limit, and its grace, away.
func TestPGSpacePastItsFirstProHasAGraceThatThePassKeeps(t *testing.T) {
	f := newRepositoryStorage(t)
	_, personal := billingStoreUser(t, f.ids, "grace-pro")
	f.must(`SELECT cxt_storage_apply($1,'blob:grace-space',$2,'test',true)`, personal.ID, 25*domain.GiB)
	f.must(`SELECT cxt_billing_put_policy($1,'pro',$2)`, personal.ID, 10*domain.GiB)
	bytes, until := f.graceOf("storage_accounts", "namespace_id", personal.ID)
	if bytes != 90*domain.GiB {
		t.Fatalf("a space past its first Pro: grace %d, want 90 GiB", bytes)
	}
	aboutAWeek(t, until)
	var changed bool
	if err := f.db.QueryRow(systemTestContext(), `SELECT cxt_billing_put_policy($1,'pro',$2)`, personal.ID, 10*domain.GiB).Scan(&changed); err != nil || changed {
		t.Fatalf("the same Pro again changed the space: %v %v", changed, err)
	}
	if kept, keptUntil := f.graceOf("storage_accounts", "namespace_id", personal.ID); kept != bytes || keptUntil == nil || !keptUntil.Equal(*until) {
		t.Fatalf("billing's pass took the grace: %d %v", kept, keptUntil)
	}
	f.must(`SELECT cxt_billing_put_policy($1,'pro',$2)`, personal.ID, 2*10*domain.GiB) // a second seat, 20 GiB: still past it
	if kept, keptUntil := f.graceOf("storage_accounts", "namespace_id", personal.ID); kept != 180*domain.GiB || keptUntil == nil || !keptUntil.Equal(*until) {
		t.Fatalf("a second seat: grace %d until %v", kept, keptUntil)
	}
	f.must(`SELECT cxt_billing_put_policy($1,'pro',$2)`, personal.ID, 3*10*domain.GiB) // a third, 30 GiB: within it
	if kept, keptUntil := f.graceOf("storage_accounts", "namespace_id", personal.ID); kept != 0 || keptUntil != nil {
		t.Fatalf("within its seats, the space kept a grace: %d %v", kept, keptUntil)
	}
	f.must(`SELECT cxt_billing_put_policy($1,NULL,0)`, personal.ID)
	if kept, keptUntil := f.graceOf("storage_accounts", "namespace_id", personal.ID); kept != 0 || keptUntil != nil {
		t.Fatalf("Pro ended and the space kept a grace: %d %v", kept, keptUntil)
	}
	f.must(`SELECT cxt_storage_apply($1,'blob:grace-space',0,'test',true)`, personal.ID)
}
