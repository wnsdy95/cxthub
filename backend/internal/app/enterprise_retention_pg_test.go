//go:build postgres

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// retentionPGFixture is an enterprise with one organization and two of its
// repositories, each with a repos row, on PostgreSQL, and a pool for setting
// the times the tests need.
type retentionPGFixture struct {
	service    *Service
	identity   *IdentityService
	storage    *store.PostgresStore
	pool       *pgxpool.Pool
	team       teamFixture
	enterprise domain.Enterprise
	repo, held domain.ContentHash
	heldID     string
	suffix     string
}

func newRetentionPGFixture(t *testing.T) *retentionPGFixture {
	t.Helper()
	service, storage, repo := collaborationPG(t)
	ctx := systemTestContext()
	f := &retentionPGFixture{service: service, storage: storage, repo: repo, suffix: domain.NewID("")[:10]}
	f.team = makeTeamFixture(t, storage)
	f.identity = f.team.identity
	var err error
	f.enterprise, err = f.identity.CreateEnterprise(ctx, f.team.owner, "Retention", "retention-"+f.suffix)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.identity.LinkEnterpriseOrganization(ctx, f.team.owner.ID, f.enterprise.ID, f.team.organization.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := f.identity.UpdateEnterpriseMember(ctx, f.team.owner.ID, f.enterprise.ID, f.team.member.ID, domain.EnterpriseAdmin); err != nil {
		t.Fatal(err)
	}
	current, err := storage.GetRepo(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	current.RepositoryID = f.team.repository.ID
	if _, err := storage.PutRepo(ctx, current); err != nil {
		t.Fatal(err)
	}
	heldRepository, err := f.identity.CreateOrganizationRepository(ctx, f.team.owner, f.team.organization.ID, "Held")
	if err != nil {
		t.Fatal(err)
	}
	f.heldID = heldRepository.ID
	f.held = hh("held-" + f.suffix)
	if _, err := storage.PutRepo(ctx, domain.Repo{ID: f.held, RepositoryID: heldRepository.ID, DefaultBranch: "main", GitRemoteURL: "https://github.com/acme/held-" + f.suffix + ".git"}); err != nil {
		t.Fatal(err)
	}
	f.pool, err = pgxpool.New(ctx, os.Getenv("CXT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.pool.Close)
	return f
}

// session uploads a session to repo as the organization's owner, naming a
// conversation of its own, and makes it last uploaded age ago.
func (f *retentionPGFixture) session(t *testing.T, repo domain.ContentHash, id string, age time.Duration) domain.ContentHash {
	t.Helper()
	ctx := systemTestContext()
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "1", "claude"
	for index, text := range []string{"Plan " + id, "Done " + f.suffix} {
		doc.CIR.Events = append(doc.CIR.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: text}}})
	}
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := f.storage.PutDoc(ctx, repo, doc); err != nil {
		t.Fatal(err)
	}
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2,
		Content: &domain.AnchoredContent{Events: 2, Parts: []domain.AnchoredContentPart{{Doc: doc.Hash, Events: 2}}},
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
			Commits: []domain.AnchoredCommit{{SHA: anchoredTestSHA("a"), Rule: domain.AnchoredLinkPrintedNumber}}}},
	}
	if _, err := f.service.PutAnchoredSession(anchoredActor(f.team.owner.ID), repo, domain.ProviderClaude, id, body); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE anchored_sessions SET created_at=now()-$3::interval, updated_at=now()-$3::interval WHERE repo_id=$1 AND session_id=$2`, string(repo), id, age.String()); err != nil {
		t.Fatal(err)
	}
	return doc.Hash
}

func (f *retentionPGFixture) sessionStored(t *testing.T, repo domain.ContentHash, id string) bool {
	t.Helper()
	var stored bool
	if err := f.pool.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM anchored_sessions WHERE repo_id=$1 AND session_id=$2)`, string(repo), id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	return stored
}

// due makes the enterprise's run due now, and its period in effect when
// effective.
func (f *retentionPGFixture) due(t *testing.T, effective bool) {
	t.Helper()
	query := `UPDATE enterprise_retention_policies SET next_run_at=now()-interval '1 second' WHERE enterprise_id=$1`
	if effective {
		query = `UPDATE enterprise_retention_policies SET next_run_at=now()-interval '1 second', effective_at=now()-interval '1 second' WHERE enterprise_id=$1`
	}
	if _, err := f.pool.Exec(context.Background(), query, f.enterprise.ID); err != nil {
		t.Fatal(err)
	}
	// Other tests' enterprises in the same database are not this one's.
	if _, err := f.pool.Exec(context.Background(), `UPDATE enterprise_retention_policies SET next_run_at=now()+interval '1 day' WHERE enterprise_id<>$1`, f.enterprise.ID); err != nil {
		t.Fatal(err)
	}
}

func (f *retentionPGFixture) audit(t *testing.T, action string) []string {
	t.Helper()
	rows, err := f.pool.Query(context.Background(), `SELECT target_id FROM enterprise_audit_events WHERE enterprise_id=$1 AND action=$2 ORDER BY created_at, id`, f.enterprise.ID, action)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var targets []string
	for rows.Next() {
		var target string
		if err := rows.Scan(&target); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, target)
	}
	return targets
}

func (f *retentionPGFixture) worker(t *testing.T) *RetentionWorker {
	t.Helper()
	worker, err := NewRetentionWorker(RetentionWorkerConfig{Metadata: f.storage, Blobs: f.storage, Repositories: f.storage})
	if err != nil || worker.store == nil {
		t.Fatal("retention worker", err)
	}
	worker.pause = 0
	return worker
}

// Owners set a period after a preview and a confirmation; admins only read
// it. A first period deletes nothing for seven days; then the worker removes
// the sessions last uploaded before the cutoff, in batches within its limit,
// remembered as removed by the system, with their conversations, and the
// kept reports replaced before the cutoff; a held repository keeps all, and
// no one may remove a session of it. Every change and every run that
// deleted something is in the audit log, by counts.
func TestPGEnterpriseRetentionDeletesPastThePeriod(t *testing.T) {
	f := newRetentionPGFixture(t)
	ctx := systemTestContext()
	owner, admin := f.team.owner.ID, f.team.member.ID
	oldDocs := []domain.ContentHash{f.session(t, f.repo, "old-1", 400*24*time.Hour), f.session(t, f.repo, "old-2", 380*24*time.Hour), f.session(t, f.repo, "old-3", 370*24*time.Hour)}
	recentDoc := f.session(t, f.repo, "recent", 24*time.Hour)
	f.session(t, f.held, "held-old", 400*24*time.Hour)
	// A report of the recent session kept after a replacement long ago, and
	// one replaced yesterday.
	for _, kept := range []struct {
		revision int
		age      string
	}{{1, "400 days"}, {2, "1 day"}} {
		parts, _ := json.Marshal(map[string]any{"content": map[string]any{"parts": []map[string]string{{"doc": string(recentDoc)}}}})
		if _, err := f.pool.Exec(ctx, `INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,replaced_at,replaced_by)
 VALUES($1,'claude','recent',$2,$3,$4::jsonb,$5,now()-interval '500 days',now()-interval '500 days',now()-$6::interval,$7)`,
			string(f.repo), kept.revision, owner, string(parts), "sha256:"+strings.Repeat("e", 64), kept.age, kept.revision+10); err != nil {
			t.Fatal(err)
		}
	}

	// Who may do what.
	view, err := f.identity.GetRetentionView(ctx, admin, f.enterprise.ID)
	if err != nil || !view.Available || view.Configured || len(view.Repositories) != 2 {
		t.Fatalf("an admin's view: %+v %v", view, err)
	}
	if _, err := f.identity.PreviewRetention(ctx, admin, f.enterprise.ID, 365); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin's preview: %v", err)
	}
	if _, err := f.identity.SaveRetention(ctx, admin, f.enterprise.ID, domain.RetentionInput{Days: 365, Confirm: true}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin's save: %v", err)
	}
	if _, err := f.identity.SetLegalHold(ctx, admin, f.enterprise.ID, f.heldID, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin's hold: %v", err)
	}
	if _, err := f.identity.SaveRetention(ctx, owner, f.enterprise.ID, domain.RetentionInput{Days: 29, Confirm: true}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("29 days: %v", err)
	}

	// The hold, then the preview: as of the first run, a week from now.
	if view, err = f.identity.SetLegalHold(ctx, owner, f.enterprise.ID, f.heldID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = f.identity.SetLegalHold(ctx, owner, f.enterprise.ID, f.heldID, true); err != nil {
		t.Fatal(err)
	}
	if holds := f.audit(t, "enterprise.retention.hold_placed"); len(holds) != 1 || holds[0] != f.heldID {
		t.Fatalf("hold events: %v", holds)
	}
	preview, err := f.identity.PreviewRetention(ctx, owner, f.enterprise.ID, 365)
	if err != nil || !preview.DeletesMore || preview.Sessions != 3 || preview.Reports != 1 || preview.Repositories != 1 || preview.HeldSessions != 1 || preview.HeldRepos != 1 ||
		preview.AsOf.Before(time.Now().Add(domain.RetentionGrace-time.Minute)) {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	if _, err := f.identity.SaveRetention(ctx, owner, f.enterprise.ID, domain.RetentionInput{Days: 365}); !errors.Is(err, domain.ErrRetentionConfirmationRequired) {
		t.Fatalf("a save without confirmation: %v", err)
	}
	view, err = f.identity.SaveRetention(ctx, owner, f.enterprise.ID, domain.RetentionInput{Days: 365, Confirm: true})
	if err != nil || !view.Configured || view.Days != 365 || view.PreviousDays != 0 || view.EffectiveAt == nil || view.EffectiveAt.Before(time.Now().Add(domain.RetentionGrace-time.Minute)) {
		t.Fatalf("saved: %+v %v", view, err)
	}
	if _, err := f.identity.SaveRetention(ctx, owner, f.enterprise.ID, domain.RetentionInput{Days: 365, Confirm: true}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a stale editor: %v", err)
	}
	if set := f.audit(t, "enterprise.retention.set"); len(set) != 1 || !strings.HasPrefix(set[0], "days=365 previous_days=0 effective_at=") {
		t.Fatalf("set events: %v", set)
	}

	// Within the grace nothing is deleted, even when the run is due.
	worker := f.worker(t)
	f.due(t, false)
	if runs, err := worker.Process(ctx); err != nil || runs != 0 || !f.sessionStored(t, f.repo, "old-1") {
		t.Fatalf("a run within the grace: %d %v", runs, err)
	}

	// Past the grace, one session per run.
	worker.runSessions, worker.batch = 1, 1
	f.due(t, true)
	if runs, err := worker.Process(ctx); err != nil || runs != 1 {
		t.Fatalf("the first run: %d %v", runs, err)
	}
	if f.sessionStored(t, f.repo, "old-1") || !f.sessionStored(t, f.repo, "old-2") || !f.sessionStored(t, f.repo, "old-3") {
		t.Fatal("the first run did not remove the oldest session alone")
	}
	var next time.Time
	if err := f.pool.QueryRow(ctx, `SELECT next_run_at FROM enterprise_retention_policies WHERE enterprise_id=$1`, f.enterprise.ID).Scan(&next); err != nil ||
		next.Before(time.Now()) || next.After(time.Now().Add(2*retentionAgain)) {
		t.Fatalf("a run with more left is due again at %v (%v)", next, err)
	}
	// The run is not due again yet.
	if runs, err := worker.Process(ctx); err != nil || runs != 0 {
		t.Fatalf("a run before it is due: %d %v", runs, err)
	}
	worker.runSessions, worker.batch = retentionRunSessions, 1
	f.due(t, false)
	if runs, err := worker.Process(ctx); err != nil || runs != 1 {
		t.Fatalf("the second run: %d %v", runs, err)
	}
	for _, id := range []string{"old-2", "old-3"} {
		if f.sessionStored(t, f.repo, id) {
			t.Fatalf("%s is still stored", id)
		}
	}
	if !f.sessionStored(t, f.repo, "recent") || !f.sessionStored(t, f.held, "held-old") {
		t.Fatal("a session within the period or under a hold was removed")
	}
	have, err := f.storage.HasDocs(ctx, f.repo, append(append([]domain.ContentHash(nil), oldDocs...), recentDoc))
	if err != nil || len(have) != 1 || have[0] != recentDoc {
		t.Fatalf("conversations after the runs: %v %v", have, err)
	}
	removal, err := f.storage.GetAnchoredSessionRemoval(ctx, f.repo, domain.ProviderClaude, "old-2")
	if err != nil || removal.RemovedBy != domain.RetentionSystemActor || removal.Uploader != owner {
		t.Fatalf("the remembered removal: %+v %v", removal, err)
	}
	var kept []int
	rows, err := f.pool.Query(ctx, `SELECT revision FROM anchored_session_replaced_reports WHERE repo_id=$1 ORDER BY revision`, string(f.repo))
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var revision int
		if err := rows.Scan(&revision); err != nil {
			t.Fatal(err)
		}
		kept = append(kept, revision)
	}
	rows.Close()
	if len(kept) != 1 || kept[0] != 2 {
		t.Fatalf("kept reports after the runs: %v", kept)
	}
	runs := f.audit(t, "enterprise.retention.run")
	if len(runs) != 2 || runs[0] != "days=365 sessions=1 replaced_reports=1 repositories=1 failed=0" || runs[1] != "days=365 sessions=2 replaced_reports=0 repositories=1 failed=0" {
		t.Fatalf("run events: %v", runs)
	}
	view, err = f.identity.GetRetentionView(ctx, admin, f.enterprise.ID)
	if err != nil || view.LastRunAt == nil || view.LastSessions != 2 || view.LastReports != 0 {
		t.Fatalf("the last run in the view: %+v %v", view, err)
	}
	// A run that deletes nothing records nothing.
	f.due(t, false)
	if runs, err := worker.Process(ctx); err != nil || runs != 1 || len(f.audit(t, "enterprise.retention.run")) != 2 {
		t.Fatalf("a run with nothing to delete: %d %v", runs, err)
	}

	// The held session stays, and its uploader may not remove it.
	if _, err := f.service.RemoveAnchoredSession(anchoredActor(owner), f.held, domain.ProviderClaude, "held-old"); !errors.Is(err, domain.ErrLegalHold) {
		t.Fatalf("removing a held session: %v", err)
	}
	if _, err := f.identity.SetLegalHold(ctx, owner, f.enterprise.ID, f.heldID, false); err != nil {
		t.Fatal(err)
	}
	if released := f.audit(t, "enterprise.retention.hold_released"); len(released) != 1 || released[0] != f.heldID {
		t.Fatalf("release events: %v", released)
	}
	f.due(t, false)
	if runs, err := worker.Process(ctx); err != nil || runs != 1 || f.sessionStored(t, f.held, "held-old") {
		t.Fatalf("the run after the release: %d %v", runs, err)
	}

	// A longer period takes effect at once, without a confirmation; a
	// shorter one waits again, while the longer one applies.
	view, err = f.identity.SaveRetention(ctx, owner, f.enterprise.ID, domain.RetentionInput{Days: 3650, Revision: view.Revision})
	if err != nil || view.Days != 3650 || view.EffectiveAt == nil || view.EffectiveAt.After(time.Now()) {
		t.Fatalf("a longer period: %+v %v", view, err)
	}
	view, err = f.identity.SaveRetention(ctx, owner, f.enterprise.ID, domain.RetentionInput{Days: 30, Revision: view.Revision, Confirm: true})
	if err != nil || view.Days != 30 || view.PreviousDays != 3650 || view.EffectiveAt.Before(time.Now().Add(domain.RetentionGrace-time.Minute)) {
		t.Fatalf("a shorter period: %+v %v", view, err)
	}
	f.due(t, false)
	if runs, err := worker.Process(ctx); err != nil || runs != 1 || !f.sessionStored(t, f.repo, "recent") {
		t.Fatalf("the longer period still applies in the grace: %d %v", runs, err)
	}

	if err := f.identity.RemoveRetention(ctx, owner, f.enterprise.ID, "rt_stale"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a stale removal: %v", err)
	}
	if err := f.identity.RemoveRetention(ctx, owner, f.enterprise.ID, view.Revision); err != nil {
		t.Fatal(err)
	}
	if removed := f.audit(t, "enterprise.retention.removed"); len(removed) != 1 || removed[0] != view.Revision {
		t.Fatalf("removal events: %v", removed)
	}
	if view, err = f.identity.GetRetentionView(ctx, owner, f.enterprise.ID); err != nil || view.Configured {
		t.Fatalf("after the removal: %+v %v", view, err)
	}
}
