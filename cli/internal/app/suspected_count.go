package app

import (
	"context"
	"fmt"
	"sort"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// SuspectedFilters are the rules the count applies to what it found. Each
// takes and answers strings and keeps none of them.
type SuspectedFilters struct {
	// Find returns the suspected strings of a conversation, each with the
	// kind that found it, read as the repository at root masks it.
	Find func(doc domain.CIRDocument, root string) map[string]string
	// Kinds lists the kinds in the order they are reported.
	Kinds       []string
	PathLike    func(value string) bool
	Placeholder func(value string) bool
	// Tracked answers which values occur in a file the repository tracks.
	Tracked func(ctx context.Context, root string, values []string) (map[string]bool, error)
	// Registered answers which values .cxtsecrets lists.
	Registered func(root string, values []string) (map[string]bool, error)
	// Tier answers the repository's secrets.scrub tier.
	Tier func(root string) string
}

// SuspectedCountService counts the strings that look like secrets in the
// conversations of a repository's sessions. It reads what `cxt segments`
// reads and writes nothing: no state, no cache, no upload.
type SuspectedCountService struct {
	reports *SegmentReportService
	content map[domain.ProviderKind]outbound.SessionContentSource
	filters SuspectedFilters
}

// NewSuspectedCountService counts over the given readers. The content sources
// must read conversations without the pattern scrub: the count applies the
// scrub it needs itself.
func NewSuspectedCountService(reports *SegmentReportService, content map[domain.ProviderKind]outbound.SessionContentSource, filters SuspectedFilters) *SuspectedCountService {
	return &SuspectedCountService{reports: reports, content: content, filters: filters}
}

// CountSuspected reads every session of the repository holding cwd, as
// `cxt segments push` does, and counts. A session whose conversation cannot
// be read is counted as unread and left out.
func (s *SuspectedCountService) CountSuspected(ctx context.Context, cwd string) (domain.SuspectedCount, error) {
	out := domain.SuspectedCount{Version: 1, Kinds: []domain.SuspectedKindCount{}}
	if s.reports == nil || s.filters.Find == nil {
		return out, fmt.Errorf("the count of suspected secrets is unavailable")
	}
	inputs, err := s.reports.read(ctx, cwd)
	if err != nil {
		return out, err
	}
	root := inputs.Git.Root
	if s.filters.Tier != nil {
		out.Tier = s.filters.Tier(root)
	}
	_, records := domain.BuildSegmentReportWithRecords(inputs)
	kinds := map[string]string{}
	holders := map[string]map[int]bool{}
	for index, session := range records {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var ids []string
		for _, held := range session.Ranges {
			ids = append(ids, held...)
		}
		if len(ids) == 0 {
			continue
		}
		source := s.content[session.Provider]
		if source == nil {
			out.Unread++
			continue
		}
		read, err := source.ReadSessionParts(ctx, root, session, ids, domain.SessionPartResume{})
		if err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			out.Unread++
			continue
		}
		out.Sessions++
		for value, kind := range s.filters.Find(domain.SessionPartsConversation(read.Parts), root) {
			if earlier, ok := kinds[value]; !ok || s.rank(kind) < s.rank(earlier) {
				kinds[value] = kind
			}
			if holders[value] == nil {
				holders[value] = map[int]bool{}
			}
			holders[value][index] = true
		}
	}
	values := make([]string, 0, len(kinds))
	for value := range kinds {
		values = append(values, value)
	}
	sort.Strings(values)
	tracked, registered := map[string]bool{}, map[string]bool{}
	if s.filters.Tracked != nil && len(values) > 0 {
		if tracked, err = s.filters.Tracked(ctx, root, values); err != nil {
			return out, err
		}
	}
	if s.filters.Registered != nil && len(values) > 0 {
		if registered, err = s.filters.Registered(root, values); err != nil {
			return out, err
		}
	}
	type tally struct {
		count    domain.SuspectedKindCount
		sessions map[int]bool
		left     map[int]bool
	}
	tallies := map[string]*tally{}
	total := &tally{count: domain.SuspectedKindCount{Kind: "total"}, sessions: map[int]bool{}, left: map[int]bool{}}
	for _, kind := range s.filters.Kinds {
		tallies[kind] = &tally{count: domain.SuspectedKindCount{Kind: kind}, sessions: map[int]bool{}, left: map[int]bool{}}
	}
	for _, value := range values {
		kind := kinds[value]
		t := tallies[kind]
		if t == nil {
			t = &tally{count: domain.SuspectedKindCount{Kind: kind}, sessions: map[int]bool{}, left: map[int]bool{}}
			tallies[kind] = t
		}
		for _, each := range []*tally{t, total} {
			each.count.Found++
			for session := range holders[value] {
				each.sessions[session] = true
			}
		}
		if s.filters.PathLike != nil && s.filters.PathLike(value) {
			continue
		}
		t.count.AfterPathLike++
		total.count.AfterPathLike++
		if s.filters.Placeholder != nil && s.filters.Placeholder(value) {
			continue
		}
		t.count.AfterPlaceholder++
		total.count.AfterPlaceholder++
		if tracked[value] {
			continue
		}
		t.count.AfterTracked++
		total.count.AfterTracked++
		if registered[value] {
			continue
		}
		for _, each := range []*tally{t, total} {
			each.count.AfterRegistered++
			for session := range holders[value] {
				each.left[session] = true
			}
		}
	}
	order := append([]string{}, s.filters.Kinds...)
	var other []string
	for kind := range tallies {
		if s.rank(kind) == len(s.filters.Kinds) {
			other = append(other, kind)
		}
	}
	sort.Strings(other)
	order = append(order, other...)
	for _, kind := range order {
		t := tallies[kind]
		t.count.Sessions, t.count.RemainingSessions = len(t.sessions), len(t.left)
		out.Kinds = append(out.Kinds, t.count)
	}
	total.count.Sessions, total.count.RemainingSessions = len(total.sessions), len(total.left)
	out.Total = total.count
	return out, nil
}

func (s *SuspectedCountService) rank(kind string) int {
	for index, k := range s.filters.Kinds {
		if k == kind {
			return index
		}
	}
	return len(s.filters.Kinds)
}
