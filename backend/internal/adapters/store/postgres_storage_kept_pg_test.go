//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// What only a kept replaced report holds does not count toward storage (the
// owner's decision of 2026-12-06): neither the document that only the kept
// report names nor the chunk only it names. A document a stored report also
// names counts, and so does a chunk the stored report's document shares. A
// reconciliation finds the same, and a stored report that names the document
// again makes it count again.
func TestPGStorageLeavesOutWhatOnlyKeptReportsHold(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	first, grown, shared := fixture.conversation(t, "", 30), fixture.conversation(t, "", 45), fixture.conversation(t, "shared", 30)
	firstPlan, grownPlan := fixture.plan(t, first), fixture.plan(t, grown)
	tail, opening := firstPlan.Order[len(firstPlan.Order)-1], firstPlan.Order[0]
	if _, ok := grownPlan.Bodies[tail]; ok {
		t.Fatal("fixture: the first capture's tail must be its own")
	}
	if _, ok := grownPlan.Bodies[opening]; !ok {
		t.Fatal("fixture: the captures must share their opening chunk")
	}
	for _, doc := range []domain.VerifiedSessionDoc{first, grown, shared} {
		if _, err := st.PutVerifiedDoc(ctx, repo, doc); err != nil {
			t.Fatal(err)
		}
	}
	var repository, uploader string
	if err := st.pool.QueryRow(ctx, `SELECT r.repository_id, n.user_id FROM repos r JOIN namespaces n ON n.id=$2 WHERE r.id=$1`, string(repo), fixture.namespace).Scan(&repository, &uploader); err != nil {
		t.Fatal(err)
	}
	body := func(docs ...domain.VerifiedSessionDoc) string {
		parts := make([]map[string]string, 0, len(docs))
		for _, doc := range docs {
			parts = append(parts, map[string]string{"doc": string(doc.Hash())})
		}
		raw, err := json.Marshal(map[string]any{"content": map[string]any{"parts": parts}})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := st.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// The stored report names the grown capture and the shared document; the
	// kept one names the first capture and the shared document.
	exec(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
 VALUES ($1,'claude','kept-storage',$2,$3::jsonb,$4,2,now(),now())`, string(repo), uploader, body(grown, shared), "sha256:"+strings.Repeat("d", 64))
	exec(`INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,replaced_at,replaced_by)
 VALUES ($1,'claude','kept-storage',1,$2,$3::jsonb,$4,now(),now(),now(),2)`, string(repo), uploader, body(first, shared), "sha256:"+strings.Repeat("e", 64))

	counted := func(hash domain.ContentHash) [2]bool {
		t.Helper()
		var space, own bool
		if err := st.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM storage_usage_objects WHERE namespace_id=$1 AND object_key=$3),
 EXISTS (SELECT 1 FROM storage_repository_objects WHERE repository_id=$2 AND object_key=$3)`, fixture.namespace, repository, "blob:"+string(hash)).Scan(&space, &own); err != nil {
			t.Fatal(err)
		}
		return [2]bool{space, own}
	}
	totals := func() [2]int64 {
		t.Helper()
		var space, own int64
		if err := st.pool.QueryRow(ctx, `SELECT (SELECT current_bytes FROM storage_accounts WHERE namespace_id=$1),
 (SELECT current_bytes FROM storage_repository_accounts WHERE repository_id=$2)`, fixture.namespace, repository).Scan(&space, &own); err != nil {
			t.Fatal(err)
		}
		return [2]int64{space, own}
	}
	size := func(hash domain.ContentHash) int64 {
		t.Helper()
		var n int64
		if err := st.pool.QueryRow(ctx, `SELECT octet_length(bytes) FROM blobs WHERE hash=$1`, string(hash)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	settle := func() {
		t.Helper()
		if err := st.WithinRepository(ctx, repo, func(bound context.Context) error {
			return st.SettleKeptStorage(bound, repo, domain.ProviderClaude, "kept-storage")
		}); err != nil {
			t.Fatal(err)
		}
	}
	all, none := [2]bool{true, true}, [2]bool{false, false}
	for _, hash := range []domain.ContentHash{first.Hash(), tail, grown.Hash(), opening, shared.Hash()} {
		if got := counted(hash); got != all {
			t.Fatalf("before settling, %s counts %v", hash, got)
		}
	}
	before := totals()

	settle()
	left := size(first.Hash()) + size(tail)
	if got := totals(); got != [2]int64{before[0] - left, before[1] - left} {
		t.Fatalf("after settling the space and repository hold %v, want %v less than %v", got, left, before)
	}
	check := func(when string) {
		t.Helper()
		for hash, want := range map[domain.ContentHash][2]bool{first.Hash(): none, tail: none, grown.Hash(): all, opening: all, shared.Hash(): all} {
			if got := counted(hash); got != want {
				t.Fatalf("%s: %s counts %v, want %v", when, hash, got, want)
			}
		}
	}
	check("settled")
	var settled bool
	if err := st.pool.QueryRow(ctx, `SELECT storage_settled FROM anchored_session_replaced_reports WHERE repo_id=$1 AND session_id='kept-storage'`, string(repo)).Scan(&settled); err != nil || !settled {
		t.Fatal("the kept report is not marked settled", settled, err)
	}
	exec(`SELECT cxt_storage_reconcile($1)`, fixture.namespace)
	exec(`SELECT cxt_storage_repository_reconcile($1)`, repository)
	check("after a reconciliation")
	if err := fixture.readsBack(repo, first); err != nil {
		t.Fatal("the kept document no longer reads back", err)
	}

	// A stored report that names the first capture again counts it again,
	// with its tail.
	exec(`UPDATE anchored_sessions SET body=$2::jsonb WHERE repo_id=$1 AND session_id='kept-storage'`, string(repo), body(first, shared))
	settle()
	for _, hash := range []domain.ContentHash{first.Hash(), tail, shared.Hash()} {
		if got := counted(hash); got != all {
			t.Fatalf("named again, %s counts %v", hash, got)
		}
	}
	if got := totals(); got != before {
		t.Fatalf("named again, the space and repository hold %v, want %v", got, before)
	}

	// The maintenance settles a report kept before 0197 was applied.
	exec(`UPDATE anchored_sessions SET body=$2::jsonb WHERE repo_id=$1 AND session_id='kept-storage'`, string(repo), body(grown, shared))
	exec(`UPDATE anchored_session_replaced_reports SET storage_settled=false WHERE repo_id=$1 AND session_id='kept-storage'`, string(repo))
	for range 100 {
		if n, err := st.SettleNextKeptStorage(ctx, 1000); err != nil {
			t.Fatal(err)
		} else if n == 0 {
			break
		}
	}
	check("settled by the maintenance")

	// Deleting the kept document takes its row with it.
	if err := st.DeleteDoc(ctx, repo, first.Hash()); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM storage_kept_blobs WHERE repo_id=$1 AND kind='doc'`, string(repo)).Scan(&rows); err != nil || rows != 0 {
		t.Fatal("a deleted document is still listed", rows, err)
	}
	exec(`DELETE FROM anchored_session_replaced_reports WHERE repo_id=$1`, string(repo))
	exec(`DELETE FROM anchored_sessions WHERE repo_id=$1`, string(repo))
}
