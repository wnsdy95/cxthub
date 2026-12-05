//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

var replacedTestAt = time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC)

// replacedTestDoc stores a conversation document in the repository.
func replacedTestDoc(t *testing.T, ctx context.Context, st *PostgresStore, repo domain.ContentHash, text string) domain.ContentHash {
	t.Helper()
	doc := domain.SessionDoc{CIR: domain.CIRDocument{Envelope: domain.CIREnvelope{CIRVersion: "1", SourceProvider: domain.ProviderClaude, Fidelity: domain.FidelityFull},
		Events: []domain.CIREvent{{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: text}}}}}}
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := st.PutDoc(ctx, repo, doc); err != nil {
		t.Fatal(err)
	}
	return doc.Hash
}

// replacedTestReport is a kept report of the session at the revision given,
// naming the documents given, replaced at replacedTestAt and kept for the
// retention.
func replacedTestReport(t *testing.T, repo domain.ContentHash, id string, revision int64, docs ...domain.ContentHash) domain.AnchoredReplacedReport {
	t.Helper()
	session := replacedTestSession(t, repo, id, docs...)
	session.Revision = revision
	return domain.AnchoredReplacedReport{Session: session, ReplacedAt: replacedTestAt, ReplacedBy: revision + 1, DeleteAfter: replacedTestAt.Add(domain.AnchoredReplacedReportRetention)}
}

// replacedTestSession is a report of one segment whose conversation is one
// event in each document given.
func replacedTestSession(t *testing.T, repo domain.ContentHash, id string, docs ...domain.ContentHash) domain.AnchoredSession {
	t.Helper()
	session := anchoredStoreSession(t, repo, domain.ProviderClaude, id, "uploader-1", anchoredStoreSHA("a"))
	if len(docs) == 0 {
		return session
	}
	session.Body.Segments[0].Events = len(docs)
	session.Body.Content = &domain.AnchoredContent{Events: len(docs)}
	for _, doc := range docs {
		session.Body.Content.Parts = append(session.Body.Content.Parts, domain.AnchoredContentPart{Doc: doc, Events: 1})
	}
	session.Body = session.Body.Canonical()
	if err := session.Body.Validate(); err != nil {
		t.Fatal(err)
	}
	hash, err := session.Body.Hash()
	if err != nil {
		t.Fatal(err)
	}
	session.BodyHash = hash
	return session
}

// forgetReplacedPG takes the repository's kept reports out of the database
// when the test ends, so that no other test's purge meets them.
func forgetReplacedPG(t *testing.T, st *PostgresStore, repo domain.ContentHash) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := st.pool.Exec(ctx, `DELETE FROM anchored_session_replaced_reports WHERE repo_id=$1`, repo); err != nil {
			t.Errorf("removing the test's kept reports: %v", err)
		}
	})
}

// purgeReplacedPG runs the purge from the first repository on until it
// reaches repo, and says what it did there. Repositories of other tests are
// purged on the way; none is the repository of this test.
func purgeReplacedPG(t *testing.T, ctx context.Context, st *PostgresStore, now time.Time, repo domain.ContentHash) (domain.AnchoredReplacedPurge, bool) {
	t.Helper()
	var after domain.ContentHash
	for range 1000 {
		purge, err := st.PurgeNextReplacedAnchoredReports(ctx, now, after)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case purge.Repo == "":
			return domain.AnchoredReplacedPurge{}, false
		case purge.Repo == repo:
			return purge, true
		case purge.Repo <= after:
			t.Fatal("the purge went back", purge.Repo, after)
		}
		if !purge.Left {
			after = purge.Repo
		}
	}
	t.Fatal("the purge never ended")
	return domain.AnchoredReplacedPurge{}, false
}

func TestPGAnchoredReplacedReportKeepReadAndForget(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	forgetReplacedPG(t, st, repo)
	docOne, docTwo, docThree := domain.HashContent([]byte("kept one")), domain.HashContent([]byte("kept two")), domain.HashContent([]byte("kept three"))
	kept := replacedTestReport(t, repo, "session-1", 3, docOne, docTwo)
	archived := time.Date(2031, 1, 2, 9, 0, 0, 0, time.UTC)
	kept.Session.ArchivedAt, kept.Session.ArchivedBy = &archived, "maintainer-1"
	if err := st.KeepReplacedAnchoredReport(ctx, kept); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-1", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, kept) {
		t.Fatalf("kept report read back otherwise:\n got %+v\nwant %+v", got, kept)
	}
	// Keeping the same revision again replaces what was kept of it.
	kept.DeleteAfter = kept.DeleteAfter.Add(time.Hour)
	if err := st.KeepReplacedAnchoredReport(ctx, kept); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-1", 3); err != nil || !got.DeleteAfter.Equal(kept.DeleteAfter) {
		t.Fatal("keeping a revision again did not replace it", got.DeleteAfter, err)
	}
	for name, read := range map[string]func() error{
		"another revision": func() error {
			_, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-1", 2)
			return err
		},
		"another tool": func() error {
			_, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderCodex, "session-1", 3)
			return err
		},
	} {
		if err := read(); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "../escape", 3); !errors.Is(err, domain.ErrValidation) {
		t.Errorf("a key that is not one: %v", err)
	}
	if _, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-1", 0); !errors.Is(err, domain.ErrValidation) {
		t.Errorf("revision zero: %v", err)
	}
	// What cannot be a kept report is refused before it is stored.
	notLater, noTime, damaged := kept, kept, kept
	notLater.ReplacedBy = 3
	noTime.ReplacedAt = time.Time{}
	damaged.Session.BodyHash = domain.HashContent([]byte("another body"))
	for name, invalid := range map[string]domain.AnchoredReplacedReport{"replaced by itself": notLater, "no replacement time": noTime, "a body hash of another body": damaged} {
		if err := st.KeepReplacedAnchoredReport(ctx, invalid); err == nil {
			t.Errorf("%s was kept", name)
		}
	}

	// A kept report keeps the documents it names in use, as a stored report
	// does; nothing else names them here.
	for _, doc := range []domain.ContentHash{docOne, docTwo} {
		if used, err := st.AnchoredContentInUse(ctx, repo, doc); err != nil || !used {
			t.Fatalf("a document a kept report names is not in use: %v %v", used, err)
		}
	}
	if used, err := st.AnchoredContentInUse(ctx, repo, docThree); err != nil || used {
		t.Fatalf("a document nothing names is in use: %v %v", used, err)
	}
	other, err := st.PutRepo(ctx, domain.Repo{ID: domain.HashContent([]byte(t.Name() + "other" + time.Now().String()))})
	if err != nil {
		t.Fatal(err)
	}
	forgetReplacedPG(t, st, other.ID)
	if used, err := st.AnchoredContentInUse(ctx, other.ID, docOne); err != nil || used {
		t.Fatalf("a kept report of another repository keeps a document in use: %v %v", used, err)
	}

	// An earlier revision kept too, and another session's.
	if err := st.KeepReplacedAnchoredReport(ctx, replacedTestReport(t, repo, "session-1", 1, docTwo, docThree)); err != nil {
		t.Fatal(err)
	}
	if err := st.KeepReplacedAnchoredReport(ctx, replacedTestReport(t, repo, "session-2", 1, docOne)); err != nil {
		t.Fatal(err)
	}
	docs, err := st.ForgetReplacedAnchoredReports(ctx, repo, domain.ProviderClaude, "session-1")
	if err != nil {
		t.Fatal(err)
	}
	named := map[domain.ContentHash]int{}
	for _, doc := range docs {
		named[doc]++
	}
	if len(docs) != 3 || named[docOne] != 1 || named[docTwo] != 1 || named[docThree] != 1 {
		t.Fatal("forgetting did not name each document of the session's kept reports once", docs)
	}
	for _, revision := range []int64{1, 3} {
		if _, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-1", revision); !errors.Is(err, domain.ErrNotFound) {
			t.Fatal("a forgotten report is still kept", revision, err)
		}
	}
	if _, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-2", 1); err != nil {
		t.Fatal("forgetting one session forgot another", err)
	}
	if used, err := st.AnchoredContentInUse(ctx, repo, docTwo); err != nil || used {
		t.Fatalf("a document only forgotten reports named is still in use: %v %v", used, err)
	}
	if used, err := st.AnchoredContentInUse(ctx, repo, docOne); err != nil || !used {
		t.Fatalf("a document another kept report names is no longer in use: %v %v", used, err)
	}
	if docs, err := st.ForgetReplacedAnchoredReports(ctx, repo, domain.ProviderClaude, "session-1"); err != nil || len(docs) != 0 {
		t.Fatal("forgetting twice", docs, err)
	}
	if _, err := st.ForgetReplacedAnchoredReports(ctx, repo, domain.ProviderClaude, "../escape"); !errors.Is(err, domain.ErrValidation) {
		t.Errorf("forgetting a key that is not one: %v", err)
	}
}

func TestPGAnchoredReplacedReportPurge(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	forgetReplacedPG(t, st, repo)
	removeAnchoredSessionsPG(t, st, repo)
	onlyKept := replacedTestDoc(t, ctx, st, repo, "only the expired kept report names this")
	stored := replacedTestDoc(t, ctx, st, repo, "a stored report names this too")
	later := replacedTestDoc(t, ctx, st, repo, "a kept report that expires later names this too")
	// The stored report of another session.
	current := replacedTestSession(t, repo, "session-current", stored)
	if err := st.PutAnchoredSession(ctx, current); err != nil {
		t.Fatal(err)
	}
	first := replacedTestReport(t, repo, "session-1", 1, onlyKept, stored, later)
	second := replacedTestReport(t, repo, "session-2", 1, later)
	second.DeleteAfter = first.DeleteAfter.Add(30 * 24 * time.Hour)
	for _, kept := range []domain.AnchoredReplacedReport{first, second} {
		if err := st.KeepReplacedAnchoredReport(ctx, kept); err != nil {
			t.Fatal(err)
		}
	}
	held := func() map[domain.ContentHash]bool {
		t.Helper()
		docs, err := st.HasDocs(ctx, repo, []domain.ContentHash{onlyKept, stored, later})
		if err != nil {
			t.Fatal(err)
		}
		out := map[domain.ContentHash]bool{}
		for _, doc := range docs {
			out[doc] = true
		}
		return out
	}

	// Before the retention ends nothing is deleted.
	if purge, reached := purgeReplacedPG(t, ctx, st, first.DeleteAfter.Add(-time.Second), repo); reached {
		t.Fatal("a kept report was purged before its retention ended", purge)
	}
	if docs := held(); len(docs) != 3 {
		t.Fatal("a document was deleted before the retention ended", docs)
	}

	// Once it ends, the report goes, and of its documents the one nothing
	// else names.
	purge, reached := purgeReplacedPG(t, ctx, st, first.DeleteAfter, repo)
	if !reached || purge.Reports != 1 || purge.Documents != 1 || purge.Left {
		t.Fatal("the purge at the end of the retention", purge, reached)
	}
	if _, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-1", 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("the expired report is still kept", err)
	}
	if docs := held(); docs[onlyKept] || !docs[stored] || !docs[later] {
		t.Fatal("the purge deleted a document still named, or kept one nothing names", docs)
	}
	if _, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-2", 1); err != nil {
		t.Fatal("a report not yet expired was purged", err)
	}
	if got, err := st.GetAnchoredSession(ctx, repo, domain.ProviderClaude, "session-current"); err != nil || got.BodyHash != current.BodyHash {
		t.Fatal("the purge touched a stored report", err)
	}
	if purge, reached := purgeReplacedPG(t, ctx, st, first.DeleteAfter, repo); reached {
		t.Fatal("a repository with nothing expired was visited", purge)
	}

	// The later one ends in turn and takes its document with it.
	if purge, reached := purgeReplacedPG(t, ctx, st, second.DeleteAfter, repo); !reached || purge.Reports != 1 || purge.Documents != 1 || purge.Left {
		t.Fatal("the purge of the later report", purge, reached)
	}
	if docs := held(); len(docs) != 1 || !docs[stored] {
		t.Fatal("the documents left after both reports", docs)
	}

	// A document deleted by hand already is not counted again.
	gone := domain.HashContent([]byte("a document the repository no longer holds"))
	if err := st.KeepReplacedAnchoredReport(ctx, replacedTestReport(t, repo, "session-3", 1, gone)); err != nil {
		t.Fatal(err)
	}
	if purge, reached := purgeReplacedPG(t, ctx, st, first.DeleteAfter, repo); !reached || purge.Reports != 1 || purge.Documents != 0 {
		t.Fatal("a document the repository does not hold was counted", purge, reached)
	}

	// A repository with more expired reports than one call deletes says so,
	// and the next call deletes the rest.
	extra := anchoredReplacedPurgeLimit + 3
	for index := range extra {
		if err := st.KeepReplacedAnchoredReport(ctx, replacedTestReport(t, repo, fmt.Sprintf("session-many-%d", index), 1)); err != nil {
			t.Fatal(err)
		}
	}
	if purge, reached := purgeReplacedPG(t, ctx, st, first.DeleteAfter, repo); !reached || purge.Reports != anchoredReplacedPurgeLimit || !purge.Left {
		t.Fatal("the first call of a full repository", purge, reached)
	}
	if purge, reached := purgeReplacedPG(t, ctx, st, first.DeleteAfter, repo); !reached || purge.Reports != 3 || purge.Left {
		t.Fatal("the next call did not delete the rest", purge, reached)
	}
	if purge, reached := purgeReplacedPG(t, ctx, st, first.DeleteAfter, repo); reached {
		t.Fatal("a repository with nothing left was visited", purge)
	}

	// The cursor is passed: the repository is not visited again after it.
	if err := st.KeepReplacedAnchoredReport(ctx, replacedTestReport(t, repo, "session-4", 1)); err != nil {
		t.Fatal(err)
	}
	if purge, err := st.PurgeNextReplacedAnchoredReports(ctx, first.DeleteAfter, repo); err != nil || purge.Repo == repo || (purge.Repo != "" && purge.Repo <= repo) {
		t.Fatal("the purge visited a repository the cursor had passed", purge, err)
	}
	if purge, err := st.PurgeNextReplacedAnchoredReports(ctx, first.DeleteAfter, "not a hash"); err == nil || purge.Repo != "" {
		t.Fatal("a cursor that is not a repository", purge, err)
	}
}

// The table keeps the promises for a writer that skips the application, and
// goes with its repository.
func TestPGAnchoredReplacedReportTableConstraints(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	forgetReplacedPG(t, st, repo)
	insert := `INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,
 archived_at,archived_by,replaced_at,replaced_by,delete_after) VALUES($1,$2,$3,$4,$5,'{}',$6,now(),now(),$7,$8,$9,$10,$11)`
	hash := string(domain.HashContent([]byte("body")))
	at := replacedTestAt
	row := func(change func([]any)) []any {
		args := []any{repo, "claude", "session-1", 2, "uploader-1", hash, nil, "", at, 3, at.Add(time.Hour)}
		if change != nil {
			change(args)
		}
		return args
	}
	if _, err := st.pool.Exec(ctx, insert, row(nil)...); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]any{
		"the same revision twice":             row(nil),
		"another tool":                        row(func(a []any) { a[1], a[3] = "other", 4 }),
		"an identifier that is a path":        row(func(a []any) { a[2] = "../escape" }),
		"revision zero":                       row(func(a []any) { a[3], a[9] = 0, 1 }),
		"no uploader":                         row(func(a []any) { a[3], a[4] = 5, " " }),
		"a body hash that is not one":         row(func(a []any) { a[3], a[5] = 6, "sha256:XYZ" }),
		"an archive time without the account": row(func(a []any) { a[3], a[6] = 7, at }),
		"an archive account without the time": row(func(a []any) { a[3], a[7] = 8, "maintainer-1" }),
		"replaced by itself":                  row(func(a []any) { a[3], a[9] = 9, 9 }),
		"replaced by an earlier revision":     row(func(a []any) { a[3], a[9] = 10, 4 }),
		"deleted as it is replaced":           row(func(a []any) { a[3], a[10] = 11, at }),
		"a repository that does not exist":    row(func(a []any) { a[0] = domain.HashContent([]byte("no such repository")) }),
	} {
		if _, err := st.pool.Exec(ctx, insert, args...); err == nil {
			t.Errorf("%s was accepted by the table", name)
		}
	}
	gone, err := st.PutRepo(ctx, domain.Repo{ID: domain.HashContent([]byte(t.Name() + "gone" + time.Now().String()))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, insert, row(func(a []any) { a[0] = gone.ID })...); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `DELETE FROM repos WHERE id=$1`, gone.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM anchored_session_replaced_reports WHERE repo_id=$1`, gone.ID).Scan(&left); err != nil || left != 0 {
		t.Fatal("kept reports outlived their repository", left, err)
	}
}
