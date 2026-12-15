//go:build postgres

package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A public repository counts nothing in its space's storage (migration
// 0204), only in its own account. Made public, what only it holds leaves the
// space's sum, in one ledger row; a document it shares with a private
// repository of the space still counts once. What a public repository
// stores later does not count in the space, a reconciliation agrees, and
// made private again it counts again. A space whose limit a repository made
// private passes does not refuse the change: it refuses the uploads that
// grow it, the public repository's excepted.
func TestPGPublicRepositoryLeavesItsSpaceSum(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	f.ids.SetRepositoryStoragePolicy(storeRepositoryPolicy{f.st})
	owner, personal := billingStoreUser(t, f.ids, "public-space")
	setVisibility := func(id string, v domain.Visibility) {
		t.Helper()
		if _, err := f.ids.UpdateRepositorySettings(ctx, owner.ID, id, RepositoryPatch{Visibility: &v}); err != nil {
			t.Fatal(err)
		}
	}
	x, err := f.ids.CreateRepository(ctx, owner, "kept-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	y, err := f.ids.CreateRepository(ctx, owner, "open-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	a, b := f.bind(x.ID), f.bind(y.ID)
	shared := strings.Repeat("shared by both ", 40)
	own := strings.Repeat("only the open one ", 30)
	sharedHash := f.blob(shared, a, b)
	f.blob(own, b)
	f.must(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
		VALUES ($1,'claude','s-public-space',$2,$3::jsonb,$4,1,now(),now())`, string(b), owner.ID, repositoryStorageSession, "sha256:"+strings.Repeat("c", 64))
	n, m := int64(len(shared)), int64(len(own))
	session := f.bytes(`SELECT octet_length(body::text) FROM anchored_sessions WHERE repo_id=$1`, string(b))
	if f.space(personal.ID) != n+m+session || f.repository(y.ID) != n+m+session {
		t.Fatalf("private: space %d, repository %d, want %d", f.space(personal.ID), f.repository(y.ID), n+m+session)
	}

	setVisibility(y.ID, domain.VisibilityPublic)
	if f.space(personal.ID) != n || f.repository(y.ID) != n+m+session || f.repository(x.ID) != n {
		t.Fatalf("public: space %d (want %d), open %d, kept %d", f.space(personal.ID), n, f.repository(y.ID), f.repository(x.ID))
	}
	var rows int64
	var delta int64
	if err := f.db.QueryRow(ctx, `SELECT count(*), coalesce(sum(delta_bytes),0) FROM storage_usage_ledger WHERE namespace_id=$1 AND reason='visibility.changed' AND object_key=$2`,
		personal.ID, "repository:"+y.ID+";objects=2").Scan(&rows, &delta); err != nil || rows != 1 || delta != -(m+session) {
		t.Fatalf("the ledger of the change: %d rows, %d bytes (%v)", rows, delta, err)
	}

	// What the public repository stores later counts in its own account
	// only; a reconciliation finds the same.
	later := strings.Repeat("stored while public ", 20)
	f.blob(later, b)
	f.must(`INSERT INTO anchored_notes(repo_id,id,author,target_kind,created_at,body) VALUES ($1,$2,$3,'commit',now(),'{"text":"a public note"}'::jsonb)`,
		string(b), "note_"+strings.Repeat("d", 32), owner.ID)
	note := f.bytes(`SELECT octet_length(body::text) FROM anchored_notes WHERE repo_id=$1`, string(b))
	f.must(`UPDATE anchored_sessions SET body=jsonb_set(body,'{records}','300') WHERE repo_id=$1`, string(b))
	session = f.bytes(`SELECT octet_length(body::text) FROM anchored_sessions WHERE repo_id=$1`, string(b))
	k := int64(len(later))
	all := n + m + k + session + note
	if f.space(personal.ID) != n || f.repository(y.ID) != all {
		t.Fatalf("stored while public: space %d (want %d), open %d (want %d)", f.space(personal.ID), n, f.repository(y.ID), all)
	}
	f.must(`SELECT cxt_storage_reconcile($1)`, personal.ID)
	if f.space(personal.ID) != n {
		t.Fatalf("a reconciliation counts the public repository: space %d", f.space(personal.ID))
	}

	// A plan on the space that holds what the private repository holds and
	// a little more. The public repository's uploads are not its business,
	// and its settings show the repository's own count with no limit.
	// (The operator's plan covers the private repository: no limit of its
	// own, as billing puts it.)
	f.must(`UPDATE storage_accounts SET plan='team', included_bytes=$2 WHERE namespace_id=$1`, personal.ID, n+1)
	f.must(`UPDATE storage_repository_accounts SET plan=NULL, included_bytes=0 WHERE repository_id=$1`, x.ID)
	for name, repo := range map[string]domain.ContentHash{"private": a, "public": b} {
		if err := f.ids.RequireStorageWritable(ctx, repo); err != nil {
			t.Fatalf("the %s repository of a space within its limit: %v", name, err)
		}
	}
	if got, err := f.st.RepositoryStorage(ctx, y.ID); err != nil || got.Scope != domain.RepositoryStorageUnlimited || got.CurrentBytes != all || got.LimitBytes != 0 {
		t.Fatalf("the public repository's storage: %+v (%v)", got, err)
	}
	if got, err := f.st.RepositoryStorage(ctx, x.ID); err != nil || got.Scope != domain.RepositoryStorageShared || got.CurrentBytes != n || got.LimitBytes != n+1 {
		t.Fatalf("the private repository's storage: %+v (%v)", got, err)
	}

	// Made private, it counts again, past the space's limit: the change is
	// made, and the space takes no upload that grows it, the other
	// repository's included.
	setVisibility(y.ID, domain.VisibilityPrivate)
	if f.space(personal.ID) != all {
		t.Fatalf("private again: space %d, want %d", f.space(personal.ID), all)
	}
	for name, repo := range map[string]domain.ContentHash{"kept": a, "made private": b} {
		if err := f.ids.RequireStorageWritable(ctx, repo); !errors.Is(err, domain.ErrStorageLimit) {
			t.Fatalf("the %s repository of a space past its limit: %v", name, err)
		}
	}
	// Public again, the space is within its limit; a document that only the
	// public repository still holds leaves the space's sum.
	setVisibility(y.ID, domain.VisibilityPublic)
	if f.space(personal.ID) != n {
		t.Fatalf("public again: space %d, want %d", f.space(personal.ID), n)
	}
	if err := f.ids.RequireStorageWritable(ctx, a); err != nil {
		t.Fatalf("within its limit again: %v", err)
	}
	f.must(`DELETE FROM repo_blobs WHERE repo_id=$1 AND hash=$2`, string(a), sharedHash)
	if f.space(personal.ID) != 0 || f.repository(y.ID) != all {
		t.Fatalf("the shared document left with the private repository: space %d, open %d", f.space(personal.ID), f.repository(y.ID))
	}
	if off := f.bytes(`SELECT count(*) FROM storage_accounts a WHERE a.namespace_id=$1
		AND a.current_bytes<>(SELECT coalesce(sum(bytes),0) FROM storage_usage_objects u WHERE u.namespace_id=a.namespace_id)`, personal.ID); off != 0 {
		t.Fatal("the space's account is not the sum of its objects")
	}
}
