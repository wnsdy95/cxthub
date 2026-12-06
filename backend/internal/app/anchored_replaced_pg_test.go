//go:build postgres

package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app/systemmaintenance"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// replacedPG is a repository with one member who reports sessions, and the
// helpers to store a conversation document and a report naming it.
type replacedPG struct {
	t       *testing.T
	service *Service
	storage *store.PostgresStore
	repo    domain.ContentHash
	member  context.Context
	suffix  string
	// identity changes the repository's settings; owner manages the
	// repository, memberID only reports sessions in it.
	identity   *IdentityService
	repository string
	owner      string
	memberID   string
}

func newReplacedPG(t *testing.T) *replacedPG {
	t.Helper()
	service, storage, repo := remoteGitPG(t)
	ctx := systemTestContext()
	suffix := domain.NewID("")[:10]
	users := map[string]string{}
	for _, name := range []string{"owner", "member"} {
		user := domain.User{ID: domain.NewID("u_"), Username: name + "-" + suffix, Email: name + suffix + "@example.test", Name: "Test"}
		if err := storage.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
		users[name] = user.ID
	}
	repository := domain.Repository{ID: domain.NewID("ws_"), Name: "replaced-" + suffix, OwnerID: users["owner"], Visibility: domain.VisibilityPrivate, CreatedAt: time.Now().UTC()}
	if err := storage.CreateRepository(ctx, repository); err != nil {
		t.Fatal(err)
	}
	if err := storage.AddMember(ctx, domain.Membership{RepositoryID: repository.ID, UserID: users["member"], Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	current, err := storage.GetRepo(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	current.RepositoryID = repository.ID
	if _, err := storage.PutRepo(ctx, current); err != nil {
		t.Fatal(err)
	}
	return &replacedPG{t: t, service: service, storage: storage, repo: repo, member: anchoredActor(users["member"]), suffix: suffix,
		identity: NewIdentityService(nil, storage), repository: repository.ID, owner: users["owner"], memberID: users["member"]}
}

// document stores a conversation of one event per text.
func (f *replacedPG) document(texts ...string) domain.ContentHash {
	f.t.Helper()
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "1", "claude"
	for index, text := range texts {
		doc.CIR.Events = append(doc.CIR.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: text + " " + f.suffix}}})
	}
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		f.t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := f.storage.PutDoc(systemTestContext(), f.repo, doc); err != nil {
		f.t.Fatal(err)
	}
	return doc.Hash
}

// report is a report of records records, first to last, whose one segment
// is the whole conversation in doc.
func (f *replacedPG) report(doc domain.ContentHash, first, last string, records int) domain.AnchoredSessionBody {
	return domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: records,
		Content: &domain.AnchoredContent{Events: records, Parts: []domain.AnchoredContentPart{{Doc: doc, Events: records}}},
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: first, Last: last, FirstOrdinal: 0, LastOrdinal: records - 1, FirstEvent: 0, Events: records},
			Commits: []domain.AnchoredCommit{{SHA: anchoredTestSHA("a"), Rule: domain.AnchoredLinkPrintedNumber}}}},
	}
}

func (f *replacedPG) put(body domain.AnchoredSessionBody) domain.AnchoredSessionReceipt {
	f.t.Helper()
	receipt, err := f.service.PutAnchoredSession(f.member, f.repo, domain.ProviderClaude, "session-1", body)
	if err != nil {
		f.t.Fatal(err)
	}
	return receipt
}

func (f *replacedPG) stored(doc domain.ContentHash) bool {
	f.t.Helper()
	have, err := f.storage.HasDocs(systemTestContext(), f.repo, []domain.ContentHash{doc})
	if err != nil {
		f.t.Fatal(err)
	}
	return len(have) == 1
}

func (f *replacedPG) kept(revision int64) (domain.AnchoredReplacedReport, bool) {
	f.t.Helper()
	kept, err := f.storage.GetReplacedAnchoredReport(systemTestContext(), f.repo, domain.ProviderClaude, "session-1", revision)
	if errors.Is(err, domain.ErrNotFound) {
		return kept, false
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return kept, true
}

// found says whether the member's search finds the query in the session.
func (f *replacedPG) found(query string) bool {
	f.t.Helper()
	var result domain.AnchoredSearchResult
	var err error
	for range 5 {
		if result, err = f.service.SearchAnchored(f.member, f.repo, query); err != nil {
			f.t.Fatal(err)
		}
		if !result.Truncated {
			break
		}
	}
	return len(result.Hits) > 0
}

// A report that drops records is taken, and the report it replaces is kept
// with its conversation; nobody reads them, and a replacement that drops
// nothing still deletes at once what it no longer names.
func TestPGReplacementThatDropsRecordsKeepsTheEarlierReport(t *testing.T) {
	f := newReplacedPG(t)
	ctx := systemTestContext()

	// The session grows: the earlier document goes at once, and nothing is
	// kept.
	grown := f.document("Plan the parser.", "Planned.")
	full := f.document("Plan the parser.", "Planned.", "Write the tokenizer.")
	f.put(f.report(grown, "m1", "m2", 2))
	if receipt := f.put(f.report(full, "m1", "m3", 3)); receipt.Revision != 2 {
		t.Fatal("the grown report", receipt)
	}
	if f.stored(grown) || !f.stored(full) {
		t.Fatal("a replacement that drops nothing kept the earlier document", f.stored(grown), f.stored(full))
	}
	if _, kept := f.kept(1); kept {
		t.Fatal("a replacement that drops nothing kept the earlier report")
	}

	// A CLI that read the session only in part sends fewer records, and
	// another document.
	before := time.Now().UTC()
	partial := f.document("Write the tokenizer.")
	if receipt := f.put(f.report(partial, "m3", "m3", 1)); receipt.Revision != 3 || !receipt.Changed {
		t.Fatal("the report that drops records was not taken", receipt)
	}
	kept, ok := f.kept(2)
	if !ok {
		t.Fatal("the report that was replaced is not kept")
	}
	if kept.ReplacedBy != 3 || kept.ReplacedAt.Before(before.Add(-time.Second)) || kept.ReplacedAt.After(time.Now().Add(time.Second)) {
		t.Fatal("what the kept report says", kept.ReplacedBy, kept.ReplacedAt)
	}
	if docs := kept.Session.Body.Content.Docs(); kept.Session.Revision != 2 || kept.Session.Body.Records != 3 || len(docs) != 1 || docs[0] != full {
		t.Fatal("the kept report is not the one replaced", kept.Session.Revision, kept.Session.Body.Records, docs)
	}
	if !f.stored(full) || !f.stored(partial) {
		t.Fatal("the conversation of the kept report was deleted")
	}
	if used, err := f.storage.AnchoredContentInUse(ctx, f.repo, full); err != nil || !used {
		t.Fatal("the kept document is not in use", used, err)
	}
	// What only the kept report holds does not count toward the
	// repository's storage (migration 0197).
	held := func() int64 {
		t.Helper()
		storage, err := f.storage.RepositoryStorage(ctx, f.repository)
		if err != nil {
			t.Fatal(err)
		}
		return storage.RepositoryBytes
	}
	whileKept := held()

	// The session reads as the report now stored says, and nothing reads
	// the kept one.
	session, err := f.service.GetAnchoredSession(f.member, f.repo, domain.ProviderClaude, "session-1")
	if err != nil || session.Revision != 3 || session.Body.Records != 1 {
		t.Fatal("the stored report", session.Revision, session.Body.Records, err)
	}
	access, err := f.service.AnchoredSessionContentAccess(f.member, f.repo, domain.ProviderClaude, "session-1")
	if err != nil || len(access.Parts) != 1 || access.Parts[0].Doc != partial || access.Events != 1 {
		t.Fatal("what the session's conversation reads", access, err)
	}
	if !f.found("tokenizer") || f.found("planned") {
		t.Fatal("the search reads otherwise than the stored report", f.found("tokenizer"), f.found("planned"))
	}

	// A later report may name the kept document again: it is still held.
	// It holds every record of the report it replaces, so that one is not
	// kept, and its document, which nothing names any more, goes at once.
	if receipt := f.put(f.report(full, "m1", "m3", 3)); receipt.Revision != 4 {
		t.Fatal("the report naming the kept document again", receipt)
	}
	if _, ok := f.kept(3); ok || f.stored(partial) {
		t.Fatal("a report whose records the next one holds was kept", f.stored(partial))
	}
	if _, ok := f.kept(2); !ok || !f.stored(full) {
		t.Fatal("a document still named was deleted")
	}
	if named := held(); named <= whileKept {
		t.Fatal("the kept document does not count again once a stored report names it", whileKept, named)
	}

	// A second session drops records too: its kept report is its own.
	other, otherPartial := f.document("Another session.", "It goes on."), f.document("It goes on.")
	if _, err := f.service.PutAnchoredSession(f.member, f.repo, domain.ProviderCodex, "session-2", f.report(other, "o1", "o2", 2)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.PutAnchoredSession(f.member, f.repo, domain.ProviderCodex, "session-2", f.report(otherPartial, "o2", "o2", 1)); err != nil {
		t.Fatal(err)
	}

	// Removing the first session takes its kept reports with it, and every
	// document only they named; the second session's stay.
	if _, err := f.service.RemoveAnchoredSession(f.member, f.repo, domain.ProviderClaude, "session-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.kept(2); ok {
		t.Fatal("the kept report of the removed session is still kept")
	}
	if f.stored(full) {
		t.Fatal("the document of the removed session is still stored")
	}
	if _, err := f.storage.GetReplacedAnchoredReport(ctx, f.repo, domain.ProviderCodex, "session-2", 1); err != nil || !f.stored(other) || !f.stored(otherPartial) {
		t.Fatal("removing one session took another's kept report or documents", err, f.stored(other), f.stored(otherPartial))
	}
}

// shiftedReplacedStore runs the purge as if the time were later.
type shiftedReplacedStore struct {
	*store.PostgresStore
	by time.Duration
}

func (shifted shiftedReplacedStore) PurgeNextReplacedAnchoredReports(ctx context.Context, now time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
	return shifted.PostgresStore.PurgeNextReplacedAnchoredReports(ctx, now.Add(shifted.by), after)
}

// setRetention sets the repository's retention period as the actor given.
func (f *replacedPG) setRetention(actor string, days int) error {
	f.t.Helper()
	record, err := f.identity.UpdateRepositorySettings(systemTestContext(), actor, f.repository, RepositoryPatch{ReplacedReportRetentionDays: &days})
	if err == nil && record.ReplacedReportRetentionDays != days {
		f.t.Fatal("the retention period the update returned", record.ReplacedReportRetentionDays, days)
	}
	return err
}

// purge runs the maintenance as if the time were by later, until it has
// visited every repository due.
func (f *replacedPG) purge(by time.Duration) {
	f.t.Helper()
	worker, err := systemmaintenance.NewReplaced(systemmaintenance.ReplacedConfig{Profile: systemmaintenance.Complete, Store: shiftedReplacedStore{PostgresStore: f.storage, by: by}})
	if err != nil {
		f.t.Fatal(err)
	}
	// Other tests' repositories may be due too; a tick visits sixteen.
	for range 20 {
		visited, err := worker.Process(systemTestContext())
		if err != nil {
			f.t.Fatal(err)
		}
		if visited == 0 {
			return
		}
	}
}

// By default the server keeps a replaced report with no time limit. Once a
// manager sets a retention period, the next maintenance run deletes the kept
// reports older than it, and the documents nothing else names; a change of
// the period applies at the next run.
func TestPGMaintenanceDeletesAKeptReportAfterTheRetentionPeriod(t *testing.T) {
	f := newReplacedPG(t)
	day := 24 * time.Hour
	partial := f.document("Plan the parser.")
	only := f.document("Plan the parser.", "Planned.", "Write it.")
	f.put(f.report(only, "m1", "m3", 3))
	// A file begun anew: the report starts at another record.
	f.put(f.report(partial, "n1", "n1", 1))
	if _, ok := f.kept(1); !ok {
		t.Fatal("the replaced report was not kept")
	}

	// No period: kept however late it is.
	f.purge(100 * 365 * day)
	if _, ok := f.kept(1); !ok || !f.stored(only) {
		t.Fatal("the kept report or its document went with no retention period")
	}

	// A period of 30 days: kept before it ends.
	if err := f.setRetention(f.owner, 30); err != nil {
		t.Fatal(err)
	}
	f.purge(30*day - time.Hour)
	if _, ok := f.kept(1); !ok || !f.stored(only) {
		t.Fatal("the kept report or its document went before the retention period ended")
	}

	// Shortened to 10 days, the next run deletes it, with the document only
	// it named.
	if err := f.setRetention(f.owner, 10); err != nil {
		t.Fatal(err)
	}
	f.purge(10*day + time.Hour)
	if _, ok := f.kept(1); ok {
		t.Fatal("the kept report outlived the retention period")
	}
	if f.stored(only) || !f.stored(partial) {
		t.Fatal("after the retention period", f.stored(only), f.stored(partial))
	}
	if session, err := f.service.GetAnchoredSession(f.member, f.repo, domain.ProviderClaude, "session-1"); err != nil || session.Revision != 2 {
		t.Fatal("the purge touched the stored report", session.Revision, err)
	}
}

// Only a manager of the repository sets the period, and only to a whole
// number of days from 1 to 3650, or 0 for no time limit.
func TestPGOnlyManagersSetTheReplacedReportRetention(t *testing.T) {
	f := newReplacedPG(t)
	if err := f.setRetention(f.memberID, 7); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("a member set the retention period", err)
	}
	for _, days := range []int{-1, domain.MaxReplacedReportRetentionDays + 1} {
		if err := f.setRetention(f.owner, days); !errors.Is(err, domain.ErrValidation) {
			t.Fatal("a period of", days, err)
		}
	}
	record, err := f.storage.GetRepository(systemTestContext(), f.repository)
	if err != nil || record.ReplacedReportRetentionDays != 0 {
		t.Fatal("a refused change was stored", record.ReplacedReportRetentionDays, err)
	}
	for _, days := range []int{domain.MaxReplacedReportRetentionDays, 1, 0} {
		if err := f.setRetention(f.owner, days); err != nil {
			t.Fatal("a manager could not set", days, err)
		}
	}
}

// A change of the period in an organization's repository writes an audit
// entry that says what it changed from and to; an update that leaves it as
// it was writes none for it.
func TestPGReplacedReportRetentionChangeIsAudited(t *testing.T) {
	_, storage, _ := collaborationPG(t)
	fixture := makeTeamFixture(t, storage)
	ctx := systemTestContext()
	set := func(actor string, days int) error {
		_, err := fixture.identity.UpdateRepositorySettings(ctx, actor, fixture.repository.ID, RepositoryPatch{ReplacedReportRetentionDays: &days})
		return err
	}
	reasons := func() []string {
		t.Helper()
		events, err := storage.ListOrganizationAudit(ctx, fixture.organization.ID, 100)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, event := range events {
			if event.Action == "repository.replaced_report_retention.updated" {
				if event.TargetType != "repository" || event.TargetID != fixture.repository.ID || event.ActorID != fixture.owner.ID {
					t.Fatalf("the audit entry names another change: %+v", event)
				}
				out = append(out, event.Reason)
			}
		}
		slices.Sort(out)
		return out
	}
	if err := set(fixture.member.ID, 30); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("an organization member who does not manage the repository set the period", err)
	}
	if err := set(fixture.owner.ID, 30); err != nil {
		t.Fatal(err)
	}
	if err := set(fixture.owner.ID, 30); err != nil {
		t.Fatal(err)
	}
	if err := set(fixture.owner.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got, want := reasons(), []string{"retention days: 30 -> none", "retention days: none -> 30"}; !slices.Equal(got, want) {
		t.Fatalf("the audit entries of the retention period\n got %q\nwant %q", got, want)
	}
}
