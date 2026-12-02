//go:build postgres

package main

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// What cxt-admin publications prints without --detail: a summary of the
// audit whose size has a bound whatever the data, so that a job log that
// keeps only so many lines holds all of it. Each list names its largest
// entries first, at most as many as below, and counts the rest.
const (
	// summaryRepos is how many repositories are summarized one by one; the
	// others are totalled on one line.
	summaryRepos = 10
	// summarySessions is how many sessions that hide records or events are
	// named per repository.
	summarySessions = 20
	// summaryGroups is how many parents of spawned sessions, and how many
	// pushed branches, are named per repository.
	summaryGroups = 10
	// summaryExamples is how many sessions are named as examples of a
	// parent's spawned sessions or of those reopened, and how many branches
	// of a session.
	summaryExamples = 3
)

// publicationsCounts counts what the audit lists. A sub-session that holds
// a branch-push range of its own and rests on hidden records of its parent
// is counted among the sessions and among the spawned sessions.
type publicationsCounts struct {
	// Sessions hold a range a branch push opened; SessionsHiding of them
	// hide HiddenRecords records and HiddenEvents events.
	Sessions       int `json:"sessions"`
	SessionsHiding int `json:"sessions_hiding"`
	HiddenRecords  int `json:"hidden_records"`
	HiddenEvents   int `json:"hidden_events"`
	// Children are spawned sessions resting on hidden records, which hide
	// ChildHiddenRecords records and ChildHiddenEvents events.
	Children           int `json:"children"`
	ChildHiddenRecords int `json:"children_hidden_records"`
	ChildHiddenEvents  int `json:"children_hidden_events"`
	// Pushes are the push records of the branches those ranges name.
	Pushes int `json:"pushes"`
	// Reopened sessions are those the run of the publication rule added to.
	Reopened int `json:"reopened"`
}

func (counts *publicationsCounts) add(other publicationsCounts) {
	counts.Sessions += other.Sessions
	counts.SessionsHiding += other.SessionsHiding
	counts.HiddenRecords += other.HiddenRecords
	counts.HiddenEvents += other.HiddenEvents
	counts.Children += other.Children
	counts.ChildHiddenRecords += other.ChildHiddenRecords
	counts.ChildHiddenEvents += other.ChildHiddenEvents
	counts.Pushes += other.Pushes
	counts.Reopened += other.Reopened
}

type publicationsTotals struct {
	Repos int `json:"repos"`
	publicationsCounts
}

type publicationsSummary struct {
	Reopened       bool                      `json:"reopened"`
	UsageRefreshed bool                      `json:"usage_refreshed"`
	Totals         publicationsTotals        `json:"totals"`
	Repos          []publicationsRepoSummary `json:"repos"`
	// MoreRepos totals the repositories not summarized one by one.
	MoreRepos *publicationsTotals `json:"more_repos,omitempty"`
}

type publicationsRepoSummary struct {
	Repo    domain.ContentHash `json:"repo"`
	Address string             `json:"address,omitempty"`
	publicationsCounts
	// Hiding names the sessions that hide records or events, those that
	// hide the most first; MoreHiding counts the others.
	Hiding     []publicationsSessionSummary `json:"sessions_hiding_named"`
	MoreHiding int                          `json:"more_sessions_hiding"`
	// Parents groups the spawned sessions by their parent, the parent with
	// the most first.
	Parents     []publicationsParentSummary `json:"parents"`
	MoreParents int                         `json:"more_parents"`
	// Branches summarizes the push records per branch, the branch with the
	// most first.
	Branches     []publicationsBranchSummary `json:"branches"`
	MoreBranches int                         `json:"more_branches"`
	// ReopenedExamples names the first of the sessions reopened.
	ReopenedExamples []string `json:"reopened_examples,omitempty"`
}

type publicationsSessionSummary struct {
	Session       string   `json:"session"`
	Uploader      string   `json:"uploader"`
	HiddenRecords int      `json:"hidden_records"`
	HiddenEvents  int      `json:"hidden_events"`
	Ranges        int      `json:"ranges"`
	Branches      []string `json:"branches"`
	MoreBranches  int      `json:"more_branches,omitempty"`
}

type publicationsParentSummary struct {
	Parent        string `json:"parent"`
	Children      int    `json:"children"`
	HiddenRecords int    `json:"hidden_records"`
	HiddenEvents  int    `json:"hidden_events"`
	// SpawnRecords is the first and the last record of the parent at which
	// one of them was spawned, when the report of one names its point.
	SpawnRecords *[2]int `json:"spawn_records,omitempty"`
	// SpawnNotStored counts those at whose point nothing stored of the
	// parent is.
	SpawnNotStored int      `json:"spawn_not_stored"`
	Examples       []string `json:"examples"`
}

type publicationsBranchSummary struct {
	Branch          string     `json:"branch"`
	Pushes          int        `json:"pushes"`
	FirstSeenAt     time.Time  `json:"first_seen_at"`
	LastSeenAt      time.Time  `json:"last_seen_at"`
	LastSHA         string     `json:"last_sha"`
	LastCommittedAt *time.Time `json:"last_committed_at"`
}

// spanLength counts what spans [first, end) cover.
func spanLength(spans [][2]int) int {
	total := 0
	for _, span := range spans {
		total += max(span[1]-span[0], 0)
	}
	return total
}

func firstOf[T any](list []T, limit int) ([]T, int) {
	if len(list) <= limit {
		return list, 0
	}
	return list[:limit], len(list) - limit
}

// summarizePublicationAudit summarizes the audit (see the constants above).
func summarizePublicationAudit(audit domain.AnchoredPublicationAudit) publicationsSummary {
	summary := publicationsSummary{Reopened: audit.Reopened, UsageRefreshed: audit.UsageRefreshed, Repos: []publicationsRepoSummary{}}
	repos := make([]publicationsRepoSummary, 0, len(audit.Repos))
	for _, repo := range audit.Repos {
		repos = append(repos, summarizePublicationRepo(repo))
	}
	slices.SortStableFunc(repos, func(left, right publicationsRepoSummary) int {
		return cmp.Or(cmp.Compare(right.HiddenRecords+right.ChildHiddenRecords, left.HiddenRecords+left.ChildHiddenRecords),
			cmp.Compare(right.Sessions+right.Children, left.Sessions+left.Children), cmp.Compare(left.Repo, right.Repo))
	})
	for index, repo := range repos {
		summary.Totals.Repos++
		summary.Totals.add(repo.publicationsCounts)
		if index < summaryRepos {
			summary.Repos = append(summary.Repos, repo)
			continue
		}
		if summary.MoreRepos == nil {
			summary.MoreRepos = &publicationsTotals{}
		}
		summary.MoreRepos.Repos++
		summary.MoreRepos.add(repo.publicationsCounts)
	}
	return summary
}

func summarizePublicationRepo(repo domain.AnchoredPublicationAuditRepo) publicationsRepoSummary {
	out := publicationsRepoSummary{Repo: repo.Repo, Address: repo.Address}
	out.Sessions, out.Children, out.Pushes, out.Reopened = len(repo.Sessions), len(repo.Children), len(repo.Pushes), len(repo.Reopened)
	hiding := []publicationsSessionSummary{}
	for _, session := range repo.Sessions {
		records, events := spanLength(session.HiddenRecords), spanLength(session.HiddenEvents)
		if records == 0 && events == 0 {
			continue
		}
		out.SessionsHiding++
		out.HiddenRecords += records
		out.HiddenEvents += events
		branches := []string{}
		for _, opened := range session.Ranges {
			if !slices.Contains(branches, opened.Branch) {
				branches = append(branches, opened.Branch)
			}
		}
		named, more := firstOf(branches, summaryExamples)
		hiding = append(hiding, publicationsSessionSummary{Session: string(session.Provider) + "/" + session.SessionID, Uploader: session.Uploader,
			HiddenRecords: records, HiddenEvents: events, Ranges: len(session.Ranges), Branches: named, MoreBranches: more})
	}
	slices.SortStableFunc(hiding, func(left, right publicationsSessionSummary) int {
		return cmp.Or(cmp.Compare(right.HiddenRecords, left.HiddenRecords), cmp.Compare(right.HiddenEvents, left.HiddenEvents), cmp.Compare(left.Session, right.Session))
	})
	out.Hiding, out.MoreHiding = firstOf(hiding, summarySessions)

	parents := map[string]*publicationsParentSummary{}
	for _, child := range repo.Children {
		records, events := spanLength(child.HiddenRecords), spanLength(child.HiddenEvents)
		out.ChildHiddenRecords += records
		out.ChildHiddenEvents += events
		key := string(child.Provider) + "/" + child.Parent
		parent := parents[key]
		if parent == nil {
			parent = &publicationsParentSummary{Parent: key, Examples: []string{}}
			parents[key] = parent
		}
		parent.Children++
		parent.HiddenRecords += records
		parent.HiddenEvents += events
		if !child.SpawnStored {
			parent.SpawnNotStored++
		}
		if child.SpawnOrdinal >= 0 {
			if parent.SpawnRecords == nil {
				parent.SpawnRecords = &[2]int{child.SpawnOrdinal, child.SpawnOrdinal}
			}
			parent.SpawnRecords[0], parent.SpawnRecords[1] = min(parent.SpawnRecords[0], child.SpawnOrdinal), max(parent.SpawnRecords[1], child.SpawnOrdinal)
		}
		if len(parent.Examples) < summaryExamples {
			parent.Examples = append(parent.Examples, string(child.Provider)+"/"+child.SessionID)
		}
	}
	grouped := make([]publicationsParentSummary, 0, len(parents))
	for _, parent := range parents {
		grouped = append(grouped, *parent)
	}
	slices.SortFunc(grouped, func(left, right publicationsParentSummary) int {
		return cmp.Or(cmp.Compare(right.Children, left.Children), cmp.Compare(left.Parent, right.Parent))
	})
	out.Parents, out.MoreParents = firstOf(grouped, summaryGroups)

	branches := map[string]*publicationsBranchSummary{}
	for _, push := range repo.Pushes {
		branch := branches[push.Branch]
		if branch == nil {
			branch = &publicationsBranchSummary{Branch: push.Branch, FirstSeenAt: push.SeenAt.UTC(), LastSeenAt: push.SeenAt.UTC(), LastSHA: push.SHA, LastCommittedAt: push.CommittedAt}
			branches[push.Branch] = branch
		}
		branch.Pushes++
		if push.SeenAt.Before(branch.FirstSeenAt) {
			branch.FirstSeenAt = push.SeenAt.UTC()
		}
		if !push.SeenAt.Before(branch.LastSeenAt) {
			branch.LastSeenAt, branch.LastSHA, branch.LastCommittedAt = push.SeenAt.UTC(), push.SHA, push.CommittedAt
		}
	}
	pushed := make([]publicationsBranchSummary, 0, len(branches))
	for _, branch := range branches {
		pushed = append(pushed, *branch)
	}
	slices.SortFunc(pushed, func(left, right publicationsBranchSummary) int {
		return cmp.Or(cmp.Compare(right.Pushes, left.Pushes), cmp.Compare(left.Branch, right.Branch))
	})
	out.Branches, out.MoreBranches = firstOf(pushed, summaryGroups)
	out.ReopenedExamples, _ = firstOf(repo.Reopened, summaryExamples)
	return out
}

func plural(count int, one, many string) string {
	if count == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", count, many)
}

// describeCounts says in one line what counts holds.
func describeCounts(counts publicationsCounts) string {
	parts := []string{fmt.Sprintf("%s with a branch-push range (%d hiding %s and %s)", plural(counts.Sessions, "session", "sessions"),
		counts.SessionsHiding, plural(counts.HiddenRecords, "record", "records"), plural(counts.HiddenEvents, "event", "events"))}
	parts = append(parts, fmt.Sprintf("%s resting on hidden records (hiding %s and %s)", plural(counts.Children, "spawned session", "spawned sessions"),
		plural(counts.ChildHiddenRecords, "record", "records"), plural(counts.ChildHiddenEvents, "event", "events")))
	parts = append(parts, plural(counts.Pushes, "push", "pushes"))
	if counts.Reopened > 0 {
		parts = append(parts, fmt.Sprintf("%s reopened", plural(counts.Reopened, "session", "sessions")))
	}
	return strings.Join(parts, ", ")
}

// writePublicationSummary prints the summary for a reader: one block for
// each repository summarized, then the totals.
func writePublicationSummary(w io.Writer, summary publicationsSummary) error {
	var out strings.Builder
	if summary.Totals.Repos == 0 {
		out.WriteString("no repository holds a range a branch push opened\n")
	}
	more := func(count int, one, many string) {
		if count > 0 {
			fmt.Fprintf(&out, "    and %d more %s\n", count, map[bool]string{true: one, false: many}[count == 1])
		}
	}
	for _, repo := range summary.Repos {
		fmt.Fprintf(&out, "repository %s %s\n", repo.Repo, repo.Address)
		fmt.Fprintf(&out, "  sessions with a branch-push range: %d, %d hiding %s and %s\n", repo.Sessions, repo.SessionsHiding,
			plural(repo.HiddenRecords, "record", "records"), plural(repo.HiddenEvents, "event", "events"))
		for _, session := range repo.Hiding {
			branches := strings.Join(session.Branches, ", ")
			if session.MoreBranches > 0 {
				branches += fmt.Sprintf(" and %d more", session.MoreBranches)
			}
			fmt.Fprintf(&out, "    %s by %s: hides %s and %s; %s of %s\n", session.Session, session.Uploader, plural(session.HiddenRecords, "record", "records"),
				plural(session.HiddenEvents, "event", "events"), plural(session.Ranges, "range", "ranges"), branches)
		}
		more(repo.MoreHiding, "session hiding records or events", "sessions hiding records or events")
		fmt.Fprintf(&out, "  spawned sessions resting on hidden records: %d in %s, hiding %s and %s\n", repo.Children, plural(len(repo.Parents)+repo.MoreParents, "parent", "parents"),
			plural(repo.ChildHiddenRecords, "record", "records"), plural(repo.ChildHiddenEvents, "event", "events"))
		for _, parent := range repo.Parents {
			at := ""
			if parent.SpawnRecords != nil {
				at = fmt.Sprintf(" at records %d-%d", parent.SpawnRecords[0], parent.SpawnRecords[1])
			}
			stored := ""
			if parent.SpawnNotStored > 0 {
				stored = fmt.Sprintf(", %d with nothing of the parent stored at its point", parent.SpawnNotStored)
			}
			fmt.Fprintf(&out, "    in %s: %s spawned%s%s, hiding %s and %s; e.g. %s\n", parent.Parent, plural(parent.Children, "session", "sessions"), at, stored,
				plural(parent.HiddenRecords, "record", "records"), plural(parent.HiddenEvents, "event", "events"), strings.Join(parent.Examples, ", "))
		}
		more(repo.MoreParents, "parent", "parents")
		fmt.Fprintf(&out, "  pushes of those branches: %d on %s\n", repo.Pushes, plural(len(repo.Branches)+repo.MoreBranches, "branch", "branches"))
		for _, branch := range repo.Branches {
			committed := "commit not read"
			if branch.LastCommittedAt != nil {
				committed = "committed " + branch.LastCommittedAt.UTC().Format(time.RFC3339)
			}
			fmt.Fprintf(&out, "    %s: %s seen %s to %s, the last to %s, %s\n", branch.Branch, plural(branch.Pushes, "push", "pushes"),
				branch.FirstSeenAt.Format(time.RFC3339), branch.LastSeenAt.Format(time.RFC3339), branch.LastSHA, committed)
		}
		more(repo.MoreBranches, "branch", "branches")
		if summary.Reopened {
			reopened := "none"
			if repo.Reopened > 0 {
				reopened = fmt.Sprintf("%s, e.g. %s", plural(repo.Reopened, "session", "sessions"), strings.Join(repo.ReopenedExamples, ", "))
			}
			fmt.Fprintf(&out, "  reopened: %s\n", reopened)
		}
	}
	if summary.MoreRepos != nil {
		fmt.Fprintf(&out, "and %d more %s: %s\n", summary.MoreRepos.Repos, map[bool]string{true: "repository", false: "repositories"}[summary.MoreRepos.Repos == 1],
			describeCounts(summary.MoreRepos.publicationsCounts))
	}
	if summary.Totals.Repos > 0 {
		fmt.Fprintf(&out, "total: %s; %s\n", plural(summary.Totals.Repos, "repository", "repositories"), describeCounts(summary.Totals.publicationsCounts))
	}
	if summary.UsageRefreshed {
		out.WriteString("usage open flags computed again for the sessions listed\n")
	}
	_, err := io.WriteString(w, out.String())
	return err
}

// publicationsFinished is the last line of a run that ended: a job log that
// lacks it was cut before its end.
func publicationsFinished(audit domain.AnchoredPublicationAudit) string {
	reopened := 0
	for _, repo := range audit.Repos {
		reopened += len(repo.Reopened)
	}
	parts := []string{plural(len(audit.Repos), "repository", "repositories") + " listed"}
	if audit.Reopened {
		parts = append(parts, "reopened "+plural(reopened, "session", "sessions"))
	}
	if audit.UsageRefreshed {
		parts = append(parts, "usage open flags computed again")
	}
	if !audit.Reopened && !audit.UsageRefreshed {
		parts = append(parts, "nothing was changed")
	}
	return "publications: finished: " + strings.Join(parts, "; ")
}
