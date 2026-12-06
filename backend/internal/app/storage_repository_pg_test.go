//go:build postgres

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// repositoryStorage is a database the migrations made, with helpers that
// write what users upload the way the server stores it, and read the
// storage accounts of spaces and repositories.
type repositoryStorage struct {
	t   *testing.T
	st  *store.PostgresStore
	db  *pgxpool.Pool
	ids *IdentityService
}

func newRepositoryStorage(t *testing.T) repositoryStorage {
	t.Helper()
	_, st, _ := collaborationPG(t)
	db, err := pgxpool.New(systemTestContext(), collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return repositoryStorage{t: t, st: st, db: db, ids: NewIdentityService(auth.NewDevVerifier(), st)}
}

// bind gives a repository a context repository of its own.
func (f repositoryStorage) bind(repository string) domain.ContentHash {
	f.t.Helper()
	id := hh(domain.NewID("context-"))
	if _, err := f.st.PutRepo(systemTestContext(), domain.Repo{ID: id, DefaultBranch: "main", GitRemoteURL: "https://github.com/acme/" + domain.NewID("r") + ".git", RepositoryID: repository}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// blob stores a document's bytes and gives it to each context repository.
func (f repositoryStorage) blob(body string, repos ...domain.ContentHash) string {
	f.t.Helper()
	sum := sha256.Sum256([]byte(body))
	hash := "sha256:" + hex.EncodeToString(sum[:])
	if _, err := f.db.Exec(systemTestContext(), `INSERT INTO blobs(hash, bytes) VALUES ($1, $2) ON CONFLICT DO NOTHING`, hash, []byte(body)); err != nil {
		f.t.Fatal(err)
	}
	for _, repo := range repos {
		if _, err := f.db.Exec(systemTestContext(), `INSERT INTO repo_blobs(repo_id, kind, hash) VALUES ($1, 'memory', $2)`, string(repo), hash); err != nil {
			f.t.Fatal(err)
		}
	}
	return hash
}

func (f repositoryStorage) exec(sql string, args ...any) error {
	_, err := f.db.Exec(systemTestContext(), sql, args...)
	return err
}

func (f repositoryStorage) must(sql string, args ...any) {
	f.t.Helper()
	if err := f.exec(sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f repositoryStorage) bytes(sql string, args ...any) int64 {
	f.t.Helper()
	var n int64
	if err := f.db.QueryRow(systemTestContext(), sql, args...).Scan(&n); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (f repositoryStorage) repository(id string) int64 {
	return f.bytes(`SELECT coalesce((SELECT current_bytes FROM storage_repository_accounts WHERE repository_id=$1),0)`, id)
}

func (f repositoryStorage) space(ns string) int64 {
	return f.bytes(`SELECT coalesce((SELECT current_bytes FROM storage_accounts WHERE namespace_id=$1),0)`, ns)
}

const repositoryStorageSession = `{"rule_version":1,"records":3,"segments":[{"first":"m1","last":"m2"}]}`

// Each repository counts everything it holds, a document it shares with
// another repository of its space included; the space counts that document
// once. Session reports and notes count in both. A reconciliation finds what
// the triggers counted.
func TestPGStorageCountsEachRepositoryAndItsSpaceOnce(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	owner, personal := billingStoreUser(t, f.ids, "counted")
	x, err := f.ids.CreateRepository(ctx, owner, "x-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	y, err := f.ids.CreateRepository(ctx, owner, "y-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	a, b := f.bind(x.ID), f.bind(y.ID)
	shared := strings.Repeat("shared document ", 64)
	hash := f.blob(shared, a, b)
	n := int64(len(shared))
	if f.repository(x.ID) != n || f.repository(y.ID) != n || f.space(personal.ID) != n {
		t.Fatalf("a shared document: x %d y %d space %d, want %d each", f.repository(x.ID), f.repository(y.ID), f.space(personal.ID), n)
	}

	f.must(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
		VALUES ($1,'claude','s-counted',$2,$3::jsonb,$4,1,now(),now())`, string(a), owner.ID, repositoryStorageSession, "sha256:"+strings.Repeat("a", 64))
	session := f.bytes(`SELECT octet_length(body::text) FROM anchored_sessions WHERE repo_id=$1`, string(a))
	f.must(`INSERT INTO anchored_notes(repo_id,id,author,target_kind,created_at,body) VALUES ($1,$2,$3,'commit',now(),'{"text":"a note"}'::jsonb)`,
		string(b), "note_"+strings.Repeat("b", 32), owner.ID)
	note := f.bytes(`SELECT octet_length(body::text) FROM anchored_notes WHERE repo_id=$1`, string(b))
	if f.repository(x.ID) != n+session || f.repository(y.ID) != n+note || f.space(personal.ID) != n+session+note {
		t.Fatalf("sessions and notes: x %d y %d space %d", f.repository(x.ID), f.repository(y.ID), f.space(personal.ID))
	}
	// A longer report counts its new size.
	f.must(`UPDATE anchored_sessions SET body=jsonb_set(body,'{records}','300') WHERE repo_id=$1`, string(a))
	session = f.bytes(`SELECT octet_length(body::text) FROM anchored_sessions WHERE repo_id=$1`, string(a))
	if f.repository(x.ID) != n+session {
		t.Fatalf("an updated report: x %d, want %d", f.repository(x.ID), n+session)
	}

	// A reconciliation agrees with what was counted.
	before := [3]int64{f.repository(x.ID), f.repository(y.ID), f.space(personal.ID)}
	f.must(`SELECT cxt_storage_reconcile($1)`, personal.ID)
	if after := [3]int64{f.repository(x.ID), f.repository(y.ID), f.space(personal.ID)}; after != before {
		t.Fatalf("reconciliation changed the counts: %v to %v", before, after)
	}

	// What is deleted stops counting; the shared document counts while
	// another repository holds it.
	f.must(`DELETE FROM anchored_sessions WHERE repo_id=$1`, string(a))
	f.must(`DELETE FROM repo_blobs WHERE repo_id=$1 AND hash=$2`, string(a), hash)
	if f.repository(x.ID) != 0 || f.repository(y.ID) != n+note || f.space(personal.ID) != n+note {
		t.Fatalf("after deletes: x %d y %d space %d", f.repository(x.ID), f.repository(y.ID), f.space(personal.ID))
	}
	if entries := f.bytes(`SELECT count(*) FROM storage_repository_ledger WHERE repository_id=$1`, x.ID); entries < 4 {
		t.Fatalf("the ledger of x has %d entries", entries)
	}
	if err := f.exec(`DELETE FROM storage_repository_ledger WHERE repository_id=$1`, x.ID); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("the ledger was changed: %v", err)
	}
}

// Billing puts Free on a repository of its own and Basic's 10 GiB on one
// with Basic, whatever its seats; a repository that its space's Pro (a
// personal space's or an organization's), its enterprise's Enterprise or the
// operator's plan on its space covers has no limit of its own. Past its
// limit a repository takes nothing more; what it holds stays.
func TestPGBillingPutsRepositoryPolicies(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	now := time.Now().UTC()
	owner, _ := billingStoreUser(t, f.ids, "repo-policy")
	policy := func(id string) (string, int64) {
		t.Helper()
		var plan string
		var included int64
		if err := f.db.QueryRow(ctx, `SELECT coalesce(plan,''), included_bytes FROM storage_repository_accounts WHERE repository_id=$1`, id).Scan(&plan, &included); err != nil {
			t.Fatal(err)
		}
		return plan, included
	}
	free, err := f.ids.CreateRepository(ctx, owner, "free-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	basic, err := f.ids.CreateRepository(ctx, owner, "basic-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	proUser, proSpace := billingStoreUser(t, f.ids, "repo-personal-pro")
	personalPro, err := f.ids.CreateRepository(ctx, proUser, "personal-pro-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	pro, err := f.ids.CreateOrganization(ctx, owner, "Repo Pro", "repo-pro-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	proRepo, err := f.ids.CreateOrganizationRepository(ctx, owner, pro.ID, "pro-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	team, err := f.ids.CreateOrganization(ctx, owner, "Repo Team", "repo-team-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	teamRepo, err := f.ids.CreateOrganizationRepository(ctx, owner, team.ID, "team-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.ConfigureStoragePolicy(ctx, team.NamespaceID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 5 * domain.GiB}, "test-operator", "team contract"); err != nil {
		t.Fatal(err)
	}
	member, err := f.ids.CreateOrganization(ctx, owner, "Repo Member", "repo-member-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	memberRepo, err := f.ids.CreateOrganizationRepository(ctx, owner, member.ID, "member-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	enterprise, err := f.ids.CreateEnterprise(ctx, owner, "Repo Group", "repo-group-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ids.LinkEnterpriseOrganization(ctx, owner.ID, enterprise.ID, member.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: namespaceSubject(pro.NamespaceID), Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise.ID}, Quantity: 1, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: namespaceSubject(proSpace.ID), Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), Subject: domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: basic.ID},
		CreatedBy: owner.ID, PlanID: "P-TEST", Tier: domain.BillingTierBasic, Interval: domain.BillingMonthly, Quantity: 3, Status: domain.BillingActive, ActivatedAt: &now}
	if _, err := f.st.SaveBillingSubscription(ctx, sub); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{free.ID, basic.ID, personalPro.ID, proRepo.ID, teamRepo.ID, memberRepo.ID} {
		if _, err := f.st.ApplyRepositoryStoragePolicy(ctx, id, now); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]struct {
		plan     string
		included int64
	}{free.ID: {"free", domain.GiB}, basic.ID: {"basic", 10 * domain.GiB}, personalPro.ID: {"", 0}, proRepo.ID: {"", 0}, teamRepo.ID: {"", 0}, memberRepo.ID: {"", 0}} {
		if plan, included := policy(id); plan != want.plan || included != want.included {
			t.Fatalf("repository %s: %s %d, want %s %d", id, plan, included, want.plan, want.included)
		}
	}
	if changed, err := f.st.ApplyRepositoryStoragePolicy(ctx, free.ID, now); err != nil || changed != 0 {
		t.Fatalf("a second pass: %d %v", changed, err)
	}
	// A space's pass puts its repositories' policies too.
	other, err := f.ids.CreateOrganizationRepository(ctx, owner, pro.ID, "pro-other-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.ApplyBillingPolicies(ctx, &domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: pro.NamespaceID}, now); err != nil {
		t.Fatal(err)
	}
	if plan, _ := policy(other.ID); plan != "" {
		t.Fatalf("a repository of a Pro organization has plan %q", plan)
	}

	// Free stops a repository at 1 GiB: the upload that passes it is refused
	// when it commits.
	ctxFree := f.bind(free.ID)
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2,'test')`, free.ID, domain.GiB-64)
	err = f.exec(`INSERT INTO anchored_notes(repo_id,id,author,target_kind,created_at,body) VALUES ($1,$2,$3,'commit',now(),$4::jsonb)`,
		string(ctxFree), "note_"+strings.Repeat("c", 32), owner.ID, `{"text":"`+strings.Repeat("x", 200)+`"}`)
	if err == nil || !strings.Contains(err.Error(), "repository storage limit reached") {
		t.Fatalf("an upload past Free: %v", err)
	}
	// At its limit it is read-only: an upload is refused before it is read.
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2,'test',true)`, free.ID, domain.GiB)
	if err := f.ids.RequireStorageWritable(ctx, ctxFree); !errors.Is(err, domain.ErrStorageLimit) || !strings.Contains(err.Error(), "this repository holds") {
		t.Fatalf("a full Free repository: %v", err)
	}
	if storage, err := f.st.RepositoryBillingStorage(ctx, free.ID); err != nil || storage.Plan != "free" || storage.LimitBytes != domain.GiB || storage.State != "read_only" || storage.GraceUntil != nil {
		t.Fatalf("the billing page's Free repository %+v %v", storage, err)
	}
	// Basic holds ten times as much, and says so past it.
	ctxBasic := f.bind(basic.ID)
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2,'test')`, basic.ID, 2*domain.GiB)
	if err := f.ids.RequireStorageWritable(ctx, ctxBasic); err != nil {
		t.Fatalf("a Basic repository with 2 GiB: %v", err)
	}
	if storage, err := f.st.BillingSubjectStorage(ctx, sub.Subject); err != nil || storage.Plan != "basic" || storage.LimitBytes != 10*domain.GiB || storage.CurrentBytes != 2*domain.GiB {
		t.Fatalf("the billing page's Basic repository %+v %v", storage, err)
	}
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:more',$2,'test',true)`, basic.ID, 8*domain.GiB)
	if err := f.ids.RequireStorageWritable(ctx, ctxBasic); !errors.Is(err, domain.ErrStorageLimit) || !strings.Contains(err.Error(), "Basic includes") {
		t.Fatalf("a full Basic repository: %v", err)
	}
	// A personal space's Pro holds its repositories to the space's seats.
	ctxPersonalPro := f.bind(personalPro.ID)
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2,'test')`, personalPro.ID, 2*domain.GiB)
	if err := f.ids.RequireStorageWritable(ctx, ctxPersonalPro); err != nil {
		t.Fatalf("a repository of a personal space on Pro with 2 GiB: %v", err)
	}
	// A covered repository has no limit of its own.
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2,'test')`, teamRepo.ID, 3*domain.GiB)

	// A repository past Free when it first gets Free may grow to 10 GiB for
	// 7 days, whether it held that when the limits began or was made since
	// with no plan of its own (0190).
	old, err := f.ids.CreateRepository(ctx, owner, "old-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	young, err := f.ids.CreateRepository(ctx, owner, "young-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{old.ID, young.ID} {
		f.must(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2,'test',true)`, id, 2*domain.GiB)
	}
	f.must(`UPDATE storage_repository_accounts SET predates_limits=true WHERE repository_id=$1`, old.ID)
	for _, id := range []string{old.ID, young.ID} {
		if _, err := f.st.ApplyRepositoryStoragePolicy(ctx, id, now); err != nil {
			t.Fatal(err)
		}
	}
	storage, err := f.st.RepositoryBillingStorage(ctx, old.ID)
	if err != nil || storage.Plan != "free" || storage.State != "grace" || storage.GraceUntil == nil || storage.GraceLimitBytes != domain.RepositoryGraceBytes ||
		storage.GraceUntil.Sub(now) < (domain.RepositoryGraceDays*24-1)*time.Hour || storage.GraceUntil.Sub(now) > (domain.RepositoryGraceDays*24+1)*time.Hour {
		t.Fatalf("a repository older than the limits %+v %v", storage, err)
	}
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:more',$2,'test')`, old.ID, domain.GiB)
	if err := f.exec(`SELECT cxt_storage_repository_apply($1,'blob:most',$2,'test')`, old.ID, 8*domain.GiB); err == nil || !strings.Contains(err.Error(), "repository storage limit reached") {
		t.Fatalf("past the grace's 10 GiB: %v", err)
	}
	if storage, err := f.st.RepositoryBillingStorage(ctx, young.ID); err != nil || storage.State != "grace" || storage.GraceUntil == nil || storage.GraceLimitBytes != domain.RepositoryGraceBytes {
		t.Fatalf("a repository made since the limits %+v %v", storage, err)
	}
	// The first policy decides it once: a later Free does not give a grace.
	if v := f.bytes(`SELECT count(*) FROM storage_repository_accounts WHERE predates_limits AND repository_id = ANY($1)`, []string{old.ID, young.ID, free.ID, proRepo.ID}); v != 0 {
		t.Fatalf("%d repositories still wait for their first policy", v)
	}
	// Only billing's own policies, and only for a repository that exists.
	var changed bool
	for _, bad := range []struct {
		plan     any
		included int64
	}{{"free", 2 * domain.GiB}, {"free", 10 * domain.GiB}, {"pro", 100 * domain.GiB}, {nil, domain.GiB}, {"basic", domain.GiB}, {"basic", 20 * domain.GiB}} {
		if err := f.db.QueryRow(ctx, `SELECT cxt_billing_put_repository_policy($1,$2,$3)`, free.ID, bad.plan, bad.included).Scan(&changed); err == nil || !strings.Contains(err.Error(), "no such storage policy") {
			t.Fatalf("policy %v %d: %v", bad.plan, bad.included, err)
		}
	}
	if err := f.db.QueryRow(ctx, `SELECT cxt_billing_put_repository_policy('ws_missing',NULL,0)`).Scan(&changed); err == nil || !strings.Contains(err.Error(), "no such repository") {
		t.Fatalf("a policy for no repository: %v", err)
	}
}

// The server's runtime account counts what a repository holds and has
// billing put its policy once runtime_rights/0179.sql gave it the rights; it
// may not write a repository's policy itself.
func TestPGRepositoryStorageAsTheRuntimeAccount(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	dsn := collaborationDSN(t)
	role := domain.NewID("cxt_runtime_repo_")
	quoted := `"` + role + `"`
	f.must("CREATE ROLE " + quoted + " NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE")
	t.Cleanup(func() {
		_ = f.exec("DROP OWNED BY " + quoted)
		_ = f.exec("DROP ROLE " + quoted)
	})
	grants := append([]string{"GRANT USAGE ON SCHEMA public TO %s", "GRANT SELECT ON ALL TABLES IN SCHEMA public TO %s",
		"GRANT INSERT, UPDATE, DELETE ON anchored_notes TO %s",
		// As in production: the storage triggers lock the repository's rows
		// (FOR SHARE), which takes UPDATE.
		"GRANT UPDATE ON repos, repositories TO %s"}, runtimeStorageRights...)
	for _, grant := range grants {
		f.must(strings.ReplaceAll(grant, "%s", quoted))
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	runtime, err := store.NewPostgresStore(ctx, dsn+separator+"role="+role)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	conn, err := pgxpool.New(ctx, dsn+separator+"role="+role)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	owner, _ := billingStoreUser(t, f.ids, "runtime-repo")
	repository, err := f.ids.CreateRepository(ctx, owner, "runtime-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	repo := f.bind(repository.ID)
	note := func(id string) error {
		_, err := conn.Exec(ctx, `INSERT INTO anchored_notes(repo_id,id,author,target_kind,created_at,body) VALUES ($1,$2,$3,'commit',now(),'{"text":"from the server"}'::jsonb)`,
			string(repo), "note_"+strings.Repeat(id, 32), owner.ID)
		return err
	}
	if err := note("d"); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("an upload before the rights script: %v", err)
	}
	script, err := os.ReadFile("../../../schemas/db/runtime_rights/0179.sql")
	if err != nil {
		t.Fatal(err)
	}
	f.must(string(script))
	if err := note("e"); err != nil {
		t.Fatalf("an upload as the runtime account: %v", err)
	}
	if f.repository(repository.ID) <= 0 {
		t.Fatal("the runtime account's upload was not counted by repository")
	}
	if _, err := conn.Exec(ctx, `UPDATE storage_repository_accounts SET plan='free', included_bytes=1073741824 WHERE repository_id=$1`, repository.ID); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("the runtime account wrote a repository's policy: %v", err)
	}
	if changed, err := runtime.ApplyRepositoryStoragePolicy(ctx, repository.ID, time.Now().UTC()); err != nil || changed != 1 {
		t.Fatalf("billing as the runtime account: %d %v", changed, err)
	}
	if storage, err := runtime.RepositoryBillingStorage(ctx, repository.ID); err != nil || storage.Plan != "free" || storage.LimitBytes != domain.GiB {
		t.Fatalf("the runtime account reads the repository's plan %+v %v", storage, err)
	}

	// The first measurement, the daily reconciliation, a transfer to
	// another space and a context repository attached to another repository
	// all run as the runtime account, which may not mark an account measured
	// itself: 0179's settle functions do.
	if _, err := conn.Exec(ctx, `UPDATE storage_repository_accounts SET measured=true WHERE repository_id=$1`, repository.ID); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("the runtime account marked an account measured: %v", err)
	}
	other, err := f.ids.CreateRepository(ctx, owner, "runtime-other-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	org, err := f.ids.CreateOrganization(ctx, owner, "Runtime Org", "runtime-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	unmeasure := func() {
		t.Helper()
		f.must(`UPDATE storage_repository_accounts SET measured=false, predates_limits=true WHERE repository_id IN ($1,$2)`, repository.ID, other.ID)
		f.must(`UPDATE storage_accounts SET measured=false WHERE namespace_id IN ($1,$2)`, repository.OwnerNamespaceID, org.NamespaceID)
	}
	unmeasured := func() int64 {
		return f.bytes(`SELECT (SELECT count(*) FROM storage_repository_accounts WHERE NOT measured AND repository_id IN ($1,$2))
			+(SELECT count(*) FROM storage_accounts WHERE NOT measured AND namespace_id IN ($3,$4))`, repository.ID, other.ID, repository.OwnerNamespaceID, org.NamespaceID)
	}
	unmeasure()
	for range 1000 {
		kind, err := runtime.MeasureNextStorage(ctx)
		if err != nil {
			t.Fatalf("the first measurement as the runtime account: %v", err)
		}
		if kind == "" {
			break
		}
	}
	if n := unmeasured(); n != 0 {
		t.Fatalf("%d left unmeasured by the runtime account", n)
	}
	if v := f.bytes(`SELECT count(*) FROM storage_repository_accounts WHERE repository_id=$1 AND plan='free' AND NOT predates_limits AND grace_until IS NULL`, repository.ID); v != 1 {
		t.Fatal("the first measurement did not settle the repository's first policy")
	}
	if err := runtime.ReconcileStorageUsage(ctx, repository.OwnerNamespaceID); err != nil {
		t.Fatalf("the daily reconciliation as the runtime account: %v", err)
	}
	// A transfer to an unmeasured space, and an attachment to an unmeasured
	// repository, measure them as they go. (Outside storage, the runtime
	// account writes what the earlier rights scripts gave it; here, every
	// other table a transfer writes.)
	f.must(`GRANT INSERT, UPDATE, DELETE ON repository_path_aliases TO ` + quoted)
	unmeasure()
	if _, err := conn.Exec(ctx, `UPDATE repositories SET owner_namespace_id=$2 WHERE id=$1`, other.ID, org.NamespaceID); err != nil {
		t.Fatalf("a transfer as the runtime account: %v", err)
	}
	if _, err := conn.Exec(ctx, `UPDATE repos SET repository_id=$2 WHERE id=$1`, string(repo), other.ID); err != nil {
		t.Fatalf("an attachment as the runtime account: %v", err)
	}
	if v := f.bytes(`SELECT count(*) FROM storage_repository_accounts WHERE measured AND repository_id IN ($1,$2)`, repository.ID, other.ID); v != 2 {
		t.Fatal("the attachment did not measure both repositories")
	}
	// A failed first measurement waits, recorded by the runtime account.
	f.must(`UPDATE storage_repository_accounts SET measured=false WHERE repository_id=$1`, repository.ID)
	if _, err := conn.Exec(ctx, `UPDATE storage_repository_accounts SET measure_failures=measure_failures+1, measure_after=now()+interval '1 minute' WHERE repository_id=$1`, repository.ID); err != nil {
		t.Fatalf("the runtime account recorded a failure: %v", err)
	}
	if kind, err := runtime.MeasureNextStorage(ctx); err != nil || kind == "repository" && f.bytes(`SELECT count(*) FROM storage_repository_accounts WHERE repository_id=$1 AND measured`, repository.ID) == 1 {
		t.Fatalf("a repository in its backoff was measured: %q %v", kind, err)
	}
	f.must(`UPDATE storage_repository_accounts SET measured=true, measure_after=NULL, measure_failures=0 WHERE repository_id=$1`, repository.ID)
}

// storeRepositoryPolicy puts repository policies the way BillingService
// does, straight through the store.
type storeRepositoryPolicy struct{ st *store.PostgresStore }

func (p storeRepositoryPolicy) EndSpaceCoveredPlans(context.Context, string) error { return nil }

func (p storeRepositoryPolicy) PutSpaceStoragePolicies(ctx context.Context, namespaceID string) error {
	_, err := p.st.ApplyBillingPolicies(ctx, &domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: namespaceID}, time.Now().UTC())
	return err
}

func (p storeRepositoryPolicy) PutRepositoryStoragePolicy(ctx context.Context, repositoryID string) error {
	_, err := p.st.ApplyRepositoryStoragePolicy(ctx, repositoryID, time.Now().UTC())
	return err
}

// With billing on, a repository has its limit from the moment it is created
// or moved, not from billing's next pass: one made in a personal space has
// Free at once, and one moved into a Pro organization loses it at once.
func TestPGRepositoryHasItsLimitWhenCreatedOrMoved(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	f.ids.SetRepositoryStoragePolicy(storeRepositoryPolicy{f.st})
	owner, _ := billingStoreUser(t, f.ids, "limit-at-once")
	policy := func(id string) string {
		t.Helper()
		var plan string
		if err := f.db.QueryRow(ctx, `SELECT coalesce((SELECT coalesce(plan,'none') FROM storage_repository_accounts WHERE repository_id=$1),'no account')`, id).Scan(&plan); err != nil {
			t.Fatal(err)
		}
		return plan
	}
	personal, err := f.ids.CreateRepository(ctx, owner, "at-once-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if got := policy(personal.ID); got != "free" {
		t.Fatalf("a new personal repository: %s", got)
	}
	org, err := f.ids.CreateOrganization(ctx, owner, "At Once", "at-once-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: namespaceSubject(org.NamespaceID), Actor: "test-operator"}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	inPro, err := f.ids.CreateOrganizationRepository(ctx, owner, org.ID, "pro-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if got := policy(inPro.ID); got != "none" {
		t.Fatalf("a new repository of a Pro organization: %s", got)
	}
	request, err := f.ids.RequestRepositoryTransfer(ctx, owner.ID, personal.ID, personal.OwnerNamespaceID, personal.Slug, org.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.AcceptRepositoryTransfer(ctx, owner.ID, request.ID); err != nil {
		t.Fatal(err)
	}
	if got := policy(personal.ID); got != "none" {
		t.Fatalf("a repository moved into a Pro organization: %s", got)
	}
}

// Migration 0179 measures nothing: what existed waits, unmeasured, for the
// storage worker. Until a space or repository is measured no limit refuses
// its uploads, and billing's first Free on a repository that predates the
// limits is settled when it is measured. Measuring takes one subject per
// call and leaves every account as a reconciliation would.
func TestPGFirstMeasurementHoldsNoLimitUntilMeasured(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	now := time.Now().UTC()
	owner, _ := billingStoreUser(t, f.ids, "first-measure")
	old, err := f.ids.CreateRepository(ctx, owner, "unmeasured-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	pro, err := f.ids.CreateOrganization(ctx, owner, "Unmeasured Pro", "unmeasured-pro-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	proRepo, err := f.ids.CreateOrganizationRepository(ctx, owner, pro.ID, "pro-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: namespaceSubject(pro.NamespaceID), Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	ctxOld, ctxPro := f.bind(old.ID), f.bind(proRepo.ID)
	note := func(repo domain.ContentHash) error {
		return f.exec(`INSERT INTO anchored_notes(repo_id,id,author,target_kind,created_at,body) VALUES ($1,$2,$3,'commit',now(),$4::jsonb)`,
			string(repo), "note_"+noteID(), owner.ID, `{"text":"`+strings.Repeat("x", 200)+`"}`)
	}
	f.blob("what the old repository held", ctxOld)
	// As 0179 leaves what existed: unmeasured, the repository predating the
	// limits.
	f.must(`UPDATE storage_repository_accounts SET measured=false, predates_limits=true WHERE repository_id=$1`, old.ID)
	f.must(`UPDATE storage_accounts SET measured=false WHERE namespace_id=$1`, pro.NamespaceID)
	if _, err := f.st.ApplyRepositoryStoragePolicy(ctx, old.ID, now); err != nil {
		t.Fatal(err)
	}
	if v := f.bytes(`SELECT count(*) FROM storage_repository_accounts WHERE repository_id=$1 AND plan='free' AND predates_limits AND NOT measured`, old.ID); v != 1 {
		t.Fatal("billing settled an unmeasured repository's first policy")
	}
	// Over their limits as far as anything counted, neither refuses an upload.
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2,'test',true)`, old.ID, 2*domain.GiB)
	f.must(`SELECT cxt_storage_apply($1,'blob:fill',$2,'test',true)`, pro.NamespaceID, 200*domain.GiB)
	for _, repo := range []domain.ContentHash{ctxOld, ctxPro} {
		if err := f.ids.RequireStorageWritable(ctx, repo); err != nil {
			t.Fatalf("an unmeasured subject refused an upload before reading it: %v", err)
		}
		if err := note(repo); err != nil {
			t.Fatalf("an unmeasured subject refused an upload: %v", err)
		}
	}
	if storage, err := f.st.RepositoryBillingStorage(ctx, old.ID); err != nil || storage.State != "metering" {
		t.Fatalf("the billing page's unmeasured repository %+v %v", storage, err)
	}
	// The worker measures one subject a call, spaces first, until none is left.
	kinds := map[string]int{}
	for range 10000 {
		kind, err := f.st.MeasureNextStorage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if kind == "" {
			break
		}
		kinds[kind]++
	}
	if kinds["space"] == 0 || kinds["repository"] == 0 {
		t.Fatalf("measured %v", kinds)
	}
	if left, err := f.st.UnmeasuredStorage(ctx); err != nil || left != 0 {
		t.Fatalf("left unmeasured: %d %v", left, err)
	}
	// Measured, each holds what it holds, the fill is gone, and the first
	// policy is settled: it held less than Free includes, so no grace.
	if got, want := f.repository(old.ID), f.bytes(`SELECT coalesce(sum(bytes),0) FROM storage_repository_source_objects WHERE repository_id=$1`, old.ID); got != want || got >= domain.GiB {
		t.Fatalf("the measured repository holds %d, its objects %d", got, want)
	}
	if got, want := f.space(pro.NamespaceID), f.bytes(`SELECT coalesce(sum(bytes),0) FROM storage_source_objects WHERE namespace_id=$1`, pro.NamespaceID); got != want {
		t.Fatalf("the measured space holds %d, its objects %d", got, want)
	}
	if v := f.bytes(`SELECT count(*) FROM storage_repository_accounts WHERE repository_id=$1 AND measured AND NOT predates_limits AND grace_until IS NULL AND reconciled_at IS NOT NULL`, old.ID); v != 1 {
		t.Fatal("the first measurement did not settle the repository")
	}
	// From now on the limits hold.
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2,'test',true)`, old.ID, domain.GiB)
	if err := f.ids.RequireStorageWritable(ctx, ctxOld); !errors.Is(err, domain.ErrStorageLimit) {
		t.Fatalf("a measured full Free repository: %v", err)
	}
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2,'test',true)`, old.ID, domain.GiB-64)
	if err := note(ctxOld); err == nil || !strings.Contains(err.Error(), "repository storage limit reached") {
		t.Fatalf("an upload past Free once measured: %v", err)
	}
}

func noteID() string {
	sum := sha256.Sum256([]byte(domain.NewID("note-")))
	return hex.EncodeToString(sum[:])[:32]
}
