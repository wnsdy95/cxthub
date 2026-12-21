package app

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestCollectorReportsSayWhereAPushCameFrom(t *testing.T) {
	service, storage, repo := anchoredSessionFixture(t)
	system := systemTestContext()
	alice, bob, viewer := anchoredActor("member-a"), anchoredActor("member-b"), anchoredActor("viewer")
	if err := storage.UpsertUser(system, domain.User{ID: "member-a", Username: "alice", Email: "alice@example.test", Name: "Alice"}); err != nil {
		t.Fatal(err)
	}
	sha := func(digit string) string { return strings.Repeat(digit, 40) }
	read := func(who string) domain.PushOriginView {
		t.Helper()
		view, err := service.PushOrigins(anchoredActor(who), repo)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}

	// Nothing yet: empty lists, not missing ones.
	if view := read("viewer"); view.Collectors == nil || view.Pushes == nil || len(view.Collectors)+len(view.Pushes) != 0 {
		t.Fatalf("before anything was reported: %#v", view)
	}
	// The server saw two pushes on the Git host.
	start := time.Now().UTC().Truncate(time.Second)
	if _, err := storage.ClaimRemoteGitSync(system, repo, "https://git.example.test/team/app", start.Add(-3*time.Hour), time.Minute); err != nil {
		t.Fatal(err)
	}
	seen := []domain.RemoteBranchPush{{Branch: "main", SHA: sha("a"), SeenAt: start.Add(-2 * time.Hour)}, {Branch: "topic", SHA: sha("b"), SeenAt: start.Add(-time.Hour)}}
	if err := storage.RecordRemotePushes(system, repo, seen); err != nil {
		t.Fatal(err)
	}
	// No collector is known: both came from computers without cxt.
	if view := read("viewer"); len(view.Pushes) != 2 || view.Pushes[0].SHA != sha("b") || view.Pushes[0].State != domain.PushWithoutCollector || view.Pushes[1].State != domain.PushWithoutCollector {
		t.Fatalf("pushes while no collector is known: %#v", view.Pushes)
	}

	// Alice's laptop says that it made the push to main, and that its run failed.
	revision := func() domain.RepositoryRevision {
		t.Helper()
		current, err := storage.RepositoryRevision(system, repo)
		if err != nil {
			t.Fatal(err)
		}
		return current
	}
	before := revision()
	pushedAt := start.Add(-2*time.Hour - 5*time.Second)
	report := domain.CollectorReport{Machine: "laptop", Version: "1.2.3", RunError: "the upload was refused",
		Pushes: []domain.CollectorPush{{Branch: "main", SHA: sha("a"), At: pushedAt.Unix()}}}
	if err := service.ReportCollector(alice, repo, report); err != nil {
		t.Fatal(err)
	}
	if after := revision(); after == before {
		t.Fatalf("a collector report left the repository revision at %+v", after)
	}
	heard := time.Now().UTC()
	own := read("member-a")
	if len(own.Collectors) != 1 || len(own.Pushes) != 2 {
		t.Fatalf("after the first report: %#v", own)
	}
	collector := own.Collectors[0]
	if collector.HeardAt.Before(start) || collector.HeardAt.After(heard) {
		t.Fatalf("the collector was heard at %v, outside %v..%v", collector.HeardAt, start, heard)
	}
	if !domain.ValidCollectorID(collector.ID) {
		t.Fatalf("the collector's ID: %q", collector.ID)
	}
	if want := (domain.PushCollector{ID: collector.ID, By: "alice", ByName: "Alice", Machine: "laptop", Version: "1.2.3", HeardAt: collector.HeardAt, Failing: true, RunError: "the upload was refused", Own: true}); collector != want {
		t.Fatalf("the collector as its owner reads it: %#v", collector)
	}
	zero := 0
	wantPushes := []domain.PushOrigin{
		// The laptop was heard from after this push and did not claim it.
		{Branch: "topic", SHA: sha("b"), At: seen[1].SeenAt, State: domain.PushWithoutCollector},
		// Claimed by a collector whose run failed; dated by the clone.
		{Branch: "main", SHA: sha("a"), At: pushedAt, State: domain.PushByFailingCollector, Collector: &zero, ClaimedAt: &collector.HeardAt},
	}
	if !reflect.DeepEqual(own.Pushes, wantPushes) {
		t.Fatalf("pushes after the first report:\n got %#v\nwant %#v", own.Pushes, wantPushes)
	}
	// Another member is told whose collector it is, and not what went wrong,
	// nor, while Alice does not show her computers' names, the laptop's name:
	// a hidden computer stands in its place.
	theirs := read("member-b")
	if len(theirs.Collectors) != 1 || !domain.IsHiddenComputer(theirs.Collectors[0].Machine) ||
		theirs.Collectors[0] != (domain.PushCollector{ID: collector.ID, By: "alice", ByName: "Alice", Machine: theirs.Collectors[0].Machine, Version: "1.2.3", HeardAt: collector.HeardAt, Failing: true}) || !reflect.DeepEqual(theirs.Pushes, wantPushes) {
		t.Fatalf("as another member reads it: %#v", theirs)
	}
	hidden := theirs.Collectors[0].Machine
	// The laptop is Alice's first computer: numbered when she first reported
	// from it.
	if !strings.HasPrefix(hidden, "computer-1-") {
		t.Fatalf("the laptop's number: %q", hidden)
	}
	// Alice shows her computers' names, and hides them again.
	showComputer := func(shown bool) {
		t.Helper()
		if _, err := storage.UpdateUserPreferences(system, "member-a", domain.UserPreferencesPatch{ShowComputerName: &shown}); err != nil {
			t.Fatal(err)
		}
	}
	showComputer(true)
	if theirs := read("member-b"); theirs.Collectors[0].Machine != "laptop" || theirs.Collectors[0].ID != collector.ID {
		t.Fatalf("as another member reads it, the names shown: %#v", theirs.Collectors)
	}
	showComputer(false)
	if theirs := read("member-b"); theirs.Collectors[0].Machine != hidden {
		t.Fatalf("as another member reads it, the names hidden again: %#v", theirs.Collectors)
	}

	// Bob's collector, on a machine without a label, claims nothing. Then the
	// laptop's next run ends well: the push it claimed is clean from now on.
	if err := service.ReportCollector(bob, repo, domain.CollectorReport{Pushes: []domain.CollectorPush{}}); err != nil {
		t.Fatal(err)
	}
	report.RunError = ""
	if err := service.ReportCollector(alice, repo, report); err != nil {
		t.Fatal(err)
	}
	// A reader is told of the collectors the pushes name: Bob's names none
	// yet, so another reader is not told of it; Bob is, as it is his own.
	view := read("viewer")
	if len(view.Collectors) != 1 || view.Collectors[0].By != "alice" || view.Collectors[0].Failing {
		t.Fatalf("the collectors the pushes name: %#v", view.Collectors)
	}
	if theirs := read("member-b"); len(theirs.Collectors) != 2 || theirs.Collectors[1].By != "" || theirs.Collectors[1].Machine != "" || !theirs.Collectors[1].Own {
		t.Fatalf("collectors by account, then machine, with the reader's own: %#v", theirs.Collectors)
	}
	if len(view.Pushes) != 2 || view.Pushes[1].State != domain.PushByCollector || view.Pushes[1].Collector == nil || *view.Pushes[1].Collector != 0 ||
		!view.Pushes[1].ClaimedAt.Equal(collector.HeardAt) {
		t.Fatalf("the claimed push after a run that ended well: %#v", view.Pushes)
	}
	// A push the server sees after both collectors were last heard from is
	// not known yet: either of them may still claim it.
	// A collector that said nothing in the week before the push is not waited for.
	retired := domain.ReportedCollector{Account: "member-b", Machine: "retired", HeardAt: time.Now().UTC().Add(-domain.CollectorRecentFor - time.Hour)}
	if err := storage.PutCollectorReport(system, repo, retired, nil); err != nil {
		t.Fatal(err)
	}
	later := domain.RemoteBranchPush{Branch: "main", SHA: sha("c"), SeenAt: time.Now().UTC().Add(time.Minute).Truncate(time.Second)}
	if err := storage.RecordRemotePushes(system, repo, []domain.RemoteBranchPush{later}); err != nil {
		t.Fatal(err)
	}
	if view = read("viewer"); len(view.Pushes) != 3 || view.Pushes[0].SHA != sha("c") || view.Pushes[0].State != domain.PushOriginNotKnown || !reflect.DeepEqual(view.Pushes[0].Waiting, []int{0, 1}) ||
		view.WaitDays != domain.DefaultPushOriginWaitDays || view.Pushes[0].WaitUntil == nil || !view.Pushes[0].WaitUntil.Equal(later.SeenAt.Add(72*time.Hour)) {
		t.Fatalf("a push after every collector was last heard from: %#v", view.Pushes)
	}

	// Who may report: a member, for itself. A report that is not well formed
	// is refused and changes nothing.
	if err := service.ReportCollector(viewer, repo, report); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a viewer's report: %v", err)
	}
	if err := service.ReportCollector(system, repo, report); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the server's own report: %v", err)
	}
	if err := service.ReportCollector(anchoredActor("stranger"), repo, report); !errors.Is(err, domain.ErrForbidden) && !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a report of an account outside the repository: %v", err)
	}
	broken := report
	broken.Machine = "lap\ntop"
	if err := service.ReportCollector(alice, repo, broken); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a report with a machine label of two lines: %v", err)
	}
	// What is no repository identifier is refused where the repository is looked up.
	if err := service.ReportCollector(alice, "not-a-repository", report); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("a report for what is no repository identifier: %v", err)
	}
	if _, err := service.PushOrigins(alice, "not-a-repository"); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("origins of what is no repository identifier: %v", err)
	}
	tooMany := report
	tooMany.Pushes = make([]domain.CollectorPush, domain.CollectorPushLimit+1)
	for index := range tooMany.Pushes {
		tooMany.Pushes[index] = domain.CollectorPush{Branch: "main", SHA: fmt.Sprintf("%040x", index+1), At: pushedAt.Unix()}
	}
	if err := service.ReportCollector(alice, repo, tooMany); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a report of more pushes than one may hold: %v", err)
	}
	// The retired collector was heard from exactly a week before the push to
	// topic, which waits for it: it is named.
	if view = read("member-a"); len(view.Collectors) != 3 || len(view.Pushes) != 3 {
		t.Fatalf("after refused reports: %#v", view)
	}
}

// collectorOrganizationFixture is a repository of an organization, whose
// writes are audited, with a member whose collector reports, another member,
// a maintainer and the organization's owner.
func collectorOrganizationFixture(t *testing.T) (*Service, *store.FSStore, domain.ContentHash, teamFixture) {
	t.Helper()
	service, storage := newFsckSvc(t)
	fixture := makeTeamFixture(t, storage)
	ctx := systemTestContext()
	for user, role := range map[string]domain.MemberRole{"member-a": domain.RoleMember, "member-b": domain.RoleMember, "keeper": domain.RoleMaintainer} {
		if err := storage.AddMember(ctx, domain.Membership{RepositoryID: fixture.repository.ID, UserID: user, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	repo := hh(t.Name())
	if _, err := storage.PutRepo(ctx, domain.Repo{ID: repo, RepositoryID: fixture.repository.ID, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	return service, storage, repo, fixture
}

// collectorAudit lists the audit entries of collector actions, as
// "action by actor: reason".
func collectorAudit(t *testing.T, storage *store.FSStore, fixture teamFixture) []string {
	t.Helper()
	events, err := storage.ListOrganizationAudit(systemTestContext(), fixture.organization.ID, 500)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, event := range events {
		if strings.HasPrefix(event.Action, "collector.") && event.Action != "collector.reported" {
			out = append(out, event.Action+" by "+event.ActorID+": "+event.Reason)
		}
	}
	slices.Sort(out)
	return out
}

// Stopping the wait for a collector: its own account may, and so may whoever
// manages the repository; another member may not. The push no longer waits
// for it, and its next report makes it waited for again. Each stop is audited.
func TestStopWaitingForACollector(t *testing.T) {
	service, storage, repo, fixture := collectorOrganizationFixture(t)
	system := systemTestContext()
	alice := anchoredActor("member-a")
	// A collector's ID is keyed with its account's key: the account is known.
	if err := storage.UpsertUser(system, domain.User{ID: "member-a", Username: "alice", Email: "alice@example.test", Name: "Alice"}); err != nil {
		t.Fatal(err)
	}
	report := domain.CollectorReport{Machine: "old-laptop", Pushes: []domain.CollectorPush{}}
	if err := service.ReportCollector(alice, repo, report); err != nil {
		t.Fatal(err)
	}
	push := domain.RemoteBranchPush{Branch: "main", SHA: strings.Repeat("a", 40), SeenAt: time.Now().UTC().Add(time.Minute).Truncate(time.Second)}
	if _, err := storage.ClaimRemoteGitSync(system, repo, "https://git.example.test/team/app", time.Now().UTC().Add(-time.Hour), time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := storage.RecordRemotePushes(system, repo, []domain.RemoteBranchPush{push}); err != nil {
		t.Fatal(err)
	}
	view, err := service.PushOrigins(alice, repo)
	if err != nil || len(view.Pushes) != 1 || view.Pushes[0].State != domain.PushOriginNotKnown || len(view.Collectors) != 1 {
		t.Fatalf("before the stop: %#v %v", view, err)
	}
	id := view.Collectors[0].ID
	if err := service.StopWaitingForCollector(anchoredActor("member-b"), repo, id); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("another member stopped the wait: %v", err)
	}
	if err := service.StopWaitingForCollector(alice, repo, "0123456789abcdef0123"); !errors.Is(err, domain.ErrForbidden) && !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a collector that does not exist: %v", err)
	}
	if err := service.StopWaitingForCollector(alice, repo, "not an id"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("an ID of another form: %v", err)
	}
	if err := service.StopWaitingForCollector(alice, repo, id); err != nil {
		t.Fatalf("the collector's own account: %v", err)
	}
	view, _ = service.PushOrigins(alice, repo)
	if view.Pushes[0].State != domain.PushWithoutCollector || !reflect.DeepEqual(view.Pushes[0].Silent, []int{0}) || !view.Collectors[0].Stopped {
		t.Fatalf("after the stop: %#v", view)
	}
	// Its next report: waited for again by the pushes after it.
	if err := service.ReportCollector(alice, repo, report); err != nil {
		t.Fatal(err)
	}
	view, _ = service.PushOrigins(alice, repo)
	if view.Collectors[0].Stopped {
		t.Fatalf("a report left the stop: %#v", view.Collectors[0])
	}
	// A maintainer and the owner may stop the wait for anyone's collector.
	if err := service.StopWaitingForCollector(anchoredActor("keeper"), repo, id); err != nil {
		t.Fatalf("a maintainer: %v", err)
	}
	if err := service.ReportCollector(alice, repo, report); err != nil {
		t.Fatal(err)
	}
	if err := service.StopWaitingForCollector(anchoredActor(fixture.owner.ID), repo, id); err != nil {
		t.Fatalf("the owner: %v", err)
	}
	// Stopping it again changes nothing and is not audited.
	if err := service.StopWaitingForCollector(alice, repo, id); err != nil {
		t.Fatalf("a second stop: %v", err)
	}
	got := collectorAudit(t, storage, fixture)
	// Each entry names whose collector was stopped, and which.
	// The audit entry names the collector by its keyed ID, never by its
	// computer's name: an audit entry is not hidden again later.
	which := ": collector " + id + " (a computer) of member-a"
	want := []string{"collector.waiting_stopped by " + fixture.owner.ID + which, "collector.waiting_stopped by keeper" + which, "collector.waiting_stopped by member-a" + which}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("audit\n got %q\nwant %q", got, want)
	}
}

// The wait period: whoever manages the repository sets it, from 0 to 30
// days; others read it. Each change is audited with what it changed from and to.
func TestPushOriginWaitPeriod(t *testing.T) {
	service, storage, repo, fixture := collectorOrganizationFixture(t)
	if view, err := service.PushOrigins(anchoredActor("member-b"), repo); err != nil || view.WaitDays != domain.DefaultPushOriginWaitDays {
		t.Fatalf("the default: %#v %v", view, err)
	}
	if _, err := service.SetPushOriginWait(anchoredActor("member-b"), repo, 5); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a member set the wait: %v", err)
	}
	for _, days := range []int{-1, 31} {
		if _, err := service.SetPushOriginWait(anchoredActor("keeper"), repo, days); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("%d days: %v", days, err)
		}
	}
	if days, err := service.SetPushOriginWait(anchoredActor("keeper"), repo, 0); err != nil || days != 0 {
		t.Fatalf("a maintainer: %d %v", days, err)
	}
	if days, err := service.SetPushOriginWait(anchoredActor(fixture.owner.ID), repo, 30); err != nil || days != 30 {
		t.Fatalf("the owner: %d %v", days, err)
	}
	if view, err := service.PushOrigins(anchoredActor("member-b"), repo); err != nil || view.WaitDays != 30 {
		t.Fatalf("after the change: %#v %v", view, err)
	}
	got := collectorAudit(t, storage, fixture)
	want := []string{"collector.wait_days.updated by " + fixture.owner.ID + ": wait days: 0 -> 30", "collector.wait_days.updated by keeper: wait days: 3 -> 0"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("audit\n got %q\nwant %q", got, want)
	}
}

// What a collector is called: the name its account gave it, in every
// repository; a cloud collector's session when the reader may read it; and
// otherwise its machine or its session's short identifier.
func TestCollectorNames(t *testing.T) {
	service, storage, repo := anchoredSessionFixture(t)
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	if err := storage.UpsertUser(systemTestContext(), domain.User{ID: "member-a", Username: "alice", Email: "alice@example.test", Name: "Alice"}); err != nil {
		t.Fatal(err)
	}
	cloud := domain.CollectorReport{Machine: "vm", ShortLived: true,
		Cloud: &domain.CollectorCloudSession{Provider: domain.CloudProviderClaude, ID: "cse_01Synthetic", Transcript: "session-1"}, Pushes: []domain.CollectorPush{}}
	if err := service.ReportCollector(alice, repo, cloud); err != nil {
		t.Fatal(err)
	}
	// The laptop pushed too: every reader is told of it.
	if err := service.ReportCollector(alice, repo, domain.CollectorReport{Machine: "laptop", Pushes: []domain.CollectorPush{{Branch: "main", SHA: strings.Repeat("c", 40), At: time.Now().Unix()}}}); err != nil {
		t.Fatal(err)
	}
	// The cloud session pushed: the push waits for nobody, but names its collector.
	if err := service.ReportCollector(alice, repo, domain.CollectorReport{Machine: "vm", ShortLived: true, Cloud: cloud.Cloud,
		Pushes: []domain.CollectorPush{{Branch: "main", SHA: strings.Repeat("a", 40), At: time.Now().Unix()}}}); err != nil {
		t.Fatal(err)
	}
	collectors := func(who string) []domain.PushCollector {
		t.Helper()
		view, err := service.PushOrigins(anchoredActor(who), repo)
		if err != nil {
			t.Fatal(err)
		}
		return view.Collectors
	}
	got := collectors("member-a")
	if len(got) != 2 || got[0].Cloud != "01Synthe" || got[0].Machine != "" || got[0].Session != nil || got[1].Machine != "laptop" {
		t.Fatalf("before the session is uploaded: %#v", got)
	}
	// Once the session is uploaded, its own account reads it, so it is named
	// by it; another member may not read it, so it is not.
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", anchoredTestBody("m3")); err != nil {
		t.Fatal(err)
	}
	if got = collectors("member-a"); got[0].Session == nil || got[0].Session.SessionID != "session-1" {
		t.Fatalf("its own account: %#v", got[0])
	}
	if got = collectors("member-b"); got[0].Session != nil || got[0].Cloud != "01Synthe" {
		t.Fatalf("another member who may not read the session: %#v", got[0])
	}
	if got = collectors(""); got[0].Session != nil || got[0].Cloud != "" || got[0].ID != "" {
		t.Fatalf("a reader who is not signed in: %#v", got[0])
	}
	// A session of another account under the same identifier names nothing.
	if _, err := service.PutAnchoredSession(bob, repo, domain.ProviderClaude, "session-2", anchoredTestBody("m3")); err != nil {
		t.Fatal(err)
	}
	other := domain.CollectorReport{Cloud: &domain.CollectorCloudSession{Provider: domain.CloudProviderClaude, ID: "cse_02Other", Transcript: "session-2"},
		Pushes: []domain.CollectorPush{{Branch: "main", SHA: strings.Repeat("b", 40), At: time.Now().Unix()}}}
	if err := service.ReportCollector(alice, repo, other); err != nil {
		t.Fatal(err)
	}
	for _, collector := range collectors("member-b") {
		if collector.Cloud == "02Other" && collector.Session != nil {
			t.Fatalf("a collector named by another account's session: %#v", collector)
		}
	}
	// Names: only the collector's own account gives one, and it holds in
	// every repository; the empty name removes it.
	laptop := ""
	for _, collector := range collectors("member-a") {
		if collector.Machine == "laptop" {
			laptop = collector.ID
		}
	}
	if err := service.NameCollector(bob, repo, laptop, "Mine now"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another member named the collector: %v", err)
	}
	if err := service.NameCollector(alice, repo, laptop, "two\nlines"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a name of two lines: %v", err)
	}
	if err := service.NameCollector(alice, repo, laptop, "Home laptop"); err != nil {
		t.Fatal(err)
	}
	if got = collectors("member-b"); got[len(got)-1].Name != "Home laptop" {
		t.Fatalf("the name as another member reads it: %#v", got)
	}
	if err := service.NameCollector(alice, repo, laptop, ""); err != nil {
		t.Fatal(err)
	}
	if got = collectors("member-a"); got[len(got)-1].Name != "" {
		t.Fatalf("a removed name: %#v", got)
	}
}
