//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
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
// naming the documents given, replaced at replacedTestAt.
func replacedTestReport(t *testing.T, repo domain.ContentHash, id string, revision int64, docs ...domain.ContentHash) domain.AnchoredReplacedReport {
	t.Helper()
	session := replacedTestSession(t, repo, id, docs...)
	session.Revision = revision
	return domain.AnchoredReplacedReport{Session: session, ReplacedAt: replacedTestAt, ReplacedBy: revision + 1}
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
	kept.ReplacedAt, kept.ReplacedBy = kept.ReplacedAt.Add(time.Hour), kept.ReplacedBy+1
	if err := st.KeepReplacedAnchoredReport(ctx, kept); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-1", 3); err != nil || !got.ReplacedAt.Equal(kept.ReplacedAt) || got.ReplacedBy != kept.ReplacedBy {
		t.Fatal("keeping a revision again did not replace it", got.ReplacedAt, got.ReplacedBy, err)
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

// replacedRetentionPG is a repository of the test's own that belongs to a
// CXTHub repository with no retention period, as a new one has.
func replacedRetentionPG(t *testing.T, ctx context.Context, st *PostgresStore) (domain.Repository, domain.ContentHash) {
	t.Helper()
	owner := domain.User{ID: domain.NewID("user_"), Email: "retention@example.test", Name: "Synthetic retention owner", Username: domain.NewID("retention")}
	if err := st.UpsertUser(ctx, owner); err != nil {
		t.Fatal(err)
	}
	record := domain.Repository{ID: domain.NewID("ws_"), OwnerID: owner.ID, OwnerUsername: owner.Username, Name: "Synthetic retention", Slug: "retention", Visibility: domain.VisibilityPrivate}
	if err := st.CreateRepository(ctx, record); err != nil {
		t.Fatal(err)
	}
	repo := domain.HashContent([]byte(record.ID))
	if _, err := st.PutRepo(ctx, domain.Repo{ID: repo, RepositoryID: record.ID}); err != nil {
		t.Fatal(err)
	}
	record, err := st.GetRepository(ctx, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if record.ReplacedReportRetentionDays != 0 {
		t.Fatal("a new repository has a retention period", record.ReplacedReportRetentionDays)
	}
	forgetReplacedPG(t, st, repo)
	return record, repo
}

// setReplacedRetentionPG sets the retention period of the repository, in
// days; 0 removes it.
func setReplacedRetentionPG(t *testing.T, ctx context.Context, st *PostgresStore, record domain.Repository, days int) domain.Repository {
	t.Helper()
	record.ReplacedReportRetentionDays = days
	if err := st.CreateRepository(ctx, record); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetRepository(ctx, record.ID)
	if err != nil || got.ReplacedReportRetentionDays != days {
		t.Fatal("the retention period read back", got.ReplacedReportRetentionDays, days, err)
	}
	var stored *int
	if err := st.pool.QueryRow(ctx, `SELECT replaced_report_retention_days FROM repositories WHERE id=$1`, record.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if (days == 0) != (stored == nil) || (stored != nil && *stored != days) {
		t.Fatal("no retention period is not stored as NULL", stored, days)
	}
	return got
}

func TestPGAnchoredReplacedReportPurge(t *testing.T) {
	st, ctx, _ := sessionArchivePG(t)
	record, repo := replacedRetentionPG(t, ctx, st)
	removeAnchoredSessionsPG(t, st, repo)
	day := 24 * time.Hour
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
	second.ReplacedAt = first.ReplacedAt.Add(30 * day)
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

	// With no retention period, the default, nothing is ever deleted.
	if purge, reached := purgeReplacedPG(t, ctx, st, first.ReplacedAt.Add(100*365*day), repo); reached {
		t.Fatal("a kept report was purged in a repository with no retention period", purge)
	}
	if docs := held(); len(docs) != 3 {
		t.Fatal("a document was deleted with no retention period", docs)
	}

	// With a period of 10 days, before it ends nothing is deleted.
	record = setReplacedRetentionPG(t, ctx, st, record, 10)
	if purge, reached := purgeReplacedPG(t, ctx, st, first.ReplacedAt.Add(10*day-time.Second), repo); reached {
		t.Fatal("a kept report was purged before the retention period ended", purge)
	}
	if docs := held(); len(docs) != 3 {
		t.Fatal("a document was deleted before the retention period ended", docs)
	}

	// Once it ends, only the older report goes, and of its documents the one
	// nothing else names.
	now := second.ReplacedAt.Add(day)
	purge, reached := purgeReplacedPG(t, ctx, st, now, repo)
	if !reached || purge.Reports != 1 || purge.Documents != 1 || purge.Left {
		t.Fatal("the purge at the end of the retention period", purge, reached)
	}
	if _, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-1", 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("the expired report is still kept", err)
	}
	if docs := held(); docs[onlyKept] || !docs[stored] || !docs[later] {
		t.Fatal("the purge deleted a document still named, or kept one nothing names", docs)
	}
	if _, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-2", 1); err != nil {
		t.Fatal("a report within the retention period was purged", err)
	}
	if got, err := st.GetAnchoredSession(ctx, repo, domain.ProviderClaude, "session-current"); err != nil || got.BodyHash != current.BodyHash {
		t.Fatal("the purge touched a stored report", err)
	}
	if purge, reached := purgeReplacedPG(t, ctx, st, now, repo); reached {
		t.Fatal("a repository with nothing expired was visited", purge)
	}

	// Removing the period keeps the later report however late it is.
	record = setReplacedRetentionPG(t, ctx, st, record, 0)
	if purge, reached := purgeReplacedPG(t, ctx, st, now.Add(365*day), repo); reached {
		t.Fatal("the purge went on after the retention period was removed", purge)
	}

	// A shorter period applies at the next pass: the later report, replaced
	// one day ago, goes with a period of one day and takes its document.
	record = setReplacedRetentionPG(t, ctx, st, record, 1)
	if purge, reached := purgeReplacedPG(t, ctx, st, now, repo); !reached || purge.Reports != 1 || purge.Documents != 1 || purge.Left {
		t.Fatal("the purge after the period was shortened", purge, reached)
	}
	if docs := held(); len(docs) != 1 || !docs[stored] {
		t.Fatal("the documents left after both reports", docs)
	}

	// A document deleted by hand already is not counted again.
	gone := domain.HashContent([]byte("a document the repository no longer holds"))
	if err := st.KeepReplacedAnchoredReport(ctx, replacedTestReport(t, repo, "session-3", 1, gone)); err != nil {
		t.Fatal(err)
	}
	if purge, reached := purgeReplacedPG(t, ctx, st, now, repo); !reached || purge.Reports != 1 || purge.Documents != 0 {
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
	if purge, reached := purgeReplacedPG(t, ctx, st, now, repo); !reached || purge.Reports != anchoredReplacedPurgeLimit || !purge.Left {
		t.Fatal("the first call of a full repository", purge, reached)
	}
	if purge, reached := purgeReplacedPG(t, ctx, st, now, repo); !reached || purge.Reports != 3 || purge.Left {
		t.Fatal("the next call did not delete the rest", purge, reached)
	}
	if purge, reached := purgeReplacedPG(t, ctx, st, now, repo); reached {
		t.Fatal("a repository with nothing left was visited", purge)
	}

	// The cursor is passed: the repository is not visited again after it.
	if err := st.KeepReplacedAnchoredReport(ctx, replacedTestReport(t, repo, "session-4", 1)); err != nil {
		t.Fatal(err)
	}
	if purge, err := st.PurgeNextReplacedAnchoredReports(ctx, now, repo); err != nil || purge.Repo == repo || (purge.Repo != "" && purge.Repo <= repo) {
		t.Fatal("the purge visited a repository the cursor had passed", purge, err)
	}
	if purge, err := st.PurgeNextReplacedAnchoredReports(ctx, now, "not a hash"); err == nil || purge.Repo != "" {
		t.Fatal("a cursor that is not a repository", purge, err)
	}
}

// A repository that belongs to no CXTHub repository has no retention period:
// its kept reports stay.
func TestPGAnchoredReplacedReportPurgeKeepsWithoutARepository(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	forgetReplacedPG(t, st, repo)
	if err := st.KeepReplacedAnchoredReport(ctx, replacedTestReport(t, repo, "session-1", 1)); err != nil {
		t.Fatal(err)
	}
	if purge, reached := purgeReplacedPG(t, ctx, st, replacedTestAt.Add(100*365*24*time.Hour), repo); reached {
		t.Fatal("a kept report of a repository with no CXTHub repository was purged", purge)
	}
}

// The column takes no period out of range, for a writer that skips the
// application as for one that does not.
func TestPGReplacedReportRetentionColumn(t *testing.T) {
	st, ctx, _ := sessionArchivePG(t)
	record, _ := replacedRetentionPG(t, ctx, st)
	for _, days := range []int{0, -1, domain.MaxReplacedReportRetentionDays + 1} {
		if _, err := st.pool.Exec(ctx, `UPDATE repositories SET replaced_report_retention_days=$2 WHERE id=$1`, record.ID, days); err == nil {
			t.Errorf("the table took a period of %d days", days)
		}
	}
	for _, days := range []int{-1, domain.MaxReplacedReportRetentionDays + 1} {
		invalid := record
		invalid.ReplacedReportRetentionDays = days
		if err := st.CreateRepository(ctx, invalid); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("the store took a period of %d days: %v", days, err)
		}
	}
	setReplacedRetentionPG(t, ctx, st, record, domain.MaxReplacedReportRetentionDays)
}

// The table keeps the promises for a writer that skips the application, and
// goes with its repository.
func TestPGAnchoredReplacedReportTableConstraints(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	forgetReplacedPG(t, st, repo)
	insert := `INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,
 archived_at,archived_by,replaced_at,replaced_by) VALUES($1,$2,$3,$4,$5,'{}',$6,now(),now(),$7,$8,$9,$10)`
	hash := string(domain.HashContent([]byte("body")))
	at := replacedTestAt
	row := func(change func([]any)) []any {
		args := []any{repo, "claude", "session-1", 2, "uploader-1", hash, nil, "", at, 3}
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

// In a large repository the purge goes on within the time a visit has: it
// reads every report of the repository once per kept report rather than
// once per document, and one call deletes at most
// anchoredReplacedPurgeDocuments documents and commits, so a kept report
// that names more is finished by the next calls. The repository holds 1,000
// stored reports of 120 parts each (about 13 KB of JSON) and a kept report
// of 600 documents, 40 of which a stored report still names.
func TestPGAnchoredReplacedReportPurgeOfALargeRepository(t *testing.T) {
	st, ctx, _ := sessionArchivePG(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)
	record, repo := replacedRetentionPG(t, ctx, st)
	removeAnchoredSessionsPG(t, st, repo)
	const keptDocs, sharedDocs, storedReports, partsEach = 600, 40, 1000, 120
	var docs []domain.ContentHash
	for index := range keptDocs {
		docs = append(docs, replacedTestDoc(t, ctx, st, repo, fmt.Sprintf("kept document %d of %s", index, repo)))
	}
	// The stored reports name documents the repository does not hold, 120
	// each; the first also names 40 of the kept report's documents.
	for index := range storedReports {
		named := make([]domain.ContentHash, 0, partsEach)
		if index == 0 {
			named = append(named, docs[:sharedDocs]...)
		}
		for part := len(named); part < partsEach; part++ {
			named = append(named, domain.HashContent([]byte(fmt.Sprintf("stored %d part %d", index, part))))
		}
		if err := st.PutAnchoredSession(ctx, replacedTestSession(t, repo, fmt.Sprintf("stored-%d", index), named...)); err != nil {
			t.Fatal(err)
		}
	}
	var bodyBytes int
	if err := st.pool.QueryRow(ctx, `SELECT avg(pg_column_size(body))::int FROM anchored_sessions WHERE repo_id=$1`, repo).Scan(&bodyBytes); err != nil {
		t.Fatal(err)
	}
	if bodyBytes < 4_000 {
		t.Fatal("the stored reports are smaller than meant", bodyBytes)
	}
	kept := replacedTestReport(t, repo, "session-large", 1, docs...)
	if err := st.KeepReplacedAnchoredReport(ctx, kept); err != nil {
		t.Fatal(err)
	}
	setReplacedRetentionPG(t, ctx, st, record, 1)
	now := kept.ReplacedAt.Add(2 * 24 * time.Hour)

	deleted, calls := 0, 0
	for {
		calls++
		started := time.Now()
		purge, reached := purgeReplacedPG(t, ctx, st, now, repo)
		took := time.Since(started)
		t.Logf("call %d: %d report(s), %d document(s), more due: %v, in %s (stored bodies average %d bytes)", calls, purge.Reports, purge.Documents, purge.Left, took, bodyBytes)
		if took > 20*time.Second {
			t.Fatal("one call took longer than a visit may", took)
		}
		if !reached {
			break
		}
		if purge.Documents > anchoredReplacedPurgeDocuments {
			t.Fatal("one call deleted more documents than its budget", purge.Documents)
		}
		deleted += purge.Documents
		if calls > 10 {
			t.Fatal("the purge does not end")
		}
		if purge.Reports == 0 && !purge.Left {
			t.Fatal("a call that left the report did not say more is due", purge)
		}
	}
	if calls != 4 || deleted != keptDocs-sharedDocs {
		t.Fatal("the calls and documents of the purge", calls, deleted)
	}
	if _, err := st.GetReplacedAnchoredReport(ctx, repo, domain.ProviderClaude, "session-large", 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("the kept report is still kept", err)
	}
	held, err := st.HasDocs(ctx, repo, docs)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != sharedDocs {
		t.Fatal("the documents left are not those a stored report names", len(held))
	}
	for _, doc := range held {
		if !slices.Contains(docs[:sharedDocs], doc) {
			t.Fatal("a document no stored report names was left", doc)
		}
	}
}
