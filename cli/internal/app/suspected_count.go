package app

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// SuspectedHit is how a suspected string was found: the kind of the rule
// that found it, and the place in a conversation it was seen in.
type SuspectedHit struct {
	Kind string
	From string
}

// SuspectedFilters are the rules the count applies to what it found. Each
// takes and answers strings and keeps none of them.
type SuspectedFilters struct {
	// Find returns the suspected strings of a conversation, read as the
	// repository at root masks it. A string found by several rules or in
	// several places is given once, with the first kind of Kinds and the
	// first place of Sources.
	Find func(doc domain.CIRDocument, root string) map[string]SuspectedHit
	// Read, when set, is asked first for what Find finds in the records ids
	// of a session; read is false when it cannot tell, and the conversation
	// is then read for Find.
	Read func(ctx context.Context, root string, session domain.SessionRecordRanges, ids []string) (hits map[string]SuspectedHit, read bool, err error)
	// Kinds lists the kinds in the order they are reported, and Sources the
	// places.
	Kinds   []string
	Sources []string
	// Shape names the shape of a remaining string of a kind it has shapes
	// for, in the order of Shapes; it answers "" for a kind it has none for.
	Shape       func(kind, value string) string
	Shapes      []string
	PathLike    func(kind, value string) bool
	Placeholder func(value string) bool
	// Named says a string of a kind is a name made of words, or a digest
	// with the name of its algorithm.
	Named func(kind, value string) bool
	// Tracked answers which values occur in a file the repository tracks.
	Tracked func(ctx context.Context, root string, values []string) (map[string]bool, error)
	// Registered answers which values .cxtsecrets lists.
	Registered func(root string, values []string) (map[string]bool, error)
	// Tier answers the repository's secrets.scrub tier.
	Tier func(root string) string
	// Timed, when set, is told how long each step took and how many things
	// it handled. It is given no path, name or value.
	Timed func(step string, took time.Duration, count int)
}

// SuspectedCountService counts the strings that look like secrets in the
// conversations of a repository's sessions. It reads what `cxt segments`
// reads and writes nothing: no state, no cache, no upload.
type SuspectedCountService struct {
	reports *SegmentReportService
	content map[domain.ProviderKind]outbound.SessionContentSource
	filters SuspectedFilters
	// workers is how many sessions are read at once.
	workers int
}

// NewSuspectedCountService counts over the given readers. The content sources
// must read conversations without the pattern scrub: the count applies the
// scrub it needs itself.
func NewSuspectedCountService(reports *SegmentReportService, content map[domain.ProviderKind]outbound.SessionContentSource, filters SuspectedFilters) *SuspectedCountService {
	return &SuspectedCountService{reports: reports, content: content, filters: filters, workers: runtime.GOMAXPROCS(0)}
}

// suspectedSeen is what the count keeps of a string: how it was found and
// the sessions, by their index, that hold it.
type suspectedSeen struct {
	hit      SuspectedHit
	sessions map[int]bool
}

// CountSuspected reads every session of the repository holding cwd, as
// `cxt segments push` does, and counts. A session whose conversation cannot
// be read is counted as unread and left out.
func (s *SuspectedCountService) CountSuspected(ctx context.Context, cwd string) (domain.SuspectedCount, error) {
	out := domain.SuspectedCount{Version: domain.SuspectedCountVersion, Kinds: []domain.SuspectedKindCount{}, Left: []domain.SuspectedLeft{}}
	if s.reports == nil || s.filters.Find == nil {
		return out, fmt.Errorf("the count of suspected secrets is unavailable")
	}
	timed := func(step string, started time.Time, count int) {
		if s.filters.Timed != nil {
			s.filters.Timed(step, time.Since(started), count)
		}
	}
	started := time.Now()
	inputs, err := s.reports.read(ctx, cwd)
	if err != nil {
		return out, err
	}
	timed("find the sessions", started, len(inputs.Sessions))
	root := inputs.Git.Root
	if s.filters.Tier != nil {
		out.Tier = s.filters.Tier(root)
	}
	started = time.Now()
	_, records := domain.BuildSegmentReportWithRecords(inputs)
	timed("cut the sessions into segments", started, len(records))

	started = time.Now()
	found, read, unread, err := s.look(ctx, root, records)
	if err != nil {
		return out, err
	}
	out.Sessions, out.Unread = read, unread
	timed("read the conversations and look", started, read)

	values := make([]string, 0, len(found))
	for value := range found {
		values = append(values, value)
	}
	sort.Strings(values)
	// Only the strings the filters before these two leave are asked about: of
	// the others, tally asks neither.
	left := make([]string, 0, len(values))
	for _, value := range values {
		if s.dropped(found[value].hit.Kind, value) == "" {
			left = append(left, value)
		}
	}
	tracked, registered := map[string]bool{}, map[string]bool{}
	if s.filters.Tracked != nil && len(left) > 0 {
		started = time.Now()
		if tracked, err = s.filters.Tracked(ctx, root, left); err != nil {
			return out, err
		}
		timed("look for the strings in tracked files", started, len(left))
	}
	if s.filters.Registered != nil && len(left) > 0 {
		if registered, err = s.filters.Registered(root, left); err != nil {
			return out, err
		}
	}
	s.tally(&out, values, found, tracked, registered)
	return out, nil
}

// look reads the conversations of the sessions, several at a time, and
// returns what Find found in them, with how many sessions were read and how
// many could not be.
func (s *SuspectedCountService) look(ctx context.Context, root string, records []domain.SessionRecordRanges) (map[string]*suspectedSeen, int, int, error) {
	type result struct {
		hits         map[string]SuspectedHit
		read, unread bool
	}
	results := make([]result, len(records))
	next := 0
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range max(1, min(s.workers, len(records))) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				index := next
				next++
				mu.Unlock()
				if index >= len(records) || ctx.Err() != nil {
					return
				}
				session := records[index]
				var ids []string
				for _, held := range session.Ranges {
					ids = append(ids, held...)
				}
				if len(ids) == 0 {
					continue
				}
				if s.filters.Read != nil {
					hits, read, err := s.filters.Read(ctx, root, session, ids)
					if err != nil {
						results[index].unread = true
						continue
					}
					if read {
						results[index] = result{hits: hits, read: true}
						continue
					}
				}
				source := s.content[session.Provider]
				if source == nil {
					results[index].unread = true
					continue
				}
				parts, err := source.ReadSessionParts(ctx, root, session, ids, domain.SessionPartResume{})
				if err != nil {
					results[index].unread = true
					continue
				}
				results[index] = result{hits: s.filters.Find(domain.SessionPartsConversation(parts.Parts), root), read: true}
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, err
	}
	found := map[string]*suspectedSeen{}
	read, unread := 0, 0
	for index, each := range results {
		if each.unread {
			unread++
		}
		if !each.read {
			continue
		}
		read++
		for value, hit := range each.hits {
			seen := found[value]
			if seen == nil {
				seen = &suspectedSeen{hit: hit, sessions: map[int]bool{}}
				found[value] = seen
			}
			if suspectedOrder(s.filters.Kinds, hit.Kind) < suspectedOrder(s.filters.Kinds, seen.hit.Kind) {
				seen.hit.Kind = hit.Kind
			}
			if suspectedOrder(s.filters.Sources, hit.From) < suspectedOrder(s.filters.Sources, seen.hit.From) {
				seen.hit.From = hit.From
			}
			seen.sessions[index] = true
		}
	}
	return found, read, unread, nil
}

// suspectedTally counts one kind, or all of them.
type suspectedTally struct {
	count    domain.SuspectedKindCount
	sessions map[int]bool
	left     map[int]bool
	shapes   map[string]*suspectedBucket
	sources  map[string]*suspectedBucket
}

type suspectedBucket struct {
	count    int
	sessions map[int]bool
}

func newSuspectedTally(kind string) *suspectedTally {
	return &suspectedTally{count: domain.SuspectedKindCount{Kind: kind}, sessions: map[int]bool{}, left: map[int]bool{},
		shapes: map[string]*suspectedBucket{}, sources: map[string]*suspectedBucket{}}
}

func (b *suspectedBucket) add(sessions map[int]bool) {
	b.count++
	for session := range sessions {
		b.sessions[session] = true
	}
}

func suspectedBucketOf(buckets map[string]*suspectedBucket, name string) *suspectedBucket {
	if buckets[name] == nil {
		buckets[name] = &suspectedBucket{sessions: map[int]bool{}}
	}
	return buckets[name]
}

const (
	suspectedPathLike = "path-like"
	suspectedStandIn  = "stand-in"
	suspectedWords    = "words"
)

// dropped names the filter that leaves a string out by its kind and text
// alone, or nothing.
func (s *SuspectedCountService) dropped(kind, value string) string {
	switch {
	case s.filters.PathLike != nil && s.filters.PathLike(kind, value):
		return suspectedPathLike
	case s.filters.Placeholder != nil && s.filters.Placeholder(value):
		return suspectedStandIn
	case s.filters.Named != nil && s.filters.Named(kind, value):
		return suspectedWords
	}
	return ""
}

// tally applies the filters in turn and counts what each leaves.
func (s *SuspectedCountService) tally(out *domain.SuspectedCount, values []string, found map[string]*suspectedSeen, tracked, registered map[string]bool) {
	tallies := map[string]*suspectedTally{}
	total := newSuspectedTally("total")
	for _, kind := range s.filters.Kinds {
		tallies[kind] = newSuspectedTally(kind)
	}
	for _, value := range values {
		seen := found[value]
		t := tallies[seen.hit.Kind]
		if t == nil {
			t = newSuspectedTally(seen.hit.Kind)
			tallies[seen.hit.Kind] = t
		}
		for _, each := range []*suspectedTally{t, total} {
			each.count.Found++
			for session := range seen.sessions {
				each.sessions[session] = true
			}
		}
		dropped := s.dropped(seen.hit.Kind, value)
		if dropped == suspectedPathLike {
			continue
		}
		t.count.AfterPathLike++
		total.count.AfterPathLike++
		if dropped == suspectedStandIn {
			continue
		}
		t.count.AfterPlaceholder++
		total.count.AfterPlaceholder++
		if dropped == suspectedWords {
			continue
		}
		t.count.AfterWords++
		total.count.AfterWords++
		if tracked[value] {
			continue
		}
		t.count.AfterTracked++
		total.count.AfterTracked++
		if registered[value] {
			continue
		}
		for _, each := range []*suspectedTally{t, total} {
			each.count.AfterRegistered++
			for session := range seen.sessions {
				each.left[session] = true
			}
		}
		if s.filters.Shape != nil {
			if shape := s.filters.Shape(seen.hit.Kind, value); shape != "" {
				suspectedBucketOf(t.shapes, shape).add(seen.sessions)
			}
		}
		suspectedBucketOf(t.sources, seen.hit.From).add(seen.sessions)
	}
	order := append([]string{}, s.filters.Kinds...)
	var other []string
	for kind := range tallies {
		if suspectedOrder(s.filters.Kinds, kind) == len(s.filters.Kinds) {
			other = append(other, kind)
		}
	}
	sort.Strings(other)
	order = append(order, other...)
	for _, kind := range order {
		t := tallies[kind]
		t.count.Sessions, t.count.RemainingSessions = len(t.sessions), len(t.left)
		out.Kinds = append(out.Kinds, t.count)
		left := domain.SuspectedLeft{Kind: kind, ByShape: suspectedBuckets(t.shapes, s.filters.Shapes), BySource: suspectedBuckets(t.sources, s.filters.Sources)}
		if left.BySource == nil {
			left.BySource = []domain.SuspectedBucket{}
		}
		out.Left = append(out.Left, left)
	}
	total.count.Sessions, total.count.RemainingSessions = len(total.sessions), len(total.left)
	out.Total = total.count
}

// suspectedBuckets lists the buckets that hold a string, in the order of names, then
// any other in name order.
func suspectedBuckets(held map[string]*suspectedBucket, names []string) []domain.SuspectedBucket {
	order := append([]string{}, names...)
	var other []string
	for name := range held {
		if suspectedOrder(names, name) == len(names) {
			other = append(other, name)
		}
	}
	sort.Strings(other)
	var out []domain.SuspectedBucket
	for _, name := range append(order, other...) {
		if b := held[name]; b != nil {
			out = append(out, domain.SuspectedBucket{Name: name, Count: b.count, Sessions: len(b.sessions)})
		}
	}
	return out
}

func suspectedOrder(names []string, name string) int {
	for index, each := range names {
		if each == name {
			return index
		}
	}
	return len(names)
}
