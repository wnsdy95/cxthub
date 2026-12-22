//go:build postgres

package app

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// enterpriseLeftovers counts what the deletion of an enterprise keeps: its
// provisioned identities, its tokens with their name and hash, its refusals
// by address, its allowlist entries, its retention period and its legal holds.
const enterpriseLeftovers = `SELECT concat_ws(',',
	(SELECT count(*) FROM enterprise_scim_users WHERE enterprise_id=$1),
	(SELECT count(*) FROM enterprise_scim_tokens WHERE enterprise_id=$1 AND (revoked_at IS NULL OR name<>'deleted' OR token_hash=$2)),
	(SELECT count(*) FROM enterprise_ip_denials WHERE enterprise_id=$1),
	(SELECT count(*) FROM enterprise_ip_policies WHERE enterprise_id=$1 AND (enabled OR entries<>'[]'::jsonb)),
	(SELECT count(*) FROM enterprise_retention_policies WHERE enterprise_id=$1),
	(SELECT count(*) FROM repository_legal_holds WHERE enterprise_id=$1))`

// fillEnterpriseSettings gives an enterprise an allowlist, a refusal, a
// retention period and a legal hold.
func fillEnterpriseSettings(t *testing.T, db *pgxpool.Pool, enterprise, repository, user string) {
	t.Helper()
	ctx := systemTestContext()
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO enterprise_ip_policies(enterprise_id,revision,enabled,entries,updated_by,updated_at) VALUES($1,$2,true,'[{"cidr":"192.0.2.0/24","note":"office"}]'::jsonb,$3,now())`,
			[]any{enterprise, "ipp_" + strings.Repeat("a", 32), user}},
		{`INSERT INTO enterprise_ip_denials(enterprise_id,actor_id,address,recorded_at) VALUES($1,$2,'198.51.100.7',now())`, []any{enterprise, user}},
		{`INSERT INTO enterprise_retention_policies(enterprise_id,revision,retention_days,effective_at,set_by,set_at,next_run_at) VALUES($1,$2,90,now()+interval '7 days',$3,now(),now()+interval '7 days')`,
			[]any{enterprise, "rt_" + strings.Repeat("b", 32), user}},
		{`INSERT INTO repository_legal_holds(repository_id,enterprise_id,held_by,held_at) VALUES($1,$2,$3,now())`, []any{repository, enterprise, user}},
	} {
		if _, err := db.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(statement.sql, err)
		}
	}
}

func leftoversOf(t *testing.T, db *pgxpool.Pool, enterprise, tokenHash string) string {
	t.Helper()
	var left string
	if err := db.QueryRow(systemTestContext(), enterpriseLeftovers, enterprise, tokenHash).Scan(&left); err != nil {
		t.Fatal(err)
	}
	return left
}

func deletionPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db, err := pgxpool.New(systemTestContext(), collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// Deleting an enterprise ends its SCIM tokens, also for the requests that are
// running, and keeps what its identity provider and its settings left, which
// act on nothing: the same person is provisioned into another enterprise, a
// repository its organization took along is held by the next one, and no
// policy of it is found. Another enterprise is untouched, and the audit log
// stays.
func TestPGDeletingAnEnterpriseEndsItsTokensAndKeepsTheRest(t *testing.T) {
	f, other := newSCIMFixture(t), newSCIMFixture(t)
	s, ctx, ep, db := f.s, systemTestContext(), f.enterprise.ID, deletionPool(t)
	for _, one := range []scimFixture{f, other} {
		if _, err := one.s.CreateSCIMUser(ctx, one.token, scimUserIn(t, `{"userName":"linked@example.test","externalId":"subject-linked",
			"emails":[{"value":"linked@example.test"}],"displayName":"Linked"}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := one.verify(t, one.team.outsider.ID, "subject-linked"); err != nil {
			t.Fatal(err)
		}
		fillEnterpriseSettings(t, db, one.enterprise.ID, one.team.repository.ID, one.team.owner.ID)
	}
	before := leftoversOf(t, db, other.enterprise.ID, other.token.Hash)
	if before != "1,1,1,1,1,1" || leftoversOf(t, db, ep, f.token.Hash) != before {
		t.Fatalf("before the deletion: %s", before)
	}

	// Requests that passed the authentication run until the token is refused,
	// at the latest by the first one after the deletion.
	deleted := make(chan struct{})
	started := make(chan struct{}, 4)
	refused := make(chan error, 4)
	var requests sync.WaitGroup
	for worker := range 4 {
		requests.Go(func() {
			for n, last := 0, false; !last; n++ {
				select {
				case <-deleted:
					last = true
				default:
				}
				name := fmt.Sprintf("person-%d-%d@example.test", worker, n)
				u, err := domain.ParseSCIMUser([]byte(`{"userName":"` + name + `","externalId":"` + name + `"}`))
				if err == nil {
					_, err = s.CreateSCIMUser(ctx, f.token, u)
				}
				if n == 0 {
					started <- struct{}{}
				}
				if err != nil {
					refused <- err
					return
				}
			}
			refused <- errors.New("the token kept working")
		})
	}
	for range 4 {
		<-started
	}
	if err := s.DeleteEnterprise(ctx, f.team.owner.ID, ep, f.enterprise.Slug); err != nil {
		t.Fatal(err)
	}
	close(deleted)
	requests.Wait()
	for range 4 {
		if err := <-refused; !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("a request during the deletion: %v", err)
		}
	}
	// Everything is there, the token revoked at the time of the deletion.
	if left := leftoversOf(t, db, ep, f.token.Hash); !strings.HasSuffix(left, ",1,1,1,1,1") || left[0] == '0' {
		t.Fatalf("the deleted enterprise holds %s", left)
	}
	var revoked, people int
	if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM enterprise_scim_tokens t JOIN enterprises e ON e.id=t.enterprise_id WHERE e.id=$1 AND t.revoked_at=e.deleted_at AND t.revoked_by='system' AND t.name<>'deleted' AND t.token_hash=$2),
		(SELECT count(*) FROM enterprise_scim_users WHERE enterprise_id=$1)`, ep, f.token.Hash).Scan(&revoked, &people); err != nil || revoked != 1 {
		t.Fatalf("tokens revoked by the deletion: %d %v", revoked, err)
	}
	late, err := domain.ParseSCIMUser([]byte(`{"userName":"late@example.test","externalId":"late"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSCIMUser(ctx, f.token, late); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("a request authenticated before the deletion: %v", err)
	}
	var after int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM enterprise_scim_users WHERE enterprise_id=$1`, ep).Scan(&after); err != nil || after != people {
		t.Fatalf("people added after the deletion: %d, then %d, %v", people, after, err)
	}
	if _, err := s.AuthenticateSCIM(ctx, ep, f.raw); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("the deleted enterprise's token: %v", err)
	}
	var bindings int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM enterprise_federation_identities WHERE enterprise_id=$1`, ep).Scan(&bindings); err != nil || bindings != 0 {
		t.Fatalf("bindings left: %d %v", bindings, err)
	}
	if left := leftoversOf(t, db, other.enterprise.ID, other.token.Hash); left != before {
		t.Fatalf("the other enterprise holds %s", left)
	}
	if _, err := other.s.AuthenticateSCIM(ctx, other.enterprise.ID, other.raw); err != nil {
		t.Fatalf("the other enterprise's token: %v", err)
	}

	// The kept rows stop nobody and hold nothing.
	third := newSCIMFixture(t)
	if _, err := third.s.CreateSCIMUser(ctx, third.token, scimUserIn(t, `{"userName":"linked@example.test","externalId":"subject-linked"}`)); err != nil {
		t.Fatalf("the same person in another enterprise: %v", err)
	}
	policies, err := store.NewPostgresStore(ctx, collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(policies.Close)
	if _, err := policies.RepositoryIPPolicy(ctx, f.team.repository.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the deleted enterprise's allowlist applies: %v", err)
	}
	if _, err := db.Exec(ctx, `UPDATE enterprise_retention_policies SET effective_at=now()-interval '1 day', next_run_at=now()-interval '1 day' WHERE enterprise_id=$1`, ep); err != nil {
		t.Fatal(err)
	}
	for {
		run, err := policies.ClaimEnterpriseRetentionRun(ctx, time.Now(), time.Minute)
		if errors.Is(err, domain.ErrNotFound) {
			break
		}
		if err != nil || run.EnterpriseID == ep {
			t.Fatalf("the deleted enterprise's retention period runs: %+v %v", run, err)
		}
	}
	// The audit log keeps who did what, and names no provisioned person.
	var provisioned, deletions, named int
	if err := db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE action='enterprise.scim.user_provisioned'), count(*) FILTER (WHERE action='enterprise.deleted'),
		count(*) FILTER (WHERE target_id LIKE '%@%' OR actor_id LIKE '%@%') FROM enterprise_audit_events WHERE enterprise_id=$1`, ep).Scan(&provisioned, &deletions, &named); err != nil ||
		provisioned < 1 || deletions != 1 || named != 0 {
		t.Fatalf("the audit log: provisioned %d, deleted %d, with an address %d, %v", provisioned, deletions, named, err)
	}
}
