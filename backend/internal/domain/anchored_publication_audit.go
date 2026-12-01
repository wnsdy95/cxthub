package domain

import "time"

// AnchoredPublicationAudit is what an operator is shown of the ranges a branch
// push opened before the server stopped opening that way: per repository,
// the sessions that hold such a range, what of them no range that counts
// covers any more, the sessions spawned at a point that only such a range
// opened, and the pushes of the branches those ranges name. It is read from
// what is stored and changes nothing of it.
type AnchoredPublicationAudit struct {
	// Reopened is set when the publication rule was run once for each
	// repository listed before it was listed; UsageRefreshed when the usage
	// open flags of the sessions listed were computed again after.
	Reopened       bool                           `json:"reopened"`
	UsageRefreshed bool                           `json:"usage_refreshed"`
	Repos          []AnchoredPublicationAuditRepo `json:"repos"`
}

// AnchoredPublicationAuditRepo is one repository of the audit. Reopened names
// the sessions the run of the publication rule added to, as provider/id.
type AnchoredPublicationAuditRepo struct {
	Repo     ContentHash                     `json:"repo"`
	Address  string                          `json:"address,omitempty"`
	Sessions []AnchoredPublicationAuditEntry `json:"sessions"`
	Children []AnchoredPublicationAuditChild `json:"children"`
	Pushes   []AnchoredPublicationAuditPush  `json:"pushes"`
	Reopened []string                        `json:"reopened,omitempty"`
}

// AnchoredPublicationAuditEntry is a session that holds a range a branch push
// opened: those ranges, and the records and events of the session that a
// stored range covers and no range that counts does, as spans [first, end).
type AnchoredPublicationAuditEntry struct {
	Provider      ProviderKind                    `json:"provider"`
	SessionID     string                          `json:"session_id"`
	Uploader      string                          `json:"uploader"`
	Ranges        []AnchoredPublicationAuditRange `json:"ranges"`
	HiddenRecords [][2]int                        `json:"hidden_records"`
	HiddenEvents  [][2]int                        `json:"hidden_events"`
}

// AnchoredPublicationAuditRange is one range a branch push opened.
type AnchoredPublicationAuditRange struct {
	FirstOrdinal int       `json:"first_ordinal"`
	LastOrdinal  int       `json:"last_ordinal"`
	FirstEvent   int       `json:"first_event"`
	Events       int       `json:"events"`
	At           time.Time `json:"at"`
	Branch       string    `json:"branch"`
}

// AnchoredPublicationAuditChild is a session whose stored spawned range does
// not count and hides something: the point of its parent where it was
// spawned is not open by a range that counts, or another account reported
// the parent. SpawnStored is true when a stored range of the parent
// covers that point all the same, that is when the spawned range rests on a
// range that does not count; false when nothing stored of the parent covers
// it, as when the parent was removed.
type AnchoredPublicationAuditChild struct {
	Provider      ProviderKind `json:"provider"`
	SessionID     string       `json:"session_id"`
	Uploader      string       `json:"uploader"`
	Parent        string       `json:"parent"`
	SpawnOrdinal  int          `json:"spawn_ordinal"`
	SpawnStored   bool         `json:"spawn_stored"`
	HiddenRecords [][2]int     `json:"hidden_records"`
	HiddenEvents  [][2]int     `json:"hidden_events"`
}

// AnchoredPublicationAuditPush is a push of a branch an audited range names,
// as the server recorded it: SeenAt is when the server's read saw the branch
// move, beside CommittedAt, the committer time of the commit it moved to,
// when the server holds that commit.
type AnchoredPublicationAuditPush struct {
	Branch      string     `json:"branch"`
	SHA         string     `json:"sha"`
	SeenAt      time.Time  `json:"seen_at"`
	CommittedAt *time.Time `json:"committed_at,omitempty"`
}

// AnchoredHiddenSpans answers what of a session no range that counts covers
// while a stored range does: the records and the events, as disjoint spans
// [first, end) in order. stored is what is stored of the session, counted
// what of it counts (CountedRanges).
func AnchoredHiddenSpans(stored, counted []AnchoredPublishedRange) (records, events [][2]int) {
	allRecords, allEvents := make([]anchoredSpan, 0, len(stored)), make([]anchoredSpan, 0, len(stored))
	for _, published := range stored {
		allRecords = append(allRecords, anchoredSpan{published.FirstOrdinal, published.LastOrdinal + 1})
		allEvents = append(allEvents, anchoredSpan{published.FirstEvent, published.FirstEvent + published.Events})
	}
	return anchoredSpansWithout(mergedSpans(allRecords), PublishedOrdinals(counted)), anchoredSpansWithout(mergedSpans(allEvents), PublishedEvents(counted))
}

// anchoredSpansWithout answers what of spans the spans of minus leave, both
// disjoint and in order.
func anchoredSpansWithout(spans []anchoredSpan, minus [][2]int) [][2]int {
	out := [][2]int{}
	for _, span := range spans {
		first := span.first
		for _, cut := range minus {
			if cut[1] <= first || cut[0] >= span.end {
				continue
			}
			if cut[0] > first {
				out = append(out, [2]int{first, cut[0]})
			}
			first = max(first, cut[1])
		}
		if first < span.end {
			out = append(out, [2]int{first, span.end})
		}
	}
	return out
}
